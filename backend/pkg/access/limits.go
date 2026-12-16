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
//
// The unit of a bound is the holder of the call ([invocation.Principal.Holder]): the owner of the principal for every kind but an agent, whose every call is a principal of its own and whose
// holder is its session. So "one principal" below is one agent session when the kind is an agent. The watches that one session holds are bounded by the hub's own
// limit for the watches of one owner of a guest kind (graphquery.MaxWatchesGuest, 16), which counts by the same holder and stays with the other watch bounds in the hub's limits.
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
	// SessionWaits is the most follows of one agent session that wait for a change at once. A follow waits outside the pool, and so holds none of the session's places ([CallLimit]) while it
	// does; each one that waits holds a goroutine and a timer of the hub, and this is what keeps one session from parking them without end. A follow over it is refused with [ErrBusy].
	SessionWaits = 2
)

// The most calls of the graph services one principal of each kind may run at once, of the [CallPool]. The host holds
// the whole pool; one person's window keeps half of it when others loop; nobody else holds more than a quarter of it, so
// one plugin or one agent that loops cannot take the pool from the windows of a person. These are limits of one principal,
// of one session for an agent: the principals that are guests of the host share the [GuestPool] besides.
const (
	hostCalls       = CallPool
	windowCalls     = CallPool / 2
	pluginUICalls   = CallPool / 4
	pluginCalls     = CallPool / 4
	agentCalls      = CallPool / 8
	automationCalls = CallPool / 8
)

// CallLimit is the most calls of the graph services one principal of a kind may run at once, and the most that one session of an agent may run: the calls of a session are counted together,
// whichever principal each is made as. A kind that has no limit may run none.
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

// Calls counts the calls of the graph services that each holder runs, and holds each holder to the limit of its
// kind, and the guests of the host, together, to the [GuestPool]. The holder of an agent's call is its session, so the
// calls of one session take their places together; the holder of every other kind's call is its principal, as it was. The shared admission of the services takes a place of
// the holder first and a slot of the pool after it, so a holder that has reached its limit waits behind its own
// calls, and a guest that finds the guests' share taken waits behind the other guests, and neither waits in the pool.
type Calls struct {
	mu    sync.Mutex
	hosts invocation.HostWindows
	// running counts the calls of each holder, and guests the calls of the holders that are guests.
	running map[holding]int
	guests  int
	// waiting counts the calls that wait for a place, and freed is closed, and replaced, when a call ends while one waits.
	waiting int
	freed   chan struct{}
}

// NewCalls returns a count with no call running. hosts says which windows the host created itself: those and the host are the person's own, and every other principal
// is a guest. A nil hosts says none, so that every window is a guest.
func NewCalls(hosts invocation.HostWindows) *Calls {
	return &Calls{mu: sync.Mutex{}, hosts: hosts, running: make(map[holding]int), guests: 0, waiting: 0, freed: make(chan struct{})}
}

// holding is what [Calls] counts calls by: the holder of the call and its kind, so that two kinds never count together whatever their holders are named.
type holding struct {
	kind   invocation.Kind
	holder string
}

func holdingOf(principal invocation.Principal) holding {
	return holding{kind: principal.Kind(), holder: principal.Holder()}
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
// A holder that runs the most its kind may (a session, for an agent), and a guest of the host while the guests run the most they may together,
// waits until one of the calls ends, until expired is closed or sent on, or until ctx ends, and is then refused with
// [ErrBusy] or the error of ctx. A kind that may run no call is refused at once. A nil expired never expires.
func (c *Calls) Take(ctx context.Context, principal invocation.Principal, expired <-chan time.Time) (func(), error) {
	return c.take(ctx, principal, func() <-chan time.Time { return expired }, false)
}

// TakeRead takes a pooled read's place. A full agent session is refused immediately, even
// when the guests are also at their limit. Other contention uses the read's shared timer,
// which is started only if the read has to wait.
func (c *Calls) TakeRead(ctx context.Context, principal invocation.Principal, wait func() <-chan time.Time) (func(), error) {
	return c.take(ctx, principal, wait, principal.Kind() == invocation.KindAgent)
}

func (c *Calls) take(ctx context.Context, principal invocation.Principal, wait func() <-chan time.Time, refuseFull bool) (func(), error) {
	limit := CallLimit(principal.Kind())
	if limit == 0 {
		return nil, ErrBusy
	}
	guest := c.guest(principal)
	held := holdingOf(principal)
	var expired <-chan time.Time
	for {
		freed, accepted := c.enter(held, limit, guest, refuseFull)
		if !accepted {
			return nil, ErrBusy
		}
		if freed == nil {
			return (&place{calls: c, held: held, guest: guest, done: atomic.Bool{}}).release, nil
		}
		if expired == nil && wait != nil {
			expired = wait()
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

// enter answers false for a full session that may not queue. Otherwise it either takes the
// place (nil) or joins the waiters and returns the channel closed when a call ends.
func (c *Calls) enter(held holding, limit int, guest, refuseFull bool) (<-chan struct{}, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running[held] >= limit {
		if refuseFull {
			return nil, false
		}
	} else if !guest || c.guests < GuestPool {
		c.running[held]++
		if guest {
			c.guests++
		}
		return nil, true
	}
	c.waiting++
	return c.freed, true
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

// leave gives back a place of the holder, which was a guest's when guest, and wakes the calls that wait.
func (c *Calls) leave(held holding, guest bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if running := c.running[held]; running > 1 {
		c.running[held] = running - 1
	} else {
		delete(c.running, held)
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
	calls *Calls
	held  holding
	guest bool
	done  atomic.Bool
}

func (p *place) release() {
	if p.done.CompareAndSwap(false, true) {
		p.calls.leave(p.held, p.guest)
	}
}
