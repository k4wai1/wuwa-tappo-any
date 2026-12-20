package fontsubset

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
)

// LatinRunes son los caracteres conservados en el subconjunto ES/EN:
// ASCII imprimible, letras acentuadas españolas (minúsculas y mayúsculas),
// signos de apertura y símbolos básicos de UI.
var LatinRunes = []rune{
	// ASCII imprimible 0x20-0x7E.
	' ', '!', '"', '#', '$', '%', '&', '\'', '(', ')', '*', '+', ',', '-', '.', '/',
	'0', '1', '2', '3', '4', '5', '6', '7', '8', '9', ':', ';', '<', '=', '>', '?',
	'@', 'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H', 'I', 'J', 'K', 'L', 'M', 'N', 'O',
	'P', 'Q', 'R', 'S', 'T', 'U', 'V', 'W', 'X', 'Y', 'Z', '[', '\\', ']', '^', '_',
	'`', 'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j', 'k', 'l', 'm', 'n', 'o',
	'p', 'q', 'r', 's', 't', 'u', 'v', 'w', 'x', 'y', 'z', '{', '|', '}', '~',
	// Español: acentos, diéresis, ñ y signos de apertura.
	'¡', '¿', 'á', 'é', 'í', 'ó', 'ú', 'ü', 'ñ',
	'Á', 'É', 'Í', 'Ó', 'Ú', 'Ü', 'Ñ',
	// Símbolos básicos de UI.
	'·', '×', '✓', '—', '…', '°', '€',
}

// Options configura el subsetting de una fuente latina.
type Options struct {
	// Runes a conservar; vacío usa LatinRunes.
	Runes []rune
	// ExtraRunes se añaden a Runes/LatinRunes (p. ej. los presentes en cmap).
	ExtraRunes []rune
}

// Result describe la fuente generada.
type Result struct {
	TTF            []byte
	Glyphs         int
	RunesRequested int
	RunesKept      int
	RunesMissing   []rune
	SourceFormat   string
}

// Subset convierte una fuente WOFF2 en un único TTF con sólo los glifos
// necesarios para ES/EN. Los glifos compuestos se expanden a contornos
// simples (sin componentes ni instrucciones hinting).
func Subset(woff2Data []byte, opts Options) (Result, error) {
	src, err := parseWOFF2(woff2Data)
	if err != nil {
		return Result{}, err
	}
	res := Result{SourceFormat: "woff2"}
	want := opts.Runes
	if len(want) == 0 {
		want = LatinRunes
	}
	if len(opts.ExtraRunes) > 0 {
		want = append(append([]rune(nil), want...), opts.ExtraRunes...)
	}
	res.RunesRequested = len(want)
	ttf, kept, missing, glyphs, err := buildSubset(src, want)
	if err != nil {
		return Result{}, err
	}
	res.TTF = ttf
	res.RunesKept = kept
	res.RunesMissing = missing
	res.Glyphs = glyphs
	return res, nil
}

// expandSimpleGlyph parsea un glifo simple de glyf y devuelve sus contornos
// como puntos absolutos (on-curve y off-curve).
func expandSimpleGlyph(data []byte, numContours int) (endPts []int, xs, ys []int32, onCurve []bool, err error) {
	if len(data) < 10 {
		return nil, nil, nil, nil, errors.New("fontsubset: glifo simple truncado")
	}
	endPts = make([]int, numContours)
	pos := 10
	for i := 0; i < numContours; i++ {
		if pos+2 > len(data) {
			return nil, nil, nil, nil, errors.New("fontsubset: endPtsOfContours truncado")
		}
		endPts[i] = int(be16(data[pos : pos+2]))
		pos += 2
	}
	if pos+2 > len(data) {
		return nil, nil, nil, nil, errors.New("fontsubset: instructionLength truncado")
	}
	instrLen := int(be16(data[pos : pos+2]))
	pos += 2 + instrLen
	if pos > len(data) {
		return nil, nil, nil, nil, errors.New("fontsubset: instrucciones truncadas")
	}
	total := endPts[numContours-1] + 1
	flags := make([]byte, 0, total)
	for len(flags) < total {
		if pos >= len(data) {
			return nil, nil, nil, nil, errors.New("fontsubset: flags truncadas")
		}
		f := data[pos]
		pos++
		flags = append(flags, f)
		if f&0x08 != 0 {
			if pos >= len(data) {
				return nil, nil, nil, nil, errors.New("fontsubset: repetición truncada")
			}
			rep := int(data[pos])
			pos++
			for j := 0; j < rep && len(flags) < total; j++ {
				flags = append(flags, f)
			}
		}
	}
	xs = make([]int32, total)
	ys = make([]int32, total)
	onCurve = make([]bool, total)
	var x int32
	for i, f := range flags {
		onCurve[i] = f&0x01 != 0
		switch {
		case f&0x02 != 0:
			if pos >= len(data) {
				return nil, nil, nil, nil, errors.New("fontsubset: x corta truncada")
			}
			d := int32(data[pos])
			pos++
			if f&0x10 != 0 {
				x += d
			} else {
				x -= d
			}
		case f&0x10 != 0:
			// delta x = 0
		default:
			if pos+2 > len(data) {
				return nil, nil, nil, nil, errors.New("fontsubset: x larga truncada")
			}
			x += int32(int16(be16(data[pos : pos+2])))
			pos += 2
		}
		xs[i] = x
	}
	var y int32
	for i, f := range flags {
		switch {
		case f&0x04 != 0:
			if pos >= len(data) {
				return nil, nil, nil, nil, errors.New("fontsubset: y corta truncada")
			}
			d := int32(data[pos])
			pos++
			if f&0x20 != 0 {
				y += d
			} else {
				y -= d
			}
		case f&0x20 != 0:
			// delta y = 0
		default:
			if pos+2 > len(data) {
				return nil, nil, nil, nil, errors.New("fontsubset: y larga truncada")
			}
			y += int32(int16(be16(data[pos : pos+2])))
			pos += 2
		}
		ys[i] = y
	}
	return endPts, xs, ys, onCurve, nil
}

// collectContours expande un glifo (simple o compuesto) en contornos simples
// con transformaciones de componentes aplicadas y sin instrucciones.
func collectContours(src *sfnt, glyf, loca []byte, indexFormat uint16, gid int, depth int) (
	endPts []int, xs, ys []int32, onCurve []bool, err error) {
	if depth > 8 {
		return nil, nil, nil, nil, errors.New("fontsubset: componentes demasiado profundos")
	}
	nGlyphs := 0
	if maxp, ok := src.tables["maxp"]; ok && len(maxp) >= 6 {
		nGlyphs = int(be16(maxp[4:6]))
	}
	if gid < 0 || gid >= nGlyphs {
		return nil, nil, nil, nil, fmt.Errorf("fontsubset: gid %d fuera de rango", gid)
	}
	var start, end uint32
	if indexFormat == 0 {
		if 2*(gid+2) > len(loca) {
			return nil, nil, nil, nil, errors.New("fontsubset: loca truncada")
		}
		start = uint32(be16(loca[2*gid:])) * 2
		end = uint32(be16(loca[2*(gid+1):])) * 2
	} else {
		if 4*(gid+2) > len(loca) {
			return nil, nil, nil, nil, errors.New("fontsubset: loca truncada")
		}
		start = be32(loca[4*gid:])
		end = be32(loca[4*(gid+1):])
	}
	if end < start || int(end) > len(glyf) {
		return nil, nil, nil, nil, errors.New("fontsubset: rango loca inválido")
	}
	if end == start {
		return nil, nil, nil, nil, nil
	}
	g := glyf[start:end]
	if len(g) < 10 {
		return nil, nil, nil, nil, errors.New("fontsubset: glifo truncado")
	}
	nc := int(int16(be16(g[:2])))
	if nc >= 0 {
		return expandSimpleGlyph(g, nc)
	}
	// Compuesto: expandir cada componente.
	pos := 10
	base := 0
	for {
		if pos+4 > len(g) {
			return nil, nil, nil, nil, errors.New("fontsubset: componente truncado")
		}
		flags := be16(g[pos : pos+2])
		cgid := int(be16(g[pos+2 : pos+4]))
		pos += 4
		var arg1, arg2 int32
		if flags&0x0001 != 0 {
			if pos+4 > len(g) {
				return nil, nil, nil, nil, errors.New("fontsubset: args truncados")
			}
			arg1 = int32(int16(be16(g[pos : pos+2])))
			arg2 = int32(int16(be16(g[pos+4 : pos+6])))
			pos += 4
		} else {
			if pos+2 > len(g) {
				return nil, nil, nil, nil, errors.New("fontsubset: args truncados")
			}
			arg1 = int32(int8(g[pos]))
			arg2 = int32(int8(g[pos+1]))
			pos += 2
		}
		var a, b, c, d float64 = 1, 0, 0, 1
		if flags&0x0008 != 0 {
			if pos+2 > len(g) {
				return nil, nil, nil, nil, errors.New("fontsubset: escala truncada")
			}
			a = f2dot14(g[pos:])
			d = a
			pos += 2
		} else if flags&0x0040 != 0 {
			if pos+4 > len(g) {
				return nil, nil, nil, nil, errors.New("fontsubset: escala truncada")
			}
			a = f2dot14(g[pos:])
			d = f2dot14(g[pos+2:])
			pos += 4
		} else if flags&0x0080 != 0 {
			if pos+8 > len(g) {
				return nil, nil, nil, nil, errors.New("fontsubset: escala truncada")
			}
			a = f2dot14(g[pos:])
			b = f2dot14(g[pos+2:])
			c = f2dot14(g[pos+4:])
			d = f2dot14(g[pos+6:])
			pos += 8
		}
		ce, cx, cy, co, cerr := collectContours(src, glyf, loca, indexFormat, cgid, depth+1)
		if cerr != nil {
			return nil, nil, nil, nil, cerr
		}
		for i := range cx {
			px := a*float64(cx[i]) + c*float64(cy[i])
			py := b*float64(cx[i]) + d*float64(cy[i])
			if flags&0x0002 == 0 { // ARGS_ARE_XY_VALUES
				px, py = float64(cx[i]), float64(cy[i])
			}
			xs = append(xs, int32(roundHalfEven(px))+arg1)
			ys = append(ys, int32(roundHalfEven(py))+arg2)
			onCurve = append(onCurve, co[i])
		}
		for _, ep := range ce {
			endPts = append(endPts, ep+base)
		}
		base += len(cx)
		if flags&0x0020 == 0 {
			break
		}
	}
	return endPts, xs, ys, onCurve, nil
}

func f2dot14(b []byte) float64 {
	return float64(int16(be16(b))) / 16384.0
}

func roundHalfEven(v float64) int {
	if v < 0 {
		return -int(-v + 0.5)
	}
	return int(v + 0.5)
}

// buildSubset arma el TTF con los glifos de los runes pedidos presentes en el
// cmap de origen, expandiendo compuestos a contornos simples.
func buildSubset(src *sfnt, runes []rune) (ttf []byte, kept int, missing []rune, glyphs int, err error) {
	if src.version != 0x00010000 {
		return nil, 0, nil, 0, fmt.Errorf("%w: sfntVersion 0x%08x (se requiere TrueType glyf)", ErrUnsupported, src.version)
	}
	glyf, ok := src.tables["glyf"]
	if !ok {
		return nil, 0, nil, 0, fmt.Errorf("%w: sin tabla glyf", ErrUnsupported)
	}
	loca, ok := src.tables["loca"]
	if !ok {
		return nil, 0, nil, 0, fmt.Errorf("%w: sin tabla loca", ErrUnsupported)
	}
	head := src.tables["head"]
	if len(head) < 54 || len(src.tables["hhea"]) < 36 || len(src.tables["maxp"]) < 6 || src.tables["hmtx"] == nil {
		return nil, 0, nil, 0, fmt.Errorf("%w: tablas requeridas incompletas", ErrUnsupported)
	}
	indexFormat := be16(head[50:52])
	numHMetrics := int(be16(src.tables["hhea"][34:36]))
	hmtx := src.tables["hmtx"]

	mapping := mapRunesToGlyphs(src.tables["cmap"])
	gidByRune := make(map[rune]int, len(runes))
	for _, r := range runes {
		if g, ok := mapping[r]; ok {
			gidByRune[r] = g
		} else {
			missing = append(missing, r)
		}
	}
	kept = len(runes) - len(missing)

	// Glifo 0 (.notdef) + glifos únicos en orden de runes.
	oldToNew := map[int]int{0: 0}
	order := []int{0}
	for _, r := range runes {
		g, ok := gidByRune[r]
		if !ok {
			continue
		}
		if _, seen := oldToNew[g]; !seen {
			oldToNew[g] = len(order)
			order = append(order, g)
		}
	}

	glyphs = len(order)
	newGlyf := make([]byte, 0, 4096)
	newLoca := make([]uint32, glyphs+1)
	newMetrics := make([][2]uint16, glyphs)
	var (
		glyphYMin, glyphYMax = math.MaxInt32, math.MinInt32
		advMax, minLSB       = 0, math.MaxInt32
		minRSB, maxExtent    = math.MaxInt32, math.MinInt32
	)
	for i, oldGID := range order {
		adv, lsb := glyphMetric(hmtx, numHMetrics, oldGID)
		newMetrics[i] = [2]uint16{adv, lsb}
		ep, xs, ys, on, cerr := collectContours(src, glyf, loca, indexFormat, oldGID, 0)
		if cerr != nil {
			return nil, 0, nil, 0, cerr
		}
		var g []byte
		if len(ep) > 0 {
			g = encodeSimpleGlyph(uint16s(ep), xs, ys, on, false, nil, nil)
			yMin, yMax, xMin, xMax := int(ys[0]), int(ys[0]), int(xs[0]), int(xs[0])
			for k := range xs {
				yMin, yMax = min(yMin, int(ys[k])), max(yMax, int(ys[k]))
				xMin, xMax = min(xMin, int(xs[k])), max(xMax, int(xs[k]))
			}
			glyphYMin, glyphYMax = min(glyphYMin, yMin), max(glyphYMax, yMax)
			if int(adv) > advMax {
				advMax = int(adv)
			}
			minLSB = min(minLSB, xMin)
			minRSB = min(minRSB, int(adv)-xMax)
			maxExtent = max(maxExtent, xMax)
		}
		newGlyf = append(newGlyf, g...)
		for len(newGlyf)%4 != 0 {
			newGlyf = append(newGlyf, 0)
		}
		newLoca[i+1] = uint32(len(newGlyf))
	}
	if glyphYMax == math.MinInt32 {
		glyphYMin, glyphYMax = 0, 0
	}

	maxp := append([]byte(nil), src.tables["maxp"]...)
	binary.BigEndian.PutUint16(maxp[4:6], uint16(glyphs))
	headNew := append([]byte(nil), head...)
	binary.BigEndian.PutUint16(headNew[50:52], 1) // loca larga
	putI16(headNew, 36, 0)                        // xMin
	putI16(headNew, 38, glyphYMin)                // yMin
	putI16(headNew, 40, int(max(0, 0)))           // xMax se afina abajo si hay glifos
	putI16(headNew, 42, glyphYMax)                // yMax

	hhea := append([]byte(nil), src.tables["hhea"]...)
	binary.BigEndian.PutUint16(hhea[34:36], uint16(glyphs))
	if minLSB == math.MaxInt32 {
		advMax, minLSB, minRSB, maxExtent = 0, 0, 0, 0
	}
	binary.BigEndian.PutUint16(hhea[10:12], uint16(advMax)) // advanceWidthMax
	putI16(hhea, 12, minLSB)                                // minLeftSideBearing
	putI16(hhea, 14, minRSB)                                // minRightSideBearing
	putI16(hhea, 16, maxExtent)                             // xMaxExtent

	hmtxNew := make([]byte, 0, glyphs*4)
	for _, m := range newMetrics {
		var b [4]byte
		binary.BigEndian.PutUint16(b[0:2], m[0])
		binary.BigEndian.PutUint16(b[2:4], m[1])
		hmtxNew = append(hmtxNew, b[:]...)
	}

	locaNew := make([]byte, 4*len(newLoca))
	for i, o := range newLoca {
		binary.BigEndian.PutUint32(locaNew[4*i:], o)
	}

	cmapNew := buildCmap(gidByRune, oldToNew)

	tables := map[string][]byte{
		"glyf": newGlyf,
		"loca": locaNew,
		"head": headNew,
		"hhea": hhea,
		"hmtx": hmtxNew,
		"maxp": maxp,
		"cmap": cmapNew,
	}
	if name, ok := src.tables["name"]; ok {
		tables["name"] = name
	}
	if os2, ok := src.tables["OS/2"]; ok {
		os2New := append([]byte(nil), os2...)
		if len(os2New) >= 78 {
			upem := int(be16(head[18:20]))
			if upem <= 0 {
				upem = 1000
			}
			// Métricas verticales acordes al subconjunto: sin esto se heredan las
			// del glifo CJK completo y el texto queda ópticamente bajo (más aire
			// arriba que abajo) o recorta descendentes.
			ascender := glyphYMax
			if ascender < upem*88/100 {
				ascender = upem * 88 / 100
			}
			descender := glyphYMin
			if descender > -upem*12/100 {
				descender = -upem * 12 / 100
			}
			span := ascender - descender
			typoAsc := ascender * upem / span
			typoDesc := descender * upem / span
			putI16(os2New, 68, typoAsc)
			putI16(os2New, 70, typoDesc)
			putI16(os2New, 72, 0)
			binary.BigEndian.PutUint16(os2New[74:76], uint16(typoAsc))
			binary.BigEndian.PutUint16(os2New[76:78], uint16(-typoDesc))
			os2New[62] |= 1 << 7 // USE_TYPO_METRICS
		}
		tables["OS/2"] = os2New
	}
	if post, ok := src.tables["post"]; ok && len(post) >= 32 {
		p := append([]byte(nil), post[:32]...)
		binary.BigEndian.PutUint32(p[0:4], 0x00030000)
		for i := 16; i < 32; i++ {
			p[i] = 0
		}
		tables["post"] = p
	}
	ttf, err = assembleSFNT(0x00010000, tables)
	if err != nil {
		return nil, 0, nil, 0, err
	}
	return ttf, kept, missing, glyphs, nil
}

func uint16s(v []int) []uint16 {
	out := make([]uint16, len(v))
	for i, n := range v {
		out[i] = uint16(n)
	}
	return out
}

// putI16 escribe un entero con signo como big-endian en b[off:off+2].
func putI16(b []byte, off, v int) {
	binary.BigEndian.PutUint16(b[off:off+2], uint16(int16(v)))
}

func glyphMetric(hmtx []byte, numHMetrics, gid int) (adv, lsb uint16) {
	if numHMetrics <= 0 {
		return 0, 0
	}
	if gid < numHMetrics {
		if 4*gid+4 > len(hmtx) {
			return 0, 0
		}
		return be16(hmtx[4*gid:]), be16(hmtx[4*gid+2:])
	}
	last := 4 * (numHMetrics - 1)
	if last+2 > len(hmtx) {
		return 0, 0
	}
	adv = be16(hmtx[last:])
	idx := 4*numHMetrics + 2*(gid-numHMetrics)
	if idx+2 <= len(hmtx) {
		lsb = be16(hmtx[idx:])
	}
	return adv, lsb
}

// mapRunesToGlyphs lee el mejor subtable Unicode de cmap (formato 4 o 12).
func mapRunesToGlyphs(cmap []byte) map[rune]int {
	out := map[rune]int{}
	if len(cmap) < 4 {
		return out
	}
	n := int(be16(cmap[2:4]))
	type sub struct {
		platform, encoding uint16
		offset             uint32
	}
	var subs []sub
	for i := 0; i < n; i++ {
		p := 4 + 8*i
		if p+8 > len(cmap) {
			break
		}
		subs = append(subs, sub{be16(cmap[p:]), be16(cmap[p+2:]), be32(cmap[p+4:])})
	}
	best := -1
	for i, s := range subs {
		if int(s.offset) >= len(cmap) {
			continue
		}
		format := be16(cmap[s.offset:])
		unicode := s.platform == 0 || (s.platform == 3 && (s.encoding == 1 || s.encoding == 10))
		if !unicode {
			continue
		}
		if format == 12 && (best < 0 || be16(cmap[subs[best].offset:]) != 12) {
			best = i
		} else if format == 4 && best < 0 {
			best = i
		}
	}
	if best < 0 {
		return out
	}
	off := subs[best].offset
	switch be16(cmap[off:]) {
	case 4:
		parseCmap4(cmap[off:], out)
	case 12:
		parseCmap12(cmap[off:], out)
	}
	return out
}

func parseCmap4(t []byte, out map[rune]int) {
	if len(t) < 14 {
		return
	}
	segX2 := int(be16(t[6:8]))
	seg := segX2 / 2
	endBase := 14
	startBase := endBase + segX2 + 2
	deltaBase := startBase + segX2
	rangeBase := deltaBase + segX2
	for s := 0; s < seg; s++ {
		if rangeBase+2*s+2 > len(t) {
			break
		}
		end := int(be16(t[endBase+2*s:]))
		start := int(be16(t[startBase+2*s:]))
		delta := int(int16(be16(t[deltaBase+2*s:])))
		ro := int(be16(t[rangeBase+2*s:]))
		for c := start; c <= end && c <= 0xFFFF; c++ {
			if c == 0xFFFF {
				continue
			}
			var g int
			if ro == 0 {
				g = (c + delta) & 0xFFFF
			} else {
				idx := rangeBase + 2*s + ro + 2*(c-start)
				if idx+2 > len(t) {
					continue
				}
				g = int(be16(t[idx:]))
				if g != 0 {
					g = (g + delta) & 0xFFFF
				}
			}
			if g != 0 {
				out[rune(c)] = g
			}
		}
	}
}

func parseCmap12(t []byte, out map[rune]int) {
	if len(t) < 16 {
		return
	}
	nGroups := int(be32(t[12:16]))
	for i := 0; i < nGroups; i++ {
		p := 16 + 12*i
		if p+12 > len(t) {
			break
		}
		start := be32(t[p:])
		end := be32(t[p+4:])
		startGID := be32(t[p+8:])
		if end < start || end-start > 0x20000 {
			continue
		}
		for c := start; c <= end; c++ {
			out[rune(c)] = int(startGID + (c - start))
		}
	}
}

// buildCmap arma una cmap mínima con formato 4 (BMP) y formato 12 (Unicode
// completo) para los runes conservados.
func buildCmap(gidByRune map[rune]int, oldToNew map[int]int) []byte {
	bmp := map[uint16]uint16{}
	var full []struct {
		cp  rune
		gid uint16
	}
	for r, old := range gidByRune {
		g, ok := oldToNew[old]
		if !ok {
			continue
		}
		if r <= 0xFFFF {
			bmp[uint16(r)] = uint16(g)
		}
		full = append(full, struct {
			cp  rune
			gid uint16
		}{r, uint16(g)})
	}
	sort.Slice(full, func(i, j int) bool { return full[i].cp < full[j].cp })

	f4 := buildCmap4(bmp)
	f12 := buildCmap12(full)

	// Cabecera: subtables 3/1 (fmt4) y 3/10 (fmt12).
	header := make([]byte, 4+2*8)
	binary.BigEndian.PutUint16(header[2:4], 2)
	off4 := len(header)
	off12 := off4 + len(f4)
	binary.BigEndian.PutUint16(header[4:6], 3)
	binary.BigEndian.PutUint16(header[6:8], 1)
	binary.BigEndian.PutUint32(header[8:12], uint32(off4))
	binary.BigEndian.PutUint16(header[12:14], 3)
	binary.BigEndian.PutUint16(header[14:16], 10)
	binary.BigEndian.PutUint32(header[16:20], uint32(off12))
	out := append(header, f4...)
	return append(out, f12...)
}

func buildCmap4(bmp map[uint16]uint16) []byte {
	codes := make([]int, 0, len(bmp))
	for c := range bmp {
		codes = append(codes, int(c))
	}
	sort.Ints(codes)
	// Segmentos consecutivos (delta constante 1 por la numeración contigua).
	type seg struct{ start, end, delta, rangeOff int }
	var segs []seg
	for i := 0; i < len(codes); {
		j := i
		for j+1 < len(codes) && codes[j+1] == codes[j]+1 && bmp[uint16(codes[j+1])] == bmp[uint16(codes[j])]+1 {
			j++
		}
		segs = append(segs, seg{start: codes[i], end: codes[j], delta: int(bmp[uint16(codes[i])]) - codes[i]})
		i = j + 1
	}
	segs = append(segs, seg{start: 0xFFFF, end: 0xFFFF})
	sc := len(segs)
	segX2 := sc * 2
	pow := 1
	entrySelector := 0
	for pow*2 <= sc {
		pow *= 2
		entrySelector++
	}
	searchRange := pow * 2
	rangeShift := segX2 - searchRange

	length := 14 + 8*sc + 2
	out := make([]byte, 14+8*sc+2)
	binary.BigEndian.PutUint16(out[0:2], 4)
	binary.BigEndian.PutUint16(out[2:4], uint16(length))
	binary.BigEndian.PutUint16(out[4:6], 0)
	binary.BigEndian.PutUint16(out[6:8], uint16(segX2))
	binary.BigEndian.PutUint16(out[8:10], uint16(searchRange))
	binary.BigEndian.PutUint16(out[10:12], uint16(entrySelector))
	binary.BigEndian.PutUint16(out[12:14], uint16(rangeShift))
	for i, s := range segs {
		binary.BigEndian.PutUint16(out[14+2*i:], uint16(s.end))
		binary.BigEndian.PutUint16(out[14+2*sc+2+2*i:], uint16(s.start))
		binary.BigEndian.PutUint16(out[14+4*sc+2+2*i:], uint16(int16(s.delta)))
		binary.BigEndian.PutUint16(out[14+6*sc+2+2*i:], uint16(s.rangeOff))
	}
	return out
}

func buildCmap12(full []struct {
	cp  rune
	gid uint16
}) []byte {
	type group struct{ start, end, gid uint32 }
	var groups []group
	for _, e := range full {
		cp := uint32(e.cp)
		if n := len(groups); n > 0 && groups[n-1].end+1 == cp && uint32(e.gid) == groups[n-1].gid+(cp-groups[n-1].start) {
			groups[n-1].end = cp
			continue
		}
		groups = append(groups, group{start: cp, end: cp, gid: uint32(e.gid)})
	}
	out := make([]byte, 16+12*len(groups))
	binary.BigEndian.PutUint16(out[0:2], 12)
	binary.BigEndian.PutUint16(out[2:4], 0)
	binary.BigEndian.PutUint32(out[4:8], uint32(len(out)))
	binary.BigEndian.PutUint32(out[8:12], 0)
	binary.BigEndian.PutUint32(out[12:16], uint32(len(groups)))
	for i, g := range groups {
		p := 16 + 12*i
		binary.BigEndian.PutUint32(out[p:], g.start)
		binary.BigEndian.PutUint32(out[p+4:], g.end)
		binary.BigEndian.PutUint32(out[p+8:], g.gid)
	}
	return out
}

// assembleSFNT empaqueta las tablas en un archivo sfnt con checksums y
// searchRange válidos.
func assembleSFNT(version uint32, tables map[string][]byte) ([]byte, error) {
	tags := make([]string, 0, len(tables))
	for tag := range tables {
		if len(tag) != 4 {
			return nil, fmt.Errorf("fontsubset: tag inválido %q", tag)
		}
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	n := len(tags)
	entrySelector := 0
	pow := 1
	for pow*2 <= n {
		pow *= 2
		entrySelector++
	}
	entrySelector--
	if entrySelector < 0 {
		entrySelector = 0
	}
	searchRange := pow * 16
	rangeShift := n*16 - searchRange

	headerSize := 12 + 16*n
	offset := headerSize
	offsets := make(map[string]int, n)
	for _, tag := range tags {
		offsets[tag] = offset
		l := len(tables[tag])
		offset += (l + 3) &^ 3
	}
	out := make([]byte, offset)
	binary.BigEndian.PutUint32(out[0:4], version)
	binary.BigEndian.PutUint16(out[4:6], uint16(n))
	binary.BigEndian.PutUint16(out[6:8], uint16(searchRange))
	binary.BigEndian.PutUint16(out[8:10], uint16(entrySelector))
	binary.BigEndian.PutUint16(out[10:12], uint16(rangeShift))
	for i, tag := range tags {
		p := 12 + 16*i
		copy(out[p:p+4], tag)
		sum := checksum(tables[tag])
		binary.BigEndian.PutUint32(out[p+4:p+8], sum)
		binary.BigEndian.PutUint32(out[p+8:p+12], uint32(offsets[tag]))
		binary.BigEndian.PutUint32(out[p+12:p+16], uint32(len(tables[tag])))
		copy(out[offsets[tag]:], tables[tag])
	}
	// Ajuste de head.checkSumAdjustment.
	if headOff, ok := offsets["head"]; ok && len(tables["head"]) >= 12 {
		adj := 0xB1B0AFBA - checksum(out)
		binary.BigEndian.PutUint32(out[headOff+8:headOff+12], adj)
	}
	return out, nil
}

func checksum(b []byte) uint32 {
	var sum uint32
	for i := 0; i < len(b); i += 4 {
		var v uint32
		for j := 0; j < 4 && i+j < len(b); j++ {
			v |= uint32(b[i+j]) << (24 - 8*j)
		}
		sum += v
	}
	return sum
}
