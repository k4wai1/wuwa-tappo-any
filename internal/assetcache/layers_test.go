package assetcache

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestNormalizeCharacterLayerActionAndSelection(t *testing.T) {
	if NormalizeCharacterLayerAction("body", 2) != 2 || NormalizeCharacterLayerAction("body", 3) != 3 ||
		NormalizeCharacterLayerAction("body", 9) != 1 || NormalizeCharacterLayerAction("body", 1) != 1 {
		t.Fatal("normalización body incorrecta")
	}
	if NormalizeCharacterLayerAction("head", 2) != 2 || NormalizeCharacterLayerAction("head", 3) != 1 ||
		NormalizeCharacterLayerAction("head", 1) != 1 {
		t.Fatal("normalización head incorrecta")
	}
	entry := Entry{
		Body1: &Layer{URL: "character/body1.png"},
		Body2: &Layer{URL: "character/body2.png"},
		Body3: &Layer{URL: "character/body3.png"},
		Head1: &Layer{URL: "character/head1.png"},
		Head2: &Layer{URL: "character/head2.png"},
	}
	for _, tc := range []struct {
		layer  string
		action int
		name   string
		l      *Layer
	}{
		{"body", 1, "body1", entry.Body1}, {"body", 2, "body2", entry.Body2}, {"body", 3, "body3", entry.Body3},
		{"body", 7, "body1", entry.Body1}, {"head", 1, "head1", entry.Head1},
		{"head", 2, "head2", entry.Head2}, {"head", 3, "head1", entry.Head1},
	} {
		name, l := CharacterSkinLayer(entry, tc.layer, tc.action)
		if name != tc.name || l != tc.l {
			t.Errorf("CharacterSkinLayer(%s,%d) = %s, quiero %s", tc.layer, tc.action, name, tc.name)
		}
	}
}
func TestResolveCharacterLayersStrictOnDemand(t *testing.T) {
	pngData := testPNG(t, 4, 4)
	var mu sync.Mutex
	var requested []string
	host := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/json-host/appearance_asset_host.json":
			_ = json.NewEncoder(w).Encode(map[string]string{"url": host + "/app/asset-json/appearance_asset.json?t=1"})
		case "/app/asset-json/appearance_asset.json":
			cat := map[string]any{
				"character_skin": map[string]any{
					"1": map[string]any{
						"url":   "character/base.png",
						"body1": map[string]any{"url": "character/body1.png"},
						"body2": map[string]any{"url": "character/body2.png"},
						"body3": map[string]any{"url": "character/body3.png"},
						"head1": map[string]any{"url": "character/head1.png"},
						"head2": map[string]any{"url": "character/head2.png"},
					},
				},
				"accessory": map[string]any{"9": map[string]any{"url": "accessory/a9.png", "offset_x": 4, "offset_y": -2}},
			}
			_ = json.NewEncoder(w).Encode(cat)
		default:
			mu.Lock()
			requested = append(requested, r.URL.Path)
			mu.Unlock()
			if r.URL.Path == "/character/missing.png" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngData)
		}
	}))
	defer srv.Close()
	host = srv.URL

	root := t.TempDir()
	st, err := New(Config{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	act := fakeActivity{raw: json.RawMessage(fmt.Sprintf(`{"assets_host":"%s","assets_json_ts":1}`, srv.URL))}
	if _, err := st.SyncCatalog(context.Background(), act); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	requested = nil
	mu.Unlock()

	layers, err := st.ResolveCharacterLayers(context.Background(), "1", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(layers) != 2 || layers[0].Layer != "body2" || layers[1].Layer != "head2" {
		t.Fatalf("layers = %+v", layers)
	}
	if layers[0].Asset.Source != "remote" || layers[1].Asset.Source != "remote" {
		t.Fatalf("origen = %+v", layers)
	}
	acc, entry, err := st.ResolveAccessory(context.Background(), "9")
	if err != nil {
		t.Fatal(err)
	}
	if entry.OffsetX != 4 || entry.OffsetY != -2 || acc.Source != "remote" {
		t.Fatalf("accesorio = %+v entry=%+v", acc, entry)
	}

	mu.Lock()
	got := append([]string(nil), requested...)
	mu.Unlock()
	want := map[string]bool{"/character/body2.png": true, "/character/head2.png": true, "/accessory/a9.png": true}
	if len(got) != len(want) {
		t.Fatalf("peticiones = %v, quiero sólo %v", got, want)
	}
	for _, p := range got {
		if !want[p] {
			t.Fatalf("asset no solicitado/estricto: %s", p)
		}
	}
	for _, forbidden := range []string{"/character/base.png", "/character/body1.png", "/character/body3.png", "/character/head1.png"} {
		for _, p := range got {
			if p == forbidden {
				t.Fatalf("no debía pedir %s", forbidden)
			}
		}
	}

	// Segunda resolución usa caché local sin red.
	mu.Lock()
	requested = nil
	mu.Unlock()
	if _, err := st.ResolveCharacterLayers(context.Background(), "1", 2, 2); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requested) != 0 {
		t.Fatalf("segunda resolución no debe usar red: %v", requested)
	}
}

func TestResolveCharacterLayersMissingLayerDoesNotDownloadOthers(t *testing.T) {
	root := t.TempDir()
	st, err := New(Config{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	st.catalog = &Catalog{CharacterSkin: map[string]Entry{"1": {Body1: &Layer{URL: "character/body1.png"}}}}
	st.mu.Unlock()
	if _, err := st.ResolveCharacterLayers(context.Background(), "1", 1, 1); err == nil {
		t.Fatal("cabeza ausente debía fallar")
	}
}
