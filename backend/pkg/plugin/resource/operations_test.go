package resource

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hostactions "github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ============================================================================
// GetActions
// ============================================================================

func TestGetActions_Success(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	mock := &mockProvider{
		GetActionsFunc: func(_ context.Context, _ resource.AccessRoute, key string) ([]sdkaction.Descriptor, error) {
			assert.Equal(t, "pods", key)
			return []sdkaction.Descriptor{
				{ID: "restart", Label: "Restart Pod", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite},
				{
					ID: "delete", Label: "Delete Pod", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectDestructive,
					Confirmation: &sdkaction.Confirmation{Title: "Delete Pod", Message: "Delete {name}?", Label: "Delete"},
				},
			}, nil
		},
	}
	registerActionTestPlugin(ctrl, "p1", mock)

	actions, err := ctrl.GetActions(testInvocationContext(), "p1", resource.AccessRoute{Connection: "conn-1"}, "pods")
	require.NoError(t, err)
	require.Len(t, actions, 2)
	assert.Equal(t, "restart", actions[0].ID)
	assert.Equal(t, "Restart Pod", actions[0].Label)
	assert.Equal(t, "delete", actions[1].ID)
}

func TestGetActionsRejectsInvalidCatalog(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*sdkaction.Descriptor)
	}{
		{"missing effect", func(descriptor *sdkaction.Descriptor) { descriptor.Effect = "" }},
		{"unknown effect", func(descriptor *sdkaction.Descriptor) { descriptor.Effect = "private-unsupported-effect" }},
		{"missing destructive confirmation", func(descriptor *sdkaction.Descriptor) { descriptor.Effect = sdkaction.EffectDestructive }},
		{"duplicate action ID", func(descriptor *sdkaction.Descriptor) { descriptor.ID = "inspect" }},
		{"wrong scope", func(descriptor *sdkaction.Descriptor) { descriptor.Scope = sdkaction.ScopeConnection }},
		{"tool-only owner", func(descriptor *sdkaction.Descriptor) { descriptor.ConnectionOwner = "private-tool-owner" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			catalog := []sdkaction.Descriptor{
				{ID: "inspect", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead},
				{ID: "restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite},
			}
			test.mutate(&catalog[1])
			registerActionTestPlugin(ctrl, "p1", &mockProvider{
				GetActionsFunc: func(context.Context, resource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
					return catalog, nil
				},
			})
			ctx := testInvocationContext()
			route := resource.AccessRoute{Connection: "conn-1"}
			_, observation, err := ctrl.ObserveCatalog(ctx, "p1", route)
			require.NoError(t, err)
			for _, caller := range []context.Context{ctx, observation.DiscoveryContext(ctx)} {
				actions, actionsErr := ctrl.GetActions(caller, "p1", route, "pods")
				appErr := requireAppError(t, actionsErr)
				require.Equal(t, "INVALID_REQUEST", appErr.Code)
				require.Nil(t, actions)
				require.NotContains(t, appErr.Error(), "private-")
			}
		})
	}
}

func TestGetActions_PinsMetadataCatalogWithoutGetCapability(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	descriptor := sdkaction.Descriptor{ID: "inspect", Label: "Inspect", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead}
	provider := &mockProvider{
		GetActionsFunc: func(ctx context.Context, _ resource.AccessRoute, _ string) ([]sdkaction.Descriptor, error) {
			_, ok := resource.CatalogRevisionFromContext(ctx)
			require.True(t, ok)
			return []sdkaction.Descriptor{descriptor}, nil
		},
	}
	registerActionTestPlugin(ctrl, "p1", provider)
	provider.setCatalog(func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
		catalog := canonicalTestCatalog("p1", "pods")
		catalog.Revision = "metadata-only"
		catalog.Types[0].Capabilities = nil
		return catalog, nil
	})
	got, err := ctrl.GetActions(testInvocationContext(), "p1", resource.AccessRoute{Connection: "conn-1"}, "pods")
	require.NoError(t, err)
	require.Equal(t, []sdkaction.Descriptor{descriptor}, got)
}

func TestStreamAction_ProducerRetainsAdmittedCatalogRevision(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	observed := make(chan error, 1)
	provider := &mockProvider{GetActionsFunc: advertiseTestActions(sdkaction.Descriptor{
		ID: "restart", Label: "Restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Streaming: true,
	})}
	provider.StreamActionFunc = func(ctx context.Context, request resource.ActionRequest, events chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
		catalog, err := provider.Catalog(context.Background(), resource.CatalogRequest{Route: request.Route})
		if err == nil {
			err = resource.CheckCatalogRevision(ctx, catalog)
		}
		observed <- err
		events <- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{Type: sdkaction.EventReady}
		<-ctx.Done()
		return ctx.Err()
	}
	registerActionTestPlugin(ctrl, "p1", provider)
	request := admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "restart")
	id, err := ctrl.StreamAction(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	require.NoError(t, <-observed)
	require.NoError(t, ctrl.CancelStreamAction(testInvocationContext(), id))
}

func TestGetActions_DoesNotRepairStaleCatalogAdmission(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &mockProvider{}
	registerActionTestPlugin(ctrl, "p1", provider)
	catalogCalls := 0
	provider.setCatalog(func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
		catalogCalls++
		catalog := canonicalTestCatalog("p1", "pods")
		catalog.Revision = "accepted"
		return catalog, nil
	})
	provider.GetActionsFunc = func(ctx context.Context, _ resource.AccessRoute, _ string) ([]sdkaction.Descriptor, error) {
		current := canonicalTestCatalog("p1", "pods")
		current.Revision = "replacement"
		return nil, resource.CheckCatalogRevision(ctx, current)
	}
	_, err := ctrl.GetActions(testInvocationContext(), "p1", resource.AccessRoute{Connection: "conn-1"}, "pods")
	require.Error(t, err)
	require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
	require.Equal(t, 1, catalogCalls)
}

func TestGetActions_ProviderError(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	mock := &mockProvider{
		GetActionsFunc: func(_ context.Context, _ resource.AccessRoute, _ string) ([]sdkaction.Descriptor, error) {
			return nil, errors.New("actions unavailable")
		},
	}
	registerActionTestPlugin(ctrl, "p1", mock)

	_, err := ctrl.GetActions(testInvocationContext(), "p1", resource.AccessRoute{Connection: "conn-1"}, "pods")
	require.Error(t, err)
	assert.Equal(t, "PROVIDER_ERROR", requireAppError(t, err).Code)
}

func TestGetActions_PluginNotFound(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	_, err := ctrl.GetActions(testInvocationContext(), "nonexistent", resource.AccessRoute{Connection: "conn-1"}, "pods")
	var appErr *apperror.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, apperror.TypePluginNotFound, appErr.Type)
}

// ============================================================================
// ExecuteAction
// ============================================================================

func TestExecuteAction_Success(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	activities := newTestActionRecorder(t, ctrl)
	mock := &mockProvider{
		GetActionsFunc: advertiseTestActions(sdkaction.Descriptor{
			ID: "restart", Label: "Restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite,
		}),
		ActionFunc: func(_ context.Context, input resource.ActionRequest) (resource.Value, error) {
			assert.Equal(t, "pods", input.Reference.Address.Type)
			assert.Equal(t, "restart", input.Action)
			require.Len(t, activities.Snapshot().Records, 1, "activity must exist before native dispatch")
			return resource.Value{Kind: "bool", Bool: true}, nil
		},
	}
	registerActionTestPlugin(ctrl, "p1", mock)

	result, err := ctrl.Action(testInvocationContext(), "p1", admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "restart"))
	require.NoError(t, err)
	assert.True(t, result.Bool)
	records := activities.Snapshot().Records
	require.Len(t, records, 1)
	require.NotNil(t, records[0].Task)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), records[0].Task.State)
}

func TestExecuteAction_ProviderError(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	mock := &mockProvider{
		GetActionsFunc: advertiseTestActions(sdkaction.Descriptor{
			ID: "restart", Label: "Restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite,
		}),
		ActionFunc: func(_ context.Context, _ resource.ActionRequest) (resource.Value, error) {
			return resource.Value{}, errors.New("action failed")
		},
	}
	registerActionTestPlugin(ctrl, "p1", mock)

	_, err := ctrl.Action(testInvocationContext(), "p1", admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "restart"))
	require.Error(t, err)
	assert.Equal(t, "PROVIDER_ERROR", requireAppError(t, err).Code)
}

func TestExecuteAction_PluginNotFound(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	_, err := ctrl.Action(testInvocationContext(), "nonexistent", actionTestRequest("nonexistent", "pods", "restart"))
	var appErr *apperror.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, apperror.TypePluginNotFound, appErr.Type)
}

// ============================================================================
// StreamAction
// ============================================================================

func TestStreamAction_OpaqueHandleRequiresProviderReady(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	registerActionTestPlugin(ctrl, "p1", &mockProvider{
		GetActionsFunc: advertiseTestActions(sdkaction.Descriptor{
			ID: "restart", Label: "Restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Streaming: true,
		}),
		StreamActionFunc: func(ctx context.Context, _ resource.ActionRequest, ch chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
			ch <- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{Type: sdkaction.EventReady}
			<-ctx.Done()
			return ctx.Err()
		},
	})
	id, err := ctrl.StreamAction(testInvocationContext(), "p1", admittedActionRequest(t, ctrl, "p1", "conn-1", "opaque", "restart"))
	require.NoError(t, err)
	assert.NotEmpty(t, id)
	assert.NotContains(t, id, "private-object")
	assert.NotContains(t, id, "restart")
	require.NoError(t, ctrl.CancelStreamAction(testInvocationContext(), id))
	_, err = ctrl.AttachStreamAction(testInvocationContext(), id)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	require.Eventually(t, func() bool { return ctrl.Hub.Runs().Count() == 0 }, 2*time.Second, time.Millisecond,
		"released handle must retire after its recorded observation ends")
}

func TestStreamAction_RequiresValidReadyBeforePublishingHandle(t *testing.T) {
	for name, event := range map[string]*sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{
		"missing ready":     nil,
		"ready with data":   {Type: sdkaction.EventReady, Data: &resource.Value{Kind: "null"}},
		"unexpected cancel": {Type: sdkaction.EventCancelled},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			newTestActionRecorder(t, ctrl)
			started := make(chan struct{})
			registerActionTestPlugin(ctrl, "p1", &mockProvider{
				GetActionsFunc: advertiseTestActions(sdkaction.Descriptor{
					ID: "restart", Label: "Restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Streaming: true,
				}),
				StreamActionFunc: func(_ context.Context, _ resource.ActionRequest, events chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
					close(started)
					if event != nil {
						events <- *event
					}
					return nil
				},
			})
			id, err := ctrl.StreamAction(testInvocationContext(), "p1", admittedActionRequest(t, ctrl, "p1", "conn-1", "opaque", "restart"))
			require.Error(t, err)
			select {
			case <-started:
			default:
				t.Fatal("invalid event fixture did not reach the native stream")
			}
			assert.Empty(t, id)
			assert.Zero(t, ctrl.Hub.Runs().Count())
		})
	}
}

func TestStreamAction_OrdersOwnerSnapshotsAndEmitsOnlyNotifications(t *testing.T) {
	const snapshotBudget = 64 * 1024
	for _, test := range []struct {
		name         string
		detailsBytes int
		omit         bool
	}{
		{name: "fitting ready presentation", detailsBytes: snapshotBudget - 512},
		{name: "oversized ready presentation", detailsBytes: snapshotBudget, omit: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctrl, emitter := newTestControllerWithEmitter(t)
			newTestActionRecorder(t, ctrl)
			presentation := &resource.ActivityPresentation{Title: "Starting work", Details: strings.Repeat("a", test.detailsBytes)}
			require.NoError(t, resource.ValidateActivityPresentation(*presentation))
			releaseProgress, releaseComplete := make(chan struct{}), make(chan struct{})
			progressData := &resource.Value{Kind: "int64", Int: "50"}
			completeData := &resource.Value{Kind: "int64", Int: "100"}
			registerActionTestPlugin(ctrl, "p1", &mockProvider{
				GetActionsFunc: advertiseTestActions(sdkaction.Descriptor{
					ID: "restart", Label: "Restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Streaming: true,
				}),
				StreamActionFunc: func(ctx context.Context, _ resource.ActionRequest, ch chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
					ch <- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{Type: sdkaction.EventReady, Activity: presentation}
					select {
					case <-releaseProgress:
					case <-ctx.Done():
						return ctx.Err()
					}
					ch <- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{Type: sdkaction.EventProgress, Data: progressData}
					select {
					case <-releaseComplete:
					case <-ctx.Done():
						return ctx.Err()
					}
					ch <- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{Type: sdkaction.EventComplete, Data: completeData}
					return nil
				},
			})
			owner := invocation.NewScope(invocation.KindWindow).Context(context.Background())
			id, err := ctrl.StreamAction(owner, "p1", admittedActionRequest(t, ctrl, "p1", "conn-1", "opaque", "restart"))
			require.NoError(t, err)
			key := "action/stream/" + id
			assert.Empty(t, emitter.EventsWithKey(key))
			first, err := ctrl.AttachStreamAction(owner, id)
			require.NoError(t, err)
			assert.Equal(t, uint64(1), first.Sequence)
			assert.Equal(t, sdkaction.EventReady, first.Event.Type)
			assert.Nil(t, first.Event.Data)
			if test.omit {
				assert.Nil(t, first.Event.Activity)
			} else {
				require.NotNil(t, first.Event.Activity)
				assert.Equal(t, presentation.Title, first.Event.Activity.Title)
				assert.Equal(t, presentation.Details, first.Event.Activity.Details)
			}
			close(releaseProgress)
			require.Empty(t, emitter.WaitForEvent(t, key, 2*time.Second).Data, "broadcast must not carry progress")
			progress, err := ctrl.AttachStreamAction(owner, id)
			require.NoError(t, err)
			assert.Equal(t, sdkaction.EventProgress, progress.Event.Type)
			assert.Equal(t, progressData, progress.Event.Data)
			assert.Greater(t, progress.Sequence, first.Sequence)
			assert.False(t, progress.Terminal)

			close(releaseComplete)
			events := emitter.WaitForNEvents(t, key, 2, 2*time.Second)
			require.Empty(t, events[1].Data, "broadcast must not carry the terminal result")
			complete, err := ctrl.AttachStreamAction(owner, id)
			require.NoError(t, err)
			assert.Equal(t, sdkaction.EventComplete, complete.Event.Type)
			assert.Equal(t, completeData, complete.Event.Data)
			assert.Greater(t, complete.Sequence, progress.Sequence)
			assert.True(t, complete.Terminal)
			assert.Len(t, emitter.EventsWithKey(key), 2)

			foreign := invocation.NewScope(invocation.KindWindow).Context(context.Background())
			unavailable, err := ctrl.AttachStreamAction(foreign, id)
			require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
			require.Zero(t, unavailable, "a foreign owner must not receive even a partial snapshot")
		})
	}
}

func TestStreamAction_NormalizesTerminalFailureAfterReady(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	release := make(chan struct{})
	registerActionTestPlugin(ctrl, "p1", &mockProvider{
		GetActionsFunc: advertiseTestActions(sdkaction.Descriptor{
			ID: "restart", Label: "Restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Streaming: true,
		}),
		StreamActionFunc: func(ctx context.Context, _ resource.ActionRequest, ch chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
			ch <- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{Type: sdkaction.EventReady}
			select {
			case <-release:
				ch <- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{
					Type:  sdkaction.EventError,
					Error: &resource.ResourceOperationError{Code: "PROVIDER_ERROR", Message: "secret-provider-diagnostic"},
				}
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
	id, err := ctrl.StreamAction(testInvocationContext(), "p1", admittedActionRequest(t, ctrl, "p1", "conn-1", "opaque", "restart"))
	require.NoError(t, err)
	_, err = ctrl.AttachStreamAction(testInvocationContext(), id)
	require.NoError(t, err)
	close(release)
	require.Empty(t, emitter.WaitForEvent(t, "action/stream/"+id, 2*time.Second).Data)
	event, err := ctrl.AttachStreamAction(testInvocationContext(), id)
	require.NoError(t, err)
	// An unclassified failure of a write says nothing of it.
	assert.Equal(t, sdkaction.EventUnknown, event.Event.Type)
	require.NotNil(t, event.Event.Error)
	assert.Equal(t, "ACTIVITY_OBSERVATION_LOST", event.Event.Error.Code)
	assert.NotContains(t, event.Event.Error.Error(), "secret")
	assert.True(t, event.Terminal)
}

func TestStreamAction_PluginNotFound(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	_, err := ctrl.StreamAction(testInvocationContext(), "nonexistent", actionTestRequest("nonexistent", "opaque", "restart"))
	var appErr *apperror.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, apperror.TypePluginNotFound, appErr.Type)
}

func actionTestRequest(provider, resourceType, action string) resource.ActionRequest {
	return resource.ActionRequest{
		Route: resource.AccessRoute{Connection: "conn-1"},
		Reference: resource.ResourceReference{Address: resource.ResourceAddress{
			Provider: provider, Authority: "test", Type: resourceType, ID: "private-object", Scope: []resource.ScopeEntry{},
		}},
		Action: action,
		Input:  resource.Value{Kind: "null"},
	}
}

func TestAncillaryOptionalAbsenceReturnsUnsupported(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", &catalogOnlyProvider{CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
		return canonicalTestCatalog("p1", "pods"), nil
	}})
	route := resource.AccessRoute{Connection: "conn-1"}
	request := admittedActionRequest(t, ctrl, "p1", route.Connection, "pods", "restart")
	get := resource.GetRequest{Route: route, Reference: request.Reference, Representation: "document"}
	checks := []struct {
		name string
		call func() error
	}{
		{"groups", func() error { _, err := ctrl.GetResourceGroups(testInvocationContext(), "p1", route); return err }},
		{"definition", func() error {
			_, err := ctrl.GetResourceDefinition(testInvocationContext(), "p1", route, "pods")
			return err
		}},
		{"schemaDocument", func() error {
			_, err := ctrl.GetSchemaDocument(testInvocationContext(), "p1", resource.SchemaDocumentRequest{Request: targetedSchemaRequest(route.Connection, "pods"), Reference: resource.SchemaDocumentReference{ID: "schema", Revision: "1"}})
			return err
		}},
		{"relationships", func() error {
			_, err := ctrl.GetRelationships(testInvocationContext(), "p1", route, "pods")
			return err
		}},
		{"health", func() error {
			_, err := ctrl.GetHealth(testInvocationContext(), "p1", get, resource.Value{Kind: "null"})
			return err
		}},
		{"events", func() error { _, err := ctrl.GetResourceEvents(testInvocationContext(), "p1", get, 10); return err }},
		{"actions", func() error { _, err := ctrl.GetActions(testInvocationContext(), "p1", route, "pods"); return err }},
		{"stream", func() error {
			id, err := ctrl.StreamAction(testInvocationContext(), "p1", request)
			assert.Empty(t, id)
			return err
		}},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			assert.Equal(t, "UNSUPPORTED", requireAppError(t, check.call()).Code)
		})
	}
	assert.Equal(t, 0, ctrl.Hub.Runs().Count())
}

func TestHostActionLanesRejectInvalidEffectBeforeDispatch(t *testing.T) {
	for _, test := range []struct {
		name   string
		effect sdkaction.Effect
		code   string
	}{
		{name: "missing effect", code: "INVALID_REQUEST"},
		{name: "local presentation", effect: sdkaction.EffectOpenUI, code: "UNSUPPORTED"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			registerActionTestPlugin(ctrl, "p1", &mockProvider{
				GetActionsFunc: func(context.Context, resource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
					return []sdkaction.Descriptor{{ID: "inspect", Scope: sdkaction.ScopeInstance, Effect: test.effect}}, nil
				},
				ActionFunc: func(context.Context, resource.ActionRequest) (resource.Value, error) {
					t.Error("invalid action reached the native unary provider")
					return resource.Value{Kind: "null"}, nil
				},
				StreamActionFunc: func(context.Context, resource.ActionRequest, chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
					t.Error("invalid action reached the native stream provider")
					return nil
				},
			})
			ctx := testInvocationContext()
			request := admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "inspect")

			_, err := ctrl.Action(ctx, "p1", request)
			require.Equal(t, test.code, requireAppError(t, err).Code)
			handle, err := ctrl.StreamAction(ctx, "p1", request)
			require.Equal(t, test.code, requireAppError(t, err).Code)
			require.Empty(t, handle)
			cancel, start, err := ctrl.PrepareActivityAction(ctx, "p1", request, func(hostactions.ActionSnapshot) {})
			require.Equal(t, test.code, requireAppError(t, err).Code)
			require.Nil(t, cancel)
			require.Nil(t, start)
		})
	}
}

// The request that a caller's run dispatches never carries a delegation token: only the hub's
// delegator, after an agent's consent, sets one. A connection action that names an owner is
// admitted with its catalog and listed to the lane that delegates alone.
func TestResourceLaneCarriesNoDelegationTokenAndListsOwnerDescriptorsToTheDelegatingLaneAlone(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	var dispatched []resource.ActionRequest
	provider := &mockProvider{
		GetActionsFunc: advertiseTestActions(sdkaction.Descriptor{ID: "inspect", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead}),
		ActionFunc: func(_ context.Context, request resource.ActionRequest) (resource.Value, error) {
			dispatched = append(dispatched, request)
			return resource.Value{Kind: "null"}, nil
		},
	}
	registerActionTestPlugin(ctrl, "p1", provider)
	request := admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "inspect")
	require.False(t, request.Delegated())
	_, err := ctrl.Action(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	require.Len(t, dispatched, 1)
	require.False(t, dispatched[0].Delegated(), "the host built a delegated request in the resource lane")
	require.Empty(t, dispatched[0].DelegationToken)

	// A connection action that borrows another plugin's connection is admitted with its catalog and listed for the lane that
	// delegates alone: a window and the host are not shown it and cannot run it.
	owned := sdkaction.Descriptor{ID: "borrow", Label: "Borrow", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead, ConnectionOwner: "private-owner"}
	provider.GetActionsFunc = advertiseTestActions(owned)
	route := resource.AccessRoute{Connection: "conn-1"}
	list, err := ctrl.GetActions(testInvocationContext(), "p1", route, "")
	require.NoError(t, err)
	require.Empty(t, list)

	// The provider arm asks the plugin with no delegation, so it cannot stand beside an owner.
	ctrl.Registry().Clear()
	armed := owned
	armed.Availability = &sdkaction.Availability{Reason: "Needs access.", Provider: &sdkaction.ProviderAccess{Operations: []string{"read"}}}
	provider.GetActionsFunc = advertiseTestActions(armed)
	_, err = ctrl.GetActions(testInvocationContext(), "p1", route, "")
	require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)
	require.NotContains(t, err.Error(), "private-owner")
}

func TestHostActionsRejectCallerSuppliedOperationIDs(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	registerActionTestPlugin(ctrl, "p1", &mockProvider{
		GetActionsFunc: advertiseTestActions(
			sdkaction.Descriptor{ID: "restart", Label: "Restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite},
			sdkaction.Descriptor{ID: "restart-stream", Label: "Restart with progress", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Streaming: true},
		),
		ActionFunc: func(context.Context, resource.ActionRequest) (resource.Value, error) {
			t.Error("caller-supplied operation ID reached the native unary provider")
			return resource.Value{Kind: "null"}, nil
		},
		StreamActionFunc: func(context.Context, resource.ActionRequest, chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
			t.Error("caller-supplied operation ID reached the native stream provider")
			return nil
		},
	})
	ctx := testInvocationContext()
	request := admittedActionRequest(t, ctrl, "p1", "conn-1", "opaque", "restart")
	request.OperationID = "caller-chosen"
	stream := request
	stream.Action = "restart-stream"

	_, err := ctrl.Action(ctx, "p1", request)
	require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)
	handle, err := ctrl.StreamAction(ctx, "p1", stream)
	require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)
	require.Empty(t, handle)
	cancel, start, err := ctrl.PrepareActivityAction(ctx, "p1", request, func(hostactions.ActionSnapshot) {})
	require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)
	require.Nil(t, cancel)
	require.Nil(t, start)
}

// preparedMock is the mock as an action plugin: it states what the mock's interfaces do, and the prepared lane.
type preparedMock struct{ *mockProvider }

func (p preparedMock) Features(ctx context.Context) (resource.FeatureSet, error) {
	features, err := resource.DetectFeatures(ctx, p.mockProvider)
	features.Traits = append(features.Traits, resource.FeaturePreparedActions)
	return features, err
}

func (p preparedMock) ActionPrepared(ctx context.Context, request resource.ActionRequest, _ resource.ResourceType) (resource.Value, error) {
	return p.Action(ctx, request)
}

func (p preparedMock) StreamActionPrepared(ctx context.Context, request resource.ActionRequest, _ resource.ResourceType, stream chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
	return p.StreamAction(ctx, request, stream)
}

func registerActionTestPlugin(ctrl *controller, pluginID string, provider *mockProvider) {
	provider.setCatalog(func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
		catalog := canonicalTestCatalog(pluginID, "pods")
		catalog.Types = append(catalog.Types, canonicalTestCatalog(pluginID, "opaque").Types...)
		return catalog, nil
	})
	registerMockPlugin(ctrl, pluginID, preparedMock{provider})
}

func TestPresentationAncillaryForwardsCanonicalRouteAndDocumentReference(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	route := resource.AccessRoute{Connection: "opaque/connection"}
	reference := resource.SchemaDocumentReference{ID: "opaque/schema", Revision: "r1"}
	groups := []resource.ResourceGroup{{ID: "core", Resources: []string{"k8s:/pods"}}}
	definition := resource.ResourceDefinition{ColumnDefs: []resource.ColumnDefinition{{ID: "name", Header: "Name"}}}
	document := resource.SchemaDocument{Reference: reference, Dialect: "https://json-schema.org/draft/2020-12/schema", Document: []byte(`{"type":"object"}`)}
	registerMockPlugin(ctrl, "p1", &mockProvider{
		CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
			return canonicalTestCatalog("p1", "k8s:/pods"), nil
		},
		GetResourceGroupsFunc: func(_ context.Context, got resource.AccessRoute) ([]resource.ResourceGroup, error) {
			assert.Equal(t, route, got)
			return groups, nil
		},
		GetResourceDefinitionFunc: func(_ context.Context, got resource.AccessRoute, resourceType string) (resource.ResourceDefinition, error) {
			assert.Equal(t, route, got)
			assert.Equal(t, "k8s:/pods", resourceType)
			return definition, nil
		},
		ResolveSchemaFunc: func(ctx context.Context, got resource.SchemaRequest) (resource.SchemaBinding, error) {
			assert.Equal(t, targetedSchemaRequest(route.Connection, "k8s:/pods"), got)
			return referencedSchema(reference)(ctx, got)
		},
		GetSchemaDocumentFunc: func(_ context.Context, got resource.AccessRoute, ref resource.SchemaDocumentReference) (resource.SchemaDocument, error) {
			assert.Equal(t, route, got)
			assert.Equal(t, reference, ref)
			return document, nil
		},
	})
	gotGroups, err := ctrl.GetResourceGroups(testInvocationContext(), "p1", route)
	require.NoError(t, err)
	assert.Equal(t, groups, gotGroups)
	gotDefinition, err := ctrl.GetResourceDefinition(testInvocationContext(), "p1", route, "k8s:/pods")
	require.NoError(t, err)
	assert.Equal(t, definition, gotDefinition)
	schemaRequest := targetedSchemaRequest(route.Connection, "k8s:/pods")
	schema, err := ctrl.ResolveEditorSchema(testInvocationContext(), "p1", schemaRequest)
	require.NoError(t, err)
	assert.Equal(t, "available", schema.Status)
	gotDocument, err := ctrl.GetSchemaDocument(testInvocationContext(), "p1", resource.SchemaDocumentRequest{Request: schemaRequest, Reference: reference})
	require.NoError(t, err)
	assert.Equal(t, document, gotDocument)
}
