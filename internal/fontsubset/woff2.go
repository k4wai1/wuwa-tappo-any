// Package fontsubset convierte fuentes WOFF2 a TTF con un subconjunto de
// glifos (ES/EN) en Go puro: descompresión Brotli, reconstrucción del
// transform de `glyf`/`loca` de WOFF2 y reempaquetado sfnt. No incluye
// ninguna fuente propietaria: sólo transforma el archivo aportado por el
// usuario en tiempo de ejecución.
package fontsubset

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/andybalholm/brotli"
)

// ErrNotWOFF2 indica que el archivo no es un WOFF2.
var ErrNotWOFF2 = errors.New("fontsubset: no es un WOFF2 (falta firma wOF2)")

// ErrUnsupported indica un formato de fuente no soportado por el subsetting.
var ErrUnsupported = errors.New("fontsubset: formato de fuente no soportado")

// woff2KnownTags es la tabla de tags conocidos del directorio WOFF2 (§4).
var woff2KnownTags = [...]string{
	"cmap", "head", "hhea", "hmtx", "maxp", "name", "OS/2", "post",
	"cvt ", "fpgm", "glyf", "loca", "prep", "CFF ", "VORG", "EBDT",
	"EBLC", "gasp", "hdmx", "kern", "LTSH", "PCLT", "VDMX", "vhea",
	"vmtx", "BASE", "GDEF", "GPOS", "GSUB", "EBSC", "JSTF", "MATH",
	"CBDT", "CBLC", "COLR", "CPAL", "SVG ", "sbix", "acnt", "avar",
	"bdat", "bloc", "bsln", "cvar", "fdsc", "feat", "fmtx", "fvar",
	"gvar", "hsty", "just", "lcar", "mort", "morx", "opbd", "prop",
	"trak", "Zapf", "Silf", "Glat", "Gloc", "Feat", "Sill",
}

// sfnt es una fuente en formato sfnt (TTF/OTF) como conjunto de tablas.
type sfnt struct {
	version uint32
	tables  map[string][]byte
}

func be16(b []byte) uint16 { return binary.BigEndian.Uint16(b) }
func be32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }

func readBase128(r *bytes.Reader) (uint32, error) {
	var v uint32
	for i := 0; i < 5; i++ {
		c, err := r.ReadByte()
		if err != nil {
			return 0, fmt.Errorf("fontsubset: base128 truncado: %w", err)
		}
		if i == 0 && c == 0x80 {
			return 0, errors.New("fontsubset: base128 con ceros a la izquierda")
		}
		if v&0xFE000000 != 0 {
			return 0, errors.New("fontsubset: base128 desbordado")
		}
		v = (v << 7) | uint32(c&0x7F)
		if c&0x80 == 0 {
			return v, nil
		}
	}
	return 0, errors.New("fontsubset: base128 demasiado largo")
}

type woff2Entry struct {
	tag        string
	origLength int
	transform  int
	length     int
}

// parseWOFF2 descomprime un WOFF2 y reconstruye sus tablas (incluido el
// transform de glyf/loca) en un sfnt listo para subsetting.
func parseWOFF2(data []byte) (*sfnt, error) {
	if len(data) < 48 || string(data[:4]) != "wOF2" {
		return nil, ErrNotWOFF2
	}
	flavor := be32(data[4:8])
	length := be32(data[8:12])
	numTables := int(be16(data[12:14]))
	totalCompressedSize := int(be32(data[20:24]))
	if int(length) != len(data) {
		return nil, fmt.Errorf("fontsubset: tamaño WOFF2 declarado %d != real %d", length, len(data))
	}

	r := bytes.NewReader(data[48:])
	entries := make([]woff2Entry, 0, numTables)
	for i := 0; i < numTables; i++ {
		flags, err := r.ReadByte()
		if err != nil {
			return nil, fmt.Errorf("fontsubset: directorio WOFF2 truncado: %w", err)
		}
		e := woff2Entry{transform: int(flags >> 6)}
		tagIdx := int(flags & 0x3F)
		if tagIdx == 0x3F {
			var raw [4]byte
			if _, err := io.ReadFull(r, raw[:]); err != nil {
				return nil, fmt.Errorf("fontsubset: tag WOFF2 truncado: %w", err)
			}
			e.tag = string(raw[:])
		} else {
			if tagIdx >= len(woff2KnownTags) {
				return nil, fmt.Errorf("fontsubset: tag WOFF2 desconocido %d", tagIdx)
			}
			e.tag = woff2KnownTags[tagIdx]
		}
		orig, err := readBase128(r)
		if err != nil {
			return nil, err
		}
		e.origLength = int(orig)
		e.length = e.origLength
		transformed := e.transform != 0
		if e.tag == "glyf" || e.tag == "loca" {
			// En glyf/loca el transform version 3 es el nulo.
			transformed = e.transform != 3
		}
		if transformed {
			tl, err := readBase128(r)
			if err != nil {
				return nil, err
			}
			e.length = int(tl)
		}
		entries = append(entries, e)
	}

	comp := make([]byte, totalCompressedSize)
	if _, err := io.ReadFull(r, comp); err != nil {
		return nil, fmt.Errorf("fontsubset: datos comprimidos truncados: %w", err)
	}
	raw, err := io.ReadAll(brotli.NewReader(bytes.NewReader(comp)))
	if err != nil {
		return nil, fmt.Errorf("fontsubset: brotli inválido: %w", err)
	}
	out := &sfnt{version: flavor, tables: make(map[string][]byte, numTables)}
	off := 0
	for _, e := range entries {
		if off+e.length > len(raw) {
			return nil, fmt.Errorf("fontsubset: tabla %q fuera de los datos descomprimidos", e.tag)
		}
		out.tables[e.tag] = raw[off : off+e.length]
		off += e.length
	}

	glyfTransform, hmtxTransform, locaTransform := 3, 0, 3
	for _, e := range entries {
		switch e.tag {
		case "glyf":
			glyfTransform = e.transform
		case "loca":
			locaTransform = e.transform
		case "hmtx":
			hmtxTransform = e.transform
		}
	}
	if glyfTransform != 3 {
		if locaTransform != 3 && locaTransform != glyfTransform {
			return nil, fmt.Errorf("fontsubset: transform loca %d incoherente con glyf %d", locaTransform, glyfTransform)
		}
		glyfData, locaData, indexFormat, err := reconstructGlyf(out.tables["glyf"])
		if err != nil {
			return nil, err
		}
		out.tables["glyf"] = glyfData
		out.tables["loca"] = locaData
		if head, ok := out.tables["head"]; ok && len(head) >= 52 {
			h := append([]byte(nil), head...)
			binary.BigEndian.PutUint16(h[50:52], indexFormat)
			out.tables["head"] = h
		}
	}
	if hmtxTransform != 0 {
		return nil, fmt.Errorf("%w: hmtx transformado en WOFF2", ErrUnsupported)
	}
	return out, nil
}

// transformStreams agrupa los sub-streams del transform glyf de WOFF2.
type transformStreams struct {
	nContour  []byte
	nPoints   []byte
	flags     []byte
	glyph     []byte
	composite []byte
	bboxData  []byte
	bboxBits  []byte
	instr     []byte
	overlap   []byte
	numGlyphs int
}

func (s *transformStreams) hasBBox(gid int) bool {
	idx := gid >> 3
	if idx >= len(s.bboxBits) {
		return false
	}
	return s.bboxBits[idx]&(0x80>>uint(gid&7)) != 0
}

func (s *transformStreams) overlapSet(gid int) bool {
	idx := gid >> 3
	if idx >= len(s.overlap) {
		return false
	}
	return s.overlap[idx]&(0x80>>uint(gid&7)) != 0
}

// reconstructGlyf deshace el transform de glyf/loca del WOFF2 (§5.1) y
// devuelve la tabla glyf estándar, la loca y el indexFormat.
func reconstructGlyf(data []byte) (glyfOut, locaOut []byte, indexFormat uint16, err error) {
	if len(data) < 36 {
		return nil, nil, 0, errors.New("fontsubset: transform glyf truncado")
	}
	if be16(data[0:2]) != 0 {
		return nil, nil, 0, fmt.Errorf("fontsubset: versión de transform glyf %d no soportada", be16(data[0:2]))
	}
	optionFlags := be16(data[2:4])
	numGlyphs := int(be16(data[4:6]))
	indexFormat = be16(data[6:8])
	pos := 36
	sizes := make([]int, 7)
	for i := 0; i < 7; i++ {
		sizes[i] = int(be32(data[8+4*i : 12+4*i]))
		if sizes[i] < 0 || pos+sizes[i] > len(data) {
			return nil, nil, 0, errors.New("fontsubset: streams glyf truncados")
		}
		pos += sizes[i]
	}
	if optionFlags&0x0001 != 0 {
		n := (numGlyphs + 7) >> 3
		if pos+n > len(data) {
			return nil, nil, 0, errors.New("fontsubset: overlap bitmap truncado")
		}
		pos += n
	}
	if pos != len(data) {
		return nil, nil, 0, fmt.Errorf("fontsubset: tamaño de transform glyf inesperado (%d != %d)", pos, len(data))
	}
	off := 36
	take := func(n int) []byte {
		s := data[off : off+n]
		off += n
		return s
	}
	st := &transformStreams{
		nContour:  take(sizes[0]),
		nPoints:   take(sizes[1]),
		flags:     take(sizes[2]),
		glyph:     take(sizes[3]),
		composite: take(sizes[4]),
		numGlyphs: numGlyphs,
	}
	bboxStream := take(sizes[5])
	st.instr = take(sizes[6])
	if optionFlags&0x0001 != 0 {
		st.overlap = take((numGlyphs + 7) >> 3)
	}
	bboxBitmapSize := ((numGlyphs + 31) >> 5) << 2
	if len(bboxStream) < bboxBitmapSize {
		return nil, nil, 0, errors.New("fontsubset: bboxStream truncado")
	}
	st.bboxBits = bboxStream[:bboxBitmapSize]
	st.bboxData = bboxStream[bboxBitmapSize:]

	glyfOut = make([]byte, 0, len(data)*3)
	offsets := make([]uint32, 0, numGlyphs+1)
	offsets = append(offsets, 0)
	pad := 4
	if indexFormat == 0 {
		pad = 2
	}
	for gid := 0; gid < numGlyphs; gid++ {
		if len(st.nContour) < 2 {
			return nil, nil, 0, errors.New("fontsubset: nContourStream truncado")
		}
		nc := int16(be16(st.nContour[:2]))
		st.nContour = st.nContour[2:]
		var g []byte
		switch {
		case nc == 0:
			// glifo vacío: sin bytes
		case nc > 0:
			g, err = st.decodeSimple(gid, int(nc))
		default:
			g, err = st.decodeComposite(gid)
		}
		if err != nil {
			return nil, nil, 0, fmt.Errorf("fontsubset: glyf gid %d: %w", gid, err)
		}
		glyfOut = append(glyfOut, g...)
		for len(glyfOut)%pad != 0 {
			glyfOut = append(glyfOut, 0)
		}
		offsets = append(offsets, uint32(len(glyfOut)))
	}
	if indexFormat != 0 && indexFormat != 1 {
		return nil, nil, 0, fmt.Errorf("fontsubset: indexFormat %d inválido", indexFormat)
	}
	if indexFormat == 0 {
		if offsets[len(offsets)-1] > 0x1FFFE {
			return nil, nil, 0, errors.New("fontsubset: loca corta con offsets > 0x1FFFE")
		}
		locaOut = make([]byte, 2*len(offsets))
		for i, o := range offsets {
			binary.BigEndian.PutUint16(locaOut[2*i:], uint16(o/2))
		}
	} else {
		locaOut = make([]byte, 4*len(offsets))
		for i, o := range offsets {
			binary.BigEndian.PutUint32(locaOut[4*i:], o)
		}
	}
	return glyfOut, locaOut, indexFormat, nil
}

func (s *transformStreams) takeBBox(gid int) ([]int16, error) {
	if !s.hasBBox(gid) {
		return nil, nil
	}
	if len(s.bboxData) < 8 {
		return nil, errors.New("fontsubset: bboxData truncado")
	}
	b := s.bboxData[:8]
	s.bboxData = s.bboxData[8:]
	return []int16{int16(be16(b[0:2])), int16(be16(b[2:4])), int16(be16(b[4:6])), int16(be16(b[6:8]))}, nil
}

func (s *transformStreams) decodeSimple(gid, nc int) ([]byte, error) {
	endPts := make([]uint16, nc)
	last := -1
	for i := 0; i < nc; i++ {
		v, err := unpack255UShort(&s.nPoints)
		if err != nil {
			return nil, err
		}
		last += v
		endPts[i] = uint16(last)
	}
	total := last + 1
	if len(s.flags) < total {
		return nil, errors.New("fontsubset: flagStream truncado")
	}
	flagBytes := s.flags[:total]
	s.flags = s.flags[total:]

	xs := make([]int32, total)
	ys := make([]int32, total)
	onCurve := make([]bool, total)
	var x, y int32
	for p := 0; p < total; p++ {
		f := int(flagBytes[p])
		onCurve[p] = f>>7 == 0
		f &= 0x7F
		var dx, dy int32
		need := 1
		switch {
		case f < 10:
			need = 1
		case f < 20:
			need = 1
		case f < 84:
			need = 1
		case f < 120:
			need = 2
		case f < 124:
			need = 3
		default:
			need = 4
		}
		if len(s.glyph) < need {
			return nil, errors.New("fontsubset: glyphStream truncado")
		}
		switch {
		case f < 10:
			dy = withSign(f, int32((f&14)<<7)+int32(s.glyph[0]))
		case f < 20:
			dx = withSign(f, int32(((f-10)&14)<<7)+int32(s.glyph[0]))
		case f < 84:
			b0 := f - 20
			b1 := s.glyph[0]
			dx = withSign(f, 1+int32(b0&0x30)+int32(b1>>4))
			dy = withSign(f>>1, 1+int32((b0&0x0C)<<2)+int32(b1&0x0F))
		case f < 120:
			b0 := f - 84
			dx = withSign(f, 1+int32((b0/12)<<8)+int32(s.glyph[0]))
			dy = withSign(f>>1, 1+int32(((b0%12)>>2)<<8)+int32(s.glyph[1]))
		case f < 124:
			b2 := s.glyph[1]
			dx = withSign(f, int32(s.glyph[0])<<4+int32(b2>>4))
			dy = withSign(f>>1, int32(b2&0x0F)<<8+int32(s.glyph[2]))
		default:
			dx = withSign(f, int32(s.glyph[0])<<8+int32(s.glyph[1]))
			dy = withSign(f>>1, int32(s.glyph[2])<<8+int32(s.glyph[3]))
		}
		s.glyph = s.glyph[need:]
		x += dx
		y += dy
		xs[p] = x
		ys[p] = y
	}

	instrLen, err := unpack255UShort(&s.glyph)
	if err != nil {
		return nil, err
	}
	if len(s.instr) < instrLen {
		return nil, errors.New("fontsubset: instructionStream truncado")
	}
	instr := s.instr[:instrLen]
	s.instr = s.instr[instrLen:]

	bbox, err := s.takeBBox(gid)
	if err != nil {
		return nil, err
	}
	return encodeSimpleGlyph(endPts, xs, ys, onCurve, s.overlapSet(gid), instr, bbox), nil
}

func (s *transformStreams) decodeComposite(gid int) ([]byte, error) {
	comp := s.composite
	var components []byte
	hasInstr := false
	for {
		if len(comp) < 4 {
			return nil, errors.New("fontsubset: compositeStream truncado")
		}
		flags := be16(comp[:2])
		components = append(components, comp[:4]...)
		comp = comp[4:]
		argLen := 2
		if flags&0x0001 != 0 {
			argLen = 4
		}
		if flags&0x0008 != 0 {
			argLen += 2
		} else if flags&0x0040 != 0 {
			argLen += 4
		} else if flags&0x0080 != 0 {
			argLen += 8
		}
		if len(comp) < argLen {
			return nil, errors.New("fontsubset: compositeStream truncado")
		}
		components = append(components, comp[:argLen]...)
		comp = comp[argLen:]
		if flags&0x0100 != 0 {
			hasInstr = true
		}
		if flags&0x0020 == 0 {
			break
		}
	}
	s.composite = comp
	if hasInstr {
		n, err := unpack255UShort(&s.glyph)
		if err != nil {
			return nil, err
		}
		if len(s.instr) < n {
			return nil, errors.New("fontsubset: instructionStream truncado")
		}
		components = append(components, byte(n>>8), byte(n))
		components = append(components, s.instr[:n]...)
		s.instr = s.instr[n:]
	}
	bbox, err := s.takeBBox(gid)
	if err != nil {
		return nil, err
	}
	if bbox == nil {
		return nil, fmt.Errorf("fontsubset: compuesto %d sin bbox", gid)
	}
	out := make([]byte, 10, 10+len(components))
	binary.BigEndian.PutUint16(out[0:2], 0xFFFF) // numberOfContours = -1
	for i, v := range bbox {
		binary.BigEndian.PutUint16(out[2+2*i:], uint16(v))
	}
	return append(out, components...), nil
}

func unpack255UShort(b *[]byte) (int, error) {
	if len(*b) == 0 {
		return 0, errors.New("fontsubset: 255UInt16 truncado")
	}
	code := int((*b)[0])
	*b = (*b)[1:]
	switch code {
	case 253:
		if len(*b) < 2 {
			return 0, errors.New("fontsubset: 255UInt16 truncado")
		}
		v := int(be16(*b))
		*b = (*b)[2:]
		return v, nil
	case 254:
		if len(*b) < 1 {
			return 0, errors.New("fontsubset: 255UInt16 truncado")
		}
		v := int((*b)[0]) + 506
		*b = (*b)[1:]
		return v, nil
	case 255:
		if len(*b) < 1 {
			return 0, errors.New("fontsubset: 255UInt16 truncado")
		}
		v := int((*b)[0]) + 253
		*b = (*b)[1:]
		return v, nil
	default:
		return code, nil
	}
}

func withSign(flag int, base int32) int32 {
	if flag&1 != 0 {
		return base
	}
	return -base
}

// encodeSimpleGlyph serializa un glifo simple estándar de glyf con flags
// comprimidas (repetición) y coordenadas relativas cortas/largas.
func encodeSimpleGlyph(endPts []uint16, xs, ys []int32, onCurve []bool, overlap bool, instructions []byte, bbox []int16) []byte {
	var buf bytes.Buffer
	var hdr [10]byte
	binary.BigEndian.PutUint16(hdr[0:2], uint16(len(endPts)))
	var xMin, yMin, xMax, yMax int32
	if len(xs) > 0 {
		xMin, xMax, yMin, yMax = xs[0], xs[0], ys[0], ys[0]
		for i := 1; i < len(xs); i++ {
			if xs[i] < xMin {
				xMin = xs[i]
			}
			if xs[i] > xMax {
				xMax = xs[i]
			}
			if ys[i] < yMin {
				yMin = ys[i]
			}
			if ys[i] > yMax {
				yMax = ys[i]
			}
		}
	}
	if bbox != nil && len(bbox) == 4 {
		xMin, yMin, xMax, yMax = int32(bbox[0]), int32(bbox[1]), int32(bbox[2]), int32(bbox[3])
	}
	binary.BigEndian.PutUint16(hdr[2:4], uint16(int16(clampI16(xMin))))
	binary.BigEndian.PutUint16(hdr[4:6], uint16(int16(clampI16(yMin))))
	binary.BigEndian.PutUint16(hdr[6:8], uint16(int16(clampI16(xMax))))
	binary.BigEndian.PutUint16(hdr[8:10], uint16(int16(clampI16(yMax))))
	buf.Write(hdr[:])
	for _, e := range endPts {
		var b [2]byte
		binary.BigEndian.PutUint16(b[:], e)
		buf.Write(b[:])
	}
	var il [2]byte
	binary.BigEndian.PutUint16(il[:], uint16(len(instructions)))
	buf.Write(il[:])
	buf.Write(instructions)

	flags := make([]byte, len(xs))
	xb := make([]byte, 0, len(xs))
	yb := make([]byte, 0, len(xs))
	var prevX, prevY int32
	for i := range xs {
		var f byte
		if onCurve[i] {
			f |= 0x01
		}
		if i == 0 && overlap {
			f |= 0x40
		}
		dx := xs[i] - prevX
		dy := ys[i] - prevY
		prevX, prevY = xs[i], ys[i]
		switch {
		case dx == 0:
			f |= 0x10
		case dx >= -255 && dx <= 255:
			f |= 0x02
			if dx > 0 {
				f |= 0x10
			}
			xb = append(xb, byte(abs32(dx)))
		default:
			xb = append(xb, byte(uint16(int16(dx))>>8), byte(int16(dx)))
		}
		switch {
		case dy == 0:
			f |= 0x20
		case dy >= -255 && dy <= 255:
			f |= 0x04
			if dy > 0 {
				f |= 0x20
			}
			yb = append(yb, byte(abs32(dy)))
		default:
			yb = append(yb, byte(uint16(int16(dy))>>8), byte(int16(dy)))
		}
		flags[i] = f
	}
	for i := 0; i < len(flags); {
		f := flags[i]
		run := 1
		for i+run < len(flags) && flags[i+run] == f && run < 255 {
			run++
		}
		if run > 1 {
			buf.WriteByte(f | 0x08)
			buf.WriteByte(byte(run - 1))
			i += run
		} else {
			buf.WriteByte(f)
			i++
		}
	}
	buf.Write(xb)
	buf.Write(yb)
	return buf.Bytes()
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func clampI16(v int32) int32 {
	if v < -32768 {
		return -32768
	}
	if v > 32767 {
		return 32767
	}
	return v
}
