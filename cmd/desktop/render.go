//go:build linux

// Renderizador software en Go puro para el overlay Wayland. Todo el dibujo se
// escribe directo en el buffer wl_shm ARGB8888 premultiplicado ([B,G,R,A])
// respetando un único ScaleFactor.
package main

import (
	"image"
	"math"
	"strconv"
)

// Glyph 5x7: cada fila usa los 5 bits bajos (bit 4 = columna izquierda).
type glyph [7]uint8

var font5x7 = map[rune]glyph{
	'0': {0b01110, 0b10001, 0b10011, 0b10101, 0b11001, 0b10001, 0b01110},
	'1': {0b00100, 0b01100, 0b00100, 0b00100, 0b00100, 0b00100, 0b01110},
	'2': {0b01110, 0b10001, 0b00001, 0b00010, 0b00100, 0b01000, 0b11111},
	'3': {0b11110, 0b00001, 0b00001, 0b01110, 0b00001, 0b00001, 0b11110},
	'4': {0b00010, 0b00110, 0b01010, 0b10010, 0b11111, 0b00010, 0b00010},
	'5': {0b11111, 0b10000, 0b10000, 0b11110, 0b00001, 0b00001, 0b11110},
	'6': {0b01110, 0b10000, 0b10000, 0b11110, 0b10001, 0b10001, 0b01110},
	'7': {0b11111, 0b00001, 0b00010, 0b00100, 0b01000, 0b01000, 0b01000},
	'8': {0b01110, 0b10001, 0b10001, 0b01110, 0b10001, 0b10001, 0b01110},
	'9': {0b01110, 0b10001, 0b10001, 0b01111, 0b00001, 0b00001, 0b01110},
	'E': {0b11111, 0b10000, 0b10000, 0b11110, 0b10000, 0b10000, 0b11111},
	'R': {0b11110, 0b10001, 0b10001, 0b11110, 0b10100, 0b10010, 0b10001},
	'S': {0b01111, 0b10000, 0b10000, 0b01110, 0b00001, 0b00001, 0b11110},
	'Y': {0b10001, 0b10001, 0b01010, 0b00100, 0b00100, 0b00100, 0b00100},
	'N': {0b10001, 0b11001, 0b10101, 0b10011, 0b10001, 0b10001, 0b10001},
	'C': {0b01110, 0b10001, 0b10000, 0b10000, 0b10000, 0b10001, 0b01110},
	'O': {0b01110, 0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b01110},
	'K': {0b10001, 0b10010, 0b10100, 0b11000, 0b10100, 0b10010, 0b10001},
	'A': {0b01110, 0b10001, 0b10001, 0b11111, 0b10001, 0b10001, 0b10001},
	'T': {0b11111, 0b00100, 0b00100, 0b00100, 0b00100, 0b00100, 0b00100},
	'-': {0b00000, 0b00000, 0b00000, 0b11111, 0b00000, 0b00000, 0b00000},
}

var glyphMissing = glyph{0b11111, 0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b11111}

// bitmapFontPx devuelve el tamaño en píxeles de un "píxel" de la fuente 5x7.
// La fuente base mide 2 px lógicos por celda; con ScaleFactor 0.5 queda 1 px.
func bitmapFontPx(sf float64) int {
	px := int(math.Round(2 * sf))
	if px < 1 {
		px = 1
	}
	return px
}

// textWidthPx mide el ancho en píxeles del texto con la fuente 5x7 al sf dado.
func textWidthPx(s string, sf float64) int {
	px := bitmapFontPx(sf)
	n := len([]rune(s))
	if n == 0 {
		return 0
	}
	return n*6*px - px
}

// canvas escribe sobre el buffer ARGB8888 premultiplicado del wl_shm.
type canvas struct {
	pix    []byte
	w, h   int
	stride int
	sf     float64
}

func newCanvas(pix []byte, w, h, stride int, sf float64) *canvas {
	return &canvas{pix: pix, w: w, h: h, stride: stride, sf: sf}
}

func (c *canvas) clear() {
	for y := 0; y < c.h; y++ {
		row := c.pix[y*c.stride : y*c.stride+c.w*4]
		for i := range row {
			row[i] = 0
		}
	}
}

// blend compone un color RGBA recto sobre el píxel premultiplicado destino.
func (c *canvas) blend(x, y int, r, g, b, a uint8) {
	if a == 0 || x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	i := y*c.stride + x*4
	sa := uint32(a)
	sr := uint32(r) * sa / 255
	sg := uint32(g) * sa / 255
	sb := uint32(b) * sa / 255
	inv := 255 - sa
	dr := uint32(c.pix[i+2])
	dg := uint32(c.pix[i+1])
	db := uint32(c.pix[i+0])
	da := uint32(c.pix[i+3])
	or := sr + dr*inv/255
	og := sg + dg*inv/255
	ob := sb + db*inv/255
	oa := sa + da*inv/255
	if or > 255 {
		or = 255
	}
	if og > 255 {
		og = 255
	}
	if ob > 255 {
		ob = 255
	}
	if oa > 255 {
		oa = 255
	}
	c.pix[i+0] = byte(ob)
	c.pix[i+1] = byte(og)
	c.pix[i+2] = byte(or)
	c.pix[i+3] = byte(oa)
}

func (c *canvas) fillRect(x0, y0, w, h int, r, g, b, a uint8) {
	for y := y0; y < y0+h; y++ {
		for x := x0; x < x0+w; x++ {
			c.blend(x, y, r, g, b, a)
		}
	}
}

func (c *canvas) fillCircle(cx, cy, rx, ry int, r, g, b, a uint8) {
	if rx <= 0 || ry <= 0 {
		return
	}
	for y := cy - ry; y <= cy+ry; y++ {
		for x := cx - rx; x <= cx+rx; x++ {
			dx := float64(x-cx) / float64(rx)
			dy := float64(y-cy) / float64(ry)
			if dx*dx+dy*dy <= 1 {
				c.blend(x, y, r, g, b, a)
			}
		}
	}
}

func (c *canvas) drawText(s string, x, y int, sf float64, r, g, b, a uint8) {
	px := bitmapFontPx(sf)
	cx := x
	for _, ch := range s {
		gl, ok := font5x7[ch]
		if !ok {
			gl = glyphMissing
		}
		for row := 0; row < 7; row++ {
			bits := gl[row]
			for col := 0; col < 5; col++ {
				if bits&(1<<uint(4-col)) == 0 {
					continue
				}
				c.fillRect(cx+col*px, y+row*px, px, px, r, g, b, a)
			}
		}
		cx += 6 * px
	}
}

// badgeMaxWidthPx reserva el ancho para hasta maxDigits dígitos + indicador.
func badgeMaxWidthPx(sf float64, maxDigits int) int {
	px := bitmapFontPx(sf)
	pad := px
	dot := 3 * px
	return pad + dot + pad + maxDigits*6*px - px + pad
}

// badgeHeightPx es la altura de la franja superior del badge.
func badgeHeightPx(sf float64) int {
	return 9 * bitmapFontPx(sf)
}

type badgeStatus int

const (
	statusSynced badgeStatus = iota
	statusPending
	statusError
)

// drawBadge pinta el contador y el punto de estado de sincronización.
func (c *canvas) drawBadge(total int64, status badgeStatus, hide bool) {
	if hide {
		return
	}
	text := strconv.FormatInt(total, 10)
	if len(text) > 10 {
		text = text[len(text)-10:]
	}
	px := bitmapFontPx(c.sf)
	pad := px
	dotD := 3 * px
	textW := textWidthPx(text, c.sf)
	bgW := pad + dotD + pad + textW + pad
	bgH := badgeHeightPx(c.sf)
	x0 := (c.w - bgW) / 2
	if x0 < 0 {
		x0 = 0
	}
	y0 := 0
	c.fillRect(x0, y0, bgW, bgH, 18, 22, 30, 200)
	// Indicador de estado.
	var sr, sg, sb uint8
	switch status {
	case statusPending:
		sr, sg, sb = 245, 180, 60
	case statusError:
		sr, sg, sb = 235, 80, 80
	default:
		sr, sg, sb = 90, 210, 130
	}
	dotX := x0 + pad
	dotY := y0 + (bgH-dotD)/2
	c.fillCircle(dotX+dotD/2, dotY+dotD/2, dotD/2, dotD/2, sr, sg, sb, 255)
	c.drawText(text, dotX+dotD+pad, y0+pad, c.sf, 240, 244, 250, 255)
}

// drawSprite dibuja un sprite NRGBA (escalado al rect destino y con la física
// del pet: squash, offset y rotación) usando muestreo nearest.
func (c *canvas) drawSprite(src *image.NRGBA, petX, petY, petW, petH int, scaleX, scaleY, offX, offY, rot float64) {
	if src == nil || petW <= 0 || petH <= 0 {
		return
	}
	srcW, srcH := src.Bounds().Dx(), src.Bounds().Dy()
	if srcW <= 0 || srcH <= 0 {
		return
	}
	if scaleX <= 0.01 {
		scaleX = 0.01
	}
	if scaleY <= 0.01 {
		scaleY = 0.01
	}
	cx := float64(petX) + float64(petW)/2 + offX
	cy := float64(petY) + float64(petH)/2 + offY
	cosR := math.Cos(-rot)
	sinR := math.Sin(-rot)
	for y := 0; y < c.h; y++ {
		dy := float64(y) - cy
		for x := 0; x < c.w; x++ {
			dx := float64(x) - cx
			// Deshace rotación, escala y desplazamiento al espacio del sprite.
			rx := dx*cosR - dy*sinR
			ry := dx*sinR + dy*cosR
			ux := rx / scaleX
			uy := ry / scaleY
			px := ux + float64(petW)/2
			py := uy + float64(petH)/2
			if px < 0 || py < 0 || px >= float64(petW) || py >= float64(petH) {
				continue
			}
			sx := int(px * float64(srcW) / float64(petW))
			sy := int(py * float64(srcH) / float64(petH))
			if sx < 0 {
				sx = 0
			} else if sx >= srcW {
				sx = srcW - 1
			}
			if sy < 0 {
				sy = 0
			} else if sy >= srcH {
				sy = srcH - 1
			}
			sp := sy*src.Stride + sx*4
			a := src.Pix[sp+3]
			if a == 0 {
				continue
			}
			c.blend(x, y, src.Pix[sp+0], src.Pix[sp+1], src.Pix[sp+2], a)
		}
	}
}

// cropNRGBA recorta a la caja de píxeles con alpha > 0 añadiendo un margen
// transparente para que el rebote/rotación tenga aire.
func cropNRGBA(src *image.NRGBA, pad int) *image.NRGBA {
	b := src.Bounds()
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := b.Min.X-1, b.Min.Y-1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if src.Pix[(y-b.Min.Y)*src.Stride+(x-b.Min.X)*4+3] != 0 {
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX < minX || maxY < minY {
		return src
	}
	minX -= pad
	minY -= pad
	maxX += pad
	maxY += pad
	w := maxX - minX + 1
	h := maxY - minY + 1
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy := minY + y
		if sy < b.Min.Y || sy >= b.Max.Y {
			continue
		}
		for x := 0; x < w; x++ {
			sx := minX + x
			if sx < b.Min.X || sx >= b.Max.X {
				continue
			}
			si := (sy-b.Min.Y)*src.Stride + (sx-b.Min.X)*4
			di := y*out.Stride + x*4
			copy(out.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return out
}

// proceduralSprite dibuja un pet gatito-slime simple en Go puro (fallback sin
// assets BYO-EXE o sin login).
func proceduralSprite() *image.NRGBA {
	const size = 96
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	blend := func(x, y int, r, g, b, a uint8) {
		if x < 0 || y < 0 || x >= size || y >= size || a == 0 {
			return
		}
		i := y*img.Stride + x*4
		sa := uint32(a)
		inv := 255 - sa
		da := uint32(img.Pix[i+3])
		dstW := da * inv / 255
		oa := sa + dstW
		if oa == 0 {
			return
		}
		or := (uint32(r)*sa + uint32(img.Pix[i])*dstW) / oa
		og := (uint32(g)*sa + uint32(img.Pix[i+1])*dstW) / oa
		ob := (uint32(b)*sa + uint32(img.Pix[i+2])*dstW) / oa
		img.Pix[i] = byte(or)
		img.Pix[i+1] = byte(og)
		img.Pix[i+2] = byte(ob)
		img.Pix[i+3] = byte(oa)
	}
	ellipse := func(cx, cy, rx, ry int, r, g, b, a uint8) {
		for y := cy - ry; y <= cy+ry; y++ {
			for x := cx - rx; x <= cx+rx; x++ {
				dx := float64(x-cx) / float64(rx)
				dy := float64(y-cy) / float64(ry)
				if dx*dx+dy*dy <= 1 {
					blend(x, y, r, g, b, a)
				}
			}
		}
	}
	// Orejas.
	ellipse(28, 30, 11, 15, 74, 168, 180, 255)
	ellipse(68, 30, 11, 15, 74, 168, 180, 255)
	ellipse(28, 32, 5, 8, 245, 170, 180, 255)
	ellipse(68, 32, 5, 8, 245, 170, 180, 255)
	// Cuerpo.
	ellipse(48, 58, 32, 29, 96, 200, 208, 255)
	ellipse(48, 64, 26, 21, 170, 235, 235, 255)
	// Ojos, mejillas y boca.
	ellipse(37, 54, 4, 5, 30, 40, 52, 255)
	ellipse(59, 54, 4, 5, 30, 40, 52, 255)
	ellipse(32, 62, 5, 3, 250, 160, 170, 180)
	ellipse(64, 62, 5, 3, 250, 160, 170, 180)
	ellipse(48, 62, 2, 2, 245, 130, 140, 255)
	return cropNRGBA(img, 8)
}

func formatCount(n int64) string {
	if n < 0 {
		n = 0
	}
	return strconv.FormatInt(n, 10)
}
