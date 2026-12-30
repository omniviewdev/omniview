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
	bodies      map[checks.Connection]map[string]*eval.Body
	onDemand    func(checks.Connection)
	lending     checkLending
}

var _ checks.Inputs = (*checkFeed)(nil)

func newCheckFeed() *checkFeed {
	f := new(checkFeed)
	f.connections = make(map[checks.Connection]*checkTargets)
	f.declared = make(map[checks.Connection]map[string]*eval.Facts)
	f.bodies = make(map[checks.Connection]map[string]*eval.Body)
	f.lending.of = make(map[checks.Connection]*checkLent)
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

// bodyPatterns lists what the live observations of a connection read bodies of.
func (f *checkFeed) bodyPatterns(connection checks.Connection) []string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var patterns []string
	if t := f.connections[connection]; t != nil {
		for _, s := range t.observers {
			if s.ctx.Err() == nil {
				patterns = append(patterns, s.bodies...)
			}
		}
	}
	return patterns
}

// deliver sends to the observation, unless it has stopped, or stands, when set, says no once the delivery is taken.
func (s *checkSubscription) deliver(stands func() bool, send func(checks.InputSink)) {
	s.calls.RLock()
	defer s.calls.RUnlock()
	if !s.stopped && s.ctx.Err() == nil && (stands == nil || stands()) {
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

// targets returns what is held of a connection. f.mu is held.
func (f *checkFeed) targets(connection checks.Connection) *checkTargets {
	t := f.connections[connection]
	if t == nil {
		t = new(checkTargets)
		t.populations = make(map[string]*checkPopulation)
		f.connections[connection] = t
	}
	return t
}

// letGo forgets a connection of which nothing is held. f.mu is held.
func (f *checkFeed) letGo(connection checks.Connection, t *checkTargets) {
	if len(t.observers) == 0 && len(t.populations) == 0 {
		delete(f.connections, connection)
	}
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
	t := f.targets(connection)
	var held []*checkPopulation
	for typ, p := range t.populations {
		if s.matches(typ) {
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
	// What is followed is computed from what is wanted: every change of it is told.
	if f.onDemand != nil {
		f.onDemand(connection)
	}
	var once sync.Once
	stop := func() {
		once.Do(func() {
			f.unsubscribe(connection, s)
			if f.onDemand != nil {
				f.onDemand(connection)
			}
		})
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
	// Its successor, if there is one, has the observation among its own already.
	if p.detached {
		return
	}
	f.mu.Lock()
	p.observers = append(p.observers, s)
	f.mu.Unlock()
	p.pass.Lock()
	rows, listed := p.ordered()
	part := p.part
	p.pass.Unlock()
	// One or the other is where the observation's delivery of the type starts.
	s.deliver(nil, func(sink checks.InputSink) {
		if listed {
			deliverList(sink, p.typ, rows, part)
		} else {
			sink.Reset(p.typ)
		}
	})
}

func (f *checkFeed) unsubscribe(connection checks.Connection, s *checkSubscription) {
	f.mu.Lock()
	// A connection that the engine forgets may have been dropped before its observation stops.
	if t := f.connections[connection]; t != nil {
		if i := slices.Index(t.observers, s); i >= 0 {
			t.observers = slices.Delete(t.observers, i, i+1)
		}
		for _, p := range t.populations {
			if at := slices.Index(p.observers, s); at >= 0 {
				// A sender may still be walking the old slice outside mu.
				p.observers = slices.Delete(slices.Clone(p.observers), at, at+1)
			}
		}
		f.letGo(connection, t)
	}
	f.mu.Unlock()

	s.calls.Lock()
	s.stopped = true
	s.calls.Unlock()
}

// population is the population of a type that something wants.
func (f *checkFeed) population(connection checks.Connection, typ string) *checkPopulation {
	f.mu.RLock()
	defer f.mu.RUnlock()
	t := f.connections[connection]
	if t == nil || !t.wants(typ) {
		return nil
	}
	return t.populations[typ]
}
