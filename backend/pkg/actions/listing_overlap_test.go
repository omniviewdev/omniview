package actions

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type providerAnswer struct {
	list []sdkaction.Descriptor
	err  error
}

// heldRead is one read of the listed type that stops in the provider until the test answers it.
type heldRead struct {
	reached chan struct{}
	answer  chan providerAnswer
}

// overlapRig is a hub whose provider can hold reads of the first type at a barrier, so that a test does what it likes to
// the route while they are in flight and then says what each of them gets. The type has two actions, and the one a run is
// approved for is the first.
type overlapRig struct {
	fixture *registryFixture
	hub     *Hub
	ctx     context.Context
	route   resourcev2.AccessRoute
	request resourcev2.ActionRequest
	// listed is the type whose reads can be held, other one that is only observed, and resetting one whose every read the
	// provider answers with a reset.
	listed, other, resetting string
	provider                 *pipelineGuardProvider
	next                     atomic.Pointer[heldRead]
}

func newOverlapRig(t *testing.T) *overlapRig {
	t.Helper()
	fixture := newRegistryFixture(t, 3, 2)
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	types := fixture.catalog.Resource.Types
	rig := &overlapRig{
		fixture: fixture, hub: hub, ctx: ctx, provider: provider, route: pipelineGuardRequest(fixture).Route,
		request: pipelineGuardRequest(fixture), listed: types[0].Type, other: types[1].Type, resetting: types[2].Type,
	}
	rig.request.TypeTarget.Type, rig.request.Action = rig.listed, fixture.list[0].ID
	fixture.p.list = func(_ context.Context, _ resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
		if typ == rig.resetting {
			return nil, resourcev2.NewError(actionResetRequired, "stale")
		}
		if typ == rig.listed {
			if held := rig.next.Swap(nil); held != nil {
				close(held.reached)
				answer := <-held.answer
				return answer.list, answer.err
			}
		}
		return fixture.list, nil
	}
	retainedDiscovery(t, hub, true)
	return rig
}

// says is what the provider says of the type with the actions at the given positions changed.
func (rig *overlapRig) says(changed ...int) providerAnswer {
	list := cloneDescriptors(rig.fixture.list)
	for _, i := range changed {
		list[i].Effect = sdkaction.EffectWrite
	}
	return providerAnswer{list: list, err: nil}
}

func providerReset() providerAnswer {
	return providerAnswer{list: nil, err: resourcev2.NewError(actionResetRequired, "stale")}
}

// hold starts read and returns when the provider has it. The function it returns answers the provider and returns what
// the read ended with.
func (rig *overlapRig) hold(read func() error) func(providerAnswer) error {
	held := &heldRead{reached: make(chan struct{}), answer: make(chan providerAnswer)}
	rig.next.Store(held)
	done := make(chan error, 1)
	go func() { done <- read() }()
	<-held.reached
	return func(answer providerAnswer) error {
		held.answer <- answer
		return <-done
	}
}

func (rig *overlapRig) holdListing() func(providerAnswer) error {
	return rig.hold(func() error {
		_, err := rig.hub.ListTypeActions(rig.ctx, pipelineGuardPlugin, rig.route, rig.listed)
		return err
	})
}

func (rig *overlapRig) holdObservation() func(providerAnswer) error {
	return rig.hold(func() error {
		_, _, err := rig.hub.ObserveActions(rig.ctx, pipelineGuardPlugin, rig.route, rig.listed)
		return err
	})
}

func (rig *overlapRig) observe(t *testing.T, typ string) ActionObservation {
	t.Helper()
	_, observation, err := rig.hub.ObserveActions(rig.ctx, pipelineGuardPlugin, rig.route, typ)
	require.NoError(t, err)
	return observation
}

// requireRefused approves the run that was observed: the plugin says again what it said then, and the run is refused all
// the same.
func (rig *overlapRig) requireRefused(t *testing.T, observation ActionObservation) {
	t.Helper()
	retainedDiscovery(t, rig.hub, false)
	request := rig.request
	request.ExpectedDescriptor = new(rig.fixture.list[0].Clone())
	_, err := rig.hub.Action(WithActionObservation(rig.ctx, observation), pipelineGuardPlugin, request)
	requirePipelineCode(t, err, actionResetRequired)
	require.Zero(t, rig.provider.dispatches.Load())
}

// A listing records nothing, so it moves no evidence: a read that was under way when it ended is compared with what was
// there before, and ends the approval as it would with no listing at all.
func TestAListingHidesNoLaterContradiction(t *testing.T) {
	for name, tc := range map[string]struct {
		later     func(*overlapRig) providerAnswer
		otherGone bool
	}{
		"a changed descriptor": {later: func(r *overlapRig) providerAnswer { return r.says(0, 1) }},
		// A reset is the route's, so it takes the other types' evidence with it.
		"a provider reset": {later: func(*overlapRig) providerAnswer { return providerReset() }, otherGone: true},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newOverlapRig(t)
			endListing := rig.holdListing()
			approved := rig.observe(t, rig.listed)
			elsewhere := rig.observe(t, rig.other)
			endObservation := rig.holdObservation()

			require.NoError(t, endListing(rig.says(1)))
			requirePipelineCode(t, endObservation(tc.later(rig)), actionResetRequired)

			require.Equal(t, !tc.otherGone, elsewhere.listCurrent())
			rig.requireRefused(t, approved)
		})
	}
}

// What a listing ends with is compared with the entry that is there then, whenever it was made.
func TestAListingEndsTheEvidenceItContradicts(t *testing.T) {
	for name, tc := range map[string]struct {
		saw     func(*overlapRig) providerAnswer
		current bool
		// otherGone says that the evidence of another type of the route ends too.
		otherGone bool
	}{
		"the same descriptors": {saw: func(r *overlapRig) providerAnswer { return r.says() }, current: true},
		"a changed descriptor": {saw: func(r *overlapRig) providerAnswer { return r.says(0) }},
		// Stricter than a read that records, which keeps the approval of an action that did not change.
		"another action changed": {saw: func(r *overlapRig) providerAnswer { return r.says(1) }},
		"a provider reset":       {saw: func(*overlapRig) providerAnswer { return providerReset() }, otherGone: true},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newOverlapRig(t)
			endListing := rig.holdListing()
			approved := rig.observe(t, rig.listed)
			elsewhere := rig.observe(t, rig.other)

			_ = endListing(tc.saw(rig))

			require.Equal(t, !tc.otherGone, elsewhere.listCurrent())
			require.Equal(t, tc.current, approved.listCurrent())
			if !tc.current {
				rig.requireRefused(t, approved)
			}
		})
	}
}

// resolve makes the plan of a run of the first action, as a window's dispatch does, on a source that records.
func (rig *overlapRig) resolve(t *testing.T) Plan {
	t.Helper()
	source := rig.fixture.source(rig.ctx)
	source.Provider = rig.provider
	plan, err := rig.hub.registry.Resolve(rig.ctx, source, pipelineGuardPlugin, rig.request, nil)
	require.NoError(t, err)
	return plan
}

// A provider that rejects a plan says that the route has moved. A listing that ended the plan's evidence first does not
// make that unsaid.
func TestAListingHidesNoLaterRejectionOfAPlan(t *testing.T) {
	rig := newOverlapRig(t)
	elsewhere := rig.observe(t, rig.other)
	plan := rig.resolve(t)
	require.NoError(t, rig.holdListing()(rig.says(0)))
	require.True(t, elsewhere.listCurrent())

	plan.Invalidate()

	require.False(t, elsewhere.listCurrent())
}

// A first read of the type has an entry and no answer yet: nothing says that it will agree with the listing, so the entry
// goes, and the read is refused when it ends. A reset that it ends with is the route's all the same.
func TestAListingEndsAReadThatIsUnderWayWithNoAnswerYet(t *testing.T) {
	for name, tc := range map[string]struct {
		later     func(*overlapRig) providerAnswer
		otherGone bool
	}{
		"then answers":       {later: func(r *overlapRig) providerAnswer { return r.says() }},
		"then meets a reset": {later: func(*overlapRig) providerAnswer { return providerReset() }, otherGone: true},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newOverlapRig(t)
			endListing := rig.holdListing()
			elsewhere := rig.observe(t, rig.other)
			endObservation := rig.holdObservation()

			require.NoError(t, endListing(rig.says()))
			requirePipelineCode(t, endObservation(tc.later(rig)), actionResetRequired)

			require.Equal(t, !tc.otherGone, elsewhere.listCurrent())
		})
	}
}

// The evidence of a route is retired under a listing in flight: by another read that meets a reset, by a run whose plan
// is invalidated, or by the registry. A list is still compared with whatever entry is there when it ends. A reset is from
// before the retirement and says nothing of the route any more: it takes the entry of the listed type only.
func TestAListingAcrossARetirement(t *testing.T) {
	retirements := map[string]func(*testing.T, *overlapRig){
		"reset": func(t *testing.T, rig *overlapRig) {
			t.Helper()
			_, _, err := rig.hub.ObserveActions(rig.ctx, pipelineGuardPlugin, rig.route, rig.resetting)
			requirePipelineCode(t, err, actionResetRequired)
		},
		"retire": func(t *testing.T, rig *overlapRig) {
			t.Helper()
			plan := rig.resolve(t)
			plan.Invalidate()
		},
		"invalidate": func(_ *testing.T, rig *overlapRig) {
			rig.hub.registry.Invalidate(pipelineGuardPlugin, rig.route.Connection)
		},
	}
	endings := map[string]struct {
		saw           func(*overlapRig) providerAnswer
		listedCurrent bool
	}{
		"the same list":  {saw: func(r *overlapRig) providerAnswer { return r.says() }, listedCurrent: true},
		"a changed list": {saw: func(r *overlapRig) providerAnswer { return r.says(0) }},
		"a reset":        {saw: func(*overlapRig) providerAnswer { return providerReset() }},
	}
	for name, retire := range retirements {
		for ending, tc := range endings {
			t.Run(name+", then "+ending, func(t *testing.T) {
				rig := newOverlapRig(t)
				endListing := rig.holdListing()
				retire(t, rig)
				listed, elsewhere := rig.observe(t, rig.listed), rig.observe(t, rig.other)

				_ = endListing(tc.saw(rig))

				require.Equal(t, tc.listedCurrent, listed.listCurrent())
				require.True(t, elsewhere.listCurrent())
			})
		}
	}
}
