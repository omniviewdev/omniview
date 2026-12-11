package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/evidence"
)

const (
	maxEvidenceWindowIntents     = 16
	maxEvidenceWindowCloseFences = 256
	evidenceWindowPendingTTL     = 2 * time.Minute
	evidenceWindowApprovalTTL    = 2 * time.Minute
)

var (
	errEvidenceWindowIntentBusy    = errors.New("evidence approval reservation limit reached")
	errEvidenceWindowIntentRetired = errors.New("evidence approval reservation retired")
)

type evidenceWindowIntentOwner struct {
	principal invocation.Principal
	route     evidence.Route
}

type evidenceWindowIntentKey struct {
	owner evidenceWindowIntentOwner
	token string
}

// evidenceWindowIntents owns approval attempts, not grants. The pending slot
// remains charged until its caller unwinds, even after cancellation. One slot
// per principal and route also serializes installations over the same grant.
type evidenceWindowIntents struct {
	mu                 sync.Mutex
	pending            map[evidenceWindowIntentOwner]*evidenceWindowIntent
	closed             map[evidenceWindowIntentKey]time.Time
	closeOverflowUntil time.Time
}

type evidenceWindowIntentWatch struct {
	life context.Context
	stop func() bool
}

type evidenceWindowIntent struct {
	registry *evidenceWindowIntents
	key      evidenceWindowIntentKey
	ctx      context.Context
	stopWork context.CancelFunc

	// These fields are guarded by registry.mu.
	watches   [3]evidenceWindowIntentWatch // epoch, provider, and owner
	watched   int
	stopView  context.CancelFunc
	installed bool
}

func (r *evidenceWindowIntents) reserve(ctx context.Context, principal invocation.Principal, route evidence.Route, token string) (*evidenceWindowIntent, error) {
	key := evidenceWindowIntentKey{owner: evidenceWindowIntentOwner{principal: principal, route: route}, token: token}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if ctx.Err() != nil || now.Before(r.closed[key]) {
		return nil, errEvidenceWindowIntentRetired
	}
	if len(r.pending) == maxEvidenceWindowIntents || r.pending[key.owner] != nil || now.Before(r.closeOverflowUntil) {
		return nil, errEvidenceWindowIntentBusy
	}
	ctx, stop := context.WithTimeout(ctx, evidenceWindowPendingTTL)
	i := new(evidenceWindowIntent)
	i.registry, i.key = r, key
	i.ctx, i.stopWork = ctx, stop
	if r.pending == nil {
		r.pending = make(map[evidenceWindowIntentOwner]*evidenceWindowIntent)
	}
	r.pending[key.owner] = i
	return i, nil
}

// close also fences a first Read that has not reached reserve yet. Keep a
// short, bounded replay window; if it fills, fail closed for new approvals
// rather than evicting a token that could still have an in-flight Read.
func (r *evidenceWindowIntents) close(principal invocation.Principal, route evidence.Route, token string) {
	key := evidenceWindowIntentKey{owner: evidenceWindowIntentOwner{principal: principal, route: route}, token: token}
	r.mu.Lock()
	defer r.mu.Unlock()
	if i := r.pending[key.owner]; i != nil && i.key.token == token {
		i.cancelLocked()
	}
	now := time.Now()
	until := now.Add(evidenceWindowPendingTTL)
	if _, seen := r.closed[key]; !seen && len(r.closed) == maxEvidenceWindowCloseFences {
		for k, expiry := range r.closed {
			if !now.Before(expiry) {
				delete(r.closed, k)
			}
		}
		if len(r.closed) == maxEvidenceWindowCloseFences {
			r.closeOverflowUntil = until
			return
		}
	}
	if r.closed == nil {
		r.closed = make(map[evidenceWindowIntentKey]time.Time)
	}
	r.closed[key] = until
}

func (r *evidenceWindowIntents) cancelRoute(route evidence.Route) {
	r.cancelMatching(func(owner evidenceWindowIntentOwner) bool { return owner.route == route })
}

func (r *evidenceWindowIntents) cancelProvider(pluginID string) {
	r.cancelMatching(func(owner evidenceWindowIntentOwner) bool { return owner.route.PluginID == pluginID })
}

func (r *evidenceWindowIntents) retirePrincipal(principal invocation.Principal) {
	r.cancelMatching(func(owner evidenceWindowIntentOwner) bool { return owner.principal == principal })
}

func (r *evidenceWindowIntents) cancelMatching(match func(evidenceWindowIntentOwner) bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for owner, i := range r.pending {
		if match(owner) {
			i.cancelLocked()
		}
	}
}

func (i *evidenceWindowIntent) Context() context.Context { return i.ctx }

// watch attaches each proof as soon as it is available, before doing more
// work with it. AfterFunc interrupts the caller; the synchronous check fences
// an Allow racing its asynchronous cancellation callback.
func (i *evidenceWindowIntent) watch(life context.Context) bool {
	r := i.registry
	r.mu.Lock()
	defer r.mu.Unlock()
	if !i.currentLocked() || (life != nil && life.Err() != nil) {
		i.cancelLocked()
		return false
	}
	if life != nil {
		i.watches[i.watched] = evidenceWindowIntentWatch{life: life, stop: context.AfterFunc(life, i.cancel)}
		i.watched++
	}
	return true
}

func (i *evidenceWindowIntent) current() bool {
	i.registry.mu.Lock()
	defer i.registry.mu.Unlock()
	return i.currentLocked()
}

func (i *evidenceWindowIntent) currentLocked() bool {
	if i.ctx.Err() != nil {
		return false
	}
	for _, w := range i.watches[:i.watched] {
		if w.life.Err() != nil {
			return false
		}
	}
	return true
}

// install hands Bind a revocable permit without holding the reservation lock
// across Bind or any retirement callback. Close either cancels the pending
// call or finds its permit and cancels it synchronously. Bind and reads reject
// canceled permits. On success the grant owns stop and need not keep this call
// or its context alive; paging cannot extend the grant's deadline.
func (i *evidenceWindowIntent) install(bind func(context.Context, context.CancelFunc) error) error {
	r := i.registry
	r.mu.Lock()
	if !i.currentLocked() {
		i.cancelLocked()
		r.mu.Unlock()
		return errEvidenceWindowIntentRetired
	}
	life, stop := context.WithTimeout(context.Background(), evidenceWindowApprovalTTL)
	i.stopView = stop
	r.mu.Unlock()

	err := bind(life, stop)

	r.mu.Lock()
	defer r.mu.Unlock()
	if !i.currentLocked() || life.Err() != nil {
		i.cancelLocked()
		return errEvidenceWindowIntentRetired
	}
	if err != nil {
		i.cancelLocked()
		return err
	}
	i.installed = true
	return nil
}

func (i *evidenceWindowIntent) cancel() {
	i.registry.mu.Lock()
	defer i.registry.mu.Unlock()
	i.cancelLocked()
}

func (i *evidenceWindowIntent) cancelLocked() {
	i.stopWork()
	if i.stopView != nil {
		i.stopView()
		i.stopView = nil
	}
}

// abort ends the attempt; only a successful handoff leaves the permit live.
func (i *evidenceWindowIntent) abort() {
	r := i.registry
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.pending, i.key.owner)
	for _, w := range i.watches[:i.watched] {
		w.stop()
	}
	if i.installed {
		i.stopWork()
		i.stopView = nil
	} else {
		i.cancelLocked()
	}
}
