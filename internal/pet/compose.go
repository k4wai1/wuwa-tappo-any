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
// orden de z-index estable (head < body < accessory para z=2; accessory z=3).
// En el DOM original la cara va antes que el cuerpo con el mismo z-index, así
// que el cuerpo (brazos) queda por encima de la cabeza.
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
	case "head":
		return 0
	case "body":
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
	// Box filter por eje: cuando la capa es mayor que el lienzo (o se compone a
	// mitad) se promedia el bloque fuente en vez de tomar un solo píxel, para
	// no perder detalle ni producir aliasing duro.
	fx, fy := float64(sw)/float64(W), float64(sh)/float64(H)
	stepX, stepY := 1, 1
	if fx > 1.5 {
		stepX = int(math.Round(fx))
	}
	if fy > 1.5 {
		stepY = int(math.Round(fy))
	}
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
			r, g, bl, sa := sampleAverage(src, sx, sy, stepX, stepY)
			if sa == 0 {
				continue
			}
			di := y*dst.Stride + x*4
			blendNRGBA(dst.Pix[di:di+4], r, g, bl, sa)
		}
	}
}

// sampleAverage promedia un bloque stepX×stepY (ponderado por alfa) para
// reducir con un filtro de caja en lugar de nearest-neighbor.
func sampleAverage(src *image.NRGBA, sx, sy, stepX, stepY int) (uint8, uint8, uint8, uint8) {
	sb := src.Bounds()
	if stepX <= 1 && stepY <= 1 {
		si := sy*src.Stride + sx*4
		return src.Pix[si], src.Pix[si+1], src.Pix[si+2], src.Pix[si+3]
	}
	var rSum, gSum, bSum, aSum int
	var n int
	for by := 0; by < stepY; by++ {
		yy := sy + by
		if yy >= sb.Max.Y {
			break
		}
		for bx := 0; bx < stepX; bx++ {
			xx := sx + bx
			if xx >= sb.Max.X {
				break
			}
			si := yy*src.Stride + xx*4
			a := int(src.Pix[si+3])
			rSum += int(src.Pix[si]) * a
			gSum += int(src.Pix[si+1]) * a
			bSum += int(src.Pix[si+2]) * a
			aSum += a
			n++
		}
	}
	if n == 0 || aSum == 0 {
		return 0, 0, 0, 0
	}
	return uint8((rSum + aSum/2) / aSum), uint8((gSum + aSum/2) / aSum), uint8((bSum + aSum/2) / aSum), uint8((aSum + n/2) / n)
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
	if a == 0 {
		return
	}
	if a == 255 {
		dst[0], dst[1], dst[2], dst[3] = r, g, b, 255
		return
	}
	da := uint32(dst[3])
	if da == 0 {
		dst[0], dst[1], dst[2], dst[3] = r, g, b, a
		return
	}
	sa := uint32(a)
	dstA := da * (255 - sa) / 255
	outA := sa + dstA
	if outA == 0 {
		return
	}
	dst[0] = uint8((uint32(r)*sa + uint32(dst[0])*dstA) / outA)
	dst[1] = uint8((uint32(g)*sa + uint32(dst[1])*dstA) / outA)
	dst[2] = uint8((uint32(b)*sa + uint32(dst[2])*dstA) / outA)
	dst[3] = uint8(outA)
}

// EncodePNG serializa un bitmap compuesto a PNG.
func EncodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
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
