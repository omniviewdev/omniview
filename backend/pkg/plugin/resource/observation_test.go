package resource

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestObservationGenerationRetiresWithoutExposingValues(t *testing.T) {
	id, lifetime := (Observation{}).Generation()
	require.Empty(t, id)
	require.Nil(t, lifetime)

	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &mockProvider{CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		// Exercise the lifetime of the same route without creating persisted
		// resource assignments that must be retired on restart.
		return resourcev2.Catalog{
			Provider: "native", Revision: "r1",
			Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}}, Types: []resourcev2.ResourceType{},
		}, nil
	}}
	registerMockPlugin(ctrl, "p1", provider)
	type privateKey struct{}
	ctrl.pluginsMu.Lock()
	generation := ctrl.plugins["p1"]
	generation.ctx = context.WithValue(generation.ctx, privateKey{}, "retained only by native caller")
	ctrl.pluginsMu.Unlock()
	route := resourcev2.AccessRoute{Connection: "route"}
	_, observed, err := ctrl.ObserveCatalog(testInvocationContext(), "p1", route)
	require.NoError(t, err)
	id, lifetime = observed.Generation()
	require.NotEmpty(t, id)
	require.NotNil(t, lifetime)
	require.Nil(t, lifetime.Value(privateKey{}))
	require.NoError(t, lifetime.Err())

	// Reloading the same provider and catalog still retires the old identity.
	registerMockPlugin(ctrl, "p1", provider)
	require.ErrorIs(t, lifetime.Err(), context.Canceled)
	_, current, err := ctrl.ObserveCatalog(testInvocationContext(), "p1", route)
	require.NoError(t, err)
	newID, newLifetime := current.Generation()
	require.NotEqual(t, id, newID)
	require.NotNil(t, newLifetime)
	require.NoError(t, newLifetime.Err())
}

func TestRetainedAdvertisementRejectedWithinActualAdmission(t *testing.T) {
	for _, change := range []string{"catalog", "source", "route", "plugin"} {
		t.Run(change, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			catalog := bindingTestCatalog(t, bindingTestEpoch(t), "before", "backing")
			calls, admissions := 0, 0
			provider := &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil }}
			provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
				calls++
				return canonicalTestRecord("native", request.Reference.Address.Authority, "objects", "real-id"), nil
			}
			registerMockPlugin(ctrl, "p1", provider)
			route := resourcev2.AccessRoute{Connection: "route-a"}
			_, observation, err := ctrl.ObserveCatalog(testInvocationContext(), "p1", route)
			require.NoError(t, err)
			resolved, err := ctrl.ResolveTarget(WithObservation(testInvocationContext(), observation), "p1", ResolveTargetRequest{Route: route, Type: "objects", Representation: "native"})
			require.NoError(t, err)
			ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { admissions++; return nil }))
			switch change {
			case "catalog":
				catalog.Revision, err = resourcev2.BindCatalogRevision(mustBindingEpoch(t, catalog.Revision), "after")
				require.NoError(t, err)
			case "source":
				require.NoError(t, ctrl.invalidateProfileRoutes("p1", []string{route.Connection}))
			case "route":
				route.Connection = "route-b"
			case "plugin":
				registerMockPlugin(ctrl, "p1", provider)
			}
			reference := canonicalTestRecord("native", resolved.Target.Authority, "objects", "real-id").Reference
			_, err = ctrl.Get(WithObservation(testInvocationContext(), observation), "p1", HostGetRequest{TargetID: "advertisement", Request: resourcev2.GetRequest{Route: route, Reference: reference, Representation: "native"}})
			require.Error(t, err)
			require.Zero(t, calls)
			require.Positive(t, admissions)
		})
	}
}
func mustBindingEpoch(t *testing.T, revision string) string {
	t.Helper()
	epoch, err := resourcev2.CatalogBindingEpoch(revision)
	require.NoError(t, err)
	return epoch
}

func TestExpectedCatalogPinNotOverwrittenByActualHostAdmission(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	catalog := bindingTestCatalog(t, bindingTestEpoch(t), "current", "backing")
	calls := 0
	provider := &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil }}
	provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
		calls++
		return resourcev2.Record{}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	resolved, err := ctrl.ResolveTarget(testInvocationContext(), "p1", ResolveTargetRequest{Route: resourcev2.AccessRoute{Connection: "route"}, Type: "objects", Representation: "native"})
	require.NoError(t, err)
	reference := canonicalTestRecord("native", resolved.Target.Authority, "objects", "id").Reference
	_, err = ctrl.Get(resourcev2.WithCatalogRevision(testInvocationContext(), "retained-old-pin"), "p1", HostGetRequest{TargetID: "ad", Request: resourcev2.GetRequest{Route: resolved.Target.Route, Reference: reference, Representation: "native"}})
	require.Error(t, err)
	require.Zero(t, calls)
}

func TestActualGetEnvelopePreservesCanonicalScalars(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &mockProvider{}
	provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		record := canonicalTestRecord("native", request.Reference.Address.Authority, "objects", "id")
		record.Body.Map = map[string]resourcev2.Value{"signed": {Kind: "int64", Int: "-9223372036854775808"}, "unsigned": {Kind: "uint64", Uint: "18446744073709551615"}, "timestamp": {Kind: "timestamp", Timestamp: "2026-10-30T12:34:56.123456789Z"}, "negativeZero": {Kind: "double", Double: math.Copysign(0, -1)}}
		return record, nil
	}
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		return canonicalTestCatalog("native", "objects"), nil
	})
	registerMockPlugin(ctrl, "p1", provider)
	resolved := admittedReadTarget(t, ctrl, "p1", "route", "objects")
	reference := canonicalTestRecord("native", resolved.Target.Authority, "objects", "id").Reference
	record, err := ctrl.Get(testInvocationContext(), "p1", HostGetRequest{TargetID: "ad", Request: resourcev2.GetRequest{Route: resolved.Target.Route, Reference: reference, Representation: "native"}})
	require.NoError(t, err)
	encoded, err := json.Marshal(record)
	require.NoError(t, err)
	var decoded viewdata.HostRecord
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	require.Equal(t, "-9223372036854775808", decoded.Record.Body.Map["signed"].Int)
	require.Equal(t, "18446744073709551615", decoded.Record.Body.Map["unsigned"].Uint)
	require.Equal(t, "2026-10-30T12:34:56.123456789Z", decoded.Record.Body.Map["timestamp"].Timestamp)
	require.True(t, math.Signbit(decoded.Record.Body.Map["negativeZero"].Double))
}

func TestActualTypeActionAdmissionNeverFabricatesObjectIdentity(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	activities := newTestActionRecorder(t, ctrl)
	calls := 0
	streaming := false
	provider := &mockProvider{}
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog("native", "objects")
		if streaming {
			catalog.Revision = "streaming"
		}
		return catalog, nil
	})
	provider.GetActionsFunc = func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
		return []sdkaction.Descriptor{{ID: "refresh", Label: "Refresh", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectRead, Streaming: streaming}}, nil
	}
	provider.ActionFunc = func(_ context.Context, request resourcev2.ActionRequest) (resourcev2.Value, error) {
		calls++
		require.NotNil(t, request.TypeTarget)
		require.Empty(t, request.Reference.Address.ID)
		require.Empty(t, request.OperationID)
		require.Equal(t, &sdkaction.Descriptor{ID: "refresh", Label: "Refresh", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectRead}, request.ExpectedDescriptor)
		return resourcev2.Value{Kind: "null"}, nil
	}
	registerMockPlugin(ctrl, "p1", preparedMock{provider})
	target, err := ctrl.ResolveToolTarget(testInvocationContext(), "p1", resourcev2.AccessRoute{Connection: "route"}, "objects")
	require.NoError(t, err)
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
		if operation == "resource.Action" {
			require.Empty(t, target.Object)
			require.Equal(t, "objects", target.ResourceType)
			require.Equal(t, "refresh", target.Action)
		}
		return nil
	}))
	request := resourcev2.ActionRequest{Route: target.Route, TypeTarget: &resourcev2.TypeActionTarget{Provider: target.Provider, Authority: target.Authority, Type: target.Type, Scope: target.Scope}, Action: "refresh", Input: resourcev2.Value{Kind: "null"}}
	_, err = ctrl.Action(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.Empty(t, activities.Snapshot().Records, "quiet reads must not become activities")

	streaming = true
	_, err = ctrl.Catalog(testInvocationContext(), "p1", resourcev2.CatalogRequest{Route: target.Route})
	require.NoError(t, err)
	descriptors, err := ctrl.GetActions(testInvocationContext(), "p1", target.Route, target.Type)
	require.NoError(t, err)
	require.Len(t, descriptors, 1)
	require.True(t, descriptors[0].Streaming)
	_, err = ctrl.Action(testInvocationContext(), "p1", request)
	require.Error(t, err)
	require.Equal(t, 1, calls)
}

func TestActionMetadataRetirementCannotReachUnaryOrStreamNativeWrite(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		name := "unary"
		if streaming {
			name = "stream"
		}
		t.Run(name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			activities := newTestActionRecorder(t, ctrl)
			calls, discoveries := 0, 0
			provider := &mockProvider{}
			provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				return canonicalTestCatalog("native", "objects"), nil
			})
			provider.GetActionsFunc = func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
				discoveries++
				require.NoError(t, ctrl.invalidateProfileRoutes("p1", []string{"route"}))
				return []sdkaction.Descriptor{{ID: "write", Label: "Write", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectWrite, Streaming: streaming}}, nil
			}
			provider.ActionFunc = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
				calls++
				return resourcev2.Value{Kind: "null"}, nil
			}
			provider.StreamActionFunc = func(context.Context, resourcev2.ActionRequest, chan<- sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]) error {
				calls++
				return nil
			}
			registerMockPlugin(ctrl, "p1", preparedMock{provider})
			target, err := ctrl.ResolveToolTarget(testInvocationContext(), "p1", resourcev2.AccessRoute{Connection: "route"}, "objects")
			require.NoError(t, err)
			request := resourcev2.ActionRequest{Route: target.Route, TypeTarget: &resourcev2.TypeActionTarget{Provider: target.Provider, Authority: target.Authority, Type: target.Type, Scope: target.Scope}, Action: "write", Input: resourcev2.Value{Kind: "null"}}
			if streaming {
				_, err = ctrl.StreamAction(testInvocationContext(), "p1", request)
			} else {
				_, err = ctrl.Action(testInvocationContext(), "p1", request)
			}
			require.Error(t, err)
			require.Equal(t, 1, discoveries)
			require.Zero(t, calls)
			require.Empty(t, activities.Snapshot().Records, "a retired catalog must not open an activity")
		})
	}
}

func TestHostNativeOptionalActionMetadataThroughRealSDKControllerGRPC(t *testing.T) {
	for _, metadata := range []string{"unknown", "authoritative-empty", "declared"} {
		authoritativeEmpty := metadata == "authoritative-empty"
		name := metadata
		t.Run(name, func(t *testing.T) {
			calls := 0
			registration := resourcev2.Registration[struct{}]{Type: "objects", Action: func(_ context.Context, _ *struct{}, request resourcev2.ActionRequest) (resourcev2.Value, error) {
				calls++
				require.Equal(t, "native-target", request.Reference.Address.ID)
				require.Equal(t, &sdkaction.Descriptor{ID: "native-action", Label: "Native action", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead}, request.ExpectedDescriptor)
				return resourcev2.Value{Kind: "string", String: "native-result"}, nil
			}}
			if authoritativeEmpty {
				registration.Actions = []sdkaction.Descriptor{}
			}
			if metadata == "declared" {
				registration.Actions = []sdkaction.Descriptor{{ID: "native-action", Label: "Native action", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead}}
			}
			sdk, err := resourcev2.NewController(resourcev2.Config[struct{}]{
				Catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
					catalog := canonicalTestCatalog("native", "objects")
					catalog.Types[0].Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationAction, Scope: resourcev2.QueryScope{}}}
					return catalog, nil
				},
				Registrations: []resourcev2.Registration[struct{}]{registration},
			})
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, sdk.Close()) })
			wire := setupGRPCProvider(t, sdk)
			ctrl, _ := newTestControllerWithEmitter(t)
			registerMockPlugin(ctrl, "p1", wire)
			target, err := ctrl.ResolveToolTarget(testInvocationContext(), "p1", resourcev2.AccessRoute{Connection: "route"}, "objects")
			require.NoError(t, err)
			reference := canonicalTestRecord("native", target.Authority, "objects", "native-target").Reference
			request := resourcev2.ActionRequest{Route: target.Route, Reference: reference, Action: "native-action", Input: resourcev2.Value{Kind: "null"}}
			value, err := ctrl.Action(testInvocationContext(), "p1", request)
			if metadata != "declared" {
				require.Error(t, err, "no descriptor means no declared effect")
				require.Zero(t, calls)
			} else {
				require.NoError(t, err)
				require.Equal(t, "native-result", value.String)
				require.Equal(t, 1, calls)
			}
			before := calls
			request.ExpectedDescriptor = &sdkaction.Descriptor{ID: "native-action", Label: "Retained advertisement", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead}
			_, err = ctrl.Action(testInvocationContext(), "p1", request)
			require.Error(t, err)
			require.Equal(t, before, calls)
		})
	}
}

func TestHostNativeQueryMetadataRejectsBeforeNativeWork(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	calls := 0
	provider := &mockProvider{}
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog("native", "objects")
		catalog.Types[0].ModelRepresentation = "native"
		catalog.Types[0].NativeQueries = []resourcev2.NativeQueryDescriptor{{
			Language:    "selector.v1",
			InputSchema: sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{"selector": {Type: sdkaction.SchemaString}}, Required: []string{"selector"}},
		}}
		return catalog, nil
	})
	provider.NativeQueryFunc = func(context.Context, resourcev2.NativeQueryRequest) (resourcev2.SourcePage, error) {
		calls++
		return resourcev2.SourcePage{}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	target := admittedReadTarget(t, ctrl, "p1", "route", "objects")
	catalog, err := ctrl.Catalog(testInvocationContext(), "p1", resourcev2.CatalogRequest{Route: target.Target.Route})
	require.NoError(t, err)
	require.Equal(t, "native", catalog.Types[0].ModelRepresentation)
	require.Empty(t, catalog.Types[0].DefaultRepresentation, "model metadata must not invent an undeclared UI default")
	require.Equal(t, "native", target.Target.Representation, "explicit native read selection must remain unchanged")
	for _, language := range []string{"unknown", "selector.v1"} {
		_, err := ctrl.NativeQuery(testInvocationContext(), "p1", HostNativeQueryRequest{
			TargetID: target.TargetID,
			Request:  resourcev2.NativeQueryRequest{Target: target.Target, Language: language, Query: resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"selector": {Kind: "int64", Int: "9007199254740993"}}}},
		})
		require.Error(t, err)
	}
	require.Zero(t, calls)
}

func TestDiscoveryBatchBoundsProviderAcquisitionsAndKeepsPerTypeAdmission(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	catalog := bindingTestCatalog(t, bindingTestEpoch(t), "same", "backing")
	denied := catalog.Types[0]
	denied.Type = "denied"
	catalog.Types = append(catalog.Types, denied)
	acquisitions, actions, denials := 0, 0, 0
	provider := &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		acquisitions++
		return catalog, nil
	}}
	provider.GetActionsFunc = func(ctx context.Context, _ resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
		actions++
		require.Equal(t, "objects", typ)
		revision, ok := resourcev2.CatalogRevisionFromContext(ctx)
		require.True(t, ok)
		require.Equal(t, catalog.Revision, revision)
		return []sdkaction.Descriptor{{ID: "refresh", Label: "Refresh", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectRead}}, nil
	}
	registerMockPlugin(ctrl, "p1", &actionAuthorityProvider{provider})
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if target.ResourceType == "denied" {
			denials++
			return resourcev2.NewError("FORBIDDEN", "Denied type.")
		}
		return nil
	}))
	route := resourcev2.AccessRoute{Connection: "route"}
	_, observation, err := ctrl.ObserveCatalog(testInvocationContext(), "p1", route)
	require.NoError(t, err)
	direct := WithObservation(testInvocationContext(), observation)
	batch := observation.DiscoveryContext(testInvocationContext())
	var expected resourcev2.ReadTarget
	for _, ctx := range []context.Context{direct, batch} {
		start, discovered := acquisitions, actions
		for range 12 {
			target, err := ctrl.ResolveToolTarget(ctx, "p1", route, "objects")
			require.NoError(t, err)
			if expected.Type == "" {
				expected = target
			}
			require.Equal(t, expected, target)
			metadata, err := ctrl.GetActions(ctx, "p1", route, "objects")
			require.NoError(t, err)
			require.Equal(t, "refresh", metadata[0].ID)
			_, err = ctrl.ResolveToolTarget(ctx, "p1", route, "denied")
			require.Error(t, err)
			_, err = ctrl.GetActions(ctx, "p1", route, "denied")
			require.Error(t, err)
		}
		if ctx == direct {
			require.Equal(t, 13, acquisitions-start, "only the first GetActions acquires a catalog")
			require.Equal(t, 1, actions-discovered, "warm GetActions must reuse admitted descriptors")
		} else {
			require.NoError(t, observation.ValidateDiscovery(ctx))
			require.Equal(t, 1, acquisitions-start)
			require.Equal(t, 12, actions-discovered, "retained discovery must not reuse shared descriptors")
		}
	}
	require.Equal(t, 48, denials)
}

func TestDiscoveryBatchRejectsResetAndSameRevisionMetadataChanges(t *testing.T) {
	for _, change := range []string{"source", "generation", "metadata", "binding"} {
		t.Run(change, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			catalog := bindingTestCatalog(t, bindingTestEpoch(t), "same", "backing")
			provider := &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				return catalog, nil
			}}
			registerMockPlugin(ctrl, "p1", provider)
			route := resourcev2.AccessRoute{Connection: "route"}
			advertised, observation, err := ctrl.ObserveCatalog(testInvocationContext(), "p1", route)
			require.NoError(t, err)
			ctx := observation.DiscoveryContext(testInvocationContext())
			_, err = ctrl.ResolveToolTarget(ctx, "p1", route, "objects")
			require.NoError(t, err)
			// Mutating the returned catalog must not mutate the retained snapshot.
			advertised.Types[0].Type = "caller-owned"
			_, err = ctrl.ResolveToolTarget(ctx, "p1", route, "objects")
			require.NoError(t, err)
			switch change {
			case "source":
				require.NoError(t, ctrl.invalidateProfileRoutes("p1", []string{"route"}))
			case "generation":
				registerMockPlugin(ctrl, "p1", provider)
			case "metadata":
				catalog.Types[0].DisplayName = "Changed without a revision change"
			case "binding":
				catalog.Revision, err = resourcev2.BindCatalogRevision(bindingTestEpoch(t), "same")
				require.NoError(t, err)
			}
			require.Error(t, observation.ValidateDiscovery(ctx))
			if change == "source" || change == "generation" {
				_, err = ctrl.ResolveToolTarget(ctx, "p1", route, "objects")
				require.Error(t, err)
			}
		})
	}
}
