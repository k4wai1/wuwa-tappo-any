package pet

import (
	"image"
	"math"
	"sync"
	"testing"
	"time"
)

func TestTapDecaysToIdle(t *testing.T) {
	p := New(Config{ScaleFactor: 0.5, Frames: 3})
	start := p.State()
	if start.Active || start.Phase != PhaseIdle || start.Frame != 0 || start.ScaleX != 1 || start.ScaleY != 1 {
		t.Fatalf("estado inicial inesperado: %+v", start)
	}

	p.TriggerTap(1)
	s := p.State()
	if !s.Active || s.Phase != PhaseTap || s.Frame != 1 || s.Taps != 1 {
		t.Fatalf("tras tap: %+v", s)
	}

	// Durante la pulsación encoge (~0.86/0.72).
	s = p.Step(60 * time.Millisecond)
	if s.ScaleX >= 0.99 || s.ScaleY >= 0.99 {
		t.Fatalf("debería encogerse durante la pulsación: %+v", s)
	}
	if s.ScaleY >= s.ScaleX {
		t.Fatalf("ScaleY (%f) debería ser menor que ScaleX (%f)", s.ScaleY, s.ScaleX)
	}

	// Tras soltar rebota (al menos un punto por encima de 1).
	stretched := false
	rested := false
	for i := 0; i < 500; i++ {
		s = p.Step(10 * time.Millisecond)
		if s.ScaleX > 1.001 || s.ScaleY > 1.001 {
			stretched = true
		}
		if !s.Active {
			rested = true
			break
		}
	}
	if !stretched {
		t.Fatal("no se observó rebote (stretch > 1) tras soltar")
	}
	if !rested {
		t.Fatalf("la animación no volvió al reposo: %+v", s)
	}
	if s.Phase != PhaseIdle || s.Frame != 0 || s.ScaleX != 1 || s.ScaleY != 1 ||
		s.OffsetX != 0 || s.OffsetY != 0 || s.Rotation != 0 {
		t.Fatalf("estado en reposo inesperado: %+v", s)
	}
}

func TestTapFramesCycleAndReturnToIdle(t *testing.T) {
	p := New(Config{Frames: 4})
	p.TriggerTap(1)
	if f := p.State().Frame; f != 1 {
		t.Fatalf("tap 1 frame = %d", f)
	}
	p.TriggerTap(2)
	if f := p.State().Frame; f != 2 {
		t.Fatalf("tap 2 frame = %d", f)
	}
	p.TriggerTap(3)
	if f := p.State().Frame; f != 3 {
		t.Fatalf("tap 3 frame = %d", f)
	}
	p.TriggerTap(4)
	if f := p.State().Frame; f != 1 {
		t.Fatalf("tap 4 frame = %d, quiero ciclo a 1", f)
	}
	// n <= 0 autoincrementa el ordinal.
	p.TriggerTap(0)
	s := p.State()
	if s.Taps != 5 || s.Frame != 2 {
		t.Fatalf("tap auto = %+v", s)
	}
	// Frames mínimos = 2.
	p2 := New(Config{})
	if p2.State().Frames != 2 {
		t.Fatalf("frames por defecto = %d", p2.State().Frames)
	}
	p2.TriggerTap(1)
	if p2.State().Frame != 1 {
		t.Fatalf("frame con 2 frames = %d", p2.State().Frame)
	}
}

func TestStepZeroAndLargeDtAreSafe(t *testing.T) {
	p := New(Config{ScaleFactor: 0.5})
	p.TriggerTap(1)
	before := p.State()
	if got := p.Step(0); got != before {
		t.Fatalf("Step(0) alteró el estado: %+v vs %+v", got, before)
	}
	if got := p.Step(-5 * time.Millisecond); got != before {
		t.Fatalf("Step negativo alteró el estado: %+v", got)
	}
	for i := 0; i < 100; i++ {
		s := p.Step(10 * time.Second)
		if math.IsNaN(s.ScaleX) || math.IsNaN(s.ScaleY) || math.IsInf(s.ScaleX, 0) {
			t.Fatalf("física inestable: %+v", s)
		}
	}
}

func TestScaleFactorClampAndScaledSizes(t *testing.T) {
	cases := []struct {
		in, want float64
	}{
		{0.1, MinScale},
		{0.25, 0.25},
		{0.5, 0.5},
		{1.37, 1.37},
		{2.0, 2.0},
		{9, MaxScale},
		{math.NaN(), DefaultScale},
		{math.Inf(1), DefaultScale},
		{math.Inf(-1), DefaultScale},
	}
	for _, c := range cases {
		if got := ClampScaleFactor(c.in); got != c.want {
			t.Errorf("ClampScaleFactor(%v)=%v, quiero %v", c.in, got, c.want)
		}
	}
	p := New(Config{ScaleFactor: 0.5})
	if p.ScaleFactor() != 0.5 {
		t.Fatalf("ScaleFactor = %v", p.ScaleFactor())
	}
	p.SetScaleFactor(10)
	if p.ScaleFactor() != MaxScale {
		t.Fatalf("SetScaleFactor no acota: %v", p.ScaleFactor())
	}
	p.SetScaleFactor(0.4)
	if p.ScaleFactor() != 0.4 {
		t.Fatalf("SetScaleFactor = %v", p.ScaleFactor())
	}

	w, h := ScaledSize(100, 64, 0.5)
	if w != 50 || h != 32 {
		t.Fatalf("ScaledSize(100,64,0.5)=(%d,%d)", w, h)
	}
	w, h = ScaledSize(101, 50, 0.5)
	if w != 51 || h != 25 {
		t.Fatalf("ScaledSize(101,50,0.5)=(%d,%d)", w, h)
	}
	w, h = ScaledSize(1, 1, 0.25)
	if w != 1 || h != 1 {
		t.Fatalf("ScaledSize mínimo=(%d,%d)", w, h)
	}
	w, h = ScaledSize(100, 64, 2.0)
	if w != 200 || h != 128 {
		t.Fatalf("ScaledSize(100,64,2)=(%d,%d)", w, h)
	}
	w, h = ScaledSize(100, 64, 99)
	if w != 200 || h != 128 {
		t.Fatalf("ScaledSize debe acotar el factor: (%d,%d)", w, h)
	}
	ox, oy := ScaleOffset(10, -20, 0.5)
	if ox != 5 || oy != -10 {
		t.Fatalf("ScaleOffset = (%v,%v)", ox, oy)
	}
	st := p.State().StateAtScale(9)
	if st.ScaleFactor != MaxScale {
		t.Fatalf("StateAtScale no acota: %v", st.ScaleFactor)
	}
}

func TestLRUEvictionByEntriesAndTouch(t *testing.T) {
	c := NewCache(2, 1000)
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	if !c.Put("a", img, 100) || !c.Put("b", img, 200) {
		t.Fatal("Put inicial falló")
	}
	if _, ok := c.Get("a"); !ok {
		t.Fatal("a debería estar")
	}
	// b es el menos reciente: al entrar c debe salir b.
	if !c.Put("c", img, 300) {
		t.Fatal("Put c falló")
	}
	if _, ok := c.Peek("b"); ok {
		t.Fatal("b debía expulsarse")
	}
	if _, ok := c.Get("a"); !ok {
		t.Fatal("a debía conservarse")
	}
	if _, ok := c.Get("c"); !ok {
		t.Fatal("c debía estar")
	}
	if c.Len() != 2 || c.Bytes() != 400 {
		t.Fatalf("Len=%d Bytes=%d", c.Len(), c.Bytes())
	}
	// Actualizar a no debe duplicar bytes ni entradas.
	if !c.Put("a", img, 500) {
		t.Fatal("actualización de a falló")
	}
	if c.Bytes() != 800 || c.Len() != 2 {
		t.Fatalf("tras actualizar: Len=%d Bytes=%d", c.Len(), c.Bytes())
	}
}

func TestLRUEvictionByBytesAndOversize(t *testing.T) {
	c := NewCache(10, 500)
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	c.Put("a", img, 200)
	c.Put("b", img, 200)
	c.Get("a")
	c.Put("c", img, 200)
	if _, ok := c.Peek("b"); ok {
		t.Fatal("b (menos reciente) debía salir por bytes")
	}
	if c.Bytes() != 400 {
		t.Fatalf("Bytes = %d", c.Bytes())
	}
	// Una imagen más grande que el límite no entra y no altera la caché.
	if c.Put("huge", img, 501) {
		t.Fatal("imagen oversize no debía entrar")
	}
	if c.Len() != 2 || c.Bytes() != 400 {
		t.Fatalf("oversize alteró la caché: Len=%d Bytes=%d", c.Len(), c.Bytes())
	}
	if c.Put("nil", nil, 10) {
		t.Fatal("nil no debía entrar")
	}
	c.Remove("a")
	if c.Len() != 1 || c.Bytes() != 200 {
		t.Fatalf("Remove: Len=%d Bytes=%d", c.Len(), c.Bytes())
	}
	c.Clear()
	if c.Len() != 0 || c.Bytes() != 0 {
		t.Fatalf("Clear: Len=%d Bytes=%d", c.Len(), c.Bytes())
	}
}

func TestCacheConcurrentAccess(t *testing.T) {
	c := NewCache(8, 8*100)
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				key := string(rune('a' + (g+i)%12))
				c.Put(key, img, 100)
				c.Get(key)
				c.Peek(key)
				if i%50 == 0 {
					c.Remove(key)
				}
			}
		}(g)
	}
	wg.Wait()
	if c.Len() > 8 || c.Bytes() > 800 {
		t.Fatalf("límites violados: Len=%d Bytes=%d", c.Len(), c.Bytes())
	}
}

// TestStepSameElapsedAt30And60FPS valida la transición real: dos pasos de 16 ms
// deben dejar la física casi en el mismo estado que uno de 33 ms, porque Step
// integra el tiempo transcurrido y no el número de ticks.
func TestStepSameElapsedAt30And60FPS(t *testing.T) {
	mk := func() *Pet {
		p := New(Config{ScaleFactor: 1, Frames: 4})
		p.TriggerTap(1)
		return p
	}
	at30 := mk()
	at60 := mk()
	_ = at30.Step(33 * time.Millisecond)
	_ = at60.Step(16 * time.Millisecond)
	_ = at60.Step(17 * time.Millisecond)
	a30 := at30.State()
	a60 := at60.State()
	if math.Abs(a30.OffsetX-a60.OffsetX) > 1e-9 ||
		math.Abs(a30.OffsetY-a60.OffsetY) > 1e-9 ||
		math.Abs(a30.ScaleX-a60.ScaleX) > 1e-9 ||
		a30.BodyAction != a60.BodyAction || a30.HeadAction != a60.HeadAction {
		t.Fatalf("30 FPS %+v != 60 FPS %+v", a30, a60)
	}
}
