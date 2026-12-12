package namesearch

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"time"

	bolt "go.etcd.io/bbolt"
)

const (
	diskCleanupRows     = 32
	diskCleanupPostings = 2048
	diskCleanupShrink   = 2
)

// Identity looks up the current live row for an exact private canonical address.
func (r *DiskRead) Identity(partition uint64, identity string) (DiskRow, bool, error) {
	var empty DiskRow
	part := r.partition(partition).bucket
	if part == nil {
		return empty, false, nil
	}
	id := part.Bucket(diskIdentities).Get([]byte(identity))
	if id == nil {
		return empty, false, nil
	}
	if len(id) != diskRowKeyBytes {
		return empty, false, errDiskSchema
	}
	return r.Row(partition, binary.BigEndian.Uint64(id))
}

// DiskDeletion identifies one conditional removal. A nil Incarnation
// matches any proof; otherwise Different selects inequality instead of
// equality with the supplied incarnation.
type DiskDeletion struct {
	Partition   uint64
	Identity    string
	Incarnation *string
	Different   bool
}

// DeleteIdentity applies one exact-address removal and reports if it changed
// the partition. It is safe to target a partition already retired.
func (s *DiskStore) DeleteIdentity(ctx context.Context, partition uint64, identity string, incarnation *string, different bool) (bool, error) {
	return s.deleteOneIdentity(ctx, DiskDeletion{Partition: partition, Identity: identity, Incarnation: incarnation, Different: different}, math.MaxUint64)
}

// DeleteIdentityThroughRun removes an incarnation from a scan that had
// already started. A fresh scan's proof survives even with the same handle.
func (s *DiskStore) DeleteIdentityThroughRun(ctx context.Context, partition uint64, identity, incarnation string, throughRun uint64) (bool, error) {
	return s.deleteOneIdentity(ctx, DiskDeletion{Partition: partition, Identity: identity, Incarnation: &incarnation, Different: false}, throughRun)
}

func (s *DiskStore) deleteOneIdentity(ctx context.Context, remove DiskDeletion, throughRun uint64) (bool, error) {
	deleted, err := s.deleteDiskBatch(ctx, []DiskDeletion{remove}, throughRun)
	return deleted.count != 0, err
}

// DeleteIdentities applies bounded batches of conditional removals through
// the supplied run. It returns one partition ID per committed removal.
func (s *DiskStore) DeleteIdentities(ctx context.Context, remove []DiskDeletion, throughRun uint64) ([]uint64, error) {
	var changed []uint64
	for limit := diskCleanupRows; len(remove) != 0; {
		n := min(len(remove), limit)
		deleted, err := s.deleteDiskBatch(ctx, remove[:n], throughRun)
		if errors.Is(err, ErrDiskQuota) && n > 1 {
			limit = n / diskCleanupShrink
			continue
		}
		if err != nil {
			return changed, err
		}
		changed = append(changed, deleted.partitions[:deleted.count]...)
		remove = remove[n:]
	}
	return changed, nil
}

type diskDeleted struct {
	partitions [diskCleanupRows]uint64
	count      int
}

func (s *DiskStore) deleteDiskBatch(ctx context.Context, remove []DiskDeletion, throughRun uint64) (diskDeleted, error) {
	var deleted diskDeleted
	err := s.update(ctx, true, func(tx *bolt.Tx) error {
		deleted.count = 0
		parts, retired := tx.Bucket(diskPartitions), tx.Bucket(diskRetired)
		for _, del := range remove {
			part := diskPartition(parts, retired, del.Partition)
			if part == nil {
				continue
			}
			w := newDiskWriter(tx, part, del.Partition)
			changed, err := w.deleteIdentity(del, throughRun)
			if err != nil {
				return err
			}
			if changed {
				if budgetErr := s.changePartitionBudget(tx, part, w.budgetDelta); budgetErr != nil {
					return budgetErr
				}
				deleted.partitions[deleted.count] = del.Partition
				deleted.count++
			}
		}
		if deleted.count == 0 {
			return errDiskNoChange
		}
		return nil
	})
	if err != nil {
		return diskDeleted{}, err
	}
	return deleted, nil
}

func (w *diskWriter) deleteIdentity(del DiskDeletion, throughRun uint64) (bool, error) {
	row, raw, err := w.byIdentity(w.identityBytes(del.Identity))
	if err != nil || raw == nil {
		return false, err
	}
	proof, err := readDiskProof(raw)
	if err != nil {
		return false, err
	}
	if proof.run > throughRun {
		return false, nil
	}
	data, err := decodeDiskRow(raw, proof)
	if err != nil {
		return false, err
	}
	if del.Incarnation != nil && (data.Incarnation == *del.Incarnation) == del.Different {
		return false, nil
	}
	return true, w.deleteRow(row, &data, proof, len(raw))
}

// DeleteHandle removes the exact proof revision, not a same-incarnation
// refresh that happened while the caller was checking the old proof.
func (s *DiskStore) DeleteHandle(ctx context.Context, handle string, revision uint64) (bool, error) {
	id, ok := parseDiskHandle(handle)
	if !ok {
		return false, nil
	}
	changed := false
	err := s.update(ctx, true, func(tx *bolt.Tx) error {
		partition, row, found, lookupErr := diskHandleLocation(tx.Bucket(diskHandles), id)
		if lookupErr != nil {
			return lookupErr
		}
		if !found {
			return errDiskNoChange
		}
		part := diskPartition(tx.Bucket(diskPartitions), tx.Bucket(diskRetired), partition)
		if part == nil {
			return errDiskNoChange
		}
		w := newDiskWriter(tx, part, partition)
		key := diskNumber(row)
		raw := w.rows.Get(key[:])
		proof, err := readDiskProof(raw)
		if err != nil {
			return err
		}
		if proof.revision != revision {
			return errDiskNoChange
		}
		data, err := decodeDiskRow(raw, proof)
		if err != nil {
			return err
		}
		if deleteErr := w.deleteRow(row, &data, proof, len(raw)); deleteErr != nil {
			return deleteErr
		}
		changed = true
		return s.changePartitionBudget(tx, part, w.budgetDelta)
	})
	return changed && err == nil, err
}

func (w *diskWriter) deleteRow(row uint64, data *DiskRow, proof diskProof, size int) error {
	if w.withdraw.prepare(&data.Document) {
		if err := w.changePostings(row, &w.withdraw, false); err != nil {
			return err
		}
	}
	return w.erase(row, w.identityBytes(data.Identity), proof, size)
}

// RetirePartition atomically hides a partition from subsequent snapshots and
// prevents further writes. It does not reclaim the partition's pages.
func (s *DiskStore) RetirePartition(ctx context.Context, partition uint64) error {
	return s.RetirePartitions(ctx, []uint64{partition})
}

// RetirePartitions logically retires a set of IDs in bounded transactions.
// The host must withdraw the affected descriptors before calling it.
func (s *DiskStore) RetirePartitions(ctx context.Context, partitions []uint64) error {
	for len(partitions) != 0 {
		n := min(len(partitions), maxDiskPageRows)
		if err := s.retireDiskBatch(ctx, partitions[:n]); err != nil {
			return err
		}
		partitions = partitions[n:]
	}
	return nil
}

func (s *DiskStore) retireDiskBatch(ctx context.Context, partitions []uint64) error {
	return s.update(ctx, true, func(tx *bolt.Tx) error {
		parts, retired := tx.Bucket(diskPartitions), tx.Bucket(diskRetired)
		changed := false
		for _, id := range partitions {
			key := diskNumber(id)
			if retired.Get(key[:]) != nil || parts.Bucket(key[:]) == nil {
				continue
			}
			if err := retired.Put(key[:], []byte{1}); err != nil {
				return err
			}
			changed = true
		}
		if !changed {
			return errDiskNoChange
		}
		return nil
	})
}

// DropPartition retires then reclaims a partition. Its cleanup is resumable:
// Prune can finish a drop interrupted after the tombstone committed.
func (s *DiskStore) DropPartition(ctx context.Context, partition uint64) error {
	if err := s.RetirePartition(ctx, partition); err != nil {
		return err
	}
	return s.reapDiskPartitions(ctx, partition)
}

// Prune reclaims retired partitions and proofs expired by now. Each
// transaction is bounded, and writers may proceed between cleanup batches.
// The bbolt file keeps its high-water size; free pages serve later writes.
func (s *DiskStore) Prune(ctx context.Context, now time.Time) error {
	reapErr := s.reapDiskPartitions(ctx, 0)
	if reapErr != nil && !errors.Is(reapErr, ErrDiskQuota) {
		return reapErr
	}
	// Do not let a quota error mask an expiry write or consistency failure.
	if expiryErr := s.reapDiskExpiry(ctx, diskTime(now)); expiryErr != nil {
		return expiryErr
	}
	return reapErr
}

func (s *DiskStore) reapDiskExpiry(ctx context.Context, cutoff uint64) error {
	for batch := diskCleanupRows; ; {
		n, err := s.pruneDiskExpiry(ctx, cutoff, batch)
		if errors.Is(err, ErrDiskQuota) && batch > 1 {
			// Sparse postings can dirty more pages than one dense range.
			// Reduce this reclaim batch without advancing the expiry cursor.
			batch /= diskCleanupShrink
			continue
		}
		if err != nil || n < batch {
			return err
		}
	}
}

func (s *DiskStore) reapDiskPartitions(ctx context.Context, wanted uint64) error {
	for postings, rows := diskCleanupPostings, diskCleanupRows; ; {
		worked, err := s.reapDiskPartitionBatch(ctx, wanted, postings, rows)
		if errors.Is(err, ErrDiskQuota) && (postings > 1 || rows > 1) {
			postings, rows = max(1, postings/diskCleanupShrink), max(1, rows/diskCleanupShrink)
			continue
		}
		if err != nil || !worked {
			return err
		}
	}
}

func (s *DiskStore) reapDiskPartitionBatch(ctx context.Context, wanted uint64, postings, rows int) (bool, error) {
	worked := false
	err := s.update(ctx, true, func(tx *bolt.Tx) error {
		parts, retired := tx.Bucket(diskPartitions), tx.Bucket(diskRetired)
		key := diskNumber(wanted)
		if wanted == 0 {
			k, _ := retired.Cursor().First()
			if k == nil {
				return errDiskNoChange
			}
			copy(key[:], k)
		} else if retired.Get(key[:]) == nil {
			return errDiskNoChange
		}
		worked = true
		part := parts.Bucket(key[:])
		w := newDiskWriter(tx, part, binary.BigEndian.Uint64(key[:]))
		if n, err := trimDiskPostings(w.postings, postings); n != 0 || err != nil {
			return err
		}
		if n, err := trimDiskRows(&w, rows); n != 0 || err != nil {
			return err
		}
		if err := s.releasePartitionBudget(tx, part); err != nil {
			return err
		}
		if err := parts.DeleteBucket(key[:]); err != nil {
			return err
		}
		return retired.Delete(key[:])
	})
	return worked, err
}

func trimDiskPostings(b *bolt.Bucket, limit int) (int, error) {
	var keys [diskCleanupPostings][]byte
	c := b.Cursor()
	n := 0
	for key, _ := c.First(); key != nil && n < limit; key, _ = c.Next() {
		keys[n] = key
		n++
	}
	for _, key := range keys[:n] {
		if err := b.Delete(key); err != nil {
			return 0, err
		}
	}
	return n, nil
}

func trimDiskRows(w *diskWriter, limit int) (int, error) {
	var ids [diskCleanupRows]uint64
	c := w.rows.Cursor()
	n := 0
	for key, _ := c.First(); key != nil && n < limit; key, _ = c.Next() {
		ids[n] = binary.BigEndian.Uint64(key)
		n++
	}
	for _, row := range ids[:n] {
		if err := w.reapRow(row, false); err != nil {
			return 0, err
		}
	}
	return n, nil
}

func (w *diskWriter) reapRow(row uint64, withPostings bool) error {
	key := diskNumber(row)
	raw := w.rows.Get(key[:])
	proof, err := readDiskProof(raw)
	if err != nil {
		return err
	}
	if !withPostings {
		// All postings for this retired partition have gone. Only the
		// two reverse lookups and coverage/expiry entries need removal.
		return w.erase(row, diskRowIdentity(raw), proof, len(raw))
	}
	data, err := decodeDiskRow(raw, proof)
	if err != nil {
		return err
	}
	return w.deleteRow(row, &data, proof, len(raw))
}

func diskRowIdentity(raw []byte) []byte {
	n := int(binary.BigEndian.Uint16(raw[diskRowLengthsAt:]))
	return raw[diskRowTextAt : diskRowTextAt+n]
}

type diskExpiredRow struct {
	partition, row uint64
}

func (s *DiskStore) pruneDiskExpiry(ctx context.Context, cutoff uint64, limit int) (int, error) {
	var rows [diskCleanupRows]diskExpiredRow
	n := 0
	err := s.update(ctx, true, func(tx *bolt.Tx) error {
		n = 0
		c := tx.Bucket(diskExpiry).Cursor()
		for k, _ := c.First(); n < limit && k != nil && binary.BigEndian.Uint64(k) <= cutoff; k, _ = c.Next() {
			rows[n] = diskExpiredRow{
				partition: binary.BigEndian.Uint64(k[diskRowKeyBytes:]), row: binary.BigEndian.Uint64(k[diskLocationBytes:]),
			}
			n++
		}
		if n == 0 {
			return errDiskNoChange
		}
		return s.reapExpiredRows(ctx, tx, rows[:n])
	})
	return n, err
}

func (s *DiskStore) reapExpiredRows(ctx context.Context, tx *bolt.Tx, rows []diskExpiredRow) error {
	var compact *diskCompactBatch
	if len(rows) > 1 {
		compact = &s.compact
		defer compact.reset()
	}
	parts, retired := tx.Bucket(diskPartitions), tx.Bucket(diskRetired)
	var last diskWriter
	var part *bolt.Bucket
	var live bool
	flush := func() error {
		if err := last.flushCompact(ctx); err != nil {
			return err
		}
		// A retired partition stays charged until its final reclaim.
		if live {
			return s.changePartitionBudget(tx, part, last.budgetDelta)
		}
		return nil
	}
	for _, hit := range rows {
		if last.partition != hit.partition {
			if err := flush(); err != nil {
				return err
			}
			key := diskNumber(hit.partition)
			part, live = parts.Bucket(key[:]), retired.Get(key[:]) == nil
			last = newDiskWriter(tx, part, hit.partition)
			last.compact = compact
		}
		if err := last.reapRow(hit.row, true); err != nil {
			return err
		}
	}
	return flush()
}
