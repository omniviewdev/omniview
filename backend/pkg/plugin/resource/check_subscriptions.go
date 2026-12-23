package resource

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

// checkFeed holds the populations the followers publish. mu guards membership, not
// evaluation. Never wait for a population or an observer while holding it.
// onDemand is set before Observe and only asks for reconciliation: a change of
// what is wanted changes what is followed.
type checkFeed struct {
	mu          sync.RWMutex
	connections map[checks.Connection]*checkTargets
	declared    map[checks.Connection]map[string]*eval.Facts
	onDemand    func(checks.Connection)
}

var _ checks.Inputs = (*checkFeed)(nil)

func newCheckFeed() *checkFeed {
	f := new(checkFeed)
	f.connections = make(map[checks.Connection]*checkTargets)
	f.declared = make(map[checks.Connection]map[string]*eval.Facts)
	return f
}

type checkTargets struct {
	observers   []*checkSubscription
	populations map[string]*checkPopulation
}

// A replacement observation starts before the engine stops its predecessor.
// Each has its own delivery barrier, so stopping either leaves the other live.
type checkSubscription struct {
	ctx      context.Context
	patterns []string
	// bodies holds the patterns of the checks that read bodies.
	bodies  []string
	sink    checks.InputSink
	calls   sync.RWMutex
	stopped bool
}

func (s *checkSubscription) matches(typ string) bool {
	return slices.ContainsFunc(s.patterns, func(pattern string) bool { return checkPatternMatches(pattern, typ) })
}

// patterns lists what the live observations of a connection want.
func (f *checkFeed) patterns(connection checks.Connection) []string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var patterns []string
	if t := f.connections[connection]; t != nil {
		for _, s := range t.observers {
			if s.ctx.Err() == nil {
				patterns = append(patterns, s.patterns...)
			}
		}
	}
	return patterns
}

// wantsBody says a check that reads bodies wants the type.
func (f *checkFeed) wantsBody(connection checks.Connection, typ string) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	t := f.connections[connection]
	return t != nil && slices.ContainsFunc(t.observers, func(s *checkSubscription) bool {
		return s.ctx.Err() == nil && slices.ContainsFunc(s.bodies, func(pattern string) bool { return checkPatternMatches(pattern, typ) })
	})
}

func (s *checkSubscription) deliver(send func(checks.InputSink)) {
	s.calls.RLock()
	defer s.calls.RUnlock()
	if !s.stopped && s.ctx.Err() == nil {
		send(s.sink)
	}
}

func (t *checkTargets) wants(typ string) bool {
	for _, s := range t.observers {
		if s.matches(typ) && s.ctx.Err() == nil {
			return true
		}
	}
	return false
}

// An exact target can also be covered by a prefix or a wildcard. A prefix can
// only be covered by itself, an ancestor prefix or the wildcard.
func (t *checkTargets) adds(s *checkSubscription) bool {
	for _, pattern := range s.patterns {
		if !t.wants(pattern) {
			return true
		}
	}
	return false
}

func (f *checkFeed) wants(connection checks.Connection, typ string) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	t := f.connections[connection]
	return t != nil && t.wants(typ)
}

// Observe joins each held type at its delivery barrier, in type order. Until
// then changes only reach the previous observers and the new one gets their
// result in its initial Snapshot. Types first listed after registration already
// include the new observer, even while another type is replaying.
func (f *checkFeed) Observe(ctx context.Context, connection checks.Connection, wants []checks.Want, sink checks.InputSink) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s := new(checkSubscription)
	// No bodies are read: a check that wants one finds none on its subjects, and coverage says so.
	patterns := make([]string, len(wants))
	for i := range wants {
		patterns[i] = wants[i].Type
		if wants[i].Body {
			s.bodies = append(s.bodies, wants[i].Type)
		}
	}
	s.ctx, s.patterns, s.sink = ctx, patterns, sink
	f.mu.Lock()
	t := f.connections[connection]
	if t == nil {
		t = new(checkTargets)
		t.populations = make(map[string]*checkPopulation)
		f.connections[connection] = t
	}
	changed := t.adds(s)
	var held []*checkPopulation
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

	slices.SortFunc(held, func(a, b *checkPopulation) int { return strings.Compare(a.typ, b.typ) })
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

func (f *checkFeed) join(p *checkPopulation, s *checkSubscription) {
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

func (f *checkFeed) unsubscribe(connection checks.Connection, s *checkSubscription) bool {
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
func (f *checkFeed) population(connection checks.Connection, typ string, create bool) *checkPopulation {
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
		p = new(checkPopulation)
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
