package mobile

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/png"
	"os"
	"strings"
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
		pngBytes, pix, err := b.compositeBytesLocked(meta.key, img)
		if err != nil {
			return nil, err
		}
		f.Pix = pix
		f.Png = pngBytes
	}
	return f, nil
}

func (b *bridge) compositeBytesLocked(key string, img *image.NRGBA) ([]byte, []byte, error) {
	if b.compositePNGKey != key || b.compositePNGBytes == nil {
		pngBytes, err := pet.EncodePNG(img)
		if err != nil {
			return nil, nil, err
		}
		b.compositePNGKey = key
		b.compositePNGBytes = pngBytes
	}
	if b.compositePixKey != key || b.compositePixBytes == nil {
		pix := pet.PremultipliedRGBA(img)
		b.compositePixKey = key
		b.compositePixBytes = pix
	}
	return b.compositePNGBytes, b.compositePixBytes, nil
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

func (b *bridge) loadComposeLayersLocked(ctx context.Context, st pet.State) (layers []pet.ComposeLayer, baseW, baseH int, parts []string, real bool, err error) {
	if b.hasUser && b.cfg.ScaleFactor >= 0 {
		charID := firstAssetID(b.user.Character)
		if charID != "" {
			base, err := b.cfg.AssetsDirPath()
			if err == nil {
				store, errStore := assetcache.New(assetcache.Config{BaseDir: base})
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
	}
	// Fallback procedural/sprite local sin catálogo de capas.
	if b.sprite == nil {
		return nil, 0, 0, nil, false, errors.New("mobile: sprite no inicializado")
	}
	bw, bh := b.sprite.Bounds().Dx(), b.sprite.Bounds().Dy()
	ls := []pet.ComposeLayer{{Name: "body", Image: b.sprite, Z: 2}}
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
