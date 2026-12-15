package access

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// ErrBusy is what [Calls.Take] answers when a principal already runs the most calls its kind may, or the guests of the host together already run the most they may
// ([GuestPool]), and none of them ended in the time it could wait.
var ErrBusy = errors.New("access: the principal, or the guests of the host together, already run the most calls they may")

// The bounds of what a caller may read and run at once. This file is the one table of them.
const (
	// MaxConnections is the most connections one [Reach] reads. The populations they hold are bounded by the most an
	// allow list of the history holds, 1,024.
	MaxConnections = 32
	// CallPool is the number of calls of the graph services that run at once, whoever makes them: the pool the shared
	// admission of the services holds. A call over it waits for a call that ended and is then refused.
	CallPool = 16
	// GuestPool is the most of the [CallPool] that the guests of the host run at once, all of them together: every principal that is neither the host nor a window the
	// host created itself, that is, the page of a browser and the session of the audit gateway, a plugin and its views, an agent and automation. The other half of the
	// pool is the person's own, whatever the guests do: each page of a browser is a principal of its own, so that a limit for each principal alone would let two pages that
	// loop hold the whole pool.
	GuestPool = CallPool / 2
)

// The most calls of the graph services one principal of each kind may run at once, of the [CallPool]. The host holds
// the whole pool; one person's window keeps half of it when others loop; nobody else holds more than a quarter of it, so
// one plugin or one agent that loops cannot take the pool from the windows of a person. These are limits of one principal:
// the principals that are guests of the host share the [GuestPool] besides.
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
// kind, and the guests of the host, together, to the [GuestPool]. The shared admission of the services takes a place of
// the principal first and a slot of the pool after it, so a principal that has reached its limit waits behind its own
// calls, and a guest that finds the guests' share taken waits behind the other guests, and neither waits in the pool.
type Calls struct {
	mu    sync.Mutex
	hosts invocation.HostWindows
	// running counts the calls of each principal, and guests the calls of the principals that are guests.
	running map[invocation.Principal]int
	guests  int
	// waiting counts the calls that wait for a place, and freed is closed, and replaced, when a call ends while one waits.
	waiting int
	freed   chan struct{}
}

// NewCalls returns a count with no call running. hosts says which windows the host created itself: those and the host are the person's own, and every other principal
// is a guest. A nil hosts says none, so that every window is a guest.
func NewCalls(hosts invocation.HostWindows) *Calls {
	return &Calls{mu: sync.Mutex{}, hosts: hosts, running: make(map[invocation.Principal]int), guests: 0, waiting: 0, freed: make(chan struct{})}
}

// guest says whether a principal is a guest of the host: any principal that is not the host, and not a window the host created itself. It is decided once for each call, when
// the call takes its place, so that a place is given back to the share it was taken from.
func (c *Calls) guest(principal invocation.Principal) bool {
	switch principal.Kind() {
	case invocation.KindHost:
		return false
	case invocation.KindWindow:
		return c.hosts == nil || !c.hosts.HostWindow(principal)
	case invocation.KindPluginUI, invocation.KindPlugin, invocation.KindAgent, invocation.KindAutomation:
	}
	return true
}

// Take takes a place for one call of the principal, and answers what gives it back, which may be called more than once.
// A principal that runs the most its kind may, and a guest of the host while the guests run the most they may together,
// waits until one of the calls ends, until expired is closed or sent on, or until ctx ends, and is then refused with
// [ErrBusy] or the error of ctx. A kind that may run no call is refused at once. A nil expired never expires.
func (c *Calls) Take(ctx context.Context, principal invocation.Principal, expired <-chan time.Time) (func(), error) {
	limit := CallLimit(principal.Kind())
	if limit == 0 {
		return nil, ErrBusy
	}
	guest := c.guest(principal)
	for {
		freed := c.enter(principal, limit, guest)
		if freed == nil {
			return (&place{calls: c, principal: principal, guest: guest, done: atomic.Bool{}}).release, nil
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
func (c *Calls) enter(principal invocation.Principal, limit int, guest bool) <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running[principal] < limit && (!guest || c.guests < GuestPool) {
		c.running[principal]++
		if guest {
			c.guests++
		}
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

// leave gives back a place of the principal, which was a guest's when guest, and wakes the calls that wait.
func (c *Calls) leave(principal invocation.Principal, guest bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if running := c.running[principal]; running > 1 {
		c.running[principal] = running - 1
	} else {
		delete(c.running, principal)
	}
	if guest {
		c.guests--
	}
	if c.waiting > 0 {
		close(c.freed)
		c.freed = make(chan struct{})
	}
}

// place is the place one call holds, and whether it was taken from the share of the guests.
type place struct {
	calls     *Calls
	principal invocation.Principal
	guest     bool
	done      atomic.Bool
}

func (p *place) release() {
	if p.done.CompareAndSwap(false, true) {
		p.calls.leave(p.principal, p.guest)
	}
}
