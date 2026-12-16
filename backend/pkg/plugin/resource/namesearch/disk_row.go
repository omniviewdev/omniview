package namesearch

import (
	"bytes"
	"context"
	"encoding/binary"
	"time"

	"github.com/google/uuid"
	bolt "go.etcd.io/bbolt"
)

const (
	diskRowMaxBytes    = 32 << 10
	diskPostingScratch = 512
	diskFieldBytes     = 2

	diskRowExpiryAt    = diskRowKeyBytes
	diskRowRunAt       = diskRowExpiryAt + diskRowKeyBytes
	diskRowHandleAt    = diskRowRunAt + diskRowKeyBytes
	diskRowUsageAt     = diskRowHandleAt + len(uuid.UUID{})
	diskRowUpdatedAt   = diskRowUsageAt + 4
	diskRowLengthsAt   = diskRowUpdatedAt + diskRowKeyBytes
	diskRowFieldCount  = 13
	diskRowTextAt      = diskRowLengthsAt + diskRowFieldCount*diskFieldBytes
	diskExpiryKeyBytes = diskRowKeyBytes + diskLocationBytes
	diskTimeSign       = 1 << 63
)

// DiskRow stores a host-projected document and private identity evidence,
// never a provider record body. Identity is unique within its partition.
// All fields are owned. The store assigns Document.ID and Revision.
// ExpiresAt and Run identify the lifetime and acquisition of this proof.
type DiskRow struct {
	Document    Document
	Identity    string
	Incarnation string
	ExpiresAt   time.Time
	Run         uint64
	Revision    uint64
}

type diskProof struct {
	revision uint64
	expiry   uint64
	run      uint64
	handle   uuid.UUID
}

func diskTime(t time.Time) uint64 {
	return uint64(t.UnixNano()) ^ diskTimeSign
}

func diskTimeFromKey(k uint64) time.Time {
	return time.Unix(0, int64(k^diskTimeSign)) //nolint:gosec // Reverse diskTime's signed encoding.
}

func diskDeadlineKey(expiry, partition, row uint64) [diskExpiryKeyBytes]byte {
	var k [diskExpiryKeyBytes]byte
	binary.BigEndian.PutUint64(k[:], expiry)
	col := diskLocation(partition, row)
	copy(k[diskRowKeyBytes:], col[:])
	return k
}

func diskText(row *DiskRow) [diskRowFieldCount]string {
	d := &row.Document
	return [...]string{
		row.Identity, row.Incarnation, d.StableKey, d.Name, d.Plugin, d.Connection,
		d.Kind, d.Namespace, d.NavigationKind,
		d.Aliases.Plugin, d.Aliases.Connection, d.Aliases.Kind, d.Aliases.Namespace,
	}
}

func diskEncodedSize(row *DiskRow) int {
	size := diskRowTextAt
	for _, field := range diskText(row) {
		size += len(field)
	}
	return size
}

func encodeDiskRow(row *DiskRow, proof diskProof, size int) []byte {
	buf := make([]byte, diskRowTextAt, size)
	binary.BigEndian.PutUint64(buf, proof.revision)
	binary.BigEndian.PutUint64(buf[diskRowExpiryAt:], proof.expiry)
	binary.BigEndian.PutUint64(buf[diskRowRunAt:], proof.run)
	copy(buf[diskRowHandleAt:], proof.handle[:])
	binary.BigEndian.PutUint32(buf[diskRowUsageAt:], row.Document.Signals.Usage)
	binary.BigEndian.PutUint64(buf[diskRowUpdatedAt:], uint64(row.Document.Signals.UpdatedAt)) //nolint:gosec // Preserve signed bits.
	for i, text := range diskText(row) {
		at := diskRowLengthsAt + i*diskFieldBytes
		binary.BigEndian.PutUint16(buf[at:], uint16(len(text))) //nolint:gosec // Total encoded size is below uint16 range.
		buf = append(buf, text...)
	}
	return buf
}

func readDiskProof(raw []byte) (diskProof, error) {
	if len(raw) < diskRowTextAt {
		return diskProof{}, errDiskSchema
	}
	var handle uuid.UUID
	copy(handle[:], raw[diskRowHandleAt:diskRowUsageAt])
	return diskProof{
		revision: binary.BigEndian.Uint64(raw), expiry: binary.BigEndian.Uint64(raw[diskRowExpiryAt:]),
		run: binary.BigEndian.Uint64(raw[diskRowRunAt:]), handle: handle,
	}, nil
}

func diskDecodeText(raw []byte) ([diskRowFieldCount]string, error) {
	var ends [diskRowFieldCount]int
	var fields [diskRowFieldCount]string
	end := diskRowTextAt
	for i := range ends {
		end += int(binary.BigEndian.Uint16(raw[diskRowLengthsAt+i*diskFieldBytes:]))
		ends[i] = end - diskRowTextAt
	}
	if end != len(raw) {
		return fields, errDiskSchema
	}
	text := string(raw[diskRowTextAt:end]) // One owned allocation, not one per string.
	start := 0
	for i, next := range ends {
		fields[i], start = text[start:next], next
	}
	return fields, nil
}

func decodeDiskRow(raw []byte, proof diskProof) (DiskRow, error) {
	fields, err := diskDecodeText(raw)
	if err != nil {
		return DiskRow{}, err
	}
	row := DiskRow{
		Identity: fields[0], Incarnation: fields[1],
		ExpiresAt: diskTimeFromKey(proof.expiry), Run: proof.run, Revision: proof.revision,
		Document: Document{
			ID: proof.handle.String(), StableKey: fields[2], Name: fields[3], Plugin: fields[4],
			Connection: fields[5], Kind: fields[6], Namespace: fields[7], NavigationKind: fields[8],
			Aliases: Context{Plugin: fields[9], Connection: fields[10], Kind: fields[11], Namespace: fields[12]},
			Signals: Signals{
				Usage:     binary.BigEndian.Uint32(raw[diskRowUsageAt:]),
				UpdatedAt: int64(binary.BigEndian.Uint64(raw[diskRowUpdatedAt:])), //nolint:gosec // Restore signed bits.
			},
		},
	}
	return row, nil
}

// Row loads a live proof. An expired or retired proof is absent even
// before maintenance reclaims its bytes.
func (r *DiskRead) Row(partition, row uint64) (DiskRow, bool, error) {
	var empty DiskRow
	b := r.partition(partition).rows
	if b == nil {
		return empty, false, nil
	}
	key := diskNumber(row)
	raw := b.Get(key[:])
	if raw == nil {
		return empty, false, nil
	}
	proof, err := readDiskProof(raw)
	if err != nil || proof.expiry <= diskTime(r.now) {
		return empty, false, err
	}
	if cached, ok := r.cache.get(proof.revision); ok {
		return cached, true, nil
	}
	loaded, err := decodeDiskRow(raw, proof)
	if err != nil {
		return empty, false, err
	}
	r.cache.put(&loaded)
	return loaded, true, nil
}

// NextExpiry returns the earliest retained deadline at or after from, or zero.
// This includes expired proofs not yet reclaimed by Prune. Run zero's coverage
// keys group all rows with the same deadline, so no row scan is needed.
func (r *DiskRead) NextExpiry(partition uint64, from time.Time) time.Time {
	part := r.partition(partition).bucket
	if part == nil {
		return time.Time{}
	}
	key := diskLocation(0, diskTime(from))
	k, _ := part.Bucket(diskCounts).Cursor().Seek(key[:])
	if len(k) != diskLocationBytes || binary.BigEndian.Uint64(k) != 0 {
		return time.Time{}
	}
	return diskTimeFromKey(binary.BigEndian.Uint64(k[diskRowKeyBytes:]))
}

// Coverage counts live rows last attested by run. Run zero counts the whole
// partition. The fast path reads an aggregate and the first deadline bucket;
// if the first deadline expired, only aggregated expired deadlines are read.
func (r *DiskRead) Coverage(partition, run uint64) (int, error) {
	part := r.partition(partition).bucket
	if part == nil {
		return 0, nil
	}
	return diskCoverage(r.ctx, part.Bucket(diskCounts), run, diskTime(r.now))
}

func diskCoverage(ctx context.Context, counts *bolt.Bucket, run, now uint64) (int, error) {
	prefix := diskNumber(run)
	c := counts.Cursor()
	k, v := c.Seek(prefix[:])
	if !bytes.Equal(k, prefix[:]) {
		return 0, nil
	}
	count := diskCount(v)
	for k, v = c.Next(); len(k) == diskLocationBytes && bytes.HasPrefix(k, prefix[:]); k, v = c.Next() {
		if binary.BigEndian.Uint64(k[diskRowKeyBytes:]) > now {
			break
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		count -= diskCount(v)
	}
	return count, nil
}

func diskCount(v []byte) int {
	if v == nil {
		return 0
	}
	return int(binary.BigEndian.Uint64(v)) //nolint:gosec // Count is bounded by the database byte limit.
}

func (w *diskWriter) changeDiskCount(key []byte, delta int) error {
	previous := w.counts.Get(key)
	n := diskCount(previous) + delta
	if n == 0 {
		w.budgetDelta -= int64(len(key) + diskRowKeyBytes + diskBudgetLeafBytes)
		return w.counts.Delete(key)
	}
	if n < 0 {
		return errDiskSchema
	}
	if previous == nil {
		w.budgetDelta += int64(len(key) + diskRowKeyBytes + diskBudgetLeafBytes)
	}
	value := diskNumber(uint64(n))
	return w.counts.Put(key, value[:])
}

func (w *diskWriter) changeDiskCoverage(proof diskProof, delta int) error {
	for _, run := range [...]uint64{0, proof.run} {
		key := diskLocation(run, proof.expiry)
		if err := w.changeDiskCount(key[:diskRowKeyBytes], delta); err != nil {
			return err
		}
		if err := w.changeDiskCount(key[:], delta); err != nil {
			return err
		}
	}
	return nil
}
