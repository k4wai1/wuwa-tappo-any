package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Rutas de gameplay confirmadas en docs/protocol.md §9.3 y §9.5.
const (
	PathBagsList          = "/api/frontend/bags/list"
	PathAppearance        = "/api/frontend/user/me/appearance"
	PathPresets           = "/api/frontend/presets"
	PathFavorites         = "/api/frontend/assets/favorites"
	PathFavoritesCancel   = "/api/frontend/assets/favorites/cancel"
	PathSynthesis         = "/api/frontend/assets/synthesis"
	PathSynthesisSame     = "/api/frontend/assets/synthesis/same-level"
	PathRedeemsUse        = "/api/frontend/redeems/use"
	ProductUniversalRole  = "0"
	ChestVisualCooldownMs = int64(30 * 60 * 1000) // Or = 30 * 6e4 en el bundle
	ChestTemplateCooldown = int64(5 * 1000)       // v0(e): Us() + 5e3
)

// FlexString acepta un string o número JSON y se serializa como string.
type FlexString string

func (f *FlexString) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		*f = ""
		return nil
	}
	if strings.HasPrefix(s, `"`) {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*f = FlexString(v)
		return nil
	}
	var n json.Number
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&n); err != nil {
		return fmt.Errorf("valor string/número inválido: %q", s)
	}
	*f = FlexString(n.String())
	return nil
}

func (f FlexString) MarshalJSON() ([]byte, error) {
	return json.Marshal(string(f))
}

// FlexFlag acepta bool, número o string numérico y se serializa como 0/1.
type FlexFlag int

func (f *FlexFlag) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	s = strings.Trim(s, `"`)
	if s == "" {
		*f = 0
		return nil
	}
	switch strings.ToLower(s) {
	case "true":
		*f = 1
		return nil
	case "false":
		*f = 0
		return nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		*f = FlexFlag(n)
		return nil
	}
	if fl, err := strconv.ParseFloat(s, 64); err == nil {
		*f = FlexFlag(int64(fl))
		return nil
	}
	return fmt.Errorf("valor bool/número inválido: %q", s)
}

func (f FlexFlag) MarshalJSON() ([]byte, error) { return json.Marshal(int(f)) }

func (f FlexFlag) Bool() bool { return f != 0 }

// BagItem es un ítem normalizado de POST /api/frontend/bags/list.
// Owned/Locked dependen de Quantity > 0; IsCollect es sólo favorito.
type BagItem struct {
	AssetID    FlexInt64  `json:"asset_id"`
	AssetCode  string     `json:"asset_code,omitempty"`
	AssetName  string     `json:"asset_name"`
	AssetType  string     `json:"asset_type"`
	Rarity     string     `json:"rarity"`
	RoleID     FlexString `json:"role_id"`
	IsCollect  FlexFlag   `json:"is_collect"`
	Quantity   FlexInt64  `json:"quantity"`
	RegionCode string     `json:"region_code,omitempty"`
	SeriesName string     `json:"series_name,omitempty"`
}

// Owned indica posesión (quantity > 0).
func (b BagItem) Owned() bool { return b.Quantity > 0 }

// Locked indica que el ítem no está poseído.
func (b BagItem) Locked() bool { return !b.Owned() }

// Universal indica role_id "0".
func (b BagItem) Universal() bool { return string(b.RoleID) == ProductUniversalRole }

// Normalize aplica normalizeBagList del bundle: rarity minúsculas y role_id
// string con "0" para universal.
func (b BagItem) Normalize() BagItem {
	b.Rarity = strings.ToLower(strings.TrimSpace(b.Rarity))
	b.RoleID = FlexString(strings.TrimSpace(string(b.RoleID)))
	if b.RoleID == "" {
		b.RoleID = ProductUniversalRole
	}
	b.AssetType = strings.TrimSpace(b.AssetType)
	b.AssetName = strings.TrimSpace(b.AssetName)
	return b
}

var rarityOrder = []string{"epic", "rare", "uncommon", "common"}

func rarityRank(r string) int {
	r = strings.ToLower(strings.TrimSpace(r))
	for i, v := range rarityOrder {
		if v == r {
			return i
		}
	}
	return len(rarityOrder)
}

// SortBagItemsByCollect replica compareBagRarityCollect: is_collect desc y
// luego rareza epic/rare/uncommon/common (orden alfabético como desempate).
func SortBagItemsByCollect(items []BagItem) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.IsCollect != b.IsCollect {
			return a.IsCollect > b.IsCollect
		}
		ra, rb := rarityRank(a.Rarity), rarityRank(b.Rarity)
		if ra != rb {
			return ra < rb
		}
		return a.Rarity < b.Rarity
	})
}

// BagsList obtiene la bolsa (POST /api/frontend/bags/list con `{}`).
// El `data` confirmado en el bundle es un array directo; por robustez se
// aceptan también objetos envolventes {items|list|bags|data|result: [...]}.
func (c *Client) BagsList(ctx context.Context) ([]BagItem, error) {
	var rawData json.RawMessage
	if err := c.do(ctx, http.MethodPost, PathBagsList, struct{}{}, &rawData, true); err != nil {
		return nil, err
	}
	raw, err := unwrapBagList(rawData)
	if err != nil {
		return nil, err
	}
	out := make([]BagItem, 0, len(raw))
	for _, item := range raw {
		var b BagItem
		if err := json.Unmarshal(item, &b); err != nil {
			return nil, fmt.Errorf("%w: bag item inválido: %v", ErrInvalidResponse, err)
		}
		out = append(out, b.Normalize())
	}
	return out, nil
}

func unwrapBagList(data json.RawMessage) ([]json.RawMessage, error) {
	b := bytes.TrimSpace(data)
	if len(b) == 0 {
		return nil, fmt.Errorf("%w: bags/list vacío", ErrInvalidResponse)
	}
	if b[0] == '[' {
		var raw []json.RawMessage
		if err := json.Unmarshal(b, &raw); err != nil {
			return nil, fmt.Errorf("%w: bags/list array inválido: %v", ErrInvalidResponse, err)
		}
		return raw, nil
	}
	if b[0] == '{' {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(b, &obj); err != nil {
			return nil, fmt.Errorf("%w: bags/list objeto inválido: %v", ErrInvalidResponse, err)
		}
		for _, key := range []string{"items", "list", "bags", "data", "result"} {
			if v, ok := obj[key]; ok {
				v = bytes.TrimSpace(v)
				if len(v) > 0 && v[0] == '[' {
					var raw []json.RawMessage
					if err := json.Unmarshal(v, &raw); err != nil {
						return nil, fmt.Errorf("%w: bags/list.%s inválido: %v", ErrInvalidResponse, key, err)
					}
					return raw, nil
				}
			}
		}
	}
	return nil, fmt.Errorf("%w: bags/list no es array ni objeto con lista", ErrInvalidResponse)
}

// AppearanceRequest es el cuerpo de PUT /api/frontend/user/me/appearance.
// AccessoryAssetID = 0 desequipa el accesorio.
type AppearanceRequest struct {
	CharacterAssetID int64   `json:"character_asset_id"`
	AccessoryAssetID int64   `json:"accessory_asset_id"`
	EmoteAssetIDs    []int64 `json:"emote_asset_ids"`
}

// UpdateAppearance equipa personaje/skin, accesorio y emotes.
func (c *Client) UpdateAppearance(ctx context.Context, req AppearanceRequest) error {
	if req.EmoteAssetIDs == nil {
		req.EmoteAssetIDs = []int64{}
	}
	return c.do(ctx, http.MethodPut, PathAppearance, req, nil, true)
}

// UnequipAccessory envía accessory_asset_id=0 conservando personaje/emotes.
func (c *Client) UnequipAccessory(ctx context.Context, characterAssetID int64, emoteIDs []int64) error {
	return c.UpdateAppearance(ctx, AppearanceRequest{
		CharacterAssetID: characterAssetID,
		AccessoryAssetID: 0,
		EmoteAssetIDs:    emoteIDs,
	})
}

// PresetEmote es un emote normalizado de un preset.
type PresetEmote struct {
	AssetID   int64    `json:"asset_id"`
	AssetName string   `json:"asset_name,omitempty"`
	X         *float64 `json:"x,omitempty"`
	Y         *float64 `json:"y,omitempty"`
}

// Preset es un preset normalizado según normalizePresetList.
type Preset struct {
	PresetID           int64         `json:"preset_id"`
	CharacterAssetID   int64         `json:"character_asset_id"`
	AccessoryAssetID   int64         `json:"accessory_asset_id,omitempty"`
	CharacterAssetName string        `json:"character_asset_name,omitempty"`
	AccessoryAssetName string        `json:"accessory_asset_name,omitempty"`
	CharacterOffsetX   *float64      `json:"character_offset_x,omitempty"`
	CharacterOffsetY   *float64      `json:"character_offset_y,omitempty"`
	CharacterMyOffsetX *float64      `json:"character_my_offset_x,omitempty"`
	CharacterMyOffsetY *float64      `json:"character_my_offset_y,omitempty"`
	AccessoryOffsetX   *float64      `json:"accessory_offset_x,omitempty"`
	AccessoryOffsetY   *float64      `json:"accessory_offset_y,omitempty"`
	AccessoryMyOffsetX *float64      `json:"accessory_my_offset_x,omitempty"`
	AccessoryMyOffsetY *float64      `json:"accessory_my_offset_y,omitempty"`
	Emotes             []PresetEmote `json:"emotes,omitempty"`
	EmotesNull         bool          `json:"-"`
}

// PresetCreateRequest es el cuerpo de POST /api/frontend/presets.
type PresetCreateRequest struct {
	CharacterAssetID int64   `json:"character_asset_id"`
	AccessoryAssetID int64   `json:"accessory_asset_id"`
	EmoteAssetIDs    []int64 `json:"emote_asset_ids"`
}

// NormalizePresetList replica normalizePresetList del bundle.
func NormalizePresetList(raw []json.RawMessage) []Preset {
	out := make([]Preset, 0, len(raw))
	for idx, r := range raw {
		var src map[string]json.RawMessage
		if err := json.Unmarshal(r, &src); err != nil || src == nil {
			continue
		}
		num := func(key string) (float64, bool) {
			v, ok := src[key]
			if !ok {
				return 0, false
			}
			var f float64
			b := bytes.TrimSpace(v)
			if len(b) > 0 && b[0] == '"' {
				var s string
				if json.Unmarshal(b, &s) != nil {
					return 0, false
				}
				n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
				if err != nil || !isFinite(n) {
					return 0, false
				}
				return n, true
			}
			if err := json.Unmarshal(b, &f); err != nil || !isFinite(f) {
				return 0, false
			}
			return f, true
		}
		ch, ok := num("character_asset_id")
		if !ok || ch <= 0 {
			continue
		}
		chI := int64(ch)
		p := Preset{CharacterAssetID: chI}
		id, hasID := num("preset_id")
		if !hasID {
			id, hasID = num("id")
		}
		if hasID && id > 0 && id == float64(int64(id)) {
			p.PresetID = int64(id)
		} else {
			p.PresetID = int64(-(idx + 1))
		}
		if acc, ok := num("accessory_asset_id"); ok && acc > 0 {
			p.AccessoryAssetID = int64(acc)
		}
		str := func(key string) string {
			v, ok := src[key]
			if !ok {
				return ""
			}
			var s string
			if json.Unmarshal(v, &s) == nil {
				return s
			}
			return ""
		}
		p.CharacterAssetName = str("character_asset_name")
		p.AccessoryAssetName = str("accessory_asset_name")
		setF := func(key string, dst **float64) {
			if v, ok := num(key); ok {
				vv := v
				*dst = &vv
			}
		}
		setF("character_offset_x", &p.CharacterOffsetX)
		setF("character_offset_y", &p.CharacterOffsetY)
		setF("character_my_offset_x", &p.CharacterMyOffsetX)
		setF("character_my_offset_y", &p.CharacterMyOffsetY)
		setF("accessory_offset_x", &p.AccessoryOffsetX)
		setF("accessory_offset_y", &p.AccessoryOffsetY)
		setF("accessory_my_offset_x", &p.AccessoryMyOffsetX)
		setF("accessory_my_offset_y", &p.AccessoryMyOffsetY)
		if emRaw, ok := src["emotes"]; ok {
			if string(bytes.TrimSpace(emRaw)) == "null" {
				p.EmotesNull = true
			} else {
				var arr []struct {
					AssetID   json.RawMessage `json:"asset_id"`
					AssetName string          `json:"asset_name"`
					X         json.RawMessage `json:"x"`
					Y         json.RawMessage `json:"y"`
				}
				if json.Unmarshal(emRaw, &arr) == nil {
					for _, e := range arr {
						id, ok := rawFinite(e.AssetID)
						if !ok || id <= 0 {
							continue
						}
						pe := PresetEmote{AssetID: int64(id), AssetName: e.AssetName}
						if x, ok := rawFinite(e.X); ok {
							xx := x
							pe.X = &xx
						}
						if y, ok := rawFinite(e.Y); ok {
							yy := y
							pe.Y = &yy
						}
						p.Emotes = append(p.Emotes, pe)
					}
				}
			}
		}
		out = append(out, p)
	}
	return out
}

func isFinite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

func rawFinite(raw json.RawMessage) (float64, bool) {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return 0, false
	}
	var f float64
	if b[0] == '"' {
		var s string
		if json.Unmarshal(b, &s) != nil {
			return 0, false
		}
		n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil || !isFinite(n) {
			return 0, false
		}
		return n, true
	}
	if json.Unmarshal(b, &f) != nil || !isFinite(f) {
		return 0, false
	}
	return f, true
}

// Presets obtiene los presets normalizados (GET /api/frontend/presets).
func (c *Client) Presets(ctx context.Context) ([]Preset, error) {
	var raw []json.RawMessage
	if err := c.do(ctx, http.MethodGet, PathPresets, nil, &raw, true); err != nil {
		return nil, err
	}
	return NormalizePresetList(raw), nil
}

// CreatePreset crea un preset (POST /api/frontend/presets).
func (c *Client) CreatePreset(ctx context.Context, req PresetCreateRequest) (json.RawMessage, error) {
	if req.EmoteAssetIDs == nil {
		req.EmoteAssetIDs = []int64{}
	}
	var out json.RawMessage
	if err := c.do(ctx, http.MethodPost, PathPresets, req, &out, true); err != nil {
		return nil, err
	}
	return out, nil
}

// UpdatePreset actualiza un preset aplanado (PUT /api/frontend/presets).
func (c *Client) UpdatePreset(ctx context.Context, preset Preset) error {
	return c.do(ctx, http.MethodPut, PathPresets, preset, nil, true)
}

// DeletePreset borra un preset (DELETE /api/frontend/presets con `{preset_id}`).
func (c *Client) DeletePreset(ctx context.Context, presetID int64) error {
	return c.do(ctx, http.MethodDelete, PathPresets, struct {
		PresetID int64 `json:"preset_id"`
	}{PresetID: presetID}, nil, true)
}

// FavoriteAsset marca un ítem como favorito (is_collect=1).
func (c *Client) FavoriteAsset(ctx context.Context, assetID int64) error {
	return c.do(ctx, http.MethodPost, PathFavorites, struct {
		AssetID int64 `json:"asset_id"`
	}{AssetID: assetID}, nil, true)
}

// UnfavoriteAsset quita el favorito (is_collect=0).
func (c *Client) UnfavoriteAsset(ctx context.Context, assetID int64) error {
	return c.do(ctx, http.MethodPost, PathFavoritesCancel, struct {
		AssetID int64 `json:"asset_id"`
	}{AssetID: assetID}, nil, true)
}

// Errores locales de validación de cofres (razones del bundle).
var (
	ErrChestPlaceInvalid        = errors.New("chest: place debe ser left/right")
	ErrChestClickConsumeInvalid = errors.New("chest: click_consume inválido")
	ErrChestAssetMissing        = errors.New("chest: recompensa sin asset_name/asset_type")
	ErrChestClickNotEnough      = errors.New("chest: clicks insuficientes")
	ErrChestCooldown            = errors.New("chest: cooldown")
	ErrChestNone                = errors.New("chest: sin cofres disponibles")
)

// ChestError clasifica errores locales y de negocio de cofres.
type ChestError struct {
	Reason  string
	Code    int
	Message string
	Err     error
}

func (e *ChestError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("chest: %s (%d): %s", e.Reason, e.Code, e.Message)
	}
	if e.Err != nil {
		return fmt.Sprintf("chest: %s: %v", e.Reason, e.Err)
	}
	return fmt.Sprintf("chest: %s", e.Reason)
}

func (e *ChestError) Unwrap() error { return e.Err }

// ChestOpenRequest es el cuerpo de POST /api/frontend/chests/open.
type ChestOpenRequest struct {
	Place    string `json:"place"`
	ClickNum int64  `json:"click_num"`
}

// ChestReward es el `data` de éxito de chests/open.
type ChestReward struct {
	ClickConsume FlexInt64 `json:"click_consume"`
	AssetName    string    `json:"asset_name"`
	AssetType    string    `json:"asset_type"`
	AssetID      FlexInt64 `json:"asset_id"`
	RarityType   string    `json:"rarity_type"`
}

// OpenChest abre un cofre (POST /api/frontend/chests/open). Es una escritura
// real: NUNCA llamar contra el servidor real en tests; usar httptest.Server.
// availableClicks es el acumulado disponible (total - consume); si es >= 0 y
// menor que el umbral real (1000) o que click_consume se devuelve
// click_not_enough sin llamar al servidor. req.ClickNum es el acumulado que se
// envía (cumulativeClickCount del bundle).
func (c *Client) OpenChest(ctx context.Context, req ChestOpenRequest, availableClicks int64) (ChestReward, error) {
	if req.Place != "left" && req.Place != "right" {
		return ChestReward{}, &ChestError{Reason: "place_invalid", Err: ErrChestPlaceInvalid}
	}
	// El bundle comprueba wl=1e3 antes de invocar chests/open: 70005 se
	// previene localmente sin tocar la red.
	if availableClicks >= 0 && availableClicks < ChestRequiredClicks {
		return ChestReward{}, &ChestError{Reason: "click_not_enough", Err: ErrChestClickNotEnough}
	}
	var out ChestReward
	err := c.do(ctx, http.MethodPost, PathChestsOpen, req, &out, true)
	if err != nil {
		var be *BusinessError
		if errors.As(err, &be) {
			switch be.Code {
			case 70005:
				return ChestReward{}, &ChestError{Reason: "click_not_enough", Code: be.Code, Message: be.Message, Err: ErrChestClickNotEnough}
			case 70006:
				return ChestReward{}, &ChestError{Reason: "cooldown", Code: be.Code, Message: be.Message, Err: ErrChestCooldown}
			case 70004:
				return ChestReward{}, &ChestError{Reason: "no_chest", Code: be.Code, Message: be.Message, Err: ErrChestNone}
			}
		}
		return ChestReward{}, err
	}
	consume := int64(out.ClickConsume)
	if consume <= 0 {
		return ChestReward{}, &ChestError{Reason: "click_consume_invalid", Err: ErrChestClickConsumeInvalid}
	}
	if availableClicks >= 0 && availableClicks < consume {
		return ChestReward{}, &ChestError{Reason: "click_not_enough", Err: ErrChestClickNotEnough}
	}
	out.AssetName = strings.TrimSpace(out.AssetName)
	out.AssetType = strings.TrimSpace(out.AssetType)
	if out.AssetName == "" || out.AssetType == "" {
		return ChestReward{}, &ChestError{Reason: "asset_missing", Err: ErrChestAssetMissing}
	}
	return out, nil
}

// ChestState es el estado local de un cofre (no hay endpoint de listado).
type ChestState struct {
	Place            string `json:"place"`
	NextTimeMs       int64  `json:"next_time_ms"`
	RemainingMs      int64  `json:"remaining_ms"`
	Ready            bool   `json:"ready"`
	VisualCooldownMs int64  `json:"visual_cooldown_ms"`
	// RequiredClicks es el umbral del bundle (wl=1e3) para intentar abrir.
	RequiredClicks int64 `json:"required_clicks"`
	// AvailableClicks son los clics gastables (total - consume).
	AvailableClicks int64 `json:"available_clicks"`
	// MissingClicks = max(0, RequiredClicks - AvailableClicks).
	MissingClicks int64 `json:"missing_clicks"`
	// Reason explica por qué no está listo: "", "cooldown",
	// "not_enough_clicks" o "cooldown_not_enough_clicks".
	Reason string `json:"reason"`
}

// Motivos de bloqueo de un cofre.
const (
	ChestReasonNone            = ""
	ChestReasonCooldown        = "cooldown"
	ChestReasonNotEnoughClicks = "not_enough_clicks"
	ChestReasonBoth            = "cooldown_not_enough_clicks"
)

// ChestRequiredClicks es el umbral real de clics del bundle
// (assets_index-Cacuf2dR.js: wl=1e3 antes de llamar a chests/open).
const ChestRequiredClicks = int64(1000)

// ChestStates calcula el estado de left/right a partir de user/me, del reloj
// de servidor de activity-config y de los clics disponibles actuales.
// Ready exige AMBAS condiciones: cooldown == 0 Y available >= required.
func ChestStates(u User, serverTimeMs, availableClicks int64) []ChestState {
	if availableClicks < 0 {
		availableClicks = 0
	}
	mk := func(place string, next FlexInt64) ChestState {
		n := normalizeEpochMs(int64(next))
		rem := int64(0)
		if n > 0 && serverTimeMs > 0 && n > serverTimeMs {
			rem = n - serverTimeMs
		}
		missing := ChestRequiredClicks - availableClicks
		if missing < 0 {
			missing = 0
		}
		inCooldown := rem > 0
		enough := missing == 0
		reason := ChestReasonNone
		switch {
		case inCooldown && !enough:
			reason = ChestReasonBoth
		case inCooldown:
			reason = ChestReasonCooldown
		case !enough:
			reason = ChestReasonNotEnoughClicks
		}
		return ChestState{
			Place:            place,
			NextTimeMs:       n,
			RemainingMs:      rem,
			Ready:            !inCooldown && enough,
			VisualCooldownMs: ChestVisualCooldownMs,
			RequiredClicks:   ChestRequiredClicks,
			AvailableClicks:  availableClicks,
			MissingClicks:    missing,
			Reason:           reason,
		}
	}
	return []ChestState{
		mk("left", u.LeftTreasureChest),
		mk("right", u.RightTreasureChest),
	}
}

// normalizeEpochMs acepta epoch real en segundos (~1e9) o milisegundos
// (~1e12); valores pequeños se dejan tal cual para no romper estados locales.
func normalizeEpochMs(v int64) int64 {
	if v <= 0 {
		return 0
	}
	if v >= 1_000_000_000 && v < 1_000_000_000_000 {
		return v * 1000
	}
	return v
}

// ServerTimeMs interpreta el reloj de servidor de activity-config; si no es
// válido cae a now (equivalente al fallback Date.now() de Us()).
func ServerTimeMs(serverTime int64, now time.Time) int64 {
	if serverTime > 0 {
		if serverTime < 1_000_000_000_000 {
			return serverTime * 1000
		}
		return serverTime
	}
	return now.UnixMilli()
}
