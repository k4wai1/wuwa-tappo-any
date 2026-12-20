package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBagsListNormalizesOwnershipAndCollect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != PathBagsList {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("auth = %q", r.Header.Get("Authorization"))
		}
		writeEnvelope(t, w, 0, []map[string]any{
			{"asset_id": 10, "asset_name": "Locked Fave", "asset_type": "character_skin", "rarity": "EPIC", "role_id": "", "is_collect": 1, "quantity": 0},
			{"asset_id": "11", "asset_name": "Owned", "asset_type": "character_skin", "rarity": "Rare", "role_id": 3, "is_collect": false, "quantity": "2"},
			{"asset_id": 12, "asset_name": "Common", "asset_type": "accessory", "rarity": "common", "role_id": "0", "is_collect": true, "quantity": 1},
		})
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok")
	items, err := c.BagsList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("items = %d", len(items))
	}
	locked := items[0]
	if locked.Rarity != "epic" || string(locked.RoleID) != "0" || !locked.Locked() || locked.Owned() || !locked.Universal() || !locked.IsCollect.Bool() {
		t.Fatalf("item bloqueado normalizado = %+v", locked)
	}
	owned := items[1]
	if owned.Rarity != "rare" || string(owned.RoleID) != "3" || !owned.Owned() || owned.Locked() || owned.Universal() {
		t.Fatalf("item poseído normalizado = %+v", owned)
	}
	if items[2].Universal() != true {
		t.Fatalf("role_id 0 debe ser universal: %+v", items[2])
	}

	SortBagItemsByCollect(items)
	if int64(items[0].AssetID) != 10 || int64(items[1].AssetID) != 12 {
		t.Fatalf("orden por is_collect/rareza inesperado: %+v", items)
	}
}

func TestAppearanceEquipUnequipAndBlockedError(t *testing.T) {
	var gotBody map[string]any
	blocked := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != PathAppearance {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		gotBody = nil
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		if blocked {
			writeEnvelope(t, w, 50006, nil)
			return
		}
		writeEnvelope(t, w, 0, map[string]any{})
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tok")

	err := c.UpdateAppearance(context.Background(), AppearanceRequest{
		CharacterAssetID: 1001,
		AccessoryAssetID: 1000,
		EmoteAssetIDs:    []int64{5, 6},
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotBody["character_asset_id"] != float64(1001) ||
		gotBody["accessory_asset_id"] != float64(1000) {
		t.Fatalf("body = %v", gotBody)
	}
	emotes, _ := gotBody["emote_asset_ids"].([]any)
	if len(emotes) != 2 || emotes[0] != float64(5) {
		t.Fatalf("emotes = %v", emotes)
	}

	if err := c.UnequipAccessory(context.Background(), 1001, nil); err != nil {
		t.Fatal(err)
	}
	if gotBody["accessory_asset_id"] != float64(0) || gotBody["character_asset_id"] != float64(1001) {
		t.Fatalf("body unequip = %v", gotBody)
	}
	if gotEmotes, ok := gotBody["emote_asset_ids"].([]any); !ok || len(gotEmotes) != 0 {
		t.Fatalf("emote_asset_ids debe ser []: %v", gotBody["emote_asset_ids"])
	}

	blocked = true
	err = c.UpdateAppearance(context.Background(), AppearanceRequest{CharacterAssetID: 999})
	var be *BusinessError
	if !errors.As(err, &be) || be.Code != 50006 {
		t.Fatalf("err = %v, quiero BusinessError 50006", err)
	}
}

func TestPresetsNormalizationAndCRUD(t *testing.T) {
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		if r.URL.Path != PathPresets && !strings.HasPrefix(r.URL.Path, PathFavorites) {
			t.Errorf("path = %s", r.URL.Path)
		}
		switch r.Method {
		case http.MethodGet:
			writeEnvelope(t, w, 0, []map[string]any{
				{"preset_id": 0, "character_asset_id": 1001, "accessory_asset_id": 0, "character_offset_x": "1.5",
					"emotes": []map[string]any{{"asset_id": 3, "asset_name": "happy", "x": 2, "y": "3"}, {"asset_id": 0}}},
				{"preset_id": 7, "character_asset_id": 0},
				{"id": 8, "character_asset_id": "1002", "accessory_asset_id": 9},
			})
		default:
			writeEnvelope(t, w, 0, map[string]any{"ok": true})
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tok")

	ps, err := c.Presets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 {
		t.Fatalf("presets = %+v", ps)
	}
	if ps[0].PresetID != -1 || ps[0].CharacterAssetID != 1001 || ps[0].AccessoryAssetID != 0 {
		t.Fatalf("preset 0 = %+v", ps[0])
	}
	if ps[0].CharacterOffsetX == nil || *ps[0].CharacterOffsetX != 1.5 {
		t.Fatalf("offset x = %+v", ps[0].CharacterOffsetX)
	}
	if len(ps[0].Emotes) != 1 || ps[0].Emotes[0].AssetID != 3 || ps[0].Emotes[0].X == nil || *ps[0].Emotes[0].Y != 3 {
		t.Fatalf("emotes normalizados = %+v", ps[0].Emotes)
	}
	if ps[1].PresetID != 8 || ps[1].CharacterAssetID != 1002 || ps[1].AccessoryAssetID != 9 {
		t.Fatalf("preset 1 = %+v", ps[1])
	}

	if _, err := c.CreatePreset(context.Background(), PresetCreateRequest{CharacterAssetID: 1, EmoteAssetIDs: []int64{2}}); err != nil {
		t.Fatal(err)
	}
	if err := c.UpdatePreset(context.Background(), ps[1]); err != nil {
		t.Fatal(err)
	}
	if err := c.DeletePreset(context.Background(), 8); err != nil {
		t.Fatal(err)
	}
	if err := c.FavoriteAsset(context.Background(), 12); err != nil {
		t.Fatal(err)
	}
	if err := c.UnfavoriteAsset(context.Background(), 12); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET", "POST", "PUT", "DELETE", "POST", "POST"}
	if strings.Join(methods, ",") != strings.Join(want, ",") {
		t.Fatalf("methods = %v, quiero %v", methods, want)
	}
}

func TestOpenChestSuccessErrorsAndLocalValidation(t *testing.T) {
	mode := "ok"
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.Method != http.MethodPost || r.URL.Path != PathChestsOpen {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["place"] != "left" || body["click_num"] != float64(1000) {
			t.Errorf("body = %v", body)
		}
		switch mode {
		case "cooldown":
			writeEnvelope(t, w, 70006, nil)
		case "none":
			writeEnvelope(t, w, 70004, nil)
		case "not_enough":
			writeEnvelope(t, w, 70005, nil)
		case "bad_consume":
			writeEnvelope(t, w, 0, map[string]any{"click_consume": 0, "asset_name": "x", "asset_type": "emote"})
		case "missing_asset":
			writeEnvelope(t, w, 0, map[string]any{"click_consume": 5, "asset_name": "", "asset_type": "emote"})
		default:
			writeEnvelope(t, w, 0, map[string]any{
				"click_consume": 5, "asset_name": "Happy", "asset_type": "emote",
				"asset_id": 42, "rarity_type": "rare",
			})
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tok")
	ctx := context.Background()
	req := ChestOpenRequest{Place: "left", ClickNum: 1000}

	// Validaciones locales: no deben tocar la red.
	if _, err := c.OpenChest(ctx, ChestOpenRequest{Place: "middle", ClickNum: 1}, 1000); !errors.Is(err, ErrChestPlaceInvalid) {
		t.Fatalf("place inválido err = %v", err)
	}
	// 70005 prevenido antes de llamar: menos de 1000 disponibles.
	if _, err := c.OpenChest(ctx, req, 999); !errors.Is(err, ErrChestClickNotEnough) {
		t.Fatalf("menos de 1000 clics err = %v", err)
	}
	if hits != 0 {
		t.Fatalf("validación local no debe llamar al servidor (hits=%d)", hits)
	}

	reward, err := c.OpenChest(ctx, req, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if int64(reward.ClickConsume) != 5 || reward.AssetName != "Happy" || int64(reward.AssetID) != 42 || reward.RarityType != "rare" {
		t.Fatalf("reward = %+v", reward)
	}

	cases := []struct {
		mode     string
		reason   string
		sentinel error
	}{
		{"cooldown", "cooldown", ErrChestCooldown},
		{"none", "no_chest", ErrChestNone},
		{"not_enough", "click_not_enough", ErrChestClickNotEnough},
		{"bad_consume", "click_consume_invalid", ErrChestClickConsumeInvalid},
		{"missing_asset", "asset_missing", ErrChestAssetMissing},
	}
	for _, tc := range cases {
		mode = tc.mode
		_, err := c.OpenChest(ctx, req, 1000)
		var ce *ChestError
		if !errors.As(err, &ce) || ce.Reason != tc.reason || !errors.Is(err, tc.sentinel) {
			t.Errorf("mode %s: err = %v (reason=%v), quiero %s", tc.mode, err, ce, tc.reason)
		}
	}

	mode = "ok"
	if _, err := c.OpenChest(ctx, req, 3); !errors.Is(err, ErrChestClickNotEnough) {
		t.Fatalf("total insuficiente err = %v", err)
	}
}

func TestChestStatesAndServerTime(t *testing.T) {
	u := User{LeftTreasureChest: 1_000_500, RightTreasureChest: 1_000_100}
	states := ChestStates(u, 1_000_000, 1500)
	if len(states) != 2 {
		t.Fatalf("states = %+v", states)
	}
	if states[0].Place != "left" || states[0].RemainingMs != 500 || states[0].Ready {
		t.Fatalf("left = %+v", states[0])
	}
	if states[0].Reason != ChestReasonCooldown || states[0].RequiredClicks != 1000 || states[0].AvailableClicks != 1500 {
		t.Fatalf("left motivo/umbral = %+v", states[0])
	}
	if states[1].Place != "right" || states[1].RemainingMs != 100 || states[1].Ready {
		t.Fatalf("right = %+v", states[1])
	}
	if states[0].VisualCooldownMs != 30*60*1000 || ChestTemplateCooldown != 5000 {
		t.Fatalf("cooldowns = %d/%d", states[0].VisualCooldownMs, ChestTemplateCooldown)
	}
	ready := ChestStates(User{LeftTreasureChest: 900}, 1_000, 1000)
	if !ready[0].Ready || ready[0].RemainingMs != 0 || ready[0].Reason != ChestReasonNone {
		t.Fatalf("cofre pasado debería estar listo: %+v", ready[0])
	}
	now := int64(1_700_000_000_000)
	if got := ServerTimeMs(1_700_000_000, time.UnixMilli(now)); got != 1_700_000_000_000 {
		t.Fatalf("ServerTimeMs(segundos) = %d", got)
	}
	if got := ServerTimeMs(0, time.UnixMilli(now)); got != now {
		t.Fatalf("ServerTimeMs fallback = %d, quiero %d", got, now)
	}
}

func TestChestStatesRequiresCooldownAndClicks(t *testing.T) {
	u := User{LeftTreasureChest: 500, RightTreasureChest: 0}
	// Ambos bloqueos: cooldown restante (500 > 100) y clics insuficientes.
	both := ChestStates(u, 100, 700)
	if both[0].Ready || both[0].Reason != ChestReasonBoth || both[0].MissingClicks != 300 {
		t.Fatalf("left ambos bloqueos = %+v", both[0])
	}
	// Solo clics: sin cooldown pero con 700 disponibles.
	onlyClicks := ChestStates(User{LeftTreasureChest: 0}, 100, 700)
	if onlyClicks[0].Ready || onlyClicks[0].Reason != ChestReasonNotEnoughClicks || onlyClicks[0].MissingClicks != 300 {
		t.Fatalf("left sin clics = %+v", onlyClicks[0])
	}
	// Solo cooldown: clics suficientes.
	onlyCooldown := ChestStates(User{LeftTreasureChest: 500}, 100, 1000)
	if onlyCooldown[0].Ready || onlyCooldown[0].Reason != ChestReasonCooldown || onlyCooldown[0].MissingClicks != 0 {
		t.Fatalf("left en cooldown = %+v", onlyCooldown[0])
	}
	// Listo: sin cooldown y exactamente 1000 clics.
	ready := ChestStates(User{LeftTreasureChest: 0}, 100, 1000)
	if !ready[0].Ready || ready[0].Reason != ChestReasonNone {
		t.Fatalf("left listo = %+v", ready[0])
	}
}

func TestBagsListAcceptsDirectArrayAndWrapper(t *testing.T) {
	for _, data := range []string{
		`[{"asset_id":1,"asset_name":"A","asset_type":"emote","rarity":"Common","quantity":1,"is_collect":0}]`,
		`{"items":[{"asset_id":1,"asset_name":"A","asset_type":"emote","rarity":"Common","quantity":1,"is_collect":0}]}`,
		`{"list":[{"asset_id":1,"asset_name":"A","asset_type":"emote","rarity":"Common","quantity":1,"is_collect":0}]}`,
	} {
		t.Run(data[:1], func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"code":0,"message":"","request_id":"r","data":` + data + `}`))
			}))
			defer srv.Close()
			items, err := NewClient(srv.URL, "tok").BagsList(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(items) != 1 || items[0].AssetID != 1 || items[0].Rarity != "common" || !items[0].Owned() {
				t.Fatalf("items = %+v", items)
			}
		})
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"message":"","data":{"unexpected":true}}`))
	}))
	defer bad.Close()
	if _, err := NewClient(bad.URL, "tok").BagsList(context.Background()); err == nil {
		t.Fatal("objeto sin lista debía fallar")
	}
}

func TestChestStatesNormalizesEpochSeconds(t *testing.T) {
	// Epoch real en segundos (~1.7e9) se normaliza a ms.
	u := User{LeftTreasureChest: 1_700_000_100, RightTreasureChest: 1_700_000_000}
	states := ChestStates(u, 1_700_000_000_000, 1000)
	if states[0].NextTimeMs != 1_700_000_100_000 || states[0].RemainingMs != 100_000 || states[0].Ready {
		t.Fatalf("left segundos = %+v", states[0])
	}
	if !states[1].Ready || states[1].RemainingMs != 0 {
		t.Fatalf("right segundos = %+v", states[1])
	}
}
