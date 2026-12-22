package actions

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// retainedDiscovery makes every source the hub acquires a retained discovery, or ends that: the relay reads a catalog, and
// observes what it will run, as a retained discovery, and runs it on an ordinary source.
func retainedDiscovery(t *testing.T, hub *Hub, retained bool) {
	t.Helper()
	host, ok := hub.host.(diagnosticHost)
	require.True(t, ok)
	host.source.Discovery = retained
	hub.host = host
}

// Listing more types than the registry keeps evidence of takes nothing from a pending run: what it was asked about stays
// current, and the run is dispatched.
func TestListingsLeaveAPendingObservationCurrent(t *testing.T) {
	const types = registryTypeLimit + 88
	fixture := newRegistryFixture(t, types, 1)
	hub, provider, window := newPipelineGuardHub(t, fixture, nil)
	// Eviction takes the entry seen longest ago: a clock that always moves makes which one that is a fact.
	clock := time.Unix(0, 0)
	hub.registry.now = func() time.Time {
		clock = clock.Add(time.Millisecond)
		return clock
	}
	request := pipelineGuardRequest(fixture)
	request.TypeTarget.Type = fixture.catalog.Resource.Types[0].Type
	retainedDiscovery(t, hub, true)
	list, observation, err := hub.ObserveActions(window, pipelineGuardPlugin, request.Route, request.TypeTarget.Type)
	require.NoError(t, err)
	request.ExpectedDescriptor = new(list[0].Clone())

	for _, typ := range fixture.catalog.Resource.Types {
		listed, listErr := hub.ListTypeActions(window, pipelineGuardPlugin, request.Route, typ.Type)
		require.NoError(t, listErr)
		require.Len(t, listed, 1)
	}

	require.True(t, observation.listCurrent())
	retainedDiscovery(t, hub, false)
	_, err = hub.Action(WithActionObservation(window, observation), pipelineGuardPlugin, request)
	require.NoError(t, err)
	require.EqualValues(t, 1, provider.dispatches.Load())
}

// A listing records no evidence, but what it reads is still held to the evidence there is: a plugin that no longer says
// what the person is being asked about ends that observation, as a read that observes does.
func TestAListingRetiresTheEvidenceItContradicts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*registryFixture)
		current bool
	}{
		{name: "the same advertisement", change: func(*registryFixture) {}, current: true},
		{name: "a changed descriptor", change: func(f *registryFixture) { f.list[0].Effect = sdkaction.EffectWrite }},
		{name: "a provider reset", change: func(f *registryFixture) {
			f.p.list = func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
				return nil, resourcev2.NewError(actionResetRequired, "stale")
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			hub, _, window := newPipelineGuardHub(t, fixture, nil)
			route, typ := pipelineGuardRequest(fixture).Route, fixture.catalog.Resource.Types[0].Type
			retainedDiscovery(t, hub, true)
			_, observation, err := hub.ObserveActions(window, pipelineGuardPlugin, route, typ)
			require.NoError(t, err)

			tc.change(fixture)
			_, _ = hub.ListTypeActions(window, pipelineGuardPlugin, route, typ)

			require.Equal(t, tc.current, observation.listCurrent())
		})
	}
}

// A provider that resets says so of the route and not of one type: it retires what was observed of every type of it, and a
// listing of a type that has no evidence passes that on.
func TestAResetAListingMeetsRetiresTheOtherTypesEvidence(t *testing.T) {
	fixture := newRegistryFixture(t, 2, 1)
	hub, _, window := newPipelineGuardHub(t, fixture, nil)
	route := pipelineGuardRequest(fixture).Route
	observed, listed := fixture.catalog.Resource.Types[0].Type, fixture.catalog.Resource.Types[1].Type
	retainedDiscovery(t, hub, true)
	_, observation, err := hub.ObserveActions(window, pipelineGuardPlugin, route, observed)
	require.NoError(t, err)
	fixture.p.list = func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
		return nil, resourcev2.NewError(actionResetRequired, "stale")
	}

	_, err = hub.ListTypeActions(window, pipelineGuardPlugin, route, listed)

	requirePipelineCode(t, err, actionResetRequired)
	require.False(t, observation.listCurrent())
}

// A listing is admitted as its caller's own read of the type: what the policy refuses it, it refuses before the plugin is
// asked.
func TestAListingIsAdmittedAsItsCaller(t *testing.T) {
	var admitted []string
	policy := invocation.AuthorizeFunc(func(principal invocation.Principal, operation string, target invocation.Target) error {
		admitted = append(admitted, string(principal.Kind())+" "+operation+" "+target.ResourceType)
		if principal.Kind() == invocation.KindAgent {
			return resourcev2.NewError("FORBIDDEN", "no")
		}
		return nil
	})
	fixture := newRegistryFixture(t, 1, 1)
	hub, provider, _ := newPipelineGuardHub(t, fixture, policy)
	route, typ := pipelineGuardRequest(fixture).Route, fixture.catalog.Resource.Types[0].Type

	list, err := hub.ListTypeActions(invocation.ForAgent("session").Context(t.Context()), pipelineGuardPlugin, route, typ)

	requirePipelineCode(t, err, "FORBIDDEN")
	require.Empty(t, list)
	require.Zero(t, provider.calls.Load())
	require.Equal(t, []string{"agent resource.GetActions " + typ}, admitted)
}
