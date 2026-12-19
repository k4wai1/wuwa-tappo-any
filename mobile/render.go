package mobile

import (
	"image"
	"math"
	"strconv"

	"github.com/k4wai1/wuwa-tappo-any/internal/pet"
)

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

type badgeStatus int

const (
	badgeSynced badgeStatus = iota
	badgePending
	badgeError
)

func bitmapFontPx(sf float64) int {
	px := int(math.Round(2 * sf))
	if px < 1 {
		px = 1
	}
	return px
}

func textWidthPx(s string, sf float64) int {
	px := bitmapFontPx(sf)
	n := len([]rune(s))
	if n == 0 {
		return 0
	}
	return n*6*px - px
}

func badgeMaxWidthPx(sf float64, maxDigits int) int {
	px := bitmapFontPx(sf)
	pad := px
	dot := 3 * px
	return pad + dot + pad + maxDigits*6*px - px + pad
}

func badgeHeightPx(sf float64) int {
	return 9 * bitmapFontPx(sf)
}

func frameLayout(sprite *image.NRGBA, sf float64) (W, H int) {
	if sprite == nil {
		return 0, 0
	}
	petW, petH := pet.ScaledSize(sprite.Bounds().Dx(), sprite.Bounds().Dy(), sf)
	W = petW
	if maxW := badgeMaxWidthPx(sf, 10); maxW > W {
		W = maxW
	}
	H = badgeHeightPx(sf) + petH
	return W, H
}

type canvas struct {
	pix  []byte
	w, h int
	sf   float64
}

func newCanvas(w, h int, sf float64) *canvas {
	return &canvas{pix: make([]byte, w*h*4), w: w, h: h, sf: sf}
}

func (c *canvas) blend(x, y int, r, g, b, a uint8) {
	if a == 0 || x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	i := (y*c.w + x) * 4
	sa := float64(a) / 255
	da := float64(c.pix[i+3]) / 255
	if da == 0 {
		c.pix[i] = r
		c.pix[i+1] = g
		c.pix[i+2] = b
		c.pix[i+3] = a
		return
	}
	outA := sa + da*(1-sa)
	if outA <= 0 {
		return
	}
	wS := sa / outA
	wD := da * (1 - sa) / outA
	c.pix[i] = uint8(math.Round(float64(r)*wS + float64(c.pix[i])*wD))
	c.pix[i+1] = uint8(math.Round(float64(g)*wS + float64(c.pix[i+1])*wD))
	c.pix[i+2] = uint8(math.Round(float64(b)*wS + float64(c.pix[i+2])*wD))
	c.pix[i+3] = uint8(math.Round(outA * 255))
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

func (c *canvas) drawText(s string, x, y int, r, g, b, a uint8) {
	px := bitmapFontPx(c.sf)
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

func (c *canvas) drawBadge(total int64, status badgeStatus) {
	text := strconv.FormatInt(total, 10)
	if text == "" {
		text = "0"
	}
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
	c.fillRect(x0, 0, bgW, bgH, 18, 22, 30, 200)
	var sr, sg, sb uint8
	switch status {
	case badgePending:
		sr, sg, sb = 245, 180, 60
	case badgeError:
		sr, sg, sb = 235, 80, 80
	default:
		sr, sg, sb = 90, 210, 130
	}
	dotX := x0 + pad
	dotY := (bgH - dotD) / 2
	c.fillCircle(dotX+dotD/2, dotY+dotD/2, dotD/2, dotD/2, sr, sg, sb, 255)
	c.drawText(text, dotX+dotD+pad, pad, 240, 244, 250, 255)
}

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

func renderPetFrame(sprite *image.NRGBA, sf float64, st pet.State, total int64, status badgeStatus) Frame {
	petW, petH := pet.ScaledSize(sprite.Bounds().Dx(), sprite.Bounds().Dy(), sf)
	bh := badgeHeightPx(sf)
	W := petW
	if maxW := badgeMaxWidthPx(sf, 10); maxW > W {
		W = maxW
	}
	H := bh + petH
	c := newCanvas(W, H, sf)
	petX := (W - petW) / 2
	petY := bh
	offX, offY := pet.ScaleOffset(st.OffsetX, st.OffsetY, sf)
	c.drawSprite(sprite, petX, petY, petW, petH, st.ScaleX, st.ScaleY, offX, offY, st.Rotation)
	c.drawBadge(total, status)
	name := "synced"
	switch status {
	case badgePending:
		name = "pending"
	case badgeError:
		name = "error"
	}
	return Frame{
		Pix:    c.pix,
		Width:  int32(W),
		Height: int32(H),
		Active: st.Active,
		Total:  total,
		Status: name,
	}
}

func cropNRGBA(src *image.NRGBA, pad int) *image.NRGBA {
	bd := src.Bounds()
	minX, minY := bd.Max.X, bd.Max.Y
	maxX, maxY := bd.Min.X-1, bd.Min.Y-1
	for y := bd.Min.Y; y < bd.Max.Y; y++ {
		for x := bd.Min.X; x < bd.Max.X; x++ {
			if src.Pix[(y-bd.Min.Y)*src.Stride+(x-bd.Min.X)*4+3] != 0 {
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
		if sy < bd.Min.Y || sy >= bd.Max.Y {
			continue
		}
		for x := 0; x < w; x++ {
			sx := minX + x
			if sx < bd.Min.X || sx >= bd.Max.X {
				continue
			}
			si := (sy-bd.Min.Y)*src.Stride + (sx-bd.Min.X)*4
			di := y*out.Stride + x*4
			copy(out.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return out
}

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
	ellipse(28, 30, 11, 15, 74, 168, 180, 255)
	ellipse(68, 30, 11, 15, 74, 168, 180, 255)
	ellipse(28, 32, 5, 8, 245, 170, 180, 255)
	ellipse(68, 32, 5, 8, 245, 170, 180, 255)
	ellipse(48, 58, 32, 29, 96, 200, 208, 255)
	ellipse(48, 64, 26, 21, 170, 235, 235, 255)
	ellipse(37, 54, 4, 5, 30, 40, 52, 255)
	ellipse(59, 54, 4, 5, 30, 40, 52, 255)
	ellipse(32, 62, 5, 3, 250, 160, 170, 180)
	ellipse(64, 62, 5, 3, 250, 160, 170, 180)
	ellipse(48, 62, 2, 2, 245, 130, 140, 255)
	return cropNRGBA(img, 8)
}
