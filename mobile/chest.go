package mobile

import (
	"image"
	"image/color"
	"math"
)

// Popup de cofre de la app original (docs/assets-audit.md §9.7.2–9.7.3):
// rareza → nivel 1..4 → PNG base del bundle, 260×260 escalado a 0.9 junto a
// la pet. Los PNG de Kuro no van en el repo: se leen del BYO-EXE y, si no
// están, se dibuja una versión simplificada con la paleta original.

// ChestLevel mapea rarity_type (common/uncommon/rare/epic) a nivel 1..4.
// Desconocido → 1, como chestDropLevel en el bundle.
func ChestLevel(rarity string) int {
	switch normalizeRarity(rarity) {
	case "uncommon":
		return 2
	case "rare":
		return 3
	case "epic":
		return 4
	default:
		return 1
	}
}

func normalizeRarity(r string) string {
	out := make([]byte, 0, len(r))
	for i := 0; i < len(r); i++ {
		c := r[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c == ' ' || c == '-' {
			c = '_'
		}
		out = append(out, c)
	}
	return string(out)
}

// chestBaseName es el nombre lógico del PNG base para cada nivel. green2 es
// el respaldo del nivel 1 porque chest-base-green falta en el .exe truncado.
func chestBaseName(level int) string {
	switch level {
	case 2:
		return "chest-base-blue"
	case 3:
		return "chest-base-purple"
	case 4:
		return "chest-base-gold"
	default:
		return "chest-base-green"
	}
}

// chestPalette es el color representativo de cada nivel (verde/azul/morado/
// dorado), usado en el popup simplificado sin assets.
func chestPalette(level int) color.NRGBA {
	switch level {
	case 2:
		return color.NRGBA{R: 120, G: 190, B: 255, A: 255}
	case 3:
		return color.NRGBA{R: 205, G: 140, B: 255, A: 255}
	case 4:
		return color.NRGBA{R: 255, G: 200, B: 64, A: 255}
	default:
		return color.NRGBA{R: 130, G: 220, B: 140, A: 255}
	}
}

// ChestPopupSize es el tamaño lógico del popup en el DOM (260×260).
const ChestPopupSize = 260

// ComposeChestPopup dibuja el popup de cofre de nivel dado en un lienzo
// cuadrado de size px. base es la imagen del cofre del bundle (puede ser nil).
func ComposeChestPopup(level, size int, base image.Image) *image.NRGBA {
	if size <= 0 {
		size = ChestPopupSize
	}
	if level < 1 || level > 4 {
		level = 1
	}
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	if base != nil {
		// .drop-group: 71.4286 % centrado con el margen de 1/7.
		group := int(math.Round(float64(size) * 5.0 / 7.0))
		margin := (size - group) / 2
		drawScaled(dst, base, margin, margin, group, group)
		return dst
	}
	// Sin assets: cuadrado redondeado con el color del nivel y un brillo.
	fill := chestPalette(level)
	pad := size / 8
	r := size / 6
	for y := pad; y < size-pad; y++ {
		for x := pad; x < size-pad; x++ {
			if !insideRounded(x-pad, y-pad, size-2*pad, size-2*pad, r) {
				continue
			}
			dx := float64(x-size/2) / float64(size/2)
			dy := float64(y-size/2) / float64(size/2)
			shade := 1.0 - 0.35*(dx*dx+dy*dy)
			di := y*dst.Stride + x*4
			dst.Pix[di] = uint8(float64(fill.R) * shade)
			dst.Pix[di+1] = uint8(float64(fill.G) * shade)
			dst.Pix[di+2] = uint8(float64(fill.B) * shade)
			dst.Pix[di+3] = 255
		}
	}
	return dst
}

func insideRounded(x, y, w, h, r int) bool {
	if x < 0 || y < 0 || x >= w || y >= h {
		return false
	}
	cx := x
	if cx > w-1-r {
		cx = w - 1 - r
	}
	if cx < r {
		cx = r
	}
	cy := y
	if cy > h-1-r {
		cy = h - 1 - r
	}
	if cy < r {
		cy = r
	}
	dx, dy := x-cx, y-cy
	return dx*dx+dy*dy <= r*r
}

// drawScaled pinta src escalado (filtro de caja ponderado por alfa) en el
// rectángulo destino.
func drawScaled(dst *image.NRGBA, src image.Image, x0, y0, w, h int) {
	n := toNRGBA(src)
	sb := n.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 || w <= 0 || h <= 0 {
		return
	}
	W, H := dst.Bounds().Dx(), dst.Bounds().Dy()
	for y := 0; y < h; y++ {
		dy := y0 + y
		if dy < 0 || dy >= H {
			continue
		}
		sy := sb.Min.Y + (y*sh)/h
		for x := 0; x < w; x++ {
			dx := x0 + x
			if dx < 0 || dx >= W {
				continue
			}
			sx := sb.Min.X + (x*sw)/w
			si := sy*n.Stride + sx*4
			sa := n.Pix[si+3]
			if sa == 0 {
				continue
			}
			di := dy*dst.Stride + dx*4
			blendPixel(dst.Pix[di:di+4], n.Pix[si], n.Pix[si+1], n.Pix[si+2], sa)
		}
	}
}

// blendPixel es el blend source-over no premultiplicado.
func blendPixel(dst []byte, r, g, b, a uint8) {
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
