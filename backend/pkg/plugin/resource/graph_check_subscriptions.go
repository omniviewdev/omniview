package resource

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

// graphCheckFeed follows only the populations the graph source already observes.
// mu guards membership, not evaluation. Never wait for a population or an observer
// while holding it. onDemand is set before Observe and only asks for reconciliation:
// a newly wanted type needs a fresh whole listing from its existing local interest.
type graphCheckFeed struct {
	mu          sync.RWMutex
	connections map[checks.Connection]*graphCheckTargets
	declared    map[checks.Connection]map[string]*eval.Facts
	onDemand    func(checks.Connection)
}

var _ checks.Inputs = (*graphCheckFeed)(nil)

func newGraphCheckFeed() *graphCheckFeed {
	f := new(graphCheckFeed)
	f.connections = make(map[checks.Connection]*graphCheckTargets)
	f.declared = make(map[checks.Connection]map[string]*eval.Facts)
	return f
}

type graphCheckTargets struct {
	observers   []*graphCheckSubscription
	populations map[string]*graphCheckPopulation
}

// A replacement observation starts before the engine stops its predecessor.
// Each has its own delivery barrier, so stopping either leaves the other live.
type graphCheckSubscription struct {
	ctx      context.Context
	patterns []string
	sink     checks.InputSink
	calls    sync.RWMutex
	stopped  bool
}

func (s *graphCheckSubscription) matches(typ string) bool {
	for _, pattern := range s.patterns {
		if pattern == "*" || pattern == typ || (strings.HasSuffix(pattern, "/*") && strings.HasPrefix(typ, strings.TrimSuffix(pattern, "*"))) {
			return true
		}
	}
	return false
}

func (s *graphCheckSubscription) deliver(send func(checks.InputSink)) {
	s.calls.RLock()
	defer s.calls.RUnlock()
	if !s.stopped && s.ctx.Err() == nil {
		send(s.sink)
	}
}

func (t *graphCheckTargets) wants(typ string) bool {
	for _, s := range t.observers {
		if s.matches(typ) && s.ctx.Err() == nil {
			return true
		}
	}
	return false
}

// An exact target can also be covered by a prefix or a wildcard. A prefix can
// only be covered by itself, an ancestor prefix or the wildcard.
func (t *graphCheckTargets) adds(s *graphCheckSubscription) bool {
	for _, pattern := range s.patterns {
		if !t.wants(pattern) {
			return true
		}
	}
	return false
}

func (f *graphCheckFeed) wants(connection checks.Connection, typ string) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	t := f.connections[connection]
	return t != nil && t.wants(typ)
}

// Observe joins each held type at its delivery barrier, in type order. Until
// then changes only reach the previous observers and the new one gets their
// result in its initial Snapshot. Types first listed after registration already
// include the new observer, even while another type is replaying.
func (f *graphCheckFeed) Observe(ctx context.Context, connection checks.Connection, wants []checks.Want, sink checks.InputSink) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s := new(graphCheckSubscription)
	// The graph has no bodies to lend: a check that wants one finds none on its subjects.
	patterns := make([]string, len(wants))
	for i := range wants {
		patterns[i] = wants[i].Type
	}
	s.ctx, s.patterns, s.sink = ctx, patterns, sink
	f.mu.Lock()
	t := f.connections[connection]
	if t == nil {
		t = new(graphCheckTargets)
		t.populations = make(map[string]*graphCheckPopulation)
		f.connections[connection] = t
	}
	changed := t.adds(s)
	var held []*graphCheckPopulation
	for typ, p := range t.populations {
		if !t.wants(typ) {
			// A cancellation can precede its cleanup. Never replay across that gap.
			delete(t.populations, typ)
		} else if s.matches(typ) {
			held = append(held, p)
		}
	}
	t.observers = append(t.observers, s)
	f.mu.Unlock()

	slices.SortFunc(held, func(a, b *graphCheckPopulation) int { return strings.Compare(a.typ, b.typ) })
	for _, p := range held {
		if ctx.Err() != nil {
			break
		}
		f.join(p, s)
	}
	if changed && f.onDemand != nil {
		f.onDemand(connection)
	}
	var once sync.Once
	stop := func() {
		var removed bool
		once.Do(func() { removed = f.unsubscribe(connection, s) })
		if removed && f.onDemand != nil {
			f.onDemand(connection)
		}
	}
	if err := ctx.Err(); err != nil {
		stop()
		return nil, err
	}
	cancel := context.AfterFunc(ctx, stop)
	return func() {
		cancel()
		stop()
	}, nil
}

func (f *graphCheckFeed) join(p *graphCheckPopulation, s *graphCheckSubscription) {
	p.send.Lock()
	defer p.send.Unlock()
	f.mu.Lock()
	p.observers = append(p.observers, s)
	f.mu.Unlock()
	p.pass.Lock()
	rows, listed := p.ordered()
	p.pass.Unlock()
	// One or the other is where the observation's delivery of the type starts.
	s.deliver(func(sink checks.InputSink) {
		if listed {
			sink.Snapshot(p.typ, rows)
		} else {
			sink.Reset(p.typ)
		}
	})
}

func (f *graphCheckFeed) unsubscribe(connection checks.Connection, s *graphCheckSubscription) bool {
	f.mu.Lock()
	t := f.connections[connection]
	i := slices.Index(t.observers, s)
	t.observers = slices.Delete(t.observers, i, i+1)
	changed := t.adds(s)
	for typ, p := range t.populations {
		if !t.wants(typ) {
			delete(t.populations, typ)
		} else if at := slices.Index(p.observers, s); at >= 0 {
			// A sender may still be walking the old slice outside mu.
			p.observers = slices.Delete(slices.Clone(p.observers), at, at+1)
		}
	}
	if len(t.observers) == 0 {
		delete(f.connections, connection)
	}
	f.mu.Unlock()

	s.calls.Lock()
	s.stopped = true
	s.calls.Unlock()
	return changed
}

// population only creates a slot for a complete snapshot, never for a delta,
// scan or lookup. The slot survives a reset but not the last matching observer.
func (f *graphCheckFeed) population(connection checks.Connection, typ string, create bool) *graphCheckPopulation {
	if create {
		f.mu.Lock()
		defer f.mu.Unlock()
	} else {
		f.mu.RLock()
		defer f.mu.RUnlock()
	}
	t := f.connections[connection]
	if t == nil || !t.wants(typ) {
		return nil
	}
	p := t.populations[typ]
	if p == nil && create {
		p = new(graphCheckPopulation)
		p.typ = typ
		for _, s := range t.observers {
			if s.matches(typ) {
				p.observers = append(p.observers, s)
			}
		}
		t.populations[typ] = p
	}
	return p
}
