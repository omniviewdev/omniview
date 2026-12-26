package actions

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	deleteTokenRetention = 30 * time.Second
	deleteTokenUUIDBytes = 36
	deleteTokenTimeBytes = 19 // A positive int64 in decimal.
)

// Both fields identify an attempt; the nonce alone does not identify the token.
type deleteToken struct {
	issuedAtMillis int64
	nonce          uuid.UUID
}

type deleteFlightKey struct {
	owner  invocation.Principal
	plugin string
	token  deleteToken
}

type deleteFlight struct {
	pending context.CancelFunc // nil after commit or withdrawal
	expires time.Time          // nonzero only for a replay refusal marker
	// approved is set by the person's yes: a withdrawal from the window takes nothing back after it.
	approved bool
	// withdrawn keeps a withdrawal that came after the yes, for a question asked again.
	withdrawn bool
}

// deleteFlights stores no action arguments or results. Markers cover both
// transport reorderings: withdrawal before admission, and withdrawal after
// native completion but before the reply reaches the caller.
type deleteFlights struct {
	mu      sync.Mutex
	entries map[deleteFlightKey]deleteFlight
}

func parseDeleteToken(raw string) (deleteToken, error) {
	if len(raw) > deleteTokenTimeBytes+1+deleteTokenUUIDBytes {
		return deleteToken{}, invalidDeleteToken()
	}
	timestamp, identifier, separated := strings.Cut(raw, ".")
	if !separated || len(identifier) != deleteTokenUUIDBytes {
		return deleteToken{}, invalidDeleteToken()
	}
	millis, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || millis <= 0 || strconv.FormatInt(millis, 10) != timestamp {
		return deleteToken{}, invalidDeleteToken()
	}
	id, err := uuid.Parse(identifier)
	if err != nil || id.Version() != 4 || id.Variant() != uuid.RFC4122 || id.String() != identifier {
		return deleteToken{}, invalidDeleteToken()
	}
	return deleteToken{issuedAtMillis: millis, nonce: id}, nil
}

func invalidDeleteToken() error {
	return invalidDelete("Deletion requires a Unix millisecond timestamp followed by a canonical UUIDv4.")
}

func (t deleteToken) checkAdmission(now time.Time) error {
	millis := now.UnixMilli()
	if t.issuedAtMillis > millis {
		return invalidDelete("The deletion token timestamp is in the future.")
	}
	if millis-t.issuedAtMillis >= deleteTokenRetention.Milliseconds() {
		return context.DeadlineExceeded
	}
	return nil
}

// WithdrawDelete revokes pending work without cancelling its result transport.
// Acknowledgment neither grants permission nor reports another owner's state.
func (h *Hub) WithdrawDelete(ctx context.Context, pluginID, token string) (bool, error) {
	parsed, err := parseDeleteToken(token)
	if err != nil {
		return false, err
	}
	target := pluginTarget(pluginID).Invocation(DeleteActionID)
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
	key := deleteFlightKey{owner: caller.Principal(), plugin: pluginID, token: parsed}
	if err = h.deletions.withdraw(key); err != nil {
		return false, err
	}
	return true, nil
}

// deleteMarkerLife is how long a finished or withdrawn token is remembered: as long as a question asked with it can still be answered.
const deleteMarkerLife = questionLife + deleteTokenRetention

// begin admits one attempt. answered says that the call is a yes to a live question, which carries the question's own token: its age is the question's to bound.
func (d *deleteFlights) begin(ctx context.Context, key deleteFlightKey, cancel context.CancelFunc, answered bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	now := time.Now()
	// Expiry begins before transport submission, not when Run reaches Go.
	if err := key.token.checkAdmission(now); err != nil && (!answered || !errors.Is(err, context.DeadlineExceeded)) {
		return err
	}
	d.pruneLocked(now)
	if _, exists := d.entries[key]; exists {
		return invalidDelete("This deletion token has already been used or withdrawn.")
	}
	// A window has one question at a time. A second request is refused here, before it has a run of its own: it is never offered to the person,
	// so nothing is journaled for it, and it cannot queue behind the pending question for a later dialog the person did not expect.
	for existing, entry := range d.entries {
		// One that has its yes asks nothing more, and may take long: it holds no question of other objects back.
		if existing.owner == key.owner && entry.pending != nil && !entry.approved {
			return deleteQuestionPending()
		}
	}
	if err := d.reserveLocked(key); err != nil {
		return err
	}
	d.entries[key] = deleteFlight{pending: cancel, expires: time.Time{}, approved: false, withdrawn: false}
	return nil
}

// release forgets a flight that did nothing but answer its question, unless the window withdrew it meanwhile.
func (d *deleteFlights) release(key deleteFlightKey) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if entry, exists := d.entries[key]; exists && entry.pending != nil {
		delete(d.entries, key)
		return
	}
	// Withdrawn: the token stays spent.
	d.entries[key] = deleteFlight{pending: nil, expires: time.Now().Add(deleteMarkerLife), approved: false, withdrawn: false}
}

func (d *deleteFlights) withdraw(key deleteFlightKey) error {
	d.mu.Lock()
	now := time.Now()
	d.pruneLocked(now)
	entry, exists := d.entries[key]
	if !exists {
		err := d.rememberWithdrawalLocked(key, now)
		d.mu.Unlock()
		return err
	}
	cancel := entry.pending
	if entry.approved {
		cancel = nil
		entry.withdrawn = true
		d.entries[key] = entry
	}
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

func (d *deleteFlights) rememberWithdrawalLocked(key deleteFlightKey, now time.Time) error {
	// A token of any age is remembered: a question answered late sends its call with the token it was asked with.
	if err := key.token.checkAdmission(now); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if err := d.reserveLocked(key); err != nil {
		return err
	}
	// The token is not from the future, so this covers its entire admission
	// lifetime. Active and finished requests are acknowledged independently.
	d.entries[key] = deleteFlight{pending: nil, expires: now.Add(deleteMarkerLife), approved: false, withdrawn: false}
	return nil
}

// approve records the person's yes to the pending question, unless it was withdrawn first.
func (d *deleteFlights) approve(key deleteFlightKey) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry := d.entries[key]
	if entry.pending == nil {
		return context.Canceled
	}
	entry.approved = true
	d.entries[key] = entry
	return nil
}

// reopen has the approved flight wait for another answer, unless the window has withdrawn it since the yes.
func (d *deleteFlights) reopen(key deleteFlightKey) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	entry := d.entries[key]
	if entry.pending == nil || entry.withdrawn {
		return context.Canceled
	}
	entry.approved = false
	d.entries[key] = entry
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
	d.entries[key] = deleteFlight{pending: nil, expires: time.Now().Add(deleteMarkerLife), approved: false, withdrawn: false}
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

func deleteQuestionPending() error {
	return resourcev2.NewError("CONFLICT", "A deletion is already waiting for confirmation. Answer it first.")
}

func deleteTokenLimit() error {
	return resourcev2.NewError("RESOURCE_LIMIT", "Too many pending or recently used deletion tokens.")
}
