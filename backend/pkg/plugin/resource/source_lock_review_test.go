package resource

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type pausedSnapshotEmitter struct {
	EventEmitter
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (e *pausedSnapshotEmitter) Emit(key string, data ...any) {
	if len(data) == 1 {
		if state, ok := data[0].(HostSourceStateEvent); ok && state.Status.State == "following" {
			e.once.Do(func() {
				close(e.entered)
				<-e.release
			})
		}
	}
	e.EventEmitter.Emit(key, data...)
}

func TestSourceSnapshotEndDoesNotBlockOtherSessionOpen(t *testing.T) {
	ctrl, events, provider, target := sourceTestFixture(t)
	emitter := &pausedSnapshotEmitter{EventEmitter: events, entered: make(chan struct{}), release: make(chan struct{})}
	ctrl.emitter = emitter
	request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "none"}
	other, err := ctrl.openView(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	sourceNextOpen(t, provider)
	view := sourceTestOpen(t, ctrl, target)
	open := sourceNextOpen(t, provider)

	// The emitter pauses publication deterministically; a large snapshot is
	// unnecessary to exercise release and open contention at that boundary.
	var unblock sync.Once
	defer unblock.Do(func() { close(emitter.release) })
	sourceSend(open.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: open.request.Mode}})
	observation := resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(target.Target, "pod", ""))}
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{observation}}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	select {
	case <-emitter.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("snapshot boundary did not reach publication")
	}

	ctrl.sources.mu.Lock()
	v := ctrl.sources.views[view.ViewID]
	ctrl.sources.mu.Unlock()
	started := make(chan struct{})
	released := make(chan struct{})
	go func() {
		close(started)
		ctrl.sources.release(v.session, v)
		close(released)
	}()
	<-started
	// Let release contend with the snapshot boundary before opening another view.
	time.Sleep(50 * time.Millisecond)
	type openResult struct {
		view viewdata.Opened
		err  error
	}
	opened := make(chan openResult, 1)
	go func() {
		got, openErr := ctrl.openView(testInvocationContext(), "p1", request)
		opened <- openResult{view: got, err: openErr}
	}()
	var second viewdata.Opened
	select {
	case result := <-opened:
		require.NoError(t, result.err)
		second = result.view
	case <-time.After(5 * time.Second):
		t.Error("opening another session blocked behind snapshot publication")
	}
	unblock.Do(func() { close(emitter.release) })
	select {
	case <-released:
	case <-time.After(5 * time.Second):
		t.Fatal("release did not complete")
	}
	if second.ViewID != "" {
		require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", second.ViewID))
	}
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", other.ViewID))
}
