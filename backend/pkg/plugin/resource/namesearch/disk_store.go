package namesearch

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"time"

	"github.com/google/uuid"
	bolt "go.etcd.io/bbolt"
	bolterrors "go.etcd.io/bbolt/errors"
	"golang.org/x/sync/semaphore"
)

const (
	// MinDiskBytes and MaxDiskBytes bound the session file, including indexes
	// and free pages. A 32-bit process cannot map more than 1 GiB here.
	MinDiskBytes = 16 << 20
	MaxDiskBytes = 4 << 30

	diskMax32BitBytes  = 1 << 30
	diskCleanupReserve = 32 << 20
	diskReserveDivisor = 4
	diskPageSize       = 4 << 10
	diskFileMode       = 0o600
	diskLockTimeout    = time.Second
	diskRowKeyBytes    = 8
	diskLocationBytes  = 2 * diskRowKeyBytes
	diskAccessSlots    = 1024
)

var (
	// ErrDiskQuota means a configured or filesystem capacity limit refused a write.
	ErrDiskQuota = bolterrors.ErrMaxSizeReached
	// ErrDiskPartition means no current partition exists for the supplied ID.
	ErrDiskPartition = errors.New("search partition unavailable")
	// ErrDiskPage means the input exceeded the bounded native page size.
	ErrDiskPage = errors.New("search page too large")

	errDiskNoChange = errors.New("no search store change")
	errDiskSchema   = errors.New("invalid search store data")

	// bbolt uses byte-slice keys. Share immutable names across transactions.
	diskPartitions = []byte("partitions") //nolint:gochecknoglobals // Immutable bbolt key.
	diskHandles    = []byte("handles")    //nolint:gochecknoglobals // Immutable bbolt key.
	diskExpiry     = []byte("expiry")     //nolint:gochecknoglobals // Immutable bbolt key.
	diskRetired    = []byte("retired")    //nolint:gochecknoglobals // Immutable bbolt key.

	diskRows       = []byte("rows")     //nolint:gochecknoglobals // Immutable bbolt key.
	diskIdentities = []byte("identity") //nolint:gochecknoglobals // Immutable bbolt key.
	diskPostings   = []byte("postings") //nolint:gochecknoglobals // Immutable bbolt key.
	diskCounts     = []byte("counts")   //nolint:gochecknoglobals // Immutable bbolt key.
)

// DiskStore is a private, disposable identity and search index. Partitions
// have never-reused IDs. Only the host may publish their acquisition grants.
//
// Lock order is host generation/observation state, then DiskStore, never the
// reverse. The writer gate serializes bbolt updates and allocation limits.
// Platforms that need to remap also exclude readers before beginning a write.
// Run retention maintenance without host locks. Read callbacks must not
// reenter the store nor wait on a holder of a host lock that could be waiting
// for a write or shutdown. The store never calls host code while writing.
type DiskStore struct {
	db          *bolt.DB
	writer      chan struct{}
	access      *semaphore.Weighted
	hardLimit   int
	appendLimit int
	ownerLimit  int64
	cache       diskRowCache
	compact     diskCompactBatch // Only the writer gate holder uses this scratch.
}

// DiskConfig caps the physical file and each owner's logical index charge.
// Zero MaxOwnerBytes uses the default share of the append budget.
type DiskConfig struct {
	MaxBytes      int64
	MaxOwnerBytes int64
}

// OpenDiskStore takes ownership of an empty, private regular file, even on
// failure. The caller owns its parent directory and removes the file when
// the session ends. On Windows the caller must secure the file with its ACL.
// No code reopens this database, including after a process crash.
func OpenDiskStore(file *os.File, cfg DiskConfig) (*DiskStore, error) {
	if file == nil {
		return nil, os.ErrInvalid
	}
	if err := validateDiskFile(file, cfg.MaxBytes); err != nil {
		_ = file.Close()
		return nil, err
	}
	// The physical limit was checked against the architecture limit.
	limit := int(cfg.MaxBytes)
	opts := diskBoltOptions(file, limit)
	db, err := bolt.Open(file.Name(), diskFileMode, &opts)
	if err != nil {
		return nil, fmt.Errorf("open session index: %w", err)
	}
	db.AllocSize = diskPageSize
	if initErr := db.Update(initDiskBuckets); initErr != nil {
		return nil, errors.Join(initErr, db.Close())
	}
	var store DiskStore
	store.db, store.writer = db, make(chan struct{}, 1)
	store.hardLimit, store.appendLimit = limit, limit-min(limit/diskReserveDivisor, diskCleanupReserve)
	store.ownerLimit = diskOwnerLimit(store.appendLimit, cfg.MaxOwnerBytes)
	if opts.InitialMmapSize == 0 {
		store.access = semaphore.NewWeighted(diskAccessSlots)
	}
	return &store, nil
}

func validateDiskFile(file *os.File, maxBytes int64) error {
	if maxBytes < MinDiskBytes || maxBytes > MaxDiskBytes || strconv.IntSize == 32 && maxBytes > diskMax32BitBytes {
		return fmt.Errorf("session index size out of range: %d", maxBytes)
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != 0 || runtime.GOOS != "windows" && info.Mode().Perm() != diskFileMode {
		return errors.New("session index requires an empty private file")
	}
	return nil
}

func diskBoltOptions(file *os.File, limit int) bolt.Options {
	// On 64-bit Unix, pre-reserve virtual address space so index growth does
	// not wait on read snapshots for a remap. No pages are locked in RAM.
	// Windows extends the file when mapping, so don't preallocate the cap.
	initialMap := 0
	if runtime.GOOS != "windows" && strconv.IntSize == 64 {
		initialMap = limit + diskPageSize
	}
	return bolt.Options{
		Timeout: diskLockTimeout, PageSize: diskPageSize, MaxSize: limit, InitialMmapSize: initialMap,
		// Discard after a crash. Keep freelist pages so a failed commit
		// rolls back from the previous freelist instead of scanning the DB.
		NoSync: true, NoGrowSync: true, FreelistType: bolt.FreelistMapType,
		OpenFile: func(string, int, os.FileMode) (*os.File, error) { return file, nil },
	}
}

func initDiskBuckets(tx *bolt.Tx) error {
	for _, name := range [][]byte{diskPartitions, diskHandles, diskExpiry, diskRetired, diskOwners} {
		if _, err := tx.CreateBucket(name); err != nil {
			return err
		}
	}
	return nil
}

// SetRowCacheBytes changes the decoded-row cache budget. It does not affect
// which rows are retained or searchable.
func (s *DiskStore) SetRowCacheBytes(limit int64) {
	s.cache.setLimit(limit)
}

// Close waits for open transactions and closes the database and its file.
func (s *DiskStore) Close() error {
	s.writer <- struct{}{}
	defer func() { <-s.writer }()
	err := s.db.Close()
	s.cache.clear()
	var empty diskCompactBatch
	s.compact = empty
	return err
}

func (s *DiskStore) update(ctx context.Context, cleanup bool, apply func(*bolt.Tx) error) error {
	select {
	case s.writer <- struct{}{}:
		defer func() { <-s.writer }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.access != nil {
		if err := s.access.Acquire(ctx, diskAccessSlots); err != nil {
			return err
		}
		defer s.access.Release(diskAccessSlots)
	}
	s.db.MaxSize = s.hardLimit
	if !cleanup {
		s.db.MaxSize = s.appendLimit
	}
	err := s.db.Update(func(tx *bolt.Tx) error {
		if err := apply(tx); err != nil {
			return err
		}
		return ctx.Err()
	})
	if errors.Is(err, errDiskNoChange) {
		return nil
	}
	if diskFilesystemFull(err) {
		return errors.Join(ErrDiskQuota, err)
	}
	return err
}

func (s *DiskStore) canAppend(tx *bolt.Tx) bool {
	if tx.Size() <= int64(s.appendLimit) {
		return true
	}
	// MaxSize bounds growth, not reuse of free pages. Once cleanup grows
	// beyond the append limit, also throttle on committed/pinned space.
	// This estimate is not a reserved free-page pool: a batch can reuse
	// more pages, and cleanup can return quota while a snapshot pins them.
	freeBytes := int64(s.db.Stats().FreePageN) * diskPageSize
	return tx.Size()-freeBytes < int64(s.appendLimit)
}

// NewPartition charges an empty partition to its host-assigned owner. An ID
// is not authority to read; the host must authorize the current acquisition.
func (s *DiskStore) NewPartition(ctx context.Context, owner string) (uint64, error) {
	var id uint64
	err := s.update(ctx, false, func(tx *bolt.Tx) error {
		if !s.canAppend(tx) {
			return ErrDiskQuota
		}
		parts := tx.Bucket(diskPartitions)
		next, err := parts.NextSequence()
		if err != nil {
			return err
		}
		key := diskNumber(next)
		partition, err := parts.CreateBucket(key[:])
		if err != nil {
			return err
		}
		for _, name := range [][]byte{diskRows, diskIdentities, diskPostings, diskCounts} {
			if _, createErr := partition.CreateBucket(name); createErr != nil {
				return createErr
			}
		}
		if budgetErr := s.startPartitionBudget(tx, partition, []byte(owner)); budgetErr != nil {
			return budgetErr
		}
		id = next
		return nil
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

func diskPartition(parts, retired *bolt.Bucket, id uint64) *bolt.Bucket {
	key := diskNumber(id)
	if retired.Get(key[:]) != nil {
		return nil
	}
	return parts.Bucket(key[:])
}

func diskNumber(n uint64) [diskRowKeyBytes]byte {
	var key [diskRowKeyBytes]byte
	binary.BigEndian.PutUint64(key[:], n)
	return key
}

func diskLocation(partition, row uint64) [diskLocationBytes]byte {
	var key [diskLocationBytes]byte
	binary.BigEndian.PutUint64(key[:], partition)
	binary.BigEndian.PutUint64(key[diskRowKeyBytes:], row)
	return key
}

// DiskRead is one consistent read snapshot. A DiskRead is valid only within
// View; it and its borrowed data must not be used by multiple goroutines.
type DiskRead struct {
	ctx     context.Context
	now     time.Time
	parts   *bolt.Bucket
	retired *bolt.Bucket
	handles *bolt.Bucket
	cache   *diskRowCache
	last    diskReadPartition
}

type diskReadPartition struct {
	id       uint64
	bucket   *bolt.Bucket
	rows     *bolt.Bucket
	postings *bolt.Bucket
}

// View runs read against one snapshot. Its callback must bound its own work
// and honor ctx; a long read pins bbolt's older copy-on-write pages.
func (s *DiskStore) View(ctx context.Context, read func(*DiskRead) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.access != nil {
		if err := s.access.Acquire(ctx, 1); err != nil {
			return err
		}
		defer s.access.Release(1)
	}
	return s.db.View(func(tx *bolt.Tx) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var view DiskRead
		view.ctx, view.now, view.cache = ctx, time.Now(), &s.cache
		view.parts, view.retired, view.handles = tx.Bucket(diskPartitions), tx.Bucket(diskRetired), tx.Bucket(diskHandles)
		return read(&view)
	})
}

func (r *DiskRead) partition(id uint64) *diskReadPartition {
	if r.last.id != id {
		part := diskPartition(r.parts, r.retired, id)
		r.last = diskReadPartition{id: id, bucket: part, rows: nil, postings: nil}
		if part != nil {
			r.last.rows = part.Bucket(diskRows)
			r.last.postings = part.Bucket(diskPostings)
		}
	}
	return &r.last
}

func (r *DiskRead) postings(partition uint64) *bolt.Bucket {
	return r.partition(partition).postings
}

// Scan visits postings by group order. Ranked groups have rank/row suffixes,
// compact groups have row-only suffixes. The callback borrows the buffers
// only for its duration. False means the scan stopped before exhaustion.
func (r *DiskRead) Scan(partition uint64, prefix string, yield func(group, suffix []byte, row uint64) bool) bool {
	posts := r.postings(partition)
	if posts == nil {
		return true
	}
	c := posts.Cursor()
	p := []byte(prefix)
	for k, v := c.Seek(p); k != nil && bytes.HasPrefix(k, p); k, v = c.Next() {
		end := diskPostingGroupLen(k)
		if end <= 0 {
			return false
		}
		if diskCompactKind(k[0]) {
			block, ok := readDiskCompactBlock(k[end:])
			value := diskCompactValue(v)
			if !ok || !value.valid() || !value.visitSlots(func(slot uint64) bool {
				row := block<<diskCompactBlockShift | slot
				id := diskNumber(row)
				return yield(k[:end], id[:], row)
			}) {
				return false
			}
			continue
		}
		if end+diskRowKeyBytes > len(k) || !yield(k[:end], k[end:], binary.BigEndian.Uint64(k[len(k)-diskRowKeyBytes:])) {
			return false
		}
	}
	return true
}

// Has checks group membership by the suffix supplied by Scan.
func (r *DiskRead) Has(partition uint64, group string, suffix []byte) bool {
	posts := r.postings(partition)
	if posts == nil {
		return false
	}
	var scratch [diskPostingScratch]byte
	if diskCompactPosting(group) {
		row := binary.BigEndian.Uint64(suffix[len(suffix)-diskRowKeyBytes:])
		key := appendDiskCompactBlock(append(scratch[:0], group...), row>>diskCompactBlockShift)
		value := diskCompactValue(posts.Get(key))
		return value.valid() && value.contains(row)
	}
	key := append(scratch[:0], group...)
	return posts.Get(append(key, suffix...)) != nil
}

// Handle looks up an exact live UUID. The host must check that partition is
// authorized for the caller before using the returned proof.
func (r *DiskRead) Handle(handle string) (uint64, uint64, DiskRow, bool, error) {
	var empty DiskRow
	id, ok := parseDiskHandle(handle)
	if !ok {
		return 0, 0, empty, false, nil
	}
	loc := r.handles.Get(id[:])
	if loc == nil {
		return 0, 0, empty, false, nil
	}
	if len(loc) != diskLocationBytes {
		return 0, 0, empty, false, errDiskSchema
	}
	partition, row := binary.BigEndian.Uint64(loc), binary.BigEndian.Uint64(loc[diskRowKeyBytes:])
	proof, found, err := r.Row(partition, row)
	return partition, row, proof, found, err
}

func parseDiskHandle(handle string) (uuid.UUID, bool) {
	const uuidTextLength = 36
	if len(handle) != uuidTextLength {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(handle)
	return id, err == nil && id.String() == handle
}
