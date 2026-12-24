package resource

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// This provider establishes a real native file before ready, then keeps its
// descriptor and producer alive until the accepted handle is canceled.
type transferFileResourcer struct {
	root         string
	catalogEpoch string
	continueWork chan struct{}
	continued    chan error
	opened       chan *os.File
	started      chan struct{}
	stopped      chan struct{}
}

func (r *transferFileResourcer) Catalog(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
	catalog := canonicalTestCatalog("native", "native::v1::File")
	revision, err := resource.BindCatalogRevision(r.catalogEpoch, catalog.Revision)
	if err != nil {
		return resource.Catalog{}, err
	}
	catalog.Revision = revision
	return catalog, nil
}

func (*transferFileResourcer) GetActions(context.Context, resource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
	return []sdkaction.Descriptor{{ID: "append", Label: "Append to file", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Streaming: true}}, nil
}

func (r *transferFileResourcer) StreamAction(ctx context.Context, _ resource.ActionRequest, events chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
	close(r.started)
	defer close(r.stopped)
	file, err := os.OpenFile(filepath.Join(r.root, "action.txt"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	r.opened <- file
	if _, err = file.WriteString("established\n"); err != nil {
		return err
	}
	select {
	case events <- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{Type: sdkaction.EventReady}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-r.continueWork:
	case <-ctx.Done():
		r.continued <- ctx.Err()
		return ctx.Err()
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		r.continued <- ctxErr
		return ctxErr
	}
	_, err = file.WriteString("continued after open cancellation\n")
	r.continued <- err
	if err != nil {
		return err
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestStreamActionCommittedNativeHandleSurvivesReturnCancellation(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	runs := ctrl.Runs()
	root := t.TempDir()
	epoch, err := resource.NewCatalogBindingEpoch()
	require.NoError(t, err)
	native := &transferFileResourcer{
		root:         root,
		catalogEpoch: epoch,
		continueWork: make(chan struct{}),
		continued:    make(chan error, 1),
		opened:       make(chan *os.File, 1),
		started:      make(chan struct{}),
		stopped:      make(chan struct{}),
	}
	registerMockPlugin(ctrl, "native", setupGRPCProvider(t, native))

	owner := invocation.NewScope(invocation.KindWindow)
	openCtx, cancelOpen := context.WithCancel(owner.Context(context.Background()))
	t.Cleanup(func() {
		cancelOpen()
		runs.StopAll()
		select {
		case <-native.started:
			select {
			case <-native.stopped:
			case <-time.After(2 * time.Second):
				t.Error("native file producer did not stop during cleanup")
				return
			}
		default:
		}
		select {
		case file := <-native.opened:
			_, statErr := file.Stat()
			assert.Error(t, statErr, "native file descriptor survived cleanup")
		default:
		}
		assert.Zero(t, runs.Count(), "cleanup retained pending or accepted actions")
	})

	// The existing timer factory is called under the actual registry commit lock,
	// after insertion and its producer cancellation check. Canceling here forces
	// the commit/return boundary without timing races or context.Err call counts.
	runs.SetTimerFactory(func(delay time.Duration, callback func()) *time.Timer {
		timer := time.AfterFunc(delay, callback)
		if delay == 10*time.Second {
			cancelOpen()
		}
		return timer
	})
	id, err := ctrl.StreamAction(openCtx, "native", admittedActionRequest(t, ctrl, "native", "conn-1", "native::v1::File", "append"))
	require.ErrorIs(t, openCtx.Err(), context.Canceled, "the request must be canceled at the registry commit boundary")
	require.NoError(t, err, "committed native handle became a failed open")
	require.NotEmpty(t, id)
	require.Equal(t, 1, runs.Count(), "only the accepted native producer should remain")

	live := owner.Context(context.Background())
	foreign := invocation.NewScope(invocation.KindWindow).Context(context.Background())
	err = ctrl.CancelStreamAction(foreign, id)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code, "a foreign owner cannot release the handle")
	snapshot, err := ctrl.AttachStreamAction(live, id)
	require.NoError(t, err, "the owner must be able to attach to live native work")
	require.Equal(t, sdkaction.EventReady, snapshot.Event.Type)
	require.False(t, snapshot.Terminal)

	close(native.continueWork)
	select {
	case workErr := <-native.continued:
		require.NoError(t, workErr, "completed open cancellation reached transferred native work")
	case <-time.After(2 * time.Second):
		t.Fatal("accepted native producer did not continue")
	}
	data, err := os.ReadFile(filepath.Join(root, "action.txt"))
	require.NoError(t, err)
	require.Equal(t, "established\ncontinued after open cancellation\n", string(data), "native work did not survive the transfer")

	require.NoError(t, ctrl.CancelStreamAction(live, id), "owner could not release accepted native work")
	select {
	case <-native.stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("owning cancellation did not stop the native file producer")
	}
	err = ctrl.CancelStreamAction(live, id)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code, "repeated cancellation must not become privileged idempotency")
	require.Eventually(t, func() bool { return runs.Count() == 0 }, 2*time.Second, time.Millisecond,
		"owning cancellation retained pending or accepted actions")
}
