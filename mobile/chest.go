package mobile

import (
	"image"
	"image/color"
	"math"
	"strings"
)

// Sub-overlay de cofre de la app original (docs/assets-audit.md §9.7.2–9.7.3
// y docs/skins-accessories-rarity-1.0.6.md §5.3): popup 260×260 escalado a
// 0.9 junto a la pet, con efecto (estrellas/cintas/rayos), base del nivel,
// premio recortado por máscara e icono del tipo. Los PNG de Kuro no van en el
// repo: se leen del BYO-EXE y, si faltan, se usa un fallback con la paleta
// original.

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

// ChestRewardLabelKey elige la etiqueta de novedad de la tarjeta de recompensa.
// Un duplicado tiene prioridad sobre el tipo. Devuelve una clave estable que
// Android traduce a strings.xml (nunca texto visible desde Go).
func ChestRewardLabelKey(assetType string, isDuplicate bool) string {
	if isDuplicate {
		return "duplicate"
	}
	switch strings.ToLower(strings.TrimSpace(assetType)) {
	case "character_skin", "character_skin_atlas":
		return "new_character"
	case "accessory", "accessory_atlas":
		return "new_accessory"
	case "emote", "emote_atlas":
		return "new_emote"
	default:
		return "new"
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

// chestPalette es el color representativo de cada nivel
// (verde/azul/morado/dorado), usado en el fallback sin assets.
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

// ComposeChestSpec reúne las piezas ya cargadas del popup de recompensa.
type ComposeChestSpec struct {
	Size      int
	Level     int
	Base      image.Image
	Mask      image.Image
	Mask2     image.Image
	Prize     image.Image
	Stars     image.Image
	Ribbons   image.Image
	Ray       image.Image
	AssetType string
}

// ComposeChestReward dibuja el popup completo sobre un lienzo cuadrado.
// Geometría (fracciones del popup de 260 px del CSS original):
//
//	drop-group 14.2857 %/71.4286 %; base y premio 18.4417 %/62.77 %;
//	estrellas 4.1667 %/17.5 %/91.7575 %/68.3333 %; rayos -5 %/110 %.
func ComposeChestReward(spec ComposeChestSpec) *image.NRGBA {
	size := spec.Size
	if size <= 0 {
		size = ChestPopupSize
	}
	level := spec.Level
	if level < 1 || level > 4 {
		level = 1
	}
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	if spec.Base == nil {
		drawChestFallback(dst, level)
		return dst
	}
	at := func(pct float64) int { return int(math.Round(float64(size) * pct / 100)) }
	box := func(pct float64) int { return at(pct) }

	// Rayos por debajo de la base (z-index del DOM), girando no hace falta en
	// una imagen estática.
	if spec.Ray != nil {
		x := -at(5)
		drawScaled(dst, spec.Ray, x, x, at(110), at(110))
	}
	// Estrellas detrás de la base.
	if spec.Stars != nil {
		drawScaled(dst, spec.Stars, at(4.1667), at(17.5), box(91.7575), box(68.3333))
	}
	// Base del nivel.
	bx, by, bw, bh := at(18.4417), at(19.7917), box(62.77), box(62.77)
	drawScaled(dst, spec.Base, bx, by, bw, bh)
	// Cintas sobre la base.
	if spec.Ribbons != nil {
		drawScaled(dst, spec.Ribbons, bx, at(23.3333), box(107.8308), box(56.425))
	}
	// Premio recortado por la máscara de la base.
	if spec.Prize != nil && spec.Mask != nil {
		drawMasked(dst, spec.Prize, spec.Mask, bx, by, bw, bh)
	}
	// Icono del tipo con la segunda máscara.
	if spec.Mask2 != nil && spec.AssetType != "" {
		drawMasked(dst, iconForType(spec.AssetType), spec.Mask2, bx, by, bw, bh)
	}
	return dst
}

// iconForType devuelve un cuadrado con el color de icono de la app original
// (#fef6dd) como marca del tipo de premio.
func iconForType(assetType string) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 28, 28))
	c := color.NRGBA{R: 0xfe, G: 0xf6, B: 0xdd, A: 255}
	for y := 4; y < 24; y++ {
		for x := 4; x < 24; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	switch assetType {
	case "character_skin", "character_skin_atlas":
		for y := 8; y < 20; y++ {
			img.SetNRGBA(y, y, color.NRGBA{A: 255})
		}
	case "accessory", "accessory_atlas":
		for y := 8; y < 20; y++ {
			for x := 8; x < 20; x++ {
				if (x-14)*(x-14)+(y-14)*(y-14) <= 36 {
					img.SetNRGBA(x, y, color.NRGBA{A: 255})
				}
			}
		}
	case "emote", "emote_atlas":
		for x := 8; x < 20; x++ {
			img.SetNRGBA(x, 12, color.NRGBA{A: 255})
			img.SetNRGBA(x, 16, color.NRGBA{A: 255})
		}
	}
	return img
}

// drawMasked pinta src escalado al rectángulo destino sólo donde la máscara es
// opaca (equivalente a mask-image del CSS original).
func drawMasked(dst *image.NRGBA, src, mask image.Image, x0, y0, w, h int) {
	m := toNRGBA(mask)
	mb := m.Bounds()
	if mb.Dx() <= 0 || mb.Dy() <= 0 {
		return
	}
	s := toNRGBA(src)
	sb := s.Bounds()
	W, H := dst.Bounds().Dx(), dst.Bounds().Dy()
	for y := 0; y < h; y++ {
		dy := y0 + y
		if dy < 0 || dy >= H {
			continue
		}
		my := mb.Min.Y + y*mb.Dy()/h
		sy := sb.Min.Y + y*sb.Dy()/h
		for x := 0; x < w; x++ {
			dx := x0 + x
			if dx < 0 || dx >= W {
				continue
			}
			mx := mb.Min.X + x*mb.Dx()/w
			ma := m.Pix[my*m.Stride+mx*4+3]
			if ma == 0 {
				continue
			}
			si := sy*s.Stride + (sb.Min.X+x*sb.Dx()/w)*4
			sa := int(s.Pix[si+3]) * int(ma) / 255
			if sa == 0 {
				continue
			}
			di := dy*dst.Stride + dx*4
			blendPixel(dst.Pix[di:di+4], s.Pix[si], s.Pix[si+1], s.Pix[si+2], uint8(sa))
		}
	}
}

// drawChestFallback dibuja un cofre estilizado con la paleta cuando no hay
// assets del bundle: cuerpo redondeado, tapa y brillo del nivel.
func drawChestFallback(dst *image.NRGBA, level int) {
	size := dst.Bounds().Dx()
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
	// Tapa del cofre: banda oscura en la mitad superior.
	top := pad + (size-2*pad)/3
	for y := pad; y < top; y++ {
		for x := pad; x < size-pad; x++ {
			if !insideRounded(x-pad, y-pad, size-2*pad, size-2*pad, r) {
				continue
			}
			di := y*dst.Stride + x*4
			dst.Pix[di] = uint8(int(dst.Pix[di]) * 3 / 4)
			dst.Pix[di+1] = uint8(int(dst.Pix[di+1]) * 3 / 4)
			dst.Pix[di+2] = uint8(int(dst.Pix[di+2]) * 3 / 4)
		}
	}
	// Cerradura dorada.
	cx, cy := size/2, top+(size-2*pad)/4
	for y := cy - size/20; y < cy+size/20; y++ {
		for x := cx - size/24; x < cx+size/24; x++ {
			if x < 0 || y < 0 || x >= size || y >= size {
				continue
			}
			di := y*dst.Stride + x*4
			dst.Pix[di], dst.Pix[di+1], dst.Pix[di+2], dst.Pix[di+3] = 255, 220, 120, 255
		}
	}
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
