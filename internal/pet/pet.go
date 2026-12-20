// Package pet implementa en Go puro la física de animación del pet, el
// escalado por ScaleFactor y una caché LRU de imágenes ya decodificadas.
// No importa APIs de sistema operativo ni librerías gráficas: cmd/desktop y
// cmd/mobile reutilizan la misma lógica.
package pet

import (
	"math"
	"strconv"
	"sync"
	"time"
)

const (
	// DefaultScale es el ScaleFactor de escritorio por defecto.
	DefaultScale = 0.5
	// MinScale y MaxScale acotan el ScaleFactor configurable (0.25–2.0).
	MinScale = 0.25
	MaxScale = 2.0
	// PressDuration replica el rebote de ~115 ms al soltar la pulsación.
	PressDuration = 115 * time.Millisecond
	// pressScaleX/Y son el encogimiento al pulsar (~0.86/0.72 observado).
	pressScaleX = 0.86
	pressScaleY = 0.72
	// maxSubstep mantiene estable la integración explícita del muelle.
	maxSubstep = 2 * time.Millisecond
	// maxStep evita saltos gigantes tras suspender la app.
	maxStep = 250 * time.Millisecond
	// BodyActionDuration y HeadBlinkDuration replican los 220 ms de acción de
	// cuerpo (Sc/Mc/Pc) y los 250 ms de parpadeo de cabeza (la/interval).
	BodyActionDuration = 220 * time.Millisecond
	HeadBlinkDuration  = 250 * time.Millisecond
	// HeadBlinkInterval replica setInterval(..., 5000) del parpadeo de cabeza.
	HeadBlinkInterval = 5 * time.Second
)

// Constantes del muelle amortiguado (unidades 1/s y 1/s²).
const (
	scaleStiffness = 900.0
	scaleDamping   = 48.0
	offsetStiff    = 220.0
	offsetDamping  = 16.0
	angleStiff     = 260.0
	angleDamping   = 18.0
	restEpsilon    = 1e-3
	restVelocity   = 1e-2
)

// Phase es el estado lógico de la animación.
type Phase string

const (
	PhaseIdle Phase = "idle"
	PhaseTap  Phase = "tap"
)

// Config configura la animación del pet.
type Config struct {
	// ScaleFactor multiplica todos los sprites y offsets (0.25–2.0).
	ScaleFactor float64
	// Frames es el número total de frames disponibles (idle + taps).
	// Valores < 2 usan 2.
	Frames int
}

// State es una instantánea inmutable lista para renderizar. OffsetX/Y están en
// píxeles lógicos del sprite base (antes de ScaleFactor); Rotation en radianes.
type State struct {
	ScaleFactor  float64
	ScaleX       float64
	ScaleY       float64
	OffsetX      float64
	OffsetY      float64
	Rotation     float64
	VelocityX    float64
	VelocityY    float64
	AngularSpeed float64
	Frame        int
	Frames       int
	Phase        Phase
	Taps         int
	SinceTapMs   int64
	Active       bool
	// BodyAction y HeadAction son las acciones reales de capa (1..3 y 1..2).
	BodyAction int
	HeadAction int
	// NextBlinkInMs es el tiempo hasta el próximo inicio de parpadeo de cabeza.
	NextBlinkInMs int64
}

// FrameKey identifica la combinación lógica de capas/acciones del frame actual
// (para cachear el bitmap compuesto por frame).
func (s State) FrameKey() string {
	return "body" + strconv.Itoa(s.BodyAction) + "-head" + strconv.Itoa(s.HeadAction)
}

// Pet mantiene el estado de la animación y avanza la física con Step.
type Pet struct {
	mu     sync.Mutex
	scale  float64
	frames int

	scaleX, scaleY   float64
	vScaleX, vScaleY float64
	offX, offY       float64
	vOffX, vOffY     float64
	rot, vRot        float64
	frame            int
	taps             int
	sinceTap         time.Duration
	active           bool

	bodyAction  int
	headAction  int
	bodyResetIn time.Duration
	headBlinkIn time.Duration
	nextBlinkIn time.Duration
}

// New crea un Pet en reposo con la escala acotada y frames válidos.
func New(cfg Config) *Pet {
	frames := cfg.Frames
	if frames < 2 {
		frames = 2
	}
	return &Pet{
		scale:       ClampScaleFactor(cfg.ScaleFactor),
		frames:      frames,
		scaleX:      1,
		scaleY:      1,
		bodyAction:  1,
		headAction:  1,
		nextBlinkIn: HeadBlinkInterval,
	}
}

// ScaleFactor devuelve el factor efectivo acotado.
func (p *Pet) ScaleFactor() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.scale
}

// SetScaleFactor actualiza el factor (p. ej. pinch-to-resize en Android).
func (p *Pet) SetScaleFactor(sf float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.scale = ClampScaleFactor(sf)
}

// TriggerTap registra un toque. n es el ordinal 1-based del toque (si es <= 0
// se autoincrementa). Aplica el encogimiento, un impulso de offset/rotación
// determinista y avanza el frame de tap ciclando 1..Frames-1.
func (p *Pet) TriggerTap(n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if n <= 0 {
		n = p.taps + 1
	}
	p.taps = n
	p.sinceTap = 0
	p.active = true
	p.frame = 1 + (n-1)%(p.frames-1)
	sign := 1.0
	if n%2 == 0 {
		sign = -1
	}
	p.vOffX += 140 * sign
	p.vOffY -= 220
	p.vRot += 2.4 * sign
	p.vScaleX -= 0.8
	p.vScaleY -= 1.6
	// Alternancia real de acciones de cuerpo: 2 (izquierda) / 3 (derecha).
	if (n-1)%2 == 0 {
		p.bodyAction = 2
	} else {
		p.bodyAction = 3
	}
	p.bodyResetIn = BodyActionDuration
}

// TriggerDock fija la acción de cuerpo de la dirección indicada ("left"→2,
// "right"→3) durante 220 ms y vuelve a 1, como Sc/Mc/Pc del bundle.
func (p *Pet) TriggerDock(side string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if side == "right" {
		p.bodyAction = 3
	} else {
		p.bodyAction = 2
	}
	p.bodyResetIn = BodyActionDuration
}

// ResetActions devuelve cuerpo y cabeza a la acción 1 (idle) de inmediato.
func (p *Pet) ResetActions() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.bodyAction = 1
	p.headAction = 1
	p.bodyResetIn = 0
	p.headBlinkIn = 0
}

// Step avanza dt (tiempo real transcurrido) y devuelve el nuevo estado.
// dt <= 0 solo consulta el estado actual.
func (p *Pet) Step(dt time.Duration) State {
	p.mu.Lock()
	defer p.mu.Unlock()
	if dt < 0 {
		dt = 0
	}
	// Las acciones (cuerpo/parpadeo) avanzan con el tiempo real transcurrido;
	// la física del muelle se integra con un paso máximo estable para no
	// desbordar tras suspender la app.
	actionDt := dt
	if actionDt > 0 {
		p.advanceActions(actionDt)
	}
	phys := dt
	if phys > maxStep {
		phys = maxStep
	}
	for phys > 0 {
		h := maxSubstep
		if phys < h {
			h = phys
		}
		p.sinceTap += h
		p.integrate(h.Seconds())
		phys -= h
	}
	p.settleIfResting()
	return p.stateLocked()
}

func (p *Pet) advanceActions(dt time.Duration) {
	if dt <= 0 {
		return
	}
	if p.bodyResetIn > 0 {
		if dt >= p.bodyResetIn {
			p.bodyResetIn = 0
			p.bodyAction = 1
		} else {
			p.bodyResetIn -= dt
		}
	}
	remaining := dt
	for remaining > 0 {
		if p.headAction == 2 && p.headBlinkIn > 0 {
			step := remaining
			if p.headBlinkIn < step {
				step = p.headBlinkIn
			}
			p.headBlinkIn -= step
			p.nextBlinkIn -= step
			remaining -= step
			if p.headBlinkIn <= 0 {
				p.headBlinkIn = 0
				p.headAction = 1
			}
			continue
		}
		if p.nextBlinkIn < 0 {
			p.nextBlinkIn = 0
		}
		step := remaining
		if p.nextBlinkIn < step {
			step = p.nextBlinkIn
		}
		p.nextBlinkIn -= step
		remaining -= step
		if p.nextBlinkIn <= 0 {
			p.nextBlinkIn = HeadBlinkInterval
			p.headAction = 2
			p.headBlinkIn = HeadBlinkDuration
		}
	}
}

// State devuelve la instantánea actual sin avanzar la física.
func (p *Pet) State() State {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stateLocked()
}

func (p *Pet) integrate(dt float64) {
	targetX, targetY := 1.0, 1.0
	if p.sinceTap < PressDuration {
		targetX, targetY = pressScaleX, pressScaleY
	}
	p.vScaleX += (scaleStiffness*(targetX-p.scaleX) - scaleDamping*p.vScaleX) * dt
	p.vScaleY += (scaleStiffness*(targetY-p.scaleY) - scaleDamping*p.vScaleY) * dt
	p.scaleX += p.vScaleX * dt
	p.scaleY += p.vScaleY * dt

	p.vOffX += (offsetStiff*(0-p.offX) - offsetDamping*p.vOffX) * dt
	p.vOffY += (offsetStiff*(0-p.offY) - offsetDamping*p.vOffY) * dt
	p.offX += p.vOffX * dt
	p.offY += p.vOffY * dt

	p.vRot += (angleStiff*(0-p.rot) - angleDamping*p.vRot) * dt
	p.rot += p.vRot * dt
}

func (p *Pet) settleIfResting() {
	if p.sinceTap < PressDuration {
		return
	}
	rest := math.Abs(p.scaleX-1) < restEpsilon && math.Abs(p.scaleY-1) < restEpsilon &&
		math.Abs(p.offX) < 0.05 && math.Abs(p.offY) < 0.05 && math.Abs(p.rot) < restEpsilon &&
		math.Abs(p.vScaleX) < restVelocity && math.Abs(p.vScaleY) < restVelocity &&
		math.Abs(p.vOffX) < restVelocity && math.Abs(p.vOffY) < restVelocity &&
		math.Abs(p.vRot) < restVelocity
	if !rest {
		return
	}
	p.scaleX, p.scaleY = 1, 1
	p.vScaleX, p.vScaleY = 0, 0
	p.offX, p.offY = 0, 0
	p.vOffX, p.vOffY = 0, 0
	p.rot, p.vRot = 0, 0
	p.frame = 0
	p.active = false
}

func (p *Pet) stateLocked() State {
	phase := PhaseIdle
	if p.active {
		phase = PhaseTap
	}
	return State{
		ScaleFactor:   p.scale,
		ScaleX:        p.scaleX,
		ScaleY:        p.scaleY,
		OffsetX:       p.offX,
		OffsetY:       p.offY,
		Rotation:      p.rot,
		VelocityX:     p.vOffX,
		VelocityY:     p.vOffY,
		AngularSpeed:  p.vRot,
		Frame:         p.frame,
		Frames:        p.frames,
		Phase:         phase,
		Taps:          p.taps,
		SinceTapMs:    p.sinceTap.Milliseconds(),
		Active:        p.active,
		BodyAction:    p.bodyAction,
		HeadAction:    p.headAction,
		NextBlinkInMs: p.nextBlinkIn.Milliseconds(),
	}
}

// StateAtScale devuelve una copia del estado con otro ScaleFactor sin alterar
// la física del Pet (útil para previews o cambio de densidad).
func (s State) StateAtScale(sf float64) State {
	s.ScaleFactor = ClampScaleFactor(sf)
	return s
}

// ScaledSize devuelve el tamaño en píxeles de un sprite base aplicando
// ScaleFactor (redondeo, mínimo 1 si la dimensión base es positiva).
func ScaledSize(w, h int, sf float64) (int, int) {
	s := ClampScaleFactor(sf)
	sw := int(math.Round(float64(w) * s))
	sh := int(math.Round(float64(h) * s))
	if w > 0 && sw < 1 {
		sw = 1
	}
	if h > 0 && sh < 1 {
		sh = 1
	}
	return sw, sh
}

// ScaleOffset multiplica un offset lógico del catálogo por ScaleFactor.
func ScaleOffset(x, y float64, sf float64) (float64, float64) {
	s := ClampScaleFactor(sf)
	return x * s, y * s
}

// ClampScaleFactor acota sf a [MinScale, MaxScale]; NaN/infinitos usan
// DefaultScale.
func ClampScaleFactor(sf float64) float64 {
	if math.IsNaN(sf) || math.IsInf(sf, 0) {
		return DefaultScale
	}
	if sf < MinScale {
		return MinScale
	}
	if sf > MaxScale {
		return MaxScale
	}
	return sf
}
