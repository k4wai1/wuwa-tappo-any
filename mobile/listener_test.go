package mobile

import (
	"sync"
	"testing"
	"time"
)

// recordingListener guarda lo recibido y puede tardar a propósito en cada
// callback (para probar que el emisor no se bloquea).
type recordingListener struct {
	mu       sync.Mutex
	counters []int64
	chests   int
	loadouts []int64
	delay    time.Duration
}

func (r *recordingListener) OnCounterChanged(total int64) {
	if r.delay > 0 {
		time.Sleep(r.delay)
	}
	r.mu.Lock()
	r.counters = append(r.counters, total)
	r.mu.Unlock()
}

func (r *recordingListener) OnChestChanged(leftReady bool, leftWaitMs, leftMissing int64, rightReady bool, rightWaitMs, rightMissing int64) {
	if r.delay > 0 {
		time.Sleep(r.delay)
	}
	r.mu.Lock()
	r.chests++
	r.mu.Unlock()
}

func (r *recordingListener) OnLoadoutChanged(version int64) {
	if r.delay > 0 {
		time.Sleep(r.delay)
	}
	r.mu.Lock()
	r.loadouts = append(r.loadouts, version)
	r.mu.Unlock()
}

func (r *recordingListener) snapshot() ([]int64, int, []int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int64(nil), r.counters...), r.chests, append([]int64(nil), r.loadouts...)
}

// resetQueue limpia la cola global entre tests.
func resetQueue(t *testing.T) {
	t.Helper()
	old := queue
	queue = newListenerQueue()
	SetStateListener(nil)
	t.Cleanup(func() {
		SetStateListener(nil)
		queue = old
	})
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("condición no alcanzada en 2 s")
}

func TestStateListenerReceivesCounterAndLoadout(t *testing.T) {
	resetQueue(t)
	rec := &recordingListener{}
	SetStateListener(rec)

	emitCounter(42)
	emitLoadout(7)

	waitFor(t, func() bool {
		counters, _, loadouts := rec.snapshot()
		return len(counters) == 1 && counters[0] == 42 && len(loadouts) == 1 && loadouts[0] == 7
	})
}

func TestStateListenerSlowDoesNotBlockEmitter(t *testing.T) {
	resetQueue(t)
	rec := &recordingListener{delay: 500 * time.Millisecond}
	SetStateListener(rec)

	start := time.Now()
	// 50 emisiones deben encolarse al instante aunque el listener tarde 500 ms.
	for i := 0; i < 50; i++ {
		emitCounter(int64(i))
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("emitir bloqueó %v: el listener lento no debe frenar al emisor", elapsed)
	}
	// Coalescida: al final llega el último valor, no los 50.
	waitFor(t, func() bool {
		counters, _, _ := rec.snapshot()
		return len(counters) >= 1 && counters[len(counters)-1] == 49
	})
}

func TestChestAndLoadoutCoalesceLatest(t *testing.T) {
	resetQueue(t)
	rec := &recordingListener{}
	SetStateListener(rec)

	emitChest(false, 1000, 5, false, 0, 0)
	emitChest(true, 0, 0, true, 0, 0)
	emitLoadout(1)
	emitLoadout(2)

	waitFor(t, func() bool {
		_, chests, loadouts := rec.snapshot()
		return chests >= 1 && len(loadouts) >= 1 && loadouts[len(loadouts)-1] == 2
	})
}

func TestListenerPanicDoesNotKillWorker(t *testing.T) {
	resetQueue(t)
	SetStateListener(&panicListener{})
	emitCounter(1)
	time.Sleep(20 * time.Millisecond)
	// Tras un listener que revienta, otro puede seguir recibiendo.
	rec := &recordingListener{}
	SetStateListener(rec)
	emitCounter(2)
	waitFor(t, func() bool {
		counters, _, _ := rec.snapshot()
		return len(counters) == 1 && counters[0] == 2
	})
}

type panicListener struct{}

func (panicListener) OnCounterChanged(int64)                                { panic("boom") }
func (panicListener) OnChestChanged(bool, int64, int64, bool, int64, int64) {}
func (panicListener) OnLoadoutChanged(int64)                                {}
