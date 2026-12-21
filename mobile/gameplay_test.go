package mobile

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/k4wai1/wuwa-tappo-any/internal/api"
	"github.com/k4wai1/wuwa-tappo-any/internal/config"
)

// setupBridgeWithServer inicializa el puente apuntando a un servidor de test y
// con una sesión guardada que no necesita renovación de token.
func setupBridgeWithServer(t *testing.T, srv *httptest.Server) {
	t.Helper()
	data := t.TempDir()
	cache := t.TempDir()
	cfgDir := filepath.Join(data, "config", config.AppDirName)
	cfg := config.Default()
	cfg.APIBaseURL = srv.URL
	if err := config.SaveTo(filepath.Join(cfgDir, "config.json"), cfg); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveSessionTo(filepath.Join(cfgDir, "token.json"), config.Session{
		InfoToken:  "tok",
		ExpireAtMs: time.Now().Add(72 * time.Hour).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = StopLive() })
	if err := Init(data, cache); err != nil {
		t.Fatal(err)
	}
}

type chestServer struct {
	total    int64
	consume  int64
	left     int64
	right    int64
	serverMs int64
	openHits int
}

func (cs *chestServer) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/frontend/user/me":
			_, _ = w.Write([]byte(`{"code":0,"message":"","data":{"id":1,"cuid":"c","nickname":"n","total_click_count":` +
				itoa(cs.total) + `,"total_click_consume":` + itoa(cs.consume) +
				`,"left_treasure_chest":` + itoa(cs.left) +
				`,"right_treasure_chest":` + itoa(cs.right) + `}}`))
		case "/api/common/activity-config":
			_, _ = w.Write([]byte(`{"code":0,"message":"","data":{"server_time":` + itoa(cs.serverMs) + `}}`))
		case "/api/frontend/chests/open":
			cs.openHits++
			_, _ = w.Write([]byte(`{"code":0,"message":"","data":{"click_consume":5,"asset_name":"Happy","asset_type":"emote","asset_id":42,"rarity_type":"rare"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func itoa(n int64) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}

func parseChestsView(t *testing.T, raw string) chestListResponse {
	t.Helper()
	var v chestListResponse
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("JSON inválido: %v (%s)", err, raw)
	}
	return v
}

func TestListChestsReadyCooldownClicksAndBoth(t *testing.T) {
	cases := []struct {
		name       string
		total      int64
		consume    int64
		left       int64
		right      int64
		wantReason string
		wantReady  bool
		wantMiss   int64
	}{
		{"listo", 1300, 200, 0, 0, api.ChestReasonNone, true, 0},
		{"cooldown", 1300, 200, 1_000_000, 0, api.ChestReasonCooldown, false, 0},
		{"sin clics", 1050, 400, 0, 0, api.ChestReasonNotEnoughClicks, false, 350},
		{"ambos", 1050, 400, 1_000_000, 0, api.ChestReasonBoth, false, 350},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cs := &chestServer{total: tc.total, consume: tc.consume, left: tc.left, right: tc.right, serverMs: 500}
			srv := httptest.NewServer(cs.handler())
			defer srv.Close()
			setupBridgeWithServer(t, srv)

			raw, err := ListChests()
			if err != nil {
				t.Fatal(err)
			}
			v := parseChestsView(t, raw)
			if v.RequiredClicks != 1000 || v.AvailableClicks != tc.total-tc.consume {
				t.Fatalf("vista = %+v", v)
			}
			if len(v.Chests) != 2 {
				t.Fatalf("cofres = %+v", v.Chests)
			}
			left := v.Chests[0]
			if left.Ready != tc.wantReady || left.Reason != tc.wantReason || left.MissingClicks != tc.wantMiss {
				t.Fatalf("left = %+v, quiero ready=%t reason=%s missing=%d",
					left, tc.wantReady, tc.wantReason, tc.wantMiss)
			}
			// El cofre derecho no tiene cooldown: solo depende de los clics.
			if v.Chests[1].Ready != (tc.wantMiss == 0) {
				t.Fatalf("right = %+v", v.Chests[1])
			}
		})
	}
}

func TestOpenChestPreventedWithoutClicksOrCooldown(t *testing.T) {
	cs := &chestServer{total: 1050, consume: 400, left: 0, right: 0, serverMs: 500}
	srv := httptest.NewServer(cs.handler())
	defer srv.Close()
	setupBridgeWithServer(t, srv)

	if _, err := OpenChest("middle"); !errors.Is(err, api.ErrChestPlaceInvalid) {
		t.Fatalf("lado inválido err = %v", err)
	}
	if _, err := OpenChest("left"); !errors.Is(err, api.ErrChestClickNotEnough) {
		t.Fatalf("sin clics err = %v, quiero ErrChestClickNotEnough", err)
	}
	if cs.openHits != 0 {
		t.Fatalf("no debió llamar a chests/open (hits=%d)", cs.openHits)
	}
	cs.left = 1_000_000
	if _, err := OpenChest("left"); !errors.Is(err, api.ErrChestCooldown) {
		t.Fatalf("en cooldown err = %v, quiero ErrChestCooldown", err)
	}
	if cs.openHits != 0 {
		t.Fatalf("no debió llamar a chests/open en cooldown (hits=%d)", cs.openHits)
	}
	cs.left = 0
	cs.total = 2000
	cs.consume = 0
	raw, err := OpenChest("left")
	if err != nil {
		t.Fatal(err)
	}
	if cs.openHits != 1 {
		t.Fatalf("hits = %d, quiero 1", cs.openHits)
	}
	var reward map[string]any
	if err := json.Unmarshal([]byte(raw), &reward); err != nil || reward["asset_name"] != "Happy" {
		t.Fatalf("recompensa = %v (%v)", reward, err)
	}
}

// countServer cuenta las peticiones reales que recibe el puente.
type countServer struct {
	mu   sync.Mutex
	hits map[string]int
}

func (cs *countServer) hit(path string) int {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.hits[path]
}

func (cs *countServer) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cs.mu.Lock()
		if cs.hits == nil {
			cs.hits = map[string]int{}
		}
		cs.hits[r.URL.Path]++
		cs.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/frontend/user/me":
			_, _ = w.Write([]byte(`{"code":0,"message":"","data":{"id":1,"cuid":"c","nickname":"n","total_click_count":10,"total_click_consume":2,"character":{"asset_id":800},"accessory":{"asset_id":0}}}`))
		case "/api/frontend/bags/list":
			_, _ = w.Write([]byte(`{"code":0,"message":"","data":[` +
				`{"asset_id":800,"asset_name":"A","asset_type":"character_skin","rarity":"epic","role_id":"1603","quantity":1},` +
				`{"asset_id":801,"asset_name":"B","asset_type":"character_skin","rarity":"rare","role_id":"1604","quantity":1},` +
				`{"asset_id":1603,"asset_name":"Acc","asset_type":"accessory","rarity":"rare","role_id":"0","quantity":1}]}`))
		case "/api/frontend/user/me/appearance":
			_, _ = w.Write([]byte(`{"code":0,"message":"","data":{}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func TestEquipCharacterReusesBagAndUpdatesLocalState(t *testing.T) {
	cs := &countServer{}
	srv := httptest.NewServer(cs.handler())
	defer srv.Close()
	setupBridgeWithServer(t, srv)

	first, err := ListCharacters()
	if err != nil {
		t.Fatal(err)
	}
	if cs.hit("/api/frontend/bags/list") != 1 {
		t.Fatalf("bags/list tras primer listado = %d", cs.hit("/api/frontend/bags/list"))
	}
	if _, err := EquipCharacter(801); err != nil {
		t.Fatal(err)
	}
	if cs.hit("/api/frontend/user/me/appearance") != 1 {
		t.Fatalf("appearance = %d, quiero 1", cs.hit("/api/frontend/user/me/appearance"))
	}
	// Equipar no debe repetir bags/list ni user/me: usa el catálogo/bolsa en
	// memoria y el usuario local.
	if cs.hit("/api/frontend/bags/list") != 1 || cs.hit("/api/frontend/user/me") != 1 {
		t.Fatalf("equipar repitió red: bags=%d me=%d",
			cs.hit("/api/frontend/bags/list"), cs.hit("/api/frontend/user/me"))
	}
	second, err := ListCharacters()
	if err != nil {
		t.Fatal(err)
	}
	if cs.hit("/api/frontend/bags/list") != 1 {
		t.Fatalf("el listado tras equipar re-descargó la bolsa (bags=%d)",
			cs.hit("/api/frontend/bags/list"))
	}
	var before, after listItemsResponse
	if err := json.Unmarshal([]byte(first), &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(second), &after); err != nil {
		t.Fatal(err)
	}
	if before.SelectedCharacterID != "800" || after.SelectedCharacterID != "801" {
		t.Fatalf("selección local = %q -> %q, quiero 800 -> 801",
			before.SelectedCharacterID, after.SelectedCharacterID)
	}
	selected := 0
	for _, it := range after.Items {
		if it.Selected {
			selected++
			if int64(it.AssetID) != 801 {
				t.Fatalf("selected = %d, quiero 801", it.AssetID)
			}
		}
	}
	if selected != 1 {
		t.Fatalf("items seleccionados = %d, quiero 1", selected)
	}
}

func TestEquippedEmotesOrderCapUniquenessAndEmpty(t *testing.T) {
	mu.Lock()
	oldInited := b.inited
	oldUser := b.user
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		b.inited = oldInited
		b.user = oldUser
		mu.Unlock()
	})
	mu.Lock()
	b.inited = true
	mu.Unlock()

	cases := []struct {
		name string
		raw  string
		want []int64
	}{
		{"sin emotes", `[]`, []int64{}},
		{"sin campo", `null`, []int64{}},
		{"orden", `[{"asset_id":31},{"asset_id":12},{"asset_id":44}]`, []int64{31, 12, 44}},
		{"tope de 5", `[1,2,3,4,5,6,7]`, []int64{1, 2, 3, 4, 5}},
		{"sin duplicados y tope", `[7,7,8,9,8,10,11,12]`, []int64{7, 8, 9, 10, 11}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			b.user.Emote = json.RawMessage(tc.raw)
			mu.Unlock()
			raw, err := EquippedEmotes()
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			if err := json.Unmarshal([]byte(raw), &got); err != nil {
				t.Fatalf("JSON inválido: %v (%s)", err, raw)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("emotes = %v, quiero %v", got, tc.want)
			}
			if len(got) > 5 {
				t.Fatalf("emotes = %v supera el tope de 5", got)
			}
			seen := make(map[int64]bool, len(got))
			for _, id := range got {
				if seen[id] {
					t.Fatalf("emote duplicado %d en %v", id, got)
				}
				seen[id] = true
			}
		})
	}
}

func TestEquippedEmotesRequiresInit(t *testing.T) {
	mu.Lock()
	oldInited := b.inited
	b.inited = false
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		b.inited = oldInited
		mu.Unlock()
	})
	if _, err := EquippedEmotes(); err == nil {
		t.Fatal("EquippedEmotes sin Init debía fallar")
	}
}

func TestBagCacheInvalidatedAfterChestOpen(t *testing.T) {
	cs := &chestServer{total: 2000, consume: 0, serverMs: 500}
	srv := httptest.NewServer(cs.handler())
	defer srv.Close()
	setupBridgeWithServer(t, srv)
	if _, err := ListChests(); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenChest("left"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	empty := b.bagCache == nil
	mu.Unlock()
	if !empty {
		t.Fatal("abrir un cofre debe invalidar la bolsa memorizada")
	}
}
