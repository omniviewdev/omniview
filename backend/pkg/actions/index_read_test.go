package actions

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The index reads more types than the registry keeps evidence of. What a pending run was asked about stays current, and the
// run is dispatched.
func TestIndexReadsLeaveAPendingObservationCurrent(t *testing.T) {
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
	list, observation, err := hub.ObserveActions(window, pipelineGuardPlugin, request.Route, request.TypeTarget.Type)
	require.NoError(t, err)
	request.ExpectedDescriptor = new(list[0].Clone())

	host := invocation.HostContext(t.Context())
	for _, typ := range fixture.catalog.Resource.Types {
		_, _, err = hub.IndexActions(host, pipelineGuardPlugin, request.Route, typ.Type, fixture.catalog.Resource)
		require.NoError(t, err)
	}

	require.True(t, observation.listCurrent())
	_, err = hub.Action(WithActionObservation(window, observation), pipelineGuardPlugin, request)
	require.NoError(t, err)
	require.EqualValues(t, 1, provider.dispatches.Load())
}

type registryState struct {
	catalogs     map[registryCatalog]*catalogSnapshot
	descriptors  map[registryEntry]*descriptorSnapshot
	observations map[descriptorEvidenceKey]descriptorEvidenceSlot
	flights      map[registryEntry]*registryFlight
	loading      int
	version      uint64
}

func stateOf(r *Registry) registryState {
	r.mu.Lock()
	defer r.mu.Unlock()
	observations := make(map[descriptorEvidenceKey]descriptorEvidenceSlot, len(r.observations))
	for key, slot := range r.observations {
		observations[key] = *slot
	}
	return registryState{
		catalogs: maps.Clone(r.catalogs), descriptors: maps.Clone(r.descriptors), observations: observations,
		flights: maps.Clone(r.flights), loading: r.loading, version: r.version,
	}
}

// Neither an answer, a provider reset nor a refused answer writes anything into the registry.
func TestAnIndexReadWritesNothingInTheRegistry(t *testing.T) {
	fixture := newRegistryFixture(t, 2, 1)
	hub, _, window := newPipelineGuardHub(t, fixture, nil)
	route := pipelineGuardRequest(fixture).Route
	held, other := fixture.catalog.Resource.Types[0].Type, fixture.catalog.Resource.Types[1].Type
	_, err := hub.GetActions(window, pipelineGuardPlugin, route, held)
	require.NoError(t, err)
	before := stateOf(hub.registry)
	host := invocation.HostContext(t.Context())

	for _, typ := range []string{held, other} {
		list, _, readErr := hub.IndexActions(host, pipelineGuardPlugin, route, typ, fixture.catalog.Resource)
		require.NoError(t, readErr)
		require.Len(t, list, 1)
		require.Equal(t, before, stateOf(hub.registry))
	}

	fixture.p.list = func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
		return nil, resourcev2.NewError(actionResetRequired, "stale")
	}
	_, _, err = hub.IndexActions(host, pipelineGuardPlugin, route, held, fixture.catalog.Resource)
	requirePipelineCode(t, err, actionResetRequired)
	require.Equal(t, before, stateOf(hub.registry))
}

// The provider is asked under the revision of the caller's catalog, and its answer is held to the checks of every listing.
func TestAnIndexReadChecksTheProvidersAnswer(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	hub, provider, _ := newPipelineGuardHub(t, fixture, nil)
	route := pipelineGuardRequest(fixture).Route
	typ := fixture.catalog.Resource.Types[0].Type
	host := invocation.HostContext(t.Context())
	answer := fixture.p.list
	var revision string
	fixture.p.list = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
		revision, _ = resourcev2.CatalogRevisionFromContext(ctx)
		return answer(ctx, route, typ)
	}
	read := func() ([]sdkaction.Descriptor, error) {
		list, _, err := hub.IndexActions(host, pipelineGuardPlugin, route, typ, fixture.catalog.Resource)
		return list, err
	}

	list, err := read()
	require.NoError(t, err)
	require.Equal(t, fixture.catalog.Resource.Revision, revision)
	list[0].ParamsSchema.Required[0] = "changed"
	require.Equal(t, "name", fixture.list[0].ParamsSchema.Required[0], "the answer is the caller's own")

	for _, id := range []string{reservedActionNamespace + "delete", retiredHostPrefix + "delete"} {
		fixture.list[0].ID = id
		_, err = read()
		requirePipelineCode(t, err, "PROVIDER_ERROR")
	}
	fixture.list[0].ID = "action-0000"

	// An answer that arrives after the route moved is not the answer for the route the caller read.
	fixture.p.list = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
		fixture.catalog.Stamp.Changes++
		return answer(ctx, route, typ)
	}
	_, err = read()
	requirePipelineCode(t, err, actionResetRequired)

	calls := provider.calls.Load()
	_, _, err = hub.IndexActions(host, pipelineGuardPlugin, route, "not-in-the-catalog", fixture.catalog.Resource)
	requirePipelineCode(t, err, "NOT_FOUND")
	_, _, err = hub.IndexActions(host, pipelineGuardPlugin, route, "", fixture.catalog.Resource)
	requirePipelineCode(t, err, "INVALID_REQUEST")
	_, _, err = hub.IndexActions(host, pipelineGuardPlugin, resourcev2.AccessRoute{Connection: ""}, typ, fixture.catalog.Resource)
	requirePipelineCode(t, err, "INVALID_REQUEST")
	_, _, err = hub.IndexActions(WithBorrowedRoute(host), pipelineGuardPlugin, route, typ, fixture.catalog.Resource)
	requirePipelineCode(t, err, "INVALID_REQUEST")
	require.Equal(t, calls, provider.calls.Load(), "a refused request asks the provider nothing")
}

// The index read lists under the caller's catalog and reads none: one confirm holds many lists to it.
func TestOneConfirmHoldsManyIndexReadsToTheirCatalog(t *testing.T) {
	fixture := newRegistryFixture(t, 3, 1)
	hub, _, window := newPipelineGuardHub(t, fixture, nil)
	route := pipelineGuardRequest(fixture).Route
	_, err := hub.GetActions(window, pipelineGuardPlugin, route, fixture.catalog.Resource.Types[0].Type)
	require.NoError(t, err)
	before, read := stateOf(hub.registry), fixture.p.catalogs.Load()
	host := invocation.HostContext(t.Context())
	var listed Stamp
	confirm := func() error {
		return hub.ConfirmIndex(host, pipelineGuardPlugin, route, fixture.catalog.Resource, listed)
	}
	list := func() {
		for _, typ := range fixture.catalog.Resource.Types {
			_, listed, err = hub.IndexActions(host, pipelineGuardPlugin, route, typ.Type, fixture.catalog.Resource)
			require.NoError(t, err)
		}
	}
	list()
	require.Equal(t, read, fixture.p.catalogs.Load(), "a list reads no catalog")
	require.NoError(t, confirm())
	require.Equal(t, read+1, fixture.p.catalogs.Load())

	// The catalog moved since the caller read it.
	fixture.p.catalog.Revision = "another"
	requirePipelineCode(t, confirm(), actionResetRequired)
	fixture.p.catalog.Revision = fixture.catalog.Resource.Revision

	// The route moved while the catalog was read.
	fixture.p.onCatalog = func() { fixture.catalog.Stamp.Changes++ }
	requirePipelineCode(t, confirm(), actionResetRequired)
	fixture.p.onCatalog = nil

	// The route moved after the listing and the catalog came back: the lists were not read under the route as it is.
	list()
	fixture.catalog.Stamp.Changes++
	requirePipelineCode(t, confirm(), actionResetRequired)

	require.Equal(t, before, stateOf(hub.registry), "a confirm writes nothing")
	requirePipelineCode(t, hub.ConfirmIndex(host, pipelineGuardPlugin, resourcev2.AccessRoute{Connection: ""}, fixture.catalog.Resource, listed), "INVALID_REQUEST")
	requirePipelineCode(t, hub.ConfirmIndex(WithBorrowedRoute(host), pipelineGuardPlugin, route, fixture.catalog.Resource, listed), "INVALID_REQUEST")
}

// A type is a plugin's or a cluster's text: the span of an index read does not carry it.
func TestAnIndexReadSpanCarriesNoResourceType(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	hub, _, _ := newPipelineGuardHub(t, fixture, nil)
	recorder := captureActionSpans(t, hub)
	typ := fixture.catalog.Resource.Types[0].Type

	_, _, err := hub.IndexActions(invocation.HostContext(t.Context()), pipelineGuardPlugin, pipelineGuardRequest(fixture).Route, typ, fixture.catalog.Resource)
	require.NoError(t, err)

	spans := recorder.Ended()
	require.Len(t, spans, 1)
	require.Equal(t, "resource.GetActions", spans[0].Name())
	for _, attr := range spans[0].Attributes() {
		require.NotEqual(t, typ, attr.Value.AsString(), "attribute %s", attr.Key)
	}
}

// Only the host's own call reads for the index, whatever the policy admits.
func TestOnlyTheHostMayReadTheIndex(t *testing.T) {
	admitAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	for name, scope := range map[string]*invocation.Scope{
		"agent":      invocation.ForAgent("session"),
		"plugin":     invocation.ForPlugin(pipelineGuardPlugin),
		"plugin UI":  invocation.NewScope(invocation.KindPluginUI),
		"window":     invocation.NewScope(invocation.KindWindow),
		"automation": invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", pipelineGuardPlugin, "conn-1")),
		"nobody":     nil,
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			hub, provider, _ := newPipelineGuardHub(t, fixture, admitAll)
			ctx := t.Context()
			if scope != nil {
				ctx = scope.Context(ctx)
			}
			list, _, err := hub.IndexActions(ctx, pipelineGuardPlugin, pipelineGuardRequest(fixture).Route, fixture.catalog.Resource.Types[0].Type, fixture.catalog.Resource)
			requirePipelineCode(t, err, "FORBIDDEN")
			require.Empty(t, list)
			require.Zero(t, provider.calls.Load())

			var listed Stamp
			err = hub.ConfirmIndex(ctx, pipelineGuardPlugin, pipelineGuardRequest(fixture).Route, fixture.catalog.Resource, listed)
			requirePipelineCode(t, err, "FORBIDDEN")
			require.Zero(t, fixture.p.catalogs.Load())
		})
	}
}
