package resource

import (
	"context"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func configureColdObservedSearch(t *testing.T, ctrl *controller) {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "estate-search-*")
	require.NoError(t, err)
	require.NoError(t, ctrl.ConfigureEstateSearch(file, EstateSearchOptions{}))
	t.Cleanup(func() { require.NoError(t, ctrl.CloseEstateSearch()) })
}

func observeDiskRecords(t *testing.T, ctrl *controller, provider *scriptedSourceProvider, owner *invocation.Scope, target ResolvedTarget, epoch uint64, records ...resourcev2.Record) {
	t.Helper()
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return observedEvidencePage(records...), nil
	}
	_, catalog, err := ctrl.routeCatalog(owner.Context(t.Context()), "p1", target.Target.Route)
	require.NoError(t, err)
	index := slices.IndexFunc(catalog.Types, func(typ resourcev2.ResourceType) bool { return typ.Type == target.Target.Type })
	require.GreaterOrEqual(t, index, 0, "inventory seeding needs the advertised identity shape")
	shape := inventorySearchShape{identities: catalog.Types[index].IdentityDimensions}
	run, err := tryInventoryProofStart(t, ctrl, owner, target, epoch, shape)
	require.NoError(t, err)
	defer run.Close()
	_, admission := inventoryProofRead(t, run, ctrl, owner, target, nil)
	require.EqualValues(t, len(records), admission.Admitted)
}

func TestObservedDiskSearchDivergentGrantsAndDeliveryRevocation(t *testing.T) {
	ctrl, _, provider, base := sourceTestFixture(t, observedEvidenceScopedCatalog)
	configureColdObservedSearch(t, ctrl)
	blue, green := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	blueTarget := observedEvidenceNamespace(blue.Context(t.Context()), t, ctrl, base, "blue")
	greenTarget := observedEvidenceNamespace(green.Context(t.Context()), t, ctrl, base, "green")
	grants := map[invocation.Principal]string{
		blue.Principal():  encodeInvocationQueryScope(blueTarget.Target.Scope),
		green.Principal(): encodeInvocationQueryScope(greenTarget.Target.Scope),
	}
	var revokeDuringDelivery bool
	var blueAdmissions int
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(principal invocation.Principal, op string, target invocation.Target) error {
		queryScope := target.Scope["query-scope"]
		if op == "resource.Enumerate" && queryScope != grants[principal] {
			return resourcev2.NewError("FORBIDDEN", "Acquisition grant is for another partition.")
		}
		if revokeDuringDelivery && principal == blue.Principal() && op == observedSearchOperation && queryScope != "" {
			blueAdmissions++
			if blueAdmissions == 2 {
				return resourcev2.NewError("FORBIDDEN", "Partition grant retired before delivery.")
			}
		}
		return nil
	}))
	blueRow := sourceTestRecord(blueTarget.Target, "cart", "blue-instance")
	blueRow.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "blue"}}
	greenRow := sourceTestRecord(greenTarget.Target, "cart", "green-instance")
	greenRow.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "green"}}
	observeDiskRecords(t, ctrl, provider, blue, blueTarget, 1, blueRow)
	observeDiskRecords(t, ctrl, provider, green, greenTarget, 1, greenRow)

	var reads, gets int
	catalog := provider.currentCatalog()
	provider.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		reads++
		return catalog(ctx, req)
	})
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		reads++
		return resourcev2.SourcePage{}, resourcev2.NewError("UNAVAILABLE", "Unexpected inventory search read.")
	}
	provider.GetFunc = func(ctx context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		gets++
		caller, _ := invocation.FromContext(ctx)
		require.Equal(t, blue.Principal(), caller.Principal())
		require.Equal(t, blueTarget.Target.Route, req.Route)
		require.Equal(t, blueTarget.Target.Representation, req.Representation)
		require.Equal(t, blueRow.Reference, req.Reference)
		return blueRow, nil
	}
	blueSearch, greenSearch := NewObservedResourceSearch(ctrl, blue), NewObservedResourceSearch(ctrl, green)
	exact := ObservedResourceScope{ID: "cart"}
	b := searchObserved(t, blueSearch, "", exact)
	g := searchObserved(t, greenSearch, "", exact)
	require.Len(t, b.Hits, 1)
	require.Len(t, g.Hits, 1)
	require.Equal(t, "blue", b.Hits[0].ScopeValue)
	require.Equal(t, "green", g.Hits[0].ScopeValue)
	require.NotEqual(t, b.Hits[0].AddressKey, g.Hits[0].AddressKey)
	require.Empty(t, searchObserved(t, blueSearch, "namespace:green cart", ObservedResourceScope{}).Hits)
	require.Empty(t, searchObserved(t, blueSearch, "cart", ObservedResourceScope{ID: "Cart"}).Hits)
	_, err := greenSearch.ResolveObservedResource(t.Context(), b.Hits[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	_, err = blueSearch.ResolveObservedResource(t.Context(), g.Hits[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	require.Zero(t, reads, "keystrokes and foreign receipts must not dispatch native reads")
	require.Zero(t, gets)
	resolution, err := blueSearch.ResolveObservedResource(t.Context(), b.Hits[0].Handle)
	require.NoError(t, err)
	require.Equal(t, blueRow.Reference, resolution.Reference)
	require.Equal(t, 1, gets)

	revokeDuringDelivery = true
	revoked := searchObserved(t, blueSearch, "cart", exact)
	require.Empty(t, revoked.Hits, "initial authorization is not a delivery grant")
	require.True(t, revoked.Incomplete)
	require.True(t, revoked.Limited)
	revokeDuringDelivery = false
	require.Empty(t, searchObserved(t, blueSearch, "cart", exact).Hits, "restoring policy cannot revive the retired partition")
	_, err = blueSearch.ResolveObservedResource(t.Context(), b.Hits[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	require.Equal(t, 1, gets)
	require.Equal(t, g, searchObserved(t, greenSearch, "", exact), "revocation must not retire another window's grant")

	observeDiskRecords(t, ctrl, provider, blue, blueTarget, 1, blueRow)
	fresh := searchObserved(t, blueSearch, "cart", exact)
	require.Len(t, fresh.Hits, 1)
	require.NotEqual(t, b.Hits[0].Handle, fresh.Hits[0].Handle)
	var acquisitionRevoked bool
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, op string, _ invocation.Target) error {
		if op == "resource.Get" {
			acquisitionRevoked = true
		}
		if acquisitionRevoked && op == inventoryAttachOperation {
			return resourcev2.NewError("FORBIDDEN", "Acquisition grant revoked during exact Get admission.")
		}
		return nil
	}))
	_, err = blueSearch.ResolveObservedResource(t.Context(), fresh.Hits[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	require.Equal(t, 1, gets, "exact dispatch must recheck the acquisition grant")
	acquisitionRevoked = false
	require.Empty(t, searchObserved(t, blueSearch, "cart", exact).Hits)
}

func TestObservedDiskSearchMergesDistinctLiveAndInventoryRanks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		configureColdObservedSearch(t, ctrl)
		owner := invocation.NewScope(invocation.KindWindow)
		service := NewObservedResourceSearch(ctrl, owner)
		row := func(id string) resourcev2.Record { return sourceTestRecord(target.Target, id, "instance-"+id) }
		alias, tie := row("cart-legacy"), row("cart-y")
		observeDiskRecords(t, ctrl, provider, owner, target, 1, row("cart"), alias, tie, row("cart-zzz"))
		diskTie := searchObserved(t, service, "cart-y", ObservedResourceScope{ID: "cart-y"}).Hits
		require.Len(t, diskTie, 1)
		_, stream, closeView := observedEvidenceView(owner.Context(t.Context()), t, ctrl, provider, target)
		defer closeView()
		observedEvidenceSnapshot(stream, observedEvidenceMember(alias, "cart-x"), observedEvidenceMember(tie, ""), observedEvidenceMember(row("cart-zzzz"), ""))

		want := []string{"cart", "cart-x", "cart-y", "cart-zzz", "cart-zzzz"}
		for limit := 1; limit <= len(want); limit++ {
			got, err := service.SearchObservedResources(t.Context(), "cart", limit, ObservedResourceScope{})
			require.NoError(t, err)
			require.Len(t, got.Hits, limit)
			for i, hit := range got.Hits {
				require.Equal(t, want[i], hit.Name)
			}
			require.Equal(t, limit < len(want), got.Limited, "duplicate proofs cannot consume result slots or imply overflow")
			require.False(t, got.Incomplete)
			require.False(t, got.CoverageLimited)
		}
		aliasScope := ObservedResourceScope{ID: "cart-legacy"}
		canonical := searchObserved(t, service, "cart-legacy", aliasScope).Hits
		liveAlias := searchObserved(t, service, "cart-x", aliasScope).Hits
		require.Len(t, canonical, 1)
		require.Len(t, liveAlias, 1)
		require.Equal(t, "exact", canonical[0].Tier)
		require.Equal(t, "exact", liveAlias[0].Tier)
		require.Equal(t, canonical[0].AddressKey, liveAlias[0].AddressKey)
		require.NotEqual(t, canonical[0].Handle, liveAlias[0].Handle)
		liveTie := searchObserved(t, service, "cart-y", ObservedResourceScope{ID: "cart-y"}).Hits
		require.Len(t, liveTie, 1)
		require.NotEqual(t, diskTie[0].Handle, liveTie[0].Handle, "an exact rank tie prefers passive evidence")

		provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
			next := tie
			next.Reference.Incarnation = new("replacement-instance")
			return next, nil
		}
		_, err := service.ResolveObservedResource(t.Context(), liveTie[0].Handle)
		require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
		missing := searchObserved(t, service, "cart-y", ObservedResourceScope{ID: "cart-y"})
		require.Empty(t, missing.Hits, "an older duplicate cannot revive a contradicted identity")
		require.True(t, missing.CoverageLimited)
		require.False(t, missing.Incomplete)
	})
}

func TestObservedDiskExactGetRejectsReplacementDisableAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		configureColdObservedSearch(t, ctrl)
		owner := invocation.NewScope(invocation.KindWindow)
		service := NewObservedResourceSearch(ctrl, owner)
		old := sourceTestRecord(target.Target, "cart", "initial-instance")
		replacement := sourceTestRecord(target.Target, "cart", "replacement-instance")
		exact := ObservedResourceScope{ID: "cart"}
		observe := func(epoch uint64, row resourcev2.Record) string {
			t.Helper()
			observeDiskRecords(t, ctrl, provider, owner, target, epoch, row)
			hits := searchObserved(t, service, "cart", exact).Hits
			require.Len(t, hits, 1)
			return hits[0].Handle
		}
		unavailable := func(handle string) {
			t.Helper()
			result, err := service.ResolveObservedResource(t.Context(), handle)
			require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
			require.Empty(t, result.Reference.Address.ID)
		}

		first := observe(1, old)
		var gets int
		provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			gets++
			require.Equal(t, old.Reference, req.Reference)
			return replacement, nil
		}
		unavailable(first)
		require.Empty(t, searchObserved(t, service, "cart", exact).Hits)
		second := observe(1, replacement)
		require.NotEqual(t, first, second)
		unavailable(first)
		require.Equal(t, 1, gets)

		provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			gets++
			require.Equal(t, replacement.Reference, req.Reference)
			require.True(t, ctrl.setInventorySearchEpoch(owner.Principal(), 1, false))
			return replacement, nil
		}
		unavailable(second)
		require.Empty(t, searchObserved(t, service, "cart", exact).Hits, "disable must fence in-flight exact Get delivery")
		third := observe(2, replacement)
		require.NotEqual(t, second, third)
		unavailable(second)
		time.Sleep(observedSearchTTL)
		unavailable(third)
		require.Empty(t, searchObserved(t, service, "cart", exact).Hits)
		require.Equal(t, 2, gets, "retired receipts must not dispatch Get after reacquisition or expiry")
	})
}

func TestObservedDiskExactMissAfterDetachRetiresOnlyUnchangedPassiveEvidence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		refresh bool
	}{
		{name: "unchanged"},
		{name: "refreshed", refresh: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl, _, provider, target := sourceTestFixture(t)
			owner := invocation.NewScope(invocation.KindWindow)
			service := NewObservedResourceSearch(ctrl, owner)
			record := sourceTestRecord(target.Target, "cart", "instance")
			exact := ObservedResourceScope{ID: "cart"}
			observeDiskRecords(t, ctrl, provider, owner, target, 1, record)
			disk := searchObserved(t, service, "cart", exact).Hits
			require.Len(t, disk, 1)
			observeActivationRecord(t, ctrl, provider, owner, target, record)
			passive := searchObserved(t, service, "cart", exact).Hits
			require.Len(t, passive, 1)
			require.NotEqual(t, disk[0].Handle, passive[0].Handle)

			provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
				require.Equal(t, record.Reference, req.Reference)
				require.True(t, ctrl.setInventorySearchEpoch(owner.Principal(), 1, false))
				if tc.refresh {
					observeActivationRecord(t, ctrl, provider, owner, target, record)
				}
				return resourcev2.Record{}, resourcev2.NewError("NOT_FOUND", "The selected instance is missing.")
			}
			_, err := service.ResolveObservedResource(t.Context(), disk[0].Handle)
			require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
			current := searchObserved(t, service, "cart", exact).Hits
			if tc.refresh {
				require.Equal(t, passive, current)
			} else {
				require.Empty(t, current)
			}
		})
	}
}

func TestObservedDiskExactReplacementFencesContinuation(t *testing.T) {
	synctest.Test(t, testObservedDiskExactReplacementFencesContinuation)
}

func testObservedDiskExactReplacementFencesContinuation(t *testing.T) {
	t.Helper()
	ctrl, _, provider, target := sourceTestFixture(t)
	configureColdObservedSearch(t, ctrl)
	owner := invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, owner)
	old := sourceTestRecord(target.Target, "cart", "initial-instance")
	replacement := sourceTestRecord(target.Target, "cart", "replacement-instance")
	exact := ObservedResourceScope{ID: "cart"}
	run := inventoryProofStart(t, ctrl, owner, target, 1)
	defer run.Close()
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		page := observedEvidencePage(old)
		page.NextCursor = new("stale")
		return page, nil
	}
	first, _ := inventoryProofRead(t, run, ctrl, owner, target, nil)
	hits := searchObserved(t, service, "cart", exact).Hits
	require.Len(t, hits, 1)
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		require.Equal(t, old.Reference, req.Reference)
		return replacement, nil
	}
	_, err := service.ResolveObservedResource(t.Context(), hits[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	require.Empty(t, searchObserved(t, service, "cart", exact).Hits)

	peer := sourceTestRecord(target.Target, "other-cart", "unrelated")
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		page := observedEvidencePage(old, peer)
		page.NextCursor = new("replacement")
		return page, nil
	}
	stale, admission := inventoryProofRead(t, run, ctrl, owner, target, first.NextCursor)
	require.Equal(t, inventoryPageAdmission{Admitted: 1, Omitted: 1}, admission)
	require.Empty(t, searchObserved(t, service, "cart", exact).Hits)
	// The fence of the superseded incarnation is written to the disk by a worker after the page is admitted, and a row that the disk holds ahead of the acknowledgement of the page is provisional, not
	// evidence: the unrelated row is searched once the worker is done.
	synctest.Wait()
	require.Len(t, searchObserved(t, service, "other-cart", ObservedResourceScope{ID: "other-cart"}).Hits, 1)
	synctest.Wait()

	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return observedEvidencePage(replacement), nil
	}
	_, admission = inventoryProofRead(t, run, ctrl, owner, target, stale.NextCursor)
	require.Equal(t, inventoryPageAdmission{Admitted: 1}, admission, "the marker fences only the superseded incarnation")
	current := searchObserved(t, service, "cart", exact).Hits
	require.Len(t, current, 1)
	require.NotEqual(t, hits[0].Handle, current[0].Handle)
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		require.Equal(t, replacement.Reference, req.Reference)
		return replacement, nil
	}
	resolved, err := service.ResolveObservedResource(t.Context(), current[0].Handle)
	require.NoError(t, err)
	require.Equal(t, replacement.Reference, resolved.Reference)
}

func TestObservedDiskGetCatalogMissIsNotAbsence(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	configureColdObservedSearch(t, ctrl)
	owner := invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, owner)
	record := sourceTestRecord(target.Target, "cart", "instance")
	observeDiskRecords(t, ctrl, provider, owner, target, 1, record)
	exact := ObservedResourceScope{ID: "cart"}
	hits := searchObserved(t, service, "cart", exact).Hits
	require.Len(t, hits, 1)
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		return resourcev2.Catalog{}, resourcev2.NewError(scopeCodeNotFound, "The route catalog is not available.")
	})
	provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
		t.Error("missing catalog must not dispatch Get")
		return record, nil
	}
	_, err := service.ResolveObservedResource(t.Context(), hits[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	require.Equal(t, hits, searchObserved(t, service, "cart", exact).Hits, "a catalog error cannot contradict a retained positive proof")
}

func observedDiskRankFixture(t *testing.T, target ResolvedTarget, id string, first byte) resourcev2.Record {
	t.Helper()
	const rankAttempts = 1024
	var record resourcev2.Record
	for n := range rankAttempts {
		record = sourceTestRecord(target.Target, id, "instance-"+strconv.Itoa(n))
		address, err := sourceReferenceKey(record.Reference)
		require.NoError(t, err)
		key := observedSearchOrderKey(observedSearchAddress{pluginID: "p1", connectionID: target.Target.Route.Connection, addressKey: address}, record.Reference.Incarnation)
		if key[0] == first {
			return record
		}
	}
	t.Fatalf("could not generate %s fixture with rank prefix %c", id, first)
	return record
}

func TestObservedDiskSearchFiniteReplacementCannotHideNextRank(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	configureColdObservedSearch(t, ctrl)
	owner := invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, owner)
	first := observedDiskRankFixture(t, target, "Cart", '0')
	second := observedDiskRankFixture(t, target, "CART", '1')
	third := observedDiskRankFixture(t, target, "cart", '8')
	observeDiskRecords(t, ctrl, provider, owner, target, 1, first, second, third)
	initial := searchObserved(t, service, "cart", ObservedResourceScope{})
	require.Len(t, initial.Hits, 1)
	require.Equal(t, "Cart", initial.Hits[0].ID)

	// Both stale disk rows would fill the limit+1 frontier. The new
	// incarnations rank below the still-valid third row.
	freshFirst := observedDiskRankFixture(t, target, "Cart", 'e')
	freshSecond := observedDiskRankFixture(t, target, "CART", 'f')
	read := observedEvidenceRead(ctrl, provider.mockProvider, false, func(resourcev2.ReadTarget) (resourcev2.SourcePage, error) {
		return observedEvidencePage(freshFirst, freshSecond), nil
	})
	_, err := read(owner.Context(t.Context()), target)
	require.NoError(t, err)
	var gets int
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		gets++
		require.Equal(t, third.Reference, req.Reference)
		return third, nil
	}

	current := searchObserved(t, service, "cart", ObservedResourceScope{})
	require.Len(t, current.Hits, 1)
	require.Equal(t, "cart", current.Hits[0].ID)
	require.True(t, current.CoverageLimited, "inventory lost two proofs")
	require.False(t, current.Incomplete, "stale proofs must be excluded before the disk frontier")
	require.Zero(t, gets)
	_, err = service.ResolveObservedResource(t.Context(), initial.Hits[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	require.Zero(t, gets, "the old incarnation cannot dispatch exact Get")
	resolved, err := service.ResolveObservedResource(t.Context(), current.Hits[0].Handle)
	require.NoError(t, err)
	require.Equal(t, third.Reference, resolved.Reference)
	require.Equal(t, 1, gets)
}

// NewPartition checks its context after claiming the disk writer. Hold that
// writer without using the observation store or an upstream provider.
type observedHeldDiskWriter struct {
	context.Context
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (ctx *observedHeldDiskWriter) Err() error {
	ctx.once.Do(func() { close(ctx.entered) })
	<-ctx.release
	return ctx.Context.Err()
}

func TestObservedDiskPendingCleanupDoesNotBlockSearch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		configureColdObservedSearch(t, ctrl)
		peer := admittedReadTarget(t, ctrl, "p1", "another-route", target.Target.Type)
		owner := invocation.NewScope(invocation.KindWindow)
		service := NewObservedResourceSearch(ctrl, owner)
		missing := sourceTestRecord(target.Target, "cart", "missing-instance")
		fallback := sourceTestRecord(target.Target, "cart-worker", "fallback-instance")
		observeDiskRecords(t, ctrl, provider, owner, target, 1, missing, fallback)
		observeActivationRecord(t, ctrl, provider, owner, peer, sourceTestRecord(peer.Target, "invoice", "peer-instance"))
		initial := searchObserved(t, service, "cart", ObservedResourceScope{ConnectionID: target.Target.Route.Connection})
		require.Len(t, initial.Hits, 1)
		require.Equal(t, "cart", initial.Hits[0].ID)

		disk := ctrl.searchObservations.inventory
		writer := &observedHeldDiskWriter{Context: t.Context(), entered: make(chan struct{}), release: make(chan struct{})}
		release := sync.OnceFunc(func() { close(writer.release) })
		defer release()
		writerDone := make(chan error, 1)
		go func() {
			_, err := disk.NewPartition(writer, t.Name())
			writerDone <- err
		}()
		<-writer.entered
		provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
			return resourcev2.Record{}, resourcev2.NewError("NOT_FOUND", "The selected instance was removed.")
		}
		resolved := make(chan error, 1)
		go func() {
			_, err := service.ResolveObservedResource(t.Context(), initial.Hits[0].Handle)
			resolved <- err
		}()
		synctest.Wait()
		require.Len(t, resolved, 1, "exact rejection must not wait on the disk writer")
		require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(<-resolved))

		other := searchObserved(t, service, "invoice", ObservedResourceScope{ConnectionID: peer.Target.Route.Connection})
		require.Len(t, other.Hits, 1, "a held writer must not block an unrelated route")
		require.Equal(t, "invoice", other.Hits[0].ID)
		current := searchObserved(t, service, "cart", ObservedResourceScope{ConnectionID: target.Target.Route.Connection})
		require.Len(t, current.Hits, 1)
		require.Equal(t, "cart-worker", current.Hits[0].ID, "logical rejection must precede disk ranking")
		require.True(t, current.CoverageLimited)
		release()
		require.NoError(t, <-writerDone)
	})
}

func TestObservedDiskDelayedMissPreservesNewerExactEvidence(t *testing.T) {
	for _, same := range []bool{false, true} {
		t.Run(strconv.FormatBool(same), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _, provider, target := sourceTestFixture(t)
				configureColdObservedSearch(t, ctrl)
				owner := invocation.NewScope(invocation.KindWindow)
				service := NewObservedResourceSearch(ctrl, owner)
				old := sourceTestRecord(target.Target, "cart", "initial-instance")
				next := old
				if !same {
					next.Reference.Incarnation = new("replacement-instance")
				}
				observeDiskRecords(t, ctrl, provider, owner, target, 1, old)
				observed := searchObserved(t, service, "cart", ObservedResourceScope{ID: "cart"})
				require.Len(t, observed.Hits, 1)
				var fresh *inventorySearchRun
				var cursor *string
				provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
					fresh = inventoryProofStart(t, ctrl, owner, target, 1)
					provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
						page := observedEvidencePage(next)
						page.NextCursor = new("fresh-continuation")
						return page, nil
					}
					page, admitted := inventoryProofRead(t, fresh, ctrl, owner, target, nil)
					require.Equal(t, inventoryPageAdmission{Admitted: 1}, admitted)
					cursor = page.NextCursor
					return resourcev2.Record{}, resourcev2.NewError("NOT_FOUND", "The selected instance was missing.")
				}
				_, err := service.ResolveObservedResource(t.Context(), observed.Hits[0].Handle)
				require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
				require.NotNil(t, fresh, "the read reached the provider")
				defer fresh.Close()
				synctest.Wait()
				current := searchObserved(t, service, "cart", ObservedResourceScope{ID: "cart"})
				require.Len(t, current.Hits, 1, "late exact miss cannot retire newer verified evidence")
				require.Equal(t, same, current.Hits[0].Handle == observed.Hits[0].Handle)
				provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
					require.Equal(t, next.Reference, req.Reference)
					return next, nil
				}
				resolved, err := service.ResolveObservedResource(t.Context(), current.Hits[0].Handle)
				require.NoError(t, err)
				require.Equal(t, next.Reference, resolved.Reference)
				provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
					return observedEvidencePage(next), nil
				}
				_, admitted := inventoryProofRead(t, fresh, ctrl, owner, target, cursor)
				require.Equal(t, inventoryPageAdmission{Admitted: 1}, admitted, "a late miss must not fence a newer run")
			})
		})
	}
}

func TestObservedDiskSearchHidesUnacknowledgedReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		configureColdObservedSearch(t, ctrl)
		owner := invocation.NewScope(invocation.KindWindow)
		service := NewObservedResourceSearch(ctrl, owner)
		old := sourceTestRecord(target.Target, "cart", "initial-instance")
		fallback := sourceTestRecord(target.Target, "cart-worker", "fallback-instance")
		observeDiskRecords(t, ctrl, provider, owner, target, 1, old, fallback)
		initial := searchObserved(t, service, "cart", ObservedResourceScope{})
		require.Len(t, initial.Hits, 1)
		require.Equal(t, "cart", initial.Hits[0].ID)
		run := inventoryProofStart(t, ctrl, owner, target, 1)
		defer run.Close()
		updated := old
		updated.Reference.Incarnation = new("replacement-instance")

		var pageReturned atomic.Bool
		var approvals atomic.Int32
		entered, resume := make(chan struct{}), make(chan struct{})
		release := sync.OnceFunc(func() { close(resume) })
		defer release()
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
			// Once the provider returns, the first approval precedes the
			// write and the second precedes acknowledgement of that write.
			if operation == inventoryAttachOperation && pageReturned.Load() && approvals.Add(1) == 2 {
				close(entered)
				<-resume
			}
			return nil
		}))
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			pageReturned.Store(true)
			return observedEvidencePage(updated), nil
		}
		provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
			t.Error("superseded proof must not dispatch Get while replacement is unpublished")
			return updated, nil
		}
		done := make(chan error, 1)
		go func() {
			_, _, err := ctrl.enumerateInventory(owner.Context(t.Context()), "p1", HostEnumerateRequest{
				TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 1},
			}, run)
			done <- err
		}()
		select {
		case <-entered:
		case err := <-done:
			t.Fatalf("acquisition ended before acknowledgement gate: %v", err)
		}

		current := searchObserved(t, service, "cart", ObservedResourceScope{})
		require.True(t, current.Incomplete)
		require.Len(t, current.Hits, 1)
		require.Equal(t, "cart-worker", current.Hits[0].ID, "an unpublished replacement cannot consume the result cap")
		_, err := service.ResolveObservedResource(t.Context(), initial.Hits[0].Handle)
		require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
		release()
		require.NoError(t, <-done)
		current = searchObserved(t, service, "cart", ObservedResourceScope{})
		require.Len(t, current.Hits, 1)
		require.Equal(t, "cart", current.Hits[0].ID)
		require.NotEqual(t, initial.Hits[0].Handle, current.Hits[0].Handle)
		require.False(t, current.Incomplete)
	})
}

func TestObservedDiskSearchSignalsExpiryAfterScopeUnlink(t *testing.T) {
	for _, tc := range []struct {
		name string
		deny bool
	}{
		{name: "admitted"},
		{name: "denied", deny: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _, provider, target := sourceTestFixture(t)
				owner := invocation.NewScope(invocation.KindWindow)
				record := sourceTestRecord(target.Target, "cart", "instance")
				observeDiskRecords(t, ctrl, provider, owner, target, 1, record)
				service := NewObservedResourceSearch(ctrl, owner)

				var approvals int
				ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
					if operation != inventoryAttachOperation {
						return nil
					}
					approvals++
					if approvals != 2 {
						return nil
					}
					time.Sleep(observedSearchTTL)
					st := &ctrl.searchObservations
					st.mu.Lock()
					st.pruneInventoryScopesLocked(time.Now())
					st.mu.Unlock()
					if tc.deny {
						return resourcev2.NewError("FORBIDDEN", "Partition grant retired before delivery.")
					}
					return nil
				}))
				result := searchObserved(t, service, "cart", ObservedResourceScope{ID: "cart"})
				require.Empty(t, result.Hits)
				require.Equal(t, !tc.deny, result.CoverageLimited)
			})
		})
	}
}

func TestObservedDiskSearchKeepsCoverageAtRankedSnapshot(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	owner := invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, owner)
	first := sourceTestRecord(target.Target, "cart", "instance")
	added := sourceTestRecord(target.Target, "cart-worker", "another")
	observeDiskRecords(t, ctrl, provider, owner, target, 1, first)

	var approvals int
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, targetGrant invocation.Target) error {
		if operation == observedSearchOperation && targetGrant.Connection != "" {
			approvals++
			if approvals == 2 {
				observeDiskRecords(t, ctrl, provider, owner, target, 1, first, added)
			}
		}
		return nil
	}))
	ranked, err := service.SearchObservedResources(t.Context(), "cart", 2, ObservedResourceScope{})
	require.NoError(t, err)
	require.Len(t, ranked.Hits, 1)
	require.Equal(t, "cart", ranked.Hits[0].ID)
	require.False(t, ranked.CoverageLimited)
	require.False(t, ranked.Incomplete)

	refreshed, err := service.SearchObservedResources(t.Context(), "cart", 2, ObservedResourceScope{})
	require.NoError(t, err)
	require.Len(t, refreshed.Hits, 2)
	require.False(t, refreshed.CoverageLimited)
	require.False(t, refreshed.Incomplete)
}
