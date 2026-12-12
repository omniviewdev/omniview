package namesearch

import (
	"encoding/binary"
	"errors"

	bolt "go.etcd.io/bbolt"
)

const (
	diskBudgetLeafBytes     = 16               // bbolt leaf element, before key and value bytes.
	diskPartitionBudget     = 6 * diskPageSize // Fixed allowance for partition buckets and metadata.
	diskOwnerReserveDivisor = 4
)

// ErrDiskOwnerQuota means the partition's owner exceeded its logical budget.
// Other owners can still append, subject to the instance's physical limit.
var ErrDiskOwnerQuota = errors.New("search owner budget exhausted")

var (
	diskOwners      = []byte("owners") //nolint:gochecknoglobals // Immutable bbolt key.
	diskOwner       = []byte("owner")  //nolint:gochecknoglobals // Immutable bbolt key.
	diskBudgetBytes = []byte("budget") //nolint:gochecknoglobals // Immutable bbolt key.
)

func diskOwnerLimit(appendLimit int, requested int64) int64 {
	limit := int64(appendLimit - appendLimit/diskOwnerReserveDivisor)
	if requested > 0 {
		return min(limit, requested)
	}
	return limit
}

func diskBudgetAmount(raw []byte) (int64, error) {
	if raw == nil {
		return 0, nil
	}
	if len(raw) != diskRowKeyBytes {
		return 0, errDiskSchema
	}
	n := binary.BigEndian.Uint64(raw)
	if n > MaxDiskBytes {
		return 0, errDiskSchema
	}
	return int64(n), nil
}

func putDiskBudget(b *bolt.Bucket, key []byte, n int64) error {
	buf := diskNumber(uint64(n)) //nolint:gosec // Budget changes keep the amount nonnegative.
	return b.Put(key, buf[:])
}

func (s *DiskStore) changeOwnerBudget(tx *bolt.Tx, owner []byte, delta int64) error {
	owners := tx.Bucket(diskOwners)
	used, err := diskBudgetAmount(owners.Get(owner))
	if err != nil {
		return err
	}
	next := used + delta
	if next < 0 {
		return errDiskSchema
	}
	if next > s.ownerLimit {
		return ErrDiskOwnerQuota
	}
	if next == 0 {
		return owners.Delete(owner)
	}
	return putDiskBudget(owners, owner, next)
}

func (s *DiskStore) startPartitionBudget(tx *bolt.Tx, part *bolt.Bucket, owner []byte) error {
	if err := s.changeOwnerBudget(tx, owner, diskPartitionBudget); err != nil {
		return err
	}
	if err := part.Put(diskOwner, owner); err != nil {
		return err
	}
	return putDiskBudget(part, diskBudgetBytes, diskPartitionBudget)
}

func (s *DiskStore) changePartitionBudget(tx *bolt.Tx, part *bolt.Bucket, delta int64) error {
	if delta == 0 {
		return nil
	}
	used, err := diskBudgetAmount(part.Get(diskBudgetBytes))
	if err != nil {
		return err
	}
	if used+delta < diskPartitionBudget {
		return errDiskSchema
	}
	if err = s.changeOwnerBudget(tx, part.Get(diskOwner), delta); err != nil {
		return err
	}
	return putDiskBudget(part, diskBudgetBytes, used+delta)
}

func (s *DiskStore) releasePartitionBudget(tx *bolt.Tx, part *bolt.Bucket) error {
	used, err := diskBudgetAmount(part.Get(diskBudgetBytes))
	if err != nil {
		return err
	}
	return s.changeOwnerBudget(tx, part.Get(diskOwner), -used)
}

// Charge the row plus the identity, handle, and expiration reverse lookups.
// Posting and coverage entries are charged when their keys change.
func diskRowBudget(size, identityBytes int) int64 {
	const keys = 2*diskRowKeyBytes + 16 + diskLocationBytes + diskExpiryKeyBytes
	return int64(size + identityBytes + keys + 4*diskBudgetLeafBytes)
}

func (w *diskWriter) chargeCompactEntry(key, before, after int) {
	w.budgetDelta += int64(after - before)
	if before == 0 {
		w.budgetDelta += int64(key + diskBudgetLeafBytes)
	} else if after == 0 {
		w.budgetDelta -= int64(key + diskBudgetLeafBytes)
	}
}
