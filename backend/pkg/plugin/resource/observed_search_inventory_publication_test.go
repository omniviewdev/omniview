package resource

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Pause after entering the writer gate, but before excluding disk readers on
// platforms that need remapping. This leaves real reads free to check fences.
type inventoryTestWriterContext struct {
	context.Context
	entered chan struct{}
	release chan struct{}
}

func (ctx inventoryTestWriterContext) Err() error {
	close(ctx.entered)
	<-ctx.release
	return ctx.Context.Err()
}

func holdInventoryTestWriter(t *testing.T, disk *namesearch.DiskStore) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	gate := inventoryTestWriterContext{Context: ctx, entered: make(chan struct{}), release: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		_, err := disk.NewPartition(gate, "writer-gate")
		done <- err
	}()
	release := sync.OnceFunc(func() {
		cancel()
		close(gate.release)
		require.ErrorIs(t, awaitInventoryPublication(t, done), context.Canceled)
	})
	t.Cleanup(release)
	awaitInventoryPublication(t, gate.entered)
	return release
}

func awaitInventoryPublication[T any](t *testing.T, done <-chan T) T {
	t.Helper()
	select {
	case result := <-done:
		return result
	case <-time.After(time.Second):
		t.Fatal("inventory publication step did not finish")
		var empty T
		return empty
	}
}

type inventoryPublicationResult struct {
	admission inventoryPageAdmission
	err       error
}

func startInventoryPublicationPage(ctx context.Context, run *inventorySearchRun, ctrl *controller, target ResolvedTarget) <-chan inventoryPublicationResult {
	done := make(chan inventoryPublicationResult, 1)
	go func() {
		_, admission, err := ctrl.enumerateInventory(ctx, "p1", HostEnumerateRequest{
			TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 16, Cursor: nil},
		}, run)
		done <- inventoryPublicationResult{admission: admission, err: err}
	}()
	return done
}

func addInventoryPublicationReport(ctx context.Context, t *testing.T, ctrl *controller) (*EstateInventory, func()) {
	t.Helper()
	useInventoryTestDisk(t, ctrl)
	inv := ctrl.ConfigureEstateInventory(func(string) []EstateInventoryRule { return []EstateInventoryRule{} })
	detach, err := inv.Attach(ctx)
	require.NoError(t, err)
	t.Cleanup(detach)
	return inv, detach
}

func TestInventoryPublicationPendingReplacementFencesFinitePage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		run := inventoryProofStart(t, ctrl, owner, target, 1)
		defer run.Close()
		old := sourceTestRecord(target.Target, "cart", "retired")
		newer := sourceTestRecord(target.Target, "cart", "current")
		peer := sourceTestRecord(target.Target, "worker", "other")
		finiteEntered, finiteRelease := make(chan struct{}), make(chan struct{})
		probed, publish := make(chan struct{}), make(chan struct{})
		committed, acknowledge := make(chan struct{}), make(chan struct{})
		releaseFinite := sync.OnceFunc(func() { close(finiteRelease) })
		publishFinite := sync.OnceFunc(func() { close(publish) })
		acknowledgeInventory := sync.OnceFunc(func() { close(acknowledge) })
		defer releaseFinite()
		defer publishFinite()
		defer acknowledgeInventory()
		var finiteReturned, inventoryReturned atomic.Bool
		var finiteChecks, inventoryChecks atomic.Int32
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
			switch {
			case operation == "resource.NativeQuery" && finiteReturned.Load() && finiteChecks.Add(1) == 2:
				close(probed)
				<-publish
			case operation == inventoryAttachOperation && inventoryReturned.Load() && inventoryChecks.Add(1) == 2:
				close(committed)
				<-acknowledge
			}
			return nil
		}))
		finite := observedEvidenceRead(ctrl, provider.mockProvider, true, func(resourcev2.ReadTarget) (resourcev2.SourcePage, error) {
			close(finiteEntered)
			<-finiteRelease
			finiteReturned.Store(true)
			return observedEvidencePage(old, peer), nil
		})
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			inventoryReturned.Store(true)
			return observedEvidencePage(newer), nil
		}
		finiteDone := make(chan error, 1)
		go func() {
			_, err := finite(ctx, target)
			finiteDone <- err
		}()
		awaitInventoryPublication(t, finiteEntered)
		releaseWriter := holdInventoryTestWriter(t, run.scope.disk)
		defer releaseWriter()
		inventoryDone := startInventoryPublicationPage(ctx, run, ctrl, target)
		synctest.Wait()
		releaseFinite()
		awaitInventoryPublication(t, probed)
		releaseWriter()
		awaitInventoryPublication(t, committed)
		publishFinite()
		require.NoError(t, awaitInventoryPublication(t, finiteDone))
		search := NewObservedResourceSearch(ctrl, owner)
		require.Empty(t, searchObserved(t, search, "cart", ObservedResourceScope{ID: "cart"}).Hits)
		require.Len(t, searchObserved(t, search, "worker", ObservedResourceScope{ID: "worker"}).Hits, 1)
		acknowledgeInventory()
		result := awaitInventoryPublication(t, inventoryDone)
		require.NoError(t, result.err)
		require.Equal(t, inventoryPageAdmission{Admitted: 1}, result.admission)
		hits := searchObserved(t, search, "cart", ObservedResourceScope{ID: "cart"}).Hits
		require.Len(t, hits, 1)
		provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			require.Equal(t, newer.Reference, req.Reference)
			return newer, nil
		}
		_, err := search.ResolveObservedResource(t.Context(), hits[0].Handle)
		require.NoError(t, err)
	})
}

func TestInventoryPublicationMutationDoesNotBlockSearchOrReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		allowTestDelete(t, ctrl)
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		inv, detach := addInventoryPublicationReport(ctx, t, ctrl)
		run := inventoryProofStart(t, ctrl, owner, target, 1)
		defer run.Close()
		doomed := sourceTestRecord(target.Target, "doomed", "retired")
		peer := sourceTestRecord(target.Target, "peer", "retained")
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return observedEvidencePage(doomed, peer), nil
		}
		inventoryProofRead(t, run, ctrl, owner, target, nil)
		search := NewObservedResourceSearch(ctrl, owner)
		hit := searchObserved(t, search, "doomed", ObservedResourceScope{ID: "doomed"}).Hits
		require.Len(t, hit, 1)
		var getCalls atomic.Int32
		provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
			getCalls.Add(1)
			return doomed, nil
		}
		provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) { return doomed, nil }
		release := holdInventoryTestWriter(t, run.scope.disk)
		defer release()
		done := make(chan error, 1)
		go func() { done <- deleteInventoryPublicationRecord(ctx, ctrl, target, doomed) }()
		synctest.Wait()
		require.Empty(t, done)
		require.Empty(t, searchObserved(t, search, "doomed", ObservedResourceScope{ID: "doomed"}).Hits)
		require.Len(t, searchObserved(t, search, "peer", ObservedResourceScope{ID: "peer"}).Hits, 1)
		require.Equal(t, 1, inv.Report().Retained)
		_, err := search.ResolveObservedResource(t.Context(), hit[0].Handle)
		require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
		require.Zero(t, getCalls.Load(), "a fenced receipt must not dispatch Get")
		detach()
		require.Empty(t, searchObserved(t, search, "peer", ObservedResourceScope{ID: "peer"}).Hits)
		require.Zero(t, inv.Report().Retained)
		release()
		require.NoError(t, awaitInventoryPublication(t, done))
	})
}

func TestInventoryPublicationWatchFramesDoNotWaitForDeletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		_, stream, closeView := observedEvidenceView(ctx, t, ctrl, provider, target)
		defer closeView()
		observedEvidenceSnapshot(stream)
		run := inventoryProofStart(t, ctrl, owner, target, 1)
		defer run.Close()
		doomed := sourceTestRecord(target.Target, "doomed", "retired")
		peer := observedEvidenceMember(sourceTestRecord(target.Target, "peer", "current"), "Watch neighbor")
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return observedEvidencePage(doomed), nil
		}
		inventoryProofRead(t, run, ctrl, owner, target, nil)
		release := holdInventoryTestWriter(t, run.scope.disk)
		defer release()
		observedEvidenceRemoves(stream, doomed)
		sourceSend(stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{
			Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &peer}},
		}})
		synctest.Wait()
		search := NewObservedResourceSearch(ctrl, owner)
		require.Empty(t, searchObserved(t, search, "doomed", ObservedResourceScope{ID: "doomed"}).Hits)
		hits := searchObserved(t, search, "watch neighbor", ObservedResourceScope{ID: "peer"}).Hits
		require.Len(t, hits, 1, "later frames must publish before the disk writer is released")
		require.Equal(t, "Watch neighbor", hits[0].Name)
		release()
		synctest.Wait()
		require.Equal(t, inventoryRetainedCoverage{Partial: true}, run.ScopeCoverage())
	})
}

func deleteInventoryPublicationRecord(ctx context.Context, ctrl *controller, target ResolvedTarget, record resourcev2.Record) error {
	_, err := ctrl.Mutate(ctx, "p1", resourcev2.MutationRequest{
		Route: target.Target.Route, Reference: record.Reference, Operation: "delete", Input: resourcev2.Value{Kind: "null"},
	})
	return err
}

func TestInventoryPublicationAllocationDoesNotBlockEpochRetirement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner, pending := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
		inv, _ := addInventoryPublicationReport(owner.Context(t.Context()), t, ctrl)
		run := inventoryProofStart(t, ctrl, owner, target, 1)
		defer run.Close()
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return observedEvidencePage(sourceTestRecord(target.Target, "neighbor", "retained")), nil
		}
		inventoryProofRead(t, run, ctrl, owner, target, nil)
		require.True(t, ctrl.setInventorySearchEpoch(pending.Principal(), 1, true))
		key := run.scope.key
		ctrl.pluginsMu.RLock()
		generation := ctrl.plugins[key.pluginID]
		ctrl.pluginsMu.RUnlock()
		admission := catalogAdmission{generation: generation, epoch: sourceEpochSnapshot{Connection: key.connectionID, Epoch: key.epoch}}
		release := holdInventoryTestWriter(t, run.scope.disk)
		defer release()
		done := make(chan error, 1)
		go func() {
			fresh, err := ctrl.beginInventorySearch(pending.Context(t.Context()), key.pluginID, target.Target, admission, key.catalog, key.kindName, 1, nil, run.scope.shape)
			if fresh != nil {
				fresh.Close()
			}
			done <- err
		}()
		synctest.Wait()
		require.Empty(t, done)
		search := NewObservedResourceSearch(ctrl, owner)
		require.Len(t, searchObserved(t, search, "neighbor", ObservedResourceScope{ID: "neighbor"}).Hits, 1)
		require.Equal(t, 1, inv.Report().Retained)
		require.True(t, ctrl.setInventorySearchEpoch(pending.Principal(), 1, false))
		release()
		require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(awaitInventoryPublication(t, done)))
		synctest.Wait()
		require.Equal(t, 1, inv.Report().Retained)
		st := &ctrl.searchObservations
		st.mu.Lock()
		allocating, retiring := st.inventoryAllocating, st.inventoryRetiring
		st.mu.Unlock()
		require.Zero(t, allocating+retiring, "the unused partition must not consume scope quota")
	})
}

func TestInventoryPublicationReauthorizesAfterContradictionCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		inv, _ := addInventoryPublicationReport(ctx, t, ctrl)
		doomed := sourceTestRecord(target.Target, "doomed", "removed")
		peer := sourceTestRecord(target.Target, "peer", "provisional")
		observeActivationRecord(t, ctrl, provider, owner, target, doomed)
		search := NewObservedResourceSearch(ctrl, owner)
		hits := searchObserved(t, search, "doomed", ObservedResourceScope{ID: "doomed"}).Hits
		require.Len(t, hits, 1)
		entered, release := make(chan struct{}), make(chan struct{})
		resume := sync.OnceFunc(func() { close(release) })
		defer resume()
		var returned, denied atomic.Bool
		var checks atomic.Int32
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
			if operation == inventoryAttachOperation {
				if denied.Load() {
					return errors.New("inventory authorization was withdrawn")
				}
				if returned.Load() && checks.Add(1) == 2 {
					close(entered)
					<-release
				}
			}
			return nil
		}))
		run := inventoryProofStart(t, ctrl, owner, target, 1)
		defer run.Close()
		provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			returned.Store(true)
			return observedEvidencePage(doomed, peer), nil
		}
		provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
			return resourcev2.Record{}, resourcev2.NewError("NOT_FOUND", "Resource no longer exists.")
		}
		done := startInventoryPublicationPage(ctx, run, ctrl, target)
		awaitInventoryPublication(t, entered)
		releaseWriter := holdInventoryTestWriter(t, run.scope.disk)
		defer releaseWriter()
		_, err := search.ResolveObservedResource(t.Context(), hits[0].Handle)
		require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
		resume()
		synctest.Wait()
		require.Empty(t, done)
		require.Empty(t, searchObserved(t, search, "peer", ObservedResourceScope{ID: "peer"}).Hits)
		require.Zero(t, inv.Report().Retained)
		denied.Store(true)
		releaseWriter()
		result := awaitInventoryPublication(t, done)
		var app *apperror.AppError
		require.ErrorAs(t, result.err, &app)
		require.Equal(t, "FORBIDDEN", app.Code)
		denied.Store(false)
		require.Empty(t, searchObserved(t, search, "peer", ObservedResourceScope{ID: "peer"}).Hits)
		require.Zero(t, inv.Report().Retained)
	})
}

func TestInventoryPublicationRecountsAfterEarlierDelete(t *testing.T) {
	for _, keep := range []bool{false, true} {
		label := "empty"
		if keep {
			label = "retains-peer"
		}
		t.Run(label, func(t *testing.T) { testInventoryPublicationRecount(t, keep) })
	}
}

func testInventoryPublicationRecount(t *testing.T, keep bool) {
	t.Helper()
	ctrl, _, provider, target := sourceTestFixture(t)
	allowTestDelete(t, ctrl)
	owner := invocation.NewScope(invocation.KindWindow)
	ctx := owner.Context(t.Context())
	inv, _ := addInventoryPublicationReport(ctx, t, ctrl)
	doomed := sourceTestRecord(target.Target, "doomed", "retired")
	rows := []resourcev2.Record{doomed}
	if keep {
		rows = append(rows, sourceTestRecord(target.Target, "peer", "retained"))
	}
	returned, entered, resume := gateInventoryAcknowledgement(t, ctrl, owner.Principal())
	run := inventoryProofStart(t, ctrl, owner, target, 1)
	defer run.Close()
	provider.EnumerateFunc = func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		returned.Store(true)
		return observedEvidencePage(rows...), nil
	}
	provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) { return doomed, nil }
	done := startInventoryPublicationPage(ctx, run, ctrl, target)
	awaitInventoryPublication(t, entered)
	require.NoError(t, deleteInventoryPublicationRecord(ctx, ctrl, target, doomed))
	resume()
	result := awaitInventoryPublication(t, done)
	require.NoError(t, result.err)
	require.Equal(t, inventoryPageAdmission{Admitted: uint64(len(rows) - 1), Omitted: 1}, result.admission)
	run.Close()
	st := &ctrl.searchObservations
	st.mu.Lock()
	scopeCount := st.inventoryScopeCount
	st.mu.Unlock()
	require.Equal(t, len(rows)-1, scopeCount, "an empty partial scope must release its quota, but not one with retained rows")
	require.Equal(t, len(rows)-1, inv.Report().Retained)
}

func TestInventoryPublicationQuotaStopsMixedCursor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "quota")
		require.NoError(t, ctrl.CloseEstateSearch())
		file, err := os.OpenFile(filepath.Join(t.TempDir(), "inventory.db"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		require.NoError(t, err)
		// Allow one empty partition but leave no budget for even one row.
		require.NoError(t, ctrl.ConfigureEstateSearch(file, EstateSearchOptions{MaxDiskBytes: MinEstateDiskBytes, MaxOwnerBytes: 24 << 10}))
		t.Cleanup(func() { require.NoError(t, ctrl.CloseEstateSearch()) })
		estateTestStart(t, ctrl, "quota")
		var calls atomic.Int32
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			calls.Add(1)
			page := estateTestPage(req, "unverifiable", new("mixed"))
			page.Records[0].Reference.Incarnation = nil
			if req.Cursor != nil {
				page.Records = append(page.Records, estateTestPage(req, "writable", nil).Records[0])
				page.NextCursor = new("must-not-fetch")
			}
			return page, nil
		}
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()))
		owner := invocation.NewScope(invocation.KindWindow)
		_, err = inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		report := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Partial == 1 && r.Running+r.Pending == 0 })
		require.EqualValues(t, 2, calls.Load(), "continue a non-quota omission, then stop at the mixed quota page")
		require.EqualValues(t, 2, report.Pages)
		require.EqualValues(t, 3, report.Omitted)
		require.EqualValues(t, 1, report.Saturations)
		require.Zero(t, report.Retained)
	})
}
