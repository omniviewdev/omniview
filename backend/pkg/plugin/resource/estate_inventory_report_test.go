package resource

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestEstateInventoryReportExcludesPendingExactMiss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		estateTestStart(t, ctrl, "route")
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return observedEvidencePage(sourceTestRecord(req.Target, "missing-cart", "gone"), sourceTestRecord(req.Target, "other-cart", "retained")), nil
		}
		provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
			return resourcev2.Record{}, resourcev2.NewError("NOT_FOUND", "The selected instance is missing.")
		}
		owner := invocation.NewScope(invocation.KindWindow)
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()))
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		initial := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 1 })
		require.Equal(t, 2, initial.Retained)
		service := NewObservedResourceSearch(ctrl, owner)
		hits := searchObserved(t, service, "missing-cart", ObservedResourceScope{ID: "missing-cart"}).Hits
		require.Len(t, hits, 1)

		disk := ctrl.searchObservations.inventory
		writer := &observedHeldDiskWriter{Context: t.Context(), entered: make(chan struct{}), release: make(chan struct{})}
		release := sync.OnceFunc(func() { close(writer.release) })
		defer release()
		writerDone := make(chan error, 1)
		go func() {
			_, writeErr := disk.NewPartition(writer, t.Name())
			writerDone <- writeErr
		}()
		select {
		case <-writer.entered:
		case writeErr := <-writerDone:
			t.Fatalf("writer returned before holding the gate: %v", writeErr)
		case <-time.After(time.Second):
			t.Fatal("writer did not hold the disk gate")
		}

		_, err = service.ResolveObservedResource(t.Context(), hits[0].Handle)
		require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
		pending := inv.Report()
		require.Equal(t, 1, pending.Retained)
		require.Equal(t, 1, pending.Partial)
		release()
		require.NoError(t, <-writerDone)
	})
}

func TestEstateInventoryReportMatchesPendingRejectionsOnce(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	useInventoryTestDisk(t, ctrl)
	disk := ctrl.searchObservations.inventory
	partition, err := disk.NewPartition(t.Context(), t.Name())
	require.NoError(t, err)
	admission, err := disk.WritePage(t.Context(), partition, []namesearch.DiskRow{{
		Document: namesearch.Document{Name: "cart", StableKey: "cart", Plugin: "p1", Connection: "route", Kind: "native::Pod"},
		Identity: "cart", Incarnation: "current", Run: 2, ExpiresAt: time.Now().Add(time.Minute),
	}})
	require.NoError(t, err)
	require.Equal(t, 1, admission.Admitted)
	require.NoError(t, disk.View(t.Context(), func(read *namesearch.DiskRead) error {
		row, found, readErr := read.Identity(partition, "cart")
		require.NoError(t, readErr)
		require.True(t, found)
		receipt := diskReceiptProof(partition, row.Document.ID, row.Revision)
		exact := inventoryMemberDeletion{incarnation: &row.Incarnation, throughRun: row.Run}
		olderRun, otherIncarnation, otherRevision := exact, exact, receipt
		olderRun.throughRun--
		otherIncarnation.incarnation = new("previous")
		otherRevision.revision++
		for _, tc := range []struct {
			name      string
			proofs    []observedDiskProof
			deletions []inventoryMemberDeletion
			retained  int
		}{
			{name: "exact and receipt overlap", proofs: []observedDiskProof{receipt}, deletions: []inventoryMemberDeletion{exact}, retained: 0},
			{name: "matching receipt", proofs: []observedDiskProof{receipt}, retained: 0},
			{name: "matching deletion without a receipt", deletions: []inventoryMemberDeletion{exact}, retained: 0},
			{name: "older run", deletions: []inventoryMemberDeletion{olderRun}, retained: 1},
			{name: "different incarnation", deletions: []inventoryMemberDeletion{otherIncarnation}, retained: 1},
			{name: "different receipt revision", proofs: []observedDiskProof{otherRevision}, retained: 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				scope := estateInventoryReportScope{id: partition, revision: admission.Revision, rejected: estateInventoryReportRejections{proofs: tc.proofs}}
				if len(tc.deletions) != 0 {
					scope.rejected.deletions = inventoryMemberDeletions{row.Identity: tc.deletions}
				}
				count, countErr := scope.count(read)
				require.NoError(t, countErr)
				require.Equal(t, tc.retained, count)
			})
		}
		return nil
	}))
}
