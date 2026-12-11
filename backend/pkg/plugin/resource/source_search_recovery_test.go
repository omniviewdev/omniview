package resource

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
			p.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil }
		})
		owner := invocation.NewScope(invocation.TrustedUI)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		view, err := ctrl.OpenSourceView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
		require.NoError(t, err)
		defer func() { _ = ctrl.CloseSourceView(ctx, "p1", view.ViewID) }()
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

func TestObservedSearchDemotionKeepsRendererButWithdrawsNames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		epoch := bindingTestEpoch(t)
		catalog := searchRecoveryCatalog(t, epoch, "ordinary")
		ctrl, events, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
			p.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil }
		})
		owner := invocation.NewScope(invocation.TrustedUI)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		view, stream, closeView := observedEvidenceView(ctx, t, ctrl, provider, target)
		defer closeView()
		require.NoError(t, ctrl.SyncSourceView(ctx, "p1", view.ViewID))
		ordinary := sourceTestRecord(target.Target, "observed-before", "old")
		observedEvidenceSnapshot(stream, observedEvidenceMember(ordinary, "Ordinary Alias"))
		require.Len(t, searchObserved(t, service, "ordinary alias", ObservedResourceScope{}).Hits, 1)

		catalog = searchRecoveryCatalog(t, epoch, "demoted")
		desc := &catalog.Types[0]
		desc.DefaultRepresentation = "new-default"
		desc.Representations = append(desc.Representations, resourcev2.Representation{ID: desc.DefaultRepresentation, Revision: "r1"})
		_, _, err := ctrl.ObserveCatalog(testInvocationContext(), "p1", target.Target.Route)
		require.NoError(t, err)
		require.Empty(t, searchObserved(t, service, "ordinary alias", ObservedResourceScope{}).Hits)

		private := sourceTestRecord(target.Target, "renderer-only", "private")
		observedEvidenceReplace(stream, ordinary, private, "Private Alias")
		delta := waitSourceView(t, events, view.Topic, func(event HostSourceViewEvent) bool {
			return event.Kind == "changes" && len(event.Upserts) == 1
		})
		require.Equal(t, private.Reference, delta.Upserts[0].Record.Reference)
		require.Empty(t, searchObserved(t, service, "private alias", ObservedResourceScope{}).Hits)

		require.NoError(t, ctrl.RefreshSourceView(ctx, "p1", view.ViewID))
		reopened := sourceNextOpen(t, provider)
		observedEvidenceSnapshot(reopened.stream, observedEvidenceMember(private, "Private Alias"))
		require.Empty(t, searchObserved(t, service, "private alias", ObservedResourceScope{}).Hits)
		require.Empty(t, searchObserved(t, service, "", ObservedResourceScope{ID: private.Reference.Address.ID}).Hits)
	})
}

func TestObservedSearchCatalogChangeCannotRenewRetiredWatchAuthority(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		epoch := bindingTestEpoch(t)
		catalog := searchRecoveryCatalog(t, epoch, "before")
		ctrl, _, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
			p.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil }
		})
		owner := invocation.NewScope(invocation.TrustedUI)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		view, err := ctrl.OpenSourceView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
		require.NoError(t, err)
		defer func() { _ = ctrl.CloseSourceView(ctx, "p1", view.ViewID) }()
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
			p.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil }
		})
		var revoked bool
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
			if revoked && operation == observedWatchOperation {
				return errors.New("revoked")
			}
			return nil
		}))
		owner := invocation.NewScope(invocation.TrustedUI)
		ctx := owner.Context(t.Context())
		view, err := ctrl.OpenSourceView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
		require.NoError(t, err)
		defer func() { _ = ctrl.CloseSourceView(ctx, "p1", view.ViewID) }()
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
