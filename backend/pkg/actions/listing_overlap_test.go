package actions

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type listingAnswer struct {
	list []sdkaction.Descriptor
	err  error
}

// overlapRig is a hub whose provider holds the first listing of the first type at a barrier, so that a test does what it
// likes to the route while that listing is in flight and then says what the listing gets.
type overlapRig struct {
	fixture *registryFixture
	hub     *Hub
	ctx     context.Context
	route   resourcev2.AccessRoute
	request resourcev2.ActionRequest
	// listed is the type the held listing asks for, other one that is only observed, and resetting one whose every read
	// the provider answers with a reset.
	listed, other, resetting string
	provider                 *pipelineGuardProvider
	held                     atomic.Bool
	reached                  chan struct{}
	answer                   chan listingAnswer
}

func newOverlapRig(t *testing.T) *overlapRig {
	t.Helper()
	fixture := newRegistryFixture(t, 3, 1)
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	types := fixture.catalog.Resource.Types
	rig := &overlapRig{
		fixture: fixture, hub: hub, ctx: ctx, provider: provider, route: pipelineGuardRequest(fixture).Route,
		request: pipelineGuardRequest(fixture), listed: types[0].Type, other: types[1].Type, resetting: types[2].Type,
		reached: make(chan struct{}), answer: make(chan listingAnswer),
	}
	rig.request.TypeTarget.Type = rig.listed
	fixture.p.list = func(_ context.Context, _ resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
		if typ == rig.resetting {
			return nil, resourcev2.NewError(actionResetRequired, "stale")
		}
		if typ == rig.listed && rig.held.CompareAndSwap(true, false) {
			close(rig.reached)
			answer := <-rig.answer
			return answer.list, answer.err
		}
		return fixture.list, nil
	}
	retainedDiscovery(t, hub, true)
	return rig
}

// same is what the provider says of the type, and changed is the same action with another effect.
func (rig *overlapRig) same() listingAnswer {
	return listingAnswer{list: slices.Clone(rig.fixture.list), err: nil}
}

func (rig *overlapRig) changed() listingAnswer {
	answer := rig.same()
	answer.list[0] = answer.list[0].Clone()
	answer.list[0].Effect = sdkaction.EffectWrite
	return answer
}

func providerReset() listingAnswer {
	return listingAnswer{list: nil, err: resourcev2.NewError(actionResetRequired, "stale")}
}

// hold starts a listing and returns when the provider has it. The function it returns gives the listing its answer and
// returns what the listing answered.
func (rig *overlapRig) hold(t *testing.T) func(listingAnswer) error {
	t.Helper()
	rig.held.Store(true)
	done := make(chan error, 1)
	go func() {
		_, err := rig.hub.ListTypeActions(rig.ctx, pipelineGuardPlugin, rig.route, rig.listed)
		done <- err
	}()
	<-rig.reached
	return func(answer listingAnswer) error {
		rig.answer <- answer
		return <-done
	}
}

func (rig *overlapRig) observe(t *testing.T, typ string) ActionObservation {
	t.Helper()
	_, observation, err := rig.hub.ObserveActions(rig.ctx, pipelineGuardPlugin, rig.route, typ)
	require.NoError(t, err)
	return observation
}

// requireRefused approves the run that was observed before the listing ended: the plugin says again what it said then,
// and the run is refused all the same.
func (rig *overlapRig) requireRefused(t *testing.T, observation ActionObservation) {
	t.Helper()
	require.False(t, observation.listCurrent())
	retainedDiscovery(t, rig.hub, false)
	request := rig.request
	request.ExpectedDescriptor = new(rig.fixture.list[0].Clone())
	_, err := rig.hub.Action(WithActionObservation(rig.ctx, observation), pipelineGuardPlugin, request)
	requirePipelineCode(t, err, actionResetRequired)
	require.Zero(t, rig.provider.dispatches.Load())
}

// A run observes while a listing is in flight, and waits for the person. What the listing saw contradicts it, and so
// ends it, though the listing had no evidence to compare with when it began.
func TestAListingThatContradictsAnObservationMadeUnderItEndsIt(t *testing.T) {
	for name, saw := range map[string]func(*overlapRig) listingAnswer{
		"a changed descriptor": (*overlapRig).changed,
		"a provider reset":     func(*overlapRig) listingAnswer { return providerReset() },
	} {
		t.Run(name, func(t *testing.T) {
			rig := newOverlapRig(t)
			end := rig.hold(t)
			observation := rig.observe(t, rig.listed)

			_ = end(saw(rig))

			rig.requireRefused(t, observation)
		})
	}
}

func TestAListingThatAgreesWithAnObservationMadeUnderItKeepsIt(t *testing.T) {
	rig := newOverlapRig(t)
	end := rig.hold(t)
	observation := rig.observe(t, rig.listed)

	require.NoError(t, end(rig.same()))

	require.True(t, observation.listCurrent())
}

// The evidence of a route is retired under a listing in flight: by another read that meets a reset, by a run whose plan
// is invalidated, or by the registry. The listing is of what is gone, so whatever it ends with says nothing of what is
// observed afterwards.
func TestAListingFromBeforeARetirementTouchesNothingObservedAfterIt(t *testing.T) {
	retirements := map[string]func(*testing.T, *overlapRig){
		"reset": func(t *testing.T, rig *overlapRig) {
			t.Helper()
			_, _, err := rig.hub.ObserveActions(rig.ctx, pipelineGuardPlugin, rig.route, rig.resetting)
			requirePipelineCode(t, err, actionResetRequired)
		},
		"retire": func(t *testing.T, rig *overlapRig) {
			t.Helper()
			source := rig.fixture.source(rig.ctx)
			source.Provider = rig.provider
			plan, err := rig.hub.registry.Resolve(rig.ctx, source, pipelineGuardPlugin, rig.request, nil)
			require.NoError(t, err)
			plan.Invalidate()
		},
		"invalidate": func(_ *testing.T, rig *overlapRig) {
			rig.hub.registry.Invalidate(pipelineGuardPlugin, rig.route.Connection)
		},
	}
	for name, retire := range retirements {
		for outcome, saw := range map[string]func(*overlapRig) listingAnswer{
			"a list":  (*overlapRig).changed,
			"a reset": func(*overlapRig) listingAnswer { return providerReset() },
		} {
			t.Run(name+", then "+outcome, func(t *testing.T) {
				rig := newOverlapRig(t)
				end := rig.hold(t)
				retire(t, rig)
				// A reset is the route's: it is another type's fresh evidence that a late one would take with it. A list is
				// of its type.
				typ := rig.listed
				if outcome == "a reset" {
					typ = rig.other
				}
				observation := rig.observe(t, typ)

				err := end(saw(rig))

				requirePipelineCode(t, err, actionResetRequired)
				require.True(t, observation.listCurrent())
			})
		}
	}
}
