package core

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type reportCall struct {
	num  int64
	code int
}

type fakeSyncer struct {
	mu       sync.Mutex
	sent     []int64
	codes    []int
	code     int
	codeSeq  []int
	failNext error
	onCall   func()
}

func (f *fakeSyncer) Report(_ context.Context, num int64) (int, error) {
	f.mu.Lock()
	f.sent = append(f.sent, num)
	if f.failNext != nil {
		err := f.failNext
		f.failNext = nil
		f.mu.Unlock()
		return 0, err
	}
	code := f.code
	if len(f.codeSeq) > 0 {
		code = f.codeSeq[0]
		f.codeSeq = f.codeSeq[1:]
	}
	f.codes = append(f.codes, code)
	cb := f.onCall
	f.mu.Unlock()
	if cb != nil {
		cb()
	}
	return code, nil
}

func (f *fakeSyncer) snapshot() ([]int64, []int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int64(nil), f.sent...), append([]int(nil), f.codes...)
}

func startedEngine(t *testing.T, syncer Syncer, opts Options) *Engine {
	t.Helper()
	e := NewEngine(syncer, opts)
	if err := e.Start(); err != nil {
		t.Fatalf("Start() error: %v", err)
	}
	return e
}

func TestStateMachine(t *testing.T) {
	e := NewEngine(&fakeSyncer{}, Options{})
	if e.Stats().State != StateIdle {
		t.Fatalf("estado inicial = %v, quiero idle", e.Stats().State)
	}
	if err := e.AddLocalTaps(1); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("AddLocalTaps en idle err = %v", err)
	}
	if err := e.Stop(); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("Stop en idle err = %v", err)
	}
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	if err := e.Start(); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("Start doble err = %v", err)
	}
	if err := e.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := e.AddLocalTaps(1); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("AddLocalTaps en stopped err = %v", err)
	}
}

func TestSetServerTotalAndLocalTaps(t *testing.T) {
	e := startedEngine(t, &fakeSyncer{}, Options{})
	if err := e.SetServerTotal(-1); !errors.Is(err, ErrInvalidTotal) {
		t.Fatalf("SetServerTotal(-1) err = %v", err)
	}
	if err := e.SetServerTotal(100); err != nil {
		t.Fatal(err)
	}
	for _, n := range []int64{0, -5} {
		if err := e.AddLocalTaps(n); !errors.Is(err, ErrInvalidTapCount) {
			t.Fatalf("AddLocalTaps(%d) err = %v", n, err)
		}
	}
	if err := e.AddLocalTaps(7); err != nil {
		t.Fatal(err)
	}
	if got := e.PendingSync(); got != 7 {
		t.Fatalf("PendingSync = %d, quiero 7", got)
	}
	num, ok := e.NextTotal()
	if !ok || num != 107 {
		t.Fatalf("NextTotal = (%d,%v), quiero (107,true)", num, ok)
	}
	st := e.Stats()
	if st.ServerTotal != 100 || st.Pending != 7 || st.LocalTotal != 107 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestFlushSendsAbsoluteTotal(t *testing.T) {
	for _, code := range []int{0, 200} {
		f := &fakeSyncer{code: code}
		e := startedEngine(t, f, Options{})
		if err := e.SetServerTotal(1000); err != nil {
			t.Fatal(err)
		}
		if err := e.AddLocalTaps(23); err != nil {
			t.Fatal(err)
		}
		// Añadir otro tap: el sync debe mandar 1024 absoluto, no 24.
		if err := e.AddLocalTaps(1); err != nil {
			t.Fatal(err)
		}
		sent, err := e.Flush(context.Background())
		if err != nil {
			t.Fatalf("Flush code %d error: %v", code, err)
		}
		if sent != 1024 {
			t.Fatalf("Flush devolvió %d, quiero 1024", sent)
		}
		sentCalls, _ := f.snapshot()
		if len(sentCalls) != 1 || sentCalls[0] != 1024 {
			t.Fatalf("Report recibió %v, quiero [1024]", sentCalls)
		}
		st := e.Stats()
		if st.ServerTotal != 1024 || st.Pending != 0 || st.LocalTotal != 1024 {
			t.Fatalf("stats tras ACK %d: %+v", code, st)
		}
		if !st.HasAck || st.LastAckCode != code || st.SyncedReports != 1 {
			t.Fatalf("ACK no registrado: %+v", st)
		}
		if _, ok := e.NextTotal(); ok {
			t.Fatal("NextTotal debió ser false sin pendientes")
		}
	}
}

func TestAckRejectedKeepsPending(t *testing.T) {
	for _, tc := range []struct {
		code int
		want error
	}{
		{code: 40001, want: ErrAckRejected},
		{code: 10002, want: ErrSessionInvalid},
		{code: 10003, want: ErrSessionInvalid},
		{code: 10024, want: ErrSessionInvalid},
	} {
		f := &fakeSyncer{code: tc.code}
		e := startedEngine(t, f, Options{})
		_ = e.SetServerTotal(50)
		_ = e.AddLocalTaps(5)
		if _, err := e.Flush(context.Background()); !errors.Is(err, tc.want) {
			t.Fatalf("code %d: err = %v, quiero %v", tc.code, err, tc.want)
		}
		st := e.Stats()
		if st.ServerTotal != 50 || st.Pending != 5 || st.LastError == "" {
			t.Fatalf("code %d: estado tras rechazo = %+v", tc.code, st)
		}
	}
}

func TestTransportErrorKeepsPendingForRetry(t *testing.T) {
	f := &fakeSyncer{failNext: errors.New("sin red")}
	e := startedEngine(t, f, Options{})
	_ = e.SetServerTotal(10)
	_ = e.AddLocalTaps(4)
	if _, err := e.Flush(context.Background()); err == nil {
		t.Fatal("Flush debió fallar por transporte")
	}
	if st := e.Stats(); st.Pending != 4 || st.ServerTotal != 10 {
		t.Fatalf("estado tras fallo = %+v", st)
	}
	if _, err := e.Flush(context.Background()); err != nil {
		t.Fatalf("reintento error: %v", err)
	}
	st := e.Stats()
	if st.Pending != 0 || st.ServerTotal != 14 || st.LastError != "" {
		t.Fatalf("estado tras reintento = %+v", st)
	}
	calls, _ := f.snapshot()
	if len(calls) != 2 || calls[0] != 14 || calls[1] != 14 {
		t.Fatalf("envíos = %v, quiero [14 14]", calls)
	}
}

func TestTapsDuringFlightArePreserved(t *testing.T) {
	var e *Engine
	f := &fakeSyncer{code: 0, onCall: func() {
		// Simula taps llegando mientras el ACK está en vuelo.
		_ = e.AddLocalTaps(3)
	}}
	e = startedEngine(t, f, Options{})
	_ = e.SetServerTotal(100)
	_ = e.AddLocalTaps(2)
	if _, err := e.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	st := e.Stats()
	if st.ServerTotal != 102 || st.Pending != 3 || st.LocalTotal != 105 {
		t.Fatalf("estado = %+v, quiero server=102 pending=3 total=105", st)
	}
	if _, err := e.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls, _ := f.snapshot()
	if len(calls) != 2 || calls[0] != 102 || calls[1] != 105 {
		t.Fatalf("envíos = %v, quiero [102 105]", calls)
	}
}

func TestStaleAckAfterSetServerTotal(t *testing.T) {
	var e *Engine
	f := &fakeSyncer{code: 0, onCall: func() { _ = e.SetServerTotal(500) }}
	e = startedEngine(t, f, Options{})
	_ = e.SetServerTotal(100)
	_ = e.AddLocalTaps(2)
	if _, err := e.Flush(context.Background()); !errors.Is(err, ErrStaleSync) {
		t.Fatalf("err = %v, quiero ErrStaleSync", err)
	}
	st := e.Stats()
	if st.ServerTotal != 500 || st.Pending != 2 {
		t.Fatalf("estado = %+v", st)
	}
}

func TestFlushEmptyIsNoop(t *testing.T) {
	f := &fakeSyncer{}
	e := startedEngine(t, f, Options{})
	sent, err := e.Flush(context.Background())
	if err != nil || sent != 0 {
		t.Fatalf("Flush vacío = (%d,%v)", sent, err)
	}
	if calls, _ := f.snapshot(); len(calls) != 0 {
		t.Fatalf("no debió llamar al syncer: %v", calls)
	}
}

func TestFlushWithoutSyncer(t *testing.T) {
	e := startedEngine(t, nil, Options{})
	_ = e.AddLocalTaps(1)
	if _, err := e.Flush(context.Background()); !errors.Is(err, ErrNoSyncer) {
		t.Fatalf("err = %v, quiero ErrNoSyncer", err)
	}
}

func TestRunDebouncesBurstAndRetries(t *testing.T) {
	f := &fakeSyncer{failNext: errors.New("temporal")}
	e := startedEngine(t, f, Options{
		Debounce:     15 * time.Millisecond,
		MinInterval:  25 * time.Millisecond,
		MaxInterval:  100 * time.Millisecond,
		FlushTimeout: 200 * time.Millisecond,
	})
	// Con el primer envío fallido, el motor debe reintentar y confirmar.
	_ = e.SetServerTotal(20)
	_ = e.AddLocalTaps(2)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()

	deadline := time.After(2 * time.Second)
	for {
		if e.Stats().ServerTotal == 22 {
			break
		}
		select {
		case <-deadline:
			cancel()
			t.Fatalf("Run no sincronizó tras reintento: %+v", e.Stats())
		case <-time.After(5 * time.Millisecond):
		}
	}

	// Ráfaga: varios taps deben agruparse en un único envío absoluto.
	_ = e.AddLocalTaps(1)
	_ = e.AddLocalTaps(1)
	_ = e.AddLocalTaps(1)
	deadline = time.After(2 * time.Second)
	for {
		if e.Stats().ServerTotal == 25 && e.Stats().Pending == 0 {
			break
		}
		select {
		case <-deadline:
			cancel()
			t.Fatalf("Run no confirmó la ráfaga: %+v", e.Stats())
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run no terminó tras cancelar")
	}
	calls, _ := f.snapshot()
	if len(calls) != 3 {
		t.Fatalf("envíos = %v, quiero 3 llamadas (fallo+éxito+ráfaga)", calls)
	}
	if calls[0] != 22 || calls[1] != 22 || calls[2] != 25 {
		t.Fatalf("envíos = %v, quiero [22 22 25]", calls)
	}
}

func TestRunFlushesOnCancel(t *testing.T) {
	f := &fakeSyncer{code: 200}
	e := startedEngine(t, f, Options{Debounce: time.Hour, MinInterval: time.Hour, MaxInterval: time.Hour})
	_ = e.SetServerTotal(1)
	_ = e.AddLocalTaps(4)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()
	time.Sleep(10 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run no terminó")
	}
	if st := e.Stats(); st.ServerTotal != 5 || st.Pending != 0 {
		t.Fatalf("estado final = %+v", st)
	}
}

func TestConcurrentTapsAndFlush(t *testing.T) {
	f := &fakeSyncer{code: 0}
	e := startedEngine(t, f, Options{Debounce: time.Hour, MinInterval: time.Hour, MaxInterval: time.Hour})
	_ = e.SetServerTotal(100)
	var wg sync.WaitGroup
	const producers = 4
	const tapsEach = 250
	for i := 0; i < producers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < tapsEach; j++ {
				if err := e.AddLocalTaps(1); err != nil {
					t.Errorf("AddLocalTaps: %v", err)
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 25; i++ {
			if _, err := e.Flush(context.Background()); err != nil {
				t.Errorf("Flush: %v", err)
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	wg.Wait()
	for e.PendingSync() > 0 {
		if _, err := e.Flush(context.Background()); err != nil {
			t.Fatalf("Flush final: %v", err)
		}
	}
	want := int64(100 + producers*tapsEach)
	st := e.Stats()
	if st.ServerTotal != want || st.LocalTotal != want || st.Pending != 0 {
		t.Fatalf("stats = %+v, quiero total %d", st, want)
	}
}

func TestAck80013CooldownKeepsPendingSilently(t *testing.T) {
	f := &fakeSyncer{code: 80013}
	e := startedEngine(t, f, Options{})
	_ = e.SetServerTotal(50)
	_ = e.AddLocalTaps(5)
	if _, err := e.Flush(context.Background()); !errors.Is(err, ErrAckCooldown) {
		t.Fatalf("err = %v, quiero ErrAckCooldown", err)
	}
	st := e.Stats()
	if st.ServerTotal != 50 || st.Pending != 5 || st.LocalTotal != 55 {
		t.Fatalf("estado tras 80013 = %+v", st)
	}
	if !st.HasAck || st.LastAckCode != 80013 || st.LastError != "" || st.SyncedReports != 0 {
		t.Fatalf("ACK 80013 debe ser silencioso: %+v", st)
	}
	if st.CooldownRemainingMs <= 0 || st.CooldownRemainingMs > 30_000 {
		t.Fatalf("cooldown restante = %d", st.CooldownRemainingMs)
	}
	// Una nueva revisión (nuevo total del servidor) invalida el cooldown.
	_ = e.SetServerTotal(60)
	if st := e.Stats(); st.CooldownRemainingMs != 0 {
		t.Fatalf("cooldown tras nueva revisión = %d", st.CooldownRemainingMs)
	}
}

func TestDefaultOptionsRespectServerCooldown(t *testing.T) {
	o := DefaultOptions()
	if o.MinInterval != 60*time.Second || o.MaxInterval != 60*time.Second {
		t.Fatalf("DefaultOptions debe sincronizar cada 60 s: %+v", o)
	}
	if o.Cooldown != 30*time.Second {
		t.Fatalf("cooldown debe ser el piso del servidor (30 s): %+v", o)
	}
	if SyncInterval != time.Minute || ServerCooldownFloor != 30*time.Second {
		t.Fatalf("constantes = %v/%v", SyncInterval, ServerCooldownFloor)
	}
	if !IsAckCooldownCode(80013) || !IsAckBelowServerTotalCode(80022) {
		t.Fatal("códigos de ACK esperados no reconocidos")
	}
}

func TestCounterMonotonicOn80013(t *testing.T) {
	f := &fakeSyncer{code: 80013}
	e := startedEngine(t, f, Options{})
	_ = e.SetServerTotal(50)
	_ = e.AddLocalTaps(5)
	before := e.Stats()
	if before.LocalTotal != 55 || before.TotalClickCount != 55 {
		t.Fatalf("contador antes = %+v", before)
	}
	if _, err := e.Flush(context.Background()); !errors.Is(err, ErrAckCooldown) {
		t.Fatalf("err = %v, quiero ErrAckCooldown", err)
	}
	after := e.Stats()
	if after.LocalTotal < before.LocalTotal {
		t.Fatalf("el contador retrocedió tras 80013: %d < %d", after.LocalTotal, before.LocalTotal)
	}
	// El piso de cooldown evita llamar al servidor antes de tiempo.
	callsBefore, _ := f.snapshot()
	_, err := e.Flush(context.Background())
	if !errors.Is(err, ErrCooldownActive) {
		t.Fatalf("err = %v, quiero ErrCooldownActive", err)
	}
	if !errors.Is(err, ErrAckCooldown) {
		t.Fatalf("ErrCooldownActive debe envolver ErrAckCooldown: %v", err)
	}
	callsAfter, _ := f.snapshot()
	if len(callsAfter) != len(callsBefore) {
		t.Fatalf("no debió llamar al servidor durante el cooldown: %v", callsAfter)
	}
}

func TestCounterMonotonicOnServerCorrection(t *testing.T) {
	e := startedEngine(t, &fakeSyncer{}, Options{})
	_ = e.SetServerTotal(1000)
	_ = e.AddLocalTaps(10)
	if got := e.Stats().LocalTotal; got != 1010 {
		t.Fatalf("total = %d, quiero 1010", got)
	}
	// Corrección a la baja del servidor: el visible nunca retrocede.
	_ = e.SetServerTotal(900)
	st := e.Stats()
	if st.ServerTotal != 900 {
		t.Fatalf("server = %d, quiero 900", st.ServerTotal)
	}
	if st.LocalTotal < 1010 {
		t.Fatalf("el contador retrocedió con corrección del servidor: %d", st.LocalTotal)
	}
}

func TestAvailableClicksSeparatedFromTotal(t *testing.T) {
	e := startedEngine(t, &fakeSyncer{}, Options{})
	_ = e.SetServerTotal(1200)
	e.SetClickConsume(300)
	st := e.Stats()
	if st.TotalClickCount != 1200 || st.TotalClickConsume != 300 || st.AvailableClicks != 900 {
		t.Fatalf("stats = %+v", st)
	}
	_ = e.AddLocalTaps(50)
	st = e.Stats()
	if st.TotalClickCount != 1250 || st.AvailableClicks != 950 {
		t.Fatalf("stats tras taps = %+v", st)
	}
	e.SetClickConsume(1300)
	if st := e.Stats(); st.AvailableClicks != 0 {
		t.Fatalf("available no puede ser negativo: %+v", st)
	}
}

func TestConfirmationNeverLowersCounter(t *testing.T) {
	// Taps que llegan durante el vuelo del ACK: la confirmación no los pierde
	// y el contador visible nunca baja.
	var e *Engine
	f := &fakeSyncer{code: 0, onCall: func() { _ = e.AddLocalTaps(5) }}
	e = startedEngine(t, f, Options{})
	_ = e.SetServerTotal(500)
	_ = e.AddLocalTaps(2)
	before := e.Stats().LocalTotal
	if _, err := e.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	after := e.Stats()
	if after.LocalTotal < before {
		t.Fatalf("el ACK bajó el contador: %d < %d", after.LocalTotal, before)
	}
	if after.LocalTotal != 507 || after.Pending != 5 {
		t.Fatalf("estado tras ACK = %+v, quiero total 507 pending 5", after)
	}
}

func TestInFlightTapsPreservedAcross80013(t *testing.T) {
	var e *Engine
	f := &fakeSyncer{code: 80013, onCall: func() { _ = e.AddLocalTaps(4) }}
	e = startedEngine(t, f, Options{})
	_ = e.SetServerTotal(100)
	_ = e.AddLocalTaps(1)
	before := e.Stats().LocalTotal
	if _, err := e.Flush(context.Background()); !errors.Is(err, ErrAckCooldown) {
		t.Fatalf("err = %v", err)
	}
	st := e.Stats()
	if st.Pending != 5 {
		t.Fatalf("taps en vuelo perdidos: %+v", st)
	}
	if st.LocalTotal < before {
		t.Fatalf("contador retrocedió: %d < %d", st.LocalTotal, before)
	}
}

func TestRunDefersRetryAfter80013AndRespectsRevision(t *testing.T) {
	f := &fakeSyncer{codeSeq: []int{80013, 0}}
	e := startedEngine(t, f, Options{
		Debounce:     5 * time.Millisecond,
		MinInterval:  5 * time.Millisecond,
		MaxInterval:  5 * time.Millisecond,
		Cooldown:     60 * time.Millisecond,
		FlushTimeout: 200 * time.Millisecond,
	})
	_ = e.SetServerTotal(20)
	_ = e.AddLocalTaps(2)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()

	// Primer envío: 80013. No debe reintentar antes del cooldown.
	deadline := time.After(time.Second)
	for {
		st := e.Stats()
		if st.HasAck && st.LastAckCode == 80013 {
			break
		}
		select {
		case <-deadline:
			cancel()
			t.Fatalf("no se recibió ACK 80013: %+v", st)
		case <-time.After(2 * time.Millisecond):
		}
	}
	firstAck := time.Now()
	// Espera al reintento exitoso; debe tardar al menos ~Cooldown.
	for {
		if e.Stats().ServerTotal == 22 && e.Stats().Pending == 0 {
			break
		}
		select {
		case <-time.After(time.Second):
			cancel()
			t.Fatalf("no reintentó tras cooldown: %+v", e.Stats())
		default:
		}
	}
	if elapsed := time.Since(firstAck); elapsed < 50*time.Millisecond {
		cancel()
		t.Fatalf("reintentó demasiado pronto: %v", elapsed)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run no terminó")
	}
	calls, codes := f.snapshot()
	if len(calls) != 2 || calls[0] != 22 || calls[1] != 22 || codes[0] != 80013 || codes[1] != 0 {
		t.Fatalf("envíos = %v codes=%v", calls, codes)
	}
}

func TestRun80013RetryDiscardedWhenRevisionChanges(t *testing.T) {
	f := &fakeSyncer{codeSeq: []int{80013, 0}}
	e := startedEngine(t, f, Options{
		Debounce:     5 * time.Millisecond,
		MinInterval:  5 * time.Millisecond,
		MaxInterval:  5 * time.Millisecond,
		Cooldown:     5 * time.Second,
		FlushTimeout: 200 * time.Millisecond,
	})
	_ = e.SetServerTotal(20)
	_ = e.AddLocalTaps(2)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()

	deadline := time.After(time.Second)
	for !e.Stats().HasAck {
		select {
		case <-deadline:
			cancel()
			t.Fatalf("sin ACK inicial: %+v", e.Stats())
		case <-time.After(2 * time.Millisecond):
		}
	}
	if e.Stats().LastAckCode != 80013 {
		cancel()
		t.Fatalf("ACK inicial = %+v", e.Stats())
	}
	// Nueva revisión: invalida el cooldown de 5 s y debe reintentar enseguida.
	if err := e.SetServerTotal(30); err != nil {
		cancel()
		t.Fatal(err)
	}
	deadline = time.After(500 * time.Millisecond)
	for {
		st := e.Stats()
		if st.ServerTotal == 32 && st.Pending == 0 {
			break
		}
		select {
		case <-deadline:
			cancel()
			t.Fatalf("no reintentó con nueva revisión: %+v", st)
		case <-time.After(2 * time.Millisecond):
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run no terminó")
	}
	calls, _ := f.snapshot()
	if len(calls) < 2 || calls[0] != 22 || calls[1] != 32 {
		t.Fatalf("envíos = %v, quiero [22 32]", calls)
	}
}
