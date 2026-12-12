package namesearch

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"
)

func openTestDisk(t testing.TB) (*DiskStore, string) {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "estate-")
	require.NoError(t, err)
	path := file.Name()
	disk, err := OpenDiskStore(file, DiskConfig{MaxBytes: MinDiskBytes, MaxOwnerBytes: 0})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, disk.Close()) })
	return disk, path
}

func openSmallQuotaTestDisk(t *testing.T) (*DiskStore, string) {
	t.Helper()
	disk, path := openTestDisk(t)
	// Leave the production configuration minimum and owner quota alone.
	// Lower the physical write limits before handing the store to the test.
	const limit = 256 << 10
	disk.hardLimit = limit
	disk.appendLimit = limit - limit/diskReserveDivisor
	return disk, path
}

func diskTestPartition(t testing.TB, disk *DiskStore) uint64 {
	t.Helper()
	id, err := disk.NewPartition(t.Context(), t.Name())
	require.NoError(t, err)
	return id
}

func testDiskDocument(name string, run uint64, expires time.Time) DiskRow {
	return DiskRow{
		Document: Document{Name: name, StableKey: name, Plugin: "p", Connection: "c", Kind: "type", Namespace: "scope"},
		Identity: name, Incarnation: "incarnation-1", Run: run, ExpiresAt: expires,
	}
}

func writeDiskTestPage(t testing.TB, disk *DiskStore, partition uint64, rows ...DiskRow) DiskAdmission {
	t.Helper()
	report, err := disk.WritePage(t.Context(), partition, rows)
	require.NoError(t, err)
	return report
}

func diskTestIdentity(t testing.TB, disk *DiskStore, partition uint64, identity string) DiskRow {
	t.Helper()
	var got DiskRow
	require.NoError(t, disk.View(t.Context(), func(r *DiskRead) error {
		row, found, err := r.Identity(partition, identity)
		require.NoError(t, err)
		require.True(t, found, "identity %q", identity)
		got = row
		return nil
	}))
	return got
}

func checkDiskPosting(t testing.TB, disk *DiskStore, partition uint64, term string, present bool) {
	t.Helper()
	group := diskTextKey(diskTermGroup, term)
	require.NoError(t, disk.View(t.Context(), func(r *DiskRead) error {
		found := false
		require.True(t, r.Scan(partition, group, func(_ []byte, suffix []byte, rowID uint64) bool {
			require.True(t, r.Has(partition, group, suffix))
			_, ok, err := r.Row(partition, rowID)
			require.NoError(t, err)
			require.True(t, ok)
			found = true
			return true
		}))
		require.Equal(t, present, found, "posting %q", term)
		return nil
	}))
}

func TestDiskStoreRefreshAndConditionalDelete(t *testing.T) {
	t.Parallel()
	disk, _ := openTestDisk(t)
	partition := diskTestPartition(t, disk)
	deadline := time.Now().Add(time.Hour)
	row := testDiskDocument("cart-blue", 1, deadline)
	first := writeDiskTestPage(t, disk, partition, row)
	require.Equal(t, 1, first.Retained)
	initial := diskTestIdentity(t, disk, partition, row.Identity)
	checkDiskPosting(t, disk, partition, "blue", true)

	row.Run++
	row.Document.Name = "cart-green"
	row.Document.Aliases.Kind = "cart"
	second := writeDiskTestPage(t, disk, partition, row)
	require.Equal(t, 1, second.RunRetained)
	require.False(t, second.Replaced)
	latest := diskTestIdentity(t, disk, partition, row.Identity)
	require.Equal(t, initial.Document.ID, latest.Document.ID)
	require.Greater(t, latest.Revision, initial.Revision)
	require.Equal(t, "cart", latest.Document.Aliases.Kind)
	require.Equal(t, latest.Revision, second.Revision)
	checkDiskPosting(t, disk, partition, "blue", false)
	checkDiskPosting(t, disk, partition, "green", true)

	deleted, err := disk.DeleteHandle(t.Context(), initial.Document.ID, initial.Revision)
	require.NoError(t, err)
	require.False(t, deleted, "a stale miss cannot revoke the refresh")
	row.Incarnation = "incarnation-2"
	conflict := writeDiskTestPage(t, disk, partition, row)
	require.Equal(t, 1, conflict.Omitted, "the same run cannot replace an incarnation")
	row.Run++
	replaced := writeDiskTestPage(t, disk, partition, row)
	require.True(t, replaced.Replaced)
	checkDiskHandleAbsent(t, disk, initial.Document.ID)
	newest := diskTestIdentity(t, disk, partition, row.Identity)
	require.NotEqual(t, latest.Document.ID, newest.Document.ID)

	deleted, err = disk.DeleteIdentity(t.Context(), partition, row.Identity, &row.Incarnation, true)
	require.NoError(t, err)
	require.False(t, deleted, "a replacement notice for this incarnation is not a deletion")
	deleted, err = disk.DeleteIdentity(t.Context(), partition, row.Identity, &row.Incarnation, false)
	require.NoError(t, err)
	require.True(t, deleted)
	checkDiskPosting(t, disk, partition, "green", false)
	writeDiskTestPage(t, disk, partition, row)
	checkDiskHandleAbsent(t, disk, newest.Document.ID)
}

func checkDiskHandleAbsent(t testing.TB, disk *DiskStore, handle string) {
	t.Helper()
	require.NoError(t, disk.View(t.Context(), func(r *DiskRead) error {
		_, _, _, found, err := r.Handle(handle)
		require.NoError(t, err)
		require.False(t, found)
		return nil
	}))
}

func TestDiskStoreExpiryAndPartitionRetirement(t *testing.T) {
	t.Parallel()
	disk, _ := openTestDisk(t)
	first := diskTestPartition(t, disk)
	second := diskTestPartition(t, disk)
	now := time.Now()
	ending := testDiskDocument("short", 1, now.Add(time.Hour))
	lasting := testDiskDocument("long", 2, now.Add(2*time.Hour))
	writeDiskTestPage(t, disk, first, ending, lasting)
	writeDiskTestPage(t, disk, second, ending)
	initial := diskTestIdentity(t, disk, first, ending.Identity)
	other := diskTestIdentity(t, disk, second, ending.Identity)

	require.NoError(t, disk.View(t.Context(), func(r *DiskRead) error {
		r.now = ending.ExpiresAt
		_, _, _, found, err := r.Handle(initial.Document.ID)
		require.NoError(t, err)
		require.False(t, found, "expiry hides rows before physical reclaim")
		count, err := r.Coverage(first, 0)
		require.NoError(t, err)
		require.Equal(t, 1, count)
		count, err = r.Coverage(first, ending.Run)
		require.NoError(t, err)
		require.Zero(t, count)
		return nil
	}))

	require.NoError(t, disk.RetirePartition(t.Context(), second))
	checkDiskHandleAbsent(t, disk, other.Document.ID)
	_, err := disk.WritePage(t.Context(), second, []DiskRow{lasting})
	require.ErrorIs(t, err, ErrDiskPartition)
	require.NoError(t, disk.Prune(t.Context(), ending.ExpiresAt))
	checkDiskPosting(t, disk, first, "short", false)
	checkDiskPosting(t, disk, first, "long", true)
	checkDiskHandleAbsent(t, disk, initial.Document.ID)
}

func diskLongIdentityPage(start, n int, deadline time.Time) []DiskRow {
	const proofBytes = 4000
	identity := strings.Repeat("route/", proofBytes/len("route/"))
	incarnation := strings.Repeat("i", proofBytes)
	rows := make([]DiskRow, n)
	for i := range rows {
		rows[i] = testDiskDocument(fmt.Sprintf("entry-%06d", start+i), 1, deadline)
		rows[i].Identity = identity + rows[i].Document.Name
		rows[i].Incarnation = incarnation
	}
	return rows
}

func TestDiskStoreQuotaRollsBackAndDropMakesRoom(t *testing.T) {
	t.Parallel()
	disk, path := openSmallQuotaTestDisk(t)
	checkDiskStoreQuotaRollback(t, disk, path, 4, 12)
}

func checkDiskStoreQuotaRollback(t testing.TB, disk *DiskStore, path string, pageRows, attempts int) {
	t.Helper()
	kept, bulk := diskTestPartition(t, disk), diskTestPartition(t, disk)
	deadline := time.Now().Add(time.Hour)
	anchor := testDiskDocument("anchor", 1, deadline)
	writeDiskTestPage(t, disk, bulk, anchor)
	baseline := diskTestIdentity(t, disk, bulk, anchor.Identity)

	var rejected []DiskRow
	for i := range attempts {
		page := diskLongIdentityPage(i*pageRows, pageRows, deadline)
		report := writeDiskTestPage(t, disk, bulk, page...)
		if report.Quota {
			rejected = page
			break
		}
		require.Equal(t, len(page), report.Admitted)
	}
	require.NotEmpty(t, rejected, "the on-disk cap must refuse more pages")
	anchor.Document.Name = "withdrawn"
	rejected = append([]DiskRow{anchor}, rejected...)
	report := writeDiskTestPage(t, disk, bulk, rejected...)
	require.True(t, report.Quota)
	require.Zero(t, report.Admitted)
	require.Equal(t, len(rejected), report.Omitted)
	require.False(t, report.Includes(0))
	require.Zero(t, report.Revision)
	checkDiskPosting(t, disk, bulk, "withdrawn", false)
	checkDiskPosting(t, disk, bulk, "anchor", true)
	preserved := diskTestIdentity(t, disk, bulk, anchor.Identity)
	require.Equal(t, baseline.Document, preserved.Document)
	require.Equal(t, baseline.Revision, preserved.Revision)

	require.NoError(t, disk.DropPartition(t.Context(), bulk))
	checkDiskHandleAbsent(t, disk, baseline.Document.ID)
	report = writeDiskTestPage(t, disk, kept, rejected...)
	require.Equal(t, len(rejected), report.Admitted)
	require.True(t, report.Includes(0))
	checkDiskSize(t, disk, path)
}

func TestDiskStoreChurnAtQuotaReclaimsSpaceForLaterPartitions(t *testing.T) {
	t.Parallel()
	disk, path := openSmallQuotaTestDisk(t)
	checkDiskStoreQuotaChurn(t, disk, path, 4, 16, 4)
}

func checkDiskStoreQuotaChurn(t testing.TB, disk *DiskStore, path string, pageRows, attempts, pressureRows int) {
	t.Helper()
	first, second, kept := diskTestPartition(t, disk), diskTestPartition(t, disk), diskTestPartition(t, disk)
	deadline := time.Now().Add(time.Hour)
	firstRow := testDiskDocument("first", 1, deadline)
	secondRow := testDiskDocument("second", 1, deadline)
	keptRow := testDiskDocument("kept", 1, deadline)
	writeDiskTestPage(t, disk, first, firstRow)
	writeDiskTestPage(t, disk, second, secondRow)
	writeDiskTestPage(t, disk, kept, keptRow)
	firstProof := diskTestIdentity(t, disk, first, firstRow.Identity)
	secondProof := diskTestIdentity(t, disk, second, secondRow.Identity)
	keptProof := diskTestIdentity(t, disk, kept, keptRow.Identity)
	var pressure []DiskRow
	if disk.access == nil {
		// Remap-free platforms can overlap writers and multiple snapshots.
		const pressureIDs = 20_000
		pressure = diskLongIdentityPage(pressureIDs, pressureRows, deadline)
		require.Equal(t, len(pressure), writeDiskTestPage(t, disk, second, pressure...).Admitted)
	}

	initial := fillDiskForChurn(t, disk, deadline, 0, pageRows, attempts, first, second, kept)
	require.Positive(t, initial)
	before := diskTestFileSize(t, path)
	require.NoError(t, disk.RetirePartition(t.Context(), first))
	checkDiskHandleAbsent(t, disk, firstProof.Document.ID)
	if len(pressure) != 0 {
		pinDiskMaintenanceAtHardLimit(t, disk, path, second, pressure, firstProof.Document.ID)
	}
	require.NoError(t, disk.DropPartition(t.Context(), first))
	after := diskTestFileSize(t, path)
	t.Logf("file bytes at append quota=%d, after cleanup=%d, append limit=%d", before, after, disk.appendLimit)
	checkDiskSize(t, disk, path)

	const nextPhase = 100_000
	reused := fillDiskForChurn(t, disk, deadline, nextPhase, pageRows, attempts, second)
	require.Positive(t, reused, "reclaimed pages must admit new identities")
	t.Logf("reused %d rows, file bytes after refill=%d", reused, diskTestFileSize(t, path))
	checkDiskSize(t, disk, path)
	retireDiskForChurn(t, disk, second, secondProof.Document.ID)
	require.Equal(t, keptProof, diskTestIdentity(t, disk, kept, keptRow.Identity))

	recovered := diskTestPartition(t, disk)
	report := writeDiskTestPage(t, disk, recovered, secondRow)
	require.Equal(t, 1, report.Admitted)
	checkDiskHandleAbsent(t, disk, secondProof.Document.ID)
	checkDiskSize(t, disk, path)
}

func fillDiskForChurn(t testing.TB, disk *DiskStore, deadline time.Time, start, pageRows, attempts int, partitions ...uint64) int {
	t.Helper()
	added, size := 0, pageRows
	for i := range attempts {
		rows := diskLongIdentityPage(start+i*pageRows, size, deadline)
		report := writeDiskTestPage(t, disk, partitions[i%len(partitions)], rows...)
		if report.Quota {
			if size == 1 {
				return added
			}
			size /= diskCleanupShrink
			continue
		}
		require.Equal(t, size, report.Admitted)
		added += report.Admitted
	}
	t.Fatal("churn workload did not reach the file quota")
	return 0
}

func pinDiskMaintenanceAtHardLimit(t testing.TB, disk *DiskStore, path string, partition uint64, pressure []DiskRow, retiredHandle string) {
	t.Helper()
	// Keep a reader at each committed mutation. This pins both the old
	// partitions and the intermediate pages copied by subsequent writes.
	snapshots := make([]*bolt.Tx, 0, len(pressure))
	defer func() {
		for _, snap := range snapshots {
			require.NoError(t, snap.Rollback())
		}
	}()
	for i := range pressure {
		snapshot, err := disk.db.Begin(false)
		require.NoError(t, err)
		snapshots = append(snapshots, snapshot)
		deleted, deleteErr := disk.DeleteIdentity(t.Context(), partition, pressure[i].Identity, nil, false)
		if deleteErr == nil {
			require.True(t, deleted)
			continue
		}
		require.ErrorIs(t, deleteErr, ErrDiskQuota)
		require.False(t, deleted)
		diskTestIdentity(t, disk, partition, pressure[i].Identity)
		hardCapMargin := min(1<<20, disk.hardLimit-disk.appendLimit)
		size := diskTestFileSize(t, path)
		t.Logf("file bytes during pinned maintenance quota=%d, hard limit=%d", size, disk.hardLimit)
		require.GreaterOrEqual(t, size, int64(disk.hardLimit-hardCapMargin))
		checkDiskSize(t, disk, path)
		if pruneErr := disk.Prune(t.Context(), time.Now()); pruneErr != nil {
			t.Logf("retired partition cleanup deferred until readers release: %v", pruneErr)
			require.ErrorIs(t, pruneErr, ErrDiskQuota)
		}
		checkDiskHandleAbsent(t, disk, retiredHandle)
		return
	}
	t.Fatal("snapshot-pinned maintenance did not reach the hard file quota")
}

func retireDiskForChurn(t testing.TB, disk *DiskStore, partition uint64, handle string) {
	t.Helper()
	if disk.access == nil {
		// A read started before retirement pins old pages. On platforms
		// that remap, the admission gate excludes this overlap.
		func() {
			snapshot, err := disk.db.Begin(false)
			require.NoError(t, err)
			defer func() { require.NoError(t, snapshot.Rollback()) }()
			if dropErr := disk.DropPartition(t.Context(), partition); dropErr != nil {
				require.ErrorIs(t, dropErr, ErrDiskQuota)
			}
		}()
	}
	// A quota-blocked cleanup can resume once the old snapshot releases.
	require.NoError(t, disk.DropPartition(t.Context(), partition))
	checkDiskHandleAbsent(t, disk, handle)
}

func checkDiskSize(t testing.TB, disk *DiskStore, path string) {
	t.Helper()
	require.LessOrEqual(t, diskTestFileSize(t, path), int64(disk.hardLimit))
}

func diskTestFileSize(t testing.TB, path string) int64 {
	t.Helper()
	stat, err := os.Stat(path)
	require.NoError(t, err)
	return stat.Size()
}

func TestDiskStoreRepeatedPageRewritesReusePhysicalSpace(t *testing.T) {
	t.Parallel()
	disk, path := openSmallQuotaTestDisk(t)
	checkDiskStorePageRewrites(t, disk, path, 4, 8)
}

func checkDiskStorePageRewrites(t testing.TB, disk *DiskStore, path string, pageRows, rewrites int) {
	t.Helper()
	partition := diskTestPartition(t, disk)
	deadline := time.Now().Add(time.Hour)
	rows := diskLongIdentityPage(0, pageRows, deadline)
	writeDiskTestPage(t, disk, partition, rows...)
	original := diskTestIdentity(t, disk, partition, rows[0].Identity)
	for i := range rewrites {
		for j := range rows {
			rows[j].Run++
			rows[j].ExpiresAt = deadline.Add(time.Duration(i+1) * time.Second)
		}
		report := writeDiskTestPage(t, disk, partition, rows...)
		require.Equal(t, len(rows), report.Admitted)
		require.Equal(t, len(rows), report.Retained)
		checkDiskSize(t, disk, path)
	}
	last := diskTestIdentity(t, disk, partition, rows[0].Identity)
	require.Equal(t, original.Document.ID, last.Document.ID)
	require.Greater(t, last.Revision, original.Revision)
}

// BenchmarkDiskStoreQuota runs the production-minimum capacity and churn
// workloads. Run with -benchtime=1x to start each trial with an empty store.
func BenchmarkDiskStoreQuota(b *testing.B) {
	b.Run("rollback", func(b *testing.B) {
		disk, path := openQuotaBenchmark(b)
		checkDiskStoreQuotaRollback(b, disk, path, 64, 32)
	})
	b.Run("churn", func(b *testing.B) {
		disk, path := openQuotaBenchmark(b)
		checkDiskStoreQuotaChurn(b, disk, path, 32, 128, maxDiskPageRows)
	})
	b.Run("rewrites", func(b *testing.B) {
		disk, path := openQuotaBenchmark(b)
		checkDiskStorePageRewrites(b, disk, path, 64, 32)
	})
}

func openQuotaBenchmark(b *testing.B) (*DiskStore, string) {
	b.Helper()
	if b.N != 1 {
		b.Skip("use -benchtime=1x; each trial starts with a fresh index")
	}
	return openTestDisk(b)
}

func TestDiskStoreLongNameReplacement(t *testing.T) {
	t.Parallel()
	disk, _ := openTestDisk(t)
	partition := diskTestPartition(t, disk)
	deadline := time.Now().Add(time.Hour)
	row := testDiskDocument("long-name", 1, deadline)
	var name strings.Builder
	var seed uint32 = 100
	for range maxNameBytes {
		seed ^= seed << 13
		seed ^= seed >> 17
		seed ^= seed << 5
		name.WriteByte('!' + byte(seed%94))
	}
	row.Document.Name = name.String()
	require.Equal(t, 1, writeDiskTestPage(t, disk, partition, row).Admitted)
	row.Document.Name = "!" + row.Document.Name[1:]
	row.Run++
	row.Incarnation = "incarnation-2"
	report := writeDiskTestPage(t, disk, partition, row)
	require.Equal(t, 1, report.Admitted)
	require.True(t, report.Replaced)
}

func TestDiskStoreCompactMembershipSurvivesNeighborRemoval(t *testing.T) {
	t.Parallel()
	disk, _ := openTestDisk(t)
	partition := diskTestPartition(t, disk)
	deadline := time.Now().Add(time.Hour)
	// Cross the short-to-long key boundary without inserting intervening rows.
	// Deleting two slots takes the older block from dense back to sparse.
	const denseRows = diskCompactValueBytes/diskCompactSlotBytes + 1
	const boundary = uint64(math.MaxUint16) << diskCompactBlockShift
	require.NoError(t, disk.update(t.Context(), false, func(tx *bolt.Tx) error {
		key := diskNumber(partition)
		return tx.Bucket(diskPartitions).Bucket(key[:]).Bucket(diskRows).SetSequence(boundary - denseRows)
	}))
	rows := make([]DiskRow, denseRows+1)
	for i := range rows {
		rows[i] = testDiskDocument(fmt.Sprintf("shared-%d", i), 1, deadline)
	}
	report := writeDiskTestPage(t, disk, partition, rows...)
	require.Equal(t, len(rows), report.Admitted)
	for _, index := range [...]int{0, denseRows - 2, denseRows} {
		require.True(t, report.Includes(index))
		deleted, err := disk.DeleteIdentity(t.Context(), partition, rows[index].Identity, nil, false)
		require.NoError(t, err)
		require.True(t, deleted)
	}
	for packed := range grams("sha", trigramWidth, trigramWidth) {
		group := diskGramKey(packed)
		require.NoError(t, disk.View(t.Context(), func(read *DiskRead) error {
			count := 0
			require.True(t, read.Scan(partition, group, func(_ []byte, suffix []byte, id uint64) bool {
				require.True(t, read.Has(partition, group, suffix))
				_, found, err := read.Row(partition, id)
				require.NoError(t, err)
				require.True(t, found, "compacted key must not retain a removed proof")
				count++
				return true
			}))
			require.Equal(t, len(rows)-3, count)
			return nil
		}))
	}
}

func TestDiskStoreCompactLastChangeInPageWins(t *testing.T) {
	t.Parallel()
	disk, _ := openTestDisk(t)
	partition := diskTestPartition(t, disk)
	deadline := time.Now().Add(time.Hour)
	removed := testDiskDocument("shared-stem-removed", 1, deadline)
	restore := testDiskDocument("shared-stem-restored", 1, deadline)
	away, returnLater := removed, restore
	away.Document.Name = "different-name"
	returnLater.Document.Name = "unrelated-name"
	report := writeDiskTestPage(t, disk, partition, removed, away, restore, returnLater, restore)
	require.Equal(t, 5, report.Admitted)
	for packed := range grams("sha", trigramWidth, trigramWidth) {
		group := diskGramKey(packed)
		require.NoError(t, disk.View(t.Context(), func(read *DiskRead) error {
			count := 0
			require.True(t, read.Scan(partition, group, func(_ []byte, suffix []byte, id uint64) bool {
				require.True(t, read.Has(partition, group, suffix))
				got, found, err := read.Row(partition, id)
				require.NoError(t, err)
				require.True(t, found)
				require.Equal(t, restore.Identity, got.Identity)
				count++
				return true
			}))
			require.Equal(t, 1, count)
			return nil
		}))
	}
}

func TestDiskStoreCompactExpiryAcrossPartitions(t *testing.T) {
	t.Parallel()
	disk, _ := openTestDisk(t)
	first, second := diskTestPartition(t, disk), diskTestPartition(t, disk)
	cutoff := time.Now().Add(time.Hour)
	live := testDiskDocument("shared", 1, cutoff.Add(time.Hour))
	expired := testDiskDocument("shared", 1, cutoff)
	expired.Identity = "expired"
	require.Equal(t, 2, writeDiskTestPage(t, disk, first, live, expired).Admitted)
	require.Equal(t, 2, writeDiskTestPage(t, disk, second, expired, live).Admitted)
	require.NoError(t, disk.Prune(t.Context(), cutoff))

	group := diskFacetKey(kindField, live.Document.Kind)
	require.NoError(t, disk.View(t.Context(), func(read *DiskRead) error {
		for _, partition := range []uint64{first, second} {
			var identities []string
			require.True(t, read.Scan(partition, group, func(_ []byte, _ []byte, id uint64) bool {
				row, found, err := read.Row(partition, id)
				require.NoError(t, err)
				require.True(t, found, "a posting must refer to a live proof")
				identities = append(identities, row.Identity)
				return true
			}))
			require.Equal(t, []string{live.Identity}, identities)
		}
		return nil
	}))
}
