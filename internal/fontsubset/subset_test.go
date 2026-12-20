package fontsubset

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/andybalholm/brotli"
)

// synthGlyph es un glifo simple de prueba: un cuadrado entre (x0,y0) y
// (x1,y1) con 4 puntos on-curve.
type synthGlyph struct {
	x0, y0, x1, y1 int32
	composite      []int // componentes (gids) para glifos compuestos
}

// synthFont construye un sfnt TrueType mínimo con cmap formato 4, glyf, loca,
// head, hhea, hmtx y maxp a partir de runes→gid.
func synthFont(t *testing.T, cmap map[rune]int, glyphs []synthGlyph, numHMetrics int) *sfnt {
	t.Helper()
	n := len(glyphs)
	glyf := make([]byte, 0, n*32)
	loca := make([]uint32, n+1)
	for gid, g := range glyphs {
		var data []byte
		switch {
		case g.composite != nil:
			buf := make([]byte, 10)
			binary.BigEndian.PutUint16(buf[0:2], 0xFFFF)
			for _, cgid := range g.composite {
				var comp [6]byte
				binary.BigEndian.PutUint16(comp[0:2], 0x0002) // ARGS_ARE_XY_VALUES
				binary.BigEndian.PutUint16(comp[2:4], uint16(cgid))
				comp[4] = 1 // dx=1
				comp[5] = 0 // dy=0
				buf = append(buf, comp[:]...)
			}
			data = buf
		case g.x1 != g.x0 || g.y1 != g.y0:
			endPts := []uint16{3}
			xs := []int32{g.x0, g.x1, g.x1, g.x0}
			ys := []int32{g.y0, g.y0, g.y1, g.y1}
			on := []bool{true, true, true, true}
			data = encodeSimpleGlyph(endPts, xs, ys, on, false, nil, nil)
		}
		glyf = append(glyf, data...)
		for len(glyf)%4 != 0 {
			glyf = append(glyf, 0)
		}
		loca[gid+1] = uint32(len(glyf))
	}
	locaData := make([]byte, 4*len(loca))
	for i, o := range loca {
		binary.BigEndian.PutUint32(locaData[4*i:], o)
	}

	head := make([]byte, 54)
	binary.BigEndian.PutUint32(head[0:4], 0x00010000)
	binary.BigEndian.PutUint32(head[12:16], 0x5F0F3CF5)
	binary.BigEndian.PutUint16(head[18:20], 1000)
	binary.BigEndian.PutUint16(head[50:52], 1) // loca larga
	hhea := make([]byte, 36)
	binary.BigEndian.PutUint16(hhea[34:36], uint16(numHMetrics))
	maxp := make([]byte, 32)
	binary.BigEndian.PutUint32(maxp[0:4], 0x00010000)
	binary.BigEndian.PutUint16(maxp[4:6], uint16(n))
	hmtx := make([]byte, 4*n)
	for i := 0; i < n; i++ {
		binary.BigEndian.PutUint16(hmtx[4*i:], uint16(500+i))
	}
	gidByRune := make(map[rune]int, len(cmap))
	for r, g := range cmap {
		gidByRune[r] = g
	}
	cmapData := buildCmap(gidByRune, func(m map[int]int) map[int]int { return identity(m) }(nil))

	return &sfnt{version: 0x00010000, tables: map[string][]byte{
		"glyf": glyf, "loca": locaData, "head": head, "hhea": hhea,
		"maxp": maxp, "hmtx": hmtx, "cmap": cmapData,
	}}
}

func identity(_ map[int]int) map[int]int {
	out := map[int]int{}
	for i := 0; i < 256; i++ {
		out[i] = i
	}
	return out
}

// encodeWOFF2 empaqueta un sfnt en WOFF2 (sin transforms) con Brotli, para
// probar el parser de ida y vuelta sin fuentes propietarias.
func encodeWOFF2(t *testing.T, s *sfnt) []byte {
	t.Helper()
	tags := make([]string, 0, len(s.tables))
	for tag := range s.tables {
		tags = append(tags, tag)
	}
	// Orden por tag conocido para poder repetir el índice.
	order := map[string]int{}
	for i, tag := range woff2KnownTags {
		order[tag] = i
	}
	sortStringsBy(tags, func(a, b string) bool { return order[a] < order[b] })

	dir := new(bytes.Buffer)
	payload := new(bytes.Buffer)
	for _, tag := range tags {
		data := s.tables[tag]
		idx := order[tag]
		flags := byte(idx)
		if tag == "glyf" || tag == "loca" {
			// Transform version 3 = transform nulo para glyf/loca.
			flags |= 0xC0
		}
		if tag == "cmap" || idx >= 63 {
			dir.WriteByte(flags&0x3F | 0x3F)
			dir.WriteString(tag)
		} else {
			dir.WriteByte(flags)
		}
		writeBase128(dir, uint32(len(data)))
		payload.Write(data)
	}
	var hdr [48]byte
	copy(hdr[0:4], "wOF2")
	binary.BigEndian.PutUint32(hdr[4:8], s.version)
	binary.BigEndian.PutUint16(hdr[12:14], uint16(len(tags)))
	binary.BigEndian.PutUint32(hdr[16:20], uint32(12+16*len(tags)+len(payload.Bytes())))
	var comp bytes.Buffer
	bw := brotli.NewWriter(&comp)
	_, _ = bw.Write(payload.Bytes())
	_ = bw.Close()
	binary.BigEndian.PutUint32(hdr[20:24], uint32(comp.Len()))
	out := append(hdr[:], dir.Bytes()...)
	out = append(out, comp.Bytes()...)
	binary.BigEndian.PutUint32(out[8:12], uint32(len(out)))
	return out
}

func sortStringsBy(s []string, less func(a, b string) bool) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && less(s[j], s[j-1]); j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func writeBase128(b *bytes.Buffer, v uint32) {
	var tmp [5]byte
	i := len(tmp) - 1
	tmp[i] = byte(v & 0x7F)
	for v >>= 7; v > 0; v >>= 7 {
		i--
		tmp[i] = byte(v&0x7F) | 0x80
	}
	b.Write(tmp[i:])
}

func TestSubsetKeepsSpanishLettersAndShrinks(t *testing.T) {
	cmap := map[rune]int{
		'A': 1, 'a': 2, '0': 3, ' ': 4,
		'á': 5, 'é': 6, 'í': 7, 'ó': 8, 'ú': 9, 'ü': 10, 'ñ': 11,
		'Á': 12, 'É': 13, 'Í': 14, 'Ó': 15, 'Ú': 16, 'Ü': 17, 'Ñ': 18,
		'¡': 19, '¿': 20, '·': 21, '×': 22, '✓': 23, '—': 24, '…': 25,
		'中': 100, 'あ': 101,
	}
	glyphs := make([]synthGlyph, 0, 104)
	glyphs = append(glyphs, synthGlyph{x0: 20, y0: 0, x1: 480, y1: 700})
	for gid := 1; gid < 102; gid++ {
		glyphs = append(glyphs, synthGlyph{x0: 10, y0: 0, x1: int32(100 + gid), y1: 700})
	}
	// Un glifo compuesto que referencia al gid 1 para probar la expansión.
	glyphs[26] = synthGlyph{composite: []int{1, 1}}
	cmap['✓'] = 26
	src := synthFont(t, cmap, glyphs, 102)
	woff2 := encodeWOFF2(t, src)

	res, err := Subset(woff2, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.TTF) == 0 {
		t.Fatal("TTF vacío")
	}
	if !bytes.HasPrefix(res.TTF, []byte{0x00, 0x01, 0x00, 0x00}) {
		t.Fatalf("cabecera TTF = %x, quiero 0x00010000", res.TTF[:4])
	}
	srcSFNT, err := assembleSFNT(src.version, src.tables)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.TTF)*2 >= len(srcSFNT) {
		t.Fatalf("TTF %d no es mucho menor que el sfnt origen %d", len(res.TTF), len(srcSFNT))
	}
	subset, err := parseSFNTForTest(res.TTF)
	if err != nil {
		t.Fatal(err)
	}
	if got := int(binary.BigEndian.Uint16(subset.tables["maxp"][4:6])); got >= len(glyphs) {
		t.Fatalf("maxp numGlyphs = %d, quiero subconjunto de %d", got, len(glyphs))
	}
	mapping := mapRunesToGlyphs(subset.tables["cmap"])
	for _, r := range []rune("ñÑáéíóúüÁÉÍÓÚÜ¡¿") {
		if _, ok := mapping[r]; !ok {
			t.Errorf("falta %q en el cmap del subconjunto", r)
		}
	}
	if _, ok := mapping['中']; ok {
		t.Error("no debe conservar CJK")
	}
	if res.RunesKept == 0 {
		t.Error("ningún rune conservado")
	}
}

func TestLatinRunesCoverRequiredSet(t *testing.T) {
	have := map[rune]bool{}
	for _, r := range LatinRunes {
		have[r] = true
	}
	for r := rune(0x20); r <= 0x7E; r++ {
		if !have[r] {
			t.Fatalf("falta ASCII imprimible %q", r)
		}
	}
	for _, r := range []rune("¡¿áéíóúüñÁÉÍÓÚÜÑ·×✓—…°€") {
		if !have[r] {
			t.Fatalf("falta %q", r)
		}
	}
	if have['中'] {
		t.Fatal("no debe incluir CJK")
	}
}

func TestSubsetRejectsNonWOFF2(t *testing.T) {
	_, err := Subset([]byte("no es una fuente"), Options{})
	if !errors.Is(err, ErrNotWOFF2) {
		t.Fatalf("err = %v, quiero ErrNotWOFF2", err)
	}
}

func TestFindWoff2PrefersLatinFont(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{
		"SourceHanSansCN-Medium-x.woff2",
		"GenSenRounded-M-abc.woff2",
		"GenSenRoundedJP-M-def.woff2",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := FindWoff2(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(got) != "GenSenRounded-M-abc.woff2" {
		t.Fatalf("FindWoff2 = %q", got)
	}
	empty, err := FindWoff2(t.TempDir(), nil)
	if err != nil || empty != "" {
		t.Fatalf("FindWoff2 vacío = (%q,%v)", empty, err)
	}
}

// parseSFNTForTest lee un TTF para comprobar sus tablas.
func parseSFNTForTest(data []byte) (*sfnt, error) {
	if len(data) < 12 {
		return nil, errors.New("TTF truncado")
	}
	n := int(binary.BigEndian.Uint16(data[4:6]))
	out := &sfnt{version: binary.BigEndian.Uint32(data[0:4]), tables: map[string][]byte{}}
	for i := 0; i < n; i++ {
		p := 12 + 16*i
		if p+16 > len(data) {
			return nil, errors.New("directorio TTF truncado")
		}
		tag := string(data[p : p+4])
		off := int(binary.BigEndian.Uint32(data[p+8 : p+12]))
		length := int(binary.BigEndian.Uint32(data[p+12 : p+16]))
		if off+length > len(data) {
			return nil, errors.New("tabla TTF fuera de rango")
		}
		out.tables[tag] = data[off : off+length]
	}
	return out, nil
}
