package extractor

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/k4wai1/wuwa-tappo-any/internal/fontsubset"
)

// LatinFontDir es el subdirectorio de assets donde se escribe app-font.ttf.
const LatinFontDir = "fonts"

// latinFontSink intercepta el .woff2 principal del locale ES/EN durante la
// extracción: en lugar de escribirlo en disco, lo convierte al vuelo en
// app-font.ttf. Así -extract-latin-font y -skip-fonts pueden usarse juntos
// sin guardar los .woff2 pesados. El resto de .woff2 se omite.
type latinFontSink struct {
	AssetSink
	sources []string
	path    string
	size    int64
	source  string
	err     error
}

// isLatinCandidate indica si relPath es un .woff2 latino candidato.
func isLatinCandidate(relPath string, sources []string) bool {
	base := path.Base(cleanAssetRelPath(relPath))
	for _, prefix := range sources {
		if strings.HasPrefix(base, prefix) {
			return true
		}
	}
	return false
}

func (s *latinFontSink) PutAsset(ctx context.Context, relPath string, data []byte) error {
	if !isSkippedFontPath(relPath) {
		return s.AssetSink.PutAsset(ctx, relPath, data)
	}
	// Con SkipFonts activo ningún .woff2 se guarda: se intenta convertir el
	// candidato latino (probando el siguiente si uno falla, p. ej. CFF) y el
	// resto se omite; el Pipeline ya contabiliza los omitidos.
	if s.path != "" || !isLatinCandidate(relPath, s.sources) {
		return nil
	}
	dir := s.latinDir()
	res, err := fontsubset.Subset(data, fontsubset.Options{})
	if err != nil {
		s.err = err
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		s.err = err
		return nil
	}
	target := filepath.Join(dir, fontsubset.FileName)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, res.TTF, 0o600); err != nil {
		s.err = err
		return nil
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		s.err = err
		return nil
	}
	s.path = target
	s.size = int64(len(res.TTF))
	s.source = path.Base(cleanAssetRelPath(relPath))
	s.err = nil
	return nil
}

// latinDir es <assetsDir>/fonts; se resuelve con el Role del DirSink interno.
func (s *latinFontSink) latinDir() string {
	if d, ok := s.AssetSink.(*manifestSink); ok {
		return filepath.Join(d.dir.Root, LatinFontDir)
	}
	return LatinFontDir
}

// finish informa el resultado del .ttf en el Result.
func (s *latinFontSink) finish(res *Result) {
	if s.path != "" {
		res.LatinFontPath = s.path
		res.LatinFontBytes = s.size
		res.LatinFontSource = s.source
	} else if s.err != nil {
		res.Warnings = append(res.Warnings, "fuente latina no generada: "+s.err.Error())
	}
}

// buildLatinFont busca el .woff2 principal del locale ES/EN entre los assets
// ya extraídos y genera <assetsDir>/fonts/app-font.ttf con sólo los glifos
// ES/EN. No incluye ninguna fuente en el repo: transforma el archivo del
// usuario.
func buildLatinFont(assetsDir string, sources []string) (path string, size int64, source string, err error) {
	woff2, err := fontsubset.FindWoff2(assetsDir, sources)
	if err != nil {
		return "", 0, "", err
	}
	if woff2 == "" {
		return "", 0, "", fontsubset.ErrNotWOFF2
	}
	path, size, _, err = fontsubset.BuildFile(woff2, filepath.Join(assetsDir, LatinFontDir))
	if err != nil {
		return "", 0, "", err
	}
	return path, size, filepath.Base(woff2), nil
}
