package pet

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"
)

func solidNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func TestBodyActionsAlternate220msAndReturnIdle(t *testing.T) {
	p := New(Config{Frames: 4})
	if st := p.State(); st.BodyAction != 1 || st.HeadAction != 1 || st.FrameKey() != "body1-head1" {
		t.Fatalf("estado inicial = %+v key=%s", st, st.FrameKey())
	}
	p.TriggerTap(1)
	st := p.State()
	if st.BodyAction != 2 || st.HeadAction != 1 || st.FrameKey() != "body2-head1" {
		t.Fatalf("tap 1 acción = %+v key=%s", st, st.FrameKey())
	}
	if s := p.Step(150 * time.Millisecond); s.BodyAction != 2 {
		t.Fatalf("a 150ms aún debe estar en body2: %+v", s)
	}
	if s := p.Step(80 * time.Millisecond); s.BodyAction != 1 || s.HeadAction != 1 || s.FrameKey() != "body1-head1" {
		t.Fatalf("a 230ms debe volver a idle: %+v key=%s", s, s.FrameKey())
	}

	p.TriggerTap(2)
	if st := p.State(); st.BodyAction != 3 {
		t.Fatalf("tap 2 debe alternar a body3: %+v", st)
	}
	p.Step(230 * time.Millisecond)
	if p.State().BodyAction != 1 {
		t.Fatal("tap 2 no volvió a body1 a 220ms")
	}

	p.TriggerDock("right")
	if p.State().BodyAction != 3 {
		t.Fatal("dock right debe usar body3")
	}
	p.TriggerDock("left")
	if p.State().BodyAction != 2 {
		t.Fatal("dock left debe usar body2")
	}
	p.ResetActions()
	if st := p.State(); st.BodyAction != 1 || st.HeadAction != 1 {
		t.Fatalf("ResetActions = %+v", st)
	}
}

func TestHeadBlink250msEvery5000ms(t *testing.T) {
	p := New(Config{Frames: 2})
	for i := 0; i < 19; i++ {
		s := p.Step(250 * time.Millisecond)
		if s.HeadAction != 1 {
			t.Fatalf("parpadeó antes de 5s en paso %d: %+v", i, s)
		}
	}
	if s := p.Step(250 * time.Millisecond); s.HeadAction != 2 {
		t.Fatalf("a 5000ms debe parpadear head2: %+v", s)
	}
	if s := p.Step(100 * time.Millisecond); s.HeadAction != 2 {
		t.Fatalf("a 100ms de parpadeo aún head2: %+v", s)
	}
	if s := p.Step(150 * time.Millisecond); s.HeadAction != 1 {
		t.Fatalf("a 250ms debe volver head1: %+v", s)
	}
}

func TestParseResolutionMode(t *testing.T) {
	for in, want := range map[string]ResolutionMode{
		"": ResolutionNative, "native": ResolutionNative, "NATIVE": ResolutionNative,
		"half": ResolutionHalf, "50": ResolutionHalf,
	} {
		got, err := ParseResolutionMode(in)
		if err != nil || got != want {
			t.Errorf("ParseResolutionMode(%q) = %q, %v; quiero %q", in, got, err, want)
		}
	}
	if _, err := ParseResolutionMode("quarter"); err == nil {
		t.Fatal("modo inválido debía fallar")
	}
	if ResolutionNative.Scale() != 1 || ResolutionHalf.Scale() != 0.5 {
		t.Fatal("escalas de resolución incorrectas")
	}
}

func TestComposeZIndexOffsetsMixedResolutionsAndModes(t *testing.T) {
	body := solidNRGBA(100, 100, color.NRGBA{R: 255, A: 255})
	head := solidNRGBA(10, 10, color.NRGBA{G: 255, A: 255})
	acc := solidNRGBA(25, 25, color.NRGBA{B: 255, A: 255})
	base := []ComposeLayer{
		{Name: "accessory", Image: acc, Z: 3, OffsetX: 10},
		{Name: "body", Image: body, Z: 2},
		{Name: "head", Image: head, Z: 2},
	}

	img, err := Compose(ComposeSpec{BaseW: 100, BaseH: 100, Mode: ResolutionNative, Layers: base})
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 100 || img.Bounds().Dy() != 100 {
		t.Fatalf("tamaño native = %v", img.Bounds())
	}
	c := img.NRGBAAt(50, 50)
	if c.B != 255 || c.R != 0 || c.G != 0 {
		t.Fatalf("accesorio z3 debe quedar encima (centro=%+v)", c)
	}
	// Offset 10: a la izquierda del accesorio se ve el cuerpo (rojo) sobre la cabeza.
	c = img.NRGBAAt(5, 50)
	if c.R != 255 || c.G != 0 {
		t.Fatalf("body z2 debe quedar sobre head y fuera del offset del accesorio: %+v", c)
	}

	// Sin accesorio: cuerpo (z2) gana el empate sobre cabeza.
	img2, err := Compose(ComposeSpec{BaseW: 100, BaseH: 100, Mode: ResolutionNative, Layers: []ComposeLayer{
		{Name: "head", Image: head, Z: 2}, {Name: "body", Image: body, Z: 2},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if c := img2.NRGBAAt(50, 50); c.R != 255 || c.G != 0 {
		t.Fatalf("cuerpo debe pintarse sobre cabeza: %+v", c)
	}

	half, err := Compose(ComposeSpec{BaseW: 100, BaseH: 100, Mode: ResolutionHalf, Layers: base})
	if err != nil {
		t.Fatal(err)
	}
	if half.Bounds().Dx() != 50 || half.Bounds().Dy() != 50 {
		t.Fatalf("tamaño half = %v", half.Bounds())
	}
	if c := half.NRGBAAt(25, 25); c.B != 255 {
		t.Fatalf("half centro = %+v", c)
	}
}

func TestComposePremultipliedAndPNG(t *testing.T) {
	semi := solidNRGBA(2, 2, color.NRGBA{R: 200, G: 100, B: 50, A: 128})
	img, err := Compose(ComposeSpec{BaseW: 2, BaseH: 2, Mode: ResolutionNative, Layers: []ComposeLayer{{Name: "body", Image: semi, Z: 2}}})
	if err != nil {
		t.Fatal(err)
	}
	p := PremultipliedRGBA(img)
	if len(p) != 2*2*4 {
		t.Fatalf("premult len = %d", len(p))
	}
	if p[0] != 100 || p[1] != 50 || p[2] != 25 || p[3] != 128 {
		t.Fatalf("premult = %v", p[:4])
	}
	raw, err := EncodePNG(img)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if dec.Bounds().Dx() != 2 || dec.Bounds().Dy() != 2 {
		t.Fatalf("PNG decodificado = %v", dec.Bounds())
	}
}

func TestComposeTieBreakDeterministicHeadThenBody(t *testing.T) {
	// El motor escala cada capa al lienzo, así que ambas cubren todo el lienzo
	// y se solapan por completo: el desempate decide el color final.
	body := solidNRGBA(20, 20, color.NRGBA{R: 255, A: 255})
	head := solidNRGBA(20, 20, color.NRGBA{G: 255, A: 255})
	// Mismo z=2 en órdenes distintos: el desempate por nombre deja body encima
	// (brazos sobre la cara, como el DOM original).
	for _, order := range [][]ComposeLayer{
		{{Name: "head", Image: head, Z: 2}, {Name: "body", Image: body, Z: 2}},
		{{Name: "body", Image: body, Z: 2}, {Name: "head", Image: head, Z: 2}},
	} {
		img, err := Compose(ComposeSpec{BaseW: 20, BaseH: 20, Mode: ResolutionNative, Layers: order})
		if err != nil {
			t.Fatal(err)
		}
		if c := img.NRGBAAt(10, 10); c.R != 255 || c.G != 0 {
			t.Fatalf("orden %v: tie-break no determinista, pixel=%+v", order, c)
		}
	}
	// El accesorio (z=3) siempre por encima.
	acc := solidNRGBA(20, 20, color.NRGBA{B: 255, A: 255})
	img, err := Compose(ComposeSpec{BaseW: 20, BaseH: 20, Mode: ResolutionNative, Layers: []ComposeLayer{
		{Name: "accessory", Image: acc, Z: 3},
		{Name: "body", Image: body, Z: 2},
		{Name: "head", Image: head, Z: 2},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if c := img.NRGBAAt(10, 10); c.B != 255 || c.R != 0 || c.G != 0 {
		t.Fatalf("accesorio z3 debe quedar encima, pixel=%+v", c)
	}
}

func TestHeadBlinkWithLargeIdleStep(t *testing.T) {
	p := New(Config{Frames: 2})
	if s := p.Step(5 * time.Second); s.HeadAction != 2 || s.BodyAction != 1 || s.NextBlinkInMs != 5000 {
		t.Fatalf("a 5s debe iniciar parpadeo head2: %+v", s)
	}
	if s := p.Step(250 * time.Millisecond); s.HeadAction != 1 || s.NextBlinkInMs != 4750 {
		t.Fatalf("a 250ms debe terminar parpadeo y quedar 4750ms: %+v", s)
	}
	if s := p.Step(4750 * time.Millisecond); s.HeadAction != 2 {
		t.Fatalf("a 4750ms más debe iniciar siguiente parpadeo: %+v", s)
	}
	if s := p.Step(10 * time.Second); s.HeadAction != 1 && s.HeadAction != 2 {
		t.Fatalf("salto grande inválido: %+v", s)
	}
}
