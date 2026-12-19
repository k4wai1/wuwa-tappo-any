package assetcache

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

type countingClient struct {
	calls int
}

func (c *countingClient) HTTPClient() *http.Client {
	return &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		c.calls++
		return nil, errors.New("red prohibida en test local")
	})}
}

func TestResolveLocalCacheAndBase(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	pngData := testPNG(t, 8, 8)

	cachePNG := filepath.Join(root, "character", "h_1.png")
	if err := os.MkdirAll(filepath.Dir(cachePNG), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachePNG, pngData, 0o644); err != nil {
		t.Fatal(err)
	}
	basePNG := filepath.Join(base, "assets", "h_2-hash.png")
	if err := os.MkdirAll(filepath.Dir(basePNG), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(basePNG, pngData, 0o644); err != nil {
		t.Fatal(err)
	}

	client := &countingClient{}
	st, err := New(Config{Root: root, BaseDir: base, HTTPClient: client.HTTPClient()})
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.ResolveLocal("character/h_1.png")
	if err != nil || a.Source != "cache" || a.Path != cachePNG {
		t.Fatalf("caché local = %+v, %v", a, err)
	}
	a, err = st.ResolveLocal("character/h_2.png")
	if err != nil || a.Source != "base" || a.Path != basePNG {
		t.Fatalf("base local = %+v, %v", a, err)
	}
	if _, err := st.ResolveLocal("character/missing.png"); err == nil {
		t.Fatal("se esperaba error sin asset local")
	}
	if client.calls != 0 {
		t.Fatalf("ResolveLocal no debe usar red (calls=%d)", client.calls)
	}
}

func TestLocalCharacterPicksCachedSkin(t *testing.T) {
	root := t.TempDir()
	cat := `{"character_skin":{"200":{"url":"character/h_2.png"},"100":{"url":"character/h_1.png"}}}`
	if err := os.WriteFile(filepath.Join(root, "appearance_asset.json"), []byte(cat), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "character"), 0o755); err != nil {
		t.Fatal(err)
	}
	pngData := testPNG(t, 8, 8)
	if err := os.WriteFile(filepath.Join(root, "character", "h_2.png"), pngData, 0o644); err != nil {
		t.Fatal(err)
	}
	client := &countingClient{}
	st, err := New(Config{Root: root, HTTPClient: client.HTTPClient()})
	if err != nil {
		t.Fatal(err)
	}
	id, a, rawURL, ok := st.LocalCharacter()
	if !ok || id != "200" || a.Source != "cache" || rawURL != "character/h_2.png" {
		t.Fatalf("LocalCharacter = id=%q asset=%+v url=%q ok=%v", id, a, rawURL, ok)
	}
	if client.calls != 0 {
		t.Fatalf("LocalCharacter no debe usar red (calls=%d)", client.calls)
	}
}
