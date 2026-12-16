package resource

import (
	"context"
	"io"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

type scriptedSourceStream struct {
	frames   chan resourcev2.SourceFrame
	closed   chan struct{}
	once     sync.Once
	request  resourcev2.SourceOpenRequest
	sequence uint64
}

func (s *scriptedSourceStream) Recv() (resourcev2.SourceFrame, error) {
	select {
	case frame := <-s.frames:
		return frame, nil
	case <-s.closed:
		return resourcev2.SourceFrame{}, io.EOF
	}
}
func (s *scriptedSourceStream) Close() { s.once.Do(func() { close(s.closed) }) }

type scriptedSourceOpen struct {
	request  resourcev2.SourceOpenRequest
	stream   *scriptedSourceStream
	revision string
}

type scriptedSourceProvider struct {
	*mockProvider
	opens chan scriptedSourceOpen
}

func (p *scriptedSourceProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeatureConnections, resourcev2.FeatureSourceSessions}}, nil
}
func (p *scriptedSourceProvider) OpenSourceStream(ctx context.Context, request resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
	stream := &scriptedSourceStream{frames: make(chan resourcev2.SourceFrame, 16), closed: make(chan struct{}), request: request}
	revision, _ := resourcev2.CatalogRevisionFromContext(ctx)
	p.opens <- scriptedSourceOpen{request: request, stream: stream, revision: revision}
	return stream, nil
}

func sourceTestFixture(t *testing.T, configure ...func(*scriptedSourceProvider)) (*controller, *recordingEmitter, *scriptedSourceProvider, ResolvedTarget) {
	t.Helper()
	ctrl, events := newTestControllerWithEmitter(t)
	base := &mockProvider{
		CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog := canonicalTestCatalog("p1", "native::Pod")
			catalog.Types[0].Capabilities = append(catalog.Types[0].Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: resourcev2.QueryScope{}, Guarantee: resourcev2.ContinuityBestEffort})
			return catalog, nil
		},
	}
	provider := &scriptedSourceProvider{mockProvider: base, opens: make(chan scriptedSourceOpen, 16)}
	for _, setup := range configure {
		setup(provider)
	}
	registerMockPlugin(ctrl, "p1", provider)
	// Source tests admit their route directly, without independent connection-policy work.
	return ctrl, events, provider, admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
}

// windowViews calls the views of a controller as the page of a window does: the realm issues the principal of each call, from the window that makes it.
type windowViews struct {
	ctrl  *controller
	realm invocation.ContextScope
}

func (w windowViews) openView(ctx context.Context, pluginID string, request HostSourceViewRequest) (viewdata.Opened, error) {
	return w.ctrl.openView(w.realm.Context(ctx), pluginID, request)
}

func (w windowViews) syncView(ctx context.Context, pluginID, id string) error {
	return w.ctrl.syncView(w.realm.Context(ctx), pluginID, id)
}

func (w windowViews) refreshView(ctx context.Context, pluginID, id string) error {
	return w.ctrl.refreshView(w.realm.Context(ctx), pluginID, id)
}

func (w windowViews) closeView(ctx context.Context, pluginID, id string) error {
	return w.ctrl.closeView(w.realm.Context(ctx), pluginID, id)
}

func sourceTestOpen(t *testing.T, ctrl *controller, target ResolvedTarget) viewdata.Opened {
	t.Helper()
	opened, err := ctrl.openView(testInvocationContext(), "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	require.NoError(t, err)
	require.NoError(t, ctrl.syncView(testInvocationContext(), "p1", opened.ViewID))
	return opened
}
func sourceNextOpen(t *testing.T, provider *scriptedSourceProvider) scriptedSourceOpen {
	t.Helper()
	select {
	case open := <-provider.opens:
		return open
	case <-time.After(5 * time.Second):
		t.Fatal("source open timed out")
		return scriptedSourceOpen{}
	}
}
func sourceSend(stream *scriptedSourceStream, frame resourcev2.SourceFrame) {
	if stream.sequence == 0 && frame.Begin == nil {
		sourceSend(stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: stream.request.Mode}})
	}
	stream.sequence++
	if frame.SessionID == "" {
		frame.SessionID = stream.request.SessionID
	}
	if frame.Generation == "" {
		frame.Generation = stream.request.Generation
	}
	if frame.Sequence == 0 {
		frame.Sequence = stream.sequence
	}
	stream.frames <- frame
}
func sourceBoundary(enumeration string) resourcev2.SourceFrame {
	return resourcev2.SourceFrame{SnapshotEnd: &resourcev2.SourceSnapshotEnd{Coverage: resourcev2.SourceCoverage{Enumeration: enumeration, Consistency: resourcev2.ConsistencyBestEffort}, Continuity: resourcev2.ContinuityBestEffort}}
}
func sourceTestRecord(target resourcev2.ReadTarget, id, incarnation string) resourcev2.Record {
	record := canonicalTestRecord(target.Provider, target.Authority, target.Type, id)
	if incarnation != "" {
		record.Reference.Incarnation = &incarnation
	}
	return record
}

func TestSourceViewReopensOnlyUnderTheCurrentBrowserSocket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		pages := &graphPages{open: make(map[string]application.Window)}
		retired := make(chan string, 1)
		realm := invocation.NewWindowRealm(func(owner string) {
			ctrl.RetireSourceOwner(owner)
			retired <- owner
		}, invocation.WithPageSweep(pages.window, time.Millisecond))
		wrapper := windowViews{ctrl: ctrl, realm: realm}
		old := &graphPageWindow{id: 1, client: "original"}
		current := &graphPageWindow{id: 2, client: old.client}
		foreign := &graphPageWindow{id: 3, client: "another-document"}
		pages.set(old.client, old)
		pages.set(foreign.client, foreign)
		call := func(window *graphPageWindow, client string) context.Context {
			return invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, window), client)
		}
		request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}
		oldCtx, newCtx := call(old, old.client), call(current, current.client)
		opened, err := wrapper.openView(oldCtx, "p1", request)
		require.NoError(t, err)
		first := sourceNextOpen(t, provider)
		require.NoError(t, wrapper.syncView(oldCtx, "p1", opened.ViewID))
		owner := realm.ScopeForWindow(old).Principal().Owner()
		defer ctrl.RetireSourceOwner(owner)
		requireClass := func(err error, code string, detail string) {
			t.Helper()
			require.Error(t, err, detail)
			require.Equal(t, code, apperror.ForResource(err, "").Code, detail)
		}

		pages.set(current.client, current)
		err = wrapper.syncView(oldCtx, "p1", opened.ViewID)
		requireClass(err, "UNAVAILABLE", "an old socket cannot use its own view after replacement")
		err = wrapper.syncView(call(foreign, old.client), "p1", opened.ViewID)
		requireClass(err, "FORBIDDEN", "a different socket cannot claim the document")
		err = wrapper.refreshView(newCtx, "p1", opened.ViewID)
		requireClass(err, "NOT_FOUND", "the fresh scope does not adopt an old view")
		select {
		case closedOwner := <-retired:
			require.Equal(t, owner, closedOwner)
		case <-time.After(time.Second):
			t.Fatal("the replaced socket was not retired")
		}
		select {
		case <-first.stream.closed:
		default:
			t.Fatal("the retired owner's stream is still open")
		}

		reopened, err := wrapper.openView(newCtx, "p1", request)
		require.NoError(t, err)
		defer func() { _ = wrapper.closeView(newCtx, "p1", reopened.ViewID) }()
		require.NotEqual(t, opened.ViewID, reopened.ViewID)
		require.NoError(t, wrapper.syncView(newCtx, "p1", reopened.ViewID))
		require.NoError(t, wrapper.closeView(newCtx, "p1", reopened.ViewID))
		pages.set(current.client, nil)
		<-retired
	})
}

// B-87: a page whose events socket is absent for two sweeps is retired with its views. What it sees on return: NOT_FOUND for the old handle,
// a retryable refusal to open while no socket is registered, and a working replacement under the new socket.
func TestSourceViewOfAPageAbsentPastTheSweepIsRetiredAndReopensOnReturn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		pages := &graphPages{open: make(map[string]application.Window)}
		retired := make(chan string, 1)
		realm := invocation.NewWindowRealm(func(owner string) {
			ctrl.RetireSourceOwner(owner)
			retired <- owner
		}, invocation.WithPageSweep(pages.window, time.Millisecond))
		wrapper := windowViews{ctrl: ctrl, realm: realm}
		old := &graphPageWindow{id: 1, client: "original"}
		returned := &graphPageWindow{id: 2, client: old.client}
		pages.set(old.client, old)
		call := func(window *graphPageWindow) context.Context {
			return invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, window), window.client)
		}
		request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}
		opened, err := wrapper.openView(call(old), "p1", request)
		require.NoError(t, err)
		first := sourceNextOpen(t, provider)
		require.NoError(t, wrapper.syncView(call(old), "p1", opened.ViewID))
		owner := realm.ScopeForWindow(old).Principal().Owner()

		pages.set(old.client, nil)
		require.Equal(t, owner, <-retired)
		select {
		case <-first.stream.closed:
		default:
			t.Fatal("the retired owner's stream is still open")
		}
		err = wrapper.syncView(call(returned), "p1", opened.ViewID)
		require.Error(t, err)
		require.Equal(t, "NOT_FOUND", apperror.ForResource(err, "").Code, "the old handle left with its owner")
		_, err = wrapper.openView(call(returned), "p1", request)
		require.Error(t, err)
		require.Equal(t, "UNAVAILABLE", apperror.ForResource(err, "").Code, "no socket is registered for the page yet")

		pages.set(returned.client, returned)
		err = wrapper.syncView(call(returned), "p1", opened.ViewID)
		require.Error(t, err)
		require.Equal(t, "NOT_FOUND", apperror.ForResource(err, "").Code, "the old handle stays gone after the socket returns")
		reopened, err := wrapper.openView(call(returned), "p1", request)
		require.NoError(t, err)
		require.NotEqual(t, opened.ViewID, reopened.ViewID)
		require.NoError(t, wrapper.syncView(call(returned), "p1", reopened.ViewID))
		require.NoError(t, wrapper.closeView(call(returned), "p1", reopened.ViewID))
		pages.set(returned.client, nil)
		<-retired
	})
}

// B-87 on owner sets: a page whose events socket is absent for two sweeps is retired, with its views, and leaves the owners of the session it read; the window that
// reads the session on keeps it. What the page sees on return: NOT_FOUND for the old handle, a retryable refusal to open while no socket is registered, and a
// working replacement under the new socket, which reads the session the window kept and opens no second upstream.
func TestAPageAbsentPastTheSweepLeavesTheOwnersOfItsSessionAndReopensOnReturn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		pages := &graphPages{open: make(map[string]application.Window)}
		retired := make(chan string, 1)
		realm := invocation.NewWindowRealm(func(owner string) {
			ctrl.RetireSourceOwner(owner)
			retired <- owner
		}, invocation.WithPageSweep(pages.window, time.Millisecond))
		wrapper := windowViews{ctrl: ctrl, realm: realm}
		old := &graphPageWindow{id: 1, client: "original"}
		returned := &graphPageWindow{id: 2, client: old.client}
		pages.set(old.client, old)
		call := func(window *graphPageWindow) context.Context {
			return invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, window), window.client)
		}
		request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}
		native := invocation.NewScope(invocation.KindWindow)
		nativeCtx := native.Context(t.Context())
		nativeView, err := ctrl.openView(nativeCtx, "p1", request)
		require.NoError(t, err)
		defer func() { _ = ctrl.closeView(nativeCtx, "p1", nativeView.ViewID) }()
		opened, err := wrapper.openView(call(old), "p1", request)
		require.NoError(t, err)
		first := sourceNextOpen(t, provider)
		require.NoError(t, wrapper.syncView(call(old), "p1", opened.ViewID))
		owner := realm.ScopeForWindow(old).Principal().Owner()

		pages.set(old.client, nil)
		require.Equal(t, owner, <-retired)
		synctest.Wait()
		select {
		case <-first.stream.closed:
			t.Fatal("the page left the session that the window still reads")
		default:
		}
		ctrl.sources.mu.Lock()
		require.Len(t, ctrl.sources.sessions, 1)
		for _, session := range ctrl.sources.sessions {
			require.False(t, session.hasOwner(owner), "the retired page is no longer an owner of the session")
			require.True(t, session.hasOwner(native.Principal().Owner()))
		}
		ctrl.sources.mu.Unlock()
		err = wrapper.syncView(call(returned), "p1", opened.ViewID)
		require.Error(t, err)
		require.Equal(t, "NOT_FOUND", apperror.ForResource(err, "").Code, "the old handle left with its owner")
		_, err = wrapper.openView(call(returned), "p1", request)
		require.Error(t, err)
		require.Equal(t, "UNAVAILABLE", apperror.ForResource(err, "").Code, "no socket is registered for the page yet")

		pages.set(returned.client, returned)
		err = wrapper.syncView(call(returned), "p1", opened.ViewID)
		require.Error(t, err)
		require.Equal(t, "NOT_FOUND", apperror.ForResource(err, "").Code, "the old handle stays gone after the socket returns")
		reopened, err := wrapper.openView(call(returned), "p1", request)
		require.NoError(t, err)
		require.NotEqual(t, opened.ViewID, reopened.ViewID)
		require.NoError(t, wrapper.syncView(call(returned), "p1", reopened.ViewID))
		synctest.Wait()
		select {
		case <-provider.opens:
			t.Fatal("the page that returned reads the session of the window: no second upstream opens")
		default:
		}
		require.NoError(t, wrapper.closeView(call(returned), "p1", reopened.ViewID))
		pages.set(returned.client, nil)
		<-retired
	})
}

func TestSourceCoordinatorSharesAndReleases(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	first := sourceTestOpen(t, ctrl, target)
	open := sourceNextOpen(t, provider)
	require.EqualValues(t, 16, open.request.Limits.MaxBatchItems)
	second := sourceTestOpen(t, ctrl, target)
	ctrl.sources.mu.Lock()
	require.Len(t, ctrl.sources.sessions, 1)
	ctrl.sources.mu.Unlock()
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", first.ViewID))
	select {
	case <-open.stream.closed:
		t.Fatal("shared stream closed with remaining view")
	default:
	}
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", second.ViewID))
	select {
	case <-open.stream.closed:
	case <-time.After(time.Second):
		t.Fatal("last release did not close stream")
	}
}
func TestSourceNegotiatedChangeBatchLimit(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	view := sourceTestOpen(t, ctrl, target)
	open := sourceNextOpen(t, provider)
	defer func() { _ = ctrl.closeView(testInvocationContext(), "p1", view.ViewID) }()
	request := open.request
	require.EqualValues(t, 16, request.Limits.MaxBatchItems)
	descriptor := canonicalTestCatalog("p1", "native::Pod").Types[0]
	descriptor.Capabilities = append(descriptor.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: resourcev2.QueryScope{}, Guarantee: resourcev2.ContinuityBestEffort})
	tracker := resourcev2.NewCatalogBoundSourcePhaseTracker(request, descriptor)
	defer tracker.Close()
	frame := resourcev2.SourceFrame{SessionID: request.SessionID, Generation: request.Generation, Sequence: 1, Begin: &resourcev2.SourceBegin{Mode: request.Mode}}
	require.NoError(t, tracker.Admit(frame))
	frame.Sequence++
	frame.Begin = nil
	frame.SnapshotEnd = sourceBoundary(resourcev2.EnumerationExhausted).SnapshotEnd
	require.NoError(t, tracker.Admit(frame))
	frame.Sequence++
	frame.SnapshotEnd = nil
	ref := sourceTestRecord(target.Target, "pod", "").Reference
	changes := make([]resourcev2.SourceChange, defaultSourceMaxBatchItems+1)
	for i := range changes {
		changes[i] = resourcev2.SourceChange{Kind: resourcev2.SourceChangeRemove, Reference: &ref}
	}
	frame.Changes = &resourcev2.SourceChanges{Changes: changes[:defaultSourceMaxBatchItems]}
	require.NoError(t, tracker.Admit(frame))
	frame.Sequence++
	frame.Changes.Changes = changes
	require.Error(t, tracker.Admit(frame))
}

func TestSourceCoordinatorSyncWaitsForSnapshotBoundary(t *testing.T) {
	ctrl, events, provider, target := sourceTestFixture(t)
	view := sourceTestOpen(t, ctrl, target)
	open := sourceNextOpen(t, provider)
	record := sourceTestRecord(target.Target, "pod", "")
	sourceSend(open.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: open.request.Mode}})
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(record)}}}})
	require.Eventually(t, func() bool {
		states, err := ctrl.GetSourceStates(testInvocationContext(), "p1", target.Target.Route)
		return err == nil && states.Types[target.Target.Type].State == "snapshotting"
	}, 5*time.Second, time.Millisecond)
	require.Never(t, func() bool {
		for _, emitted := range events.EventsWithKey(view.ViewID) {
			if len(emitted.Data) == 1 {
				if event, ok := emitted.Data[0].(viewdata.Event); ok && event.Kind == "snapshotEnd" {
					return true
				}
			}
		}
		return false
	}, 100*time.Millisecond, time.Millisecond, "view must not complete before the source boundary")
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	snapshot := waitSourceView(t, events, view.ViewID, func(event viewdata.Event) bool {
		return event.Kind == "snapshot" && len(event.Records) == 1
	})
	end := waitSourceView(t, events, view.ViewID, func(event viewdata.Event) bool {
		return event.Kind == "snapshotEnd" && event.Status != nil && event.Status.State == "following"
	})
	require.Equal(t, record, snapshot.Records[0].Record)
	require.Equal(t, open.request.Binding.Representation, snapshot.Records[0].Record.Representation)
	require.Equal(t, snapshot.ViewGeneration, end.ViewGeneration)
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
}

func TestSourceCoordinatorSnapshotAndRemove(t *testing.T) {
	ctrl, events, provider, target := sourceTestFixture(t)
	view := sourceTestOpen(t, ctrl, target)
	open := sourceNextOpen(t, provider)
	record := sourceTestRecord(target.Target, "pod", "new")
	sourceSend(open.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: open.request.Mode}})
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(record)}}}})
	sourceView, err := ctrl.sourceView(testInvocationContext(), "p1", view.ViewID, "viewdata.Sync")
	require.NoError(t, err)
	session := sourceView.session
	require.Eventually(t, func() bool {
		session.mu.Lock()
		defer session.mu.Unlock()
		return len(session.staging) == 1
	}, 5*time.Second, time.Millisecond)
	guard, err := ctrl.GuardObservedReference(testInvocationContext(), "metric.Query", "p1", target.Target.Route, record.Reference)
	require.Error(t, err, "staged records must not authorize observed identity")
	require.Nil(t, guard)
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "snapshotEnd" && e.Status != nil && e.Status.State == "following"
	})
	guard, err = ctrl.GuardObservedReference(testInvocationContext(), "metric.Query", "p1", target.Target.Route, record.Reference)
	require.NoError(t, err)
	require.NoError(t, guard(testInvocationContext()), "the committed boundary must authorize actual source identity")
	old := record.Reference
	oldIncarnation := "old"
	old.Incarnation = &oldIncarnation
	sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeRemove, Reference: &old}}}})
	updated := record
	updated.Body.Map = map[string]resourcev2.Value{"name": {Kind: "string", String: "changed"}}
	sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(updated)}}}}})
	change := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool { return e.Kind == "changes" && len(e.Upserts) == 1 })
	require.Equal(t, updated, change.Upserts[0].Record)
	require.NoError(t, guard(testInvocationContext()), "old incarnation removal must not retire the current observed identity")
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
}

func TestSourceCoordinatorRefreshRetirement(t *testing.T) {
	for _, enumeration := range []string{resourcev2.EnumerationExhausted, resourcev2.EnumerationPartial} {
		t.Run(enumeration, func(t *testing.T) {
			ctrl, events, provider, target := sourceTestFixture(t)
			view := sourceTestOpen(t, ctrl, target)
			first := sourceNextOpen(t, provider)
			record := sourceTestRecord(target.Target, "pod", "")
			sourceSend(first.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(record)}}}})
			sourceSend(first.stream, sourceBoundary(resourcev2.EnumerationExhausted))
			waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
				return e.Kind == "snapshotEnd" && e.Status != nil && e.Status.State == "following"
			})
			require.NoError(t, ctrl.refreshView(testInvocationContext(), "p1", view.ViewID))
			second := sourceNextOpen(t, provider)
			sourceSend(second.stream, sourceBoundary(enumeration))
			require.Eventually(t, func() bool {
				states, err := ctrl.GetSourceStates(testInvocationContext(), "p1", target.Target.Route)
				status := states.Types[target.Target.Type]
				return err == nil && status.Coverage != nil && status.Coverage.Enumeration == enumeration && status.State == "following"
			}, 5*time.Second, time.Millisecond)
			guard, err := ctrl.GuardObservedReference(testInvocationContext(), "metric.Query", "p1", target.Target.Route, record.Reference)
			require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err), "a fresh empty snapshot cannot authorize an unobserved body, even when coverage is partial")
			require.Nil(t, guard)
			require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
		})
	}
}

func TestSourceCoordinatorScopeKey(t *testing.T) {
	valuesA := []string{"a", "b"}
	valuesB := []string{"b", "a"}
	target := resourcev2.ReadTarget{Route: resourcev2.AccessRoute{Connection: "conn"}, Provider: "p", Authority: "a", Type: "t", Representation: "native", Scope: resourcev2.QueryScope{{Dimension: "node", Match: resourcev2.ScopeOneOf, Values: &valuesA}}}
	other := target
	other.Scope = resourcev2.QueryScope{{Dimension: "node", Match: resourcev2.ScopeOneOf, Values: &valuesB}}
	person := access.AudienceOf(invocation.NewScope(invocation.KindWindow).Principal())
	require.Equal(t, sourceKey("p", person, target, resourcev2.SourceModeSnapshot), sourceKey("p", person, other, resourcev2.SourceModeSnapshot))
	valuesC := []string{"c"}
	other.Scope = resourcev2.QueryScope{{Dimension: "node", Match: resourcev2.ScopeOneOf, Values: &valuesC}}
	require.NotEqual(t, sourceKey("p", person, target, resourcev2.SourceModeSnapshot), sourceKey("p", person, other, resourcev2.SourceModeSnapshot))
}

func TestSourceCoordinatorReopenLimit(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	ticks := make(chan chan time.Time, 3)
	delays := make(chan time.Duration, 3)
	ctrl.sources.now = func() time.Time { return time.Unix(100, 0) }
	ctrl.sources.after = func(delay time.Duration) <-chan time.Time {
		ch := make(chan time.Time, 1)
		delays <- delay
		ticks <- ch
		return ch
	}
	view := sourceTestOpen(t, ctrl, target)
	current := sourceNextOpen(t, provider)
	for _, expected := range []time.Duration{time.Second, 5 * time.Second, 15 * time.Second} {
		sourceSend(current.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
		select {
		case delay := <-delays:
			require.Equal(t, expected, delay)
		case <-time.After(5 * time.Second):
			t.Fatal("missing reopen timer")
		}
		(<-ticks) <- time.Unix(100, 0)
		current = sourceNextOpen(t, provider)
	}
	sourceSend(current.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
	require.Eventually(t, func() bool {
		states, err := ctrl.GetSourceStates(testInvocationContext(), "p1", target.Target.Route)
		status := states.Types[target.Target.Type]
		return err == nil && status.State == "failed" && status.Error != nil && status.Error.Code == "RESET_REQUIRED"
	}, 5*time.Second, time.Millisecond)
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
}

func TestSourceCoordinatorRouteInvalidationClosesView(t *testing.T) {
	ctrl, events, provider, target := sourceTestFixture(t)
	view := sourceTestOpen(t, ctrl, target)
	open := sourceNextOpen(t, provider)
	record := sourceTestRecord(target.Target, "pod", "")
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(record)}}}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "snapshotEnd" && e.Status != nil && e.Status.State == "following"
	})
	ctrl.pluginsMu.Lock()
	if ctrl.plugins["p1"].sourceEpoch == nil {
		ctrl.plugins["p1"].sourceEpoch = make(map[string]uint64)
	}
	ctrl.plugins["p1"].sourceEpoch[target.Target.Route.Connection]++
	ctrl.pluginsMu.Unlock()
	ctrl.sources.invalidate("p1", target.Target.Route.Connection)
	select {
	case <-open.stream.closed:
	case <-time.After(time.Second):
		t.Fatal("route invalidation did not close stream")
	}
	waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "reset" && e.Reset != nil && e.Reset.Reason == "closed"
	})
	ctrl.sources.mu.Lock()
	require.Empty(t, ctrl.sources.sessions)
	ctrl.sources.mu.Unlock()
}

func TestSourceCoordinatorSnapshotLimits(t *testing.T) {
	record := sourceTestRecord(resourcev2.ReadTarget{Provider: "p", Authority: "a", Type: "t"}, "new", "")
	frame := resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(record)}}}}
	t.Run("members", func(t *testing.T) {
		session := accountingStagingSession()
		defer session.discardStagingLocked()
		session.memberLedger.itemsPerPopulation = 1
		_, err := session.applyLocked(frame)
		require.NoError(t, err)
		_, err = session.applyLocked(frame)
		require.NoError(t, err, "a repeated address does not grow staging")
		frame.Snapshot.Observations[0].Record.Reference.Address.ID = "second"
		_, err = session.applyLocked(frame)
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
		require.Len(t, session.staging, 1)
		require.Equal(t, 1, sourceCoverageLedgerItems(session))
	})
	t.Run("bytes", func(t *testing.T) {
		session := &sourceSession{staging: make(map[string]sourceMember), stagingBytes: maxSourceSessionBytes}
		_, err := session.applyLocked(frame)
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
	})
}

type blockedSourceOpener struct {
	entered   chan struct{}
	cancelled chan struct{}
}

func (p *blockedSourceOpener) OpenSourceStream(ctx context.Context, _ resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
	close(p.entered)
	<-ctx.Done()
	close(p.cancelled)
	return nil, ctx.Err()
}

func TestSourceCoordinatorPendingOpenCancellation(t *testing.T) {
	opener := &blockedSourceOpener{entered: make(chan struct{}), cancelled: make(chan struct{})}
	s := sourceDirectTestSession(t, opener, resourcev2.SourceModeSnapshot)
	s.run()
	select {
	case <-opener.entered:
	case <-time.After(time.Second):
		t.Fatal("open did not start")
	}
	s.close()
	select {
	case <-opener.cancelled:
	case <-time.After(time.Second):
		t.Fatal("open context was not cancelled")
	}
}

func TestSourceViewOverflowResetsGeneration(t *testing.T) {
	emitter := newRecordingEmitter()
	ctrl := &controller{emitter: emitter}
	session := &sourceSession{coordinator: newSourceCoordinator(ctrl), pluginGeneration: &pluginState{generationID: "generation"}, members: make(map[string]sourceMember), hasSnapshot: true}
	tellViewsTo(session.coordinator, emitter)
	view := newSourceView(session, "view", "owner", "target")
	view.generation = "old"
	view.synced = true
	for range sourceViewQueueItems {
		require.True(t, view.appendLocked(view.nextLocked("status")))
	}
	view.statusLocked()
	require.Eventually(t, func() bool {
		view.mu.Lock()
		defer view.mu.Unlock()
		return view.control != nil && view.control.Reset != nil && view.control.Reset.Reason == "overflow" && view.generation != "old"
	}, 5*time.Second, time.Millisecond)
	go view.emitLoop()
	reset := waitSourceView(t, emitter, "view", func(event viewdata.Event) bool {
		return event.Kind == "reset" && event.Reset != nil && event.Reset.Reason == "overflow"
	})
	end := waitSourceView(t, emitter, "view", func(event viewdata.Event) bool { return event.Kind == "snapshotEnd" })
	require.NotEqual(t, reset.ViewGeneration, end.ViewGeneration)
	require.Equal(t, "1", end.Sequence)
	view.close()
}

type blockedRecvStream struct {
	entered chan struct{}
	release chan struct{}
}

func (s *blockedRecvStream) Recv() (resourcev2.SourceFrame, error) {
	close(s.entered)
	<-s.release
	return resourcev2.SourceFrame{}, io.EOF
}
func (*blockedRecvStream) Close() {}

type blockedRecvOpener struct{ stream *blockedRecvStream }

func (p blockedRecvOpener) OpenSourceStream(context.Context, resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
	return p.stream, nil
}

func TestSourceCoordinatorCloseBoundedWhenRecvStalls(t *testing.T) {
	stream := &blockedRecvStream{entered: make(chan struct{}), release: make(chan struct{})}
	defer close(stream.release)
	s := sourceDirectTestSession(t, blockedRecvOpener{stream}, resourcev2.SourceModeSnapshot)
	s.run()
	select {
	case <-stream.entered:
	case <-time.After(time.Second):
		t.Fatal("Recv did not start")
	}
	started := time.Now()
	s.close()
	require.Less(t, time.Since(started), sourceCloseJoinTimeout+time.Second)
}

type lateSourceStream struct {
	frame    chan resourcev2.SourceFrame
	returned chan struct{}
}

func (s *lateSourceStream) Recv() (resourcev2.SourceFrame, error) {
	frame := <-s.frame
	close(s.returned)
	return frame, nil
}
func (*lateSourceStream) Close() {}

type lateSourceOpener struct {
	streams chan resourcev2.SourceStream
	opened  chan struct{}
}

func (p *lateSourceOpener) OpenSourceStream(context.Context, resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
	stream := <-p.streams
	p.opened <- struct{}{}
	return stream, nil
}

func TestSourceCoordinatorDropsOldGeneration(t *testing.T) {
	old := &lateSourceStream{frame: make(chan resourcev2.SourceFrame, 1), returned: make(chan struct{})}
	current := &scriptedSourceStream{frames: make(chan resourcev2.SourceFrame, 1), closed: make(chan struct{})}
	opener := &lateSourceOpener{streams: make(chan resourcev2.SourceStream, 2), opened: make(chan struct{}, 2)}
	opener.streams <- old
	opener.streams <- current
	s := sourceDirectTestSession(t, opener, resourcev2.SourceModeSnapshotAndUpdates)
	s.run()
	<-opener.opened
	require.Eventually(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.stream == old
	}, time.Second, time.Millisecond)
	s.mu.Lock()
	oldDone := s.done
	s.mu.Unlock()
	require.NoError(t, s.refresh(testInvocationContext()))
	<-opener.opened
	old.frame <- resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: resourcev2.SourceModeSnapshotAndUpdates}}
	select {
	case <-oldDone:
	case <-time.After(time.Second):
		t.Fatal("old generation did not exit")
	}
	s.mu.Lock()
	require.Equal(t, "opening", s.status.State, "stale begin must not change the new generation")
	s.mu.Unlock()
	s.close()
}

func TestSourceCoordinatorDifferentScopesOpenSeparateStreams(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	base := &mockProvider{
		CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog := canonicalTestCatalog("p1", "native::Pod")
			catalog.Types[0].QueryDimensions = []resourcev2.Dimension{{Name: "region"}}
			scope := resourcev2.QueryScope{{Dimension: "region", Match: resourcev2.ScopeAny}}
			catalog.Types[0].Capabilities = []resourcev2.Capability{
				{Operation: resourcev2.OperationEnumerate, Scope: scope},
				{Operation: resourcev2.OperationSourceUpdates, Scope: scope, Guarantee: resourcev2.ContinuityBestEffort},
			}
			return catalog, nil
		},
		StartConnectionFunc: func(_ context.Context, id string) (types.ConnectionStatus, error) {
			return types.ConnectionStatus{Connection: &types.Connection{ID: id}, Status: types.ConnectionStatusConnected}, nil
		},
	}
	provider := &scriptedSourceProvider{mockProvider: base, opens: make(chan scriptedSourceOpen, 2)}
	registerMockPlugin(ctrl, "p1", provider)
	ctx := testInvocationContext()
	_, err := ctrl.StartConnection(ctx, "p1", "conn-1")
	require.NoError(t, err)
	route := resourcev2.AccessRoute{Connection: "conn-1"}
	var views []viewdata.Opened
	for _, region := range []string{"east", "west"} {
		values := []string{region}
		scope := resourcev2.QueryScope{{Dimension: "region", Match: resourcev2.ScopeOneOf, Values: &values}}
		target, err := ctrl.ResolveTarget(ctx, "p1", ResolveTargetRequest{Route: route, Type: "native::Pod", Representation: "native", Scope: scope})
		require.NoError(t, err)
		views = append(views, sourceTestOpen(t, ctrl, target))
	}
	first, second := sourceNextOpen(t, provider), sourceNextOpen(t, provider)
	require.NotEqual(t, first.request.Target.Scope, second.request.Target.Scope)
	ctrl.sources.mu.Lock()
	require.Len(t, ctrl.sources.sessions, 2)
	ctrl.sources.mu.Unlock()
	for _, view := range views {
		require.NoError(t, ctrl.closeView(ctx, "p1", view.ViewID))
	}
}
