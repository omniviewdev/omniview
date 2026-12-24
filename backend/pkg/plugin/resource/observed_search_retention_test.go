package resource

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestObservedSearchOmittedLiveScopeStaysLimited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, wide := sourceTestFixture(t, func(p *scriptedSourceProvider) {
			original := p.currentCatalog()
			p.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				catalog, err := original(ctx, request)
				typ := &catalog.Types[0]
				typ.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
				typ.QueryDimensions = typ.IdentityDimensions
				scope := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
				typ.Capabilities = []resourcev2.Capability{
					{Operation: resourcev2.OperationEnumerate, Scope: scope},
					{Operation: resourcev2.OperationSourceUpdates, Scope: scope, Guarantee: resourcev2.ContinuityBestEffort},
				}
				return catalog, err
			})
		})
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		inNamespace := func(namespace string) ResolvedTarget {
			t.Helper()
			target, err := ctrl.ResolveTarget(ctx, "p1", ResolveTargetRequest{
				Route: wide.Target.Route, Type: wide.Target.Type, Representation: wide.Target.Representation,
				Scope: resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: new([]string{namespace})}},
			})
			require.NoError(t, err)
			return target
		}
		makeRecord := func(namespace, id string) resourcev2.Record {
			record := sourceTestRecord(wide.Target, id, "uid-"+id)
			record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}}
			return record
		}
		for n := range maxObservedSearchScopes {
			namespace := "ns-" + strconv.Itoa(n)
			observeActivationRecord(t, ctrl, provider, owner, inNamespace(namespace), makeRecord(namespace, "Filler"))
		}
		const namespace = "overflow"
		_, stream, closeView := observedEvidenceView(ctx, t, ctrl, provider, inNamespace(namespace))
		defer closeView()
		cart := makeRecord(namespace, "Cart")
		observedEvidenceSnapshot(stream, observedEvidenceMember(cart, ""))
		query := "scope:" + namespace + " cart"
		missing := searchObserved(t, service, query, ObservedResourceScope{})
		require.Empty(t, missing.Hits)
		require.True(t, missing.Limited)

		time.Sleep(observedSearchTTL + time.Second)
		require.Equal(t, missing, searchObserved(t, service, query, ObservedResourceScope{}), "the omitted watch is still following")
		worker := observedEvidenceMember(makeRecord(namespace, "Worker"), "")
		sourceSend(stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{
			Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &worker}},
		}})
		synctest.Wait()
		require.Len(t, searchObserved(t, service, "worker", ObservedResourceScope{}).Hits, 1, "freed scope capacity admits later members")
		require.True(t, searchObserved(t, service, query, ObservedResourceScope{}).Limited, "the later upsert did not account for Cart")
		observedEvidenceRemoves(stream, cart)
		require.False(t, searchObserved(t, service, query, ObservedResourceScope{}).Limited, "the committed deletion accounts for Cart")
	})
}

func TestObservedSearchResumedWatchKeepsFiniteFallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		cart := sourceTestRecord(target.Target, "cart-7", "uid-7")
		view, stream, closeView := observedEvidenceView(ctx, t, ctrl, provider, target)
		defer closeView()
		cartMember := observedEvidenceMember(cart, "Checkout queue")
		observedEvidenceSnapshot(stream, cartMember)
		require.NoError(t, ctrl.closeView(ctx, "p1", view.ViewID))
		keepNoneIdle(ctrl)
		observeActivationRecord(t, ctrl, provider, owner, target, cart)

		time.Sleep(observedSearchTTL / 2)
		_, resumedStream, closeResumed := observedEvidenceView(ctx, t, ctrl, provider, target)
		defer closeResumed()
		observedEvidenceSnapshot(resumedStream, cartMember)
		require.Len(t, searchObserved(t, service, "checkout queue", ObservedResourceScope{}).Hits, 1)
		sourceSend(resumedStream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
		synctest.Wait()

		require.Empty(t, searchObserved(t, service, "checkout queue", ObservedResourceScope{}).Hits, "the alias lost its watch proof")
		fallback := searchObserved(t, service, "cart-7", ObservedResourceScope{}).Hits
		require.Len(t, fallback, 1)
		require.Equal(t, cart.Reference.Address.ID, fallback[0].Name)
		time.Sleep(observedSearchTTL / 2)
		require.Empty(t, searchObserved(t, service, "cart-7", ObservedResourceScope{}).Hits, "resuming the watch did not renew finite retention")
	})
}
