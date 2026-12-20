package extractor_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/k4wai1/wuwa-tappo-any/internal/extractor"
)

// buildSyntheticWOFF2 genera un WOFF2 mínimo (tablas sin transform) con cmap
// formato 4, glyf, loca, head, hhea, hmtx y maxp. Nada propietario: sólo se
// usa para probar la integración del subconjunto.
func buildSyntheticWOFF2(t *testing.T) []byte {
	t.Helper()
	known := []string{"cmap", "head", "hhea", "hmtx", "maxp", "name", "OS/2", "post",
		"cvt ", "fpgm", "glyf", "loca"}
	knownIdx := map[string]int{}
	for i, tag := range known {
		knownIdx[tag] = i
	}
	tables := map[string][]byte{}

	// glyf: glifo 0 vacío, glifos 1..N cuadrados.
	const n = 6
	glyf := make([]byte, 0, 64)
	loca := make([]uint32, n+1)
	one := simpleSquare(100, 0, 400, 500)
	for gid := 0; gid < n; gid++ {
		if gid > 0 {
			glyf = append(glyf, one...)
		}
		for len(glyf)%4 != 0 {
			glyf = append(glyf, 0)
		}
		loca[gid+1] = uint32(len(glyf))
	}
	tables["glyf"] = glyf
	locaData := make([]byte, 4*len(loca))
	for i, o := range loca {
		binary.BigEndian.PutUint32(locaData[4*i:], o)
	}
	tables["loca"] = locaData

	head := make([]byte, 54)
	binary.BigEndian.PutUint32(head[0:4], 0x00010000)
	binary.BigEndian.PutUint32(head[12:16], 0x5F0F3CF5)
	binary.BigEndian.PutUint16(head[18:20], 1000)
	binary.BigEndian.PutUint16(head[50:52], 1)
	tables["head"] = head
	hhea := make([]byte, 36)
	binary.BigEndian.PutUint16(hhea[34:36], n)
	tables["hhea"] = hhea
	maxp := make([]byte, 32)
	binary.BigEndian.PutUint32(maxp[0:4], 0x00010000)
	binary.BigEndian.PutUint16(maxp[4:6], n)
	tables["maxp"] = maxp
	hmtx := make([]byte, 4*n)
	for i := 0; i < n; i++ {
		binary.BigEndian.PutUint16(hmtx[4*i:], 600)
	}
	tables["hmtx"] = hmtx
	// cmap: 'A' -> 1, 'ñ' -> 2, '中' -> 3.
	tables["cmap"] = cmap4(map[uint16]uint16{'A': 1, 'ñ': 2, '中': 3})

	tags := []string{"cmap", "glyf", "head", "hhea", "hmtx", "loca", "maxp"}
	dir := new(bytes.Buffer)
	payload := new(bytes.Buffer)
	for _, tag := range tags {
		data := tables[tag]
		flags := byte(knownIdx[tag])
		if tag == "glyf" || tag == "loca" {
			flags |= 0xC0
		}
		dir.WriteByte(flags)
		writeBase128(dir, uint32(len(data)))
		payload.Write(data)
	}
	var comp bytes.Buffer
	bw := brotli.NewWriter(&comp)
	if _, err := bw.Write(payload.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := bw.Close(); err != nil {
		t.Fatal(err)
	}
	hdr := make([]byte, 48)
	copy(hdr[0:4], "wOF2")
	binary.BigEndian.PutUint32(hdr[4:8], 0x00010000)
	binary.BigEndian.PutUint16(hdr[12:14], uint16(len(tags)))
	binary.BigEndian.PutUint32(hdr[20:24], uint32(comp.Len()))
	out := append(hdr, dir.Bytes()...)
	out = append(out, comp.Bytes()...)
	binary.BigEndian.PutUint32(out[8:12], uint32(len(out)))
	return out
}

func simpleSquare(x0, y0, x1, y1 int32) []byte {
	var out bytes.Buffer
	var hdr [10]byte
	binary.BigEndian.PutUint16(hdr[0:2], 1)
	binary.BigEndian.PutUint16(hdr[2:4], uint16(int16(x0)))
	binary.BigEndian.PutUint16(hdr[4:6], uint16(int16(y0)))
	binary.BigEndian.PutUint16(hdr[6:8], uint16(int16(x1)))
	binary.BigEndian.PutUint16(hdr[8:10], uint16(int16(y1)))
	out.Write(hdr[:])
	out.Write([]byte{0, 3}) // endPtsOfContours[0]=3
	out.Write([]byte{0, 0}) // instructionLength
	// 4 puntos on-curve con deltas cortos.
	out.Write([]byte{0x01, 0x21, 0x01, 0x01})
	for i := 0; i < 4; i++ {
		out.WriteByte(50)
	}
	for i := 0; i < 4; i++ {
		out.WriteByte(50)
	}
	return out.Bytes()
}

func cmap4(m map[uint16]uint16) []byte {
	var codes []int
	for c := range m {
		codes = append(codes, int(c))
	}
	for i := 1; i < len(codes); i++ {
		for j := i; j > 0 && codes[j] < codes[j-1]; j-- {
			codes[j], codes[j-1] = codes[j-1], codes[j]
		}
	}
	type seg struct{ start, end, delta int }
	var segs []seg
	for i := 0; i < len(codes); {
		j := i
		for j+1 < len(codes) && codes[j+1] == codes[j]+1 && int(m[uint16(codes[j+1])]) == int(m[uint16(codes[j])])+1 {
			j++
		}
		segs = append(segs, seg{start: codes[i], end: codes[j], delta: int(m[uint16(codes[i])]) - codes[i]})
		i = j + 1
	}
	segs = append(segs, seg{start: 0xFFFF, end: 0xFFFF})
	sc := len(segs)
	length := 14 + 8*sc + 2
	out := make([]byte, 14+8*sc+2)
	binary.BigEndian.PutUint16(out[0:2], 4)
	binary.BigEndian.PutUint16(out[2:4], uint16(length))
	binary.BigEndian.PutUint16(out[6:8], uint16(sc*2))
	pow, es := 1, 0
	for pow*2 <= sc {
		pow *= 2
		es++
	}
	binary.BigEndian.PutUint16(out[8:10], uint16(pow*2))
	binary.BigEndian.PutUint16(out[10:12], uint16(es))
	binary.BigEndian.PutUint16(out[12:14], uint16(sc*2-pow*2))
	for i, s := range segs {
		binary.BigEndian.PutUint16(out[14+2*i:], uint16(s.end))
		binary.BigEndian.PutUint16(out[14+2*sc+2+2*i:], uint16(s.start))
		binary.BigEndian.PutUint16(out[14+4*sc+2+2*i:], uint16(int16(s.delta)))
	}
	return out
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

type oneShotSource struct {
	assets []extractor.Asset
	idx    int
}

func (s *oneShotSource) Next(ctx context.Context) (extractor.Asset, error) {
	if err := ctx.Err(); err != nil {
		return extractor.Asset{}, err
	}
	if s.idx >= len(s.assets) {
		return extractor.Asset{}, io.EOF
	}
	a := s.assets[s.idx]
	s.idx++
	return a, nil
}

func TestExtractLatinFontFromSyntheticWoff2(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "fake.exe")
	if err := os.WriteFile(exe, []byte("MZ not-really"), 0o600); err != nil {
		t.Fatal(err)
	}
	assetsDir := filepath.Join(dir, "assets")
	src := &oneShotSource{assets: []extractor.Asset{
		{Path: "assets/GenSenRounded-M-test.woff2", Data: buildSyntheticWOFF2(t)},
	}}
	ex := &extractor.Extractor{
		Source:    func(context.Context, string) (extractor.AssetSource, error) { return src, nil },
		LatinFont: true,
	}
	res, err := ex.Extract(context.Background(), exe, assetsDir)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	want := filepath.Join(assetsDir, "fonts", "app-font.ttf")
	if res.LatinFontPath != want || res.LatinFontBytes <= 0 {
		t.Fatalf("fuente latina = %q (%d)", res.LatinFontPath, res.LatinFontBytes)
	}
	data, err := os.ReadFile(want)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte{0x00, 0x01, 0x00, 0x00}) {
		t.Fatalf("cabecera TTF = %x", data[:4])
	}
}

func TestExtractLatinFontWithSkipFonts(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "fake.exe")
	if err := os.WriteFile(exe, []byte("MZ not-really"), 0o600); err != nil {
		t.Fatal(err)
	}
	assetsDir := filepath.Join(dir, "assets")
	src := &oneShotSource{assets: []extractor.Asset{
		{Path: "assets/GenSenRounded-M-test.woff2", Data: buildSyntheticWOFF2(t)},
		{Path: "assets/OtraFuente.woff2", Data: buildSyntheticWOFF2(t)},
		{Path: "assets/app.js", Data: []byte("<app/>")},
	}}
	ex := &extractor.Extractor{
		Source:    func(context.Context, string) (extractor.AssetSource, error) { return src, nil },
		SkipFonts: true,
		LatinFont: true,
	}
	res, err := ex.Extract(context.Background(), exe, assetsDir)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	want := filepath.Join(assetsDir, "fonts", "app-font.ttf")
	if res.LatinFontPath != want || res.LatinFontSource != "GenSenRounded-M-test.woff2" {
		t.Fatalf("fuente latina = %q desde %q", res.LatinFontPath, res.LatinFontSource)
	}
	if data, err := os.ReadFile(want); err != nil || len(data) == 0 {
		t.Fatalf("app-font.ttf = %d bytes, err=%v", len(data), err)
	}
	// Los .woff2 no se guardan…
	for _, name := range []string{"GenSenRounded-M-test.woff2", "OtraFuente.woff2"} {
		if _, err := os.Stat(filepath.Join(assetsDir, "assets", name)); !os.IsNotExist(err) {
			t.Fatalf("%s no debía guardarse (err=%v)", name, err)
		}
	}
	// …pero el resto de assets sí.
	if data, err := os.ReadFile(filepath.Join(assetsDir, "assets", "app.js")); err != nil || string(data) != "<app/>" {
		t.Fatalf("app.js = %q err=%v", data, err)
	}
	if res.SkippedFonts != 1 {
		t.Fatalf("SkippedFonts = %d, quiero 1 (sólo el no latino)", res.SkippedFonts)
	}
}
