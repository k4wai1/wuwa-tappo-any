package extractor

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/andybalholm/brotli"
)

const (
	maxAssetCompressed = 64 << 20
	maxAssetDecoded    = 64 << 20
	maxAssetPathLen    = 512
	tableRecordSize    = 16
)

var knownAssetExt = map[string]bool{
	"png": true, "jpg": true, "jpeg": true, "webp": true, "gif": true,
	"svg": true, "ico": true, "woff": true, "woff2": true, "ttf": true,
	"otf": true, "eot": true, "css": true, "js": true, "mjs": true,
	"json": true, "html": true, "htm": true, "txt": true, "wasm": true,
	"map": true, "ts": true, "tsx": true, "jsx": true, "xml": true,
	"mp3": true, "ogg": true, "wav": true, "mp4": true, "webm": true,
	"avif": true, "bmp": true,
}

// brotliDecoder implementa BrotliDecoder con Brotli puro en Go.
type brotliDecoder struct{}

// Decode descomprime un stream Brotli. Si hay bytes sobrantes o el stream está
// truncado devuelve error (no se aceptan streams parciales).
func (brotliDecoder) Decode(src []byte) ([]byte, error) {
	r := brotli.NewReader(bytes.NewReader(src))
	out, err := io.ReadAll(io.LimitReader(r, maxAssetDecoded+1))
	if err != nil {
		return nil, err
	}
	if len(out) > maxAssetDecoded {
		return nil, fmt.Errorf("asset descomprimido excede %d bytes", maxAssetDecoded)
	}
	return out, nil
}

func isAllowedPathByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') || b == '_' || b == '.' || b == '/' || b == '-'
}

// isAssetPath valida rutas de asset extraídas del binario: raíz absoluta,
// sin traversal, caracteres seguros y extensión conocida.
func isAssetPath(p []byte) bool {
	if len(p) < 2 || len(p) > maxAssetPathLen || p[0] != '/' {
		return false
	}
	for _, b := range p {
		if !isAllowedPathByte(b) {
			return false
		}
	}
	for _, seg := range strings.Split(string(p[1:]), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	last := p[bytes.LastIndexByte(p, '/')+1:]
	dot := bytes.LastIndexByte(last, '.')
	if dot <= 0 || dot == len(last)-1 {
		return false
	}
	ext := strings.ToLower(string(last[dot+1:]))
	return knownAssetExt[ext]
}

type tableEntry struct {
	fileOff int64
	length  uint32
}

type assetRecord struct {
	path     string
	dataOff  int64
	compSize uint32
}

// locateAssetTable busca el array de fat pointers (ptr u64, len u32, pad u32)
// que describe los slices [ruta][stream Brotli] contiguos en .rdata.
func locateAssetTable(ctx context.Context, f *os.File, pe *peInfo, fileSize int64) ([]assetRecord, bool, error) {
	if pe == nil || fileSize < int64(tableRecordSize) {
		return nil, false, nil
	}
	const chunk = 1 << 20
	const extra = 64
	buf := make([]byte, chunk+extra)
	pos := int64(0)
	for pos+tableRecordSize <= fileSize {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		n := int64(len(buf))
		if pos+n > fileSize {
			n = fileSize - pos
		}
		readN, err := f.ReadAt(buf[:n], pos)
		if readN <= 0 {
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, false, err
			}
			break
		}
		data := buf[:readN]
		for off := 0; off+tableRecordSize <= len(data) && int64(off) < chunk; off += 8 {
			if !looksLikeTableRecord(data[off:]) {
				continue
			}
			tableOff := pos + int64(off)
			recs, ok, err := validateTableAt(ctx, f, pe, fileSize, tableOff)
			if err != nil {
				return nil, false, err
			}
			if ok {
				return recs, true, nil
			}
		}
		if pos+chunk >= fileSize {
			break
		}
		pos += chunk
	}
	return nil, false, nil
}

func looksLikeTableRecord(b []byte) bool {
	if len(b) < tableRecordSize {
		return false
	}
	if binary.LittleEndian.Uint32(b[12:16]) != 0 {
		return false
	}
	ln := binary.LittleEndian.Uint32(b[8:12])
	if ln < 2 || ln > maxAssetPathLen {
		return false
	}
	ptr := binary.LittleEndian.Uint64(b[0:8])
	return ptr != 0
}

func validateTableAt(ctx context.Context, f *os.File, pe *peInfo, fileSize, tableOff int64) ([]assetRecord, bool, error) {
	const maxEntries = 1 << 18
	type rawEntry struct {
		fileOff int64
		length  uint32
	}
	var raw []rawEntry
	curPtr := uint64(0)
	curFile := int64(0)
	for i := 0; i < maxEntries; i++ {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		var rec [tableRecordSize]byte
		if _, err := f.ReadAt(rec[:], tableOff+int64(i*tableRecordSize)); err != nil {
			break
		}
		if binary.LittleEndian.Uint32(rec[12:16]) != 0 {
			break
		}
		ln := binary.LittleEndian.Uint32(rec[8:12])
		if ln == 0 || ln > maxAssetCompressed+maxAssetPathLen {
			break
		}
		if i == 0 {
			if ln > maxAssetPathLen {
				break
			}
			ptr := binary.LittleEndian.Uint64(rec[0:8])
			fo, ok := mapPtrValue(pe, ptr)
			if !ok || fo+int64(ln) > fileSize {
				break
			}
			pbytes := make([]byte, ln)
			if _, err := f.ReadAt(pbytes, fo); err != nil {
				break
			}
			if !isAssetPath(pbytes) {
				break
			}
			raw = append(raw, rawEntry{fileOff: fo, length: ln})
			curPtr = ptr + uint64(ln)
			curFile = fo + int64(ln)
			continue
		}
		ptr := binary.LittleEndian.Uint64(rec[0:8])
		if ptr != curPtr {
			break
		}
		fo, ok := mapPtrValue(pe, ptr)
		if !ok || fo != curFile || fo+int64(ln) > fileSize {
			break
		}
		if i%2 == 0 {
			if ln > maxAssetPathLen {
				break
			}
			pbytes := make([]byte, ln)
			if _, err := f.ReadAt(pbytes, fo); err != nil {
				break
			}
			if !isAssetPath(pbytes) {
				break
			}
		}
		raw = append(raw, rawEntry{fileOff: fo, length: ln})
		curPtr = ptr + uint64(ln)
		curFile = fo + int64(ln)
	}
	pairs := len(raw) / 2
	if pairs == 0 {
		return nil, false, nil
	}
	raw = raw[:pairs*2]
	recs := make([]assetRecord, 0, pairs)
	for i := 0; i < pairs; i++ {
		p := raw[i*2]
		d := raw[i*2+1]
		pbytes := make([]byte, p.length)
		if _, err := f.ReadAt(pbytes, p.fileOff); err != nil {
			return nil, false, nil
		}
		if !isAssetPath(pbytes) {
			return nil, false, nil
		}
		recs = append(recs, assetRecord{
			path:     string(pbytes),
			dataOff:  d.fileOff,
			compSize: d.length,
		})
	}
	// Validar el primer stream Brotli para descartar falsos positivos.
	first := recs[0]
	cr := io.NewSectionReader(f, first.dataOff, int64(first.compSize))
	if _, err := io.Copy(io.Discard, io.LimitReader(brotli.NewReader(cr), maxAssetDecoded+1)); err != nil {
		return nil, false, nil
	}
	return recs, true, nil
}

func mapPtrValue(pe *peInfo, ptr uint64) (int64, bool) {
	if pe == nil || ptr < pe.ImageBase {
		return 0, false
	}
	return pe.fileOffset(ptr - pe.ImageBase)
}

// assetTableSource recorre las entradas de la tabla de assets de la app.
type assetTableSource struct {
	f       *os.File
	records []assetRecord
	idx     int
}

func (s *assetTableSource) Next(ctx context.Context) (Asset, error) {
	if err := ctx.Err(); err != nil {
		return Asset{}, err
	}
	if s.idx >= len(s.records) {
		return Asset{}, io.EOF
	}
	rec := s.records[s.idx]
	s.idx++
	buf := make([]byte, int(rec.compSize))
	if _, err := s.f.ReadAt(buf, rec.dataOff); err != nil {
		return Asset{}, fmt.Errorf("extractor: leyendo stream de %s: %w", rec.path, err)
	}
	return Asset{Path: rec.path, Data: buf, Compressed: true}, nil
}

type pathCandidate struct {
	path      string
	pathOff   int64
	dataStart int64
	dataEnd   int64
}

// scanFallbackCandidates busca rutas de asset en .rdata para apps truncadas o
// sin tabla de punteros, y delimita cada stream con la siguiente ruta.
func scanFallbackCandidates(ctx context.Context, f *os.File, pe *peInfo, fileSize int64) ([]pathCandidate, error) {
	var ranges [][2]int64
	for _, s := range pe.Sections {
		if s.Name == ".rdata" {
			if a, b, ok := pe.rawRange(s); ok {
				ranges = append(ranges, [2]int64{a, b})
			}
		}
	}
	if len(ranges) == 0 {
		ranges = pe.rdataRanges()
	}
	const chunk = 1 << 20
	buf := make([]byte, chunk+maxAssetPathLen+2)
	var all []pathCandidate
	for _, rg := range ranges {
		start, end := rg[0], rg[1]
		if end > fileSize {
			end = fileSize
		}
		for pos := start; pos < end; {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			n := int64(len(buf))
			if pos+n > end {
				n = end - pos
			}
			readN, err := f.ReadAt(buf[:n], pos)
			if readN <= 0 {
				if err != nil && !errors.Is(err, io.EOF) {
					return nil, err
				}
				break
			}
			data := buf[:readN]
			limit := chunk
			if limit > len(data) {
				limit = len(data)
			}
			for i := 0; i < limit; i++ {
				if data[i] != '/' {
					continue
				}
				j := i + 1
				for j < len(data) && j-i <= maxAssetPathLen && isAllowedPathByte(data[j]) {
					j++
				}
				if j-i < 2 {
					continue
				}
				cand := data[i:j]
				if !isAssetPath(cand) {
					continue
				}
				all = append(all, pathCandidate{
					path:      string(cand),
					pathOff:   pos + int64(i),
					dataStart: pos + int64(j),
				})
				// Saltar el resto de la ruta para no detectar sufijos tras
				// barras internas (p. ej. /assets/x.png -> /x.png).
				i = j - 1
			}
			if pos+chunk >= end {
				break
			}
			pos += chunk
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].pathOff < all[j].pathOff })
	// Deduplicar offsets (por si hubiera rangos solapados) y asignar fin.
	uniq := all[:0]
	for _, c := range all {
		if len(uniq) > 0 && uniq[len(uniq)-1].pathOff == c.pathOff {
			continue
		}
		uniq = append(uniq, c)
	}
	all = uniq
	rangeEnd := func(pathOff int64) int64 {
		for _, rg := range ranges {
			e := rg[1]
			if e > fileSize {
				e = fileSize
			}
			if pathOff >= rg[0] && pathOff < e {
				return e
			}
		}
		return fileSize
	}
	for i := range all {
		if i+1 < len(all) && all[i+1].pathOff > all[i].dataStart {
			all[i].dataEnd = all[i+1].pathOff
		} else {
			all[i].dataEnd = rangeEnd(all[i].pathOff)
		}
	}
	return all, nil
}

// fallbackAssetSource decodifica sobre la marcha los candidatos encontrados
// por escaneo; los streams incompletos (app truncada) se omiten y se avisa.
type fallbackAssetSource struct {
	f          *os.File
	candidates []pathCandidate
	idx        int
	failures   int
}

func (s *fallbackAssetSource) Next(ctx context.Context) (Asset, error) {
	for s.idx < len(s.candidates) {
		if err := ctx.Err(); err != nil {
			return Asset{}, err
		}
		c := s.candidates[s.idx]
		s.idx++
		if c.dataEnd <= c.dataStart {
			s.failures++
			continue
		}
		sr := io.NewSectionReader(s.f, c.dataStart, c.dataEnd-c.dataStart)
		data, err := io.ReadAll(io.LimitReader(brotli.NewReader(sr), maxAssetDecoded+1))
		if err != nil || len(data) > maxAssetDecoded {
			s.failures++
			continue
		}
		return Asset{Path: c.path, Data: data, Compressed: false}, nil
	}
	return Asset{}, io.EOF
}

func (s *fallbackAssetSource) Warnings() []string {
	if s.failures == 0 {
		return nil
	}
	return []string{fmt.Sprintf("app sin tabla de assets o truncada: %d streams incompletos omitidos", s.failures)}
}
