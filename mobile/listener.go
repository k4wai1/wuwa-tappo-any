package mobile

import (
	"reflect"
	"sync"
)

// StateListener recibe cambios de estado en tiempo real desde Go. gomobile
// sólo exporta interfaces con métodos de tipos primitivos/strings, así que se
// mantiene deliberadamente pequeño.
//
// Los callbacks NUNCA se invocan reteniendo mu: se encolan en una cola
// coalescida y un único emisor los entrega fuera de los candados de Go. Si el
// listener tarda, los emisores no se bloquean: los eventos se fusionan.
type StateListener interface {
	OnCounterChanged(total int64)
	OnChestChanged(
		leftReady bool,
		leftWaitMs int64,
		leftMissing int64,
		rightReady bool,
		rightWaitMs int64,
		rightMissing int64,
	)
	OnLoadoutChanged(version int64)
}

// listenerQueue es la cola coalescida: cada evento guarda sólo su último
// valor, así un listener lento nunca acumula trabajo.
type listenerQueue struct {
	mu      sync.Mutex
	cond    *sync.Cond
	l       StateListener
	counter *int64
	chest   *chestEvent
	loadout *int64
	started bool
}

type chestEvent struct {
	leftReady, rightReady     bool
	leftWaitMs, rightWaitMs   int64
	leftMissing, rightMissing int64
}

var queue = newListenerQueue()

func newListenerQueue() *listenerQueue {
	q := &listenerQueue{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// SetStateListener registra (o quita, con nil) el listener de Android y
// arranca su emisor en segundo plano una sola vez por cola.
func SetStateListener(l StateListener) {
	queue.mu.Lock()
	queue.l = l
	queue.mu.Unlock()
	queue.start()
}

// start lanza el emisor de esta cola (idempotente).
func (q *listenerQueue) start() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.started {
		return
	}
	q.started = true
	go runListenerWorker(q)
}

// runListenerWorker entrega los eventos fuera de cualquier candado de Go.
func runListenerWorker(q *listenerQueue) {
	for {
		q.mu.Lock()
		for q.counter == nil && q.chest == nil && q.loadout == nil {
			q.cond.Wait()
		}
		l := q.l
		counter, chest, loadout := q.counter, q.chest, q.loadout
		q.counter, q.chest, q.loadout = nil, nil, nil
		q.mu.Unlock()

		if l == nil {
			continue
		}
		deliver(l, counter, chest, loadout)
	}
}

// deliver llama al listener con recuperación: una excepción de Kotlin no debe
// matar el emisor.
func deliver(l StateListener, counter *int64, chest *chestEvent, loadout *int64) {
	defer func() { _ = recover() }()
	if loadout != nil {
		l.OnLoadoutChanged(*loadout)
	}
	if counter != nil {
		l.OnCounterChanged(*counter)
	}
	if chest != nil {
		l.OnChestChanged(
			chest.leftReady, chest.leftWaitMs, chest.leftMissing,
			chest.rightReady, chest.rightWaitMs, chest.rightMissing,
		)
	}
}

// isNilListener detecta un listener nil (incluida una interfaz con valor nil).
func isNilListener(l StateListener) bool {
	if l == nil {
		return true
	}
	v := reflect.ValueOf(l)
	switch v.Kind() {
	case reflect.Ptr, reflect.Map, reflect.Slice, reflect.Func, reflect.Interface:
		return v.IsNil()
	}
	return false
}

// emitCounter encola el total del contador (coalescido).
func emitCounter(total int64) {
	queue.mu.Lock()
	if isNilListener(queue.l) {
		queue.mu.Unlock()
		return
	}
	v := total
	queue.counter = &v
	queue.cond.Signal()
	queue.mu.Unlock()
}

// emitChest encola el estado de los cofres (coalescido: gana el último).
func emitChest(leftReady bool, leftWaitMs, leftMissing int64, rightReady bool, rightWaitMs, rightMissing int64) {
	queue.mu.Lock()
	if isNilListener(queue.l) {
		queue.mu.Unlock()
		return
	}
	queue.chest = &chestEvent{
		leftReady: leftReady, rightReady: rightReady,
		leftWaitMs: leftWaitMs, rightWaitMs: rightWaitMs,
		leftMissing: leftMissing, rightMissing: rightMissing,
	}
	queue.cond.Signal()
	queue.mu.Unlock()
}

// emitLoadout encola una nueva versión del loadout (coalescido).
func emitLoadout(version int64) {
	queue.mu.Lock()
	if isNilListener(queue.l) {
		queue.mu.Unlock()
		return
	}
	v := version
	queue.loadout = &v
	queue.cond.Signal()
	queue.mu.Unlock()
}
