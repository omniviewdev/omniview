package resource

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata/viewdatatest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestSourceInterestSharingUsesSelectedOperationalContract(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := demandOwnershipTestProvider()
	catalog, err := provider.currentCatalog()(context.Background(), resourcev2.CatalogRequest{})
	require.NoError(t, err)
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
	registerMockPlugin(ctrl, "p1", provider)
	target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
	first := sourceTestOpen(t, ctrl, target)
	defer func() { _ = ctrl.closeView(testInvocationContext(), "p1", first.ViewID) }()
	open := sourceNextOpen(t, provider.scriptedSourceProvider)
	catalog.Types[0].Representations = append(catalog.Types[0].Representations, resourcev2.Representation{ID: "other-format", Revision: "other-r1"})
	catalog.Types[0].DefaultRepresentation = "other-format"
	catalog.Revision = "presentation-only"
	second := sourceTestOpen(t, ctrl, target)
	require.Empty(t, provider.opens, "an unselected format/default cannot fork the selected source")
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", first.ViewID))
	select {
	case <-open.stream.closed:
		t.Fatal("independent interest lost source")
	default:
	}
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", second.ViewID))
	select {
	case <-open.stream.closed:
	case <-time.After(time.Second):
		t.Fatal("final interest failed to close source")
	}
}

func TestAdvertisedConnectionInterestOutlivesViewWithoutGraphBootstrap(t *testing.T) {
	ctrl, events := newTestControllerWithEmitter(t)
	provider := demandOwnershipTestProvider()
	catalog, err := provider.currentCatalog()(context.Background(), resourcev2.CatalogRequest{})
	require.NoError(t, err)
	catalog.Types[0].AcquireOnConnect = true
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
	provider.GetRelationshipsFunc = func(context.Context, resourcev2.AccessRoute, string) ([]resourcev2.RelationshipDescriptor, error) {
		t.Error("explicit source policy must not request graph declarations")
		return nil, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	_, err = ctrl.StartConnection(testInvocationContext(), "p1", "conn-1")
	require.NoError(t, err)
	open := sourceNextOpen(t, provider.scriptedSourceProvider)
	// sourceNextOpen only proves the provider was asked to open: the policy interest is recorded in
	// connectionInterests a moment later, on the connection-start goroutine. Releasing before that
	// finds nothing to release.
	require.Eventually(t, func() bool {
		ctrl.sources.mu.Lock()
		defer ctrl.sources.mu.Unlock()
		return len(ctrl.sources.connectionInterests) == 1
	}, 5*time.Second, time.Millisecond)
	require.Len(t, events.EventsWithKey(EventConnectionStatus), 2, "that it begins, and that it is connected")
	require.Equal(t, "native::Pod", open.request.Target.Type)
	require.Equal(t, resourcev2.SourceModeSnapshotAndUpdates, open.request.Mode)
	target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
	view := sourceTestOpen(t, ctrl, target)
	require.Empty(t, provider.opens)
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
	select {
	case <-open.stream.closed:
		t.Fatal("view close retired independent advertised interest")
	default:
	}
	ctrl.sources.closeConnectionInterests("p1", "conn-1")
	select {
	case <-open.stream.closed:
	case <-time.After(time.Second):
		t.Fatal("final connection-policy release did not stop native source")
	}
}

func TestSourceInterestFreshOpenDoesNotWaitForRetiredFailedSession(t *testing.T) {
	ctrl, events, provider, target := sourceTestFixture(t)
	first := sourceTestOpen(t, ctrl, target)
	oldOpen := sourceNextOpen(t, provider)
	sourceSend(oldOpen.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN", Message: "initial acquisition denied"}})
	waitSourceView(t, events, first.ViewID, func(event viewdata.Event) bool { return event.Status != nil && event.Status.State == "failed" })
	ctrl.sources.mu.Lock()
	view := ctrl.sources.views[first.ViewID]
	interest := ctrl.sources.viewInterests[first.ViewID]
	ctrl.sources.mu.Unlock()
	require.NotNil(t, view)
	require.NotNil(t, interest)
	t.Cleanup(func() { ctrl.RetireSourceOwner(view.owner) })
	// The view's delivery loop hands a denied snapshot over and then, holding the session, takes the view to see whether the provider moved on. Holding the view while
	// the loop is on that way would have the loop wait for the view while the close below waits for the session. The loop takes a wake-up only when it has nothing in hand.
	view.signal()
	require.Eventually(t, func() bool { return len(view.wake) == 0 }, time.Second, time.Millisecond)
	// Pause public Close after view removal, then pause old session teardown.
	// New explicit acquisition must not inherit that failed, unowned session.
	view.mu.Lock()
	viewLocked, sourceLocked := true, false
	defer func() {
		if viewLocked {
			view.mu.Unlock()
		}
		if sourceLocked {
			view.session.mu.Unlock()
		}
	}()
	closed := make(chan error, 1)
	go func() { closed <- ctrl.closeView(testInvocationContext(), "p1", first.ViewID) }()
	require.Eventually(t, func() bool {
		ctrl.sources.mu.Lock()
		defer ctrl.sources.mu.Unlock()
		return ctrl.sources.views[first.ViewID] == nil
	}, time.Second, time.Millisecond)
	view.session.mu.Lock()
	sourceLocked = true
	view.mu.Unlock()
	viewLocked = false
	require.Eventually(t, func() bool {
		ctrl.sources.mu.Lock()
		defer ctrl.sources.mu.Unlock()
		return ctrl.sources.interests[interest.id] == nil
	}, time.Second, time.Millisecond)
	type opened struct {
		view viewdata.Opened
		err  error
	}
	fresh := make(chan opened, 1)
	go func() {
		view, err := ctrl.openView(testInvocationContext(), "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
		fresh <- opened{view: view, err: err}
	}()
	var next viewdata.Opened
	select {
	case result := <-fresh:
		require.NoError(t, result.err)
		next = result.view
	case <-time.After(time.Second):
		t.Fatal("explicit new acquisition waited for failed unowned session teardown")
	}
	defer func() { _ = ctrl.closeView(testInvocationContext(), "p1", next.ViewID) }()
	require.NoError(t, ctrl.syncView(testInvocationContext(), "p1", next.ViewID))
	nextOpen := sourceNextOpen(t, provider)
	record := sourceTestRecord(target.Target, "recovered", "fresh-incarnation")
	sourceSend(nextOpen.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(record)}}}})
	sourceSend(nextOpen.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	snapshot := waitSourceView(t, events, next.ViewID, func(event viewdata.Event) bool { return event.Kind == "snapshot" && len(event.Records) == 1 })
	require.Equal(t, record, viewdatatest.Record(snapshot.Records[0].Record))
	waitSourceView(t, events, next.ViewID, func(event viewdata.Event) bool {
		return event.Kind == "snapshotEnd" && event.ViewGeneration == snapshot.ViewGeneration && event.Status != nil && event.Status.State == "following"
	})
	view.session.mu.Unlock()
	sourceLocked = false
	select {
	case err := <-closed:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("old close did not finish")
	}
}

func TestAdvertisedConnectionPolicyUsesNativeOwnerAndSurvivesWindowRetirement(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := demandOwnershipTestProvider()
	catalog, err := provider.currentCatalog()(context.Background(), resourcev2.CatalogRequest{})
	require.NoError(t, err)
	catalog.Types[0].AcquireOnConnect = true
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
	provider.GetRelationshipsFunc = func(context.Context, resourcev2.AccessRoute, string) ([]resourcev2.RelationshipDescriptor, error) {
		t.Error("native policy must not acquire graph metadata")
		return nil, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	window := invocation.NewScope(invocation.KindWindow)
	ctx := window.Context(context.Background())
	_, err = ctrl.StartConnection(ctx, "p1", "conn-1")
	require.NoError(t, err)
	native := sourceNextOpen(t, provider.scriptedSourceProvider)
	require.Eventually(t, func() bool {
		ctrl.sources.mu.Lock()
		defer ctrl.sources.mu.Unlock()
		return len(ctrl.sources.connectionInterests) == 1
	}, time.Second, time.Millisecond)
	ctrl.sources.mu.Lock()
	var nativeCtx context.Context
	for _, interest := range ctrl.sources.connectionInterests {
		nativeCtx = interest.ctx
	}
	ctrl.sources.mu.Unlock()
	nativeRequest, ok := invocation.FromContext(nativeCtx)
	require.True(t, ok)
	require.Equal(t, invocation.KindHost, nativeRequest.Principal().Kind())
	require.Equal(t, "viewdata.Open", nativeRequest.Operation())
	target, err := ctrl.ResolveTarget(ctx, "p1", ResolveTargetRequest{Route: native.request.Target.Route, Type: native.request.Target.Type, Representation: "native"})
	require.NoError(t, err)
	view, err := ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	require.NoError(t, err)
	require.NoError(t, ctrl.syncView(ctx, "p1", view.ViewID))
	// The host and its window are one audience: the view reads the session that connection policy opened, and no second source opens.
	ctrl.sources.mu.Lock()
	require.Len(t, ctrl.sources.sessions, 1)
	ownedInterest := ctrl.sources.viewInterests[view.ViewID]
	ctrl.sources.mu.Unlock()
	require.NotNil(t, ownedInterest)
	ownedRequest, ok := invocation.FromContext(ownedInterest.ctx)
	require.True(t, ok)
	require.Equal(t, window.Principal(), ownedRequest.Principal())
	require.NotEqual(t, nativeRequest.Principal().Owner(), ownedRequest.Principal().Owner())
	ctrl.sources.mu.Lock()
	require.Len(t, ctrl.sources.connectionInterests, 1)
	require.Len(t, ctrl.sources.interests, 2)
	ctrl.sources.mu.Unlock()
	ctrl.RetireSourceOwner(window.Principal().Owner())
	// The window's interests and views go with it. The session stays: the host's policy interest still reads it.
	ctrl.sources.mu.Lock()
	require.Len(t, ctrl.sources.sessions, 1)
	require.Len(t, ctrl.sources.interests, 1)
	require.NotContains(t, ctrl.sources.viewInterests, view.ViewID)
	ctrl.sources.mu.Unlock()
	select {
	case <-native.stream.closed:
		t.Fatal("window retirement stopped native connection policy")
	default:
	}
	ctrl.sources.closeConnectionInterests("p1", "conn-1")
	select {
	case <-native.stream.closed:
	case <-time.After(time.Second):
		t.Fatal("connection retirement retained policy source")
	}
}

func TestAdvertisedConnectionPolicyWithdrawalRetiresOnlyPolicyInterest(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := demandOwnershipTestProvider()
	catalog, err := provider.currentCatalog()(context.Background(), resourcev2.CatalogRequest{})
	require.NoError(t, err)
	catalog.Types[0].AcquireOnConnect = true
	var catalogMu sync.Mutex
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalogMu.Lock()
		defer catalogMu.Unlock()
		current := catalog
		current.Types = append([]resourcev2.ResourceType(nil), catalog.Types...)
		return current, nil
	})
	registerMockPlugin(ctrl, "p1", provider)
	_, err = ctrl.StartConnection(testInvocationContext(), "p1", "conn-1")
	require.NoError(t, err)
	native := sourceNextOpen(t, provider.scriptedSourceProvider)
	// sourceNextOpen only proves the provider was asked to open: the policy
	// interest is recorded in connectionInterests a moment later, on the
	// connection-start goroutine. Withdrawing before that finds nothing to retire.
	require.Eventually(t, func() bool {
		ctrl.sources.mu.Lock()
		defer ctrl.sources.mu.Unlock()
		return len(ctrl.sources.connectionInterests) == 1
	}, 5*time.Second, time.Millisecond)
	target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
	view := sourceTestOpen(t, ctrl, target)
	require.Empty(t, provider.opens, "same native principal/exact selection may share policy source")
	catalogMu.Lock()
	catalog.Types[0].AcquireOnConnect = false
	catalog.Revision = "policy-withdrawn"
	catalogMu.Unlock()
	// A current support observation withdraws policy ownership without IO.
	// The independently owned view still needs this source.
	ctx, err := ctrl.admit(testInvocationContext(), "viewdata.Open", readTarget("p1", target.Target))
	require.NoError(t, err)
	admission, current, err := ctrl.routeCatalog(ctx, "p1", target.Target.Route)
	require.NoError(t, err)
	require.NoError(t, ctrl.sources.observeConnectionPolicies(ctx, "p1", target.Target.Route, current, admission.catalogAdmission))
	ctrl.sources.mu.Lock()
	require.Empty(t, ctrl.sources.connectionInterests)
	require.Len(t, ctrl.sources.interests, 1)
	ctrl.sources.mu.Unlock()
	select {
	case <-native.stream.closed:
		t.Fatal("policy withdrawal stopped another interest")
	default:
	}
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
	select {
	case <-native.stream.closed:
	case <-time.After(time.Second):
		t.Fatal("final view close retained source")
	}
}
