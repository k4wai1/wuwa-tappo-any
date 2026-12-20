package assetcache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Tipos de mapa confirmados en appearance_asset.json (docs/protocol.md).
const (
	KindCharacter        = "character_skin"
	KindAccessory        = "accessory"
	KindEmote            = "emote"
	KindCharacterAtlas   = "character_skin_atlas"
	KindAccessoryAtlas   = "accessory_atlas"
	KindEmoteAtlas       = "emote_atlas"
	DefaultAssetsHost    = "https://wutheringwaves-wuwatappo.kurogames-global.com"
	appearanceAssetFile  = "appearance_asset.json"
	catalogMetaFile      = "catalog-meta.json"
	appearanceHostPath   = "/app/json-host/appearance_asset_host.json"
	latestGlobalHostPath = "/app/json-host/latest-global_host.json"
)

var catalogKinds = []string{
	KindCharacter, KindCharacterAtlas,
	KindAccessory, KindAccessoryAtlas,
	KindEmote, KindEmoteAtlas,
}

// Layer es una imagen con sus offsets lógicos del catálogo.
type Layer struct {
	URL       string  `json:"url"`
	OffsetX   float64 `json:"offset_x"`
	OffsetY   float64 `json:"offset_y"`
	MyOffsetX float64 `json:"my_offset_x"`
	MyOffsetY float64 `json:"my_offset_y"`
	Width     float64 `json:"width,omitempty"`
	Height    float64 `json:"height,omitempty"`
}

// Entry es una entrada de appearance_asset.json. Las capas body/head solo
// aparecen en character_skin; los atlas usan HeightLightID.
type Entry struct {
	Layer
	Name          string `json:"name,omitempty"`
	Title         string `json:"title,omitempty"`
	Label         string `json:"label,omitempty"`
	GameRoleID    int64  `json:"game_role_id,omitempty"`
	HeightLightID int64  `json:"height_light_id,omitempty"`
	Body1         *Layer `json:"body1,omitempty"`
	Body2         *Layer `json:"body2,omitempty"`
	Body3         *Layer `json:"body3,omitempty"`
	Head1         *Layer `json:"head1,omitempty"`
	Head2         *Layer `json:"head2,omitempty"`
}

// Catalog es el catálogo de apariencia descargado del host oficial.
type Catalog struct {
	CharacterSkin      map[string]Entry `json:"character_skin"`
	Accessory          map[string]Entry `json:"accessory"`
	Emote              map[string]Entry `json:"emote"`
	CharacterSkinAtlas map[string]Entry `json:"character_skin_atlas"`
	AccessoryAtlas     map[string]Entry `json:"accessory_atlas"`
	EmoteAtlas         map[string]Entry `json:"emote_atlas"`
}

// ActivityConfig es el subconjunto confirmado de /api/common/activity-config.
type ActivityConfig struct {
	ServerTime   int64  `json:"server_time"`
	AssetsHost   string `json:"assets_host"`
	AssetsJSONTs int64  `json:"assets_json_ts"`
}

// ActivitySource es cualquier cliente que implemente ActivityConfig (por
// ejemplo *api.Client); evita acoplar assetcache al cliente HTTP de la API.
type ActivitySource interface {
	ActivityConfig(ctx context.Context) (json.RawMessage, error)
}

// CatalogStatus resume la sincronización del catálogo.
type CatalogStatus struct {
	AssetsHost   string
	AssetsJSONTs int64
	FromCache    bool
	Downloaded   bool
	NotModified  bool
	CatalogBytes int64
	Counts       map[string]int
}

// ParseActivityConfig interpreta el `data` de activity-config.
func ParseActivityConfig(raw []byte) (ActivityConfig, error) {
	var cfg ActivityConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return ActivityConfig{}, fmt.Errorf("assetcache: activity-config inválido: %w", err)
	}
	cfg.AssetsHost = strings.TrimRight(strings.TrimSpace(cfg.AssetsHost), "/")
	if cfg.AssetsHost == "" {
		cfg.AssetsHost = DefaultAssetsHost
	}
	return cfg, nil
}

func newCatalog() *Catalog {
	return &Catalog{
		CharacterSkin:      map[string]Entry{},
		Accessory:          map[string]Entry{},
		Emote:              map[string]Entry{},
		CharacterSkinAtlas: map[string]Entry{},
		AccessoryAtlas:     map[string]Entry{},
		EmoteAtlas:         map[string]Entry{},
	}
}

func (c *Catalog) mapFor(kind string) map[string]Entry {
	if c == nil {
		return nil
	}
	switch kind {
	case KindCharacter:
		return c.CharacterSkin
	case KindAccessory:
		return c.Accessory
	case KindEmote:
		return c.Emote
	case KindCharacterAtlas:
		return c.CharacterSkinAtlas
	case KindAccessoryAtlas:
		return c.AccessoryAtlas
	case KindEmoteAtlas:
		return c.EmoteAtlas
	default:
		return nil
	}
}

func (c *Catalog) counts() map[string]int {
	out := make(map[string]int, len(catalogKinds))
	for _, kind := range catalogKinds {
		out[kind] = len(c.mapFor(kind))
	}
	return out
}

func parseCatalog(raw []byte) (*Catalog, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, fmt.Errorf("assetcache: appearance_asset.json inválido: %w", err)
	}
	cat := newCatalog()
	found := 0
	for _, kind := range catalogKinds {
		msg, ok := top[kind]
		if !ok {
			continue
		}
		var entries map[string]Entry
		if err := json.Unmarshal(msg, &entries); err != nil {
			return nil, fmt.Errorf("assetcache: mapa %s inválido: %w", kind, err)
		}
		switch kind {
		case KindCharacter:
			cat.CharacterSkin = entries
		case KindAccessory:
			cat.Accessory = entries
		case KindEmote:
			cat.Emote = entries
		case KindCharacterAtlas:
			cat.CharacterSkinAtlas = entries
		case KindAccessoryAtlas:
			cat.AccessoryAtlas = entries
		case KindEmoteAtlas:
			cat.EmoteAtlas = entries
		}
		if len(entries) > 0 {
			found++
		}
		for id, entry := range entries {
			for _, u := range EntryURLs(entry) {
				_, rel, err := splitAssetRef("", u)
				if err != nil {
					return nil, fmt.Errorf("assetcache: URL inválida en %s[%s]: %w", kind, id, err)
				}
				if err := ensureAssetExt(rel); err != nil {
					return nil, fmt.Errorf("assetcache: URL inválida en %s[%s]: %w", kind, id, err)
				}
			}
		}
	}
	if found == 0 {
		return nil, errors.New("assetcache: appearance_asset.json sin entradas conocidas")
	}
	return cat, nil
}

// EntryURLs devuelve las URLs únicas de una entrada (imagen base y capas).
func EntryURLs(e Entry) []string {
	seen := map[string]bool{}
	var out []string
	add := func(l *Layer) {
		if l == nil {
			return
		}
		u := strings.TrimSpace(l.URL)
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}
	add(&e.Layer)
	add(e.Body1)
	add(e.Body2)
	add(e.Body3)
	add(e.Head1)
	add(e.Head2)
	return out
}

// DisplayName devuelve el nombre legible de una entrada del catálogo o "" si
// el bundle no lo trae. Tolera los nombres alternativos conocidos
// (name/title/label) y descarta valores que parezcan rutas o IDs técnicos.
func (e Entry) DisplayName() string {
	for _, candidate := range []string{e.Name, e.Title, e.Label} {
		if v := cleanDisplayName(candidate); v != "" {
			return v
		}
	}
	return ""
}

// cleanDisplayName acepta sólo texto humano: nada que acabe en extensión de
// archivo, contenga rutas o sea puramente numérico/UUID.
func cleanDisplayName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if strings.ContainsAny(s, "/\\") || strings.Contains(lower, ".png") ||
		strings.Contains(lower, ".jpg") || strings.Contains(lower, ".webp") {
		return ""
	}
	if strings.HasPrefix(lower, "http") || strings.HasPrefix(lower, "role_") ||
		strings.HasPrefix(lower, "accessory_") {
		return ""
	}
	digits := 0
	letters := 0
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			letters++
		case r == '-' || r == '_' || r == ' ':
		default:
			return s
		}
	}
	// Un UUID o un ID técnico es casi todo dígitos y guiones sin palabras.
	if digits > 0 && letters <= 2 {
		return ""
	}
	if digits > 0 && !strings.Contains(s, " ") {
		return ""
	}
	return s
}

// Name busca el nombre legible de un asset por tipo e ID en el catálogo
// cacheado (sin red). Devuelve "" si no hay catálogo o la entrada no tiene nombre.
func (s *Store) Name(kind, id string) string {
	if e, ok := s.Lookup(kind, id); ok {
		return e.DisplayName()
	}
	return ""
}

// LocalCharacter busca en el catálogo cacheado el primer character_skin con
// PNG base ya presente en la caché local o en BaseDir, sin abrir red.
func (s *Store) LocalCharacter() (id string, asset Asset, rawURL string, ok bool) {
	s.mu.Lock()
	cat := s.catalog
	s.mu.Unlock()
	if cat == nil || len(cat.CharacterSkin) == 0 {
		return "", Asset{}, "", false
	}
	ids := make([]string, 0, len(cat.CharacterSkin))
	for k := range cat.CharacterSkin {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	for _, k := range ids {
		for _, u := range EntryURLs(cat.CharacterSkin[k]) {
			if a, err := s.ResolveLocal(u); err == nil {
				return k, a, u, true
			}
		}
	}
	return "", Asset{}, "", false
}

// FetchHostJSON descarga un JSON auxiliar del assets_host (p. ej.
// app/json-host/dict_host.json o app/dict/en.json) sin guardarlo en disco.
// Devuelve error si no hay host conocido o falla la red.
func (s *Store) FetchHostJSON(ctx context.Context, rel string) ([]byte, error) {
	s.mu.Lock()
	host := s.meta.AssetsHost
	s.mu.Unlock()
	if h, err := normalizeHost(host); err == nil && h != "" {
		host = h
	} else {
		host = DefaultAssetsHost
	}
	requestURL, _, err := splitAssetRef(host, rel)
	if err != nil {
		return nil, fmt.Errorf("assetcache: ruta JSON inválida %q: %w", rel, err)
	}
	resp, err := s.getLimited(ctx, requestURL, defaultMaxHostJSON, nil)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// FindBaseAsset busca un archivo del BYO-EXE por ruta relativa (admite los
// nombres con hash de Vite). Devuelve la ruta en disco o false.
func (s *Store) FindBaseAsset(rel string) (string, bool) {
	if s.cfg.BaseDir == "" {
		return "", false
	}
	return lookupBase(s.cfg.BaseDir, rel)
}

// Lookup busca una entrada por tipo y ID (clave string del mapa).
func (s *Store) Lookup(kind, id string) (Entry, bool) {
	s.mu.Lock()
	if s.catalog == nil {
		// El catálogo pudo llegar después de crear el Store (p. ej. descargado
		// por otra instancia compartida): se intenta cargar una vez.
		if meta, cat, ok := loadDiskCatalog(s.cfg.Root); ok {
			s.meta = meta
			s.catalog = cat
		}
	}
	cat := s.catalog
	s.mu.Unlock()
	if cat == nil {
		return Entry{}, false
	}
	m := cat.mapFor(kind)
	if m == nil {
		return Entry{}, false
	}
	e, ok := m[strings.TrimSpace(id)]
	return e, ok
}
