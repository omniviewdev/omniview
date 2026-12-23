package checks

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

// class says how urgent the work of a turn is.
type class int

const (
	// classEvent is the judgment of objects that changed: it goes first, so that what a person sees follows what they do.
	classEvent class = iota
	// classBackground is the judgment of objects again for a reason that is not their change: a check that turned on, the
	// clock of a check. It takes the turns that no event wants.
	classBackground
	classes
)

// worker is what one evaluation needs that is not shared: the evaluator, which holds the facts of the object it judges, and
// the buffers that a turn fills before it records what it found, so that a turn allocates little of its own.
type worker struct {
	eval *eval.Evaluator
	// bindings answers the bindings of the object, and is nil for an engine with no port for them.
	bindings eval.BindingReader
	verdicts []Verdict
	evals    []eval.Evaluation
	programs []typeProgram
	updates  []update
}

func newWorker(redactor Redactor, bindings Bindings) *worker {
	w := new(worker)
	w.eval = eval.NewEvaluator(redaction{redactor: redactor})
	if bindings != nil {
		w.bindings = reading{port: bindings}
	}
	return w
}

// redaction gives an evaluator the Redactor of the host, which is told the subject as the port knows it.
type redaction struct{ redactor Redactor }

func (r redaction) Redact(ctx context.Context, subject *eval.Subject, name string, value json.RawMessage) (json.RawMessage, error) {
	// The Source of every subject that a pass resets an evaluator to is the *Subject it judges.
	source, _ := subject.Source.(*Subject)
	kept, err := r.redactor.Redact(ctx, source, name, value)
	if errors.Is(err, ErrWithheld) {
		return nil, eval.ErrWithheld
	}
	return kept, err
}

// reading gives an evaluator the Bindings of the host, which is told the subject as the port knows it.
type reading struct{ port Bindings }

func (r reading) Binding(ctx context.Context, subject *eval.Subject, request eval.BindingRequest) (eval.BindingValue, error) {
	// The Source of every subject that a pass resets an evaluator to is the *Subject it judges.
	source, _ := subject.Source.(*Subject)
	return r.port.Binding(ctx, source, request)
}

// update is the entry that a turn writes into the table of a type once it has recorded what it found.
type update struct {
	key   digest
	entry entry
}

// waiter is a goroutine that waits for a worker.
type waiter struct {
	connection string
	ready      chan *worker
}

// fairQueue holds the waiters of one class, and hands them out round robin across connections: each connection that waits
// has a turn before any has two, so that a connection with 50,000 objects to judge does not starve one with ten. The
// waiters of one connection are served in the order they came.
type fairQueue struct {
	order  []string
	byConn map[string][]*waiter
	next   int
}

func (q *fairQueue) push(w *waiter) {
	if q.byConn == nil {
		q.byConn = make(map[string][]*waiter)
	}
	if _, waiting := q.byConn[w.connection]; !waiting {
		q.order = append(q.order, w.connection)
	}
	q.byConn[w.connection] = append(q.byConn[w.connection], w)
}

// pop returns the waiter whose turn it is, or nil if none waits.
func (q *fairQueue) pop() *waiter {
	if len(q.order) == 0 {
		return nil
	}
	if q.next >= len(q.order) {
		q.next = 0
	}
	connection := q.order[q.next]
	list := q.byConn[connection]
	w := list[0]
	if len(list) == 1 {
		delete(q.byConn, connection)
		q.order = slices.Delete(q.order, q.next, q.next+1)
	} else {
		q.byConn[connection] = list[1:]
		q.next++
	}
	return w
}

// remove takes a waiter out of the queue, and reports whether it was there.
func (q *fairQueue) remove(w *waiter) bool {
	list := q.byConn[w.connection]
	at := slices.Index(list, w)
	if at < 0 {
		return false
	}
	if len(list) == 1 {
		delete(q.byConn, w.connection)
		order := slices.Index(q.order, w.connection)
		q.order = slices.Delete(q.order, order, order+1)
		if order < q.next {
			q.next--
		}
		return true
	}
	q.byConn[w.connection] = slices.Delete(slices.Clone(list), at, at+1)
	return true
}

// scheduler hands out the workers of an engine. A worker is held for one turn, at most Options.Turn evaluations, and then
// given back, so the work of every connection and of every pass takes its turn: events before background work, and
// round robin across connections within each.
//
// The work runs on the goroutines of whoever has it: the adapter that feeds an event, or the goroutine of a scan. The
// scheduler keeps none of its own, so nothing runs at rest.
type scheduler struct {
	mu     sync.Mutex
	free   []*worker
	queues [classes]fairQueue
}

func newScheduler(workers int, redactor Redactor, bindings Bindings) *scheduler {
	s := new(scheduler)
	s.free = make([]*worker, workers)
	for i := range s.free {
		s.free[i] = newWorker(redactor, bindings)
	}
	return s
}

// acquire waits for a worker, until ctx ends. connection is the connection whose work it is, for the round robin.
func (s *scheduler) acquire(ctx context.Context, cl class, connection string) (*worker, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if n := len(s.free); n > 0 {
		w := s.free[n-1]
		s.free = s.free[:n-1]
		s.mu.Unlock()
		return w, nil
	}
	wait := &waiter{connection: connection, ready: make(chan *worker, 1)}
	s.queues[cl].push(wait)
	s.mu.Unlock()
	select {
	case w := <-wait.ready:
		return w, nil
	case <-ctx.Done():
		s.mu.Lock()
		if s.queues[cl].remove(wait) {
			s.mu.Unlock()
			return nil, ctx.Err()
		}
		s.mu.Unlock()
		// A worker was handed over as the wait ended: it is in the channel, and goes to the next waiter.
		s.release(<-wait.ready)
		return nil, ctx.Err()
	}
}

// release gives a worker back: to the waiter whose turn it is, or to the pool.
func (s *scheduler) release(w *worker) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for cl := range s.queues {
		if next := s.queues[cl].pop(); next != nil {
			next.ready <- w
			return
		}
	}
	s.free = append(s.free, w)
}
