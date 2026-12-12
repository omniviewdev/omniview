package namesearch

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"
)

func testDiskHandleID(n uint16) uuid.UUID {
	id := uuid.UUID{0: 0x7a, 6: 0x40, 8: 0x80}
	binary.BigEndian.PutUint16(id[14:], n)
	return id
}

// The caller must not run in parallel: uuid.SetRand is process-wide.
func withDiskHandleEntropy(ids []uuid.UUID, write func()) {
	entropy := make([]byte, 0, len(ids)*len(uuid.UUID{}))
	for _, id := range ids {
		entropy = append(entropy, id[:]...)
	}
	uuid.SetRand(bytes.NewReader(entropy))
	defer uuid.SetRand(nil)
	write()
}

func TestDiskStoreHandlesAcrossChunks(t *testing.T) {
	disk, _ := openTestDisk(t)
	partitions := [2]uint64{diskTestPartition(t, disk), diskTestPartition(t, disk)}
	deadline := time.Now().Add(time.Hour)
	const pageRows, pages = 64, 3
	var ids [pageRows * pages]uuid.UUID
	for page := range pages {
		var rows [pageRows]DiskRow
		start := page * pageRows
		for i := range rows {
			// Adjacent UUIDs share their first 14 bytes. A nonmonotone order
			// puts neighbors and fence keys in different write transactions.
			ids[start+i] = testDiskHandleID(uint16((start + i) * 53 % len(ids)))
			rows[i] = testDiskDocument(fmt.Sprintf("entry-%03d", start+i), 1, deadline)
		}
		withDiskHandleEntropy(ids[start:start+pageRows], func() {
			report := writeDiskTestPage(t, disk, partitions[page%len(partitions)], rows[:]...)
			require.Equal(t, len(rows), report.Admitted)
		})
	}
	check := func(retired bool) {
		require.NoError(t, disk.View(t.Context(), func(r *DiskRead) error {
			for i, id := range ids {
				partition, _, proof, found, err := r.Handle(id.String())
				require.NoError(t, err)
				wantPartition := partitions[i/pageRows%len(partitions)]
				if retired && wantPartition == partitions[0] {
					require.False(t, found)
					continue
				}
				require.True(t, found)
				require.Equal(t, wantPartition, partition)
				require.Equal(t, fmt.Sprintf("entry-%03d", i), proof.Identity)
			}
			return nil
		}))
	}
	check(false)
	require.NoError(t, disk.DropPartition(t.Context(), partitions[0]))
	check(true)
	require.NoError(t, disk.Prune(t.Context(), deadline))
	require.NoError(t, disk.db.View(func(tx *bolt.Tx) error {
		// Retiring or expiring a proof hides it even before reclamation.
		// Verify that dead directory entries no longer consume disk space.
		key, _ := tx.Bucket(diskHandles).Cursor().First()
		require.Nil(t, key)
		return nil
	}))
}

func TestDiskStoreHandleCollisionRollsBack(t *testing.T) {
	disk, _ := openTestDisk(t)
	first, second := diskTestPartition(t, disk), diskTestPartition(t, disk)
	deadline := time.Now().Add(time.Hour)
	original := testDiskDocument("original", 1, deadline)
	other := testDiskDocument("other", 1, deadline)
	ids := []uuid.UUID{testDiskHandleID(1), testDiskHandleID(2)}
	withDiskHandleEntropy(ids[:1], func() { writeDiskTestPage(t, disk, first, original) })
	withDiskHandleEntropy(ids[1:], func() { writeDiskTestPage(t, disk, second, other) })
	baseline := diskTestIdentity(t, disk, first, original.Identity)
	peer := diskTestIdentity(t, disk, second, other.Identity)

	replacement := original
	replacement.Run++
	replacement.Incarnation = "replacement"
	added := testDiskDocument("added", 2, deadline)
	candidate := testDiskHandleID(3)
	for _, collision := range ids {
		withDiskHandleEntropy([]uuid.UUID{candidate, collision}, func() {
			report, err := disk.WritePage(t.Context(), first, []DiskRow{added, replacement})
			require.ErrorIs(t, err, errDiskHandleCollision)
			require.Zero(t, report.Admitted)
		})
		require.NoError(t, disk.View(t.Context(), func(r *DiskRead) error {
			_, identityFound, identityErr := r.Identity(first, added.Identity)
			require.NoError(t, identityErr)
			require.False(t, identityFound)
			for _, want := range []struct {
				partition uint64
				proof     DiskRow
			}{{first, baseline}, {second, peer}} {
				partition, _, proof, found, err := r.Handle(want.proof.Document.ID)
				require.NoError(t, err)
				require.True(t, found)
				require.Equal(t, want.partition, partition)
				require.Equal(t, want.proof, proof)
			}
			return nil
		}))
		checkDiskHandleAbsent(t, disk, candidate.String())
	}
}
