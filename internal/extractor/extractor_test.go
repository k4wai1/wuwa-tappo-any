package extractor

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
)

func TestVerifyFileSyntheticContainer(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fake-setup.exe")
	content := append([]byte("MZ stub ..."), []byte(PayloadMarker)...)
	content = append(content, []byte("padding")...)
	content = append(content, []byte("MZ child-nsis")...)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	v, err := VerifyFile(path)
	if err != nil {
		t.Fatalf("VerifyFile error: %v", err)
	}
	if v.MatchesRecommended {
		t.Fatal("hash sintético no puede coincidir con el recomendado")
	}
	if v.Warning == "" || !strings.Contains(v.Warning, "1.0.6") {
		t.Fatalf("falta advertencia explícita: %q", v.Warning)
	}
	if v.Container != ContainerInstaller {
		t.Fatalf("Container = %s", v.Container)
	}
	if v.PayloadOffset != int64(len("MZ stub ...")) {
		t.Fatalf("PayloadOffset = %d, quiero %d", v.PayloadOffset, len("MZ stub ..."))
	}
	if v.ChildPEOffset <= v.PayloadOffset {
		t.Fatalf("ChildPEOffset = %d", v.ChildPEOffset)
	}
	if len(v.SHA256) != 64 {
		t.Fatalf("SHA256 = %q", v.SHA256)
	}
}

func TestVerifyFileMissingAndDirectory(t *testing.T) {
	if _, err := VerifyFile(filepath.Join(t.TempDir(), "no.exe")); err == nil {
		t.Fatal("VerifyFile debió fallar con archivo inexistente")
	}
	if _, err := VerifyFile(t.TempDir()); err == nil {
		t.Fatal("VerifyFile debió fallar con directorio")
	}
}

type sliceSource struct {
	assets []Asset
	idx    int
}

func (s *sliceSource) Next(ctx context.Context) (Asset, error) {
	if err := ctx.Err(); err != nil {
		return Asset{}, err
	}
	if s.idx >= len(s.assets) {
		return Asset{}, io.EOF
	}
	a := s.assets[s.idx]
	s.idx++
	return a, nil
}

type reverseDecoder struct{}

func (reverseDecoder) Decode(src []byte) ([]byte, error) {
	out := append([]byte(nil), src...)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

func TestPipelineAndDirSink(t *testing.T) {
	dir := t.TempDir()
	src := &sliceSource{assets: []Asset{
		{Path: "assets/index.html", Data: []byte("raw")},
		{Path: "/assets/app.js", Data: []byte("sj."), Compressed: true},
	}}
	pipe := &Pipeline{Source: src, Decoder: reverseDecoder{}, Sink: DirSink{Root: dir}}
	n, err := pipe.Run(context.Background())
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if n != 2 {
		t.Fatalf("n = %d, quiero 2", n)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "assets", "index.html"))
	if err != nil || string(raw) != "raw" {
		t.Fatalf("index.html = %q err=%v", raw, err)
	}
	decoded, err := os.ReadFile(filepath.Join(dir, "assets", "app.js"))
	if err != nil || string(decoded) != ".js" {
		t.Fatalf("app.js = %q err=%v", decoded, err)
	}
}

func TestDirSinkRejectsTraversal(t *testing.T) {
	sink := DirSink{Root: t.TempDir()}
	for _, rel := range []string{"../evil", "/../evil", "a/../../evil", "..", ""} {
		if err := sink.PutAsset(context.Background(), rel, []byte("x")); err == nil {
			t.Fatalf("PutAsset(%q) debió fallar", rel)
		}
	}
}

func TestPipelineNoDecoder(t *testing.T) {
	src := &sliceSource{assets: []Asset{{Path: "a", Data: []byte("z"), Compressed: true}}}
	pipe := &Pipeline{Source: src, Sink: DirSink{Root: t.TempDir()}}
	if _, err := pipe.Run(context.Background()); !errors.Is(err, ErrNoDecoder) {
		t.Fatalf("err = %v, quiero ErrNoDecoder", err)
	}
}

func TestIsAssetPathValidation(t *testing.T) {
	good := []string{"/index.html", "/assets/app.js", "/assets/font.woff2", "/a/b/c.png"}
	for _, p := range good {
		if !isAssetPath([]byte(p)) {
			t.Fatalf("isAssetPath(%q) = false", p)
		}
	}
	bad := []string{
		"", "index.html", "/../secret.png", "/a/../b.png", "/a//b.png",
		"/a/./b.png", "/a/b", "/a/b.exe", "relative/x.png",
		"/a/b.png/../x",
	}
	for _, p := range bad {
		if isAssetPath([]byte(p)) {
			t.Fatalf("isAssetPath(%q) = true", p)
		}
	}
}

func nsisVarUnit(index int) uint16 {
	return uint16(index&0x7F) | uint16((index>>7)&0x7F)<<8
}

func TestNSISParseAndItems(t *testing.T) {
	var units []uint16
	addStr := func(f func()) int {
		pos := len(units)
		f()
		units = append(units, 0)
		return pos
	}
	addStr(func() {}) // string 0 vacío: marca tabla Unicode
	namePos := addStr(func() {
		units = append(units, 3, nsisVarUnit(26)) // $PLUGINSDIR
		for _, r := range `\wuwa-app.exe` {
			units = append(units, uint16(r))
		}
	})
	appPos := addStr(func() { units = append(units, 3, nsisVarUnit(53)) }) // $_21_
	var strBytes bytes.Buffer
	for _, u := range units {
		_ = binary.Write(&strBytes, binary.LittleEndian, u)
	}
	entriesOff := uint32(4 + 8*8)
	entries := make([]byte, 2*nsisCmdSize)
	binary.LittleEndian.PutUint32(entries[0:4], 5) // comando no-extracción
	binary.LittleEndian.PutUint32(entries[nsisCmdSize:nsisCmdSize+4], nsisCmdEXTRACTFILE)
	binary.LittleEndian.PutUint32(entries[nsisCmdSize+8:nsisCmdSize+12], uint32(namePos))
	binary.LittleEndian.PutUint32(entries[nsisCmdSize+12:nsisCmdSize+16], 0x1b39a)
	stringsOff := entriesOff + uint32(len(entries))
	langOff := stringsOff + uint32(strBytes.Len())
	raw := make([]byte, langOff)
	for k := 0; k < 8; k++ {
		binary.LittleEndian.PutUint32(raw[4+8*k:4+8*k+4], 0)
		binary.LittleEndian.PutUint32(raw[4+8*k+4:4+8*k+8], 0)
	}
	binary.LittleEndian.PutUint32(raw[4+8*2:4+8*2+4], entriesOff)
	binary.LittleEndian.PutUint32(raw[4+8*2+4:4+8*2+8], 2)
	binary.LittleEndian.PutUint32(raw[4+8*3:4+8*3+4], stringsOff)
	binary.LittleEndian.PutUint32(raw[4+8*4:4+8*4+4], langOff)
	copy(raw[entriesOff:], entries)
	copy(raw[stringsOff:], strBytes.Bytes())

	h, err := parseNSISHeader(raw)
	if err != nil {
		t.Fatalf("parseNSISHeader: %v", err)
	}
	if !h.unicode {
		t.Fatal("tabla debería detectarse Unicode")
	}
	got, err := h.decodeString(uint32(namePos))
	if err != nil || got != `$PLUGINSDIR\wuwa-app.exe` {
		t.Fatalf("decodeString name = %q err=%v", got, err)
	}
	got, err = h.decodeString(uint32(appPos))
	if err != nil || got != "$_21_" {
		t.Fatalf("decodeString app = %q err=%v", got, err)
	}
	items, err := nsisItems(h)
	if err != nil {
		t.Fatalf("nsisItems: %v", err)
	}
	if len(items) != 1 || items[0].name != `$PLUGINSDIR\wuwa-app.exe` || items[0].pos != 0x1b39a {
		t.Fatalf("items = %+v", items)
	}
	if !isAppItemName(items[0].name) || !isAppItemName("$_21_") || isAppItemName("other.dll") {
		t.Fatal("isAppItemName inesperado")
	}
}

func TestManifestRecordsPNGDimensionsAndSHA(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 3))
	img.Set(0, 0, color.RGBA{R: 0x11, G: 0x22, B: 0x33, A: 0xFF})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	sink := &manifestSink{dir: DirSink{Root: t.TempDir()}}
	if err := sink.PutAsset(context.Background(), "/assets/icon.png", buf.Bytes()); err != nil {
		t.Fatalf("PutAsset: %v", err)
	}
	if err := sink.write(context.Background(), RecommendedVersion); err != nil {
		t.Fatalf("write: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(sink.dir.Root, manifestFileName))
	if err != nil {
		t.Fatal(err)
	}
	var man Manifest
	if err := json.Unmarshal(raw, &man); err != nil {
		t.Fatal(err)
	}
	if len(man.Assets) != 1 {
		t.Fatalf("assets = %d", len(man.Assets))
	}
	a := man.Assets[0]
	if a.Path != "assets/icon.png" || a.Type != "png" || a.Width != 2 || a.Height != 3 || a.Size != int64(buf.Len()) || len(a.SHA256) != 64 {
		t.Fatalf("asset manifest = %+v", a)
	}
}

func TestAssetTableSyntheticPE(t *testing.T) {
	compress := func(data string) []byte {
		var b bytes.Buffer
		w := brotli.NewWriter(&b)
		if _, err := w.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	type pair struct{ path, body string }
	pairs := []pair{{"/index.html", "<html>hola</html>"}, {"/assets/app.js", "console.log(1)"}}
	const (
		peOff    = 0x40
		optOff   = peOff + 24
		optSize  = 0xF0
		secOff   = optOff + optSize
		rawPtr   = 0x200
		rawVA    = 0x1000
		imageB64 = uint64(0x140000000)
	)
	var blob bytes.Buffer
	type rec struct {
		off, length uint32
	}
	var pathRecs, dataRecs []rec
	for _, p := range pairs {
		pathRecs = append(pathRecs, rec{uint32(blob.Len()), uint32(len(p.path))})
		blob.WriteString(p.path)
		comp := compress(p.body)
		dataRecs = append(dataRecs, rec{uint32(blob.Len()), uint32(len(comp))})
		blob.Write(comp)
	}
	for len(blob.Bytes())%8 != 0 {
		blob.WriteByte(0)
	}
	for i := range pairs {
		for _, r := range []rec{pathRecs[i], dataRecs[i]} {
			var tmp [16]byte
			binary.LittleEndian.PutUint64(tmp[0:8], imageB64+rawVA+uint64(r.off))
			binary.LittleEndian.PutUint32(tmp[8:12], r.length)
			binary.LittleEndian.PutUint32(tmp[12:16], 0)
			blob.Write(tmp[:])
		}
	}

	file := make([]byte, rawPtr+blob.Len())
	file[0], file[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(file[0x3c:0x40], peOff)
	copy(file[peOff:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(file[peOff+4:peOff+6], 0x8664)
	binary.LittleEndian.PutUint16(file[peOff+6:peOff+8], 1)
	binary.LittleEndian.PutUint16(file[peOff+20:peOff+22], optSize)
	binary.LittleEndian.PutUint16(file[optOff:optOff+2], 0x20b)
	binary.LittleEndian.PutUint64(file[optOff+24:optOff+32], imageB64)
	copy(file[secOff:secOff+8], ".rdata\x00\x00")
	binary.LittleEndian.PutUint32(file[secOff+8:secOff+12], uint32(blob.Len()))
	binary.LittleEndian.PutUint32(file[secOff+12:secOff+16], rawVA)
	binary.LittleEndian.PutUint32(file[secOff+16:secOff+20], uint32(blob.Len()))
	binary.LittleEndian.PutUint32(file[secOff+20:secOff+24], rawPtr)
	copy(file[rawPtr:], blob.Bytes())

	path := filepath.Join(t.TempDir(), "synthetic.exe")
	if err := os.WriteFile(path, file, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	pe, err := parsePE(f, 0, int64(len(file)))
	if err != nil {
		t.Fatalf("parsePE: %v", err)
	}
	recs, ok, err := locateAssetTable(context.Background(), f, pe, int64(len(file)))
	if err != nil || !ok {
		t.Fatalf("locateAssetTable ok=%v err=%v", ok, err)
	}
	if len(recs) != len(pairs) {
		t.Fatalf("recs = %d", len(recs))
	}
	src, err := openAppAssetSource(context.Background(), f, int64(len(file)))
	if err != nil {
		t.Fatalf("openAppAssetSource: %v", err)
	}
	res, err := (&Extractor{Source: func(context.Context, string) (AssetSource, error) { return src, nil }}).Extract(context.Background(), path, filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if res.Assets != len(pairs) {
		t.Fatalf("assets = %d", res.Assets)
	}
}

func TestExtractInjectedSourceWritesManifest(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "fake.exe")
	if err := os.WriteFile(exe, []byte("MZ not-really"), 0o600); err != nil {
		t.Fatal(err)
	}
	assetsDir := filepath.Join(dir, "assets")
	src := &sliceSource{assets: []Asset{{Path: "palette.txt", Data: []byte("ok")}}}
	ex := &Extractor{Source: func(context.Context, string) (AssetSource, error) { return src, nil }}
	res, err := ex.Extract(context.Background(), exe, assetsDir)
	if err != nil {
		t.Fatalf("Extract con source error: %v", err)
	}
	if res.Verification.Warning == "" {
		t.Fatal("falta advertencia de hash")
	}
	if res.Assets != 1 {
		t.Fatalf("Assets = %d", res.Assets)
	}
	if data, err := os.ReadFile(filepath.Join(assetsDir, "palette.txt")); err != nil || string(data) != "ok" {
		t.Fatalf("asset = %q err=%v", data, err)
	}
	raw, err := os.ReadFile(res.ManifestPath)
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	var man Manifest
	if err := json.Unmarshal(raw, &man); err != nil {
		t.Fatalf("manifest JSON: %v", err)
	}
	if man.Schema != 1 || len(man.Assets) != 1 || man.Assets[0].Path != "palette.txt" || man.Assets[0].Type != "txt" {
		t.Fatalf("manifest inesperado: %+v", man)
	}
}

func TestPipelineAndExtractorSkipFonts(t *testing.T) {
	fontPayload := []byte("font-bytes-123")
	dir := t.TempDir()
	src := &sliceSource{assets: []Asset{
		{Path: "assets/Inter.woff2", Data: []byte("2ffow.tnerretnI"), Compressed: true},
		{Path: "assets/app.js", Data: []byte("sj."), Compressed: true},
	}}
	pipe := &Pipeline{Source: src, Decoder: reverseDecoder{}, Sink: DirSink{Root: dir}, SkipFonts: true}
	n, err := pipe.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if n != 1 {
		t.Fatalf("n = %d, quiero 1", n)
	}
	if pipe.SkippedFonts != 1 || pipe.SkippedBytes != int64(len("2ffow.tnerretnI")) {
		t.Fatalf("skipped = %d/%d", pipe.SkippedFonts, pipe.SkippedBytes)
	}
	if _, err := os.Stat(filepath.Join(dir, "assets", "Inter.woff2")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("woff2 no debía escribirse: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "assets", "app.js")); err != nil {
		t.Fatalf("app.js faltante: %v", err)
	}

	exeDir := t.TempDir()
	exe := filepath.Join(exeDir, "fake.exe")
	if err := os.WriteFile(exe, []byte("MZ not-really"), 0o600); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(exeDir, "out")
	src2 := &sliceSource{assets: []Asset{
		{Path: "assets/Inter.woff2", Data: []byte("2ffow.tnerretnI"), Compressed: true},
		{Path: "palette.txt", Data: []byte("ok")},
	}}
	ex := &Extractor{
		Source:    func(context.Context, string) (AssetSource, error) { return src2, nil },
		Decoder:   reverseDecoder{},
		SkipFonts: true,
	}
	res, err := ex.Extract(context.Background(), exe, outDir)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if res.Assets != 1 || res.SkippedFonts != 1 || res.SkippedBytes != int64(len("2ffow.tnerretnI")) {
		t.Fatalf("resultado inesperado: %+v", res)
	}
	raw, err := os.ReadFile(res.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var man Manifest
	if err := json.Unmarshal(raw, &man); err != nil {
		t.Fatal(err)
	}
	if man.SkippedFonts != 1 || man.SkippedBytes != int64(len("2ffow.tnerretnI")) || len(man.Assets) != 1 {
		t.Fatalf("manifest inesperado: %+v", man)
	}
	if _, err := os.Stat(filepath.Join(outDir, "assets", "Inter.woff2")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("woff2 no debía quedar en salida: %v", err)
	}
	_ = fontPayload
}
