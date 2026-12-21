package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/png"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/k4wai1/wuwa-tappo-any/internal/assetcache"
	"github.com/k4wai1/wuwa-tappo-any/internal/pet"
)

// CompositeFrame es el frame compuesto actual (RGBA premultiplicado o PNG),
// su clave/revisión lógica y los parámetros de deformación unificada que se
// deben aplicar al conjunto. La deformación nunca se hornea en el bitmap
// compuesto: permite reutilizarlo desde el LRU entre ticks.
type CompositeFrame struct {
	Pix            []byte
	Png            []byte
	Width          int32
	Height         int32
	BaseWidth      int32
	BaseHeight     int32
	FrameKey       string
	Revision       int64
	ResolutionMode string
	BodyAction     int32
	HeadAction     int32
	ScaleFactor    float64
	ScaleX         float64
	ScaleY         float64
	OffsetX        float64
	OffsetY        float64
	Rotation       float64
	Active         bool
	Total          int64
	Status         string
	// Animating indica acción de cuerpo/cabeza != idle (2/3 o 2).
	Animating bool
	// NextBlinkMs es el tiempo hasta el próximo parpadeo programado.
	NextBlinkMs int64
	// BitmapKnown indica que Android ya tiene el Bitmap de FrameKey (no hace
	// falta cruzar Pix/Png por JNI otra vez).
	BitmapKnown bool
}

type compositeMeta struct {
	key    string
	baseW  int
	baseH  int
	real   bool
	layers int
}

// SetResolutionMode selecciona "native" (100 %) o "half" (50 %) del bitmap
// compuesto sin alterar el zoom visual ScaleFactor.
// LoadoutVersion devuelve la versión actual del loadout (personaje, accesorio,
// resolución y assets). Android la usa como clave de su caché de bitmaps.
func LoadoutVersion() int64 {
	mu.Lock()
	defer mu.Unlock()
	return b.loadoutVersion
}

func LoadoutChanged(version int64) {
	emitLoadout(version)
}

func SetResolutionMode(mode string) error {
	m, err := pet.ParseResolutionMode(mode)
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	if !b.inited {
		return errors.New("mobile: llama a Init primero")
	}
	b.resolutionMode = m
	b.bumpLoadoutLocked()
	return nil
}

// GetResolutionMode devuelve "native" o "half".
func GetResolutionMode() string {
	mu.Lock()
	defer mu.Unlock()
	if !b.inited || b.resolutionMode == "" {
		return pet.ResolutionNative.String()
	}
	return b.resolutionMode.String()
}

// RenderComposite avanza dt (como Step) y devuelve el bitmap compuesto actual
// y sus parámetros de transformación. El bitmap compuesto se cachea por frame
// lógico en un LRU y sólo se recompone cuando cambian assets/acciones o el
// ResolutionMode; PNG y premultiplicado también se cachean por clave.
func RenderComposite() (*CompositeFrame, error) {
	return renderComposite(true, -1)
}

// RenderCompositeIfNew es como RenderComposite pero omite Pix/Png cuando la
// revisión no cambió desde sinceRevision, evitando copiar el bitmap a Java en
// cada tick de squash/stretch. La deformación (escala/offset/rotación) sí se
// devuelve siempre actualizada.
func RenderCompositeIfNew(sinceRevision int64) (*CompositeFrame, error) {
	return renderComposite(false, sinceRevision)
}

// MarkBitmapKnown registra que Android ya tiene el Bitmap de frameKey: los
// siguientes frames con la misma clave no vuelven a cruzar píxeles por JNI.
func MarkBitmapKnown(frameKey string) {
	if frameKey == "" {
		return
	}
	bitmapKeysMu.Lock()
	knownBitmapKeys[frameKey] = true
	bitmapKeysMu.Unlock()
}

// ResetBitmapKnown olvida los bitmaps que Android tenía: se llama al crear un
// overlay nuevo, porque el proceso sobrevive pero la caché de Bitmaps no.
func ResetBitmapKnown() {
	bitmapKeysMu.Lock()
	knownBitmapKeys = map[string]bool{}
	bitmapKeysMu.Unlock()
}

// ForgetBitmapKnown marca que Android ya no conserva el Bitmap de frameKey
// (p. ej. al expulsarlo de su LRU), para volver a enviarlo cuando haga falta.
func ForgetBitmapKnown(frameKey string) {
	if frameKey == "" {
		return
	}
	bitmapKeysMu.Lock()
	delete(knownBitmapKeys, frameKey)
	bitmapKeysMu.Unlock()
}

// knownBitmapKeys son las claves cuyo Bitmap ya vive en Android (acotado por
// las claves lógicas posibles: idle/press*/blink por resolución). Tiene su
// propio candado: estas llamadas llegan desde el hilo de UI de Android y no
// deben esperar a un render largo que retiene mu.
var (
	bitmapKeysMu    sync.Mutex
	knownBitmapKeys = map[string]bool{}
)

func renderComposite(alwaysBitmap bool, sinceRevision int64) (*CompositeFrame, error) {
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
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	img, meta, err := b.compositeForStateLocked(ctx, st)
	if err != nil {
		return nil, err
	}
	total, statusName := b.badgeStateLocked()
	sf := b.cfg.ScaleFactor
	if b.pet != nil {
		sf = b.pet.ScaleFactor()
	}
	f := &CompositeFrame{
		Width:          int32(img.Bounds().Dx()),
		Height:         int32(img.Bounds().Dy()),
		BaseWidth:      int32(meta.baseW),
		BaseHeight:     int32(meta.baseH),
		FrameKey:       meta.key,
		Revision:       b.compositeRevision,
		ResolutionMode: b.resolutionMode.String(),
		BodyAction:     int32(st.BodyAction),
		HeadAction:     int32(st.HeadAction),
		ScaleFactor:    sf,
		ScaleX:         st.ScaleX,
		ScaleY:         st.ScaleY,
		OffsetX:        st.OffsetX,
		OffsetY:        st.OffsetY,
		Rotation:       st.Rotation,
		Active:         st.Active,
		Total:          total,
		Status:         statusName,
		Animating:      st.BodyAction != 1 || st.HeadAction != 1,
		NextBlinkMs:    st.NextBlinkInMs,
	}
	if alwaysBitmap || sinceRevision < 0 || f.Revision != sinceRevision {
		bitmapKeysMu.Lock()
		known := knownBitmapKeys[meta.key]
		bitmapKeysMu.Unlock()
		if !alwaysBitmap && known {
			f.BitmapKnown = true
		} else {
			pngBytes, pix, err := b.compositeBytesLocked(meta.key, img)
			if err != nil {
				return nil, err
			}
			f.Pix = pix
			f.Png = pngBytes
		}
	}
	return f, nil
}

func (b *bridge) compositeBytesLocked(key string, img *image.NRGBA) ([]byte, []byte, error) {
	pngBytes, ok := b.pngCache[key]
	if !ok {
		encoded, err := pet.EncodePNG(img)
		if err != nil {
			return nil, nil, err
		}
		b.cachePNGKeyLocked(key, encoded)
		pngBytes = encoded
	}
	if b.compositePixKey != key || b.compositePixBytes == nil {
		pix := pet.PremultipliedRGBA(img)
		b.compositePixKey = key
		b.compositePixBytes = pix
	}
	return pngBytes, b.compositePixBytes, nil
}

// cachePNGKeyLocked guarda el PNG de un frameKey con un tope pequeño (idle,
// press1..3, blink…): el bitmap no cambia entre ticks de la misma acción.
func (b *bridge) cachePNGKeyLocked(key string, pngBytes []byte) {
	const maxPNGEntries = 8
	if b.pngCache == nil {
		b.pngCache = make(map[string][]byte)
	}
	if _, ok := b.pngCache[key]; !ok {
		b.pngOrder = append(b.pngOrder, key)
	}
	b.pngCache[key] = pngBytes
	for len(b.pngOrder) > maxPNGEntries {
		oldest := b.pngOrder[0]
		b.pngOrder = b.pngOrder[1:]
		if oldest != key {
			delete(b.pngCache, oldest)
		}
	}
}

// RenderCompositePNG devuelve sólo el PNG del frame compuesto actual.
func RenderCompositePNG() ([]byte, error) {
	f, err := RenderComposite()
	if err != nil {
		return nil, err
	}
	return f.Png, nil
}

func (b *bridge) badgeStateLocked() (int64, string) {
	total := b.lastTotal
	status := badgeSynced
	if b.eng != nil {
		stats := b.eng.Stats()
		total = stats.LocalTotal
		if stats.LastError != "" {
			status = badgeError
		} else if stats.Pending > 0 {
			status = badgePending
		}
	}
	name := "synced"
	switch status {
	case badgePending:
		name = "pending"
	case badgeError:
		name = "error"
	}
	return total, name
}

// compositeForStateLocked construye/recupera del LRU el bitmap compuesto para
// el estado de acciones dado. Debe llamarse con mu retenido.
func (b *bridge) compositeForStateLocked(ctx context.Context, st pet.State) (*image.NRGBA, compositeMeta, error) {
	mode := b.resolutionMode
	if mode == "" {
		mode = pet.ResolutionNative
	}
	layers, baseW, baseH, parts, real, err := b.loadComposeLayersLocked(ctx, st)
	if err != nil {
		return nil, compositeMeta{}, err
	}
	frameKey := mode.String() + "|" + strings.Join(parts, "|") + "|" + st.FrameKey()
	meta := compositeMeta{key: frameKey, baseW: baseW, baseH: baseH, real: real, layers: len(layers)}
	if b.loadoutKeyPrefix != frameKeyPrefix(mode, parts) {
		b.loadoutKeyPrefix = frameKeyPrefix(mode, parts)
		b.loadoutKeys = nil
	}
	b.noteFrameKeyLocked(frameKey)
	if b.compositeCache != nil {
		if img, ok := b.compositeCache.Get(frameKey); ok {
			if n, ok := img.(*image.NRGBA); ok {
				b.touchCompositeKeyLocked(frameKey)
				return n, meta, nil
			}
		}
	}
	img, err := pet.Compose(pet.ComposeSpec{BaseW: baseW, BaseH: baseH, Mode: mode, Layers: layers})
	if err != nil {
		return nil, compositeMeta{}, err
	}
	if b.compositeCache != nil {
		b.compositeCache.Put(frameKey, img, int64(img.Bounds().Dx()*img.Bounds().Dy()*4))
	}
	b.touchCompositeKeyLocked(frameKey)
	return img, meta, nil
}

func (b *bridge) touchCompositeKeyLocked(key string) {
	if key != b.lastCompositeKey {
		b.lastCompositeKey = key
		b.compositeRevision++
	}
}

// frameKeyPrefix agrupa las claves de un mismo loadout (resolución + capas):
// dentro de él sólo varía la acción de cuerpo/cabeza.
func frameKeyPrefix(mode pet.ResolutionMode, parts []string) string {
	return mode.String() + "|" + strings.Join(parts, "|")
}

// noteFrameKeyLocked registra una clave vista del loadout actual (máx. las 6
// combinaciones body1..3 × head1..2).
func (b *bridge) noteFrameKeyLocked(key string) {
	for _, k := range b.loadoutKeys {
		if k == key {
			return
		}
	}
	if len(b.loadoutKeys) >= 6 {
		return
	}
	b.loadoutKeys = append(b.loadoutKeys, key)
}

// LoadoutFrameKeys devuelve JSON con las claves de frame conocidas del loadout
// actual, para que Android precargue todos sus bitmaps de una vez.
func LoadoutFrameKeys() (string, error) {
	mu.Lock()
	keys := append([]string(nil), b.loadoutKeys...)
	version := b.loadoutVersion
	mu.Unlock()
	raw, err := json.Marshal(map[string]any{"version": version, "keys": keys})
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// FrameBitmapPNG devuelve el PNG compuesto de una clave de frame del loadout
// (precarga de Android). Pix vacío: Android sólo necesita el PNG.
func FrameBitmapPNG(frameKey string) ([]byte, error) {
	mu.Lock()
	defer mu.Unlock()
	if !b.inited {
		return nil, errors.New("mobile: llama a Init primero")
	}
	if b.pngCache != nil {
		if png, ok := b.pngCache[frameKey]; ok {
			return png, nil
		}
	}
	img, ok := b.compositeCacheImage(frameKey)
	if !ok {
		return nil, nil
	}
	encoded, err := pet.EncodePNG(img)
	if err != nil {
		return nil, err
	}
	b.cachePNGKeyLocked(frameKey, encoded)
	return encoded, nil
}

// compositeCacheImage recupera del LRU el compuesto de una clave ya compuesta.
func (b *bridge) compositeCacheImage(key string) (*image.NRGBA, bool) {
	if b.compositeCache == nil {
		return nil, false
	}
	img, ok := b.compositeCache.Get(key)
	if !ok {
		return nil, false
	}
	n, ok := img.(*image.NRGBA)
	return n, ok
}

func (b *bridge) loadComposeLayersLocked(ctx context.Context, st pet.State) (layers []pet.ComposeLayer, baseW, baseH int, parts []string, real bool, err error) {
	if b.hasUser && b.cfg.ScaleFactor >= 0 {
		charID := firstAssetID(b.user.Character)
		if charID != "" {
			store, errStore := b.assetsStoreLocked()
			if errStore == nil {
				if entry, ok := store.Lookup(assetcache.KindCharacter, charID); ok {
					resolved, rerr := store.ResolveCharacterLayers(ctx, charID, st.BodyAction, st.HeadAction)
					if rerr == nil && len(resolved) == 2 {
						var ls []pet.ComposeLayer
						okAll := true
						for _, rl := range resolved {
							img, derr := b.decodeCachedPNGLocked(rl.Asset.Path)
							if derr != nil {
								okAll = false
								break
							}
							name := "body"
							if strings.HasPrefix(rl.Layer, "head") {
								name = "head"
							}
							ls = append(ls, pet.ComposeLayer{Name: name, Image: img, Z: 2})
							parts = append(parts, rl.Layer+":"+rl.URL)
						}
						if okAll && len(ls) == 2 {
							baseW = ls[0].Image.Bounds().Dx()
							baseH = ls[0].Image.Bounds().Dy()
							accID := firstAssetID(b.user.Accessory)
							if accID != "" && accID != "0" {
								if accAsset, _, aerr := store.ResolveAccessory(ctx, accID); aerr == nil {
									if accImg, derr := b.decodeCachedPNGLocked(accAsset.Path); derr == nil {
										ls = append(ls, pet.ComposeLayer{
											Name:    "accessory",
											Image:   accImg,
											Z:       3,
											OffsetX: entry.OffsetX,
											OffsetY: entry.OffsetY,
										})
										parts = append(parts, "acc:"+accID)
									}
								}
							}
							return ls, baseW, baseH, parts, true, nil
						}
					}
				}
			}
		}
	}
	// Fallback procedural/sprite local sin catálogo de capas.
	base := b.spriteFull
	if base == nil {
		base = b.sprite
	}
	if base == nil {
		return nil, 0, 0, nil, false, errors.New("mobile: sprite no inicializado")
	}
	bw, bh := base.Bounds().Dx(), base.Bounds().Dy()
	ls := []pet.ComposeLayer{{Name: "body", Image: base, Z: 2}}
	parts = []string{"fallback", b.spriteSrc}
	return ls, bw, bh, parts, false, nil
}

// decodeCachedPNGLocked decodifica una capa PNG una sola vez y la conserva en
// un LRU de capas (las capas son inmutables): evita releer/decodificar el PNG
// de cuerpo/cabeza/accesorio en cada tick de animación o parpadeo.
func (b *bridge) decodeCachedPNGLocked(path string) (*image.NRGBA, error) {
	if b.layerCache != nil {
		if img, ok := b.layerCache.Get(path); ok {
			if n, ok := img.(*image.NRGBA); ok {
				return n, nil
			}
		}
	}
	img, err := decodeAssetPNG(path)
	if err != nil {
		return nil, err
	}
	if b.layerCache != nil {
		b.layerCache.Put(path, img, int64(img.Bounds().Dx()*img.Bounds().Dy()*4))
	}
	return img, nil
}

func decodeAssetPNG(path string) (*image.NRGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("PNG %s: %w", path, err)
	}
	if n, ok := img.(*image.NRGBA); ok {
		return n, nil
	}
	bd := img.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, bd.Dx(), bd.Dy()))
	draw.Draw(dst, dst.Bounds(), img, bd.Min, draw.Src)
	return dst, nil
}

// syncCooldownMs expone el cooldown restante del motor (0 si no está activo).
func (b *bridge) syncCooldownMsLocked() int64 {
	if b.eng == nil {
		return 0
	}
	rem := b.eng.Stats().CooldownRemainingMs
	if rem < 0 {
		rem = 0
	}
	return rem
}
