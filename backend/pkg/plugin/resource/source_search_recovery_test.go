package resource

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func searchRecoveryCatalog(t *testing.T, epoch, revision string) resourcev2.Catalog {
	t.Helper()
	catalog := canonicalTestCatalog("p1", "native::Pod")
	catalog.Types[0].Capabilities = append(catalog.Types[0].Capabilities, resourcev2.Capability{
		Operation: resourcev2.OperationSourceUpdates, Scope: resourcev2.QueryScope{}, Guarantee: resourcev2.ContinuityBestEffort,
	})
	var err error
	catalog.Revision, err = resourcev2.BindCatalogRevision(epoch, revision)
	require.NoError(t, err)
	return catalog
}

func TestObservedSearchCatalogChangeRefreshesOnlyFreshWatchEvidence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		epoch := bindingTestEpoch(t)
		catalog := searchRecoveryCatalog(t, epoch, "before")
		ctrl, _, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
			p.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
		})
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		view, err := ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
		require.NoError(t, err)
		defer func() { _ = ctrl.closeView(ctx, "p1", view.ViewID) }()
		before := sourceNextOpen(t, provider)
		old := sourceTestRecord(target.Target, "previous-only", "old")
		sourceSend(before.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(old)}}}})
		sourceSend(before.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Len(t, searchObserved(t, service, "previous-only", ObservedResourceScope{}).Hits, 1)

		catalog = searchRecoveryCatalog(t, epoch, "renamed")
		catalog.Types[0].DisplayName = "Renamed Pods"
		_, _, err = ctrl.ObserveCatalog(testInvocationContext(), "p1", target.Target.Route)
		require.NoError(t, err)
		after := sourceNextOpen(t, provider)
		require.Equal(t, catalog.Revision, after.revision)
		require.Equal(t, before.request.Target, after.request.Target)
		require.Empty(t, searchObserved(t, service, "previous-only", ObservedResourceScope{}).Hits, "old proofs must be gone before replacement commits")

		fresh := sourceTestRecord(target.Target, "fresh-snapshot", "fresh")
		sourceSend(after.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(fresh)}}}})
		sourceSend(after.stream, sourceBoundary(resourcev2.EnumerationUnknown))
		synctest.Wait()
		require.Empty(t, searchObserved(t, service, "previous-only", ObservedResourceScope{}).Hits, "an incomplete snapshot must not republish retained view rows")
		require.Len(t, searchObserved(t, service, "fresh-snapshot", ObservedResourceScope{}).Hits, 1)
		added := sourceTestRecord(target.Target, "new-update", "update")
		change := resourcev2.SourceChange{Kind: resourcev2.SourceChangeUpsert, Observation: &resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(added)}}
		sourceSend(after.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{change}}})
		synctest.Wait()
		require.Len(t, searchObserved(t, service, "new-update", ObservedResourceScope{}).Hits, 1)
	})
}

func TestObservedSearchWatchResnapshotsAfterAuthorityRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		epoch := bindingTestEpoch(t)
		catalog := searchRecoveryCatalog(t, epoch, "before")
		started, release := make(chan struct{}), make(chan struct{})
		resume := sync.OnceFunc(func() { close(release) })
		defer resume()
		ctrl, _, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
			p.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
			p.StartConnectionFunc = func(_ context.Context, connection string) (types.ConnectionStatus, error) {
				if connection == "sibling" {
					close(started)
					<-release
				}
				return types.ConnectionStatus{Connection: &types.Connection{ID: connection}, Status: types.ConnectionStatusConnected}, nil
			}
		})
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		route := target.Target.Route
		service := NewObservedResourceSearch(ctrl, owner)
		view, err := ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
		require.NoError(t, err)
		defer func() { _ = ctrl.closeView(ctx, "p1", view.ViewID) }()
		before := sourceNextOpen(t, provider)
		old := sourceTestRecord(target.Target, "old-proof", "old")
		sourceSend(before.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(old)}}}})
		sourceSend(before.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Len(t, searchObserved(t, service, "old-proof", ObservedResourceScope{}).Hits, 1)

		startDone := make(chan error, 1)
		go func() {
			_, startErr := ctrl.StartConnection(ctx, "p1", "sibling")
			startDone <- startErr
		}()
		<-started
		catalog = searchRecoveryCatalog(t, epoch, "added-type")
		extra := catalog.Types[0]
		extra.Type, extra.DisplayName = "native::Job", "Jobs"
		catalog.Types = append(catalog.Types, extra)
		inventoryCtx, err := ctrl.admit(ctx, "resource.Enumerate", readTarget("p1", target.Target))
		require.NoError(t, err)
		admission, fresh, err := ctrl.routeCatalog(inventoryCtx, "p1", route)
		require.NoError(t, err)
		stamp := ctrl.observedSearchCatalogState(inventoryCtx, "p1", admission.generation, route)
		_, err = ctrl.resolveCatalogAuthoritySet(inventoryCtx, "p1", route, fresh, admission, &stamp)
		require.ErrorIs(t, err, errAuthorityCatalogConflict)
		require.Empty(t, searchObserved(t, service, "old-proof", ObservedResourceScope{}).Hits)
		require.Empty(t, provider.opens, "a failed commit must not start a replacement watch")

		resume()
		require.NoError(t, <-startDone)
		closeEntered, finishClose := blockSearchRefreshClose(retryTestSession(ctrl, view.ViewID))
		defer finishClose()
		retryDone := make(chan error, 1)
		go func() {
			_, retryErr := ctrl.StartConnection(ctx, "p1", route.Connection)
			retryDone <- retryErr
		}()
		// The session is locked until the close ends, and synctest.Wait would wait for whoever waits for it: a mutex is no durable block.
		<-closeEntered
		require.NoError(t, <-retryDone, "the connection is admitted while the source closes")
		finishClose()
		after := sourceNextOpen(t, provider)
		require.Equal(t, catalog.Revision, after.revision)
		require.Equal(t, before.request.Target, after.request.Target)
		newRecord := sourceTestRecord(target.Target, "new-proof", "new")
		sourceSend(after.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(newRecord)}}}})
		sourceSend(after.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Len(t, searchObserved(t, service, "new-proof", ObservedResourceScope{}).Hits, 1)
		require.Empty(t, searchObserved(t, service, "old-proof", ObservedResourceScope{}).Hits)

		stamp = ctrl.observedSearchCatalogState(inventoryCtx, "p1", admission.generation, route)
		_, err = ctrl.resolveCatalogAuthoritySet(inventoryCtx, "p1", route, fresh, admission, &stamp)
		require.NoError(t, err)
		synctest.Wait()
		require.Empty(t, provider.opens, "an already restored watch must keep its snapshot")
	})
}

// The session is locked while its stream closes. A start that waited for that lock would hold Connect for as long as the close takes. The test runs in no synctest bubble: a goroutine that
// waits for a mutex is not durably blocked, so a bubble would wait for it until the test binary ends.
func TestAStartDoesNotWaitForASourceThatCloses(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
		p.StartConnectionFunc = func(_ context.Context, connection string) (types.ConnectionStatus, error) {
			return types.ConnectionStatus{Connection: &types.Connection{ID: connection}, Status: types.ConnectionStatusConnected}, nil
		}
	})
	_, ctx := windowScope(t, ctrl)
	view, err := ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	require.NoError(t, err)
	sourceNextOpen(t, provider)
	session := retryTestSession(ctrl, view.ViewID)
	require.Eventually(t, func() bool {
		session.mu.Lock()
		defer session.mu.Unlock()
		return session.stream != nil
	}, 5*time.Second, time.Millisecond)
	closeEntered, finishClose := blockSearchRefreshClose(session)
	refreshed, started := make(chan error, 1), make(chan error, 1)
	go func() { refreshed <- ctrl.refreshView(ctx, "p1", view.ViewID) }()
	<-closeEntered
	go func() {
		_, startErr := ctrl.StartConnection(ctx, "p1", target.Target.Route.Connection)
		started <- startErr
	}()
	select {
	case err = <-started:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Error("the start waits for the source to close")
	}
	finishClose()
	require.NoError(t, <-refreshed)
}

func blockSearchRefreshClose(s *sourceSession) (<-chan struct{}, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	gate := refreshCloseGate{SourceStream: s.stream, entered: make(chan struct{}), release: make(chan struct{})}
	s.stream = gate
	return gate.entered, sync.OnceFunc(func() { close(gate.release) })
}

func TestObservedSearchCatalogSupersedesBlockedRefresh(t *testing.T) {
	for _, tc := range []struct {
		name     string
		withdraw bool
	}{
		{name: "compatible revision"},
		{name: "type withdrawn", withdraw: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				epoch := bindingTestEpoch(t)
				catalog := searchRecoveryCatalog(t, epoch, "before")
				ctrl, events, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
					p.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
				})
				ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
				route := target.Target.Route
				view, err := ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
				require.NoError(t, err)
				defer func() { _ = ctrl.closeView(ctx, "p1", view.ViewID) }()
				before := sourceNextOpen(t, provider)
				sourceSend(before.stream, sourceBoundary(resourcev2.EnumerationExhausted))
				synctest.Wait()

				closeEntered, finishClose := blockSearchRefreshClose(retryTestSession(ctrl, view.ViewID))
				defer finishClose()
				catalog = searchRecoveryCatalog(t, epoch, "blocking")
				_, _, err = ctrl.ObserveCatalog(ctx, "p1", route)
				require.NoError(t, err)
				<-closeEntered

				catalog = searchRecoveryCatalog(t, epoch, "queued")
				_, _, err = ctrl.ObserveCatalog(ctx, "p1", route)
				require.NoError(t, err)
				catalog = searchRecoveryCatalog(t, epoch, "latest")
				if tc.withdraw {
					catalog.Types = []resourcev2.ResourceType{}
				}
				_, _, err = ctrl.ObserveCatalog(ctx, "p1", route)
				require.NoError(t, err)
				finishClose()
				synctest.Wait()

				if !tc.withdraw {
					after := sourceNextOpen(t, provider)
					require.Equal(t, catalog.Revision, after.revision)
					require.Equal(t, before.request.Target, after.request.Target)
					require.Empty(t, provider.opens, "superseded revisions must not open")
					return
				}
				require.Empty(t, provider.opens, "a withdrawn type must not reopen")
				states, err := ctrl.GetSourceStates(ctx, "p1", route)
				require.NoError(t, err)
				status := states.Types[target.Target.Type]
				require.Equal(t, sourceStateFailed, status.State)
				require.NotNil(t, status.Error)
				require.Equal(t, scopeCodeResetRequired, status.Error.Code)
				notifications := events.EventsWithKey(EventSourceState)
				require.NotEmpty(t, notifications)
				require.Equal(t, HostSourceStateEvent{PluginID: "p1", Route: route, Type: target.Target.Type, Status: status},
					notifications[len(notifications)-1].Data[0])
				viewFailure := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
					return e.Status != nil && e.Status.State == sourceStateFailed
				})
				require.Equal(t, status, *viewFailure.Status)
			})
		})
	}
}

func TestObservedSearchCatalogChangeCannotRenewRetiredWatchAuthority(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		epoch := bindingTestEpoch(t)
		catalog := searchRecoveryCatalog(t, epoch, "before")
		ctrl, _, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
			p.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
		})
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		view, err := ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
		require.NoError(t, err)
		defer func() { _ = ctrl.closeView(ctx, "p1", view.ViewID) }()
		stream := sourceNextOpen(t, provider).stream
		old := sourceTestRecord(target.Target, "retired-resource", "old")
		sourceSend(stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(old)}}}})
		sourceSend(stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Len(t, searchObserved(t, service, "retired-resource", ObservedResourceScope{}).Hits, 1)

		catalog = searchRecoveryCatalog(t, epoch, "withdrawn")
		catalog.Types = []resourcev2.ResourceType{}
		_, _, err = ctrl.ObserveCatalog(testInvocationContext(), "p1", target.Target.Route)
		require.NoError(t, err)
		catalog = searchRecoveryCatalog(t, epoch, "returned")
		replacement := admittedReadTarget(t, ctrl, "p1", target.Target.Route.Connection, target.Target.Type)
		require.NotEqual(t, target.Target.Authority, replacement.Target.Authority)
		synctest.Wait()
		select {
		case opened := <-provider.opens:
			t.Fatalf("retired search watch reopened with authority %q", opened.request.Target.Authority)
		default:
		}
		require.Empty(t, searchObserved(t, service, "retired-resource", ObservedResourceScope{}).Hits)
	})
}

func TestObservedSearchCatalogChangeRechecksWatchPermission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		epoch := bindingTestEpoch(t)
		catalog := searchRecoveryCatalog(t, epoch, "before")
		ctrl, _, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
			p.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
		})
		var revoked bool
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
			if revoked && operation == observedWatchOperation {
				return errors.New("revoked")
			}
			return nil
		}))
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		view, err := ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
		require.NoError(t, err)
		defer func() { _ = ctrl.closeView(ctx, "p1", view.ViewID) }()
		stream := sourceNextOpen(t, provider).stream
		sourceSend(stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()

		revoked = true
		catalog = searchRecoveryCatalog(t, epoch, "renamed")
		_, _, err = ctrl.ObserveCatalog(testInvocationContext(), "p1", target.Target.Route)
		require.NoError(t, err)
		synctest.Wait()
		select {
		case <-provider.opens:
			t.Fatal("the revoked watch acquired a fresh native snapshot")
		default:
		}
	})
}
