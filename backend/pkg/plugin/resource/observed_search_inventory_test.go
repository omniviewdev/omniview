package resource

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func inventoryProofStart(t *testing.T, ctrl *controller, window *invocation.Scope, target ResolvedTarget, epoch uint64) *inventorySearchRun {
	t.Helper()
	var shape inventorySearchShape
	run, err := tryInventoryProofStart(t, ctrl, window, target, epoch, shape)
	require.NoError(t, err)
	return run
}

func tryInventoryProofStart(t *testing.T, ctrl *controller, window *invocation.Scope, target ResolvedTarget, epoch uint64, shape inventorySearchShape) (*inventorySearchRun, error) {
	t.Helper()
	useInventoryTestDisk(t, ctrl)
	connection := target.Target.Route.Connection
	ctrl.pluginsMu.Lock()
	gen := ctrl.plugins["p1"]
	if gen.borrowableStarts == nil {
		gen.borrowableStarts = make(map[string]uint64)
	}
	gen.borrowableStarts[connection] = gen.sourceEpoch[connection]
	admission := catalogAdmission{generation: gen, epoch: sourceEpochSnapshot{Connection: connection, Epoch: gen.sourceEpoch[connection]}}
	catalog := gen.catalogBindings[connection]
	ctrl.pluginsMu.Unlock()
	require.True(t, ctrl.setInventorySearchEpoch(window.Principal(), epoch, true))
	return ctrl.beginInventorySearch(window.Context(t.Context()), "p1", target.Target, admission, observedSearchCatalog{revision: catalog.revision, changes: catalog.changes}, target.Target.Type, epoch, nil, shape)
}

func inventoryProofRead(t *testing.T, run *inventorySearchRun, ctrl *controller, window *invocation.Scope, target ResolvedTarget, cursor *string) (SourcePageMetadata, inventoryPageAdmission) {
	t.Helper()
	page, admitted, err := ctrl.enumerateInventory(window.Context(t.Context()), "p1", HostEnumerateRequest{
		TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 16, Cursor: cursor},
	}, run)
	require.NoError(t, err)
	return page, admitted
}

func (run *inventorySearchRun) Coverage() inventoryRetainedCoverage {
	return run.retainedCoverage(false)
}

// ScopeCoverage includes older, still-retained positive evidence. Partial
// describes this chain, not whether any prior scan retained rows.
func (run *inventorySearchRun) ScopeCoverage() inventoryRetainedCoverage {
	return run.retainedCoverage(true)
}

func (run *inventorySearchRun) retainedCoverage(allScans bool) inventoryRetainedCoverage {
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.inventoryScopeCurrentLocked(run.actor, run.scope) {
		return inventoryRetainedCoverage{Retained: 0, Partial: true}
	}
	var coverage inventoryRetainedCoverage
	err := st.inventory.View(context.Background(), func(read *namesearch.DiskRead) error {
		var err error
		coverage, err = run.readCoverageLocked(read, allScans)
		return err
	})
	if err != nil {
		return inventoryRetainedCoverage{Retained: 0, Partial: true}
	}
	return coverage
}

func TestInventoryProofDisableKeepsIndependentWindowEvidence(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	window, other := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, window)
	shared := sourceTestRecord(target.Target, "shared-cart", "one")
	only := sourceTestRecord(target.Target, "inventory-cart", "two")
	run := inventoryProofStart(t, ctrl, window, target, 1)
	defer run.Close()
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return observedEvidencePage(shared, only), nil
	}
	_, admission := inventoryProofRead(t, run, ctrl, window, target, nil)
	require.Equal(t, inventoryPageAdmission{Admitted: 2}, admission)
	run.Close()
	observeActivationRecord(t, ctrl, provider, window, target, shared)
	require.Equal(t, inventoryRetainedCoverage{Retained: 2}, run.Coverage())
	require.Empty(t, searchObserved(t, NewObservedResourceSearch(ctrl, other), "cart", ObservedResourceScope{}).Hits)
	require.Len(t, searchObserved(t, service, "shared-cart", ObservedResourceScope{ID: "shared-cart"}).Hits, 1)
	provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		require.Equal(t, target.Target.Route, request.Route)
		require.Equal(t, only.Reference, request.Reference)
		return only, nil
	}
	inventoryHits := searchObserved(t, service, "inventory-cart", ObservedResourceScope{ID: "inventory-cart"}).Hits
	require.Len(t, inventoryHits, 1)
	inventoryHit := inventoryHits[0]
	resolved, err := service.ResolveObservedResource(t.Context(), inventoryHit.Handle)
	require.NoError(t, err)
	require.Equal(t, only.Reference, resolved.Reference)

	require.True(t, ctrl.setInventorySearchEpoch(window.Principal(), 1, false))
	require.Equal(t, inventoryRetainedCoverage{Partial: true}, run.Coverage())
	hits := searchObserved(t, service, "cart", ObservedResourceScope{}).Hits
	require.Len(t, hits, 1)
	require.Equal(t, "shared-cart", hits[0].ID)
	_, err = service.ResolveObservedResource(t.Context(), inventoryHit.Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
}

func TestInventoryProofDoesNotSpendForegroundCapacity(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	configureColdObservedSearch(t, ctrl)
	owner := invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, owner)
	const rowCost, nameBytes = 16 << 10, 440
	sizedRecord := func(prefix string) resourcev2.Record {
		id := prefix + strings.Repeat("x", nameBytes-len(prefix))
		record := sourceTestRecord(target.Target, id, "")
		address, err := sourceReferenceKey(record.Reference)
		require.NoError(t, err)
		cost := observedSearchIdentityCost(observedSearchAddress{addressKey: address}, record.Reference) + observedSearchNameCost(id)
		record.Reference.Incarnation = new(strings.Repeat("u", rowCost-cost))
		return record
	}
	cart := sizedRecord("cart-")
	diskOnly := sourceTestRecord(target.Target, "inventory-only", "instance")
	observeDiskRecords(t, ctrl, provider, owner, target, 1, cart, diskOnly)
	exact := ObservedResourceScope{ID: cart.Reference.Address.ID}
	disk := searchObserved(t, service, "cart", exact).Hits
	require.Len(t, disk, 1)

	const capacity, pageSize = maxObservedSearchActorCost / rowCost, 64
	for start := 1; start < capacity; start += pageSize {
		records := make([]resourcev2.Record, min(pageSize, capacity-start))
		for i := range records {
			records[i] = sizedRecord("capacity-" + strconv.Itoa(start+i) + "-")
		}
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return observedEvidencePage(records...), nil
		}
		_, err := ctrl.Enumerate(owner.Context(t.Context()), "p1", HostEnumerateRequest{
			TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: pageSize},
		})
		require.NoError(t, err)
	}
	observeActivationRecord(t, ctrl, provider, owner, target, cart)
	foreground := searchObserved(t, service, "cart", exact).Hits
	require.Len(t, foreground, 1)
	require.NotEqual(t, disk[0].Handle, foreground[0].Handle, "the foreground proof fits in its own quota")
	observeActivationRecord(t, ctrl, provider, owner, target, sourceTestRecord(target.Target, "overflow", "omitted"))
	overflow := searchObserved(t, service, "overflow", ObservedResourceScope{ID: "overflow"})
	require.Empty(t, overflow.Hits)
	require.True(t, overflow.CoverageLimited)
	require.Len(t, searchObserved(t, service, "inventory-only", ObservedResourceScope{ID: "inventory-only"}).Hits, 1)
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		require.Equal(t, cart.Reference, req.Reference)
		return cart, nil
	}
	resolved, err := service.ResolveObservedResource(t.Context(), disk[0].Handle)
	require.NoError(t, err, "foreground pressure must not retire the independent disk proof")
	require.Equal(t, cart.Reference, resolved.Reference)

	require.True(t, ctrl.setInventorySearchEpoch(owner.Principal(), 1, false))
	require.Equal(t, foreground, searchObserved(t, service, "cart", exact).Hits)
	require.Empty(t, searchObserved(t, service, "inventory-only", ObservedResourceScope{ID: "inventory-only"}).Hits)
	resolved, err = service.ResolveObservedResource(t.Context(), foreground[0].Handle)
	require.NoError(t, err)
	require.Equal(t, cart.Reference, resolved.Reference)
}

func TestInventoryProofExpiresWithoutRenewingPassiveEvidence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		window := invocation.NewScope(invocation.KindWindow)
		service := NewObservedResourceSearch(ctrl, window)
		passiveFirst := sourceTestRecord(target.Target, "older-cart", "one")
		inventoryFirst := sourceTestRecord(target.Target, "newer-cart", "two")
		observeActivationRecord(t, ctrl, provider, window, target, passiveFirst)
		time.Sleep(time.Second)
		run := inventoryProofStart(t, ctrl, window, target, 1)
		defer run.Close()
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return observedEvidencePage(passiveFirst, inventoryFirst), nil
		}
		inventoryProofRead(t, run, ctrl, window, target, nil)
		time.Sleep(time.Second)
		observeActivationRecord(t, ctrl, provider, window, target, inventoryFirst)
		time.Sleep(observedSearchTTL - 2*time.Second)
		require.Equal(t, inventoryRetainedCoverage{Retained: 2}, run.Coverage())
		require.Len(t, searchObserved(t, service, "older-cart", ObservedResourceScope{ID: "older-cart"}).Hits, 1, "inventory can outlive an expired passive proof")
		require.Len(t, searchObserved(t, service, "newer-cart", ObservedResourceScope{ID: "newer-cart"}).Hits, 1)
		time.Sleep(time.Second)
		require.Equal(t, inventoryRetainedCoverage{Partial: true}, run.Coverage())
		hits := searchObserved(t, service, "cart", ObservedResourceScope{}).Hits
		require.Len(t, hits, 1, "inventory expiry must not cut short independent passive evidence")
		require.Equal(t, "newer-cart", hits[0].ID)
		time.Sleep(time.Second)
		require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{}).Hits)
	})
}

func TestInventoryProofRejectsStaleCursorRowsAfterWatchChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		window := invocation.NewScope(invocation.KindWindow)
		ctx := window.Context(t.Context())
		service := NewObservedResourceSearch(ctrl, window)
		deleted := sourceTestRecord(target.Target, "deleted-cart", "gone")
		previous := sourceTestRecord(target.Target, "replaced-cart", "old")
		current := sourceTestRecord(target.Target, "replaced-cart", "new")
		good := sourceTestRecord(target.Target, "remaining-cart", "good")
		_, stream, closeView := observedEvidenceView(ctx, t, ctrl, provider, target)
		defer closeView()
		observedEvidenceSnapshot(stream)
		run := inventoryProofStart(t, ctrl, window, target, 1)
		defer run.Close()
		cursor := "opaque-continuation"
		provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			if request.Cursor == nil {
				page := observedEvidencePage(deleted)
				page.NextCursor = &cursor
				return page, nil
			}
			require.Equal(t, &cursor, request.Cursor)
			return observedEvidencePage(deleted, previous, good), nil
		}
		first, admitted := inventoryProofRead(t, run, ctrl, window, target, nil)
		require.Equal(t, inventoryPageAdmission{Admitted: 1}, admitted)
		observedEvidenceRemoves(stream, deleted)
		member := observedEvidenceMember(current, "Current checkout queue")
		sourceSend(stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &member}}}})
		synctest.Wait()
		closeView()
		_, admitted = inventoryProofRead(t, run, ctrl, window, target, first.NextCursor)
		require.Equal(t, inventoryPageAdmission{Admitted: 1, Omitted: 2}, admitted)
		require.Equal(t, inventoryRetainedCoverage{Retained: 1, Partial: true}, run.Coverage())
		require.Empty(t, searchObserved(t, service, "deleted-cart", ObservedResourceScope{ID: "deleted-cart"}).Hits)
		hits := searchObserved(t, service, "checkout queue", ObservedResourceScope{ID: "replaced-cart"}).Hits
		require.Len(t, hits, 1)
		require.Equal(t, "Current checkout queue", hits[0].Name)
	})
}

func TestInventoryProofReportsUnretainedRowsBeforeResultLimit(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	window := invocation.NewScope(invocation.KindWindow)
	service := NewObservedResourceSearch(ctrl, window)
	run := inventoryProofStart(t, ctrl, window, target, 1)
	defer run.Close()
	oversized := strings.Repeat("x", maxObservedSearchNameBytes+1)
	kept := sourceTestRecord(target.Target, "retained", "ok")
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return observedEvidencePage(kept, sourceTestRecord(target.Target, oversized, "too-long")), nil
	}
	page, admitted := inventoryProofRead(t, run, ctrl, window, target, nil)
	require.Nil(t, page.NextCursor)
	require.Equal(t, inventoryPageAdmission{Admitted: 1, Omitted: 1}, admitted)
	run.Close()
	require.Equal(t, inventoryRetainedCoverage{Retained: 1, Partial: true}, run.Coverage())
	miss := searchObserved(t, service, "absent", ObservedResourceScope{PluginID: "p1", ConnectionID: target.Target.Route.Connection, ResourceKey: target.Target.Type, ID: "absent"})
	require.Empty(t, miss.Hits)
	require.True(t, miss.Limited)
}

func TestInventoryProofDisableKeepsLiveAlias(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		window := invocation.NewScope(invocation.KindWindow)
		ctx := window.Context(t.Context())
		run := inventoryProofStart(t, ctrl, window, target, 1)
		defer run.Close()
		record := sourceTestRecord(target.Target, "opaque-cart-id", "instance")
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return observedEvidencePage(record), nil
		}
		inventoryProofRead(t, run, ctrl, window, target, nil)
		_, stream, closeView := observedEvidenceView(ctx, t, ctrl, provider, target)
		defer closeView()
		observedEvidenceSnapshot(stream, observedEvidenceMember(record, "Checkout queue"))
		require.True(t, ctrl.setInventorySearchEpoch(window.Principal(), 1, false))
		time.Sleep(observedSearchTTL + time.Second)
		service := NewObservedResourceSearch(ctrl, window)
		hits := searchObserved(t, service, "checkout queue", ObservedResourceScope{ID: "opaque-cart-id"}).Hits
		require.Len(t, hits, 1)
		require.Equal(t, "Checkout queue", hits[0].Name)
	})
}

func TestInventoryProofNativeMutationFencesLaterCursorPages(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	allowTestDelete(t, ctrl)
	window, other := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	run := inventoryProofStart(t, ctrl, window, target, 1)
	defer run.Close()
	record := sourceTestRecord(target.Target, "deleted-cart", "instance")
	cursor := "opaque-continuation"
	provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		page := observedEvidencePage(record)
		if req.Cursor == nil {
			page.NextCursor = &cursor
		}
		return page, nil
	}
	provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
		return record, nil
	}
	page, _ := inventoryProofRead(t, run, ctrl, window, target, nil)
	mutation := resourcev2.MutationRequest{
		Route: target.Target.Route, Reference: record.Reference, Operation: "delete", Input: resourcev2.Value{Kind: "null"},
	}
	_, err := ctrl.Mutate(other.Context(t.Context()), "p1", mutation)
	require.NoError(t, err)
	require.Equal(t, inventoryRetainedCoverage{Retained: 1}, run.Coverage(), "native mutation evidence is window-local")
	_, err = ctrl.Mutate(window.Context(t.Context()), "p1", mutation)
	require.NoError(t, err)
	require.Equal(t, inventoryRetainedCoverage{Partial: true}, run.Coverage())
	_, admitted := inventoryProofRead(t, run, ctrl, window, target, page.NextCursor)
	require.Equal(t, inventoryPageAdmission{Omitted: 1}, admitted)
	require.Empty(t, searchObserved(t, NewObservedResourceSearch(ctrl, window), "deleted-cart", ObservedResourceScope{ID: "deleted-cart"}).Hits)
}

func TestInventoryProofInFlightPageCannotSurviveRevocation(t *testing.T) {
	for _, reason := range []string{"disable", "profile", "policy"} {
		t.Run(reason, func(t *testing.T) { testInventoryProofInFlightPageRevocation(t, reason) })
	}
}

func testInventoryProofInFlightPageRevocation(t *testing.T, reason string) {
	t.Helper()
	ctrl, _, provider, target := sourceTestFixture(t)
	window := invocation.NewScope(invocation.KindWindow)
	ctx := window.Context(t.Context())
	var denied atomic.Bool
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(principal invocation.Principal, operation string, selected invocation.Target) error {
		if denied.Load() && principal == window.Principal() && operation == inventoryAttachOperation &&
			selected.Provider == "p1" && selected.Connection == target.Target.Route.Connection && selected.ResourceType == target.Target.Type &&
			selected.Scope["query-scope"] == encodeInvocationQueryScope(target.Target.Scope) {
			return resourcev2.NewError("FORBIDDEN", "Inventory scope revoked.")
		}
		return nil
	}))
	old := sourceTestRecord(target.Target, "old-cart", "old")
	late := sourceTestRecord(target.Target, "late-cart", "late")
	run := inventoryProofStart(t, ctrl, window, target, 1)
	defer run.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	releaseProvider := sync.OnceFunc(func() { close(release) })
	defer releaseProvider()
	cursor := "next"
	provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		if req.Cursor == nil {
			page := observedEvidencePage(old)
			page.NextCursor = &cursor
			return page, nil
		}
		close(entered)
		<-release
		return observedEvidencePage(late), nil
	}
	page, _ := inventoryProofRead(t, run, ctrl, window, target, nil)
	done := make(chan error, 1)
	go func() {
		_, _, err := ctrl.enumerateInventory(ctx, "p1", HostEnumerateRequest{
			TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 16, Cursor: page.NextCursor},
		}, run)
		done <- err
	}()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("continuation exited before provider dispatch: %v", err)
	case <-deadline.C:
		t.Fatal("continuation did not reach the provider")
	}
	var retired bool
	var resetErr error
	switch reason {
	case "disable":
		retired = ctrl.setInventorySearchEpoch(window.Principal(), 1, false)
	case "profile":
		resetErr = ctrl.invalidateProfileRoutes("p1", []string{target.Target.Route.Connection})
	case "policy":
		denied.Store(true)
	}
	releaseProvider()
	select {
	case err := <-done:
		require.Error(t, err)
	case <-deadline.C:
		t.Fatal("continuation did not return after revocation")
	}
	require.NoError(t, resetErr)
	if reason == "disable" {
		require.True(t, retired)
		require.False(t, ctrl.setInventorySearchEpoch(window.Principal(), 1, true), "a retired policy epoch cannot restart")
	}
	denied.Store(false)
	require.Equal(t, inventoryRetainedCoverage{Partial: true}, run.Coverage())
	service := NewObservedResourceSearch(ctrl, window)
	require.Empty(t, searchObserved(t, service, "old-cart", ObservedResourceScope{ID: "old-cart"}).Hits)
	require.Empty(t, searchObserved(t, service, "late-cart", ObservedResourceScope{ID: "late-cart"}).Hits)
}

func TestInventoryProofClaimsOnlyRetainedRowsAcrossRefreshes(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	window := invocation.NewScope(invocation.KindWindow)
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return observedEvidencePage(sourceTestRecord(target.Target, "old-cart", "one")), nil
	}
	first := inventoryProofStart(t, ctrl, window, target, 1)
	inventoryProofRead(t, first, ctrl, window, target, nil)
	first.Close()

	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return observedEvidencePage(sourceTestRecord(target.Target, "new-cart", "two")), nil
	}
	refresh := inventoryProofStart(t, ctrl, window, target, 1)
	page, _ := inventoryProofRead(t, refresh, ctrl, window, target, nil)
	require.Nil(t, page.NextCursor)
	refresh.Close()
	require.Equal(t, inventoryRetainedCoverage{Retained: 1}, refresh.Coverage())
	require.Equal(t, inventoryRetainedCoverage{Retained: 2}, refresh.ScopeCoverage())
	service := NewObservedResourceSearch(ctrl, window)
	require.Len(t, searchObserved(t, service, "old-cart", ObservedResourceScope{ID: "old-cart"}).Hits, 1, "cursor exhaustion is not absence proof")
	refresh.Revoke()
	require.Empty(t, searchObserved(t, service, "old-cart", ObservedResourceScope{ID: "old-cart"}).Hits)
	require.Equal(t, inventoryRetainedCoverage{Partial: true}, first.Coverage())
}

func TestInventoryProofPressureDistinguishesCapacityFromOmissions(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	openInventoryTestDisk(t, ctrl, MinEstateDiskBytes)
	window := invocation.NewScope(invocation.KindWindow)
	run := inventoryProofStart(t, ctrl, window, target, 1)
	defer run.Close()
	name := func(i int) string {
		raw := strconv.Itoa(i)
		return fmt.Sprintf("quota-%x-%x-%x", sha256.Sum256([]byte(raw)), sha256.Sum256([]byte(raw+"a")), sha256.Sum256([]byte(raw+"b")))
	}
	first := sourceTestRecord(target.Target, name(0), "one")
	var next int
	provider.EnumerateFunc = func(_ context.Context, request resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		records := make([]resourcev2.Record, 0, request.PageSize)
		for range request.PageSize {
			records = append(records, sourceTestRecord(target.Target, name(next), "one"))
			next++
		}
		page := observedEvidencePage(records...)
		page.NextCursor = new(strconv.Itoa(next))
		return page, nil
	}
	var cursor *string
	var admission inventoryPageAdmission
	const maxQuotaProbePages = 160
	for range maxQuotaProbePages {
		var page SourcePageMetadata
		page, admission = inventoryProofRead(t, run, ctrl, window, target, cursor)
		cursor = page.NextCursor
		if admission.Saturated {
			break
		}
	}
	require.Equal(t, inventoryPageAdmission{Omitted: 16, Saturated: true}, admission)

	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return observedEvidencePage(sourceTestRecord(target.Target, "unverifiable", "")), nil
	}
	_, admission = inventoryProofRead(t, run, ctrl, window, target, cursor)
	require.Equal(t, inventoryPageAdmission{Omitted: 1}, admission, "an unprojectable page has no disk quota signal")

	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return observedEvidencePage(first), nil
	}
	_, admission = inventoryProofRead(t, run, ctrl, window, target, cursor)
	require.Equal(t, inventoryPageAdmission{Admitted: 1}, admission, "refreshing a retained proof does not spend capacity")
	run.Close()

	observeActivationRecord(t, ctrl, provider, window, target, sourceTestRecord(target.Target, "window-only", "known"))
	require.Len(t, searchObserved(t, NewObservedResourceSearch(ctrl, window), "window-only", ObservedResourceScope{ID: "window-only"}).Hits, 1)
}

func TestInventoryProofMissingExactGetFencesRemainingCursor(t *testing.T) {
	for _, proof := range [...]string{"disk", "foreground", "refreshed foreground"} {
		t.Run(proof, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { testInventoryProofMissingExactGet(t, proof) })
		})
	}
}

func testInventoryProofMissingExactGet(t *testing.T, proof string) {
	t.Helper()
	ctrl, _, provider, target := sourceTestFixture(t)
	configureColdObservedSearch(t, ctrl)
	window := invocation.NewScope(invocation.KindWindow)
	run := inventoryProofStart(t, ctrl, window, target, 1)
	defer run.Close()
	record := sourceTestRecord(target.Target, "removed-cart", "instance")
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		page := observedEvidencePage(record)
		page.NextCursor = new("refresh")
		return page, nil
	}
	first, _ := inventoryProofRead(t, run, ctrl, window, target, nil)
	service := NewObservedResourceSearch(ctrl, window)
	exact := ObservedResourceScope{ID: "removed-cart"}
	diskHit := searchObserved(t, service, "removed-cart", exact).Hits
	require.Len(t, diskHit, 1)
	if proof != "disk" {
		observeActivationRecord(t, ctrl, provider, window, target, record)
	}
	selected := searchObserved(t, service, "removed-cart", exact).Hits
	require.Len(t, selected, 1)
	require.Equal(t, proof == "disk", selected[0].Handle == diskHit[0].Handle)

	var next *string
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		require.Equal(t, record.Reference, req.Reference)
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			page := observedEvidencePage(record)
			page.NextCursor = new("later")
			return page, nil
		}
		refresh, admitted := inventoryProofRead(t, run, ctrl, window, target, first.NextCursor)
		require.Equal(t, inventoryPageAdmission{Admitted: 1}, admitted)
		next = refresh.NextCursor
		if proof == "refreshed foreground" {
			observeActivationRecord(t, ctrl, provider, window, target, record)
		}
		return resourcev2.Record{}, resourcev2.NewError("NOT_FOUND", "The resource was removed.")
	}
	_, err := service.ResolveObservedResource(t.Context(), selected[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	require.NotNil(t, next, "the old run refreshed while exact Get was pending")
	current := searchObserved(t, service, "removed-cart", exact).Hits
	if proof == "refreshed foreground" {
		require.Equal(t, selected, current, "the exact miss must preserve newer independent evidence")
	} else {
		require.Empty(t, current, "the refreshed cursor proof must not survive the exact miss")
	}
	synctest.Wait()
	require.Equal(t, inventoryRetainedCoverage{Partial: true}, run.Coverage())

	peer := sourceTestRecord(target.Target, "other-cart", "other")
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return observedEvidencePage(record, peer), nil
	}
	_, admitted := inventoryProofRead(t, run, ctrl, window, target, next)
	require.Equal(t, inventoryPageAdmission{Admitted: 1, Omitted: 1}, admitted)
	require.Equal(t, current, searchObserved(t, service, "removed-cart", exact).Hits)
	require.Len(t, searchObserved(t, service, "other-cart", ObservedResourceScope{ID: "other-cart"}).Hits, 1)
}

func TestInventoryProofPolicyEligibilityPrecedesResultTruncation(t *testing.T) {
	ctrl, _, provider, first := sourceTestFixture(t)
	second := admittedReadTarget(t, ctrl, "p1", "conn-2", first.Target.Type)
	window := invocation.NewScope(invocation.KindWindow)
	var denied atomic.Bool
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
		if denied.Load() && operation == inventoryAttachOperation && target.Connection == first.Target.Route.Connection {
			return resourcev2.NewError("FORBIDDEN", "Inventory route revoked.")
		}
		return nil
	}))
	provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		id := "cart"
		if req.Target.Route == second.Target.Route {
			id = "cart-worker"
		}
		return observedEvidencePage(sourceTestRecord(req.Target, id, "instance")), nil
	}
	for _, target := range []ResolvedTarget{first, second} {
		run := inventoryProofStart(t, ctrl, window, target, 1)
		inventoryProofRead(t, run, ctrl, window, target, nil)
		run.Close()
	}
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		t.Error("search must not enumerate")
		return resourcev2.SourcePage{}, resourcev2.NewError("UNAVAILABLE", "Unexpected upstream search.")
	}
	provider.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		t.Error("search must not reacquire catalog")
		return resourcev2.Catalog{}, resourcev2.NewError("UNAVAILABLE", "Unexpected upstream search.")
	}
	service := NewObservedResourceSearch(ctrl, window)
	denied.Store(true)
	result, err := service.SearchObservedResources(t.Context(), "cart", 1, ObservedResourceScope{})
	require.NoError(t, err)
	require.Len(t, result.Hits, 1)
	require.Equal(t, "cart-worker", result.Hits[0].ID)
	denied.Store(false)
	require.Empty(t, searchObserved(t, service, "cart", ObservedResourceScope{ConnectionID: first.Target.Route.Connection, ID: "cart"}).Hits)
}

func TestInventoryProofScopeQuotaDoesNotRetainEmptyDiagnostics(t *testing.T) {
	ctrl, _, provider, wide := sourceTestFixture(t, observedEvidenceScopedCatalog)
	window := invocation.NewScope(invocation.KindWindow)
	ctx := window.Context(t.Context())
	catalog, catalogErr := ctrl.Catalog(ctx, "p1", resourcev2.CatalogRequest{Route: wide.Target.Route, Refresh: false})
	require.NoError(t, catalogErr)
	shape := inventorySearchShape{identities: catalog.Types[0].IdentityDimensions}
	start := func(target ResolvedTarget) *inventorySearchRun {
		t.Helper()
		run, err := tryInventoryProofStart(t, ctrl, window, target, 1, shape)
		require.NoError(t, err)
		return run
	}
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		page := observedEvidencePage()
		page.Coverage = resourcev2.Coverage{Kind: "partial", Reason: "Some rows were unavailable."}
		return page, nil
	}
	for i := range 2 {
		target := observedEvidenceNamespace(ctx, t, ctrl, wide, "diagnostic-"+strconv.Itoa(i))
		run := start(target)
		inventoryProofRead(t, run, ctrl, window, target, nil)
		run.Close()
		require.Equal(t, inventoryRetainedCoverage{Partial: true}, run.ScopeCoverage())
	}

	provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		namespace := (*req.Target.Scope[0].Values)[0]
		record := sourceTestRecord(req.Target, "cart-"+namespace, "instance")
		record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}}
		return observedEvidencePage(record), nil
	}
	for i := range maxObservedInventoryScopes {
		target := observedEvidenceNamespace(ctx, t, ctrl, wide, "retained-"+strconv.Itoa(i))
		run := start(target)
		_, result := inventoryProofRead(t, run, ctrl, window, target, nil)
		run.Close()
		require.Equal(t, inventoryPageAdmission{Admitted: 1}, result)
	}
	overflow := observedEvidenceNamespace(ctx, t, ctrl, wide, "overflow")
	_, err := tryInventoryProofStart(t, ctrl, window, overflow, 1, shape)
	require.ErrorIs(t, err, errInventoryScopeLimit)

	target := observedEvidenceNamespace(ctx, t, ctrl, wide, "retained-0")
	run := start(target)
	_, result := inventoryProofRead(t, run, ctrl, window, target, nil)
	run.Close()
	require.Equal(t, inventoryPageAdmission{Admitted: 1}, result, "scope pressure cannot block an existing scope refresh")
}

func TestInventoryProofDelayedFinitePageKeepsNewerDiskIncarnation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		run := inventoryProofStart(t, ctrl, owner, target, 1)
		defer run.Close()

		old := sourceTestRecord(target.Target, "cart", "retired")
		newer := sourceTestRecord(target.Target, "cart", "current")
		peer := sourceTestRecord(target.Target, "worker", "other")
		entered, release := make(chan struct{}), make(chan struct{})
		releaseProvider := sync.OnceFunc(func() { close(release) })
		defer releaseProvider()
		finite := observedEvidenceRead(ctrl, provider.mockProvider, true, func(resourcev2.ReadTarget) (resourcev2.SourcePage, error) {
			close(entered)
			<-release
			return observedEvidencePage(old, peer), nil
		})
		done := make(chan error, 1)
		go func() {
			_, err := finite(ctx, target)
			done <- err
		}()
		deadline := time.NewTimer(time.Second)
		defer deadline.Stop()
		select {
		case <-entered:
		case err := <-done:
			t.Fatalf("finite query exited before provider dispatch: %v", err)
		case <-deadline.C:
			t.Fatal("finite query did not reach the provider")
		}
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return observedEvidencePage(newer), nil
		}
		inventoryProofRead(t, run, ctrl, owner, target, nil)
		releaseProvider()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-deadline.C:
			t.Fatal("finite query did not return after provider release")
		}
		service := NewObservedResourceSearch(ctrl, owner)
		hits := searchObserved(t, service, "cart", ObservedResourceScope{ID: "cart"}).Hits
		require.Len(t, hits, 1)
		provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			require.Equal(t, newer.Reference, req.Reference)
			return newer, nil
		}
		_, err := service.ResolveObservedResource(t.Context(), hits[0].Handle)
		require.NoError(t, err)
		require.Len(t, searchObserved(t, service, "worker", ObservedResourceScope{ID: "worker"}).Hits, 1)
	})
}

func TestInventoryProofStorageErrorKeepsOnlyPassiveEvidence(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	owner := invocation.NewScope(invocation.KindWindow)
	observeActivationRecord(t, ctrl, provider, owner, target, sourceTestRecord(target.Target, "passive", "keep"))
	run := inventoryProofStart(t, ctrl, owner, target, 1)
	defer run.Close()
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		page := observedEvidencePage(sourceTestRecord(target.Target, "disk-only", "first"))
		page.NextCursor = new("next")
		return page, nil
	}
	page, _ := inventoryProofRead(t, run, ctrl, owner, target, nil)
	disk := ctrl.searchObservations.inventory
	require.NoError(t, disk.Close())
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return observedEvidencePage(sourceTestRecord(target.Target, "late", "not-committed")), nil
	}
	_, _, err := ctrl.enumerateInventory(owner.Context(t.Context()), "p1", HostEnumerateRequest{
		TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 16, Cursor: page.NextCursor},
	}, run)
	require.ErrorIs(t, err, errInventoryStorage)
	search := NewObservedResourceSearch(ctrl, owner)
	require.Len(t, searchObserved(t, search, "passive", ObservedResourceScope{ID: "passive"}).Hits, 1)
	for _, id := range [...]string{"disk-only", "late"} {
		require.Empty(t, searchObserved(t, search, id, ObservedResourceScope{ID: id}).Hits)
	}
}

func TestInventoryProofFencesReceiptBeforeAcknowledgement(t *testing.T) {
	for _, reason := range [...]string{"disable", "mutation", "abort"} {
		t.Run(reason, func(t *testing.T) { testInventoryProofAcknowledgement(t, reason) })
	}
}

func testInventoryProofAcknowledgement(t *testing.T, reason string) {
	t.Helper()
	ctrl, _, provider, target := sourceTestFixture(t)
	if reason == "mutation" {
		allowTestDelete(t, ctrl)
	}
	owner := invocation.NewScope(invocation.KindWindow)
	ctx := owner.Context(t.Context())
	passive := sourceTestRecord(target.Target, "independent", "passive")
	observeActivationRecord(t, ctrl, provider, owner, target, passive)
	deleted := sourceTestRecord(target.Target, "doomed-cart", "retired")
	other := sourceTestRecord(target.Target, "other-cart", "current")
	returned, entered, resume := gateInventoryAcknowledgement(t, ctrl, owner.Principal())
	run := inventoryProofStart(t, ctrl, owner, target, 1)
	defer run.Close()
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		page := observedEvidencePage(sourceTestRecord(target.Target, "prior", "previously-acknowledged"))
		page.NextCursor = new("next")
		return page, nil
	}
	first, _ := inventoryProofRead(t, run, ctrl, owner, target, nil)
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		returned.Store(true)
		return observedEvidencePage(deleted, other), nil
	}
	type outcome struct {
		admission inventoryPageAdmission
		err       error
	}
	done := make(chan outcome, 1)
	go func() {
		_, admission, err := ctrl.enumerateInventory(ctx, "p1", HostEnumerateRequest{
			TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 16, Cursor: first.NextCursor},
		}, run)
		done <- outcome{admission: admission, err: err}
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("inventory did not reach the post-commit fence")
	}
	search := NewObservedResourceSearch(ctrl, owner)
	require.Empty(t, searchObserved(t, search, "cart", ObservedResourceScope{}).Hits, "a provisional disk batch must be invisible")
	require.Len(t, searchObserved(t, search, "prior", ObservedResourceScope{ID: "prior"}).Hits, 1, "appending a page must not hide acknowledged rows")
	switch reason {
	case "disable":
		require.True(t, ctrl.setInventorySearchEpoch(owner.Principal(), 1, false))
	case "mutation":
		provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
			return deleted, nil
		}
		_, err := ctrl.Mutate(ctx, "p1", resourcev2.MutationRequest{
			Route: target.Target.Route, Reference: deleted.Reference, Operation: "delete", Input: resourcev2.Value{Kind: "null"},
		})
		require.NoError(t, err)
	case "abort":
		run.Close()
	}
	resume()
	result := <-done
	if reason == "mutation" {
		require.NoError(t, result.err)
		require.Equal(t, inventoryPageAdmission{Admitted: 1, Omitted: 1}, result.admission)
		require.Len(t, searchObserved(t, search, "other-cart", ObservedResourceScope{ID: "other-cart"}).Hits, 1)
	} else {
		require.Error(t, result.err)
		require.Empty(t, searchObserved(t, search, "other-cart", ObservedResourceScope{ID: "other-cart"}).Hits)
	}
	if reason == "abort" {
		fresh := inventoryProofStart(t, ctrl, owner, target, 1)
		defer fresh.Close()
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return observedEvidencePage(sourceTestRecord(target.Target, "fresh-cart", "fresh")), nil
		}
		inventoryProofRead(t, fresh, ctrl, owner, target, nil)
		require.Len(t, searchObserved(t, search, "cart", ObservedResourceScope{}).Hits, 1, "later acknowledgement cannot publish an aborted receipt")
	}
	require.Empty(t, searchObserved(t, search, "doomed-cart", ObservedResourceScope{ID: "doomed-cart"}).Hits)
	require.Len(t, searchObserved(t, search, "independent", ObservedResourceScope{ID: "independent"}).Hits, 1)
}
