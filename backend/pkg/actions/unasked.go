package actions

import (
	"context"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// A page's change runs with no window apart only behind these rails. The caller holds the others: the action is the page plugin's own, on its own connection.
const (
	// More than pageBurstLimit changes of one page within pageBurstWindow are a script's and not a person's: the next one is asked. A batch is one change.
	pageBurstLimit  = 5
	pageBurstWindow = 2 * time.Second
)

type approvedKey struct{}

// withApproval marks a call that the window sent as the person's yes (`Service.RunApproved`): for a page's call, that its page is on screen in the focused window.
func withApproval(ctx context.Context) context.Context {
	return context.WithValue(ctx, approvedKey{}, true)
}

func approved(ctx context.Context) bool {
	yes, _ := ctx.Value(approvedKey{}).(bool)
	return yes
}

// windowBursts holds when each window made its last changes, on whatever lane and for whatever plugin: what script sends is counted however it sends it. The zero value is ready.
type pageBursts struct {
	mu      sync.Mutex
	changes map[invocation.Principal][]time.Time
}

// count records one change of a window and reports whether it is not one of a burst.
func (b *pageBursts) count(key invocation.Principal, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.changes == nil {
		b.changes = make(map[invocation.Principal][]time.Time)
	}
	recent := b.changes[key][:0]
	for _, at := range b.changes[key] {
		if now.Sub(at) < pageBurstWindow {
			recent = append(recent, at)
		}
	}
	quiet := len(recent) < pageBurstLimit
	if !quiet {
		recent = recent[1:]
	}
	b.changes[key] = append(recent, now)
	return quiet
}

// full reports whether the next change of a window would be one of a burst, and counts nothing.
func (b *pageBursts) full(key invocation.Principal, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	recent := 0
	for _, at := range b.changes[key] {
		if now.Sub(at) < pageBurstWindow {
			recent++
		}
	}
	return recent >= pageBurstLimit
}

// pageRunsUnasked counts a change that a page asks for and reports whether it runs with no window: the window sent it as the person's ([withApproval]) and it is not one of a burst. A call that no page made is
// never answered here. Nothing is remembered as allowed: each call is judged by itself.
func (h *Hub) pageRunsUnasked(ctx context.Context) bool {
	mark, ok := ctx.Value(pageLaneKey{}).(pageLaneMark)
	if !ok {
		return false
	}
	quiet := h.bursts.count(mark.window, h.registry.now())
	return quiet && (approved(ctx) || mark.front)
}
