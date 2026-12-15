package resource

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The most calls of the graph services that one principal of each kind may run at once, of the pool of [maxGraphHistoryCalls]: the host holds the whole pool, a person's
// windows keep half of it when others loop, and nobody else holds more than a quarter of it, so that one window, one plugin or one agent that loops cannot take the pool
// from the others. These are the numbers of the access package's table (access.CallLimit); the admission counts the places itself until the graph services stand on that
// package, which replaces this file.
const (
	graphHistoryHostCalls       = maxGraphHistoryCalls
	graphHistoryWindowCalls     = maxGraphHistoryCalls / 2
	graphHistoryPluginUICalls   = maxGraphHistoryCalls / 4
	graphHistoryPluginCalls     = maxGraphHistoryCalls / 4
	graphHistoryAgentCalls      = maxGraphHistoryCalls / 8
	graphHistoryAutomationCalls = maxGraphHistoryCalls / 8
)

// graphHistoryCallLimit is the most calls one principal of a kind may run at once. A kind that has no limit may run none.
func graphHistoryCallLimit(kind invocation.Kind) int {
	switch kind {
	case invocation.KindHost:
		return graphHistoryHostCalls
	case invocation.KindWindow:
		return graphHistoryWindowCalls
	case invocation.KindPluginUI:
		return graphHistoryPluginUICalls
	case invocation.KindPlugin:
		return graphHistoryPluginCalls
	case invocation.KindAgent:
		return graphHistoryAgentCalls
	case invocation.KindAutomation:
		return graphHistoryAutomationCalls
	}
	return 0
}

// graphHistoryBusy is what a call is refused with when it finds no place of its principal and no slot of the pool in the time it may wait.
func graphHistoryBusy() error {
	return apperror.ForResource(resourcev2.NewError("RESOURCE_LIMIT", "Too many graph history requests are running."), "")
}

// graphHistoryWait is the one wait of a call for a place and a slot together: the timer is started when the call first has to wait, and the same time is all it has
// for both.
type graphHistoryWait struct {
	clock graphHistoryClock
	delay time.Duration
	timer <-chan time.Time
}

func (w *graphHistoryWait) expired() <-chan time.Time {
	if w.timer == nil {
		w.timer = w.clock.After(w.delay)
	}
	return w.timer
}

// graphHistoryPlaces counts the calls of the graph services that each principal runs, and holds each principal to the limit of its kind. A call takes a place of its
// principal first and a slot of the pool after it, so a principal that has reached its limit waits behind its own calls and not in the pool.
type graphHistoryPlaces struct {
	mu      sync.Mutex
	running map[invocation.Principal]int
	// waiting counts the calls that wait for a place, and freed is closed, and replaced, when a call ends while one waits.
	waiting int
	freed   chan struct{}
}

func newGraphHistoryPlaces() *graphHistoryPlaces {
	return &graphHistoryPlaces{mu: sync.Mutex{}, running: make(map[invocation.Principal]int), waiting: 0, freed: make(chan struct{})}
}

// take takes a place for one call of the principal, and answers what gives it back, which may be called more than once. A principal that runs the most its kind may
// waits until one of its calls ends, until the wait is over, or until ctx ends, and is then refused, or answered with the error of ctx. A kind that may run no call is
// refused at once.
func (p *graphHistoryPlaces) take(ctx context.Context, principal invocation.Principal, wait *graphHistoryWait) (func(), error) {
	limit := graphHistoryCallLimit(principal.Kind())
	if limit == 0 {
		return nil, graphHistoryBusy()
	}
	for {
		freed := p.enter(principal, limit)
		if freed == nil {
			return (&graphHistoryPlace{places: p, principal: principal, done: atomic.Bool{}}).release, nil
		}
		var err error
		select {
		case <-freed:
		case <-wait.expired():
			err = graphHistoryBusy()
		case <-ctx.Done():
			err = ctx.Err()
		}
		p.mu.Lock()
		p.waiting--
		p.mu.Unlock()
		if err != nil {
			return nil, err
		}
	}
}

// enter takes a place of the principal when it has one, and answers nil. Otherwise it counts the caller among those that wait, and answers the channel that is closed
// when a call ends.
func (p *graphHistoryPlaces) enter(principal invocation.Principal, limit int) <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running[principal] < limit {
		p.running[principal]++
		return nil
	}
	p.waiting++
	return p.freed
}

// leave gives back a place of the principal, and wakes the calls that wait.
func (p *graphHistoryPlaces) leave(principal invocation.Principal) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if running := p.running[principal]; running > 1 {
		p.running[principal] = running - 1
	} else {
		delete(p.running, principal)
	}
	if p.waiting > 0 {
		close(p.freed)
		p.freed = make(chan struct{})
	}
}

// graphHistoryPlace is the place one call holds.
type graphHistoryPlace struct {
	places    *graphHistoryPlaces
	principal invocation.Principal
	done      atomic.Bool
}

func (p *graphHistoryPlace) release() {
	if p.done.CompareAndSwap(false, true) {
		p.places.leave(p.principal)
	}
}
