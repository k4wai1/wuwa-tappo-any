package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/k4wai1/wuwa-tappo-any/internal/api"
	"github.com/k4wai1/wuwa-tappo-any/internal/assetcache"
	"github.com/k4wai1/wuwa-tappo-any/internal/session"
)

// ItemView añade estado de posesión/bloqueo y selección a un BagItem.
type ItemView struct {
	api.BagItem
	Owned     bool `json:"owned"`
	Locked    bool `json:"locked"`
	Universal bool `json:"universal"`
	Selected  bool `json:"selected"`
}

type listItemsResponse struct {
	Items               []ItemView `json:"items"`
	SelectedCharacterID string     `json:"selected_character_id,omitempty"`
	SelectedAccessoryID string     `json:"selected_accessory_id,omitempty"`
	Error               string     `json:"error,omitempty"`
}

func (b *bridge) selectedIDsLocked() (charID, accID int64, emotes []int64) {
	charID = parseID(firstAssetID(b.user.Character))
	accID = parseID(firstAssetID(b.user.Accessory))
	for _, id := range extractAssetIDs(b.user.Emote) {
		if n := parseID(id); n > 0 {
			emotes = append(emotes, n)
		}
	}
	return
}

func parseID(s string) int64 {
	if s == "" {
		return 0
	}
	var n int64
	_, err := fmt.Sscan(s, &n)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func (b *bridge) updateLocalAppearanceLocked(char, acc int64, emotes []int64) {
	if char > 0 {
		b.user.Character = json.RawMessage(fmt.Sprintf(`{"asset_id":%d}`, char))
	}
	if acc >= 0 {
		b.user.Accessory = json.RawMessage(fmt.Sprintf(`{"asset_id":%d}`, acc))
	}
	if emotes == nil {
		emotes = []int64{}
	}
	raw, _ := json.Marshal(emotes)
	b.user.Emote = raw
}

func (b *bridge) loadUserAndClient(ctx context.Context) (*api.Client, api.User, error) {
	mu.Lock()
	if !b.inited {
		mu.Unlock()
		return nil, api.User{}, errors.New("mobile: llama a Init primero")
	}
	cfg := b.cfg
	mu.Unlock()
	_, client, user, err := session.LoadClient(ctx, cfg)
	if err != nil {
		return nil, api.User{}, err
	}
	mu.Lock()
	b.user = user
	b.hasUser = true
	mu.Unlock()
	return client, user, nil
}

func filterItems(items []api.BagItem, assetType string, selectedID int64) []ItemView {
	out := make([]ItemView, 0, len(items))
	for _, it := range items {
		if assetType != "" && it.AssetType != assetType {
			continue
		}
		out = append(out, ItemView{
			BagItem:   it,
			Owned:     it.Owned(),
			Locked:    it.Locked(),
			Universal: it.Universal(),
			Selected:  int64(it.AssetID) == selectedID && selectedID > 0,
		})
	}
	return out
}

// ListCharacters devuelve JSON con los personajes/skins y su estado
// poseído/bloqueado (quantity > 0), rareza normalizada y origen role_id.
func ListCharacters() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, _, err := b.loadUserAndClient(ctx)
	if err != nil {
		return "", err
	}
	items, err := client.BagsList(ctx)
	if err != nil {
		return "", err
	}
	api.SortBagItemsByCollect(items)
	mu.Lock()
	charID, _, _ := b.selectedIDsLocked()
	mu.Unlock()
	resp := listItemsResponse{
		Items:               filterItems(items, assetcache.KindCharacter, charID),
		SelectedCharacterID: idString(charID),
	}
	raw, _ := json.Marshal(resp)
	return string(raw), nil
}

// ListAccessories devuelve JSON con los accesorios y su estado.
func ListAccessories() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, _, err := b.loadUserAndClient(ctx)
	if err != nil {
		return "", err
	}
	items, err := client.BagsList(ctx)
	if err != nil {
		return "", err
	}
	api.SortBagItemsByCollect(items)
	mu.Lock()
	_, accID, _ := b.selectedIDsLocked()
	mu.Unlock()
	resp := listItemsResponse{
		Items:               filterItems(items, assetcache.KindAccessory, accID),
		SelectedAccessoryID: idString(accID),
	}
	raw, _ := json.Marshal(resp)
	return string(raw), nil
}

func idString(n int64) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf("%d", n)
}

// EquipCharacter equipa un personaje/skin conservando accesorio y emotes.
func EquipCharacter(assetID int64) (string, error) {
	if assetID <= 0 {
		return "", errors.New("mobile: assetID debe ser > 0")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, _, err := b.loadUserAndClient(ctx)
	if err != nil {
		return "", err
	}
	mu.Lock()
	_, accID, emotes := b.selectedIDsLocked()
	mu.Unlock()
	if err := client.UpdateAppearance(ctx, api.AppearanceRequest{
		CharacterAssetID: assetID,
		AccessoryAssetID: accID,
		EmoteAssetIDs:    emotes,
	}); err != nil {
		return "", err
	}
	mu.Lock()
	b.updateLocalAppearanceLocked(assetID, accID, emotes)
	b.reloadLocalSpriteLocked()
	mu.Unlock()
	raw, _ := json.Marshal(map[string]any{"ok": true, "character_asset_id": assetID})
	return string(raw), nil
}

// EquipAccessory equipa un accesorio conservando personaje y emotes.
func EquipAccessory(assetID int64) (string, error) {
	if assetID <= 0 {
		return "", errors.New("mobile: assetID debe ser > 0")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, _, err := b.loadUserAndClient(ctx)
	if err != nil {
		return "", err
	}
	mu.Lock()
	charID, _, emotes := b.selectedIDsLocked()
	mu.Unlock()
	if charID <= 0 {
		return "", errors.New("mobile: no hay personaje equipado")
	}
	if err := client.UpdateAppearance(ctx, api.AppearanceRequest{
		CharacterAssetID: charID,
		AccessoryAssetID: assetID,
		EmoteAssetIDs:    emotes,
	}); err != nil {
		return "", err
	}
	mu.Lock()
	b.updateLocalAppearanceLocked(charID, assetID, emotes)
	mu.Unlock()
	raw, _ := json.Marshal(map[string]any{"ok": true, "accessory_asset_id": assetID})
	return string(raw), nil
}

// UnequipAccessory desequipa el accesorio (accessory_asset_id=0).
func UnequipAccessory() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, _, err := b.loadUserAndClient(ctx)
	if err != nil {
		return "", err
	}
	mu.Lock()
	charID, _, emotes := b.selectedIDsLocked()
	mu.Unlock()
	if charID <= 0 {
		return "", errors.New("mobile: no hay personaje equipado")
	}
	if err := client.UnequipAccessory(ctx, charID, emotes); err != nil {
		return "", err
	}
	mu.Lock()
	b.updateLocalAppearanceLocked(charID, 0, emotes)
	mu.Unlock()
	raw, _ := json.Marshal(map[string]any{"ok": true, "accessory_asset_id": 0})
	return string(raw), nil
}

type chestListResponse struct {
	Chests             []api.ChestState `json:"chests"`
	ServerTimeMs       int64            `json:"server_time_ms"`
	VisualCooldownMs   int64            `json:"visual_cooldown_ms"`
	TemplateCooldownMs int64            `json:"template_cooldown_ms"`
	Note               string           `json:"note"`
}

// ListChests devuelve el estado local de los cofres left/right (no existe
// endpoint remoto de listado): user/me + server_time de activity-config.
func ListChests() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, user, err := b.loadUserAndClient(ctx)
	if err != nil {
		return "", err
	}
	rawCfg, err := client.ActivityConfig(ctx)
	if err != nil {
		return "", err
	}
	act, err := assetcache.ParseActivityConfig(rawCfg)
	if err != nil {
		return "", err
	}
	serverMs := api.ServerTimeMs(act.ServerTime, time.Now())
	resp := chestListResponse{
		Chests:             api.ChestStates(user, serverMs),
		ServerTimeMs:       serverMs,
		VisualCooldownMs:   api.ChestVisualCooldownMs,
		TemplateCooldownMs: api.ChestTemplateCooldown,
		Note:               "sin endpoint de listado: estado local de user/me + activity-config",
	}
	raw, _ := json.Marshal(resp)
	return string(raw), nil
}

// OpenChest es una operación de ESCRITURA real contra /chests/open. Devuelve
// JSON con la recompensa. No debe llamarse en tests automáticos contra el
// servidor real; sólo bajo acción explícita del usuario.
func OpenChest(place string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, user, err := b.loadUserAndClient(ctx)
	if err != nil {
		return "", err
	}
	total := int64(user.TotalClickCount)
	mu.Lock()
	if b.eng != nil {
		total = b.eng.Stats().LocalTotal
	}
	mu.Unlock()
	reward, err := client.OpenChest(ctx, api.ChestOpenRequest{Place: place, ClickNum: total}, total)
	if err != nil {
		return "", err
	}
	raw, _ := json.Marshal(map[string]any{
		"ok":            true,
		"click_consume": int64(reward.ClickConsume),
		"asset_name":    reward.AssetName,
		"asset_type":    reward.AssetType,
		"asset_id":      int64(reward.AssetID),
		"rarity_type":   reward.RarityType,
	})
	return string(raw), nil
}

// SyncStatusJSON devuelve el estado de sync serializado, incluido el cooldown
// restante de 80013 (~30 s) y el ResolutionMode actual.
func SyncStatusJSON() (string, error) {
	st := SyncStatus()
	raw, err := json.Marshal(st)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
