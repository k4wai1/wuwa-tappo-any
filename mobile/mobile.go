package mobile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/k4wai1/wuwa-tappo-any/internal/api"
	"github.com/k4wai1/wuwa-tappo-any/internal/assetcache"
	"github.com/k4wai1/wuwa-tappo-any/internal/config"
	"github.com/k4wai1/wuwa-tappo-any/internal/core"
	"github.com/k4wai1/wuwa-tappo-any/internal/extractor"
	"github.com/k4wai1/wuwa-tappo-any/internal/pet"
	"github.com/k4wai1/wuwa-tappo-any/internal/session"
)

const (
	webLoginPendingFile = "web-login-pending.json"
	webLoginPendingTTL  = 15 * time.Minute
)

type Status struct {
	HasSession    bool
	LoggedIn      bool
	Nickname      string
	UserId        int64
	LocalTotal    int64
	ServerTotal   int64
	Pending       int64
	SyncedReports int64
	LastError     string
	Live          bool
	ScaleFactor   float64
	SpriteSource  string
	SpriteWidth   int32
	SpriteHeight  int32
	SurfaceWidth  int32
	SurfaceHeight int32
	PetActive     bool
	AssetsDir     string
	// ResolutionMode es "native" o "half" para el bitmap compuesto.
	ResolutionMode string
	// CooldownRemainingMs es el restante del cooldown de sync (80013, ~30 s).
	CooldownRemainingMs int64
	// TotalClickCount es el contador visible monotónico.
	TotalClickCount int64
	// TotalClickConsume son los clics gastados (cofres).
	TotalClickConsume int64
	// AvailableClicks = TotalClickCount - TotalClickConsume.
	AvailableClicks int64
	// SyncIntervalSeconds es el intervalo automático de sync (60 s).
	SyncIntervalSeconds int64
}

type UserInfo struct {
	UserId      int64
	Cuid        string
	Nickname    string
	Total       int64
	CharacterId string
	AccessoryId string
	EmoteId     string
}

type ExtractResult struct {
	Sha256             string
	MatchesRecommended bool
	Container          string
	Version            string
	Warning            string
	Assets             int32
	TotalBytes         int64
	SkippedFonts       int32
	SkippedBytes       int64
	ManifestPath       string
}

type AssetResult struct {
	Downloaded      int32
	RemoteBytes     int64
	Cached          int32
	Base            int32
	Assets          int32
	TotalBytes      int64
	CatalogBytes    int64
	CharacterId     string
	CharacterAssets int32
	AccessoryAssets int32
	EmoteAssets     int32
}

type Frame struct {
	Pix    []byte
	Width  int32
	Height int32
	Active bool
	Total  int64
	Status string
}

type webLoginPending struct {
	State      string `json:"state"`
	ExpireAtMs int64  `json:"expire_at_ms"`
}

type bridge struct {
	inited    bool
	dataDir   string
	cacheDir  string
	cfg       config.Config
	sprite    *image.NRGBA
	spriteSrc string
	// spriteFull es el PNG sin recortar (560×560) para el compositor: el
	// recorte de sprite sólo sirve al render legacy, no debe encoger la base.
	spriteFull *image.NRGBA
	pet        *pet.Pet
	lastFrame  time.Time
	lastTotal  int64
	// store reutiliza el catálogo ya parseado entre llamadas (cada tick).
	store *assetcache.Store
	// bagCache/bagAt memorizan la bolsa reciente para no repetir bags/list en
	// cada tap de Equipar; userAt limita las llamadas a user/me.
	bagCache []api.BagItem
	bagAt    time.Time
	userAt   time.Time
	// epoch sube en cada Init para que el pre-calentado en segundo plano de un
	// estado anterior se detenga en vez de tocar el nuevo.
	epoch int64
	// loadoutVersion sube al cambiar personaje/accesorio/resolución/assets:
	// Android recarga sus bitmaps cuando cambia.
	loadoutVersion int64

	resolutionMode    pet.ResolutionMode
	compositeCache    *pet.Cache
	layerCache        *pet.Cache
	compositeRevision int64
	lastCompositeKey  string
	compositePixKey   string
	compositePixBytes []byte
	// pngCache guarda el PNG por frameKey (acotado) para no re-codificar al
	// volver de press a idle.
	pngCache map[string][]byte
	pngOrder []string
	// loadoutKeyPrefix agrupa las claves del loadout actual y loadoutKeys las
	// va enumerando para la precarga de Android (máx. body1..3 × head1..2).
	loadoutKeyPrefix string
	loadoutKeys      []string

	hasUser bool
	user    api.User

	live      *session.Live
	eng       *core.Engine
	engCancel context.CancelFunc
	engDone   chan error
}

var (
	mu sync.Mutex
	b  bridge
)

func Init(dataDir, cacheDir string) error {
	dataDir = strings.TrimSpace(dataDir)
	cacheDir = strings.TrimSpace(cacheDir)
	if dataDir == "" {
		return errors.New("mobile: dataDir vacío")
	}
	if cacheDir == "" {
		cacheDir = filepath.Join(dataDir, "cache")
	}
	dataDir = filepath.Clean(dataDir)
	cacheDir = filepath.Clean(cacheDir)

	mu.Lock()
	if b.inited && b.dataDir == dataDir && b.cacheDir == cacheDir {
		mu.Unlock()
		return nil
	}
	mu.Unlock()

	_ = StopLive()

	if err := os.Setenv("XDG_CONFIG_HOME", filepath.Join(dataDir, "config")); err != nil {
		return err
	}
	if err := os.Setenv("XDG_DATA_HOME", filepath.Join(dataDir, "data")); err != nil {
		return err
	}
	if err := os.Setenv("XDG_CACHE_HOME", filepath.Join(cacheDir, "cache")); err != nil {
		return err
	}
	for _, dir := range []string{
		filepath.Join(dataDir, "config", config.AppDirName),
		filepath.Join(dataDir, "data", config.AppDirName),
		filepath.Join(cacheDir, "cache", config.AppDirName, "assets"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := cfg.Normalize(); err != nil {
		return err
	}
	p := pet.New(pet.Config{ScaleFactor: cfg.ScaleFactor, Frames: 4})

	mu.Lock()
	prevEpoch := b.epoch
	b = bridge{
		inited:    true,
		dataDir:   dataDir,
		cacheDir:  cacheDir,
		cfg:       cfg,
		sprite:    proceduralSprite(),
		spriteSrc: "procedural",
		pet:       p,
		lastFrame: time.Now(),
		epoch:     prevEpoch + 1,

		resolutionMode: pet.ResolutionNative,
		compositeCache: pet.NewCache(64, 64<<20),
		layerCache:     pet.NewCache(16, 128<<20),
		pngCache:       make(map[string][]byte),
	}
	b.reloadLocalSpriteLocked()
	mu.Unlock()
	return nil
}

func BuildLoginURL(lang string) (string, error) {
	mu.Lock()
	if !b.inited {
		mu.Unlock()
		return "", errors.New("mobile: llama a Init primero")
	}
	cfg := b.cfg
	mu.Unlock()

	state, err := api.GenerateWebLoginState()
	if err != nil {
		return "", err
	}
	loginURL, err := api.BuildWebLoginURL(state, lang)
	if err != nil {
		return "", err
	}
	if err := saveLoginPending(cfg, state); err != nil {
		return "", err
	}
	return loginURL, nil
}

func CompleteWebLogin(callbackURL string) error {
	mu.Lock()
	if !b.inited {
		mu.Unlock()
		return errors.New("mobile: llama a Init primero")
	}
	cfg := b.cfg
	mu.Unlock()

	pending, err := loadLoginPending(cfg)
	if err != nil {
		return err
	}
	cb, err := api.ParseWebCallback(callbackURL, pending.State)
	if err != nil {
		return err
	}
	client := api.NewClient(session.BaseURL(cfg), "")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sess, err := client.LoginWithWebCallback(ctx, cb, func(items []api.Player) (api.Player, error) {
		if len(items) == 0 {
			return api.Player{}, api.ErrNoPlayer
		}
		return items[0], nil
	})
	if err != nil {
		return err
	}
	expireMs := sess.ExpireAtMs()
	if sess.Token == "" || expireMs <= 0 {
		return errors.New("login web: respuesta sin token o expire_time válido")
	}
	stored := config.Session{
		InfoToken:     sess.Token,
		ExpireAtMs:    expireMs,
		CUID:          cb.CUID,
		LastLoginTime: int64(sess.ExpireTime),
	}
	if err := config.SaveSession(stored); err != nil {
		return err
	}
	if err := clearLoginPending(cfg); err != nil {
		return err
	}
	client.SetToken(sess.Token)
	user, err := client.Me(ctx)
	if err != nil {
		return fmt.Errorf("sesión guardada, pero user/me falló: %w", err)
	}
	if user.CUID != "" {
		stored.CUID = user.CUID
		if err := config.SaveSession(stored); err != nil {
			return err
		}
	}
	mu.Lock()
	b.user = user
	b.hasUser = true
	b.userAt = time.Now()
	b.reloadLocalSpriteLocked()
	b.dropAssetsStoreLocked()
	mu.Unlock()
	return nil
}

func SyncStatus() *Status {
	mu.Lock()
	defer mu.Unlock()
	if !b.inited {
		return &Status{}
	}
	st := &Status{
		ScaleFactor:  b.cfg.ScaleFactor,
		SpriteSource: b.spriteSrc,
	}
	if b.sprite != nil {
		st.SpriteWidth = int32(b.sprite.Bounds().Dx())
		st.SpriteHeight = int32(b.sprite.Bounds().Dy())
	}
	if dir, err := b.cfg.AssetsDirPath(); err == nil {
		st.AssetsDir = dir
	}
	if _, ok, err := session.LoadOptional(); err == nil {
		st.HasSession = ok
	}
	if b.hasUser {
		st.LoggedIn = true
		st.Nickname = b.user.Nickname
		st.UserId = int64(b.user.ID)
	}
	if b.eng != nil {
		stats := b.eng.Stats()
		st.LocalTotal = stats.LocalTotal
		st.ServerTotal = stats.ServerTotal
		st.Pending = stats.Pending
		st.SyncedReports = stats.SyncedReports
		st.LastError = stats.LastError
		st.CooldownRemainingMs = stats.CooldownRemainingMs
		st.TotalClickCount = stats.TotalClickCount
		st.TotalClickConsume = stats.TotalClickConsume
		st.AvailableClicks = stats.AvailableClicks
	} else {
		st.LocalTotal = b.lastTotal
		st.ServerTotal = b.lastTotal
		st.TotalClickCount = b.lastTotal
		st.AvailableClicks = b.lastTotal
	}
	st.SyncIntervalSeconds = int64(core.SyncInterval / time.Second)
	st.Live = b.live != nil
	if b.pet != nil {
		st.PetActive = b.pet.State().Active
	}
	if b.resolutionMode == "" {
		st.ResolutionMode = string(pet.ResolutionNative)
	} else {
		st.ResolutionMode = b.resolutionMode.String()
	}
	W, H := frameLayout(b.sprite, b.cfg.ScaleFactor)
	st.SurfaceWidth = int32(W)
	st.SurfaceHeight = int32(H)
	return st
}

func Me() (*UserInfo, error) {
	mu.Lock()
	if !b.inited {
		mu.Unlock()
		return nil, errors.New("mobile: llama a Init primero")
	}
	cfg := b.cfg
	mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, _, user, err := session.LoadClient(ctx, cfg)
	if err != nil {
		return nil, err
	}
	mu.Lock()
	b.user = user
	b.hasUser = true
	b.userAt = time.Now()
	b.reloadLocalSpriteLocked()
	mu.Unlock()
	ui := userInfo(user)
	return &ui, nil
}

// Logout cierra la sesión: detiene el live, borra token.json y limpia en
// memoria usuario/bolsa. Los assets ya extraídos/descargados se conservan.
func Logout() error {
	_ = StopLive()
	if err := config.ClearSession(); err != nil {
		return err
	}
	mu.Lock()
	b.hasUser = false
	b.user = api.User{}
	b.userAt = time.Time{}
	b.invalidateBagLocked()
	b.epoch++
	b.lastTotal = 0
	mu.Unlock()
	return nil
}

// Thumbnail devuelve un PNG pequeño (lado mayor thumb px) del personaje o
// accesorio indicado para la vista previa de la colección. Usa sólo la caché
// local o el BYO-EXE: nunca descarga. Devuelve vacío si no hay imagen.
func Thumbnail(kind string, assetID int64, thumb int32) ([]byte, error) {
	if kind != assetcache.KindCharacter && kind != assetcache.KindAccessory && kind != assetcache.KindEmote {
		return nil, errors.New("mobile: tipo de thumbnail no soportado")
	}
	if thumb <= 0 {
		thumb = 96
	}
	if thumb > 512 {
		thumb = 512
	}
	mu.Lock()
	inited := b.inited
	mu.Unlock()
	if !inited {
		return nil, errors.New("mobile: llama a Init primero")
	}
	store, err := assetStore()
	if err != nil {
		return nil, err
	}
	entry, ok := store.Lookup(kind, strconv.FormatInt(assetID, 10))
	if !ok {
		return nil, nil
	}
	for _, rawURL := range assetcache.EntryURLs(entry) {
		asset, err := store.ResolveLocal(rawURL)
		if err != nil {
			continue
		}
		img, err := decodeImageFile(asset.Path)
		if err != nil {
			continue
		}
		return pet.EncodePNG(fitThumb(img, int(thumb)))
	}
	return nil, nil
}

// assetStore devuelve el Store del puente sin retener mu mientras espera.
func assetStore() (*assetcache.Store, error) {
	mu.Lock()
	if b.store != nil {
		store := b.store
		mu.Unlock()
		return store, nil
	}
	base, err := b.cfg.AssetsDirPath()
	cacheDir := b.cacheDir
	mu.Unlock()
	if err != nil {
		return nil, err
	}
	root, err := assetsCacheRoot(cacheDir)
	if err != nil {
		return nil, err
	}
	return assetcache.Open(assetcache.Config{Root: root, BaseDir: base})
}

// fitThumb reduce la imagen para que su lado mayor sea max px (filtro de caja
// ponderado por alfa, el mismo criterio del compuesto) sin ampliarla.
func fitThumb(src image.Image, max int) *image.NRGBA {
	n := toNRGBA(src)
	w, h := n.Bounds().Dx(), n.Bounds().Dy()
	if w <= max && h <= max {
		return n
	}
	tw, th := w, h
	if w >= h {
		tw = max
		th = int(math.Round(float64(h) * float64(max) / float64(w)))
	} else {
		th = max
		tw = int(math.Round(float64(w) * float64(max) / float64(h)))
	}
	if tw < 1 {
		tw = 1
	}
	if th < 1 {
		th = 1
	}
	dst := image.NewNRGBA(image.Rect(0, 0, tw, th))
	sx := w / tw
	sy := h / th
	if sx < 1 {
		sx = 1
	}
	if sy < 1 {
		sy = 1
	}
	for y := 0; y < th; y++ {
		for x := 0; x < tw; x++ {
			var rSum, gSum, bSum, aSum, n2 int
			for by := 0; by < sy; by++ {
				yy := y*sy + by
				if yy >= h {
					break
				}
				for bx := 0; bx < sx; bx++ {
					xx := x*sx + bx
					if xx >= w {
						break
					}
					i := yy*n.Stride + xx*4
					a := int(n.Pix[i+3])
					rSum += int(n.Pix[i]) * a
					gSum += int(n.Pix[i+1]) * a
					bSum += int(n.Pix[i+2]) * a
					aSum += a
					n2++
				}
			}
			if n2 == 0 || aSum == 0 {
				continue
			}
			di := y*dst.Stride + x*4
			dst.Pix[di] = uint8((rSum + aSum/2) / aSum)
			dst.Pix[di+1] = uint8((gSum + aSum/2) / aSum)
			dst.Pix[di+2] = uint8((bSum + aSum/2) / aSum)
			dst.Pix[di+3] = uint8((aSum + n2/2) / n2)
		}
	}
	return dst
}

func decodeImageFile(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	return img, err
}

// ChestPopupPng compone el popup de cofre del nivel indicado (1..4) a size px
// sin premio: base del BYO-EXE o versión simplificada con la paleta original.
func ChestPopupPng(level int32, size int32) ([]byte, error) {
	return ChestRewardPopupPng(level, 0, "", size)
}

// ChestRewardPopupPng compone el popup de recompensa como la app original:
// base del nivel + capa de premio con máscara + icono del tipo + efecto
// (estrellas/cintas/rayos) cuando esos PNG están en el BYO-EXE. prize es el
// asset_id del premio (0 = sin imagen) y assetType decide el icono.
func ChestRewardPopupPng(level int32, prize int64, assetType string, size int32) ([]byte, error) {
	mu.Lock()
	inited := b.inited
	mu.Unlock()
	if !inited {
		return nil, nil
	}
	lvl := int(level)
	if lvl < 1 || lvl > 4 {
		lvl = 1
	}
	store, err := assetStore()
	if err != nil {
		return nil, err
	}
	load := func(name string) image.Image {
		if p, ok := store.FindBaseAsset("assets/" + name + ".png"); ok {
			if img, err := decodeImageFile(p); err == nil {
				return img
			}
		}
		return nil
	}
	var base, mask, mask2, stars, ribbons, ray image.Image
	for _, n := range chestBaseNames(lvl) {
		if base = load(n); base != nil {
			break
		}
	}
	mask = load("chest-base-mask")
	mask2 = load("chest-base-mask2")
	if lvl >= 2 {
		stars = load(chestColorName(lvl) + "-star")
		ribbons = load("ribbons-" + chestColorName(lvl))
	}
	if lvl >= 3 {
		ray = load(chestColorName(lvl) + "-ray")
	}
	var prizeImg image.Image
	if prize > 0 {
		if kind := chestPrizeKind(assetType); kind != "" {
			if png, err := Thumbnail(kind, prize, size); err == nil && len(png) > 0 {
				prizeImg, _ = decodeImageBytes(png)
			}
		}
	}
	popup := ComposeChestReward(ComposeChestSpec{
		Size:      int(size),
		Level:     lvl,
		Base:      base,
		Mask:      mask,
		Mask2:     mask2,
		Prize:     prizeImg,
		Stars:     stars,
		Ribbons:   ribbons,
		Ray:       ray,
		AssetType: assetType,
	})
	return pet.EncodePNG(popup)
}

// BubblePng devuelve el PNG bubble.png del BYO-EXE (196×99) para la burbuja
// local de emote. Si el asset no está extraído devuelve nil: Android dibuja un
// óvalo de respaldo.
func BubblePng() ([]byte, error) {
	mu.Lock()
	inited := b.inited
	mu.Unlock()
	if !inited {
		return nil, nil
	}
	store, err := assetStore()
	if err != nil {
		return nil, err
	}
	for _, rel := range []string{"assets/bubble.png", "bubble.png"} {
		if p, ok := store.FindBaseAsset(rel); ok {
			raw, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			return raw, nil
		}
	}
	return nil, nil
}

// chestBaseNames da los nombres lógicos de la base según el nivel, con los
// respaldos disponibles (green falta en el .exe truncado; green2 es su par).
func chestBaseNames(level int) []string {
	switch level {
	case 2:
		return []string{"chest-base-blue"}
	case 3:
		return []string{"chest-base-purple"}
	case 4:
		return []string{"chest-base-gold"}
	default:
		return []string{"chest-base-green", "chest-base-green2"}
	}
}

func chestColorName(level int) string {
	switch level {
	case 2:
		return "blue"
	case 3:
		return "purple"
	case 4:
		return "gold"
	default:
		return "green"
	}
}

// chestPrizeKind mapea el tipo de premio al tipo de catálogo del thumbnail.
func chestPrizeKind(assetType string) string {
	switch assetType {
	case "character_skin", "character_skin_atlas":
		return assetcache.KindCharacter
	case "accessory", "accessory_atlas":
		return assetcache.KindAccessory
	case "emote", "emote_atlas":
		return assetcache.KindEmote
	}
	return ""
}

// FitThumbnail reduce un PNG al lado mayor max px (para vistas previas).
func FitThumbnail(png []byte, max int32) ([]byte, error) {
	img, err := decodeImageBytes(png)
	if err != nil {
		return nil, err
	}
	if max <= 0 {
		max = 96
	}
	return pet.EncodePNG(fitThumb(img, int(max)))
}

// decodeImageBytes decodifica un PNG/JPEG en memoria.
func decodeImageBytes(raw []byte) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(raw))
	return img, err
}

func ExtractExe(exePath string, skipFonts bool) (*ExtractResult, error) {
	mu.Lock()
	if !b.inited {
		mu.Unlock()
		return nil, errors.New("mobile: llama a Init primero")
	}
	cfg := b.cfg
	mu.Unlock()

	assetsDir, err := cfg.AssetsDirPath()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	// Con skip-fonts se omite el .woff2 pesado, pero la fuente ligera ES/EN se
	// genera al vuelo desde el stream: la UI necesita app-font.ttf siempre.
	res, err := (&extractor.Extractor{SkipFonts: skipFonts, LatinFont: skipFonts}).
		Extract(ctx, exePath, assetsDir)
	if err != nil {
		return nil, err
	}
	assetcache.InvalidateBaseIndex()
	var warnings []string
	if res.Verification.Warning != "" {
		warnings = append(warnings, res.Verification.Warning)
	}
	warnings = append(warnings, res.Warnings...)
	mu.Lock()
	b.reloadLocalSpriteLocked()
	b.dropAssetsStoreLocked()
	mu.Unlock()
	return &ExtractResult{
		Sha256:             res.Verification.SHA256,
		MatchesRecommended: res.Verification.MatchesRecommended,
		Container:          string(res.Verification.Container),
		Version:            res.Verification.Version,
		Warning:            strings.Join(warnings, "; "),
		Assets:             int32(res.Assets),
		TotalBytes:         res.TotalBytes,
		SkippedFonts:       int32(res.SkippedFonts),
		SkippedBytes:       res.SkippedBytes,
		ManifestPath:       res.ManifestPath,
	}, nil
}

func SyncActiveAssets() (*AssetResult, error) {
	mu.Lock()
	if !b.inited {
		mu.Unlock()
		return nil, errors.New("mobile: llama a Init primero")
	}
	cfg := b.cfg
	cacheDir := b.cacheDir
	mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_, client, user, err := session.LoadClient(ctx, cfg)
	if err != nil {
		return nil, err
	}
	base, err := cfg.AssetsDirPath()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return nil, err
	}
	root, err := assetsCacheRoot(cacheDir)
	if err != nil {
		return nil, err
	}
	store, err := assetcache.Open(assetcache.Config{Root: root, BaseDir: base})
	if err != nil {
		return nil, err
	}
	status, err := store.SyncCatalog(ctx, client)
	if err != nil {
		return nil, err
	}

	type target struct {
		kind string
		id   string
	}
	var targets []target
	charIds := extractAssetIDs(user.Character)
	for _, id := range charIds {
		targets = append(targets, target{assetcache.KindCharacter, id})
	}
	for _, id := range extractAssetIDs(user.Accessory) {
		targets = append(targets, target{assetcache.KindAccessory, id})
	}
	for _, id := range extractAssetIDs(user.Emote) {
		targets = append(targets, target{assetcache.KindEmote, id})
	}

	var (
		seen        = map[string]bool{}
		assetsSeen  int
		remoteCount int
		remoteBytes int64
		cacheCount  int
		baseCount   int
		totalBytes  int64
		charAssets  int
		accAssets   int
		emoteAssets int
	)
	for _, t := range targets {
		entry, found := store.Lookup(t.kind, t.id)
		if !found {
			continue
		}
		for _, rawURL := range assetcache.EntryURLs(entry) {
			if seen[rawURL] {
				continue
			}
			seen[rawURL] = true
			asset, err := store.Resolve(ctx, rawURL)
			if err != nil {
				return nil, err
			}
			assetsSeen++
			totalBytes += asset.Bytes
			switch asset.Source {
			case "remote":
				remoteCount++
				remoteBytes += asset.Bytes
			case "cache":
				cacheCount++
			case "base":
				baseCount++
			}
			switch t.kind {
			case assetcache.KindCharacter:
				charAssets++
			case assetcache.KindAccessory:
				accAssets++
			case assetcache.KindEmote:
				emoteAssets++
			}
		}
	}

	mu.Lock()
	b.user = user
	b.hasUser = true
	b.userAt = time.Now()
	b.reloadLocalSpriteLocked()
	mu.Unlock()

	charID := ""
	if len(charIds) > 0 {
		charID = charIds[0]
	}
	return &AssetResult{
		Downloaded:      int32(remoteCount),
		RemoteBytes:     remoteBytes,
		Cached:          int32(cacheCount),
		Base:            int32(baseCount),
		Assets:          int32(assetsSeen),
		TotalBytes:      totalBytes,
		CatalogBytes:    status.CatalogBytes,
		CharacterId:     charID,
		CharacterAssets: int32(charAssets),
		AccessoryAssets: int32(accAssets),
		EmoteAssets:     int32(emoteAssets),
	}, nil
}

func StartLive() error {
	mu.Lock()
	if !b.inited {
		mu.Unlock()
		return errors.New("mobile: llama a Init primero")
	}
	if b.live != nil && b.eng != nil {
		mu.Unlock()
		return nil
	}
	cfg := b.cfg
	mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	live, err := session.PrepareLive(ctx, cfg)
	cancel()
	if err != nil {
		return err
	}
	if live == nil {
		return errors.New("mobile: sesión live vacía")
	}
	eng := core.NewEngine(live.Socket, core.DefaultOptions())
	if err := eng.SetServerTotal(live.ServerTotal); err != nil {
		_ = live.Socket.Close()
		return err
	}
	eng.SetClickConsume(int64(live.User.TotalClickConsume))
	if err := eng.Start(); err != nil {
		_ = live.Socket.Close()
		return err
	}
	engCtx, engCancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- eng.Run(engCtx) }()

	mu.Lock()
	if b.live != nil || b.eng != nil {
		mu.Unlock()
		engCancel()
		<-done
		_ = live.Socket.Close()
		return nil
	}
	b.live = live
	b.eng = eng
	b.engCancel = engCancel
	b.engDone = done
	b.hasUser = true
	b.user = live.User
	b.userAt = time.Now()
	b.lastTotal = int64(live.User.TotalClickCount)
	b.reloadLocalSpriteLocked()
	mu.Unlock()
	return nil
}

func StopLive() error {
	mu.Lock()
	if !b.inited {
		mu.Unlock()
		return nil
	}
	eng := b.eng
	cancel := b.engCancel
	done := b.engDone
	live := b.live
	b.eng = nil
	b.engCancel = nil
	b.engDone = nil
	b.live = nil
	mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(8 * time.Second):
		}
	}
	if eng != nil {
		stats := eng.Stats()
		mu.Lock()
		b.lastTotal = stats.LocalTotal
		mu.Unlock()
	}
	if live != nil {
		_ = live.Socket.Close()
	}
	return nil
}

func OnTaps(n int32) error {
	if n <= 0 {
		return errors.New("mobile: n debe ser > 0")
	}
	mu.Lock()
	defer mu.Unlock()
	if !b.inited {
		return errors.New("mobile: llama a Init primero")
	}
	if b.eng == nil {
		return errors.New("mobile: live no iniciado; conecta el overlay tras el login")
	}
	if err := b.eng.AddLocalTaps(int64(n)); err != nil {
		return err
	}
	if b.pet != nil {
		b.pet.TriggerTap(0)
	}
	b.lastFrame = time.Now()
	// El contador sube al instante: Android lo pinta sin esperar a un sondeo.
	emitCounter(b.eng.Stats().LocalTotal)
	return nil
}

// Language devuelve el idioma guardado ("system" si vacío, "es" o "en").
func Language() string {
	mu.Lock()
	defer mu.Unlock()
	if b.cfg.Language == "" {
		return "system"
	}
	return b.cfg.Language
}

// SetLanguage persiste la preferencia de idioma de la UI.
func SetLanguage(lang string) error {
	switch lang {
	case "", "system":
		lang = "system"
	case "es", "en":
	default:
		return errors.New("mobile: idioma no soportado")
	}
	mu.Lock()
	defer mu.Unlock()
	if !b.inited {
		return errors.New("mobile: llama a Init primero")
	}
	if lang == "system" {
		b.cfg.Language = ""
	} else {
		b.cfg.Language = lang
	}
	return config.Save(b.cfg)
}

// FrameDelayMs devuelve el retardo entre ticks del overlay según MaxFPS
// (0 = automático 30 FPS). Sólo cambia la tasa de dibujo: la animación se
// integra con el tiempo real transcurrido, así que no altera sus tiempos.
func FrameDelayMs() int64 {
	mu.Lock()
	fps := b.cfg.MaxFPS
	mu.Unlock()
	if fps <= 0 {
		fps = 30
	}
	return int64(1000 / fps)
}

// GPURenderEnabled indica si Android debe usar render por GPU (experimental).
func GpuRenderEnabled() bool {
	mu.Lock()
	defer mu.Unlock()
	return b.cfg.GPURender
}

// SetRenderPrefs guarda el límite de FPS (0 automático, 30 o 60) y si se usa
// render GPU en Android (experimental). El overlay lo aplica al instante.
func SetRenderPrefs(maxFPS int, gpu bool) error {
	switch maxFPS {
	case 0, 30, 60:
	default:
		return errors.New("mobile: maxFPS debe ser 0, 30 o 60")
	}
	mu.Lock()
	defer mu.Unlock()
	if !b.inited {
		return errors.New("mobile: llama a Init primero")
	}
	b.cfg.MaxFPS = maxFPS
	b.cfg.GPURender = gpu
	return config.Save(b.cfg)
}

// SetBadgeVisible muestra u oculta el contador del badge del pet.
func SetBadgeVisible(visible bool) error {
	mu.Lock()
	defer mu.Unlock()
	if !b.inited {
		return errors.New("mobile: llama a Init primero")
	}
	b.cfg.HideBadge = !visible
	return config.Save(b.cfg)
}

// BadgeVisible indica si el contador del badge está activo (por defecto sí).
func BadgeVisible() bool {
	mu.Lock()
	defer mu.Unlock()
	return !b.cfg.HideBadge
}

func SetScaleFactor(sf float64) error {
	mu.Lock()
	defer mu.Unlock()
	if !b.inited {
		return errors.New("mobile: llama a Init primero")
	}
	if math.IsNaN(sf) || math.IsInf(sf, 0) {
		return errors.New("mobile: escala inválida")
	}
	sf = pet.ClampScaleFactor(sf)
	b.cfg.ScaleFactor = sf
	if b.pet != nil {
		b.pet.SetScaleFactor(sf)
	}
	return config.Save(b.cfg)
}

// FontPath devuelve la ruta de la fuente latina generada (app-font.ttf) en el
// directorio de datos, o "" si no existe todavía. Nunca falla por ausencia:
// Android debe usar la fuente del sistema en ese caso.
func FontPath() string {
	mu.Lock()
	inited, cfg := b.inited, b.cfg
	mu.Unlock()
	if !inited {
		return ""
	}
	dir, err := cfg.AssetsDirPath()
	if err != nil {
		return ""
	}
	path := filepath.Join(dir, "fonts", "app-font.ttf")
	if st, err := os.Stat(path); err != nil || st.IsDir() || st.Size() == 0 {
		return ""
	}
	return path
}

func RenderPet() (*Frame, error) {
	mu.Lock()
	defer mu.Unlock()
	if !b.inited {
		return nil, errors.New("mobile: llama a Init primero")
	}
	now := time.Now()
	dt := now.Sub(b.lastFrame)
	if dt < 0 {
		dt = 0
	}
	if dt > 24*time.Hour {
		dt = 24 * time.Hour
	}
	b.lastFrame = now
	var st pet.State
	if b.pet != nil {
		st = b.pet.Step(dt)
	}
	var (
		total  int64
		status = badgeSynced
	)
	if b.eng != nil {
		stats := b.eng.Stats()
		total = stats.LocalTotal
		if stats.LastError != "" {
			status = badgeError
		} else if stats.Pending > 0 {
			status = badgePending
		}
	} else {
		total = b.lastTotal
	}
	if b.sprite == nil {
		return nil, errors.New("mobile: sprite no inicializado")
	}
	// Con assets reales en catálogo, RenderPet muestra el frame compuesto por
	// capas/acciones (cuerpo+cabeza+accesorio) deformado como conjunto; así el
	// sprite deja de quedar fijo en una sola PNG. El fallback mantiene la
	// compatibilidad con el sprite procedural/recortado.
	if b.compositeCache != nil && b.hasUser {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		comp, meta, err := b.compositeForStateLocked(ctx, st)
		cancel()
		if err == nil && meta.real {
			f := renderPetFrame(comp, b.cfg.ScaleFactor, st, total, status)
			return &f, nil
		}
	}
	f := renderPetFrame(b.sprite, b.cfg.ScaleFactor, st, total, status)
	return &f, nil
}

// assetsStoreLocked devuelve el Store de assets reutilizando el catálogo ya
// parseado; sólo lo recrea si cambian los directorios de datos/caché.
func (b *bridge) assetsStoreLocked() (*assetcache.Store, error) {
	if b.store != nil {
		return b.store, nil
	}
	base, err := b.cfg.AssetsDirPath()
	if err != nil {
		return nil, err
	}
	root, err := assetsCacheRoot(b.cacheDir)
	if err != nil {
		return nil, err
	}
	store, err := assetcache.Open(assetcache.Config{Root: root, BaseDir: base})
	if err != nil {
		return nil, err
	}
	b.store = store
	return store, nil
}

// dropAssetsStoreLocked descarta el Store en memoria (tras cambiar el catálogo).
func (b *bridge) dropAssetsStoreLocked() {
	b.store = nil
	b.compositeCache.Clear()
	b.layerCache.Clear()
	b.pngCache = make(map[string][]byte)
	b.pngOrder = nil
	b.loadoutKeyPrefix = ""
	b.loadoutKeys = nil
	b.bumpLoadoutLocked()
}

// bumpLoadoutLocked sube la versión del loadout (personaje/accesorio/resolución/
// assets) y avisa a Android para que recargue sus bitmaps. Debe llamarse con mu
// retenido: sólo encola el evento, nunca invoca Kotlin.
func (b *bridge) bumpLoadoutLocked() {
	b.loadoutVersion++
	emitLoadout(b.loadoutVersion)
}

func (b *bridge) reloadLocalSpriteLocked() {
	img, full, src, err := b.loadLocalSpriteLocked()
	if err != nil {
		b.sprite = proceduralSprite()
		b.spriteFull = b.sprite
		b.spriteSrc = "procedural"
		b.bumpLoadoutLocked()
		return
	}
	b.sprite = img
	b.spriteFull = full
	b.spriteSrc = src
	b.bumpLoadoutLocked()
}

func (b *bridge) loadLocalSpriteLocked() (*image.NRGBA, *image.NRGBA, string, error) {
	store, err := b.assetsStoreLocked()
	if err != nil {
		return nil, nil, "", err
	}
	var (
		asset assetcache.Asset
		found bool
	)
	if b.hasUser {
		for _, id := range extractAssetIDs(b.user.Character) {
			entry, ok := store.Lookup(assetcache.KindCharacter, id)
			if !ok {
				continue
			}
			for _, rawURL := range assetcache.EntryURLs(entry) {
				if a, err := store.ResolveLocal(rawURL); err == nil {
					asset = a
					found = true
					break
				}
			}
			if found {
				break
			}
		}
	}
	if !found {
		if _, a, _, ok := store.LocalCharacter(); ok {
			asset = a
			found = true
		}
	}
	if !found {
		return nil, nil, "", errors.New("no hay PNG de personaje en caché local")
	}
	return decodeSpriteAsset(asset)
}

func decodeSpriteAsset(asset assetcache.Asset) (*image.NRGBA, *image.NRGBA, string, error) {
	f, err := os.Open(asset.Path)
	if err != nil {
		return nil, nil, "", err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, nil, "", fmt.Errorf("PNG %s: %w", asset.RelPath, err)
	}
	nrgba := toNRGBA(img)
	cropped := cropNRGBA(nrgba, maxInt(4, minInt(nrgba.Bounds().Dx(), nrgba.Bounds().Dy())/80))
	return cropped, nrgba, fmt.Sprintf("%s %s", asset.Source, filepath.Base(asset.RelPath)), nil
}

func toNRGBA(src image.Image) *image.NRGBA {
	if n, ok := src.(*image.NRGBA); ok {
		return n
	}
	bd := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, bd.Dx(), bd.Dy()))
	draw.Draw(dst, dst.Bounds(), src, bd.Min, draw.Src)
	return dst
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func userInfo(u api.User) UserInfo {
	charID := firstAssetID(u.Character)
	accID := firstAssetID(u.Accessory)
	emoteID := firstAssetID(u.Emote)
	return UserInfo{
		UserId:      int64(u.ID),
		Cuid:        u.CUID,
		Nickname:    u.Nickname,
		Total:       int64(u.TotalClickCount),
		CharacterId: charID,
		AccessoryId: accID,
		EmoteId:     emoteID,
	}
}

func extractAssetIDs(raw json.RawMessage) []string {
	var v any
	if len(strings.TrimSpace(string(raw))) == 0 || json.Unmarshal(raw, &v) != nil {
		return nil
	}
	var out []string
	seen := make(map[string]bool)
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case float64:
			if t > 0 {
				id := strconv.FormatInt(int64(t), 10)
				if !seen[id] {
					seen[id] = true
					out = append(out, id)
				}
			}
		case string:
			id := strings.TrimSpace(t)
			if id != "" && !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		case map[string]any:
			for _, k := range []string{"id", "character_id", "accessory_id", "emote_id", "asset_id"} {
				if val, ok := t[k]; ok {
					walk(val)
					return
				}
			}
		case []any:
			for _, item := range t {
				walk(item)
			}
		}
	}
	walk(v)
	return out
}

func firstAssetID(raw json.RawMessage) string {
	ids := extractAssetIDs(raw)
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

func loginPendingPath(cfg config.Config) (string, error) {
	dir, err := cfg.DataDirPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, webLoginPendingFile), nil
}

func saveLoginPending(cfg config.Config, state string) error {
	path, err := loginPendingPath(cfg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(webLoginPending{
		State:      state,
		ExpireAtMs: time.Now().Add(webLoginPendingTTL).UnixMilli(),
	})
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func loadLoginPending(cfg config.Config) (webLoginPending, error) {
	path, err := loginPendingPath(cfg)
	if err != nil {
		return webLoginPending{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return webLoginPending{}, errors.New("login web: no hay state pendiente; inicia el login primero")
		}
		return webLoginPending{}, err
	}
	var p webLoginPending
	if err := json.Unmarshal(data, &p); err != nil {
		return webLoginPending{}, errors.New("login web: state pendiente corrupto")
	}
	if strings.TrimSpace(p.State) == "" {
		return webLoginPending{}, errors.New("login web: state pendiente vacío")
	}
	if p.ExpireAtMs <= 0 || time.Now().UnixMilli() > p.ExpireAtMs {
		return webLoginPending{}, errors.New("login web: state pendiente expirado; inicia el login de nuevo")
	}
	return p, nil
}

func clearLoginPending(cfg config.Config) error {
	path, err := loginPendingPath(cfg)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
