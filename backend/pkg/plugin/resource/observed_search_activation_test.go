package resource

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func observeActivationRecord(t *testing.T, ctrl *controller, provider *scriptedSourceProvider, owner *invocation.Scope, target ResolvedTarget, record resourcev2.Record) {
	t.Helper()
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return resourcev2.SourcePage{Records: []resourcev2.Record{record}, Count: resourcev2.Count{Kind: "exact", Value: new("1")}, Coverage: record.Coverage, Consistency: resourcev2.ConsistencyBestEffort}, nil
	}
	_, err := ctrl.Enumerate(owner.Context(t.Context()), "p1", HostEnumerateRequest{
		TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 1},
	})
	require.NoError(t, err)
}

func TestObservedSearchRejectsUnopenableHits(t *testing.T) {
	for _, tc := range []struct {
		name, incarnation string
		enumerateOnly     bool
	}{
		{name: "enumerate-only", incarnation: "uid-1", enumerateOnly: true},
		{name: "tokenless"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl, _, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
				if tc.enumerateOnly {
					original := p.currentCatalog()
					p.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
						catalog, err := original(ctx, request)
						catalog.Types[0].Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationEnumerate}}
						return catalog, err
					})
				}
			})
			owner := invocation.NewScope(invocation.KindWindow)
			service := NewObservedResourceSearch(ctrl, owner)
			record := sourceTestRecord(target.Target, "Cart", tc.incarnation)
			observeActivationRecord(t, ctrl, provider, owner, target, record)
			hits := searchObserved(t, service, "cart", ObservedResourceScope{}).Hits
			require.Len(t, hits, 1)

			var gets int
			provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
				gets++
				return record, nil
			}
			_, err := service.ResolveObservedResource(t.Context(), hits[0].Handle)
			require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
			require.Zero(t, gets, "activation cannot Get an unverifiable or unadmitted object")
			require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits)
		})
	}
}

func TestObservedSearchNotFoundKeepsOnlyRefreshedClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner := invocation.NewScope(invocation.KindWindow)
		service := NewObservedResourceSearch(ctrl, owner)
		cart := sourceTestRecord(target.Target, "Cart", "uid-1")
		observeActivationRecord(t, ctrl, provider, owner, target, cart)
		hits := searchObserved(t, service, "cart", ObservedResourceScope{}).Hits
		require.Len(t, hits, 1)

		recovered := cart
		provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
			notFound := resourcev2.NewError("NOT_FOUND", "The resource was missing.")
			observeActivationRecord(t, ctrl, provider, owner, target, recovered)
			return resourcev2.Record{}, notFound
		}
		_, err := service.ResolveObservedResource(t.Context(), hits[0].Handle)
		require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
		require.Equal(t, hits, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, "a newer observation keeps the same handle")

		recovered = sourceTestRecord(target.Target, "Worker", "uid-2")
		_, err = service.ResolveObservedResource(t.Context(), hits[0].Handle)
		require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, "refreshing another address cannot protect a stale claim")
	})
}

func TestObservedSearchDelayedStoppedGetKeepsOtherWindowObservations(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	owner := invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, owner)
	observer := invocation.NewScope(invocation.KindWindow)
	otherWindow := NewObservedResourceSearch(ctrl, observer)
	observeActivationRecord(t, ctrl, provider, owner, target, sourceTestRecord(target.Target, "Cart", "uid-1"))
	hits := searchObserved(t, service, "cart", ObservedResourceScope{}).Hits
	require.Len(t, hits, 1)

	provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
		stopped := resourcev2.NewError("CONNECTION_NOT_STARTED", "The connection was stopped.")
		observeActivationRecord(t, ctrl, provider, observer, target, sourceTestRecord(target.Target, "Worker", "uid-2"))
		return resourcev2.Record{}, stopped
	}
	_, err := service.ResolveObservedResource(t.Context(), hits[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	newer := searchObserved(t, otherWindow, "worker", ObservedResourceScope{}).Hits
	require.Len(t, newer, 1, "a stale stop cannot retire a later observation in another window")
}

func TestObservedSearchPreservesCatalogKindLabelThroughActivation(t *testing.T) {
	const kindLabel = "Workload Pod"
	ctrl, _, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
		original := p.currentCatalog()
		p.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := original(ctx, request)
			catalog.Types[0].DisplayName = kindLabel
			return catalog, err
		})
	})
	owner := invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, owner)
	record := sourceTestRecord(target.Target, "Cart", "uid-1")
	observeActivationRecord(t, ctrl, provider, owner, target, record)
	provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
		return record, nil
	}
	hits := searchObserved(t, service, "cart", ObservedResourceScope{}).Hits
	require.Len(t, hits, 1)
	require.Equal(t, kindLabel, hits[0].KindLabel)
	require.Equal(t, target.Target.Type, hits[0].ResourceKey)
	resolved, err := service.ResolveObservedResource(t.Context(), hits[0].Handle)
	require.NoError(t, err)
	require.Equal(t, kindLabel, resolved.KindLabel)
	require.Equal(t, target.Target.Type, resolved.ResourceKey)
}
