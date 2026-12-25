package resource

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func searchObserved(t *testing.T, service *ObservedResourceSearch, query string, scope ObservedResourceScope) ObservedResourceSearchResult {
	t.Helper()
	out, err := service.SearchObservedResources(t.Context(), query, 1, scope)
	require.NoError(t, err)
	return out
}

func TestObservedSearchFinitePageIsWindowScopedAndNeverQueriesUpstream(t *testing.T) {
	var calls atomic.Int32
	ctrl, _, provider, first := sourceTestFixture(t)
	catalog := provider.currentCatalog()
	provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		calls.Add(1)
		return catalog(ctx, request)
	})
	provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
		calls.Add(1)
		return resourcev2.Record{}, resourcev2.NewError("NOT_FOUND", "No such resource.")
	}
	second := admittedReadTarget(t, ctrl, "p1", "other", "native::Pod")
	provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		calls.Add(1)
		record := sourceTestRecord(request.Target, "Cart", "uid-1")
		if request.Target.Route == second.Target.Route {
			record = sourceTestRecord(request.Target, "CartWorker", "uid-2")
		}
		record.Body.Map["password"] = resourcev2.Value{Kind: "string", String: "search-leak-sentinel"}
		return resourcev2.SourcePage{Records: []resourcev2.Record{record}, Count: resourcev2.Count{Kind: "exact", Value: new("1")}, Coverage: record.Coverage, Consistency: resourcev2.ConsistencyBestEffort}, nil
	}
	owner := invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, owner)
	for _, target := range []ResolvedTarget{first, second} {
		_, err := ctrl.Enumerate(owner.Context(t.Context()), "p1", HostEnumerateRequest{TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 1}})
		require.NoError(t, err)
	}
	before := calls.Load()
	firstHint := &ObservedResourceRankingContext{PluginID: "p1", ConnectionID: first.Target.Route.Connection}
	secondHint := &ObservedResourceRankingContext{PluginID: "p1", ConnectionID: second.Target.Route.Connection}
	matches := searchObserved(t, service, "cart", ObservedResourceScope{RankingContext: secondHint})
	require.True(t, matches.Limited)
	require.Len(t, matches.Hits, 1)
	require.Equal(t, "Cart", matches.Hits[0].ID)
	require.Equal(t, "exact", matches.Hits[0].Tier)
	unobserved := ObservedResourceScope{RankingContext: &ObservedResourceRankingContext{PluginID: "p1", ConnectionID: "unobserved"}}
	require.Equal(t, matches, searchObserved(t, service, "cart", unobserved), "ranking context must not acquire new observations")
	narrow := searchObserved(t, service, "cart", ObservedResourceScope{
		ConnectionID: "other", ResourceKey: second.Target.Type, ID: "CartWorker", RankingContext: firstHint,
	})
	require.Len(t, narrow.Hits, 1, "exact scope must apply before the cap")
	require.Equal(t, "CartWorker", narrow.Hits[0].ID)
	require.False(t, narrow.Limited)
	inline := searchObserved(t, service, "connection:other cart", ObservedResourceScope{RankingContext: firstHint})
	require.Equal(t, narrow.Hits, inline.Hits, "a typed filter overrides ranking context")
	require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{ID: "cartworker"}).Hits)
	require.Empty(t, searchObserved(t, service, "search-leak-sentinel", ObservedResourceScope{}).Hits)
	onlyScope := searchObserved(t, service, "", ObservedResourceScope{ID: "CartWorker", RankingContext: firstHint})
	require.Len(t, onlyScope.Hits, 1)
	require.Equal(t, "CartWorker", onlyScope.Hits[0].ID)
	var deniedScopes int
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
		if operation == observedSearchOperation && target.Connection == first.Target.Route.Connection {
			deniedScopes++
			return resourcev2.NewError("FORBIDDEN", "Revoked source scope.")
		}
		return nil
	}))
	require.Empty(t, searchObserved(t, service, " \t", ObservedResourceScope{RankingContext: firstHint}).Hits)
	require.Zero(t, deniedScopes, "ranking context alone must not search or re-admit observed routes")
	remaining := searchObserved(t, service, "cart", ObservedResourceScope{RankingContext: firstHint})
	require.Len(t, remaining.Hits, 1)
	require.Equal(t, "CartWorker", remaining.Hits[0].ID, "revoked exact match cannot consume the result cap")
	otherWindow := NewObservedResourceSearch(ctrl, invocation.NewScope(invocation.KindWindow))
	require.Empty(t, searchObserved(t, otherWindow, "cart", ObservedResourceScope{RankingContext: firstHint}).Hits)
	_, err := otherWindow.ResolveObservedResource(t.Context(), matches.Hits[0].Handle)
	require.Error(t, err)
	_, err = NewObservedResourceSearch(ctrl, invocation.NewScope(invocation.KindAgent)).SearchObservedResources(t.Context(), "cart", 1, ObservedResourceScope{RankingContext: firstHint})
	require.Error(t, err)
	require.Equal(t, before, calls.Load(), "search, including rejected calls, must use only local observations")
	require.Empty(t, provider.opens, "search may not start a watch")
}

func TestObservedSearchRanksExactObservedRouteAndScope(t *testing.T) {
	const kind = "native::Pod"
	ctrl, _ := newTestControllerWithEmitter(t)
	owner := invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, owner)
	for _, pluginID := range []string{"p1", "p2"} {
		registerMockPlugin(ctrl, pluginID, observedSearchRankingProvider(pluginID, kind))
		for _, connection := range []string{"conn-1", "CONN-1"} {
			target := admittedReadTarget(t, ctrl, pluginID, connection, kind)
			_, err := ctrl.Enumerate(owner.Context(t.Context()), pluginID, HostEnumerateRequest{
				TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 2},
			})
			require.NoError(t, err)
		}
	}

	const hitCount = 8
	allHits := func(scope ObservedResourceScope) []ObservedResourceHit {
		t.Helper()
		found, err := service.SearchObservedResources(t.Context(), "cart", hitCount, scope)
		require.NoError(t, err)
		require.False(t, found.Limited)
		return found.Hits
	}
	baseline := allHits(ObservedResourceScope{})
	require.Len(t, baseline, hitCount)
	for _, preferred := range baseline {
		hint := &ObservedResourceRankingContext{
			PluginID: preferred.PluginID, ConnectionID: preferred.ConnectionID,
			ScopeDimension: "namespace", ScopeValue: preferred.ScopeValue,
		}
		scope := ObservedResourceScope{RankingContext: hint}
		// The other scope on this route comes second. Partial route matches
		// elsewhere remain in baseline order.
		want := make([]ObservedResourceHit, 0, hitCount)
		want = append(want, preferred)
		for _, hit := range baseline {
			if hit.PluginID == preferred.PluginID && hit.ConnectionID == preferred.ConnectionID && hit.Handle != preferred.Handle {
				want = append(want, hit)
			}
		}
		for _, hit := range baseline {
			if hit.PluginID != preferred.PluginID || hit.ConnectionID != preferred.ConnectionID {
				want = append(want, hit)
			}
		}
		require.Equal(t, want, allHits(scope))
		capped := searchObserved(t, service, "cart", scope)
		require.Equal(t, want[:1], capped.Hits, "context must rank before the result cap")

		firstOnRoute := slices.IndexFunc(baseline, func(hit ObservedResourceHit) bool {
			return hit.PluginID == preferred.PluginID && hit.ConnectionID == preferred.ConnectionID
		})
		for _, dimension := range []string{"", "region"} {
			hint.ScopeDimension = dimension
			routeOnly := searchObserved(t, service, "cart", scope)
			require.Equal(t, baseline[firstOnRoute:firstOnRoute+1], routeOnly.Hits, "an absent or unrelated dimension must not rank its value")
		}
	}

	for _, hint := range []ObservedResourceRankingContext{
		{PluginID: "p2", ConnectionID: "conn-1 ", ScopeDimension: "namespace", ScopeValue: "east team"},
		{PluginID: "P2", ConnectionID: "conn-1", ScopeDimension: "namespace", ScopeValue: "east team"},
		{PluginID: "p2", ScopeDimension: "namespace", ScopeValue: "east team"},
		{ConnectionID: "conn-1", ScopeDimension: "namespace", ScopeValue: "east team"},
	} {
		require.Equal(t, baseline, allHits(ObservedResourceScope{RankingContext: &hint}), "stale and incomplete tuples must be neutral")
	}
}

func observedSearchRankingProvider(pluginID, kind string) *mockProvider {
	return &mockProvider{
		CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog := canonicalTestCatalog(pluginID, kind)
			typ := &catalog.Types[0]
			typ.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
			typ.QueryDimensions = typ.IdentityDimensions
			typ.Capabilities = []resourcev2.Capability{{
				Operation: resourcev2.OperationEnumerate,
				Scope:     resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}},
			}}
			return catalog, nil
		},
		EnumerateFunc: func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			scopes := [...]string{"east team", "East team"}
			records := make([]resourcev2.Record, len(scopes))
			for i, scope := range scopes {
				records[i] = sourceTestRecord(request.Target, "Cart", "uid-1")
				records[i].Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: scope}}
			}
			return resourcev2.SourcePage{
				Records: records, Count: resourcev2.Count{Kind: "exact", Value: new("2")},
				Coverage: records[0].Coverage, Consistency: resourcev2.ConsistencyBestEffort,
			}, nil
		},
	}
}

func TestObservedSearchReportsNameWordsAndApprovedScope(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
		original := p.currentCatalog()
		p.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := original(ctx, request)
			typ := &catalog.Types[0]
			typ.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}, {Name: "region"}}
			typ.QueryDimensions = typ.IdentityDimensions
			wide := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}, {Dimension: "region", Match: resourcev2.ScopeAny}}
			typ.Capabilities = []resourcev2.Capability{
				{Operation: resourcev2.OperationEnumerate, Scope: wide},
				{Operation: resourcev2.OperationGet, Scope: wide},
			}
			return catalog, err
		})
	})
	const identifier = "system:controller:certificate-controller"
	const phrase = "Cart worker"
	records := []resourcev2.Record{sourceTestRecord(target.Target, identifier, "uid-1"), sourceTestRecord(target.Target, phrase, "uid-2")}
	for i := range records {
		records[i].Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "east team"}, {Dimension: "region", Value: "internal"}}
	}
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return resourcev2.SourcePage{Records: records, Count: resourcev2.Count{Kind: "exact", Value: new("2")}, Coverage: records[0].Coverage, Consistency: resourcev2.ConsistencyBestEffort}, nil
	}
	provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
		return records[0], nil
	}
	owner := invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, owner)
	result := searchObserved(t, service, `scope:"east team" "Cart worker"`, ObservedResourceScope{})
	require.Empty(t, result.Hits)
	require.Equal(t, 2, result.NameWordCount, "metadata is available before any observation")

	_, err := ctrl.Enumerate(owner.Context(t.Context()), "p1", HostEnumerateRequest{TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 2}})
	require.NoError(t, err)
	result = searchObserved(t, service, `scope:"east team" `+identifier, ObservedResourceScope{})
	require.Len(t, result.Hits, 1)
	require.Equal(t, identifier, result.Hits[0].ID)
	require.Equal(t, "east team", result.Hits[0].ScopeValue)
	require.Equal(t, 1, result.NameWordCount, "punctuation does not split an identifier")
	resolved, err := service.ResolveObservedResource(t.Context(), result.Hits[0].Handle)
	require.NoError(t, err)
	require.Equal(t, "east team", resolved.ScopeValue)

	for _, alias := range []string{"scope", "ns", "namespace"} {
		result = searchObserved(t, service, alias+`:"east team" "`+phrase+`"`, ObservedResourceScope{})
		require.Len(t, result.Hits, 1)
		require.Equal(t, phrase, result.Hits[0].ID)
		require.Equal(t, 2, result.NameWordCount)
	}
	result = searchObserved(t, service, `scope:"east team"`, ObservedResourceScope{})
	require.NotEmpty(t, result.Hits)
	require.Zero(t, result.NameWordCount)
	result = searchObserved(t, service, "scope:internal "+identifier, ObservedResourceScope{})
	require.Empty(t, result.Hits, "unapproved dimensions do not become display facets")
	require.Equal(t, 1, result.NameWordCount)
}

func TestObservedSearchWatchPublishesOnlyCommittedRowsAndRetiresHandles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		view, err := ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
		require.NoError(t, err)
		defer ctrl.closeView(ctx, "p1", view.ViewID) //nolint:errcheck // Test cleanup after reset.
		stream := sourceNextOpen(t, provider).stream
		record := sourceTestRecord(target.Target, "opaque-123", "uid-1")
		observation := resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record), DisplayName: new("Cart-front")}
		sourceSend(stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{observation}}})
		synctest.Wait()
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, "staged rows must not leak")
		sourceSend(stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		first := searchObserved(t, service, "cart", ObservedResourceScope{}).Hits
		require.Len(t, first, 1)
		require.Equal(t, "opaque-123", first[0].ID, "display name is not canonical identity")
		require.Equal(t, "Cart-front", first[0].Name)
		upsert := func() {
			t.Helper()
			sourceSend(stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &observation}}}})
			synctest.Wait()
		}
		upsert()
		same := searchObserved(t, service, "cart", ObservedResourceScope{}).Hits
		require.Len(t, same, 1)
		require.Equal(t, first[0].Handle, same[0].Handle)
		observation.Record.Reference.Incarnation = new("uid-2")
		upsert()
		replacement := searchObserved(t, service, "cart", ObservedResourceScope{}).Hits
		require.Len(t, replacement, 1)
		require.NotEqual(t, first[0].Handle, replacement[0].Handle)
		_, err = service.ResolveObservedResource(t.Context(), first[0].Handle)
		require.Error(t, err)
		sourceSend(stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeRemove, Reference: &observation.Record.Reference}}}})
		synctest.Wait()
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits)
		upsert()
		require.Len(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, 1)
		sourceSend(stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
		synctest.Wait()
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, "continuity loss retires committed watch observations")
	})
}

func TestObservedSearchResolveRechecksExactIdentityRevokeResetAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		record := sourceTestRecord(target.Target, "Cart", "uid-1")
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return resourcev2.SourcePage{Records: []resourcev2.Record{record}, Count: resourcev2.Count{Kind: "exact", Value: new("1")}, Coverage: record.Coverage, Consistency: resourcev2.ConsistencyBestEffort}, nil
		}
		var gets int
		var replacement bool
		provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
			gets++
			require.Equal(t, target.Target.Route, request.Route)
			require.Equal(t, record.Reference, request.Reference)
			out := record
			if replacement {
				out.Reference.Incarnation = new("different-instance")
			}
			return out, nil
		}
		var revoked bool
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, grant invocation.Target) error {
			if revoked && operation == "resource.Enumerate" && grant.Connection == target.Target.Route.Connection {
				return resourcev2.NewError("FORBIDDEN", "revoked")
			}
			return nil
		}))
		observe := func() ObservedResourceHit {
			t.Helper()
			_, err := ctrl.Enumerate(ctx, "p1", HostEnumerateRequest{TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 1}})
			require.NoError(t, err)
			hits := searchObserved(t, service, "cart", ObservedResourceScope{}).Hits
			require.Len(t, hits, 1)
			return hits[0]
		}
		hit := observe()
		resolved, err := service.ResolveObservedResource(t.Context(), hit.Handle)
		require.NoError(t, err)
		require.Equal(t, record.Reference, resolved.Reference)
		require.Equal(t, 1, gets)
		replacement = true
		_, err = service.ResolveObservedResource(t.Context(), hit.Handle)
		require.Error(t, err, "a same-address replacement is not the selected object")
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, "a stale receipt must not keep taking a result slot")
		replacement = false
		hit = observe()
		revoked = true
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits)
		_, err = service.ResolveObservedResource(t.Context(), hit.Handle)
		require.Error(t, err)
		require.Equal(t, 2, gets, "permission loss must not dispatch Get")
		revoked = false
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, "grant restoration must not resurrect a retired observation")
		hit = observe()
		time.Sleep(observedSearchTTL / 2)
		require.Equal(t, hit.Handle, observe().Handle, "a fresh page extends last-seen retention without changing identity")
		time.Sleep(observedSearchTTL / 2)
		require.Len(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, 1)
		time.Sleep(observedSearchTTL / 2)
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits)
		_, err = service.ResolveObservedResource(t.Context(), hit.Handle)
		require.Error(t, err)
		hit = observe()
		release, err := ctrl.fenceStoppedRoute(nil, "p1", target.Target.Route.Connection, nil)
		require.NoError(t, err)
		release()
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits)
		_, err = service.ResolveObservedResource(t.Context(), hit.Handle)
		require.Error(t, err)
		require.Equal(t, 2, gets)
	})
}

// A type may honestly state no incarnation. Its address is then all that a hit names, and the exact Get still says whether something is there.
func TestObservedSearchResolvesARecordThatStatesNoIncarnation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		get      func(resourcev2.Record) (resourcev2.Record, error)
		resolves bool
	}{
		{name: "still there", get: func(r resourcev2.Record) (resourcev2.Record, error) { return r, nil }, resolves: true},
		{name: "gone", get: func(resourcev2.Record) (resourcev2.Record, error) {
			return resourcev2.Record{}, resourcev2.NewError("NOT_FOUND", "gone")
		}},
		{name: "another address", get: func(r resourcev2.Record) (resourcev2.Record, error) {
			r.Reference.Address.ID = "other"
			return r, nil
		}},
		{name: "states one now", get: func(r resourcev2.Record) (resourcev2.Record, error) {
			r.Reference.Incarnation = new("uid-1")
			return r, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl, _, provider, target := sourceTestFixture(t)
			owner := invocation.NewScope(invocation.KindWindow)
			service := NewObservedResourceSearch(ctrl, owner)
			record := sourceTestRecord(target.Target, "Cart", "")
			provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
				return resourcev2.SourcePage{Records: []resourcev2.Record{record}, Count: resourcev2.Count{Kind: "exact", Value: new("1")}, Coverage: record.Coverage, Consistency: resourcev2.ConsistencyBestEffort}, nil
			}
			gets := 0
			provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
				gets++
				return tc.get(record)
			}
			_, err := ctrl.Enumerate(owner.Context(t.Context()), "p1", HostEnumerateRequest{TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 1}})
			require.NoError(t, err)
			hits := searchObserved(t, service, "cart", ObservedResourceScope{}).Hits
			require.Len(t, hits, 1)
			resolved, err := service.ResolveObservedResource(t.Context(), hits[0].Handle)
			require.Equal(t, 1, gets, "the host reads the exact address before it opens it")
			if tc.resolves {
				require.NoError(t, err)
				require.Equal(t, record.Reference, resolved.Reference)
				return
			}
			require.Error(t, err)
		})
	}
}

func TestObservedSearchDoesNotDeliverAfterWindowRetirement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		record := sourceTestRecord(target.Target, "Cart", "uid-1")
		page := resourcev2.SourcePage{Records: []resourcev2.Record{record}, Count: resourcev2.Count{Kind: "exact", Value: new("1")}, Coverage: record.Coverage, Consistency: resourcev2.ConsistencyBestEffort}
		input := HostEnumerateRequest{TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 1}}
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return page, nil
		}
		_, err := ctrl.Enumerate(ctx, "p1", input)
		require.NoError(t, err)
		hits := searchObserved(t, service, "cart", ObservedResourceScope{}).Hits
		require.Len(t, hits, 1)
		release := make(chan struct{})
		entered := make(chan struct{}, 2)
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			entered <- struct{}{}
			<-release
			return page, nil
		}
		provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
			entered <- struct{}{}
			<-release
			return record, nil
		}
		getDone, pageDone := make(chan error, 1), make(chan error, 1)
		go func() {
			_, resolveErr := service.ResolveObservedResource(t.Context(), hits[0].Handle)
			getDone <- resolveErr
		}()
		go func() {
			_, enumerateErr := ctrl.Enumerate(ctx, "p1", input)
			pageDone <- enumerateErr
		}()
		<-entered
		<-entered
		ctrl.RetireSourceOwner(owner.Principal().Owner())
		close(release)
		require.Error(t, <-getDone, "an in-flight exact Get must not outlive its actor")
		require.NoError(t, <-pageDone)
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, "a late page must not recreate a retired actor")
	})
}

func TestObservedSearchOversizedNamesArePartialAndNativeDenialRetiresPages(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	owner := invocation.NewScope(invocation.KindWindow)
	ctx := owner.Context(t.Context())
	service := NewObservedResourceSearch(ctrl, owner)
	oversized := strings.Repeat("a", maxObservedSearchNameBytes+1)
	records := []resourcev2.Record{sourceTestRecord(target.Target, "Cart", "uid-1"), sourceTestRecord(target.Target, oversized, "uid-2")}
	var denied bool
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		if denied {
			return resourcev2.SourcePage{}, resourcev2.NewError("FORBIDDEN", "Source access was lost.")
		}
		return resourcev2.SourcePage{Records: records, Count: resourcev2.Count{Kind: "exact", Value: new("2")}, Coverage: records[0].Coverage, Consistency: resourcev2.ConsistencyBestEffort}, nil
	}
	input := HostEnumerateRequest{TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 2}}
	_, err := ctrl.Enumerate(ctx, "p1", input)
	require.NoError(t, err)
	over := searchObserved(t, service, oversized, ObservedResourceScope{})
	require.Empty(t, over.Hits)
	require.True(t, over.Limited, "storage limits must not look like exhaustive misses")
	require.Len(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, 1)
	denied = true
	_, err = ctrl.Enumerate(ctx, "p1", input)
	require.Error(t, err)
	require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, "native permission loss retires earlier pages")
}

func TestObservedSearchPageCannotCrossCatalogRevisionRoundTrip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var alternate atomic.Bool
		ctrl, _, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
			catalog := p.currentCatalog()
			p.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				out, err := catalog(ctx, req)
				if alternate.Load() {
					out.Revision = "r2"
					out.Types[0].DisplayName = "Enriched Pod"
				}
				return out, err
			})
		})
		owner := invocation.NewScope(invocation.KindWindow)
		service := NewObservedResourceSearch(ctrl, owner)
		entered, release := make(chan struct{}), make(chan struct{})
		const deniedCall = 2
		var calls atomic.Int32
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			name := "Fresh"
			if call := calls.Add(1); call <= deniedCall {
				entered <- struct{}{}
				<-release
				if call == deniedCall {
					return resourcev2.SourcePage{}, resourcev2.NewError("FORBIDDEN", "The old acquisition was denied.")
				}
				name = "Cart"
			}
			record := sourceTestRecord(target.Target, name, "uid-1")
			return resourcev2.SourcePage{Records: []resourcev2.Record{record}, Count: resourcev2.Count{Kind: "exact", Value: new("1")}, Coverage: record.Coverage, Consistency: resourcev2.ConsistencyBestEffort}, nil
		}
		ctx := owner.Context(t.Context())
		input := HostEnumerateRequest{TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 1}}
		read := func(done chan<- error) {
			_, err := ctrl.Enumerate(ctx, "p1", input)
			done <- err
		}
		done, denied := make(chan error, 1), make(chan error, 1)
		go read(done)
		<-entered
		go read(denied)
		<-entered
		view, openErr := ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
		require.NoError(t, openErr)
		defer func() { _ = ctrl.closeView(ctx, "p1", view.ViewID) }()
		stream := sourceNextOpen(t, provider).stream
		alternate.Store(true)
		changed := admittedReadTarget(t, ctrl, "p1", target.Target.Route.Connection, target.Target.Type)
		alternate.Store(false)
		restored := admittedReadTarget(t, ctrl, "p1", target.Target.Route.Connection, target.Target.Type)
		_, freshErr := ctrl.Enumerate(ctx, "p1", input)
		close(release)
		require.NotEqual(t, target.CatalogRevision, changed.CatalogRevision)
		require.Equal(t, target.CatalogRevision, restored.CatalogRevision)
		require.NoError(t, <-done, "the provider completed the original page")
		require.Error(t, <-denied)
		require.NoError(t, freshErr)
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, "returning to an old revision does not restore its admission")
		require.Len(t, searchObserved(t, service, "fresh", ObservedResourceScope{}).Hits, 1, "an old denial cannot retire fresh observations")
		sourceSend(stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN"}})
		synctest.Wait()
		require.Len(t, searchObserved(t, service, "fresh", ObservedResourceScope{}).Hits, 1, "a denial before the old watch's snapshot cannot retire fresh observations")
	})
}

func TestObservedSearchResolutionPreservesListProofAndPinsCatalog(t *testing.T) {
	var alternate, forbidResolve, roundTrip bool
	ctrl, _, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
		catalog := p.currentCatalog()
		p.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			out, err := catalog(ctx, req)
			if alternate {
				out.Revision = "r2"
			}
			return out, err
		})
	})
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
		if forbidResolve && operation == observedResolveOperation && target.Connection != "" {
			return resourcev2.NewError("FORBIDDEN", "Resource activation is not permitted.")
		}
		if roundTrip && operation == "resource.Get" {
			roundTrip = false
			alternate = true
			admittedReadTarget(t, ctrl, "p1", target.Connection, target.ResourceType)
			alternate = false
			admittedReadTarget(t, ctrl, "p1", target.Connection, target.ResourceType)
		}
		return nil
	}))
	owner := invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, owner)
	record := sourceTestRecord(target.Target, "Cart", "uid-1")
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return resourcev2.SourcePage{Records: []resourcev2.Record{record}, Count: resourcev2.Count{Kind: "exact", Value: new("1")}, Coverage: record.Coverage, Consistency: resourcev2.ConsistencyBestEffort}, nil
	}
	provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
		t.Error("denied or stale activation must not dispatch Get")
		return record, nil
	}
	observe := func() ObservedResourceHit {
		t.Helper()
		_, readErr := ctrl.Enumerate(owner.Context(t.Context()), "p1", HostEnumerateRequest{TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 1}})
		require.NoError(t, readErr)
		hits := searchObserved(t, service, "cart", ObservedResourceScope{}).Hits
		require.Len(t, hits, 1)
		return hits[0]
	}
	hit := observe()
	forbidResolve = true
	_, err := service.ResolveObservedResource(t.Context(), hit.Handle)
	require.Error(t, err)
	require.Equal(t, []ObservedResourceHit{hit}, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, "denied activation does not revoke list permission")
	forbidResolve = false
	roundTrip = true
	_, err = service.ResolveObservedResource(t.Context(), hit.Handle)
	require.Error(t, err, "an accepted revision does not revive a retired claim")
	hit = observe()
	alternate = true
	_, err = service.ResolveObservedResource(t.Context(), hit.Handle)
	require.Error(t, err, "activation must not substitute a different catalog")
}

func TestObservedSearchOverlappingConnectionsBeforeResultCap(t *testing.T) {
	ctrl, _, provider, first := sourceTestFixture(t)
	// These routes share a folded engine facet, but not a host scope.
	peer := admittedReadTarget(t, ctrl, "p1", "CONN-1", first.Target.Type)
	owner := invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, owner)
	provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		records := []resourcev2.Record{
			sourceTestRecord(request.Target, "Cart", "uid-1"),
			sourceTestRecord(request.Target, "cart", "uid-2"),
			sourceTestRecord(request.Target, "CartWorker", "uid-3"),
		}
		return resourcev2.SourcePage{Records: records, Count: resourcev2.Count{Kind: "exact", Value: new("3")}, Coverage: records[0].Coverage, Consistency: resourcev2.ConsistencyBestEffort}, nil
	}
	for _, target := range []ResolvedTarget{first, peer, first} {
		_, err := ctrl.Enumerate(owner.Context(t.Context()), "p1", HostEnumerateRequest{TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 3}})
		require.NoError(t, err)
	}

	global, err := service.SearchObservedResources(t.Context(), "cart", 6, ObservedResourceScope{})
	require.NoError(t, err)
	require.Len(t, global.Hits, 6, "deduplicate repeated pages, not equal names on separate connections")
	require.False(t, global.Limited)
	for _, hit := range global.Hits[:4] {
		require.Equal(t, "exact", hit.Tier, "exact names on either route beat prefixes")
	}
	sameID := ObservedResourceScope{ID: "Cart"}
	exact, err := service.SearchObservedResources(t.Context(), "cart", 2, sameID)
	require.NoError(t, err)
	require.Len(t, exact.Hits, 2)
	require.False(t, exact.Limited)
	require.NotEqual(t, exact.Hits[0].AddressKey, exact.Hits[1].AddressKey)
	require.NotEqual(t, exact.Hits[0].Handle, exact.Hits[1].Handle)
	require.ElementsMatch(t, []string{first.Target.Route.Connection, peer.Target.Route.Connection}, []string{exact.Hits[0].ConnectionID, exact.Hits[1].ConnectionID})

	capped := searchObserved(t, service, "cart", sameID)
	require.True(t, capped.Limited)
	require.Equal(t, exact.Hits[:1], capped.Hits, "global cap must preserve rank")
	for _, hit := range exact.Hits {
		scope := ObservedResourceScope{PluginID: hit.PluginID, ConnectionID: hit.ConnectionID, ResourceKey: hit.ResourceKey, ID: sameID.ID}
		scoped := searchObserved(t, service, "cart", scope)
		require.Equal(t, []ObservedResourceHit{hit}, scoped.Hits)
		require.False(t, scoped.Limited, "a peer route or case-variant ID cannot consume the cap")
	}
	require.Empty(t, provider.opens)
}

func TestObservedSearchStopFencesOnlyOneConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, first := sourceTestFixture(t)
		peer := admittedReadTarget(t, ctrl, "p1", "other", first.Target.Type)
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		input := func(target ResolvedTarget) HostEnumerateRequest {
			return HostEnumerateRequest{TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 1}}
		}
		scope := func(target ResolvedTarget) ObservedResourceScope {
			return ObservedResourceScope{ConnectionID: target.Target.Route.Connection}
		}
		firstRoute := first.Target.Route
		var holdPage bool
		pageEntered, getEntered, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
		provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			record := sourceTestRecord(request.Target, "Cart", "uid-1")
			if holdPage && request.Target.Route == firstRoute {
				close(pageEntered)
				<-release
			}
			return resourcev2.SourcePage{Records: []resourcev2.Record{record}, Count: resourcev2.Count{Kind: "exact", Value: new("1")}, Coverage: record.Coverage, Consistency: resourcev2.ConsistencyBestEffort}, nil
		}
		var gets []resourcev2.GetRequest
		provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
			gets = append(gets, request)
			if request.Route == firstRoute {
				close(getEntered)
				<-release
				return sourceTestRecord(first.Target, "Cart", "uid-1"), nil
			}
			return sourceTestRecord(peer.Target, "Cart", "uid-1"), nil
		}
		provider.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
			return types.Connection{ID: id}, nil
		}
		for _, target := range []ResolvedTarget{first, peer} {
			_, err := ctrl.Enumerate(ctx, "p1", input(target))
			require.NoError(t, err)
		}
		stopped := searchObserved(t, service, "cart", scope(first)).Hits[0]
		survivor := searchObserved(t, service, "cart", scope(peer)).Hits[0]
		holdPage = true
		pageDone, getDone := make(chan error, 1), make(chan error, 1)
		go func() {
			_, err := ctrl.Enumerate(ctx, "p1", input(first))
			pageDone <- err
		}()
		go func() {
			_, err := service.ResolveObservedResource(t.Context(), stopped.Handle)
			getDone <- err
		}()
		<-pageEntered
		<-getEntered
		_, stopErr := ctrl.StopConnection(ctx, "p1", firstRoute.Connection)
		close(release)
		require.NoError(t, stopErr)
		require.Error(t, <-pageDone)
		require.Error(t, <-getDone)

		require.Empty(t, searchObserved(t, service, "cart", scope(first)).Hits)
		global := searchObserved(t, service, "cart", ObservedResourceScope{})
		require.Equal(t, []ObservedResourceHit{survivor}, global.Hits)
		require.False(t, global.Limited)
		_, err := service.ResolveObservedResource(t.Context(), stopped.Handle)
		require.Error(t, err, "same ID on a connected route cannot redeem the retired receipt")
		resolved, err := service.ResolveObservedResource(t.Context(), survivor.Handle)
		require.NoError(t, err)
		peerRecord := sourceTestRecord(peer.Target, survivor.ID, "uid-1")
		require.Equal(t, peer.Target.Route, resolved.Route)
		require.Equal(t, peerRecord.Reference, resolved.Reference)
		require.Len(t, gets, 2)
		require.Equal(t, firstRoute, gets[0].Route)
		require.Equal(t, resolved.Route, gets[1].Route)
		require.Equal(t, resolved.Reference, gets[1].Reference)
		require.Empty(t, provider.opens)
	})
}

func TestObservedSearchNativeStoppedGetRetiresOnlyItsRoute(t *testing.T) {
	ctrl, _, provider, first := sourceTestFixture(t)
	peer := admittedReadTarget(t, ctrl, "p1", "other", first.Target.Type)
	owner := invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, owner)
	observer := invocation.NewScope(invocation.KindWindow)
	otherWindow := NewObservedResourceSearch(ctrl, observer)
	provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		records := []resourcev2.Record{sourceTestRecord(request.Target, "Cart", "uid-1"), sourceTestRecord(request.Target, "CartWorker", "uid-2")}
		return resourcev2.SourcePage{Records: records, Count: resourcev2.Count{Kind: "exact", Value: new("2")}, Coverage: records[0].Coverage, Consistency: resourcev2.ConsistencyBestEffort}, nil
	}
	for _, window := range []*invocation.Scope{owner, observer} {
		for _, target := range []ResolvedTarget{first, peer} {
			_, err := ctrl.Enumerate(window.Context(t.Context()), "p1", HostEnumerateRequest{TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 2}})
			require.NoError(t, err)
		}
	}
	stoppedScope := ObservedResourceScope{ConnectionID: first.Target.Route.Connection}
	stopped := searchObserved(t, service, "cart", stoppedScope)
	require.Len(t, stopped.Hits, 1)
	require.Len(t, searchObserved(t, otherWindow, "cart", stoppedScope).Hits, 1)
	survivor := searchObserved(t, otherWindow, "cart", ObservedResourceScope{ConnectionID: peer.Target.Route.Connection})
	require.Len(t, survivor.Hits, 1)
	var gets int
	provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		gets++
		require.Equal(t, first.Target.Route, request.Route)
		ctrl.RetireSourceOwner(owner.Principal().Owner())
		return resourcev2.Record{}, resourcev2.NewError("CONNECTION_NOT_STARTED", "The connection is stopped.")
	}
	_, err := service.ResolveObservedResource(t.Context(), stopped.Hits[0].Handle)
	require.Error(t, err)
	require.Empty(t, searchObserved(t, otherWindow, "cart", stoppedScope).Hits, "a native stop retires the route after the selecting window closes")
	require.Equal(t, survivor, searchObserved(t, otherWindow, "cart", ObservedResourceScope{}))
	_, err = service.ResolveObservedResource(t.Context(), stopped.Hits[0].Handle)
	require.Error(t, err)
	require.Equal(t, 1, gets, "the stale receipt must not retry Get")
}

func TestObservedSearchSharedCapacityAdmitsLateRouteWithoutThrashing(t *testing.T) {
	ctrl, _, provider, hot := sourceTestFixture(t)
	late := admittedReadTarget(t, ctrl, "p1", "other", hot.Target.Type)
	owner := invocation.NewScope(invocation.KindWindow)
	ctx := owner.Context(t.Context())
	service := NewObservedResourceSearch(ctrl, owner)
	const (
		rowCost  = 16 << 10
		capacity = maxObservedSearchActorCost / rowCost
		pageSize = 64
	)
	resourceID := func(prefix string, i int) string {
		name := prefix + "-" + strconv.Itoa(i)
		return name + strings.Repeat("x", 440-len(name))
	}
	var page resourcev2.SourcePage
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return page, nil
	}
	observe := func(target ResolvedTarget, prefix string, start, end int) {
		t.Helper()
		for start < end {
			records := make([]resourcev2.Record, 0, min(pageSize, end-start))
			for i := start; i < end && i < start+pageSize; i++ {
				record := sourceTestRecord(target.Target, resourceID(prefix, i), "")
				address, err := resourcev2.AddressKey(record.Reference.Address)
				require.NoError(t, err)
				// Charge both connections the same so each can reach its exact share.
				record.Reference.Incarnation = new(strings.Repeat("u", rowCost-observedSearchRowCost-2*len(address)-observedSearchNameCost(record.Reference.Address.ID)))
				records = append(records, record)
			}
			page = resourcev2.SourcePage{Records: records, Count: resourcev2.Count{Kind: "exact", Value: new(strconv.Itoa(len(records)))}, Coverage: records[0].Coverage, Consistency: resourcev2.ConsistencyBestEffort}
			_, err := ctrl.Enumerate(ctx, "p1", HostEnumerateRequest{TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: pageSize}})
			require.NoError(t, err)
			start += len(records)
		}
	}
	find := func(target ResolvedTarget, name string) ObservedResourceSearchResult {
		t.Helper()
		return searchObserved(t, service, name, ObservedResourceScope{ConnectionID: target.Target.Route.Connection, ID: name})
	}
	observe(hot, "hot", 0, capacity)
	oldestID := resourceID("hot", 0)
	oldest := find(hot, oldestID).Hits
	require.Len(t, oldest, 1)
	evictedID := resourceID("hot", 1)
	evictable := find(hot, evictedID).Hits
	require.Len(t, evictable, 1)
	observe(hot, "hot", 0, 1)
	observe(late, "late", 0, 1)
	lateID := resourceID("late", 0)
	lateHit := find(late, lateID)
	require.Len(t, lateHit.Hits, 1, "a hot route must leave a way for a newly observed peer to appear")
	require.False(t, lateHit.Limited)
	require.Equal(t, oldest, find(hot, oldestID).Hits, "reclaim should keep recently seen observations")
	evicted := find(hot, evictedID)
	require.Empty(t, evicted.Hits)
	require.True(t, evicted.Limited, "the donor route must report its omission")
	provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
		t.Error("an evicted receipt must not dispatch Get")
		return resourcev2.Record{}, resourcev2.NewError("NOT_FOUND", "Not found.")
	}
	_, err := service.ResolveObservedResource(t.Context(), evictable[0].Handle)
	require.Error(t, err)

	observe(late, "late", 1, capacity/2)
	lastDonorID := resourceID("hot", capacity/2+1)
	lastDonor := find(hot, lastDonorID)
	require.Len(t, lastDonor.Hits, 1)
	observe(late, "late", capacity/2, capacity/2+1)
	overflow := find(late, resourceID("late", capacity/2))
	require.Empty(t, overflow.Hits, "a route at its share must not displace more peer rows")
	require.True(t, overflow.Limited)
	require.Equal(t, lastDonor, find(hot, lastDonorID))
	require.Equal(t, lateHit.Hits, find(late, lateID).Hits, "reject overflow without churning the receiving route either")
}
