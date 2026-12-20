package assetcache

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.NRGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type fakeActivity struct {
	raw json.RawMessage
	err error
}

func (f fakeActivity) ActivityConfig(context.Context) (json.RawMessage, error) {
	return f.raw, f.err
}

func TestEnsureCatalogCacheHitAndTimestampChange(t *testing.T) {
	host := "https://assets.example.invalid"
	var indexHits, catalogHits atomic.Int32
	indexServer := func(w http.ResponseWriter, r *http.Request) {
		indexHits.Add(1)
		switch r.URL.Path {
		case "/app/json-host/appearance_asset_host.json":
			q := "2"
			if strings.Contains(r.URL.RawQuery, "t=") && catalogHits.Load() == 0 {
				q = "1"
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"url": host + "/app/asset-json/appearance_asset.json?t=" + q,
			})
		case "/app/asset-json/appearance_asset.json":
			catalogHits.Add(1)
			if catalogHits.Load() == 1 {
				_, _ = w.Write([]byte(`{"character_skin":{"1":{"url":"character/a.png?v=1"}}}`))
			} else {
				_, _ = w.Write([]byte(`{"character_skin":{"1":{"url":"character/a.png?v=2"},"2":{"url":"character/b.png?v=2"}}}`))
			}
		default:
			http.NotFound(w, r)
		}
	}
	var hostHits atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "assets.example.invalid" {
			hostHits.Add(1)
			rec := httptest.NewRecorder()
			indexServer(rec, req)
			return rec.Result(), nil
		}
		return nil, errors.New("host inesperado")
	})}

	root := t.TempDir()
	st, err := New(Config{Root: root, HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	act1 := fakeActivity{raw: json.RawMessage(`{"server_time":1,"assets_host":"` + host + `/","assets_json_ts":100}`)}
	status, err := st.SyncCatalog(ctx, act1)
	if err != nil {
		t.Fatal(err)
	}
	if !status.Downloaded || status.FromCache || status.AssetsJSONTs != 100 {
		t.Fatalf("estado inesperado: %+v", status)
	}
	if status.Counts[KindCharacter] != 1 {
		t.Fatalf("conteo character = %d", status.Counts[KindCharacter])
	}

	// Mismo timestamp: caché sin red.
	indexBefore, catalogBefore := indexHits.Load(), catalogHits.Load()
	status, err = st.SyncCatalog(ctx, act1)
	if err != nil {
		t.Fatal(err)
	}
	if !status.FromCache || !status.NotModified == false {
		t.Fatalf("debe venir de caché: %+v", status)
	}
	if indexHits.Load() != indexBefore || catalogHits.Load() != catalogBefore {
		t.Fatal("no debería volver a descargar con el mismo assets_json_ts")
	}

	// Nuevo assets_json_ts: invalida y descarga de nuevo.
	act2 := fakeActivity{raw: json.RawMessage(`{"server_time":2,"assets_host":"` + host + `","assets_json_ts":200}`)}
	status, err = st.SyncCatalog(ctx, act2)
	if err != nil {
		t.Fatal(err)
	}
	if !status.Downloaded || status.AssetsJSONTs != 200 || status.Counts[KindCharacter] != 2 {
		t.Fatalf("estado inesperado tras cambio: %+v", status)
	}
	// Un Store nuevo lee catálogo y metadatos persistidos.
	st2, err := New(Config{Root: root, HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	status, err = st2.SyncCatalog(ctx, act2)
	if err != nil {
		t.Fatal(err)
	}
	if !status.FromCache {
		t.Fatalf("nuevo store debe reutilizar caché: %+v", status)
	}
}

func TestEnsureCatalogNotModifiedValidator(t *testing.T) {
	base := "http://" + "127.0.0.1:1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/json-host/appearance_asset_host.json":
			_ = json.NewEncoder(w).Encode(map[string]string{"url": base + "/app/asset-json/appearance_asset.json"})
		case "/app/asset-json/appearance_asset.json":
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.Header().Set("ETag", `"v1"`)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"v1"`)
			_, _ = w.Write([]byte(`{"emote":{"e1":{"url":"emote/x.png"}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL

	root := t.TempDir()
	st, err := New(Config{Root: root, HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := st.EnsureCatalog(ctx, srv.URL, 10); err != nil {
		t.Fatal(err)
	}
	status, err := st.EnsureCatalog(ctx, srv.URL, 20)
	if err != nil {
		t.Fatal(err)
	}
	if !status.NotModified || !status.FromCache {
		t.Fatalf("esperaba 304 reutilizando catálogo: %+v", status)
	}
	if status.AssetsJSONTs != 20 {
		t.Fatalf("assets_json_ts no actualizado: %d", status.AssetsJSONTs)
	}
	if status.Counts[KindEmote] != 1 {
		t.Fatalf("catálogo perdido: %+v", status.Counts)
	}
}

func TestResolveBaseFallbackAndRemoteDemand(t *testing.T) {
	pngData := testPNG(t, 4, 4)
	var pngHits atomic.Int32
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/app/json-host/appearance_asset_host.json":
			_ = json.NewEncoder(w).Encode(map[string]string{"url": srvURL + "/app/asset-json/appearance_asset.json"})
		case r.URL.Path == "/app/asset-json/appearance_asset.json":
			_, _ = w.Write([]byte(`{"emote":{"e1":{"url":"emote/from_remote.png"}},"accessory":{"a1":{"url":"accessory/in_base.png"}}}`))
		case r.URL.Path == "/emote/from_remote.png":
			pngHits.Add(1)
			if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
				t.Errorf("el cliente de assets no debe enviar credenciales")
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	baseDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(baseDir, "accessory"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "accessory", "in_base.png"), pngData, 0o644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	st, err := New(Config{Root: root, BaseDir: baseDir, HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	status, err := st.EnsureCatalog(ctx, srv.URL, 1)
	if err != nil {
		t.Fatal(err)
	}
	if status.Counts[KindEmote] != 1 || status.Counts[KindAccessory] != 1 {
		t.Fatalf("catálogo incompleto: %+v", status.Counts)
	}
	if pngHits.Load() != 0 {
		t.Fatal("sincronizar catálogo no debe descargar PNG")
	}

	// Fallback al directorio local del BYO-EXE, sin red.
	baseAsset, err := st.Resolve(ctx, "accessory/in_base.png")
	if err != nil {
		t.Fatal(err)
	}
	if baseAsset.Source != "base" || pngHits.Load() != 0 {
		t.Fatalf("esperaba fallback base sin red: %+v hits=%d", baseAsset, pngHits.Load())
	}

	// Bajo demanda: descarga solo el solicitado y luego lo sirve de caché.
	asset, err := st.Resolve(ctx, "emote/from_remote.png")
	if err != nil {
		t.Fatal(err)
	}
	if asset.Source != "remote" || pngHits.Load() != 1 {
		t.Fatalf("descarga remota inesperada: %+v hits=%d", asset, pngHits.Load())
	}
	if fi, err := os.Stat(asset.Path); err != nil || fi.Size() != int64(len(pngData)) {
		t.Fatalf("archivo en caché inválido: %v", err)
	}
	again, err := st.Resolve(ctx, "emote/from_remote.png")
	if err != nil {
		t.Fatal(err)
	}
	if again.Source != "cache" || pngHits.Load() != 1 {
		t.Fatalf("segunda resolución debe venir de caché: %+v hits=%d", again, pngHits.Load())
	}
	// No deben quedar temporales de escritura atómica.
	entries, _ := os.ReadDir(filepath.Join(root, "emote"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Fatalf("temporal residual: %s", e.Name())
		}
	}
}

func TestPathTraversalAndHostValidation(t *testing.T) {
	root := t.TempDir()
	st, err := New(Config{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	bad := []string{
		"../../etc/passwd",
		"character/../../../etc/x.png",
		`character\..\..\x.png`,
		"/absolute/path.png",
		"character/a.exe",
		"https://evil.example/steal.png",
		"character/bad name.png",
	}
	for _, raw := range bad {
		if _, err := st.Resolve(ctx, raw); err == nil {
			t.Errorf("Resolve(%q) debía fallar", raw)
		}
	}
	if _, _, err := splitAssetRef("https://assets.example", "character/../x.png"); err == nil {
		t.Error("segmento .. debía fallar")
	}
	if _, _, err := splitAssetRef("https://assets.example", "http://assets.example/x.png"); err == nil {
		t.Error("http en assets_host https debía fallar")
	}
	if _, _, err := splitAssetRef("https://assets.example", "https://evil.example/x.png"); err == nil {
		t.Error("host distinto debía fallar")
	}
	// El catálogo con URL maliciosa se rechaza completo al parsear.
	if _, err := parseCatalog([]byte(`{"emote":{"x":{"url":"../../etc/passwd"}}}`)); err == nil {
		t.Error("catálogo con traversal debía fallar")
	}
	// Nada se escribió fuera del root.
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "x.png")); err == nil {
		t.Error("se escribió fuera de Root")
	}
}

func TestResolveAtomicFailureLeavesNoPartialFile(t *testing.T) {
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/json-host/appearance_asset_host.json":
			_ = json.NewEncoder(w).Encode(map[string]string{"url": srvURL + "/app/asset-json/appearance_asset.json"})
		case "/app/asset-json/appearance_asset.json":
			_, _ = w.Write([]byte(`{"emote":{"e1":{"url":"emote/big.png"}}}`))
		case "/emote/big.png":
			_, _ = w.Write(bytes.Repeat([]byte("A"), 2048))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	root := t.TempDir()
	st, err := New(Config{Root: root, HTTPClient: srv.Client(), MaxAssetBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := st.EnsureCatalog(ctx, srv.URL, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Resolve(ctx, "emote/big.png"); err == nil {
		t.Fatal("respuesta por encima del límite debía fallar")
	}
	if _, err := os.Stat(filepath.Join(root, "emote", "big.png")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("no debe quedar archivo parcial: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "emote"))
	if len(entries) != 0 {
		t.Fatalf("no deben quedar temporales: %v", entries)
	}
}

func TestResolveConcurrentDeduplication(t *testing.T) {
	pngData := testPNG(t, 2, 2)
	var srvURL string
	var hits atomic.Int32
	gate := make(chan struct{})
	var started sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/json-host/appearance_asset_host.json":
			_ = json.NewEncoder(w).Encode(map[string]string{"url": srvURL + "/app/asset-json/appearance_asset.json"})
		case "/app/asset-json/appearance_asset.json":
			_, _ = w.Write([]byte(`{"character_skin":{"1":{"url":"character/dup.png"}}}`))
		case "/character/dup.png":
			hits.Add(1)
			started.Do(func() { time.Sleep(150 * time.Millisecond); close(gate) })
			<-gate
			_, _ = w.Write(pngData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	st, err := New(Config{Root: t.TempDir(), HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := st.EnsureCatalog(ctx, srv.URL, 1); err != nil {
		t.Fatal(err)
	}
	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	sources := make(chan string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a, err := st.Resolve(ctx, "character/dup.png")
			if err != nil {
				errs <- err
				return
			}
			sources <- a.Source
		}()
	}
	wg.Wait()
	close(errs)
	close(sources)
	for err := range errs {
		t.Fatalf("Resolve concurrente: %v", err)
	}
	for s := range sources {
		if s != "remote" && s != "cache" {
			t.Fatalf("origen inesperado: %q", s)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("peticiones al servidor = %d, quiero 1", hits.Load())
	}
}

func TestPruneCacheEvictsOldest(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "emote")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "old.png")
	mid := filepath.Join(dir, "mid.png")
	for i, p := range []string{old, mid} {
		if err := os.WriteFile(p, bytes.Repeat([]byte("x"), 400), 0o644); err != nil {
			t.Fatal(err)
		}
		ts := time.Now().Add(time.Duration(i-2) * time.Hour)
		_ = os.Chtimes(p, ts, ts)
	}
	st, err := New(Config{Root: root, MaxCacheBytes: 700})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.pruneCache("emote/new.png"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("el más antiguo debía expulsarse: %v", err)
	}
	if _, err := os.Stat(mid); err != nil {
		t.Errorf("mid debía conservarse: %v", err)
	}
}

func TestCheckLatestGlobalOnlyReports(t *testing.T) {
	var installerFetched atomic.Bool
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/json-host/latest-global_host.json":
			_ = json.NewEncoder(w).Encode(map[string]string{"url": srvURL + "/app/version-json/latest-global.json?t=1"})
		case "/app/version-json/latest-global.json":
			_, _ = w.Write([]byte(`{"version":"1.0.7","pub_date":"2026-01-01T00:00:00Z","platforms":{"windows-x86_64":{"url":"` + srvURL + `/app/x/setup.exe","signature":"sig"}}}`))
		default:
			if strings.HasSuffix(r.URL.Path, ".exe") {
				installerFetched.Store(true)
			}
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	st, err := New(Config{Root: t.TempDir(), HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	info, err := st.CheckLatestGlobal(context.Background(), srv.URL, "1.0.6")
	if err != nil {
		t.Fatal(err)
	}
	if !info.HasUpdate || info.Latest != "1.0.7" || info.Current != "1.0.6" {
		t.Fatalf("info inesperada: %+v", info)
	}
	if installerFetched.Load() {
		t.Fatal("no debe descargar el instalador")
	}
	same, err := st.CheckLatestGlobal(context.Background(), srv.URL, "1.0.7")
	if err != nil {
		t.Fatal(err)
	}
	if same.HasUpdate {
		t.Fatalf("misma versión no debe marcar update: %+v", same)
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.7", "1.0.6", 1},
		{"1.0.10", "1.0.6", 1},
		{"1.0.6", "1.0.6", 0},
		{"v1.0.6", "1.0.6", 0},
		{"1.0.6", "1.0.7", -1},
		{"2.0", "1.9.9", 1},
	}
	for _, c := range cases {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareVersions(%q,%q)=%d, quiero %d", c.a, c.b, got, c.want)
		}
	}
}

func TestParseActivityConfigDefaults(t *testing.T) {
	act, err := ParseActivityConfig([]byte(`{"server_time":10,"assets_json_ts":55}`))
	if err != nil {
		t.Fatal(err)
	}
	if act.AssetsHost != DefaultAssetsHost || act.AssetsJSONTs != 55 {
		t.Fatalf("activity inesperada: %+v", act)
	}
	if _, err := ParseActivityConfig([]byte(`not-json`)); err == nil {
		t.Fatal("json inválido debía fallar")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDiskCatalogParsedOncePerRoot(t *testing.T) {
	root := t.TempDir()
	catalog := `{"character_skin":{"1":{"url":"character/a.png"}}}`
	path := filepath.Join(root, appearanceAssetFile)
	if err := os.WriteFile(path, []byte(catalog), 0o644); err != nil {
		t.Fatal(err)
	}
	first, err := New(Config{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := first.Lookup(KindCharacter, "1"); !ok {
		t.Fatal("el primer Store debe cargar el catálogo")
	}
	// Se guarda la clave original (tamaño/mtime) ANTES de corromper el archivo.
	orig, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Mismo tamaño/mtime pero contenido inválido: si el segundo Store
	// re-parseara el archivo, el catálogo fallaría y quedaría vacío.
	invalid := strings.Repeat("#", len(catalog))
	if err := os.WriteFile(path, []byte(invalid), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, orig.ModTime(), orig.ModTime()); err != nil {
		t.Fatal(err)
	}
	second, err := New(Config{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := second.Lookup(KindCharacter, "1"); !ok {
		t.Fatal("el segundo Store debe reutilizar el catálogo ya parseado en memoria")
	}
	// Si el archivo cambia de verdad (tamaño), se re-parsea.
	if err := os.WriteFile(path, []byte(catalog+" "), 0o644); err != nil {
		t.Fatal(err)
	}
	third, err := New(Config{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := third.Lookup(KindCharacter, "1"); !ok {
		t.Fatal("tras cambiar el archivo en disco debe re-parsear el catálogo válido")
	}
}

func TestEnsureCatalogReusesSharedParseWithoutNetwork(t *testing.T) {
	root := t.TempDir()
	host := "https://assets.example.invalid"
	meta := catalogMeta{AssetsHost: host, AssetsJSONTs: 7}
	if err := writeFileAtomic(filepath.Join(root, appearanceAssetFile),
		[]byte(`{"character_skin":{"9":{"url":"character/z.png"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rawMeta, _ := json.Marshal(meta)
	if err := os.WriteFile(filepath.Join(root, catalogMetaFile), rawMeta, 0o644); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		hits.Add(1)
		return nil, errors.New("red prohibida")
	})}
	st, err := New(Config{Root: root, HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	status, err := st.EnsureCatalog(context.Background(), host, 7)
	if err != nil {
		t.Fatal(err)
	}
	if !status.FromCache || hits.Load() != 0 {
		t.Fatalf("debe venir de la caché compartida sin red: %+v hits=%d", status, hits.Load())
	}
}

func TestLookupBaseIndexesEmbeddedAssetsOnce(t *testing.T) {
	InvalidateBaseIndex()
	t.Cleanup(InvalidateBaseIndex)
	base := t.TempDir()
	assets := filepath.Join(base, "assets")
	if err := os.MkdirAll(assets, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(assets, "role_1501_1001_body_1-hAgyAGyx.png")
	if err := os.WriteFile(file, testPNG(t, 4, 4), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok := lookupBase(base, "character/role_1501_1001_body_1.png")
	if !ok || got != file {
		t.Fatalf("lookupBase = %q ok=%v, quiero %q", got, ok, file)
	}
	// InvalidateBaseIndex hace visibles archivos nuevos sin reiniciar.
	other := filepath.Join(assets, "role_1603_1005_body_1-hAsh0001.png")
	if err := os.WriteFile(other, testPNG(t, 4, 4), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := lookupBase(base, "character/role_1603_1005_body_1.png"); ok {
		t.Fatal("el índice antiguo no debe ver el archivo nuevo")
	}
	InvalidateBaseIndex()
	if got, ok := lookupBase(base, "character/role_1603_1005_body_1.png"); !ok || got != other {
		t.Fatalf("tras invalidar = %q ok=%v", got, ok)
	}
}

func TestDisplayNameRejectsTechnicalNames(t *testing.T) {
	cases := []struct {
		entry Entry
		want  string
	}{
		{Entry{Name: "Jiuyan"}, "Jiuyan"},
		{Entry{Title: "Aero Accesorio"}, "Aero Accesorio"},
		{Entry{Name: "  "}, ""},
		{Entry{Name: "249ef5fc-64e4-4f52-92c9-bc01aae0b1d0"}, ""},
		{Entry{Name: "role_1603_1005"}, ""},
		{Entry{Name: "accessory_1057"}, ""},
		{Entry{Name: "character/body.png"}, ""},
		{Entry{Name: "body.png"}, ""},
		{Entry{Name: "12345"}, ""},
		{Entry{Name: "https://host/x.png"}, ""},
		{Entry{Label: "Banner"}, "Banner"},
	}
	for _, c := range cases {
		if got := c.entry.DisplayName(); got != c.want {
			t.Errorf("DisplayName(%+v) = %q, quiero %q", c.entry, got, c.want)
		}
	}
}

func TestOpenRefreshesBaseDirOnSameRoot(t *testing.T) {
	root := t.TempDir()
	first, err := Open(Config{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	second, err := Open(Config{Root: root, BaseDir: base})
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("el mismo Root debe reutilizar el Store")
	}
	if second.BaseDir() != base {
		t.Fatalf("BaseDir = %q, quiero %q (aportar el .exe no debe dejar el índice viejo)",
			second.BaseDir(), base)
	}
}
