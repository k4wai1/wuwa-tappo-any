// Package extractor implementa el flujo BYO-EXE en Go puro: el usuario aporta
// el instalador oficial y la app valida su SHA-256 y extrae los assets Brotli
// al directorio de datos local. El repositorio nunca incluye binarios ni
// sprites de Kuro Games.
package extractor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/k4wai1/wuwa-tappo-any/internal/fontsubset"
)

const (
	// RecommendedVersion es la única versión validada por ingeniería inversa.
	RecommendedVersion = "1.0.6"
	// RecommendedInstallerSHA256 es el SHA-256 del instalador oficial 1.0.6.
	RecommendedInstallerSHA256 = "ed5ea0871b1fca6cc86d41d7fe7e1e85fc7083cb937873669d212754e65ad72c"
	// KnownAppSHA256 es el SHA-256 de la app Tauri 1.0.6 truncada (prefijo
	// válido de 66 691 072 bytes que solo conserva los primeros assets).
	KnownAppSHA256 = "0d757ea7c80d801fb60ec6024da08c40bd40df8f6a627d91d116da35e0f35ac7"
	// CompleteAppSHA256 es el SHA-256 de la app Tauri 1.0.6 completa extraída
	// del instalador oficial actual ($_21_, 79 197 408 bytes, 131 assets).
	CompleteAppSHA256 = "d1a05e6a37b8584ea915278e5cd82e1f8608c8abc67b81e1f18c259043d1d696"
	// PayloadMarker separa el stub exterior del hijo NSIS embebido.
	PayloadMarker = "ENDWUWAPAYLOAD"
)

// ErrNoDecoder indica que se recibió un asset comprimido sin decodificador.
var ErrNoDecoder = errors.New("extractor: falta decodificador Brotli")

// ContainerKind clasifica el archivo aportado por el usuario.
type ContainerKind string

const (
	ContainerUnknown   ContainerKind = "unknown"
	ContainerInstaller ContainerKind = "tauri-installer+nsis"
	ContainerTauriApp  ContainerKind = "tauri-app"
	ContainerPE        ContainerKind = "pe-desconocido"
)

// Verification describe el resultado de validar el archivo BYO-EXE.
type Verification struct {
	Path               string
	Size               int64
	SHA256             string
	MatchesRecommended bool
	Container          ContainerKind
	Version            string
	Warning            string
	PayloadOffset      int64
	ChildPEOffset      int64
}

// VerifyFile calcula el SHA-256, detecta el contenedor y devuelve un aviso
// explícito si el hash no coincide con la versión recomendada. Nunca falla en
// silencio por un hash distinto: solo devuelve error si no puede leer el archivo.
func VerifyFile(path string) (Verification, error) {
	f, err := os.Open(path)
	if err != nil {
		return Verification{}, fmt.Errorf("extractor: abriendo %s: %w", path, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Verification{}, fmt.Errorf("extractor: stat %s: %w", path, err)
	}
	if info.IsDir() {
		return Verification{}, fmt.Errorf("extractor: %s es un directorio", path)
	}

	hasher := sha256.New()
	buf := make([]byte, 1<<20)
	var offset int64
	var markerAt int64 = -1
	marker := []byte(PayloadMarker)
	overlap := len(marker) - 1
	tail := make([]byte, 0, 1<<20)

	for {
		n, readErr := f.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			_, _ = hasher.Write(chunk)
			if markerAt < 0 {
				combined := append(tail, chunk...)
				if idx := bytes.Index(combined, marker); idx >= 0 {
					markerAt = offset - int64(len(tail)) + int64(idx)
				}
				if len(combined) > overlap {
					tail = append(tail[:0], combined[len(combined)-overlap:]...)
				} else {
					tail = append(tail[:0], combined...)
				}
			}
			offset += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return Verification{}, fmt.Errorf("extractor: leyendo %s: %w", path, readErr)
		}
	}

	sum := hex.EncodeToString(hasher.Sum(nil))
	v := Verification{
		Path:               path,
		Size:               info.Size(),
		SHA256:             sum,
		MatchesRecommended: sum == RecommendedInstallerSHA256,
		Container:          ContainerUnknown,
		PayloadOffset:      markerAt,
		ChildPEOffset:      -1,
	}

	if markerAt >= 0 {
		v.Container = ContainerInstaller
		if off, ok := findChildPE(path, markerAt+int64(len(marker))); ok {
			v.ChildPEOffset = off
		}
	} else if sum == KnownAppSHA256 || sum == CompleteAppSHA256 {
		v.Container = ContainerTauriApp
	} else if startsWithMZ(path) {
		v.Container = ContainerPE
	}

	switch {
	case v.MatchesRecommended:
		v.Version = RecommendedVersion
	case v.Container == ContainerTauriApp:
		v.Version = RecommendedVersion
	default:
		v.Version = "desconocida"
		v.Warning = fmt.Sprintf("SHA-256 distinto al recomendado para %s (%s); posible incompatibilidad, continuar bajo tu responsabilidad", RecommendedVersion, RecommendedInstallerSHA256)
	}
	return v, nil
}

func startsWithMZ(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var b [2]byte
	if _, err := io.ReadFull(f, b[:]); err != nil {
		return false
	}
	return b[0] == 'M' && b[1] == 'Z'
}

func findChildPE(path string, start int64) (int64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return -1, false
	}
	defer f.Close()
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return -1, false
	}
	window := make([]byte, 1<<20)
	n, _ := f.Read(window)
	window = window[:n]
	for i := 0; i+1 < len(window); i++ {
		if window[i] == 'M' && window[i+1] == 'Z' {
			return start + int64(i), true
		}
	}
	return -1, false
}

// Asset es una entrada extraída del contenedor antes de escribirse en disco.
type Asset struct {
	Path       string
	Data       []byte
	Compressed bool
}

// AssetSource recorre los assets del contenedor. Next debe devolver io.EOF al
// terminar.
type AssetSource interface {
	Next(ctx context.Context) (Asset, error)
}

// BrotliDecoder descomprime un stream Brotli en memoria.
type BrotliDecoder interface {
	Decode(src []byte) ([]byte, error)
}

// AssetSink escribe un asset en el almacenamiento local (XDG/Android).
type AssetSink interface {
	PutAsset(ctx context.Context, relPath string, data []byte) error
}

// Pipeline conecta una fuente de assets, el decodificador Brotli y un sink.
type Pipeline struct {
	Source    AssetSource
	Decoder   BrotliDecoder
	Sink      AssetSink
	SkipFonts bool
	// KeepFont, si no es nil, exime ciertos .woff2 del SkipFonts para que el
	// sink los procese (p. ej. convertirlos al vuelo en app-font.ttf).
	KeepFont func(relPath string) bool
	// SkippedFonts y SkippedBytes acumulan los .woff2 omitidos por SkipFonts.
	SkippedFonts int
	SkippedBytes int64
}

// Run extrae todos los assets y devuelve cuántos escribió.
func (p *Pipeline) Run(ctx context.Context) (int, error) {
	if p.Source == nil {
		return 0, errors.New("extractor: source nil")
	}
	if p.Sink == nil {
		return 0, errors.New("extractor: sink nil")
	}
	written := 0
	for {
		asset, err := p.Source.Next(ctx)
		if errors.Is(err, io.EOF) {
			return written, nil
		}
		if err != nil {
			return written, err
		}
		if err := ctx.Err(); err != nil {
			return written, err
		}
		if p.SkipFonts && isSkippedFontPath(asset.Path) &&
			(p.KeepFont == nil || !p.KeepFont(asset.Path)) {
			size := int64(len(asset.Data))
			if asset.Compressed && p.Decoder != nil {
				if decoded, decErr := p.Decoder.Decode(asset.Data); decErr == nil {
					size = int64(len(decoded))
				}
			}
			p.SkippedFonts++
			p.SkippedBytes += size
			continue
		}
		data := asset.Data
		if asset.Compressed {
			if p.Decoder == nil {
				return written, ErrNoDecoder
			}
			data, err = p.Decoder.Decode(asset.Data)
			if err != nil {
				return written, fmt.Errorf("extractor: decodificando %s: %w", asset.Path, err)
			}
		}
		if err := p.Sink.PutAsset(ctx, asset.Path, data); err != nil {
			return written, err
		}
		written++
	}
}

func isSkippedFontPath(relPath string) bool {
	clean := cleanAssetRelPath(relPath)
	return strings.EqualFold(path.Ext(clean), ".woff2")
}

// DirSink escribe assets dentro de Root evitando path traversal.
type DirSink struct {
	Root string
}

// PutAsset implementa AssetSink.
func (s DirSink) PutAsset(ctx context.Context, relPath string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.Root == "" {
		return errors.New("extractor: DirSink con Root vacío")
	}
	clean := filepath.Clean(filepath.FromSlash(strings.TrimPrefix(relPath, "/")))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || filepath.IsAbs(clean) {
		return fmt.Errorf("extractor: ruta de asset inválida: %q", relPath)
	}
	rootAbs, err := filepath.Abs(s.Root)
	if err != nil {
		return err
	}
	target := filepath.Join(rootAbs, clean)
	if target != rootAbs && !strings.HasPrefix(target, rootAbs+string(filepath.Separator)) {
		return fmt.Errorf("extractor: ruta fuera de Root: %q", relPath)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("extractor: creando directorio: %w", err)
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		return fmt.Errorf("extractor: escribiendo %s: %w", target, err)
	}
	return nil
}

// Extractor orquesta BYO-EXE. Source/Decoder son inyectables para probar el
// pipeline aislado; sin inyección usa el extractor real NSIS+Brotli.
type Extractor struct {
	Source  func(ctx context.Context, installerPath string) (AssetSource, error)
	Decoder BrotliDecoder
	// SkipFonts omite los assets .woff2 (fuentes pesadas) al extraer.
	SkipFonts bool
	// LatinFont genera app-font.ttf (subconjunto ES/EN) a partir del .woff2
	// principal del locale ES/EN. Se escribe en assetsDir/fonts.
	LatinFont bool
	// LatinFontSources, si no está vacío, limita los .woff2 candidatos a esos
	// nombres (en orden de preferencia) en lugar de la lista por defecto.
	LatinFontSources []string
}

// Result resume una extracción.
type Result struct {
	Verification Verification
	Assets       int
	TotalBytes   int64
	SkippedFonts int
	SkippedBytes int64
	ManifestPath string
	Warnings     []string
	// LatinFontPath es la ruta de app-font.ttf si LatinFont se generó.
	LatinFontPath string
	// LatinFontBytes es el tamaño del .ttf generado.
	LatinFontBytes int64
	// LatinFontSource es el .woff2 del que salió el subconjunto.
	LatinFontSource string
}

// Extract valida el archivo aportado, advierte si el hash difiere de los
// conocidos y extrae los assets Brotli (y manifest.json) en assetsDir.
func (e *Extractor) Extract(ctx context.Context, installerPath, assetsDir string) (Result, error) {
	v, err := VerifyFile(installerPath)
	if err != nil {
		return Result{}, err
	}
	res := Result{Verification: v}
	if assetsDir == "" {
		return res, errors.New("extractor: directorio de assets vacío")
	}
	var (
		src     AssetSource
		cleanup func()
	)
	if e != nil && e.Source != nil {
		src, err = e.Source(ctx, installerPath)
	} else {
		src, cleanup, err = openDefaultSource(ctx, installerPath, v, &res)
	}
	if cleanup != nil {
		defer cleanup()
	}
	if err != nil {
		return res, err
	}
	if src == nil {
		return res, errors.New("extractor: fuente de assets nil")
	}
	var dec BrotliDecoder = brotliDecoder{}
	if e != nil && e.Decoder != nil {
		dec = e.Decoder
	}
	sink := &manifestSink{dir: DirSink{Root: assetsDir}}
	var sinkIface AssetSink = sink
	var latinSink *latinFontSink
	var keepFont func(string) bool
	if e != nil && e.LatinFont && e.SkipFonts {
		// Con -skip-fonts no se guardan los .woff2, así que el latino se
		// convierte al vuelo desde el stream en lugar de leerse de disco.
		sources := e.LatinFontSources
		if len(sources) == 0 {
			sources = fontsubset.DefaultWoff2Candidates
		}
		latinSink = &latinFontSink{AssetSink: sink, sources: sources}
		sinkIface = latinSink
		keepFont = func(relPath string) bool { return isLatinCandidate(relPath, sources) }
	}
	pipe := &Pipeline{Source: src, Decoder: dec, Sink: sinkIface, SkipFonts: e != nil && e.SkipFonts, KeepFont: keepFont}
	n, runErr := pipe.Run(ctx)
	res.Assets = n
	res.TotalBytes = sink.bytes
	res.SkippedFonts = pipe.SkippedFonts
	res.SkippedBytes = pipe.SkippedBytes
	sink.skippedFonts = pipe.SkippedFonts
	sink.skippedBytes = pipe.SkippedBytes
	if w, ok := src.(interface{ Warnings() []string }); ok {
		res.Warnings = append(res.Warnings, w.Warnings()...)
	}
	if runErr != nil {
		return res, runErr
	}
	if n == 0 {
		return res, errors.New("extractor: no se extrajo ningún asset")
	}
	if latinSink != nil {
		latinSink.finish(&res)
	} else if e != nil && e.LatinFont {
		path, size, source, err := buildLatinFont(assetsDir, e.LatinFontSources)
		if err != nil {
			res.Warnings = append(res.Warnings, "fuente latina no generada: "+err.Error())
		} else {
			res.LatinFontPath = path
			res.LatinFontBytes = size
			res.LatinFontSource = source
		}
	}
	if err := sink.write(ctx, v.Version); err != nil {
		return res, err
	}
	res.TotalBytes += int64(sink.manifestSize)
	res.ManifestPath = filepath.Join(assetsDir, manifestFileName)
	return res, nil
}

func openDefaultSource(ctx context.Context, inputPath string, v Verification, res *Result) (AssetSource, func(), error) {
	if v.Container == ContainerInstaller {
		if v.ChildPEOffset < 0 {
			return nil, nil, errors.New("extractor: instalador sin hijo PE NSIS localizable tras ENDWUWAPAYLOAD")
		}
		tmp, err := os.CreateTemp("", "wuwa-tappo-any-app-*.exe")
		if err != nil {
			return nil, nil, fmt.Errorf("extractor: creando app temporal: %w", err)
		}
		tmpName := tmp.Name()
		cleanup := func() {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
		appSHA, appSize, err := extractAppFromNSIS(ctx, inputPath, v.ChildPEOffset, tmp)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		if err := validatePEHeader(tmp, appSize); err != nil {
			cleanup()
			return nil, nil, err
		}
		if appSHA != CompleteAppSHA256 && appSHA != KnownAppSHA256 {
			res.Warnings = append(res.Warnings, fmt.Sprintf(
				"la app extraída tiene SHA-256 %s, distinto de los hashes conocidos de %s; posible incompatibilidad",
				appSHA, RecommendedVersion))
		}
		src, err := openAppAssetSource(ctx, tmp, appSize)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		return src, cleanup, nil
	}
	if v.Container == ContainerTauriApp || v.Container == ContainerPE || startsWithMZ(inputPath) {
		f, err := os.Open(inputPath)
		if err != nil {
			return nil, nil, fmt.Errorf("extractor: abriendo app: %w", err)
		}
		st, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return nil, nil, err
		}
		if st.IsDir() {
			_ = f.Close()
			return nil, nil, errors.New("extractor: la app es un directorio")
		}
		src, err := openAppAssetSource(ctx, f, st.Size())
		if err != nil {
			_ = f.Close()
			return nil, nil, err
		}
		return src, func() { _ = f.Close() }, nil
	}
	return nil, nil, fmt.Errorf("extractor: contenedor desconocido en %s", inputPath)
}

// openAppAssetSource elige la tabla de assets como ruta principal y el escaneo
// secuencial como respaldo para apps truncadas.
func openAppAssetSource(ctx context.Context, f *os.File, size int64) (AssetSource, error) {
	pe, err := parsePE(f, 0, size)
	if err != nil {
		return nil, err
	}
	recs, ok, err := locateAssetTable(ctx, f, pe, size)
	if err != nil {
		return nil, err
	}
	if ok && len(recs) > 0 {
		return &assetTableSource{f: f, records: recs}, nil
	}
	cands, err := scanFallbackCandidates(ctx, f, pe, size)
	if err != nil {
		return nil, err
	}
	if len(cands) == 0 {
		return nil, errors.New("extractor: no se encontraron assets en la app")
	}
	return &fallbackAssetSource{f: f, candidates: cands}, nil
}
