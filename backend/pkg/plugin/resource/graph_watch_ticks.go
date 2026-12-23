package resource

import (
	"context"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What follows the sources of the populations that the history does not record (see [graphquery.Ticks]). The registry of watches asks for an interest in the source of a type for a watch
// that names it, and the source is the one that every list of the type reads: the coordinator keeps one session for each target and audience, and the interest is one more reader of it, so that
// a window that lists the type and a watch that follows it cost the plugin one stream between them. An interest reads nothing of the session: it waits on the session's notice that something
// changed, which the coordinator sends to its readers when a batch of changes is committed, when the snapshot is replaced and when the session's state moves, and it tells the registry,
// which tells the watch. Only a synchronized stream of updates can cover a population. No timer polls a snapshot-only source.

// graphWatchTicks is what the hub of the host follows sources with: the controller's source coordinator.
type graphWatchTicks struct {
	ctrl    *controller
	windows invocation.HostWindows
	scope   *invocation.Scope
}

// backgroundInterestKey marks the context of an interest that is read for a window and that no page waits for.
type backgroundInterestKey struct{}

var _ graphquery.Ticks = (*graphWatchTicks)(nil)

// newGraphWatchTicks returns the means to follow sources, and none for a host that has no controller.
func newGraphWatchTicks(ctrl *controller, windows invocation.HostWindows) graphquery.Ticks {
	if ctrl == nil || ctrl.sources == nil {
		return nil
	}
	return &graphWatchTicks{ctrl: ctrl, windows: windows, scope: invocation.NewScope(invocation.KindWindow)}
}

// Follow uses one reader identity for the person's audience. The hub checked the transport
// stamp at registration; check the realm's native-window marker again before opening.
func (t *graphWatchTicks) Follow(ctx context.Context, principal invocation.Principal, population graphquery.LivePopulation, changed, ended func()) (func(), error) {
	if principal.Kind() != invocation.KindHost && (principal.Kind() != invocation.KindWindow || t.windows == nil || !t.windows.HostWindow(principal)) {
		return nil, resourcev2.NewError("FORBIDDEN", "A source is not followed for this caller.")
	}
	interest, cancel, err := t.hold(ctx, population)
	if err != nil {
		return nil, err
	}
	return t.serve(interest, cancel, changed, ended), nil
}

// hold takes the interest. It lives as long as its holder says: the call that takes it bounds what it asks of the plugin and nothing after, so that the end of ctx ends the interest only
// until it is held. cancel ends what the interest's context carries.
func (t *graphWatchTicks) hold(ctx context.Context, population graphquery.LivePopulation) (*sourceInterest, context.CancelFunc, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	life, cancel := context.WithCancel(context.Background())
	bound := context.AfterFunc(ctx, cancel)
	interest, err := t.open(life, population)
	if err == nil {
		err = awaitTickStream(ctx, interest)
	}
	if held := bound(); err == nil && (!held || ctx.Err() != nil) {
		err = context.Cause(ctx)
	}
	if err != nil {
		if interest != nil {
			t.ctrl.sources.releaseInterest(interest)
		}
		cancel()
		return nil, nil, err
	}
	return interest, cancel, nil
}

// Check under the session lock before waiting: a list may already be following,
// or the stream may already have failed before its native reader was attached.
func awaitTickStream(ctx context.Context, interest *sourceInterest) error {
	for {
		state, ended := tickState(interest)
		switch {
		case ended:
			return resourcev2.NewError("UNAVAILABLE", "Source updates ended before synchronization.")
		case state == sourceStateFollowing:
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-interest.changes():
		}
	}
}

func tickState(interest *sourceInterest) (string, bool) {
	s := interest.session
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.status.State
	return state, interest.read.end != nil || state == sourceStateFailed || state == sourceStateFinished || s.mode != resourcev2.SourceModeSnapshotAndUpdates
}

// serve tells what the interest hears, until its holder lets go of it or the coordinator closes it, and returns what lets go of it.
func (t *graphWatchTicks) serve(interest *sourceInterest, cancel context.CancelFunc, changed, ended func()) func() {
	notices := interest.changes()
	stop, done := make(chan struct{}), make(chan struct{})
	var letGo, stopping sync.Once
	cleanup := func() {
		cancel()
		t.ctrl.sources.releaseInterest(interest)
	}
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case _, open := <-notices:
				if _, terminal := tickState(interest); open && !terminal {
					changed()
					continue
				}
				// A permanent failure publishes a status, not necessarily a channel close.
				first := false
				letGo.Do(func() {
					first = true
					cleanup()
				})
				if first {
					ended()
				}
				return
			}
		}
	}()
	return func() {
		stopping.Do(func() { close(stop) })
		letGo.Do(cleanup)
		<-done
	}
}

// open resolves the population to the target of a source, admits it for a principal of the audience, and joins or opens the session that reads it. The interest that it returns is attached for
// notices of change; a call that fails after the interest was made returns it too, so that the caller lets go of it.
func (t *graphWatchTicks) open(ctx context.Context, population graphquery.LivePopulation) (*sourceInterest, error) {
	base := context.WithValue(t.scope.Context(ctx), skipVisualDemandKey{}, true)
	base = context.WithValue(base, backgroundInterestKey{}, true)
	route := resourcev2.AccessRoute{Connection: population.Connection}
	resolved, err := t.ctrl.ResolveTarget(base, population.Plugin, ResolveTargetRequest{Route: route, Type: population.Type, Representation: "", Scope: population.Scope})
	if err != nil {
		return nil, err
	}
	admitted, err := t.ctrl.admit(base, sourceOpenOperation, readTarget(population.Plugin, resolved.Target))
	if err != nil {
		return nil, err
	}
	// Use ViewArm.openResources' resolved binding, but require the coordinator to
	// refuse snapshot-only providers instead of silently accepting one listing.
	binding := viewdata.ResourcesBinding{
		Plugin: population.Plugin, Connection: population.Connection, Type: population.Type, Scope: resolved.Target.Scope,
		Representation: resolved.Target.Representation, Updates: viewdata.UpdatesIfSupported, First: viewdata.FirstNone,
	}
	interest, err := t.ctrl.sources.acquireBinding(admitted, population.Plugin, resolved.Target, "required", binding, false)
	if err != nil {
		return nil, err
	}
	return interest, t.ctrl.sources.attachReadInterest(interest)
}
