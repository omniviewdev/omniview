package evidence

import (
	"context"
	"errors"
	"sync"
)

const (
	ContinuityUnverified = "unverified"
	ContinuityUnknown    = "unknown"
	ContinuityRestored   = "restored"

	maxEpochRoutes = 4096
)

var ErrEpochCapacity = errors.New("evidence continuity route limit reached")

// Epochs fences finite evidence views across observations of lost continuity.
// Only an admitted route is pinned. The zero value is ready for use.
// Authorization, provider snapshot identity and query scope are separate fences.
type Epochs struct {
	mu      sync.Mutex
	routes  map[Route]*routeEpoch
	evicted bool
}

type routeEpoch struct {
	current    *epochState
	continuity string
	holds      int
}

type epochState struct {
	ctx    context.Context
	cancel context.CancelFunc
}

// EpochPin is an opaque, comparable host receipt. It grants no access and must
// never cross a provider or UI boundary.
type EpochPin struct {
	route      Route
	state      *epochState
	continuity string
}

func (p EpochPin) Current() bool      { return p.state != nil && p.state.ctx.Err() == nil }
func (p EpochPin) Continuity() string { return p.continuity }

// Context ends when this epoch retires. Use it only after Pin succeeds.
func (p EpochPin) Context() context.Context { return p.state.ctx }

// Pin holds the current epoch for a pending approval. The caller must release
// the hold once, on every outcome; a successfully bound grant takes its own
// hold. A new epoch never establishes continuity with earlier graph state.
func (e *Epochs) Pin(route Route) (EpochPin, func(), error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	entry := e.routes[route]
	if entry == nil {
		if len(e.routes) == maxEpochRoutes && !e.makeRoomLocked() {
			return EpochPin{}, nil, ErrEpochCapacity
		}
		if e.routes == nil {
			e.routes = make(map[Route]*routeEpoch)
		}
		continuity := ContinuityUnverified
		if e.evicted {
			continuity = ContinuityUnknown
		}
		entry = &routeEpoch{current: nil, continuity: continuity, holds: 0}
		e.routes[route] = entry
	}
	if entry.current == nil {
		ctx, cancel := context.WithCancel(context.Background())
		entry.current = &epochState{ctx: ctx, cancel: cancel}
	}
	return EpochPin{route: route, state: entry.current, continuity: entry.continuity}, e.holdLocked(route, entry), nil
}

// hold acquires a distinct lifetime for one admitted grant. Its input may
// have gone stale while the native confirmation was open.
func (e *Epochs) hold(route Route, pin EpochPin) (func(), bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	entry := e.routes[route]
	if entry == nil || pin.state == nil || entry.current != pin.state {
		return nil, false
	}
	return e.holdLocked(route, entry), true
}

func (e *Epochs) holdLocked(route Route, entry *routeEpoch) func() {
	entry.holds++
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		entry.holds--
		if entry.holds != 0 {
			return
		}
		entry.end()
		// Keep only a classification that is not already implied by
		// the default for an untracked route.
		if entry.continuity == ContinuityUnverified || (e.evicted && entry.continuity == ContinuityUnknown) {
			delete(e.routes, route)
		}
	}
}

// Under pressure, discard only metadata with no outstanding holders. After
// the first eviction an untracked route may have lost a known boundary; its
// next view must use unknown coverage, not certify completeness.
func (e *Epochs) makeRoomLocked() bool {
	for route, entry := range e.routes {
		if entry.holds == 0 {
			delete(e.routes, route)
			e.evicted = true
			return true
		}
	}
	return false
}

// RecordGap retires a tracked route's epoch. A lost observation, source reset,
// or changed binding cannot establish a restore, even when it makes old views
// unsafe. Routes never used for evidence have no earlier evidence view to fence.
func (e *Epochs) RecordGap(pluginID, connection string) {
	route := Route{PluginID: pluginID, ConnectionID: connection}
	e.mu.Lock()
	defer e.mu.Unlock()
	if entry := e.routes[route]; entry != nil {
		entry.end()
		entry.continuity = ContinuityUnknown
	}
}

// DeclareRestore accepts an explicit, independently verified restore declaration
// from trusted host code for the pinned route. Neither plugins nor window calls
// may make this declaration. A stale or foreign pin is not a declaration against
// the current epoch. This separates timelines; it does not label audit rows.
func (e *Epochs) DeclareRestore(expected EpochPin) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	entry := e.routes[expected.route]
	if entry == nil || expected.state == nil || entry.current != expected.state {
		return false
	}
	entry.end()
	entry.continuity = ContinuityRestored
	return true
}

// Caller holds Epochs.mu.
func (e *routeEpoch) end() {
	if e.current != nil {
		e.current.cancel()
		e.current = nil
	}
}
