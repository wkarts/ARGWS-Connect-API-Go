package connect

import (
	"sync"

	"connect-api-go/internal/voip"
)

// A single ordered dispatcher per WA instance. Call and tracker locks only
// enqueue immutable snapshots. No webhook, database or socket activity
// executes under those locks. Retirement ends old calls before new ones
// are registered; already observed terminal transitions are not discarded.
type callEventQueue struct {
	mu      sync.Mutex
	ready   *sync.Cond
	pending []Event
	closed  bool
	done    chan struct{}
}

func newCallEventQueue(emit func(Event)) *callEventQueue {
	q := &callEventQueue{done: make(chan struct{})}
	q.ready = sync.NewCond(&q.mu)
	go func() {
		defer close(q.done)
		for {
			q.mu.Lock()
			for len(q.pending) == 0 && !q.closed {
				q.ready.Wait()
			}
			if len(q.pending) == 0 {
				q.mu.Unlock()
				return
			}
			e := q.pending[0]
			q.pending[0] = Event{}
			q.pending = q.pending[1:]
			if len(q.pending) == 0 {
				q.pending = nil
			}
			q.mu.Unlock()
			emit(e)
		}
	}()
	return q
}
func (q *callEventQueue) enqueue(signal voip.SignalID, v voip.Snapshot, initial bool) {
	e := Event{Name: "call", Data: nativeCallEventData(signal, v, initial)}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.pending = append(q.pending, e)
	q.ready.Signal()
}

// Diagnostic events share the instance's ordered worker, but are bounded and
// never delay a protocol callback on DB I/O.
func (q *callEventQueue) diagnostic(e Event) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || len(q.pending) >= 256 {
		return
	}
	q.pending = append(q.pending, e)
	q.ready.Signal()
}
func (q *callEventQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.ready.Broadcast()
	q.mu.Unlock()
	<-q.done
}
