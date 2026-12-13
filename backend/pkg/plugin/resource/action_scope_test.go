package resource

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestNativeScopedActionsListAndRun(t *testing.T) {
	const plugin = "p1"
	connection := resourcev2.AccessRoute{Connection: "conn-1"}
	cases := []struct {
		route resourcev2.AccessRoute
		scope sdkaction.Scope
	}{
		{connection, sdkaction.ScopeConnection},
		{resourcev2.AccessRoute{}, sdkaction.ScopePlugin},
	}
	for _, tc := range cases {
		t.Run(string(tc.scope), func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			windows, open := newActionTestWindows(t.Context(), t, ctrl.RetireSourceOwner)
			owner := open(1)
			service := actions.NewService(ctrl, windows)
			descriptor := sdkaction.Descriptor{ID: "inspect", Scope: tc.scope, Effect: sdkaction.EffectRead}
			result := resourcev2.Value{Kind: "int64", Int: "9007199254740993"}
			checkScope := func(ctx context.Context, route resourcev2.AccessRoute, action string) {
				t.Helper()
				require.Equal(t, tc.route, route)
				request, ok := invocation.FromContext(ctx)
				require.True(t, ok && request.OwnedBy(ctx))
				require.Equal(t, invocation.TrustedUI, request.Principal().Origin())
				require.Equal(t, invocation.Target{Provider: plugin, Connection: tc.route.Connection, Action: action}, request.Target())
				session, ok := resourcev2.SessionFromContext(ctx)
				require.True(t, ok)
				_, pinned := resourcev2.CatalogRevisionFromContext(ctx)
				if tc.scope == sdkaction.ScopePlugin {
					require.Nil(t, session.Connection)
					require.False(t, pinned)
				} else {
					require.NotNil(t, session.Connection)
					require.Equal(t, tc.route.Connection, session.Connection.ID)
					require.True(t, pinned)
				}
			}
			dispatches := 0
			provider := &mockProvider{
				CatalogFunc: func(_ context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
					if request.Route != connection {
						return resourcev2.Catalog{}, resourcev2.NewError("NOT_FOUND", "Unknown native connection.")
					}
					catalog := canonicalTestCatalog(plugin, "objects")
					catalog.Types[0].Capabilities = nil // Connection actions do not borrow a type's action capability.
					return catalog, nil
				},
				GetActionsFunc: func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
					if route != tc.route {
						return nil, nil
					}
					request, _ := invocation.FromContext(ctx)
					checkScope(ctx, route, request.Target().Action)
					require.Empty(t, typ)
					return []sdkaction.Descriptor{descriptor}, nil
				},
				ActionFunc: func(ctx context.Context, request resourcev2.ActionRequest) (resourcev2.Value, error) {
					checkScope(ctx, request.Route, descriptor.ID)
					require.Equal(t, tc.scope, request.Scope())
					dispatches++
					return result, nil
				},
			}
			registerMockPlugin(ctrl, plugin, provider)

			encoded, err := service.List(owner, plugin, tc.route, "")
			require.NoError(t, err)
			var list []sdkaction.Descriptor
			require.NoError(t, json.Unmarshal([]byte(encoded), &list))
			require.Equal(t, []sdkaction.Descriptor{descriptor}, list)
			_, err = service.List(invocation.WithNativeWindowID(owner, 2), plugin, tc.route, "")
			require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
			_, err = service.List(owner, plugin, resourcev2.AccessRoute{}, "objects")
			require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)
			_, err = service.List(owner, plugin, resourcev2.AccessRoute{Connection: "unknown"}, "")
			require.Equal(t, "NOT_FOUND", requireAppError(t, err).Code)
			_, err = service.List(owner, "unknown", tc.route, "")
			require.Equal(t, apperror.TypePluginNotFound, requireAppError(t, err).Type)

			request := resourcev2.ActionRequest{Route: tc.route, Action: descriptor.ID, ExpectedDescriptor: &list[0], Input: resourcev2.Value{Kind: "null"}}
			run := func(ctx context.Context, input resourcev2.ActionRequest) (actions.RunResult, error) {
				return service.Run(ctx, plugin, "unary", encodeActionBaselineWails(t, input))
			}
			_, err = run(invocation.WithNativeWindowID(owner, 2), request)
			require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
			wrongScope := request
			wrongScope.Route = connection
			if tc.scope == sdkaction.ScopeConnection {
				wrongScope.Route = resourcev2.AccessRoute{}
			}
			_, err = run(owner, wrongScope)
			require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
			forged := request
			forged.OperationID = "renderer-chosen"
			_, err = run(owner, forged)
			require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)
			require.Zero(t, dispatches)

			out, err := run(owner, request)
			require.NoError(t, err)
			require.Equal(t, actions.RunResult{Value: &result}, out)
			require.Equal(t, 1, dispatches)
		})
	}
}

func TestNativeScopedActionObservationsFenceRetirement(t *testing.T) {
	const plugin = "p1"
	for _, route := range []resourcev2.AccessRoute{{Connection: "conn-1"}, {}} {
		scope := sdkaction.ScopePlugin
		if route.Connection != "" {
			scope = sdkaction.ScopeConnection
		}
		t.Run(string(scope), func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			ctx := invocation.NewScope(invocation.TrustedUI).Context(t.Context())
			descriptor := sdkaction.Descriptor{ID: "inspect", Scope: scope, Effect: sdkaction.EffectRead}
			provider := &mockProvider{
				CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
					return canonicalTestCatalog(plugin, "objects"), nil
				},
				GetActionsFunc: advertiseTestActions(descriptor),
			}
			dispatches := 0
			provider.ActionFunc = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
				dispatches++
				return resourcev2.Value{Kind: "null"}, nil
			}
			registerMockPlugin(ctrl, plugin, provider)
			list, observation, err := ctrl.ObserveActions(ctx, plugin, route, "")
			require.NoError(t, err)
			require.Len(t, list, 1)
			request := resourcev2.ActionRequest{Route: route, Action: descriptor.ID, ExpectedDescriptor: &list[0], Input: resourcev2.Value{Kind: "null"}}

			if scope == sdkaction.ScopePlugin {
				registerMockPlugin(ctrl, plugin, provider)
			} else {
				ctrl.pluginsMu.Lock()
				retireErr := ctrl.invalidateStoppedSourceRoutesLocked(plugin, route.Connection)
				ctrl.pluginsMu.Unlock()
				require.NoError(t, retireErr)
			}
			_, err = ctrl.Action(actions.WithActionObservation(ctx, observation), plugin, request)
			require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
			require.Zero(t, dispatches, "matching descriptor bytes cannot renew a retired observation")
		})
	}
}

func TestTargetlessActionsRejectExternalInvocations(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	agent := invocation.NewScope(invocation.ExternalAgent).Context(t.Context())
	for _, route := range []resourcev2.AccessRoute{{Connection: "conn-1"}, {}} {
		_, err := ctrl.GetActions(agent, "unknown", route, "")
		require.Equal(t, "UNSUPPORTED", requireAppError(t, err).Code)
		_, err = ctrl.Action(agent, "unknown", resourcev2.ActionRequest{Route: route, Action: "inspect", Input: resourcev2.Value{Kind: "null"}})
		require.Equal(t, "UNSUPPORTED", requireAppError(t, err).Code)
	}
}

func TestPluginScopeActionStreamKeepsProviderLifetime(t *testing.T) {
	const plugin = "p1"
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	ctrl, _ := newTestControllerWithEmitter(t)
	windows, open := newActionTestWindows(ctx, t, ctrl.RetireSourceOwner)
	owner, foreign := open(1), open(2)
	service := actions.NewService(ctrl, windows)
	descriptor := sdkaction.Descriptor{ID: "inspect", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, Streaming: true}
	ended := make(chan error, 1)
	type event = sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]
	provider := &mockProvider{
		GetActionsFunc: advertiseTestActions(descriptor),
		StreamActionFunc: func(ctx context.Context, request resourcev2.ActionRequest, out chan<- event) error {
			if request.Scope() != sdkaction.ScopePlugin {
				return resourcev2.NewError("INVALID_REQUEST", "Stream requires plugin scope.")
			}
			if err := actionBaselineSend(ctx, out, event{Type: sdkaction.EventReady}); err != nil {
				return err
			}
			<-ctx.Done()
			ended <- ctx.Err()
			return ctx.Err()
		},
	}
	registerMockPlugin(ctrl, plugin, provider)
	request := resourcev2.ActionRequest{Action: descriptor.ID, ExpectedDescriptor: &descriptor, Input: resourcev2.Value{Kind: "null"}}
	opening, abort := context.WithCancel(owner)
	defer abort()
	run, err := service.Run(opening, plugin, "stream", encodeActionBaselineWails(t, request))
	require.NoError(t, err)
	abort()
	snapshot, err := service.Attach(owner, run.Handle)
	require.NoError(t, err)
	require.Equal(t, sdkaction.EventReady, snapshot.Event.Type)
	_, err = service.Attach(foreign, run.Handle)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)

	registerMockPlugin(ctrl, plugin, &mockProvider{})
	producerErr, waitErr := actionBaselineReceive(ctx, ended)
	require.NoError(t, waitErr)
	require.ErrorIs(t, producerErr, context.Canceled)
}
