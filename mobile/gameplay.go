package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"time"

	"github.com/k4wai1/wuwa-tappo-any/internal/api"
	"github.com/k4wai1/wuwa-tappo-any/internal/assetcache"
	"github.com/k4wai1/wuwa-tappo-any/internal/pet"
	"github.com/k4wai1/wuwa-tappo-any/internal/session"
)

// ItemView añade estado de posesión/bloqueo y selección a un BagItem.
type ItemView struct {
	api.BagItem
	Owned     bool `json:"owned"`
	Locked    bool `json:"locked"`
	Universal bool `json:"universal"`
	Selected  bool `json:"selected"`
	// DisplayName es el nombre legible del catálogo/bundle; vacío si no hay.
	DisplayName string `json:"display_name,omitempty"`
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

// EquippedEmotes devuelve JSON con hasta 5 IDs de emotes equipados, en el
// orden del usuario y sin duplicados. Es la fuente del abanico del overlay.
func EquippedEmotes() (string, error) {
	mu.Lock()
	if !b.inited {
		mu.Unlock()
		return "", errors.New("mobile: llama a Init primero")
	}
	_, _, emotes := b.selectedIDsLocked()
	mu.Unlock()
	ids := make([]int64, 0, 5)
	seen := make(map[int64]bool, 5)
	for _, id := range emotes {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) == 5 {
			break
		}
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return "", err
	}
	return string(raw), nil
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
	b.userAt = time.Now()
	mu.Unlock()
	return client, user, nil
}

// bagTTL es cuánto se reutiliza la bolsa reciente entre pantallas/taps.
const bagTTL = 90 * time.Second

// meTTL es cuánto se reutiliza user/me para listados (no para escrituras).
const meTTL = 45 * time.Second

// bagList devuelve la bolsa reutilizando la copia reciente si es válida: pulsar
// Equipar no debe repetir POST bags/list (ni su parseo) cada vez. La lista se
// ordena una sola vez y se comparte en modo lectura.
func (b *bridge) bagList(ctx context.Context, client *api.Client) ([]api.BagItem, error) {
	mu.Lock()
	if b.bagCache != nil && time.Since(b.bagAt) < bagTTL {
		items := b.bagCache
		mu.Unlock()
		return items, nil
	}
	mu.Unlock()
	items, err := client.BagsList(ctx)
	if err != nil {
		return nil, err
	}
	api.SortBagItemsByCollect(items)
	mu.Lock()
	b.bagCache = items
	b.bagAt = time.Now()
	mu.Unlock()
	return items, nil
}

// invalidateBagLocked descarta la bolsa memorizada (tras abrir cofres o
// recargar a mano), para que la próxima lista pida datos frescos.
func (b *bridge) invalidateBagLocked() {
	b.bagCache = nil
	b.bagAt = time.Time{}
}

// clientWithUser devuelve un cliente y el usuario local, reutilizando user/me
// si es reciente (ttl) y pidiéndolo sólo cuando toca.
func (b *bridge) clientWithUser(ctx context.Context, ttl time.Duration) (*api.Client, api.User, error) {
	mu.Lock()
	if !b.inited {
		mu.Unlock()
		return nil, api.User{}, errors.New("mobile: llama a Init primero")
	}
	cfg := b.cfg
	if b.hasUser && ttl > 0 && time.Since(b.userAt) < ttl {
		user := b.user
		mu.Unlock()
		_, client, err := session.LoadTokenClient(ctx, cfg)
		return client, user, err
	}
	mu.Unlock()
	return b.loadUserAndClient(ctx)
}

func filterItems(items []api.BagItem, assetType string, selectedID int64) []ItemView {
	return filterItemsNaming(items, assetType, selectedID, nil)
}

// filterItemsNaming como filterItems, pero rellena DisplayName con nameFor
// (catálogo local) cuando existe.
func filterItemsNaming(
	items []api.BagItem,
	assetType string,
	selectedID int64,
	nameFor func(assetType, id string) string,
) []ItemView {
	out := make([]ItemView, 0, len(items))
	for _, it := range items {
		if assetType != "" && it.AssetType != assetType {
			continue
		}
		display := ""
		if nameFor != nil {
			display = nameFor(it.AssetType, fmt.Sprint(int64(it.AssetID)))
		}
		out = append(out, ItemView{
			BagItem:     it,
			Owned:       it.Owned(),
			Locked:      it.Locked(),
			Universal:   it.Universal(),
			Selected:    int64(it.AssetID) == selectedID && selectedID > 0,
			DisplayName: display,
		})
	}
	return out
}

// itemNameFor resuelve nombres legibles desde appearance_asset.json cacheado,
// sin red ni descargar assets por cada fila de la lista.
func (b *bridge) itemNameFor(assetType, id string) string {
	store, err := b.assetsStoreLocked()
	if err != nil {
		return ""
	}
	return store.Name(assetType, id)
}

// fillDisplayNames completa DisplayName con el diccionario EN/ES (la fuente real
// de nombres de la app original) y, si falta, con el catálogo de imágenes.
func (b *bridge) fillDisplayNames(items []ItemView) {
	need := false
	for _, it := range items {
		if it.DisplayName == "" {
			need = true
			break
		}
	}
	if !need {
		return
	}
	mu.Lock()
	lang := "en"
	if b.cfg.Language == "es" {
		lang = "es"
	}
	mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dict := loadNameDict(ctx, lang)
	for i := range items {
		if items[i].DisplayName != "" {
			continue
		}
		if dict != nil {
			if n := resolveDictName(dict, items[i].AssetType, items[i].AssetName); n != "" {
				items[i].DisplayName = n
				continue
			}
		}
		items[i].DisplayName = b.itemNameFor(items[i].AssetType, fmt.Sprint(int64(items[i].AssetID)))
	}
}

// ListCharacters devuelve JSON con los personajes/skins y su estado
// poseído/bloqueado (quantity > 0), rareza normalizada y origen role_id.
func ListCharacters() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, _, err := b.clientWithUser(ctx, meTTL)
	if err != nil {
		return "", err
	}
	items, err := b.bagList(ctx, client)
	if err != nil {
		return "", err
	}
	mu.Lock()
	charID, _, _ := b.selectedIDsLocked()
	mu.Unlock()
	resp := listItemsResponse{
		Items:               filterItemsNaming(items, assetcache.KindCharacter, charID, b.itemNameFor),
		SelectedCharacterID: idString(charID),
	}
	b.fillDisplayNames(resp.Items)
	raw, _ := json.Marshal(resp)
	return string(raw), nil
}

// ListAccessories devuelve JSON con los accesorios y su estado.
func ListAccessories() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, _, err := b.clientWithUser(ctx, meTTL)
	if err != nil {
		return "", err
	}
	items, err := b.bagList(ctx, client)
	if err != nil {
		return "", err
	}
	mu.Lock()
	_, accID, _ := b.selectedIDsLocked()
	mu.Unlock()
	resp := listItemsResponse{
		Items:               filterItemsNaming(items, assetcache.KindAccessory, accID, b.itemNameFor),
		SelectedAccessoryID: idString(accID),
	}
	b.fillDisplayNames(resp.Items)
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
// Actualiza el estado local al instante y pre-calentar los frames en segundo
// plano; no recarga el catálogo ni descarga assets ajenos al personaje.
func EquipCharacter(assetID int64) (string, error) {
	if assetID <= 0 {
		return "", errors.New("mobile: assetID debe ser > 0")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	mu.Lock()
	if !b.inited {
		mu.Unlock()
		return "", errors.New("mobile: llama a Init primero")
	}
	cfg := b.cfg
	loaded := b.hasUser
	mu.Unlock()
	if !loaded {
		if _, _, err := b.loadUserAndClient(ctx); err != nil {
			return "", err
		}
	}
	mu.Lock()
	_, accID, emotes := b.selectedIDsLocked()
	mu.Unlock()
	_, client, err := session.LoadTokenClient(ctx, cfg)
	if err != nil {
		return "", err
	}
	if err := client.UpdateAppearance(ctx, api.AppearanceRequest{
		CharacterAssetID: assetID,
		AccessoryAssetID: accID,
		EmoteAssetIDs:    emotes,
	}); err != nil {
		return "", err
	}
	mu.Lock()
	b.updateLocalAppearanceLocked(assetID, accID, emotes)
	b.userAt = time.Now()
	mu.Unlock()
	b.warmUpEquipped()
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
	mu.Lock()
	if !b.inited {
		mu.Unlock()
		return "", errors.New("mobile: llama a Init primero")
	}
	cfg := b.cfg
	loaded := b.hasUser
	mu.Unlock()
	if !loaded {
		if _, _, err := b.loadUserAndClient(ctx); err != nil {
			return "", err
		}
	}
	mu.Lock()
	charID, _, emotes := b.selectedIDsLocked()
	mu.Unlock()
	if charID <= 0 {
		return "", errors.New("mobile: no hay personaje equipado")
	}
	_, client, err := session.LoadTokenClient(ctx, cfg)
	if err != nil {
		return "", err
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
	b.userAt = time.Now()
	mu.Unlock()
	b.warmUpEquipped()
	raw, _ := json.Marshal(map[string]any{"ok": true, "accessory_asset_id": assetID})
	return string(raw), nil
}

// UnequipAccessory desequipa el accesorio (accessory_asset_id=0).
func UnequipAccessory() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	mu.Lock()
	if !b.inited {
		mu.Unlock()
		return "", errors.New("mobile: llama a Init primero")
	}
	cfg := b.cfg
	loaded := b.hasUser
	mu.Unlock()
	if !loaded {
		if _, _, err := b.loadUserAndClient(ctx); err != nil {
			return "", err
		}
	}
	mu.Lock()
	charID, _, emotes := b.selectedIDsLocked()
	mu.Unlock()
	if charID <= 0 {
		return "", errors.New("mobile: no hay personaje equipado")
	}
	_, client, err := session.LoadTokenClient(ctx, cfg)
	if err != nil {
		return "", err
	}
	if err := client.UnequipAccessory(ctx, charID, emotes); err != nil {
		return "", err
	}
	mu.Lock()
	b.updateLocalAppearanceLocked(charID, 0, emotes)
	b.userAt = time.Now()
	mu.Unlock()
	b.warmUpEquipped()
	raw, _ := json.Marshal(map[string]any{"ok": true, "accessory_asset_id": 0})
	return string(raw), nil
}

// warmUpEquipped pre-calienta en segundo plano los frames del personaje/
// accesorio recién equipado (capas, idle/press y PNG) para que el overlay
// cambie casi al instante. Nunca bloquea la llamada que lo invoca.
func (b *bridge) warmUpEquipped() {
	mu.Lock()
	epoch := b.epoch
	mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		for _, actions := range [][2]int{{1, 1}, {2, 1}, {3, 1}, {1, 2}} {
			mu.Lock()
			if !b.inited || b.epoch != epoch {
				mu.Unlock()
				return
			}
			st := pet.State{BodyAction: actions[0], HeadAction: actions[1]}
			_, meta, err := b.compositeForStateLocked(ctx, st)
			if err == nil && meta.real {
				if img, ok := b.compositeCache.Peek(meta.key); ok {
					if n, ok := img.(*image.NRGBA); ok {
						_, _, _ = b.compositeBytesLocked(meta.key, n)
					}
				}
			}
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
}

type chestListResponse struct {
	Chests             []api.ChestState `json:"chests"`
	ServerTimeMs       int64            `json:"server_time_ms"`
	VisualCooldownMs   int64            `json:"visual_cooldown_ms"`
	TemplateCooldownMs int64            `json:"template_cooldown_ms"`
	RequiredClicks     int64            `json:"required_clicks"`
	TotalClickCount    int64            `json:"total_click_count"`
	TotalClickConsume  int64            `json:"total_click_consume"`
	AvailableClicks    int64            `json:"available_clicks"`
	Note               string           `json:"note"`
}

// emitChests publica el estado de cofres al listener (no bloqueante).
func emitChests(states []api.ChestState) {
	var l, r api.ChestState
	for _, s := range states {
		switch s.Place {
		case "left":
			l = s
		case "right":
			r = s
		}
	}
	emitChest(l.Ready, l.RemainingMs, l.MissingClicks, r.Ready, r.RemainingMs, r.MissingClicks)
}

// chestSnapshot reúne el estado de cofres: user/me, reloj del servidor y
// clics disponibles (del motor live si existe, si no del total de user/me).
func (b *bridge) chestSnapshot(ctx context.Context, client *api.Client, user api.User) (chestListResponse, error) {
	total := int64(user.TotalClickCount)
	consume := int64(user.TotalClickConsume)
	mu.Lock()
	if b.eng != nil {
		st := b.eng.Stats()
		total = st.TotalClickCount
		consume = st.TotalClickConsume
	}
	mu.Unlock()
	rawCfg, err := client.ActivityConfig(ctx)
	if err != nil {
		return chestListResponse{}, err
	}
	act, err := assetcache.ParseActivityConfig(rawCfg)
	if err != nil {
		return chestListResponse{}, err
	}
	serverMs := api.ServerTimeMs(act.ServerTime, time.Now())
	available := total - consume
	if available < 0 {
		available = 0
	}
	states := api.ChestStates(user, serverMs, available)
	return chestListResponse{
		Chests:             states,
		ServerTimeMs:       serverMs,
		VisualCooldownMs:   api.ChestVisualCooldownMs,
		TemplateCooldownMs: api.ChestTemplateCooldown,
		RequiredClicks:     api.ChestRequiredClicks,
		TotalClickCount:    total,
		TotalClickConsume:  consume,
		AvailableClicks:    available,
		Note:               "sin endpoint de listado: estado local de user/me + activity-config; ready = cooldown 0 y clics >= 1000",
	}, nil
}

// ListChests devuelve el estado local de los cofres left/right (no existe
// endpoint remoto de listado): user/me + server_time de activity-config. Usa
// el user/me reciente (meTTL) porque es sólo lectura; OpenChest, al escribir,
// siempre pide user/me fresco.
func ListChests() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, user, err := b.clientWithUser(ctx, meTTL)
	if err != nil {
		return "", err
	}
	resp, err := b.chestSnapshot(ctx, client, user)
	if err != nil {
		return "", err
	}
	emitChests(resp.Chests)
	raw, _ := json.Marshal(resp)
	return string(raw), nil
}

// OpenChest es una operación de ESCRITURA real contra /chests/open. Valida
// antes disponibilidad (cooldown 0 y clics >= 1000) sin llamar al servidor si
// no se cumple. Devuelve JSON con la recompensa. No debe llamarse en tests
// automáticos contra el servidor real; sólo bajo acción explícita del usuario.
func OpenChest(place string) (string, error) {
	if place != "left" && place != "right" {
		return "", api.ErrChestPlaceInvalid
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, user, err := b.loadUserAndClient(ctx)
	if err != nil {
		return "", err
	}
	snap, err := b.chestSnapshot(ctx, client, user)
	if err != nil {
		return "", err
	}
	var target *api.ChestState
	for i := range snap.Chests {
		if snap.Chests[i].Place == place {
			target = &snap.Chests[i]
			break
		}
	}
	if target == nil {
		return "", api.ErrChestNone
	}
	if !target.Ready {
		switch target.Reason {
		case api.ChestReasonCooldown:
			return "", &api.ChestError{Reason: "cooldown", Err: api.ErrChestCooldown}
		case api.ChestReasonNotEnoughClicks:
			return "", &api.ChestError{Reason: "click_not_enough", Err: api.ErrChestClickNotEnough}
		default:
			return "", &api.ChestError{Reason: "cooldown", Err: api.ErrChestCooldown}
		}
	}
	reward, err := client.OpenChest(ctx, api.ChestOpenRequest{Place: place, ClickNum: snap.TotalClickCount}, snap.AvailableClicks)
	if err != nil {
		return "", err
	}
	// Refresca user/me tras la escritura y ajusta el contador de consumo.
	if me, meErr := client.Me(ctx); meErr == nil {
		mu.Lock()
		b.user = me
		b.hasUser = true
		b.userAt = time.Now()
		b.invalidateBagLocked()
		if b.eng != nil {
			_ = b.eng.SetServerTotal(int64(me.TotalClickCount))
			b.eng.SetClickConsume(int64(me.TotalClickConsume))
		}
		mu.Unlock()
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
	emitCounter(st.TotalClickCount)
	raw, err := json.Marshal(st)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
