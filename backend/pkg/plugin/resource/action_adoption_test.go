package resource

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestAdoptedStreamObservesReadyPresentation(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	registerActionTestPlugin(ctrl, "p1", &mockProvider{
		GetActionsFunc: func(context.Context, sdkresource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
			return []sdkaction.Descriptor{{ID: "restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Streaming: true}}, nil
		},
		StreamActionFunc: func(_ context.Context, _ sdkresource.ActionRequest, events chan<- sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]) error {
			events <- sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{Type: sdkaction.EventReady, Activity: &sdkresource.ActivityPresentation{Title: "Established"}}
			events <- sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{Type: sdkaction.EventComplete}
			return nil
		},
	})
	updates := make(chan actions.ActionSnapshot, 2)
	request := admittedActionRequest(t, ctrl, "p1", "conn-1", "opaque", "restart")
	_, err := ctrl.AdoptStreamAction(testInvocationContext(), "p1", request, func(snapshot actions.ActionSnapshot) {
		updates <- snapshot
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.After(2 * time.Second)
	select {
	case update := <-updates:
		if update.Event.Type != sdkaction.EventReady || update.Terminal || update.Event.Data != nil ||
			update.Event.Activity == nil || update.Event.Activity.Title != "Established" {
			t.Fatalf("observer lost native readiness presentation: %+v", update)
		}
	case <-deadline:
		t.Fatal("observer missed native readiness")
	}
	select {
	case update := <-updates:
		if update.Event.Type != sdkaction.EventComplete || !update.Terminal {
			t.Fatalf("observer missed terminal outcome: %+v", update)
		}
	case <-deadline:
		t.Fatal("observer missed terminal outcome")
	}
}

func TestFiniteActivityKeepsKnownSuccessWhenResultExceedsSnapshotBudget(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	registerActionTestPlugin(ctrl, "p1", &mockProvider{
		GetActionsFunc: func(context.Context, sdkresource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
			return []sdkaction.Descriptor{{ID: "restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite}}, nil
		},
		ActionFunc: func(context.Context, sdkresource.ActionRequest) (sdkresource.Value, error) {
			return sdkresource.Value{Kind: "string", String: strings.Repeat("a", 64*1024)}, nil
		},
	})
	updates := make(chan actions.ActionSnapshot, 1)
	request := admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "restart")
	_, start, err := ctrl.PrepareActivityAction(testInvocationContext(), "p1", request, func(snapshot actions.ActionSnapshot) { updates <- snapshot })
	if err != nil {
		t.Fatal(err)
	}
	start()
	select {
	case snapshot := <-updates:
		if !snapshot.Terminal || snapshot.Event.Type != sdkaction.EventComplete || snapshot.Event.Error != nil ||
			snapshot.Event.Data != nil || !snapshot.ResultUnavailable {
			t.Fatalf("an oversized result changed the known outcome: %+v", snapshot)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("finite outcome was not observed")
	}
}

func TestFiniteActivityStartsOnceAfterPersistenceAndOutlivesBrowser(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	descriptor := sdkaction.Descriptor{ID: "restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite}
	var calls atomic.Int32
	begun := make(chan context.Context, 1)
	release := make(chan struct{})
	provider := &mockProvider{
		GetActionsFunc: func(context.Context, sdkresource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
			return []sdkaction.Descriptor{descriptor}, nil
		},
		ActionFunc: func(ctx context.Context, _ sdkresource.ActionRequest) (sdkresource.Value, error) {
			calls.Add(1)
			begun <- ctx
			<-release
			return sdkresource.Value{Kind: "int64", Int: "9007199254740993"}, nil
		},
	}
	registerActionTestPlugin(ctrl, "p1", provider)
	request := admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "restart")
	request.ExpectedDescriptor = &descriptor
	ctx, browserGone := context.WithCancel(testInvocationContext())
	defer browserGone()
	updates := make(chan actions.ActionSnapshot, 1)
	cancel, start, err := ctrl.PrepareActivityAction(ctx, "p1", request, func(snapshot actions.ActionSnapshot) {
		updates <- snapshot
	})
	if err != nil {
		t.Fatal(err)
	}
	if cancel != nil || start == nil || calls.Load() != 0 {
		t.Fatal("finite RPC started before durable task admission or invented cancellation")
	}
	browserGone()
	start()
	start()
	select {
	case native := <-begun:
		if native.Err() != nil {
			t.Fatal("browser lifetime canceled native execution")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("finite action never started")
	}
	close(release)
	select {
	case snapshot := <-updates:
		if !snapshot.Terminal || snapshot.Event.Type != sdkaction.EventComplete || snapshot.Event.Data == nil || snapshot.Event.Data.Int != "9007199254740993" {
			t.Fatal("finite RPC outcome or numeric precision lost")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("finite outcome was not observed")
	}
	if calls.Load() != 1 {
		t.Fatal("finite mutation replayed")
	}
}

func TestActivityActionRejectsStaleExecutionLaneBeforeMutation(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	advertised := sdkaction.Descriptor{ID: "restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Streaming: true}
	var calls atomic.Int32
	provider := &mockProvider{
		GetActionsFunc: func(context.Context, sdkresource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
			return []sdkaction.Descriptor{advertised}, nil
		},
		ActionFunc: func(context.Context, sdkresource.ActionRequest) (sdkresource.Value, error) {
			calls.Add(1)
			return sdkresource.Value{Kind: "null"}, nil
		},
		StreamActionFunc: func(context.Context, sdkresource.ActionRequest, chan<- sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]) error {
			calls.Add(1)
			return nil
		},
	}
	registerActionTestPlugin(ctrl, "p1", provider)
	request := admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "restart")
	stale := advertised
	stale.Streaming = false
	request.ExpectedDescriptor = &stale
	_, _, err := ctrl.PrepareActivityAction(testInvocationContext(), "p1", request, func(actions.ActionSnapshot) {})
	if err == nil || calls.Load() != 0 {
		t.Fatal("untrusted execution lane bypassed fresh descriptor review")
	}
}

func TestActivityActionDoesNotRetryDescriptorErrors(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	var metadataCalls atomic.Int32
	provider := &mockProvider{
		GetActionsFunc: func(context.Context, sdkresource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
			metadataCalls.Add(1)
			return nil, sdkresource.NewError("RESET_REQUIRED", "Review current metadata.")
		},
	}
	registerActionTestPlugin(ctrl, "p1", provider)
	request := admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "restart")
	_, _, err := ctrl.PrepareActivityAction(testInvocationContext(), "p1", request, func(actions.ActionSnapshot) {})
	if err == nil || metadataCalls.Load() != 1 {
		t.Fatal("descriptor failure was retried or suppressed")
	}
}
