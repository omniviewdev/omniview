package access

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// ErrBusy is what [Calls.Take] answers when a principal already runs the most calls its kind may, and none of them ended
// in the time it could wait.
var ErrBusy = errors.New("access: the principal already runs the most calls its kind may")

// The bounds of what a caller may read and run at once. This file is the one table of them.
const (
	// MaxConnections is the most connections one [Reach] reads. The populations they hold are bounded by the most an
	// allow list of the history holds, 1,024.
	MaxConnections = 32
	// CallPool is the number of calls of the graph services that run at once, whoever makes them: the pool the shared
	// admission of the services holds. A call over it waits for a call that ended and is then refused.
	CallPool = 16
)

// The most calls of the graph services one principal of each kind may run at once, of the [CallPool]. The host holds
// the whole pool; a person's windows keep half of it when others loop; nobody else holds more than a quarter of it, so
// one plugin or one agent that loops cannot take the pool from the windows of a person.
const (
	hostCalls       = CallPool
	windowCalls     = CallPool / 2
	pluginUICalls   = CallPool / 4
	pluginCalls     = CallPool / 4
	agentCalls      = CallPool / 8
	automationCalls = CallPool / 8
)

// CallLimit is the most calls of the graph services one principal of a kind may run at once. A kind that has no limit may
// run none.
func CallLimit(kind invocation.Kind) int {
	switch kind {
	case invocation.KindHost:
		return hostCalls
	case invocation.KindWindow:
		return windowCalls
	case invocation.KindPluginUI:
		return pluginUICalls
	case invocation.KindPlugin:
		return pluginCalls
	case invocation.KindAgent:
		return agentCalls
	case invocation.KindAutomation:
		return automationCalls
	}
	return 0
}

// Calls counts the calls of the graph services that each principal runs, and holds each principal to the limit of its
// kind. The shared admission of the services takes a place of the principal first and a slot of the pool after it, so a
// principal that has reached its limit waits behind its own calls and not in the pool.
type Calls struct {
	mu      sync.Mutex
	running map[invocation.Principal]int
	// waiting counts the calls that wait for a place, and freed is closed, and replaced, when a call ends while one waits.
	waiting int
	freed   chan struct{}
}

// NewCalls returns a count with no call running.
func NewCalls() *Calls {
	return &Calls{mu: sync.Mutex{}, running: make(map[invocation.Principal]int), waiting: 0, freed: make(chan struct{})}
}

// Take takes a place for one call of the principal, and answers what gives it back, which may be called more than once.
// A principal that runs the most its kind may waits until one of its calls ends, until expired is closed or sent on,
// or until ctx ends, and is then refused with [ErrBusy] or the error of ctx. A kind that may run no call is refused at
// once. A nil expired never expires.
func (c *Calls) Take(ctx context.Context, principal invocation.Principal, expired <-chan time.Time) (func(), error) {
	limit := CallLimit(principal.Kind())
	if limit == 0 {
		return nil, ErrBusy
	}
	for {
		freed := c.enter(principal, limit)
		if freed == nil {
			return (&place{calls: c, principal: principal, done: atomic.Bool{}}).release, nil
		}
		err := await(ctx, freed, expired)
		c.mu.Lock()
		c.waiting--
		c.mu.Unlock()
		if err != nil {
			return nil, err
		}
	}
}

// enter takes a place of the principal when it has one, and answers nil. Otherwise it counts the caller among those that
// wait, and answers the channel that is closed when a call ends.
func (c *Calls) enter(principal invocation.Principal, limit int) <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running[principal] < limit {
		c.running[principal]++
		return nil
	}
	c.waiting++
	return c.freed
}

func await(ctx context.Context, freed <-chan struct{}, expired <-chan time.Time) error {
	select {
	case <-freed:
		return nil
	case <-expired:
		return ErrBusy
	case <-ctx.Done():
		return ctx.Err()
	}
}

// leave gives back a place of the principal, and wakes the calls that wait.
func (c *Calls) leave(principal invocation.Principal) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if running := c.running[principal]; running > 1 {
		c.running[principal] = running - 1
	} else {
		delete(c.running, principal)
	}
	if c.waiting > 0 {
		close(c.freed)
		c.freed = make(chan struct{})
	}
}

// place is the place one call holds.
type place struct {
	calls     *Calls
	principal invocation.Principal
	done      atomic.Bool
}

func (p *place) release() {
	if p.done.CompareAndSwap(false, true) {
		p.calls.leave(p.principal)
	}
}
