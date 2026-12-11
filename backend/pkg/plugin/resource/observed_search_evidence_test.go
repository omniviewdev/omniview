package resource

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/registry"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func observedEvidencePage(records ...resourcev2.Record) resourcev2.SourcePage {
	return resourcev2.SourcePage{
		Records: records, Count: resourcev2.Count{Kind: sourceCountUnknown},
		Coverage: resourcev2.Coverage{Kind: "complete"}, Consistency: resourcev2.ConsistencyBestEffort,
	}
}

func observedEvidenceRead(ctrl *controller, provider *mockProvider, native bool, read func(resourcev2.ReadTarget) (resourcev2.SourcePage, error)) func(context.Context, ResolvedTarget) (HostSourcePage, error) {
	if native {
		provider.NativeQueryFunc = func(_ context.Context, req resourcev2.NativeQueryRequest) (resourcev2.SourcePage, error) {
			return read(req.Target)
		}
		return func(ctx context.Context, target ResolvedTarget) (HostSourcePage, error) {
			return ctrl.NativeQuery(ctx, "p1", HostNativeQueryRequest{
				TargetID: target.TargetID, Request: resourcev2.NativeQueryRequest{Target: target.Target, Language: "native", Query: resourcev2.Value{Kind: "null"}},
			})
		}
	}
	provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return read(req.Target)
	}
	return func(ctx context.Context, target ResolvedTarget) (HostSourcePage, error) {
		return ctrl.Enumerate(ctx, "p1", HostEnumerateRequest{TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target}})
	}
}

func observedEvidenceView(ctx context.Context, t *testing.T, ctrl *controller, provider *scriptedSourceProvider, target ResolvedTarget) (HostSourceViewOpened, *scriptedSourceStream, func()) {
	t.Helper()
	view, err := ctrl.OpenSourceView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	require.NoError(t, err)
	return view, sourceNextOpen(t, provider).stream, func() { _ = ctrl.CloseSourceView(ctx, "p1", view.ViewID) }
}

func observedEvidenceMember(record resourcev2.Record, name string) resourcev2.SourceObservation {
	out := resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)}
	if name != "" {
		out.DisplayName = &name
	}
	return out
}

func observedEvidenceSnapshot(stream *scriptedSourceStream, members ...resourcev2.SourceObservation) {
	if len(members) != 0 {
		sourceSend(stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: members}})
	}
	sourceSend(stream, sourceBoundary(resourcev2.EnumerationExhausted))
	synctest.Wait()
}

func observedEvidenceRemoves(stream *scriptedSourceStream, records ...resourcev2.Record) {
	changes := make([]resourcev2.SourceChange, len(records))
	for i := range records {
		changes[i] = resourcev2.SourceChange{Kind: resourcev2.SourceChangeRemove, Reference: &records[i].Reference}
	}
	sourceSend(stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: changes}})
	synctest.Wait()
}

func TestObservedSearchFiniteReadsExcludeAlternateRepresentation(t *testing.T) {
	for _, op := range []struct {
		name   string
		native bool
	}{{name: "Enumerate"}, {name: "NativeQuery", native: true}} {
		t.Run(op.name, func(t *testing.T) {
			ctrl, _, provider, normal := sourceTestFixture(t)
			alternate := normal
			alternate.Target.Representation = "private-projection"
			baseCatalog := provider.CatalogFunc
			var catalogDenied bool
			provider.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				if catalogDenied {
					return resourcev2.Catalog{}, resourcev2.NewError("FORBIDDEN", "Catalog denied.")
				}
				catalog, err := baseCatalog(ctx, req)
				catalog.Revision = "with-alternate"
				desc := &catalog.Types[0]
				desc.DefaultRepresentation = normal.Target.Representation
				desc.Representations = append(desc.Representations, resourcev2.Representation{ID: alternate.Target.Representation, Revision: "r1"})
				return catalog, err
			}
			ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
				if target.Scope[invocationAuthority] != "" && target.Scope[representationScope] == "" {
					return resourcev2.NewError("FORBIDDEN", "Representation grant required.")
				}
				return nil
			}))
			owner := invocation.NewScope(invocation.TrustedUI)
			ctx := owner.Context(t.Context())
			service := NewObservedResourceSearch(ctrl, owner)
			read := observedEvidenceRead(ctrl, provider.mockProvider, op.native, func(target resourcev2.ReadTarget) (resourcev2.SourcePage, error) {
				id := "ordinary-page"
				if target.Representation == alternate.Target.Representation {
					id = "private-page"
				}
				record := sourceTestRecord(target, id, "page-instance")
				record.Representation.ID = target.Representation
				return observedEvidencePage(record), nil
			})
			provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
				ref := req.Reference
				row := canonicalTestRecord(ref.Address.Provider, ref.Address.Authority, ref.Address.Type, ref.Address.ID)
				row.Reference, row.Representation.ID = ref, req.Representation
				return row, nil
			}

			_, err := read(ctx, normal)
			require.NoError(t, err)
			hits := searchObserved(t, service, "ordinary-page", ObservedResourceScope{}).Hits
			require.Len(t, hits, 1)
			selected, err := service.ResolveObservedResource(t.Context(), hits[0].Handle)
			require.NoError(t, err)
			require.Equal(t, "ordinary-page", selected.Reference.Address.ID)

			page, err := read(ctx, alternate)
			require.NoError(t, err)
			require.Len(t, page.Records, 1)
			require.Equal(t, "private-page", page.Records[0].Record.Reference.Address.ID)
			ref := page.Records[0].Record.Reference
			ref.Address.ID = "private-get"
			row, err := ctrl.Get(ctx, "p1", HostGetRequest{TargetID: alternate.TargetID, Request: resourcev2.GetRequest{
				Route: alternate.Target.Route, Reference: ref, Representation: alternate.Target.Representation,
			}})
			require.NoError(t, err)
			require.Equal(t, "private-get", row.Record.Reference.Address.ID)
			require.Empty(t, searchObserved(t, service, "private-page", ObservedResourceScope{ID: "private-page"}).Hits)
			require.Empty(t, searchObserved(t, service, "private-get", ObservedResourceScope{ID: "private-get"}).Hits)

			catalogDenied = true
			_, err = read(ctx, alternate)
			require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
			require.Len(t, searchObserved(t, service, "ordinary-page", ObservedResourceScope{}).Hits, 1)
		})
	}
}

func TestObservedSearchDelayedPageCannotRepublishDeletion(t *testing.T) {
	for _, native := range []bool{false, true} {
		t.Run(strconv.FormatBool(native), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _, provider, target := sourceTestFixture(t)
				owner := invocation.NewScope(invocation.TrustedUI)
				ctx := owner.Context(t.Context())
				service := NewObservedResourceSearch(ctrl, owner)
				_, stream, closeView := observedEvidenceView(ctx, t, ctrl, provider, target)
				defer closeView()
				observedEvidenceSnapshot(stream)

				cart := sourceTestRecord(target.Target, "Cart", "removed")
				peer := sourceTestRecord(target.Target, "Worker", "current")
				entered, release := make(chan struct{}), make(chan struct{})
				var calls atomic.Int32
				read := observedEvidenceRead(ctrl, provider.mockProvider, native, func(resourcev2.ReadTarget) (resourcev2.SourcePage, error) {
					if calls.Add(1) == 1 {
						close(entered)
						<-release
					}
					return observedEvidencePage(cart, peer), nil
				})
				done := make(chan error, 1)
				go func() {
					_, err := read(ctx, target)
					done <- err
				}()
				<-entered
				observedEvidenceRemoves(stream, cart, sourceTestRecord(target.Target, "Cart", "unrelated"), sourceTestRecord(target.Target, "Worker", "unrelated"))
				close(release)
				require.NoError(t, <-done)
				require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{ID: "Cart"}).Hits)
				require.Len(t, searchObserved(t, service, "worker", ObservedResourceScope{ID: "Worker"}).Hits, 1, "another incarnation is not deletion proof")

				_, err := read(ctx, target)
				require.NoError(t, err)
				require.Len(t, searchObserved(t, service, "cart", ObservedResourceScope{ID: "Cart"}).Hits, 1, "a read dispatched after the removals can observe Cart again")
			})
		})
	}
}

func TestObservedSearchDelayedFiniteStopPreservesNewerEvidence(t *testing.T) {
	for _, fromWatch := range []bool{false, true} {
		t.Run(strconv.FormatBool(fromWatch), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _, provider, target := sourceTestFixture(t)
				first := invocation.NewScope(invocation.TrustedUI).Context(t.Context())
				owner := invocation.NewScope(invocation.TrustedUI)
				ctx := owner.Context(t.Context())
				service := NewObservedResourceSearch(ctrl, owner)
				fresh := sourceTestRecord(target.Target, "Recovered", "current")
				stopped := resourcev2.NewError(scopeCodeConnectionNotStarted, "Provider reported a stop.")
				entered, release := make(chan struct{}), make(chan struct{})
				var calls atomic.Int32
				read := observedEvidenceRead(ctrl, provider.mockProvider, fromWatch, func(resourcev2.ReadTarget) (resourcev2.SourcePage, error) {
					if calls.Add(1) == 1 {
						close(entered)
						<-release
						return resourcev2.SourcePage{}, stopped
					}
					return observedEvidencePage(fresh), nil
				})
				done := make(chan error, 1)
				go func() {
					_, err := read(first, target)
					done <- err
				}()
				<-entered
				if fromWatch {
					_, stream, closeView := observedEvidenceView(ctx, t, ctrl, provider, target)
					defer closeView()
					observedEvidenceSnapshot(stream, observedEvidenceMember(fresh, ""))
				} else {
					_, err := read(ctx, target)
					require.NoError(t, err)
				}
				close(release)
				require.Equal(t, scopeCodeConnectionNotStarted, resourcev2.ErrorCode(<-done))
				require.Len(t, searchObserved(t, service, "recovered", ObservedResourceScope{}).Hits, 1)

				stop := observedEvidenceRead(ctrl, provider.mockProvider, fromWatch, func(resourcev2.ReadTarget) (resourcev2.SourcePage, error) {
					return resourcev2.SourcePage{}, stopped
				})
				_, err := stop(first, target)
				require.Equal(t, scopeCodeConnectionNotStarted, resourcev2.ErrorCode(err))
				require.Empty(t, searchObserved(t, service, "recovered", ObservedResourceScope{}).Hits, "a current native stop still retires all windows' evidence")
			})
		})
	}
}

func TestObservedSearchFinitePageCannotReplaceLiveIncarnation(t *testing.T) {
	for _, incarnation := range []string{"previous", strings.Repeat("p", maxObservedSearchKeyBytes+1)} {
		t.Run(strconv.Itoa(len(incarnation)), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _, provider, target := sourceTestFixture(t)
				owner := invocation.NewScope(invocation.TrustedUI)
				ctx := owner.Context(t.Context())
				service := NewObservedResourceSearch(ctrl, owner)
				previous := sourceTestRecord(target.Target, "cart-7", incarnation)
				current := sourceTestRecord(target.Target, "cart-7", "new-incarnation")
				peer := sourceTestRecord(target.Target, "Worker", "another-resource")
				entered, release := make(chan struct{}), make(chan struct{})
				read := observedEvidenceRead(ctrl, provider.mockProvider, false, func(resourcev2.ReadTarget) (resourcev2.SourcePage, error) {
					close(entered)
					<-release
					return observedEvidencePage(previous, peer), nil
				})
				done := make(chan error, 1)
				go func() {
					_, err := read(ctx, target)
					done <- err
				}()
				<-entered
				_, stream, closeView := observedEvidenceView(ctx, t, ctrl, provider, target)
				defer closeView()
				observedEvidenceSnapshot(stream, observedEvidenceMember(current, "Checkout queue"))
				live := searchObserved(t, service, "checkout queue", ObservedResourceScope{ID: "cart-7"})
				close(release)
				require.NoError(t, <-done)
				require.Len(t, live.Hits, 1)
				require.Equal(t, live, searchObserved(t, service, "checkout queue", ObservedResourceScope{ID: "cart-7"}))
				require.Len(t, searchObserved(t, service, "worker", ObservedResourceScope{ID: "Worker"}).Hits, 1)
			})
		})
	}
}

func TestObservedSearchFiniteProofOutlivesRetiringAlias(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner := invocation.NewScope(invocation.TrustedUI)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		cart := sourceTestRecord(target.Target, "cart-7", "same-object")
		view, stream, closeView := observedEvidenceView(ctx, t, ctrl, provider, target)
		defer closeView()
		observedEvidenceSnapshot(stream, observedEvidenceMember(cart, "Checkout queue"))
		alias := searchObserved(t, service, "checkout queue", ObservedResourceScope{})
		require.Len(t, alias.Hits, 1)
		require.NoError(t, ctrl.CloseSourceView(ctx, "p1", view.ViewID))
		time.Sleep(observedSearchTTL - time.Second)

		read := observedEvidenceRead(ctrl, provider.mockProvider, false, func(resourcev2.ReadTarget) (resourcev2.SourcePage, error) {
			return observedEvidencePage(cart), nil
		})
		_, err := read(ctx, target)
		require.NoError(t, err)
		require.Equal(t, alias, searchObserved(t, service, "checkout queue", ObservedResourceScope{}))
		time.Sleep(time.Second)
		require.Empty(t, searchObserved(t, service, "checkout queue", ObservedResourceScope{}).Hits)
		canonical := searchObserved(t, service, "cart-7", ObservedResourceScope{})
		require.Len(t, canonical.Hits, 1)
		require.Equal(t, "cart-7", canonical.Hits[0].Name)
		require.NotEqual(t, alias.Hits[0].Handle, canonical.Hits[0].Handle)

		time.Sleep(observedSearchTTL - time.Second)
		require.Empty(t, searchObserved(t, service, "cart-7", ObservedResourceScope{}).Hits, "the finite proof expires from its own observation time")
	})
}

func TestObservedSearchRetainedHitRemovedWithoutListView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner := invocation.NewScope(invocation.TrustedUI)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		view, stream, closeView := observedEvidenceView(ctx, t, ctrl, provider, target)
		defer closeView()
		admitted, err := ctrl.admit(ctx, "resource.GetRelated", readTarget("p1", target.Target))
		require.NoError(t, err)
		graph, err := ctrl.sources.acquire(admitted, "p1", target.Target, "ifSupported")
		require.NoError(t, err)
		defer ctrl.sources.releaseInterest(graph)
		cart := sourceTestRecord(target.Target, "Cart", "same-object")
		observedEvidenceSnapshot(stream, observedEvidenceMember(cart, ""))
		require.NoError(t, ctrl.CloseSourceView(ctx, "p1", view.ViewID))
		observedEvidenceRemoves(stream, sourceTestRecord(target.Target, "Cart", "unrelated"))
		require.Len(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, 1)

		upsert := observedEvidenceMember(sourceTestRecord(target.Target, "Worker", "not-observed"), "")
		sourceSend(stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
			{Kind: resourcev2.SourceChangeRemove, Reference: &cart.Reference},
			{Kind: resourcev2.SourceChangeUpsert, Observation: &upsert},
		}}})
		synctest.Wait()
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits)
		require.Empty(t, searchObserved(t, service, "worker", ObservedResourceScope{}).Hits, "a graph-only read must not publish new hits")
	})
}

type observedEvidenceDenialProvider struct {
	*mockProvider
	sourceFailureOpener
}

func (observedEvidenceDenialProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeatureConnections, resourcev2.FeatureSourceSessions}}, nil
}

func TestObservedSearchOpenDenialBeforeViewAttaches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		owner := invocation.NewScope(invocation.TrustedUI)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		opened := make(chan struct{})
		provider := &observedEvidenceDenialProvider{
			mockProvider: &mockProvider{CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				return canonicalTestCatalog("p1", "native::Pod"), nil
			}},
			sourceFailureOpener: func(context.Context, resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
				close(opened)
				return nil, resourcev2.NewError("FORBIDDEN", "Source access was denied.")
			},
		}
		read := observedEvidenceRead(ctrl, provider.mockProvider, false, func(target resourcev2.ReadTarget) (resourcev2.SourcePage, error) {
			return observedEvidencePage(sourceTestRecord(target, "Cart", "same-object")), nil
		})
		registerMockPlugin(ctrl, "p1", provider)
		target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
		_, err := read(ctx, target)
		require.NoError(t, err)
		require.Len(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, 1)

		admitted, err := ctrl.admit(ctx, observedWatchOperation, readTarget("p1", target.Target))
		require.NoError(t, err)
		// Start the same source acquisition that precedes list view attachment.
		interest, err := ctrl.sources.acquire(admitted, "p1", target.Target, "none")
		require.NoError(t, err)
		defer ctrl.sources.releaseInterest(interest)
		<-opened
		synctest.Wait()
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits)
	})
}

func TestObservedSearchReclaimedLiveCoveragePersists(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, donor := sourceTestFixture(t)
		peer := admittedReadTarget(t, ctrl, "p1", "peer", donor.Target.Type)
		owner := invocation.NewScope(invocation.TrustedUI)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		_, stream, closeView := observedEvidenceView(ctx, t, ctrl, provider, donor)
		defer closeView()
		const (
			rowCost = 16 << 10
			idBytes = 440
		)
		makeRow := func(target resourcev2.ReadTarget, n int) resourcev2.Record {
			prefix := "pod-" + strconv.Itoa(n) + "-"
			record := sourceTestRecord(target, prefix+strings.Repeat("x", idBytes-len(prefix)), "")
			address, err := registry.CanonicalAddressKey(record.Reference.Address)
			require.NoError(t, err)
			record.Reference.Incarnation = new(strings.Repeat("u", rowCost-observedSearchRowCost-2*len(address)-observedSearchNameCost(record.Reference.Address.ID)))
			return record
		}
		victim := makeRow(donor.Target, 0)
		observedEvidenceSnapshot(stream, observedEvidenceMember(victim, ""))
		for start := 1; start < maxObservedSearchActorCost/rowCost; start += defaultSourceMaxBatchItems {
			changes := make([]resourcev2.SourceChange, min(defaultSourceMaxBatchItems, maxObservedSearchActorCost/rowCost-start))
			for n := range changes {
				member := observedEvidenceMember(makeRow(donor.Target, start+n), "")
				changes[n] = resourcev2.SourceChange{Kind: resourcev2.SourceChangeUpsert, Observation: &member}
			}
			sourceSend(stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: changes}})
		}
		synctest.Wait()
		id := victim.Reference.Address.ID
		scope := ObservedResourceScope{ConnectionID: donor.Target.Route.Connection, ID: id}
		require.Len(t, searchObserved(t, service, id, scope).Hits, 1)

		read := observedEvidenceRead(ctrl, provider.mockProvider, false, func(target resourcev2.ReadTarget) (resourcev2.SourcePage, error) {
			return observedEvidencePage(makeRow(target, 0)), nil
		})
		_, err := read(ctx, peer)
		require.NoError(t, err)
		missing := searchObserved(t, service, id, scope)
		require.Empty(t, missing.Hits)
		require.True(t, missing.Limited)
		time.Sleep(observedSearchTTL + time.Second)
		require.Equal(t, missing, searchObserved(t, service, id, scope), "a quiet synchronized watch still has an omitted member")

		observedEvidenceRemoves(stream, victim)
		removed := searchObserved(t, service, id, scope)
		require.Empty(t, removed.Hits)
		require.False(t, removed.Limited, "the committed deletion accounts for the missing member")
	})
}

func TestObservedSearchRetirementFencesInflightPages(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		native     bool
	}{
		{name: "enumerate-stop", code: scopeCodeConnectionNotStarted},
		{name: "query-stop", code: scopeCodeConnectionNotStarted, native: true},
		{name: "enumerate-denial", code: "FORBIDDEN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _, provider, target := sourceTestFixture(t)
				owner := invocation.NewScope(invocation.TrustedUI)
				ctx := owner.Context(t.Context())
				service := NewObservedResourceSearch(ctrl, owner)
				cart := sourceTestRecord(target.Target, "Cart", "same-object")
				recovered := sourceTestRecord(target.Target, "Recovered", "current-object")
				entered, release := make(chan struct{}), make(chan struct{})
				var calls atomic.Int32
				read := observedEvidenceRead(ctrl, provider.mockProvider, tc.native, func(resourcev2.ReadTarget) (resourcev2.SourcePage, error) {
					switch calls.Add(1) {
					case 1:
						close(entered)
						<-release
						return observedEvidencePage(cart), nil
					case 2:
						return resourcev2.SourcePage{}, resourcev2.NewError(tc.code, "Native read retired.")
					}
					return observedEvidencePage(recovered), nil
				})
				done := make(chan error, 1)
				go func() {
					_, err := read(ctx, target)
					done <- err
				}()
				<-entered
				_, retireErr := read(ctx, target)
				_, recoveryErr := read(ctx, target)
				close(release)
				require.Equal(t, tc.code, resourcev2.ErrorCode(retireErr))
				require.NoError(t, <-done, "the first caller still receives its provider page")
				require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{ID: "Cart"}).Hits)
				require.NoError(t, recoveryErr)
				require.Len(t, searchObserved(t, service, "recovered", ObservedResourceScope{ID: "Recovered"}).Hits, 1, "a read dispatched after retirement can publish while the older read is still in flight")
			})
		})
	}
}

func observedEvidenceScopedCatalog(p *scriptedSourceProvider) {
	read := p.CatalogFunc
	p.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := read(ctx, req)
		typ := &catalog.Types[0]
		typ.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
		typ.QueryDimensions = typ.IdentityDimensions
		wide := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
		typ.Capabilities = []resourcev2.Capability{
			{Operation: resourcev2.OperationGet, Scope: wide},
			{Operation: resourcev2.OperationEnumerate, Scope: wide},
			{Operation: resourcev2.OperationNativeQuery, Scope: wide},
		}
		return catalog, err
	}
}

func observedEvidenceNamespace(ctx context.Context, t *testing.T, ctrl *controller, base ResolvedTarget, namespace string) ResolvedTarget {
	t.Helper()
	target, err := ctrl.ResolveTarget(ctx, "p1", ResolveTargetRequest{
		Route: base.Target.Route, Type: base.Target.Type, Representation: base.Target.Representation,
		Scope: resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: new([]string{namespace})}},
	})
	require.NoError(t, err)
	return target
}

func TestObservedSearchDelayedDenialUsesExactOwnerScope(t *testing.T) {
	for _, mode := range []string{"same-scope", "other-query", "other-window"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _, provider, base := sourceTestFixture(t, observedEvidenceScopedCatalog)
				owner := invocation.NewScope(invocation.TrustedUI)
				ctx := owner.Context(t.Context())
				service := NewObservedResourceSearch(ctrl, owner)
				target := observedEvidenceNamespace(ctx, t, ctrl, base, "dev")
				nextOwner, nextTarget := owner, target
				switch mode {
				case "other-query":
					nextTarget = observedEvidenceNamespace(ctx, t, ctrl, base, "stage")
				case "other-window":
					nextOwner = invocation.NewScope(invocation.TrustedUI)
				}
				next := NewObservedResourceSearch(ctrl, nextOwner)
				entered, release := make(chan struct{}), make(chan struct{})
				denied := resourcev2.NewError("FORBIDDEN", "Native query denied.")
				var calls atomic.Int32
				read := observedEvidenceRead(ctrl, provider.mockProvider, true, func(target resourcev2.ReadTarget) (resourcev2.SourcePage, error) {
					name := "Recovered"
					switch calls.Add(1) {
					case 1:
						name = "Original"
					case 2:
						close(entered)
						<-release
						return resourcev2.SourcePage{}, denied
					case 3:
						// A later success under this call's admitted query scope.
					default:
						return resourcev2.SourcePage{}, denied
					}
					record := sourceTestRecord(target, name, "same-object")
					record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: (*target.Scope[0].Values)[0]}}
					return observedEvidencePage(record), nil
				})
				_, err := read(ctx, target)
				require.NoError(t, err)
				original := ObservedResourceScope{ID: "Original"}
				recovered := ObservedResourceScope{ID: "Recovered"}
				require.Len(t, searchObserved(t, service, "original", original).Hits, 1)
				done := make(chan error, 1)
				go func() {
					_, delayedErr := read(ctx, target)
					done <- delayedErr
				}()
				<-entered
				_, nextErr := read(nextOwner.Context(t.Context()), nextTarget)
				close(release)
				require.NoError(t, nextErr)
				require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(<-done))
				require.Len(t, searchObserved(t, next, "recovered", recovered).Hits, 1)
				if mode != "same-scope" {
					require.Empty(t, searchObserved(t, service, "original", original).Hits, "unrelated success cannot mask a current denial")
				}

				_, err = read(ctx, target)
				require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
				if mode == "same-scope" {
					require.Empty(t, searchObserved(t, service, "recovered", recovered).Hits, "a current denial retires the recovered scope")
				} else {
					require.Len(t, searchObserved(t, next, "recovered", recovered).Hits, 1, "a denial does not retire independent observations")
				}
			})
		})
	}
}

func observedEvidenceReplace(stream *scriptedSourceStream, previous, current resourcev2.Record, displayName string) {
	member := observedEvidenceMember(current, displayName)
	sourceSend(stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
		{Kind: resourcev2.SourceChangeRemove, Reference: &previous.Reference},
		{Kind: resourcev2.SourceChangeUpsert, Observation: &member},
	}}})
	synctest.Wait()
}

func TestObservedSearchJournalsDeletionInReplacementFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner := invocation.NewScope(invocation.TrustedUI)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		_, stream, closeView := observedEvidenceView(ctx, t, ctrl, provider, target)
		defer closeView()
		old := sourceTestRecord(target.Target, "Cart", "old")
		current := sourceTestRecord(target.Target, "Cart", "replacement")
		observedEvidenceSnapshot(stream, observedEvidenceMember(old, ""))
		entered, release := make(chan struct{}), make(chan struct{})
		var calls atomic.Int32
		read := observedEvidenceRead(ctrl, provider.mockProvider, false, func(resourcev2.ReadTarget) (resourcev2.SourcePage, error) {
			if calls.Add(1) == 1 {
				close(entered)
				<-release
				return observedEvidencePage(old), nil
			}
			return observedEvidencePage(sourceTestRecord(target.Target, "Cart", "fresh")), nil
		})
		done := make(chan error, 1)
		go func() {
			_, err := read(ctx, target)
			done <- err
		}()
		<-entered
		observedEvidenceReplace(stream, old, current, "Recreated queue")
		replacement := searchObserved(t, service, "recreated queue", ObservedResourceScope{})
		observedEvidenceRemoves(stream, current)
		close(release)
		require.Len(t, replacement.Hits, 1, "the final replacement in the frame is published")
		require.NoError(t, <-done)
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, "neither deletion lets the old page republish the address")

		_, err := read(ctx, target)
		require.NoError(t, err)
		require.Len(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, 1)
	})
}

func TestObservedSearchRemovesReplacementWithoutPublishingFromGraph(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner := invocation.NewScope(invocation.TrustedUI)
		ctx := owner.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, owner)
		view, stream, closeView := observedEvidenceView(ctx, t, ctrl, provider, target)
		defer closeView()
		admitted, err := ctrl.admit(ctx, "resource.GetRelated", readTarget("p1", target.Target))
		require.NoError(t, err)
		graph, err := ctrl.sources.acquire(admitted, "p1", target.Target, "ifSupported")
		require.NoError(t, err)
		defer ctrl.sources.releaseInterest(graph)
		old := sourceTestRecord(target.Target, "Cart", "old")
		observedEvidenceSnapshot(stream, observedEvidenceMember(old, ""))
		require.NoError(t, ctrl.CloseSourceView(ctx, "p1", view.ViewID))
		require.Len(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits, 1)

		current := sourceTestRecord(target.Target, "Cart", "replacement")
		observedEvidenceReplace(stream, old, current, "Recreated queue")
		hits, err := service.SearchObservedResources(t.Context(), "", 2, ObservedResourceScope{ID: "Cart"})
		require.NoError(t, err)
		require.Empty(t, hits.Hits, "a graph-only stream must remove A without adding B")
	})
}
