package actions

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A press on chosen objects is stopped by a call of its own (lanePlanStop), so that the call that pressed is still
// answered with what was written. The window names each press by a token.

const (
	// planStopLife is how long a stop is kept for a press that has not arrived: the two calls may arrive in either order.
	planStopLife = time.Minute
	// maxPlanStops bounds the presses that run and the stops that wait for theirs.
	maxPlanStops = 256
	// maxWaitingStops is how many stops of one window wait for a press: its oldest makes way, so a page that stops what
	// it never pressed fills no other window's places.
	maxWaitingStops = 8
)

// errPlanStopped is why the call of a stopped press counts as over: the person said so.
var errPlanStopped = errors.New("the person stopped the run")

type planStopKey struct {
	owner         invocation.Principal
	plugin, token string
}

type planStop struct {
	// stop is nil for a stop that waits for its press.
	stop    context.CancelCauseFunc
	expires time.Time
}

type planStops struct {
	mu      sync.Mutex
	entries map[planStopKey]planStop
}

// planStopKeyOf is the press that token names, of the calling window alone.
func planStopKeyOf(caller invocation.Principal, pluginID, token string) (planStopKey, error) {
	if parsed, err := uuid.Parse(token); err != nil || parsed.String() != token {
		return planStopKey{}, resourcev2.NewError("INVALID_REQUEST", "A run on chosen objects is named by a UUID.")
	}
	return planStopKey{owner: caller, plugin: pluginID, token: token}, nil
}

// begin keeps how the press of key is stopped until the function it answers is called, and stops it at once where its
// stop came first.
func (p *planStops) begin(key planStopKey, stop context.CancelCauseFunc) (func(), error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, held := p.entries[key]
	switch {
	case held && entry.stop != nil:
		return nil, resourcev2.NewError("INVALID_REQUEST", "This name of a run is in use.")
	case held:
		stop(errPlanStopped)
	case !p.roomLocked():
		return nil, resourcev2.NewError("RESOURCE_LIMIT", "Too many runs on chosen objects are waiting.")
	}
	p.entries[key] = planStop{stop: stop, expires: time.Time{}}
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.entries, key)
	}, nil
}

// stop ends the press of key as though its window's call were over. A press that has not arrived is stopped as it does.
func (p *planStops) stop(key planStopKey) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, held := p.entries[key]
	if entry.stop != nil {
		entry.stop(errPlanStopped)
		return nil
	}
	if !held {
		p.makeWayLocked(key.owner)
		if !p.roomLocked() {
			return resourcev2.NewError("RESOURCE_LIMIT", "Too many runs on chosen objects are waiting.")
		}
	}
	p.entries[key] = planStop{stop: nil, expires: time.Now().Add(planStopLife)}
	return nil
}

// makeWayLocked drops the oldest waiting stop of a window that has as many as it may.
func (p *planStops) makeWayLocked(owner invocation.Principal) {
	var oldest planStopKey
	var first time.Time
	waiting := 0
	for key, entry := range p.entries {
		if entry.stop == nil && key.owner == owner {
			waiting++
			if first.IsZero() || entry.expires.Before(first) {
				oldest, first = key, entry.expires
			}
		}
	}
	if waiting >= maxWaitingStops {
		delete(p.entries, oldest)
	}
}

func (p *planStops) roomLocked() bool {
	if p.entries == nil {
		p.entries = map[planStopKey]planStop{}
	}
	now := time.Now()
	for key, entry := range p.entries {
		if entry.stop == nil && now.After(entry.expires) {
			delete(p.entries, key)
		}
	}
	return len(p.entries) < maxPlanStops
}
