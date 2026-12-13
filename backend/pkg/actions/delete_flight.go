package actions

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const deleteTokenRetention = 30 * time.Second

type deleteFlightKey struct {
	owner  invocation.Principal
	plugin string
	token  uuid.UUID
}

type deleteFlight struct {
	pending context.CancelFunc // nil after commit or withdrawal
	expires time.Time          // nonzero only for a replay refusal marker
}

// deleteFlights stores no action arguments or results. Markers cover both
// transport reorderings: withdrawal before admission, and withdrawal after
// native completion but before the reply reaches the caller.
type deleteFlights struct {
	mu      sync.Mutex
	entries map[deleteFlightKey]deleteFlight
}

func parseDeleteToken(token string) (uuid.UUID, error) {
	id, err := uuid.Parse(token)
	if err != nil || id.Version() != 4 || id.Variant() != uuid.RFC4122 || id.String() != token {
		return uuid.Nil, invalidDelete("Deletion requires a canonical UUIDv4 token.")
	}
	return id, nil
}

// WithdrawDelete revokes pending work without cancelling its result transport.
// Acknowledgment neither grants permission nor reports another owner's state.
func (h *Hub) WithdrawDelete(ctx context.Context, pluginID, token string) (bool, error) {
	id, err := parseDeleteToken(token)
	if err != nil {
		return false, err
	}
	target := invocation.Target{Provider: pluginID, Connection: "", ResourceType: "", Object: "", Action: DeleteActionID, Scope: nil}
	ctx, err = h.host.Admit(ctx, "resource.DeleteBatch.Withdraw", target)
	if err != nil {
		return false, err
	}
	if !humanInvocation(ctx) {
		return false, resourcev2.NewError(actionForbiddenCode, "Deletion withdrawal requires an admitted window.")
	}
	if err = invocation.Recheck(ctx); err != nil {
		return false, err
	}
	caller, _ := invocation.FromContext(ctx)
	key := deleteFlightKey{owner: caller.Principal(), plugin: pluginID, token: id}
	if err = h.deletions.withdraw(key); err != nil {
		return false, err
	}
	return true, nil
}

func (d *deleteFlights) begin(ctx context.Context, key deleteFlightKey, cancel context.CancelFunc, deadline time.Time) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	now := time.Now()
	// A withdrawal acknowledged during admission must remain live until
	// registration, or this invocation must fail before it can prompt.
	if !now.Before(deadline) {
		return context.DeadlineExceeded
	}
	d.pruneLocked(now)
	if _, exists := d.entries[key]; exists {
		return invalidDelete("This deletion token has already been used or withdrawn.")
	}
	if err := d.reserveLocked(key); err != nil {
		return err
	}
	d.entries[key] = deleteFlight{pending: cancel, expires: time.Time{}}
	return nil
}

func (d *deleteFlights) withdraw(key deleteFlightKey) error {
	d.mu.Lock()
	now := time.Now()
	d.pruneLocked(now)
	entry, exists := d.entries[key]
	if !exists {
		if err := d.reserveLocked(key); err != nil {
			d.mu.Unlock()
			return err
		}
		d.entries[key] = deleteFlight{pending: nil, expires: now.Add(deleteTokenRetention)}
		d.mu.Unlock()
		return nil
	}
	cancel := entry.pending
	if cancel != nil {
		entry.pending = nil
		d.entries[key] = entry
	}
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

func (d *deleteFlights) commit(ctx context.Context, key deleteFlightKey) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry := d.entries[key]
	if entry.pending == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	entry.pending = nil
	d.entries[key] = entry
	return nil
}

func (d *deleteFlights) finish(key deleteFlightKey) {
	d.mu.Lock()
	d.entries[key] = deleteFlight{pending: nil, expires: time.Now().Add(deleteTokenRetention)}
	d.mu.Unlock()
}

func (d *deleteFlights) pruneLocked(now time.Time) {
	for key, entry := range d.entries {
		if !entry.expires.IsZero() && !now.Before(entry.expires) {
			delete(d.entries, key)
		}
	}
}

func (d *deleteFlights) reserveLocked(key deleteFlightKey) error {
	if len(d.entries) >= 2*actionTotalQuota {
		return deleteTokenLimit()
	}
	owned := 0
	for existing := range d.entries {
		if existing.owner == key.owner {
			owned++
		}
	}
	if owned >= actionRealmQuota {
		return deleteTokenLimit()
	}
	if d.entries == nil {
		d.entries = make(map[deleteFlightKey]deleteFlight)
	}
	return nil
}

func deleteTokenLimit() error {
	return resourcev2.NewError("RESOURCE_LIMIT", "Too many pending or recently used deletion tokens.")
}
