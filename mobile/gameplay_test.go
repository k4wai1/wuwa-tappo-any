package mobile

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
