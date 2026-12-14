package resource

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestActionQuotaCountsPendingAndReleasesFailedOpens(t *testing.T) {
	provider := &mockProvider{
		CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
			return canonicalTestCatalog("flat", "opaque"), nil
		},
		GetActionsFunc: func(context.Context, resource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
			return []sdkaction.Descriptor{{ID: "start", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead, Streaming: true}}, nil
		},
	}
	ctrl, _ := newTestControllerWithEmitter(t)
	started := make(chan struct{}, 33)
	provider.StreamActionFunc = func(ctx context.Context, _ resource.ActionRequest, _ chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	registerMockPlugin(ctrl, "flat", setupGRPCProvider(t, provider))
	request := admittedActionRequest(t, ctrl, "flat", "conn-1", "opaque", "start")
	owner := invocation.NewScope(invocation.KindWindow)
	var cancels []context.CancelFunc
	done := make(chan error, 33)
	opened, drained := 0, 0
	t.Cleanup(func() {
		for _, cancel := range cancels {
			cancel()
		}
		for drained < opened {
			select {
			case <-done:
				drained++
			case <-time.After(time.Second):
				t.Error("pending native open did not cancel")
				return
			}
		}
	})
	open := func() {
		ctx, cancel := context.WithCancel(owner.Context(context.Background()))
		cancels = append(cancels, cancel)
		opened++
		go func() {
			_, err := ctrl.StreamAction(ctx, "flat", request)
			done <- err
		}()
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("native pending open did not start")
		}
	}
	for range 32 {
		open()
	}
	id, err := ctrl.StreamAction(owner.Context(context.Background()), "flat", request)
	if id != "" || requireAppError(t, err).Code != "RESOURCE_LIMIT" {
		t.Fatal("public pending quota was bypassed")
	}
	cancels[0]()
	select {
	case err := <-done:
		drained++
		if requireAppError(t, err).Code != "CANCELLED" {
			t.Fatal("failed open lost cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("failed open retained reservation")
	}
	open()
}

func TestRecordedPublicStreamFinishesAfterFrontendReleasesHandle(t *testing.T) {
	for _, tc := range []struct {
		name         string
		cancellation sdkaction.Cancellation
		timeout      bool
		state        string
	}{
		{name: "stop", cancellation: sdkaction.CancellationStop, state: "cancelled"},
		{name: "detach", cancellation: sdkaction.CancellationDetach, state: "succeeded"},
		{name: "observation timeout", cancellation: sdkaction.CancellationStop, timeout: true, state: "succeeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkRecordedPublicStreamRelease(t, tc.cancellation, tc.timeout, tc.state)
		})
	}
}

func checkRecordedPublicStreamRelease(t *testing.T, cancellation sdkaction.Cancellation, timeout bool, state string) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	terminal := observeRecordedStreamTerminal(t, ctrl)
	var expiration chan func()
	if timeout {
		expiration = make(chan func(), 1)
		ctrl.Runs().SetTimerFactory(func(delay time.Duration, callback func()) *time.Timer {
			if delay == 10*time.Minute {
				select {
				case expiration <- callback:
				default:
					t.Error("observation expiration was scheduled twice")
				}
			}
			return time.AfterFunc(delay, callback)
		})
	}

	const executionDeadline = 15 * time.Minute
	descriptor := sdkaction.Descriptor{
		ID: "change", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Streaming: true,
		Cancellation: cancellation, DeadlineSeconds: uint32(executionDeadline / time.Second),
	}
	native, finish := registerRecordedStream(t, ctrl, descriptor)
	request := admittedActionRequest(t, ctrl, "native", "conn-1", "opaque", "change")
	ctx := invocation.NewScope(invocation.KindWindow).Context(context.Background())
	id, err := ctrl.StreamAction(ctx, "native", request)
	require.NoError(t, err)
	snapshot, err := ctrl.AttachStreamAction(ctx, id)
	require.NoError(t, err)
	require.Equal(t, sdkaction.EventReady, snapshot.Event.Type)
	var started recordedStreamStart
	select {
	case started = <-native:
	case <-time.After(time.Second):
		t.Fatal("accepted action did not reach the provider")
	}
	deadline, ok := started.ctx.Deadline()
	require.True(t, ok)
	require.Greater(t, time.Until(deadline), 10*time.Minute)
	require.LessOrEqual(t, time.Until(deadline), executionDeadline)

	if timeout {
		select {
		case expire := <-expiration:
			expire()
		default:
			t.Fatal("accepted stream did not schedule observation expiration")
		}
	} else {
		require.NoError(t, ctrl.CancelStreamAction(ctx, id))
	}
	if state == "succeeded" {
		require.NoError(t, started.ctx.Err(), "losing public observation interrupted execution")
		close(finish)
	}
	_, err = ctrl.AttachStreamAction(ctx, id)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)

	select {
	case record := <-terminal:
		require.NotEmpty(t, started.id)
		require.Equal(t, started.id, record.ID)
		require.NotNil(t, record.Task)
		require.Equal(t, state, record.Task.State)
	case <-time.After(2 * time.Second):
		t.Fatal("public handle release discarded durable observation")
	}
}

func observeRecordedStreamTerminal(t *testing.T, ctrl *controller) <-chan sdkactivity.Record {
	t.Helper()
	terminal := make(chan sdkactivity.Record, 1)
	var finished atomic.Bool
	root := appstate.NewTestService(t).RootDir()
	service := installTestActionRecorder(t, ctrl, root, func(_ string, change hostactivity.Change) {
		for _, record := range change.Records {
			if record.FinishedAt == "" {
				continue
			}
			if finished.Swap(true) {
				t.Error("received more than one terminal record")
				continue
			}
			terminal <- record.Record
		}
	})
	subscription, err := service.Subscribe("observer")
	require.NoError(t, err)
	_, err = service.Attach("observer", subscription.ID)
	require.NoError(t, err)
	return terminal
}

type recordedStreamStart struct {
	ctx context.Context
	id  string
}

func registerRecordedStream(t *testing.T, ctrl *controller, descriptor sdkaction.Descriptor) (<-chan recordedStreamStart, chan<- struct{}) {
	t.Helper()
	native := make(chan recordedStreamStart, 1)
	finish := make(chan struct{})
	provider := &mockProvider{
		CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
			return canonicalTestCatalog("native", "opaque"), nil
		},
		GetActionsFunc: advertiseTestActions(descriptor),
		StreamActionFunc: func(ctx context.Context, request resource.ActionRequest, events chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
			native <- recordedStreamStart{ctx: ctx, id: request.OperationID}
			events <- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{Type: sdkaction.EventReady}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-finish:
				events <- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{Type: sdkaction.EventComplete}
				return nil
			}
		},
	}
	registerMockPlugin(ctrl, "native", setupGRPCProvider(t, provider))
	return native, finish
}
