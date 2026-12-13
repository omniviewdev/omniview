package actions

import (
	"context"
	"crypto/rand"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	deleteCurrentOperation = "resource.DeleteBatch.Current"
	deleteOriginTimeout    = 8 * time.Second
)

// Only the Wails service marks deletes as owned by displayed evidence.
type wailsDeleteOriginKey struct{}

// A challenge is evidence of a live origin, not permission to dispatch.
type deleteOriginChallenge struct {
	ctx    context.Context
	nonce  string
	echoed chan struct{}
}

func (h *Hub) deleteCurrent(ctx context.Context, pluginID, token, challenge string) (string, error) {
	parsed, err := parseDeleteToken(token)
	if err != nil {
		return "", err
	}
	target := invocation.Target{Provider: pluginID, Connection: "", ResourceType: "", Object: "", Action: DeleteActionID, Scope: nil}
	ctx, err = h.host.Admit(ctx, deleteCurrentOperation, target)
	if err != nil {
		return "", err
	}
	if !humanInvocation(ctx) {
		return "", resourcev2.NewError(actionForbiddenCode, "Deletion liveness requires an admitted window.")
	}
	if err = invocation.Recheck(ctx); err != nil {
		return "", err
	}
	caller, _ := invocation.FromContext(ctx)
	key := deleteFlightKey{owner: caller.Principal(), plugin: pluginID, token: parsed}
	return h.deletions.answerOrigin(ctx, key, challenge), nil
}

// awaitOrigin publishes a single post-consent challenge no longer than the
// remaining native approval lifetime. Waiting does not hold the flight lock.
func (d *deleteFlights) awaitOrigin(ctx context.Context, key deleteFlightKey) error {
	wait, cancel := context.WithTimeout(ctx, deleteOriginTimeout)
	defer cancel()
	if err := wait.Err(); err != nil {
		return err
	}
	origin := &deleteOriginChallenge{ctx: wait, nonce: rand.Text(), echoed: make(chan struct{})}
	d.mu.Lock()
	entry := d.entries[key]
	if entry.pending == nil {
		d.mu.Unlock()
		return context.Canceled
	}
	entry.origin = origin
	d.entries[key] = entry
	d.mu.Unlock()

	select {
	case <-wait.Done():
	case <-origin.echoed:
	}
	return wait.Err()
}

// An empty echo polls for work. A matching echo consumes the challenge once;
// no echo reports another flight's state or changes the native decision.
func (d *deleteFlights) answerOrigin(ctx context.Context, key deleteFlightKey, echo string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry := d.entries[key]
	origin := entry.origin
	if origin == nil || ctx.Err() != nil || key.owner.WindowLifetime().Err() != nil || origin.ctx.Err() != nil {
		return ""
	}
	deadline, _ := origin.ctx.Deadline()
	if !time.Now().Before(deadline) {
		return ""
	}
	if echo == "" {
		return origin.nonce
	}
	if echo == origin.nonce {
		entry.origin = nil
		d.entries[key] = entry
		close(origin.echoed)
	}
	return ""
}
