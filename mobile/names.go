package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// El nombre visible de skins y accesorios no vive en appearance_asset.json:
// la app original lo compone con el diccionario /app/dict/<lang>.json (ver
// docs/skins-accessories-rarity-1.0.6.md §4). Aquí se cachea EN/ES en memoria.

type nameDict struct {
	Character map[string]string `json:"character"`
	Series    map[string]string `json:"series"`
	Accessory map[string]string `json:"accessory"`
	Emote     map[string]string `json:"emote"`
}

var (
	dictMu    sync.Mutex
	dictCache = map[string]*nameDict{} // lang -> dict
)

// dictTTL evita reusar el diccionario para siempre entre pantallas lejanas.
const dictTTL = 30 * time.Minute

var dictAt time.Time

// ResetNameDicts olvida los diccionarios en memoria (tras logout o cambio de host).
func ResetNameDicts() {
	dictMu.Lock()
	dictCache = map[string]*nameDict{}
	dictAt = time.Time{}
	dictMu.Unlock()
}

// loadNameDict devuelve el diccionario del idioma dado, de memoria o del
// assets_host. Nunca falla por red: si no se puede descargar, devuelve nil y
// la UI usa alias limpios.
func loadNameDict(ctx context.Context, lang string) *nameDict {
	if lang != "es" {
		lang = "en"
	}
	dictMu.Lock()
	if d, ok := dictCache[lang]; ok && time.Since(dictAt) < dictTTL {
		dictMu.Unlock()
		return d
	}
	dictMu.Unlock()

	store, err := assetStore()
	if err != nil {
		return nil
	}
	raw, err := store.FetchHostJSON(ctx, "app/dict/"+lang+".json")
	if err != nil {
		return nil
	}
	var d nameDict
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil
	}
	dictMu.Lock()
	dictCache[lang] = &d
	dictAt = time.Now()
	dictMu.Unlock()
	return &d
}

var roleNameRe = regexp.MustCompile(`^role_(\d+)_(\d+)`)
var accessoryNameRe = regexp.MustCompile(`^accessory_(\d+)`)

// resolveDictName replica resolveAssetDisplayName para skins y accesorios:
// nombre exacto del diccionario o composición personaje・serie / accesorio.
func resolveDictName(d *nameDict, assetType, assetName string) string {
	if d == nil || assetName == "" {
		return ""
	}
	key := strings.TrimSpace(assetName)
	key = strings.TrimSuffix(key, ".png")
	switch assetType {
	case "character_skin":
		if v, ok := d.Character[key]; ok && v != "" {
			return v
		}
		if v, ok := d.Character[key+".png"]; ok && v != "" {
			return v
		}
		if m := roleNameRe.FindStringSubmatch(key); m != nil {
			role := d.Character[m[1]]
			series := d.Series[m[2]]
			if role != "" && series != "" {
				return role + "・" + series
			}
			return role
		}
	case "accessory":
		if v, ok := d.Accessory[key]; ok && v != "" {
			return v
		}
		if v, ok := d.Accessory[key+".png"]; ok && v != "" {
			return v
		}
		if m := accessoryNameRe.FindStringSubmatch(key); m != nil {
			return d.Accessory[m[1]]
		}
	}
	return ""
}

// NameFor devuelve el nombre legible (diccionario EN/ES, catálogo o "") para
// un tipo e ID, usando el idioma guardado en la app.
func NameFor(kind string, assetID int64) string {
	lang := "en"
	mu.Lock()
	if b.cfg.Language == "es" {
		lang = "es"
	}
	hasBag := b.bagCache != nil
	var assetName string
	if hasBag {
		for _, it := range b.bagCache {
			if int64(it.AssetID) == assetID && it.AssetType == kind {
				assetName = it.AssetName
				break
			}
		}
	}
	mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if assetName != "" {
		if d := loadNameDict(ctx, lang); d != nil {
			if n := resolveDictName(d, kind, assetName); n != "" {
				return n
			}
		}
	}
	if store, err := assetStore(); err == nil {
		if n := store.Name(kind, strconv.FormatInt(assetID, 10)); n != "" {
			return n
		}
	}
	return ""
}

// ValidateLang normaliza el idioma pedido ("es"/"en", resto = "en").
func ValidateLang(lang string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "es":
		return "es", nil
	case "en", "":
		return "en", nil
	default:
		return "en", errors.New("mobile: idioma no soportado")
	}
}
