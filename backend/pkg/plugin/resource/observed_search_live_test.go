package resource

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestObservedSearchLiveMembershipExpiresOnlyAfterLastViewCloses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}
		first, err := ctrl.OpenSourceView(ctx, "p1", request)
		require.NoError(t, err)
		defer func() { _ = ctrl.CloseSourceView(ctx, "p1", first.ViewID) }()
		stream := sourceNextOpen(t, provider).stream
		second, err := ctrl.OpenSourceView(ctx, "p1", request)
		require.NoError(t, err)
		defer func() { _ = ctrl.CloseSourceView(ctx, "p1", second.ViewID) }()
		// A graph reader shares this native stream, but does not own a list view.
		admitted, err := ctrl.admit(ctx, "resource.GetRelated", readTarget("p1", target.Target))
		require.NoError(t, err)
		borrowed, err := ctrl.sources.acquire(admitted, "p1", target.Target, "ifSupported")
		require.NoError(t, err)
		defer ctrl.sources.releaseInterest(borrowed)
		ref := sourceTestRecord(target.Target, "Cart", "uid-1")
		sourceSend(stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(ref)}}}})
		sourceSend(stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		hits := searchObserved(t, service, "cart", ObservedResourceScope{}).Hits
		require.Len(t, hits, 1)
		handle := hits[0].Handle
		assertLive := func() {
			t.Helper()
			current := searchObserved(t, service, "cart", ObservedResourceScope{}).Hits
			require.Len(t, current, 1)
			require.Equal(t, handle, current[0].Handle)
		}
		time.Sleep(observedSearchTTL + time.Second)
		assertLive()
		require.NoError(t, ctrl.CloseSourceView(ctx, "p1", first.ViewID))
		time.Sleep(observedSearchTTL + time.Second)
		assertLive()
		require.NoError(t, ctrl.CloseSourceView(ctx, "p1", second.ViewID))
		select {
		case <-stream.closed:
			t.Fatal("closing list views must not close the graph reader's stream")
		default:
		}
		time.Sleep(observedSearchTTL - time.Second)
		assertLive()
		time.Sleep(time.Second)
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, "a graph reader must not extend last-seen retention")
	})
}

func TestObservedSearchKeepsIndependentLiveProofWhenOneWatchCloses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, all := sourceTestFixture(t, func(p *scriptedSourceProvider) {
			orig := p.CatalogFunc
			p.CatalogFunc = func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				catalog, err := orig(ctx, request)
				typ := &catalog.Types[0]
				typ.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
				typ.QueryDimensions = typ.IdentityDimensions
				wide := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
				typ.Capabilities = []resourcev2.Capability{
					{Operation: resourcev2.OperationEnumerate, Scope: wide},
					{Operation: resourcev2.OperationSourceUpdates, Scope: wide, Guarantee: resourcev2.ContinuityBestEffort},
				}
				return catalog, err
			}
		})
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		one, err := ctrl.ResolveTarget(ctx, "p1", ResolveTargetRequest{
			Route: all.Target.Route, Type: all.Target.Type, Representation: all.Target.Representation,
			Scope: resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: new([]string{"dev"})}},
		})
		require.NoError(t, err)
		record := sourceTestRecord(all.Target, "Cart", "uid-1")
		record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "dev"}}
		open := func(target ResolvedTarget, name string) (HostSourceViewOpened, *scriptedSourceStream) {
			t.Helper()
			view, openErr := ctrl.OpenSourceView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
			require.NoError(t, openErr)
			stream := sourceNextOpen(t, provider).stream
			observation := resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record), DisplayName: &name}
			sourceSend(stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{observation}}})
			sourceSend(stream, sourceBoundary(resourcev2.EnumerationExhausted))
			synctest.Wait()
			return view, stream
		}
		first, _ := open(all, "Cart wide")
		defer func() { _ = ctrl.CloseSourceView(ctx, "p1", first.ViewID) }()
		second, stream := open(one, "Cart scoped")
		defer func() { _ = ctrl.CloseSourceView(ctx, "p1", second.ViewID) }()
		result, err := service.SearchObservedResources(t.Context(), "cart", 2, ObservedResourceScope{})
		require.NoError(t, err)
		hits := result.Hits
		require.Len(t, hits, 1, "overlapping watches share one identity result")
		require.NoError(t, ctrl.CloseSourceView(ctx, "p1", first.ViewID))
		time.Sleep(observedSearchTTL + time.Second)
		remaining := searchObserved(t, service, "cart scoped", ObservedResourceScope{}).Hits
		require.Len(t, remaining, 1)
		require.Equal(t, "Cart scoped", remaining[0].Name, "a closed view's name must not borrow another watch's proof")
		require.NotEqual(t, hits[0].Handle, remaining[0].Handle)
		other := sourceTestRecord(all.Target, "Production", "uid-2")
		other.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "prod"}}
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return resourcev2.SourcePage{Records: []resourcev2.Record{other}, Count: resourcev2.Count{Kind: "exact", Value: new("1")}, Coverage: other.Coverage, Consistency: resourcev2.ConsistencyBestEffort}, nil
		}
		_, err = ctrl.Enumerate(ctx, "p1", HostEnumerateRequest{TargetID: all.TargetID, Request: resourcev2.EnumerateRequest{Target: all.Target, PageSize: 1}})
		require.NoError(t, err)
		sourceSend(stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN"}})
		synctest.Wait()
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, "a denial is not a graceful close")
		require.Len(t, searchObserved(t, service, "production", ObservedResourceScope{}).Hits, 1, "denial of one query scope must not retire independent proof")
	})
}

func TestObservedSearchBatchedRemovalsInvalidateFiniteObservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		record := sourceTestRecord(target.Target, "Cart", "uid-1")
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return resourcev2.SourcePage{Records: []resourcev2.Record{record}, Count: resourcev2.Count{Kind: "exact", Value: new("1")}, Coverage: record.Coverage, Consistency: resourcev2.ConsistencyBestEffort}, nil
		}
		_, err := ctrl.Enumerate(ctx, "p1", HostEnumerateRequest{TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 1}})
		require.NoError(t, err)
		view, err := ctrl.OpenSourceView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
		require.NoError(t, err)
		defer func() { _ = ctrl.CloseSourceView(ctx, "p1", view.ViewID) }()
		stream := sourceNextOpen(t, provider).stream
		sourceSend(stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Len(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, 1)

		diff := record.Reference
		diff.Incarnation = new("uid-2")
		otherRemoval := resourcev2.SourceChange{Kind: resourcev2.SourceChangeRemove, Reference: &diff}
		sourceSend(stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{otherRemoval}}})
		synctest.Wait()
		require.Len(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, 1, "a different incarnation is not deletion proof")

		matching := resourcev2.SourceChange{Kind: resourcev2.SourceChangeRemove, Reference: &record.Reference}
		sourceSend(stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{matching, otherRemoval}}})
		synctest.Wait()
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, "a later unrelated removal must not hide deletion proof")
	})
}
