package actions

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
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

// ruleRig is a hub whose provider can hold reads of the first type at a barrier, so that a test does what it likes to the
// route while they are in flight and then says what each of them gets. The type has two actions, and the one a run is
// approved for is the first.
type ruleRig struct {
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

func newRuleRig(t *testing.T) *ruleRig {
	t.Helper()
	fixture := newRegistryFixture(t, 3, 2)
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	types := fixture.catalog.Resource.Types
	rig := &ruleRig{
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
func (rig *ruleRig) says(changed ...int) providerAnswer {
	list := cloneDescriptors(rig.fixture.list)
	for _, i := range changed {
		list[i].Effect = sdkaction.EffectWrite
	}
	return providerAnswer{list: list, err: nil}
}

func providerReset() providerAnswer {
	return providerAnswer{list: nil, err: resourcev2.NewError(actionResetRequired, "stale")}
}

// readKind is a way to read the actions of the listed type: a discovery that observes, a listing that records nothing, and
// the read a run's plan makes.
type readKind func(*ruleRig) error

func observing(rig *ruleRig) error {
	_, _, err := rig.hub.ObserveActions(rig.ctx, pipelineGuardPlugin, rig.route, rig.listed)
	return err
}

func listing(rig *ruleRig) error {
	_, err := rig.hub.ListTypeActions(rig.ctx, pipelineGuardPlugin, rig.route, rig.listed)
	return err
}

func planning(rig *ruleRig) error {
	_, err := rig.resolve()
	return err
}

// resolve makes the plan of a run of the first action, as a window's dispatch does.
func (rig *ruleRig) resolve() (Plan, error) {
	source := rig.fixture.source(rig.ctx)
	source.Provider = rig.provider
	return rig.hub.registry.Resolve(rig.ctx, source, pipelineGuardPlugin, rig.request, nil)
}

// hold starts a read and returns when the provider has it. The function it returns answers the provider and returns what
// the read ended with.
func (rig *ruleRig) hold(read readKind) func(providerAnswer) error {
	held := &heldRead{reached: make(chan struct{}), answer: make(chan providerAnswer)}
	rig.next.Store(held)
	done := make(chan error, 1)
	go func() { done <- read(rig) }()
	<-held.reached
	return func(answer providerAnswer) error {
		held.answer <- answer
		return <-done
	}
}

func (rig *ruleRig) observe(t *testing.T, typ string) ActionObservation {
	t.Helper()
	_, observation, err := rig.hub.ObserveActions(rig.ctx, pipelineGuardPlugin, rig.route, typ)
	require.NoError(t, err)
	return observation
}

// advance records what another read says of the listed type now.
func (rig *ruleRig) advance(t *testing.T, answer providerAnswer) ActionObservation {
	t.Helper()
	rig.fixture.list = answer.list
	return rig.observe(t, rig.listed)
}

func (rig *ruleRig) holdsEvidence() bool {
	rig.hub.registry.mu.Lock()
	defer rig.hub.registry.mu.Unlock()
	for key, slot := range rig.hub.registry.observations {
		if key.typ == rig.listed && slot.revision != nil {
			return true
		}
	}
	return false
}

func requireReset(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var app *apperror.AppError
	if errors.As(err, &app) {
		require.Equal(t, actionResetRequired, app.Code)
		return
	}
	require.Equal(t, actionResetRequired, resourcev2.ErrorCode(err))
}

// requireRefused approves the run that was observed: the plugin says again what it said then, and the run is refused all
// the same.
func (rig *ruleRig) requireRefused(t *testing.T, observation ActionObservation) {
	t.Helper()
	require.False(t, observation.listCurrent())
	retainedDiscovery(t, rig.hub, false)
	request := rig.request
	request.ExpectedDescriptor = new(rig.fixture.list[0].Clone())
	_, err := rig.hub.Action(WithActionObservation(rig.ctx, observation), pipelineGuardPlugin, request)
	requirePipelineCode(t, err, actionResetRequired)
	require.Zero(t, rig.provider.dispatches.Load())
}

// Rule 1. A result that equals the entry changes nothing, whichever read began first: reads that agree never refuse each
// other.
func TestAReadThatEqualsTheEntryChangesNothing(t *testing.T) {
	for name, kind := range map[string]readKind{"observe": observing, "listing": listing, "plan": planning} {
		t.Run(name, func(t *testing.T) {
			rig := newRuleRig(t)
			end := rig.hold(kind)
			approved := rig.observe(t, rig.listed)

			require.NoError(t, end(rig.says()))

			require.True(t, approved.listCurrent())
		})
	}
}

// Rule 2. Where there is no entry a recording read records and a listing does nothing.
func TestAReadWithNoEntryToCompareWith(t *testing.T) {
	for name, tc := range map[string]struct {
		read    readKind
		records bool
	}{
		"observe": {read: observing, records: true},
		"listing": {read: listing},
		"plan":    {read: planning, records: true},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newRuleRig(t)

			require.NoError(t, tc.read(rig))

			require.Equal(t, tc.records, rig.holdsEvidence())
		})
	}
}

// A recording read whose entry went while it was under way records nothing: what it began with is gone.
func TestAReadWhoseEntryWentUnderItIsRefused(t *testing.T) {
	for name, kind := range map[string]readKind{"observe": observing, "plan": planning} {
		t.Run(name, func(t *testing.T) {
			rig := newRuleRig(t)
			end := rig.hold(kind)
			rig.hub.registry.Invalidate(pipelineGuardPlugin, rig.route.Connection)

			requireReset(t, end(rig.says()))

			require.False(t, rig.holdsEvidence())
		})
	}
}

// Two reads that began cold are not one another's: the entry the first began with went with the reset, and the second made
// its own. The first records nothing into it.
func TestAColdReadRecordsNothingIntoAnEntryMadeAfterItsOwnWent(t *testing.T) {
	for name, kinds := range map[string]struct{ first, second readKind }{
		"observe, then observe": {first: observing, second: observing},
		"observe, then plan":    {first: observing, second: planning},
		"plan, then observe":    {first: planning, second: observing},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newRuleRig(t)
			endFirst := rig.hold(kinds.first)
			_, _, err := rig.hub.ObserveActions(rig.ctx, pipelineGuardPlugin, rig.route, rig.resetting)
			requirePipelineCode(t, err, actionResetRequired)
			endSecond := rig.hold(kinds.second)

			requireReset(t, endFirst(rig.says(0)))
			require.False(t, rig.holdsEvidence())

			require.NoError(t, endSecond(rig.says()))
			require.True(t, rig.holdsEvidence())
		})
	}
}

// Rule 3. A recording read that saw the entry's revision when it began, and finds it there still, advances it.
func TestARecordingReadAdvancesTheEntryItBeganWith(t *testing.T) {
	for name, kind := range map[string]readKind{"observe": observing, "plan": planning} {
		t.Run(name, func(t *testing.T) {
			rig := newRuleRig(t)
			before := rig.observe(t, rig.listed)

			require.NoError(t, rig.hold(kind)(rig.says(1)))

			require.False(t, before.listCurrent())
			require.True(t, before.current(rig.fixture.list[0].ID), "the action that did not change keeps its approval")
			require.True(t, rig.holdsEvidence())
		})
	}
}

// Rule 4. Any other difference removes the entry: nothing says which of the two is the newer. A recording read is refused
// with it. A listing records nothing, so what it read is safe to answer.
func TestAnyOtherDifferenceRemovesTheEntry(t *testing.T) {
	// An entry that was made after the read began, which may have been cold or have seen nothing yet.
	for name, tc := range map[string]struct {
		kind    readKind
		refused bool
	}{
		"observe": {kind: observing, refused: true},
		"listing": {kind: listing},
		"plan":    {kind: planning, refused: true},
	} {
		t.Run(name+", an entry made after it began", func(t *testing.T) {
			rig := newRuleRig(t)
			end := rig.hold(tc.kind)
			approved := rig.observe(t, rig.listed)

			err := end(rig.says(0))

			if tc.refused {
				requireReset(t, err)
			} else {
				require.NoError(t, err)
			}

			require.False(t, rig.holdsEvidence())
			rig.requireRefused(t, approved)
		})
	}
	// An entry that moved while a recording read was under way.
	for name, kind := range map[string]readKind{"observe": observing, "plan": planning} {
		t.Run(name+", an entry that moved under it", func(t *testing.T) {
			rig := newRuleRig(t)
			rig.observe(t, rig.listed)
			end := rig.hold(kind)
			approved := rig.advance(t, rig.says(1))

			requireReset(t, end(rig.says(0)))

			require.False(t, rig.holdsEvidence())
			require.False(t, approved.current(rig.fixture.list[0].ID))
		})
	}
	// A listing records nothing, so it has no entry of its own to advance, however long the entry has stood.
	t.Run("listing, an entry from before it began", func(t *testing.T) {
		rig := newRuleRig(t)
		approved := rig.observe(t, rig.listed)

		require.NoError(t, rig.hold(listing)(rig.says(1)))

		require.False(t, rig.holdsEvidence())
		rig.requireRefused(t, approved)
	})
}

// Rule 5. A provider reset retires the route, always: whatever has happened to the route since the read began.
func TestAResetRetiresTheRoute(t *testing.T) {
	for name, kind := range map[string]readKind{"observe": observing, "listing": listing, "plan": planning} {
		for when, meanwhile := range map[string]func(*testing.T, *ruleRig){
			"with the entry it began with": func(*testing.T, *ruleRig) {},
			"after another reset": func(t *testing.T, rig *ruleRig) {
				t.Helper()
				_, _, err := rig.hub.ObserveActions(rig.ctx, pipelineGuardPlugin, rig.route, rig.resetting)
				requirePipelineCode(t, err, actionResetRequired)
			},
			"after an invalidation": func(_ *testing.T, rig *ruleRig) {
				rig.hub.registry.Invalidate(pipelineGuardPlugin, rig.route.Connection)
			},
		} {
			t.Run(name+", "+when, func(t *testing.T) {
				rig := newRuleRig(t)
				end := rig.hold(kind)
				meanwhile(t, rig)
				approved, elsewhere := rig.observe(t, rig.listed), rig.observe(t, rig.other)

				requireReset(t, end(providerReset()))

				require.False(t, elsewhere.listCurrent())
				rig.requireRefused(t, approved)
			})
		}
	}
}

// A provider that rejects a plan has reset, even when the plan's own evidence has been replaced or removed since.
func TestARejectedPlanRetiresTheRoute(t *testing.T) {
	for name, meanwhile := range map[string]func(*testing.T, *ruleRig){
		"with its evidence": func(*testing.T, *ruleRig) {},
		"after its evidence moved": func(t *testing.T, rig *ruleRig) {
			t.Helper()
			rig.advance(t, rig.says(0))
		},
		"after a listing removed its evidence": func(t *testing.T, rig *ruleRig) {
			t.Helper()
			require.NoError(t, rig.hold(listing)(rig.says(0)))
		},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newRuleRig(t)
			elsewhere := rig.observe(t, rig.other)
			plan, err := rig.resolve()
			require.NoError(t, err)
			meanwhile(t, rig)

			plan.Invalidate()

			require.False(t, elsewhere.listCurrent())
		})
	}
}

// Two listings that overlap both meet a reset: the second retires what was observed between them as the first retired what
// was there before.
func TestTheSecondOfTwoOverlappingResetsRetiresTheRouteAgain(t *testing.T) {
	rig := newRuleRig(t)
	first := rig.hold(listing)
	second := rig.hold(listing)
	requireReset(t, first(providerReset()))
	elsewhere := rig.observe(t, rig.other)

	requireReset(t, second(providerReset()))

	require.False(t, elsewhere.listCurrent())
}

// A reset of a read from before the source moved says nothing of what is observed under the source's new stamp.
func TestAResetUnderAnOldStampRetiresNothingNew(t *testing.T) {
	for name, kind := range map[string]readKind{"observe": observing, "listing": listing, "plan": planning} {
		t.Run(name, func(t *testing.T) {
			rig := newRuleRig(t)
			end := rig.hold(kind)
			rig.fixture.catalog.Stamp.Changes++
			approved, elsewhere := rig.observe(t, rig.listed), rig.observe(t, rig.other)

			require.Error(t, end(providerReset()))

			require.True(t, approved.listCurrent())
			require.True(t, elsewhere.listCurrent())
		})
	}
}

// A window's read whose flight was retired under it, or whose route catalog was replaced, records nothing. What it read is
// still compared with the evidence there is: an answer that contradicts an observation ends it (rule 4).
func TestAFlightThatMayNotRecordStillEndsWhatItContradicts(t *testing.T) {
	ways := map[string]func(*testing.T, *ruleRig, *atomic.Int64){
		// Another action's plan is rejected, which retires the route's flights with its catalog.
		"another plan was rejected": func(t *testing.T, rig *ruleRig, _ *atomic.Int64) {
			t.Helper()
			request := rig.request
			request.TypeTarget = new(*request.TypeTarget)
			request.TypeTarget.Type = rig.other
			source := rig.fixture.source(rig.ctx)
			source.Provider = rig.provider
			plan, err := rig.hub.registry.Resolve(rig.ctx, source, pipelineGuardPlugin, request, nil)
			require.NoError(t, err)
			plan.Invalidate()
		},
		"the registry dropped the connection": func(_ *testing.T, rig *ruleRig, _ *atomic.Int64) {
			rig.hub.registry.Invalidate(pipelineGuardPlugin, rig.route.Connection)
		},
		// The catalog aged out and another read loaded it again.
		"the route catalog was loaded again": func(t *testing.T, rig *ruleRig, later *atomic.Int64) {
			t.Helper()
			later.Store(int64(2 * registryFreshness))
			source := rig.fixture.source(rig.ctx)
			source.Provider = rig.provider
			_, err := rig.hub.registry.List(rig.ctx, source, pipelineGuardPlugin, rig.route, rig.other)
			require.NoError(t, err)
		},
	}
	for name, way := range ways {
		for answer, tc := range map[string]struct {
			changed []int
			stands  bool
		}{
			"with another answer":  {changed: []int{0}},
			"with the same answer": {stands: true},
		} {
			t.Run(name+", "+answer, func(t *testing.T) {
				rig := newRuleRig(t)
				var later atomic.Int64
				start := time.Now()
				rig.hub.registry.now = func() time.Time { return start.Add(time.Duration(later.Load())) }
				end := rig.hold(planning)
				way(t, rig, &later)
				approved := rig.observe(t, rig.listed)

				requireReset(t, end(rig.says(tc.changed...)))

				if tc.stands {
					require.True(t, approved.listCurrent())
					return
				}
				require.False(t, rig.holdsEvidence())
				rig.requireRefused(t, approved)
			})
		}
	}
}

// An answer that arrives when the read can no longer be held to the route, its caller having given up, is given to no one.
// It is compared with the evidence all the same.
func TestAnAnswerThatComesTooLateForItsCallerStillEndsWhatItContradicts(t *testing.T) {
	for name, kind := range map[string]readKind{"observe": observing, "listing": listing, "plan": planning} {
		t.Run(name, func(t *testing.T) {
			rig := newRuleRig(t)
			base := rig.ctx
			caller, giveUp := context.WithCancel(base)
			defer giveUp()
			rig.ctx = caller
			end := rig.hold(kind)
			rig.ctx = base
			approved := rig.observe(t, rig.listed)
			giveUp()

			require.Error(t, end(rig.says(0)))

			require.False(t, rig.holdsEvidence())
			rig.requireRefused(t, approved)
		})
	}
}

// A listing records nothing, so a read under way when it ends is compared with what was there before it: the listing hides
// no later contradiction.
func TestAListingHidesNoLaterContradiction(t *testing.T) {
	for name, later := range map[string]func(*ruleRig) providerAnswer{
		"a changed descriptor": func(rig *ruleRig) providerAnswer { return rig.says(0, 1) },
		"a provider reset":     func(*ruleRig) providerAnswer { return providerReset() },
	} {
		t.Run(name, func(t *testing.T) {
			rig := newRuleRig(t)
			endListing := rig.hold(listing)
			approved := rig.observe(t, rig.listed)
			endObservation := rig.hold(observing)

			require.NoError(t, endListing(rig.says(1)))
			requireReset(t, endObservation(later(rig)))

			rig.requireRefused(t, approved)
		})
	}
}
