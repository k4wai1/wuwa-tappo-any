// Package core implementa el contador local basado en el total absoluto que
// espera el servidor (evento Socket.IO `cr` con `{num}`), con debounce y
// throttling para no saturar el socket. Es Go puro: no importa librerías
// gráficas ni de input.
package core

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	// SuccessCode es el código de éxito del sobre HTTP/ACK (API_SUCCESS_CODE).
	SuccessCode = 0
	// AuthSuccessCode es el segundo código de éxito aceptado (API_AUTH_SUCCESS_CODE).
	AuthSuccessCode = 200
	// AckCooldownCode es el ACK de `cr` rechazado por frecuencia/cooldown (80013).
	AckCooldownCode = 80013
	// AckContinueBelowCode indica un `num` inferior al total del servidor (80022).
	AckContinueBelowCode = 80022
)

const (
	// SyncInterval es el intervalo automático por defecto entre reportes `cr`
	// (60 s) para reducir peticiones.
	SyncInterval = 60 * time.Second
	// ServerCooldownFloor es el cooldown mínimo real del servidor tras un ACK
	// 80013: piso de seguridad para reintentos y sincronizaciones manuales.
	ServerCooldownFloor = 30 * time.Second
)

// Syncer abstrae el envío del total absoluto por el socket.
// Devuelve el código del ACK (`c`) o un error de transporte/protocolo.
type Syncer interface {
	Report(ctx context.Context, num int64) (code int, err error)
}

// State representa el estado del contador.
type State int

const (
	StateIdle State = iota
	StateRunning
	StateStopped
)

func (s State) String() string {
	switch s {
	case StateIdle:
		return "idle"
	case StateRunning:
		return "running"
	case StateStopped:
		return "stopped"
	default:
		return fmt.Sprintf("state(%d)", int(s))
	}
}

var (
	// ErrInvalidState indica una transición no permitida.
	ErrInvalidState = errors.New("core: transición de estado inválida")
	// ErrInvalidTapCount indica una cantidad de taps <= 0.
	ErrInvalidTapCount = errors.New("core: cantidad de taps debe ser > 0")
	// ErrInvalidTotal indica un total negativo.
	ErrInvalidTotal = errors.New("core: total del servidor no puede ser negativo")
	// ErrInvalidInterval indica un intervalo de tiempo <= 0.
	ErrInvalidInterval = errors.New("core: intervalo debe ser > 0")
	// ErrNoSyncer indica que no se configuró un Syncer para sincronizar.
	ErrNoSyncer = errors.New("core: syncer no configurado")
	// ErrAckRejected indica un ACK con código de negocio no exitoso.
	ErrAckRejected = errors.New("core: ACK rechazado por el servidor")
	// ErrAckCooldown indica el ACK 80013: reporte rechazado por frecuencia;
	// los pendientes se conservan y el reintento se difiere Cooldown.
	ErrAckCooldown = errors.New("core: ACK en cooldown")
	// ErrCooldownActive indica que el piso de cooldown local impidió enviar
	// (no se llamó al servidor). Envuelve ErrAckCooldown.
	ErrCooldownActive = fmt.Errorf("core: cooldown activo, envío diferido: %w", ErrAckCooldown)
	// ErrSessionInvalid indica un ACK con código de sesión inválida.
	ErrSessionInvalid = errors.New("core: sesión inválida")
	// ErrStaleSync indica que el ACK corresponde a una sesión/total ya reemplazado.
	ErrStaleSync = errors.New("core: ACK obsoleto")
)

// IsSuccessCode indica si un código de API/ACK es de éxito (0 o 200).
func IsSuccessCode(code int) bool {
	return code == SuccessCode || code == AuthSuccessCode
}

// IsSessionInvalidCode indica códigos que invalidan la sesión (10002, 10003, 10024).
func IsSessionInvalidCode(code int) bool {
	return code == 10002 || code == 10003 || code == 10024
}

// IsAckCooldownCode indica el rechazo silencioso por frecuencia (80013).
func IsAckCooldownCode(code int) bool { return code == AckCooldownCode }

// IsAckBelowServerTotalCode indica que el num reportado es menor que el total
// actual del servidor (80022).
func IsAckBelowServerTotalCode(code int) bool { return code == AckContinueBelowCode }

// Options controla el debounce/throttling de Run. Los valores cero usan los
// valores por defecto (debounce 500 ms, mínimo y máximo 60 s entre envíos,
// piso de cooldown 30 s para ACK 80013).
type Options struct {
	Debounce     time.Duration
	MinInterval  time.Duration
	MaxInterval  time.Duration
	Cooldown     time.Duration
	FlushTimeout time.Duration
}

// DefaultOptions devuelve una configuración conservadora para el socket.
// El servidor rechaza con 80013 los reportes demasiado frecuentes: se reporta
// cada 60 s y se difiere el reintento tras 80013 el piso de 30 s del servidor.
func DefaultOptions() Options {
	return Options{
		Debounce:     500 * time.Millisecond,
		MinInterval:  SyncInterval,
		MaxInterval:  SyncInterval,
		Cooldown:     ServerCooldownFloor,
		FlushTimeout: 10 * time.Second,
	}
}

func (o Options) normalized() Options {
	d := DefaultOptions()
	if o.Debounce > 0 {
		d.Debounce = o.Debounce
	}
	if o.MinInterval > 0 {
		d.MinInterval = o.MinInterval
	}
	if o.MaxInterval > 0 {
		d.MaxInterval = o.MaxInterval
	}
	if o.Cooldown > 0 {
		d.Cooldown = o.Cooldown
	}
	if o.FlushTimeout > 0 {
		d.FlushTimeout = o.FlushTimeout
	}
	if d.MaxInterval < d.Debounce {
		d.MaxInterval = d.Debounce
	}
	return d
}

// Stats es una foto consistente del estado del contador.
type Stats struct {
	State       State
	ServerTotal int64
	Pending     int64
	// LocalTotal es el contador visible monotónico: nunca retrocede por ACK,
	// error, cooldown ni una corrección del servidor a la baja.
	LocalTotal int64
	// TotalClickCount es el acumulado monotónico (alias de LocalTotal).
	TotalClickCount int64
	// TotalClickConsume son los clics ya gastados (cofres) conocidos.
	TotalClickConsume int64
	// AvailableClicks = TotalClickCount - TotalClickConsume (nunca negativo):
	// clics gastables para abrir cofres.
	AvailableClicks int64
	LastAckCode     int
	HasAck          bool
	LastSync        time.Time
	LastError       string
	SyncedReports   int64
	// CooldownRemainingMs es el tiempo restante del cooldown de 80013 (~30 s)
	// o 0 si no hay cooldown activo para la revisión actual.
	CooldownRemainingMs int64
}

// Engine acumula taps locales y sincroniza el total absoluto.
// Toda su API es segura para uso concurrente.
type Engine struct {
	mu        sync.Mutex
	flushMu   sync.Mutex
	state     State
	syncer    Syncer
	opts      Options
	server    int64
	pending   int64
	highWater int64
	consume   int64
	epoch     uint64
	lastAck   int
	hasAck    bool
	lastSync  time.Time
	lastErr   error
	reports   int64

	cooldownUntil time.Time
	cooldownEpoch uint64

	notify chan struct{}
}

// NewEngine crea un motor en estado Idle con las opciones indicadas.
// Los campos cero de opts se sustituyen por DefaultOptions().
func NewEngine(syncer Syncer, opts Options) *Engine {
	return &Engine{
		state:  StateIdle,
		syncer: syncer,
		opts:   opts.normalized(),
		notify: make(chan struct{}, 1),
	}
}

// Start pasa de Idle/Stopped a Running.
func (e *Engine) Start() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state == StateRunning {
		return fmt.Errorf("%w: ya está en %s", ErrInvalidState, e.state)
	}
	e.state = StateRunning
	return nil
}

// Stop pasa de Running a Stopped. No descarta taps pendientes.
func (e *Engine) Stop() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.state != StateRunning {
		return fmt.Errorf("%w: no se puede parar desde %s", ErrInvalidState, e.state)
	}
	e.state = StateStopped
	return nil
}

// SetServerTotal fija el total autoritativo del servidor (p. ej. el recibido
// de `user/me`). Los taps locales pendientes se conservan y se suman al total
// absoluto en el próximo sync. Invalida cualquier sync en vuelo. El contador
// visible es monotónico: una corrección a la baja no lo reduce.
func (e *Engine) SetServerTotal(total int64) error {
	if total < 0 {
		return ErrInvalidTotal
	}
	e.mu.Lock()
	e.server = total
	if total > e.highWater {
		e.highWater = total
	}
	e.epoch++
	e.mu.Unlock()
	select {
	case e.notify <- struct{}{}:
	default:
	}
	return nil
}

// SetClickConsume fija los clics ya gastados (total_click_consume de user/me).
func (e *Engine) SetClickConsume(n int64) {
	if n < 0 {
		n = 0
	}
	e.mu.Lock()
	e.consume = n
	e.mu.Unlock()
}

// AddLocalTaps registra n taps locales. Solo acepta taps en estado Running.
func (e *Engine) AddLocalTaps(n int64) error {
	if n <= 0 {
		return ErrInvalidTapCount
	}
	e.mu.Lock()
	if e.state != StateRunning {
		state := e.state
		e.mu.Unlock()
		return fmt.Errorf("%w: no se aceptan taps en %s", ErrInvalidState, state)
	}
	e.pending += n
	e.highWater += n
	e.mu.Unlock()
	select {
	case e.notify <- struct{}{}:
	default:
	}
	return nil
}

// AddTap es un alias de AddLocalTaps(1).
func (e *Engine) AddTap() error { return e.AddLocalTaps(1) }

func (e *Engine) epochNow() uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.epoch
}

// PendingSync devuelve los taps locales aún no confirmados por el servidor.
func (e *Engine) PendingSync() int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pending
}

// NextTotal devuelve el total absoluto que se enviaría ahora mismo en `cr`.
// ok es false si no hay taps pendientes (no hace falta sincronizar).
func (e *Engine) NextTotal() (num int64, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pending == 0 {
		return 0, false
	}
	return e.server + e.pending, true
}

// Stats devuelve una foto del contador.
func (e *Engine) Stats() Stats {
	e.mu.Lock()
	defer e.mu.Unlock()
	visible := e.server + e.pending
	if e.highWater > visible {
		visible = e.highWater
	}
	avail := visible - e.consume
	if avail < 0 {
		avail = 0
	}
	s := Stats{
		State:             e.state,
		ServerTotal:       e.server,
		Pending:           e.pending,
		LocalTotal:        visible,
		TotalClickCount:   visible,
		TotalClickConsume: e.consume,
		AvailableClicks:   avail,
		LastAckCode:       e.lastAck,
		HasAck:            e.hasAck,
		LastSync:          e.lastSync,
		SyncedReports:     e.reports,
	}
	if e.lastErr != nil {
		s.LastError = e.lastErr.Error()
	}
	if !e.cooldownUntil.IsZero() && e.cooldownEpoch == e.epoch {
		if rem := time.Until(e.cooldownUntil); rem > 0 {
			s.CooldownRemainingMs = rem.Milliseconds()
		}
	}
	return s
}

// Flush envía el total absoluto (serverTotal + pending) una sola vez.
// Un ACK con código 0/200 confirma el envío: serverTotal pasa a ser num y se
// descuenta el delta enviado (los taps añadidos durante el vuelo se conservan).
// Cualquier otro código deja el pendiente intacto y devuelve ErrAckRejected o
// ErrSessionInvalid. Si el piso de cooldown local sigue activo no se llama al
// servidor y devuelve ErrCooldownActive (envolviendo ErrAckCooldown).
// El contador visible nunca retrocede: el ACK solo confirma hacia delante.
// Devuelve el total enviado si tuvo éxito.
func (e *Engine) Flush(ctx context.Context) (int64, error) {
	e.flushMu.Lock()
	defer e.flushMu.Unlock()

	e.mu.Lock()
	if e.pending == 0 {
		e.mu.Unlock()
		return 0, nil
	}
	if e.syncer == nil {
		e.mu.Unlock()
		return 0, ErrNoSyncer
	}
	if !e.cooldownUntil.IsZero() && e.cooldownEpoch == e.epoch && time.Now().Before(e.cooldownUntil) {
		rem := time.Until(e.cooldownUntil).Milliseconds()
		e.mu.Unlock()
		return 0, fmt.Errorf("%w: code %d (%d ms)", ErrCooldownActive, AckCooldownCode, rem)
	}
	sentDelta := e.pending
	base := e.server
	sentNum := base + sentDelta
	epoch := e.epoch
	syncer := e.syncer
	e.mu.Unlock()

	code, err := syncer.Report(ctx, sentNum)

	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.lastErr = err
		return 0, err
	}
	if epoch != e.epoch {
		e.lastErr = ErrStaleSync
		return 0, ErrStaleSync
	}
	e.lastAck = code
	e.hasAck = true
	e.lastSync = time.Now()
	if IsSuccessCode(code) {
		// Aplicar el ACK por código: el servidor confirma exactamente sentNum.
		// Solo avanza: nunca reduce server/highWater por debajo de lo logrado.
		if sentNum > e.server {
			e.server = sentNum
		}
		if sentNum > e.highWater {
			e.highWater = sentNum
		}
		e.pending -= sentDelta
		if e.pending < 0 {
			e.pending = 0
		}
		e.lastErr = nil
		e.reports++
		e.cooldownUntil = time.Time{}
		e.cooldownEpoch = 0
		return sentNum, nil
	}
	if IsAckCooldownCode(code) {
		// 80013 es rechazo silencioso por frecuencia: no toca total ni
		// pendientes; Run difiere el reintento Cooldown.
		e.lastErr = nil
		e.cooldownUntil = time.Now().Add(e.opts.Cooldown)
		e.cooldownEpoch = epoch
		return 0, fmt.Errorf("%w: code %d", ErrAckCooldown, code)
	}
	if IsSessionInvalidCode(code) {
		e.lastErr = fmt.Errorf("%w: code %d", ErrSessionInvalid, code)
		return 0, e.lastErr
	}
	e.lastErr = fmt.Errorf("%w: code %d", ErrAckRejected, code)
	return 0, e.lastErr
}

// Run sincroniza automáticamente con debounce/throttling hasta que ctx se
// cancele. Agrupa ráfagas de taps, respeta el intervalo mínimo entre envíos y
// fuerza un envío como máximo cada MaxInterval mientras haya pendientes.
// Al cancelar hace un último intento de flush con timeout corto.
func (e *Engine) Run(ctx context.Context) error {
	o := e.opts
	var (
		timer      *time.Timer
		timerC     <-chan time.Time
		firstDirty time.Time
		lastDirty  time.Time
		lastSent   time.Time
		pauseUntil time.Time
		pauseEpoch uint64
	)
	stopTimer := func() {
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer = nil
			timerC = nil
		}
	}
	defer stopTimer()

	reschedule := func() {
		stopTimer()
		e.mu.Lock()
		pending := e.pending
		epoch := e.epoch
		e.mu.Unlock()
		if pending == 0 {
			firstDirty = time.Time{}
			lastDirty = time.Time{}
			return
		}
		if !pauseUntil.IsZero() && pauseEpoch != epoch {
			// La revisión cambió (nuevo total del servidor): el cooldown
			// anterior ya no aplica.
			pauseUntil = time.Time{}
		}
		now := time.Now()
		if firstDirty.IsZero() {
			firstDirty = now
		}
		if lastDirty.IsZero() {
			lastDirty = now
		}
		due := lastDirty.Add(o.Debounce)
		if !lastSent.IsZero() {
			if earliest := lastSent.Add(o.MinInterval); earliest.After(due) {
				due = earliest
			}
		}
		if maxDue := firstDirty.Add(o.MaxInterval); due.After(maxDue) {
			due = maxDue
			if !lastSent.IsZero() {
				if earliest := lastSent.Add(o.MinInterval); earliest.After(due) {
					due = earliest
				}
			}
		}
		if !pauseUntil.IsZero() && pauseEpoch == epoch && pauseUntil.After(due) {
			due = pauseUntil
		}
		wait := time.Until(due)
		if wait < 0 {
			wait = 0
		}
		timer = time.NewTimer(wait)
		timerC = timer.C
	}

	for {
		e.mu.Lock()
		hasPending := e.pending > 0
		e.mu.Unlock()
		if hasPending && timerC == nil {
			reschedule()
		}
		select {
		case <-ctx.Done():
			stopTimer()
			flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, _ = e.Flush(flushCtx)
			cancel()
			return nil
		case <-e.notify:
			e.mu.Lock()
			hasPending = e.pending > 0
			e.mu.Unlock()
			if hasPending {
				now := time.Now()
				if firstDirty.IsZero() {
					firstDirty = now
				}
				lastDirty = now
				reschedule()
			}
		case <-timerC:
			timer = nil
			timerC = nil
			flushCtx, cancel := context.WithTimeout(ctx, o.FlushTimeout)
			_, err := e.Flush(flushCtx)
			cancel()
			lastSent = time.Now()
			switch {
			case errors.Is(err, ErrAckCooldown):
				// Reintento diferido Cooldown solo si la revisión no cambia.
				pauseUntil = lastSent.Add(o.Cooldown)
				pauseEpoch = e.epochNow()
				firstDirty = lastSent
				lastDirty = lastSent
			case err != nil && ctx.Err() == nil:
				// Reintento tras MinInterval/debounce manteniendo pendiente.
				pauseUntil = time.Time{}
				firstDirty = lastSent
				lastDirty = lastSent
			case err == nil:
				pauseUntil = time.Time{}
				firstDirty = lastSent
				lastDirty = lastSent
			default:
				pauseUntil = time.Time{}
			}
			if e.PendingSync() > 0 {
				reschedule()
			} else {
				firstDirty = time.Time{}
				lastDirty = time.Time{}
			}
		}
	}
}
