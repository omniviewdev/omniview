package namesearch

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func openOwnerBudgetTestDisk(t *testing.T, budget int64) *DiskStore {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "owner-budget-*.db")
	require.NoError(t, err)
	disk, err := OpenDiskStore(file, DiskConfig{MaxBytes: MinDiskBytes, MaxOwnerBytes: budget})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, disk.Close()) })
	return disk
}

func newOwnerBudgetTestPartition(t *testing.T, disk *DiskStore, owner string) uint64 {
	t.Helper()
	id, err := disk.NewPartition(t.Context(), owner)
	require.NoError(t, err)
	return id
}

func TestDiskOwnerBudgetChargesRetiredAndActivePartitions(t *testing.T) {
	t.Parallel()
	const budget = 2*diskPartitionBudget + (64 << 10)
	disk := openOwnerBudgetTestDisk(t, budget)
	first := newOwnerBudgetTestPartition(t, disk, "busy")
	second := newOwnerBudgetTestPartition(t, disk, "busy")
	neighbor := newOwnerBudgetTestPartition(t, disk, "quiet")
	page := diskLongIdentityPage(0, 3, time.Now().Add(time.Hour))

	require.Equal(t, len(page), writeDiskTestPage(t, disk, first, page...).Admitted)
	proof := diskTestIdentity(t, disk, first, page[0].Identity)
	require.True(t, writeDiskTestPage(t, disk, second, page...).OwnerQuota, "a second scope must spend the same budget")
	require.Equal(t, len(page), writeDiskTestPage(t, disk, neighbor, page...).Admitted)
	other := diskTestIdentity(t, disk, neighbor, page[0].Identity)

	require.NoError(t, disk.RetirePartition(t.Context(), first))
	checkDiskHandleAbsent(t, disk, proof.Document.ID)
	require.True(t, writeDiskTestPage(t, disk, second, page...).OwnerQuota, "logical retirement is not physical reclamation")
	require.NoError(t, disk.Prune(t.Context(), time.Now()))
	require.Equal(t, len(page), writeDiskTestPage(t, disk, second, page...).Admitted)
	require.Equal(t, other, diskTestIdentity(t, disk, neighbor, page[0].Identity))
}

func TestDiskOwnerBudgetChargesEmptyPartitions(t *testing.T) {
	t.Parallel()
	disk := openOwnerBudgetTestDisk(t, diskPartitionBudget)
	first := newOwnerBudgetTestPartition(t, disk, "busy")
	_, err := disk.NewPartition(t.Context(), "busy")
	require.ErrorIs(t, err, ErrDiskOwnerQuota)
	_ = newOwnerBudgetTestPartition(t, disk, "quiet")
	require.NoError(t, disk.DropPartition(t.Context(), first))
	next := newOwnerBudgetTestPartition(t, disk, "busy")
	require.NotEqual(t, first, next, "budget reclamation must not reuse a retired partition")
}

func TestDiskOwnerBudgetRollsBackAndRefundsLiveRows(t *testing.T) {
	t.Parallel()
	const budget = diskPartitionBudget + (20 << 10)
	disk := openOwnerBudgetTestDisk(t, budget)
	part := newOwnerBudgetTestPartition(t, disk, "busy")
	deadline := time.Now().Add(time.Hour)
	rows := diskLongIdentityPage(0, 4, deadline)
	original := rows[0]
	require.Equal(t, 1, writeDiskTestPage(t, disk, part, original).Admitted)
	proof := diskTestIdentity(t, disk, part, original.Identity)

	larger := original
	larger.Run++
	larger.Incarnation = strings.Repeat("x", 16<<10)
	larger.Document.Name = "not-committed"
	denied := writeDiskTestPage(t, disk, part, larger)
	require.True(t, denied.OwnerQuota)
	require.False(t, denied.Includes(0))
	require.Equal(t, proof, diskTestIdentity(t, disk, part, original.Identity))
	checkDiskPosting(t, disk, part, larger.Document.Name, false)

	original.Run++
	require.Equal(t, 1, writeDiskTestPage(t, disk, part, original).Admitted, "refresh cannot double-charge the proof")
	refreshed := diskTestIdentity(t, disk, part, original.Identity)
	require.Equal(t, proof.Document.ID, refreshed.Document.ID)
	require.True(t, writeDiskTestPage(t, disk, part, rows[1]).OwnerQuota)
	removed, err := disk.DeleteHandle(t.Context(), refreshed.Document.ID, refreshed.Revision)
	require.NoError(t, err)
	require.True(t, removed)
	require.Equal(t, 1, writeDiskTestPage(t, disk, part, rows[1]).Admitted)

	removed, err = disk.DeleteIdentity(t.Context(), part, rows[1].Identity, &rows[1].Incarnation, false)
	require.NoError(t, err)
	require.True(t, removed)
	require.Equal(t, 1, writeDiskTestPage(t, disk, part, rows[2]).Admitted)
	require.NoError(t, disk.Prune(t.Context(), deadline))
	require.Equal(t, 1, writeDiskTestPage(t, disk, part, rows[3]).Admitted)
}
