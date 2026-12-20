package pet

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"sort"
	"strings"
)

// ResolutionMode controla la resolución del bitmap compuesto, separada del
// Zoom visual continuo (ScaleFactor).
type ResolutionMode string

const (
	// ResolutionNative compone al 100 % del tamaño base (p. ej. 560×560).
	ResolutionNative ResolutionMode = "native"
	// ResolutionHalf compone al 50 % del tamaño base (p. ej. 280×280).
	ResolutionHalf ResolutionMode = "half"
)

// ParseResolutionMode normaliza "native"/"half" (vacío = native).
func ParseResolutionMode(s string) (ResolutionMode, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "native", "full", "100":
		return ResolutionNative, nil
	case "half", "50":
		return ResolutionHalf, nil
	default:
		return "", fmt.Errorf("pet: ResolutionMode inválido %q (usa native o half)", s)
	}
}

// Scale devuelve el factor de píxeles del bitmap compuesto (1 o 0.5).
func (m ResolutionMode) Scale() float64 {
	if m == ResolutionHalf {
		return 0.5
	}
	return 1
}

func (m ResolutionMode) String() string {
	if m == ResolutionHalf {
		return string(ResolutionHalf)
	}
	return string(ResolutionNative)
}

// ComposeLayer es una capa ya decodificada en un lienzo lógico alineado al
// tamaño base del pet. OffsetX/Y están en unidades lógicas de la base.
type ComposeLayer struct {
	Name    string
	Image   image.Image
	Z       int
	OffsetX float64
	OffsetY float64
}

// ComposeSpec describe el bitmap compuesto de un frame lógico.
type ComposeSpec struct {
	BaseW  int
	BaseH  int
	Mode   ResolutionMode
	Layers []ComposeLayer
}

// Compose construye un único bitmap RGBA no premultiplicado alineado al tamaño
// base del pet. Cada capa se escala de forma relativa al lienzo (aunque su
// resolución nativa sea distinta), se desplaza por sus offsets y se pinta en
// orden de z-index estable (body < head < accessory para z=2; accessory z=3).
func Compose(spec ComposeSpec) (*image.NRGBA, error) {
	if spec.BaseW <= 0 || spec.BaseH <= 0 {
		return nil, errors.New("pet: tamaño base inválido")
	}
	mode := spec.Mode
	if mode == "" {
		mode = ResolutionNative
	}
	if mode != ResolutionNative && mode != ResolutionHalf {
		return nil, fmt.Errorf("pet: ResolutionMode inválido %q", mode)
	}
	scale := mode.Scale()
	W := int(math.Round(float64(spec.BaseW) * scale))
	H := int(math.Round(float64(spec.BaseH) * scale))
	if W < 1 {
		W = 1
	}
	if H < 1 {
		H = 1
	}
	dst := image.NewNRGBA(image.Rect(0, 0, W, H))

	layers := make([]ComposeLayer, 0, len(spec.Layers))
	for _, l := range spec.Layers {
		if l.Image == nil {
			continue
		}
		if l.Image.Bounds().Dx() <= 0 || l.Image.Bounds().Dy() <= 0 {
			continue
		}
		layers = append(layers, l)
	}
	sort.SliceStable(layers, func(i, j int) bool {
		if layers[i].Z != layers[j].Z {
			return layers[i].Z < layers[j].Z
		}
		return layerTieRank(layers[i].Name) < layerTieRank(layers[j].Name)
	})

	for _, l := range layers {
		drawComposeLayer(dst, l, scale)
	}
	return dst, nil
}

func layerTieRank(name string) int {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "body":
		return 0
	case "head":
		return 1
	case "accessory":
		return 2
	default:
		return 3
	}
}

func drawComposeLayer(dst *image.NRGBA, l ComposeLayer, modeScale float64) {
	src := toNRGBA(l.Image)
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	W, H := dst.Bounds().Dx(), dst.Bounds().Dy()
	ox := int(math.Round(l.OffsetX * modeScale))
	oy := int(math.Round(l.OffsetY * modeScale))
	for y := 0; y < H; y++ {
		ly := y - oy
		if ly < 0 || ly >= H {
			continue
		}
		sy := sb.Min.Y + (ly*sh)/H
		if sy < sb.Min.Y {
			sy = sb.Min.Y
		} else if sy >= sb.Max.Y {
			sy = sb.Max.Y - 1
		}
		for x := 0; x < W; x++ {
			lx := x - ox
			if lx < 0 || lx >= W {
				continue
			}
			sx := sb.Min.X + (lx*sw)/W
			if sx < sb.Min.X {
				sx = sb.Min.X
			} else if sx >= sb.Max.X {
				sx = sb.Max.X - 1
			}
			si := sy*src.Stride + sx*4
			sa := src.Pix[si+3]
			if sa == 0 {
				continue
			}
			di := y*dst.Stride + x*4
			blendNRGBA(dst.Pix[di:di+4], src.Pix[si], src.Pix[si+1], src.Pix[si+2], sa)
		}
	}
}

func toNRGBA(src image.Image) *image.NRGBA {
	if n, ok := src.(*image.NRGBA); ok {
		return n
	}
	b := src.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, a := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
			i := y*out.Stride + x*4
			out.Pix[i] = uint8(r >> 8)
			out.Pix[i+1] = uint8(g >> 8)
			out.Pix[i+2] = uint8(bl >> 8)
			out.Pix[i+3] = uint8(a >> 8)
		}
	}
	return out
}

func blendNRGBA(dst []byte, r, g, b, a uint8) {
	sa := float64(a) / 255
	da := float64(dst[3]) / 255
	if da == 0 {
		dst[0], dst[1], dst[2], dst[3] = r, g, b, a
		return
	}
	outA := sa + da*(1-sa)
	if outA <= 0 {
		return
	}
	wS := sa / outA
	wD := da * (1 - sa) / outA
	dst[0] = uint8(math.Round(float64(r)*wS + float64(dst[0])*wD))
	dst[1] = uint8(math.Round(float64(g)*wS + float64(dst[1])*wD))
	dst[2] = uint8(math.Round(float64(b)*wS + float64(dst[2])*wD))
	dst[3] = uint8(math.Round(outA * 255))
}

// EncodePNG serializa un bitmap compuesto a PNG.
func EncodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// PremultipliedRGBA devuelve el bitmap como RGBA premultiplicado row-major
// (R*a/255, G*a/255, B*a/255, a), formato esperado por Bitmap/OpenGL.
func PremultipliedRGBA(img *image.NRGBA) []byte {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := make([]byte, w*h*4)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			si := img.PixOffset(x, y)
			a := uint32(img.Pix[si+3])
			di := ((y-b.Min.Y)*w + (x - b.Min.X)) * 4
			out[di] = uint8((uint32(img.Pix[si])*a + 127) / 255)
			out[di+1] = uint8((uint32(img.Pix[si+1])*a + 127) / 255)
			out[di+2] = uint8((uint32(img.Pix[si+2])*a + 127) / 255)
			out[di+3] = uint8(a)
		}
	}
	return out
}

// CacheFrame cachea el bitmap compuesto por clave lógica en la LRU. Si la
// clave ya existe la devuelve sin recomponer.
func (c *Cache) CacheFrame(key string, img *image.NRGBA) (*image.NRGBA, bool) {
	if img == nil {
		return nil, false
	}
	size := int64(img.Bounds().Dx() * img.Bounds().Dy() * 4)
	c.Put(key, img, size)
	return img, true
}
