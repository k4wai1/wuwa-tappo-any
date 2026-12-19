//go:build linux

package main

import (
	"encoding/json"
	"image"
	"testing"
)

func TestFontMetricsScale(t *testing.T) {
	if px := bitmapFontPx(0.5); px != 1 {
		t.Fatalf("font px a 0.5 = %d, quiero 1", px)
	}
	if px := bitmapFontPx(2.0); px != 4 {
		t.Fatalf("font px a 2.0 = %d, quiero 4", px)
	}
	if w := textWidthPx("0", 0.5); w != 5 {
		t.Fatalf("ancho '0' a 0.5 = %d, quiero 5", w)
	}
	if w := textWidthPx("12", 0.5); w != 11 {
		t.Fatalf("ancho '12' a 0.5 = %d, quiero 11", w)
	}
	if w := textWidthPx("12", 2.0); w != 44 {
		t.Fatalf("ancho '12' a 2.0 = %d, quiero 44", w)
	}
	for _, ch := range "0123456789ERSCYONTK-" {
		if _, ok := font5x7[ch]; !ok {
			t.Fatalf("falta glifo %q", ch)
		}
	}
}

func TestCanvasPremultipliedBlend(t *testing.T) {
	pix := make([]byte, 4*2*2)
	c := newCanvas(pix, 2, 2, 8, 0.5)
	c.blend(0, 0, 255, 0, 0, 255)
	want := []byte{0, 0, 255, 255}
	for i, v := range want {
		if pix[i] != v {
			t.Fatalf("opaco rojo = %v, quiero %v", pix[:4], want)
		}
	}
	// Azul al 50% sobre transparente: premultiplicado [B=128,G=0,R=0,A=128].
	c2 := newCanvas(make([]byte, 4*4), 2, 2, 8, 0.5)
	c2.blend(1, 1, 0, 0, 255, 128)
	got := c2.pix[12:16]
	if got[0] != 128 || got[1] != 0 || got[2] != 0 || got[3] != 128 {
		t.Fatalf("blend 50%% = %v, quiero [128 0 0 128]", got)
	}
}

func TestDrawBadgeAndHide(t *testing.T) {
	pix := make([]byte, 65*12*4)
	c := newCanvas(pix, 65, 12, 65*4, 0.5)
	c.drawBadge(123, statusPending, true)
	for i, b := range pix {
		if b != 0 {
			t.Fatalf("badge oculto escribió byte %d en %d", b, i)
		}
	}
	c.drawBadge(123, statusPending, false)
	nonZero := 0
	for _, b := range pix {
		if b != 0 {
			nonZero++
		}
	}
	if nonZero == 0 {
		t.Fatal("badge visible no dibujó nada")
	}
}

func TestDrawSpritePremultipliedAlpha(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := 0; i < 16; i++ {
		src.Pix[i*4+0] = 200
		src.Pix[i*4+1] = 100
		src.Pix[i*4+2] = 50
		src.Pix[i*4+3] = 128
	}
	pix := make([]byte, 16*16*4)
	c := newCanvas(pix, 16, 16, 16*4, 1.0)
	c.drawSprite(src, 0, 0, 16, 16, 1, 1, 0, 0, 0)
	for i := 0; i < 16*16; i++ {
		b, g, r, a := pix[i*4+0], pix[i*4+1], pix[i*4+2], pix[i*4+3]
		if a != 128 {
			t.Fatalf("alpha píxel %d = %d, quiero 128", i, a)
		}
		if r > a || g > a || b > a {
			t.Fatalf("píxel %d no premultiplicado: [B=%d G=%d R=%d A=%d]", i, b, g, r, a)
		}
		if r != 100 || g != 50 || b != 25 {
			t.Fatalf("píxel %d = [B=%d G=%d R=%d], quiero [25 50 100]", i, b, g, r)
		}
	}
}

func TestProceduralSpriteNonEmptyAndCropped(t *testing.T) {
	img := proceduralSprite()
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > 96 || b.Dy() > 96 {
		t.Fatalf("bounds inesperados: %v", b)
	}
	opaque := 0
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			if img.Pix[y*img.Stride+x*4+3] != 0 {
				opaque++
			}
		}
	}
	if opaque == 0 {
		t.Fatal("sprite procedural vacío")
	}
}

func TestLayoutScale(t *testing.T) {
	a := &app{baseW: 81, baseH: 89, sf: 0.5}
	W, H, petX, petY, petW, petH := a.layout()
	if petW != 41 || petH != 45 {
		t.Fatalf("pet a 0.5 = %dx%d, quiero 41x45", petW, petH)
	}
	if W != 65 || H != 9+45 {
		t.Fatalf("superficie a 0.5 = %dx%d, quiero 65x54", W, H)
	}
	if petX != (65-41)/2 || petY != 9 {
		t.Fatalf("pet origen = (%d,%d)", petX, petY)
	}
	a.hideBadge = true
	W, H, petX, petY, petW, petH = a.layout()
	if W != 41 || H != 45 || petX != 0 || petY != 0 {
		t.Fatalf("sin badge = %dx%d pet=(%d,%d) %dx%d", W, H, petX, petY, petW, petH)
	}
	a.hideBadge = false
	a.sf = 2.0
	W, H, petX, _, petW, petH = a.layout()
	if petW != 162 || petH != 178 {
		t.Fatalf("pet a 2.0 = %dx%d, quiero 162x178", petW, petH)
	}
	if W != 260 || H != 36+178 {
		t.Fatalf("superficie a 2.0 = %dx%d, quiero 260x214", W, H)
	}
	if petX != (260-162)/2 {
		t.Fatalf("petX a 2.0 = %d", petX)
	}

	// Sprite real 560x560 es 280x280 al 0.5x.
	a = &app{baseW: 560, baseH: 560, sf: 0.5}
	W, H, petX, petY, petW, petH = a.layout()
	if petW != 280 || petH != 280 || W != 280 || H != 9+280 || petX != 0 || petY != 9 {
		t.Fatalf("sprite 560 a 0.5 = W%d H%d pet=(%d,%d) %dx%d", W, H, petX, petY, petW, petH)
	}
	a.cfg.MarginTop, a.cfg.MarginBottom = 24, 24
	if top, _, bottom, _ := a.scaledMargins(); top != 12 || bottom != 12 {
		t.Fatalf("márgenes a 0.5 = top %d bottom %d, quiero 12/12", top, bottom)
	}
}

func TestFirstAssetID(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{`800`, "800"},
		{`"800"`, "800"},
		{`{"id":800}`, "800"},
		{`{"character_id":"abc"}`, "abc"},
		{`[{"id":1},{"id":2}]`, "1"},
		{`{"x":1}`, ""},
		{``, ""},
	}
	for _, tc := range cases {
		if got := firstAssetID(json.RawMessage(tc.raw)); got != tc.want {
			t.Fatalf("firstAssetID(%s) = %q, quiero %q", tc.raw, got, tc.want)
		}
	}
}
