package namesearch

import (
	"context"
	"encoding/binary"
	"errors"
	"time"

	"github.com/google/uuid"
	bolt "go.etcd.io/bbolt"
)

const (
	maxDiskPageRows    = 256
	maxDiskBatchBytes  = 4 << 20
	diskPostingFill    = 0.82
	diskSequentialFill = 0.85
	diskPageWordBits   = 64
	// Per-key node/leaf and allocator overhead. This is a work budget, not a
	// physical space estimate; bbolt enforces the latter separately.
	diskPostingOverhead = 48
)

// DiskAdmission describes committed input, not the number of distinct rows.
// Retained counts the live partition, and RunRetained counts the first input's
// run. Quota is true only if capacity rejected the entire nonempty page.
// Replaced means a commit withdrew a previous handle from the partition.
// Revision is the highest receipt revision committed by this page, or zero
// if no input was committed.
type DiskAdmission struct {
	Admitted    int
	Omitted     int
	Retained    int
	RunRetained int
	Quota       bool
	Replaced    bool
	Revision    uint64
	included    diskPageBits
}

type diskPageBits [maxDiskPageRows / diskPageWordBits]uint64

// Includes reports whether the page committed the input at index.
func (a DiskAdmission) Includes(index int) bool {
	return index >= 0 && index < maxDiskPageRows &&
		a.included[index/diskPageWordBits]&(uint64(1)<<(index%diskPageWordBits)) != 0
}

type diskWriter struct {
	partition    uint64
	rows         *bolt.Bucket
	identity     *bolt.Bucket
	postings     *bolt.Bucket
	counts       *bolt.Bucket
	handles      *bolt.Bucket
	expiry       *bolt.Bucket
	batchCompact bool
	compact      map[diskCompactBlock]diskCompactDelta
}

func newDiskWriter(tx *bolt.Tx, part *bolt.Bucket, id uint64) diskWriter {
	w := diskWriter{
		partition: id, rows: part.Bucket(diskRows), identity: part.Bucket(diskIdentities),
		postings: part.Bucket(diskPostings), counts: part.Bucket(diskCounts),
		handles: tx.Bucket(diskHandles), expiry: tx.Bucket(diskExpiry), batchCompact: false, compact: nil,
	}
	w.rows.FillPercent, w.expiry.FillPercent = diskSequentialFill, diskSequentialFill
	w.postings.FillPercent = diskPostingFill
	return w
}

// WritePage writes one bounded native page. Normal pages commit in one
// transaction. A page with large posting work splits into bounded atomic
// batches. A failed batch leaves all its previous proofs and postings intact.
// Older runs cannot displace live proofs from newer runs. Expired proofs get
// fresh handles even when the new row carries the same incarnation.
func (s *DiskStore) WritePage(ctx context.Context, partition uint64, rows []DiskRow) (DiskAdmission, error) {
	var report DiskAdmission
	if len(rows) > maxDiskPageRows {
		return report, ErrDiskPage
	}
	if len(rows) == 0 {
		err := s.View(ctx, func(read *DiskRead) error {
			var countErr error
			report.Retained, countErr = read.Coverage(partition, 0)
			return countErr
		})
		return report, err
	}
	run := rows[0].Run
	capacity, rejected := false, false
	pageSize := len(rows)
	for len(rows) != 0 {
		batch, err := s.writeDiskBatch(ctx, partition, rows, run, pageSize-len(rows))
		if batch.retained.valid {
			report.Retained, report.RunRetained = batch.retained.total, batch.retained.run
		}
		rejected = rejected || batch.rejected
		switch {
		case errors.Is(err, ErrDiskQuota):
			capacity = true
			if batch.processed == 0 {
				batch.processed = len(rows)
			}
			report.Omitted += batch.processed
		case err != nil:
			report.Omitted += len(rows)
			return report, err
		default:
			report.Admitted += batch.admitted
			report.Omitted += batch.processed - batch.admitted
			report.Replaced = report.Replaced || batch.replaced
			if batch.admitted != 0 {
				report.Revision = batch.revision
				for i, bits := range batch.included {
					report.included[i] |= bits
				}
			}
		}
		rows = rows[batch.processed:]
	}
	report.Quota = capacity && !rejected && report.Admitted == 0
	return report, nil
}

type diskBatch struct {
	processed, admitted int
	rejected, replaced  bool
	retained            diskRetention
	revision            uint64
	included            diskPageBits
}

type diskRetention struct {
	total, run int
	valid      bool
}

func (w *diskWriter) retention(ctx context.Context, run, now uint64) (diskRetention, error) {
	total, err := diskCoverage(ctx, w.counts, 0, now)
	if err != nil {
		return diskRetention{}, err
	}
	if run == 0 {
		return diskRetention{total: total, run: 0, valid: true}, nil
	}
	count, err := diskCoverage(ctx, w.counts, run, now)
	return diskRetention{total: total, run: count, valid: err == nil}, err
}

func (s *DiskStore) writeDiskBatch(ctx context.Context, partition uint64, rows []DiskRow, run uint64, start int) (diskBatch, error) {
	var batch diskBatch
	var before, after diskRetention
	err := s.update(ctx, false, func(tx *bolt.Tx) error {
		part := diskPartition(tx.Bucket(diskPartitions), tx.Bucket(diskRetired), partition)
		if part == nil {
			return ErrDiskPartition
		}
		w := newDiskWriter(tx, part, partition)
		w.batchCompact = len(rows) > 1
		now := time.Now()
		var applyErr error
		before, applyErr = w.retention(ctx, run, diskTime(now))
		if applyErr != nil {
			return applyErr
		}
		if !s.canAppend(tx) {
			return ErrDiskQuota
		}
		batch, applyErr = w.writeRows(ctx, rows, now, start)
		if applyErr != nil {
			return applyErr
		}
		if flushErr := w.flushCompact(); flushErr != nil {
			return flushErr
		}
		batch.revision = w.handles.Sequence()
		after, applyErr = w.retention(ctx, run, diskTime(now))
		return applyErr
	})
	batch.retained = before
	if err == nil && batch.admitted != 0 {
		batch.retained = after
	}
	return batch, err
}

func (w *diskWriter) writeRows(ctx context.Context, rows []DiskRow, now time.Time, start int) (diskBatch, error) {
	var batch diskBatch
	var work int
	for i := range rows {
		if err := ctx.Err(); err != nil {
			return batch, err
		}
		plan, valid, err := w.planUpsert(&rows[i], now)
		if err != nil {
			return batch, err
		}
		if !valid || plan.work > maxDiskBatchBytes {
			batch.rejected = true
			batch.processed++
			continue
		}
		if work+plan.work > maxDiskBatchBytes {
			break
		}
		if applyErr := w.upsert(&plan); applyErr != nil {
			return batch, applyErr
		}
		work += plan.work
		batch.processed++
		batch.admitted++
		input := start + i
		batch.included[input/diskPageWordBits] |= uint64(1) << (input % diskPageWordBits)
		batch.replaced = batch.replaced || plan.replace
	}
	if batch.admitted == 0 {
		return batch, errDiskNoChange
	}
	return batch, nil
}

type diskPostingEntry struct {
	groups []string
	rank   string
}

func newDiskPostingEntry(d *Document) diskPostingEntry {
	groups, rank := diskIndexEntry(*d)
	return diskPostingEntry{groups: groups, rank: rank}
}

func (entry diskPostingEntry) work() int {
	keySuffix := len(entry.rank) + diskRowKeyBytes
	var total int
	for _, group := range entry.groups {
		if diskCompactPosting(group) {
			total += len(group) + diskLocationBytes + diskPostingOverhead
			continue
		}
		if len(group)+keySuffix > bolt.MaxKeySize {
			return maxDiskBatchBytes + 1
		}
		total += len(group) + keySuffix + diskPostingOverhead
	}
	return total
}

func (w *diskWriter) changePostings(row uint64, entry diskPostingEntry, add bool) error {
	id := diskNumber(row)
	var scratch [diskPostingScratch]byte
	key := scratch[:0]
	for _, group := range entry.groups {
		if diskCompactPosting(group) {
			if err := w.changeCompact(row, group, add); err != nil {
				return err
			}
			continue
		}
		key = append(key[:0], group...)
		key = append(key, entry.rank...)
		key = append(key, id[:]...)
		var err error
		if add {
			err = w.postings.Put(key, nil) // bbolt owns the key copy, not scratch.
		} else {
			err = w.postings.Delete(key)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type diskUpsert struct {
	oldRowID uint64
	row      DiskRow
	rowID    uint64
	size     int
	work     int
	replace  bool
	proof    diskProof
	previous diskProof
	withdraw diskPostingEntry
	publish  diskPostingEntry
}

func (w *diskWriter) planUpsert(input *DiskRow, now time.Time) (diskUpsert, bool, error) {
	var plan diskUpsert
	if input.Run == 0 || input.Identity == "" || len(input.Identity) > bolt.MaxKeySize ||
		input.Document.Name == "" || len(input.Document.Name) > maxNameBytes || !input.ExpiresAt.After(now) {
		return plan, false, nil
	}
	size := diskEncodedSize(input)
	if size > diskRowMaxBytes {
		return plan, false, nil
	}
	rowID, raw, err := w.byIdentity(input.Identity)
	if err != nil {
		return plan, false, err
	}
	plan.row, plan.size, plan.work = *input, size, size+diskPostingOverhead
	plan.proof.expiry, plan.proof.run = diskTime(input.ExpiresAt), input.Run
	if raw != nil {
		valid, readErr := plan.usePrevious(raw, rowID, diskTime(now))
		if readErr != nil || !valid {
			return plan, valid, readErr
		}
	}
	if plan.rowID == 0 {
		plan.proof.handle, err = uuid.NewRandom()
		if err != nil {
			return plan, false, err
		}
		plan.row.Document.ID = plan.proof.handle.String()
	}
	if plan.rowID == 0 || len(plan.withdraw.groups) != 0 {
		plan.publish = newDiskPostingEntry(&plan.row.Document)
		if len(plan.publish.groups) == 0 {
			return plan, false, nil
		}
	}
	plan.work += plan.publish.work() + plan.withdraw.work()
	return plan, true, nil
}

func (p *diskUpsert) usePrevious(raw []byte, rowID uint64, now uint64) (bool, error) {
	prev, err := readDiskProof(raw)
	if err != nil {
		return false, err
	}
	old, err := decodeDiskRow(raw, prev)
	if err != nil {
		return false, err
	}
	live := prev.expiry > now
	same := p.row.Incarnation == old.Incarnation
	if (live && p.proof.run < prev.run) || (!same && p.proof.run == prev.run) {
		return false, nil
	}
	p.previous, p.oldRowID = prev, rowID
	if same && live {
		p.rowID, p.proof.handle, p.row.Document.ID = rowID, prev.handle, old.Document.ID
		if p.row.Document != old.Document {
			p.withdraw = newDiskPostingEntry(&old.Document)
		}
	} else {
		p.replace = true
		p.withdraw = newDiskPostingEntry(&old.Document)
	}
	return true, nil
}

func (w *diskWriter) upsert(p *diskUpsert) error {
	rowID := p.rowID
	if p.replace {
		if err := w.changePostings(p.oldRowID, p.withdraw, false); err != nil {
			return err
		}
		if err := w.erase(p.oldRowID, p.row.Identity, p.previous); err != nil {
			return err
		}
	} else if err := w.changePostings(rowID, p.withdraw, false); err != nil {
		return err
	}
	if rowID == 0 {
		var err error
		rowID, err = w.allocateRow(p)
		if err != nil {
			return err
		}
	}
	if err := w.changePostings(rowID, p.publish, true); err != nil {
		return err
	}
	if err := w.refreshDeadline(rowID, p); err != nil {
		return err
	}
	var err error
	p.proof.revision, err = w.handles.NextSequence()
	if err != nil {
		return err
	}
	key := diskNumber(rowID)
	return w.rows.Put(key[:], encodeDiskRow(&p.row, p.proof, p.size))
}

func (w *diskWriter) allocateRow(p *diskUpsert) (uint64, error) {
	rowID, seqErr := w.rows.NextSequence()
	if seqErr != nil {
		return 0, seqErr
	}
	id := diskNumber(rowID)
	if err := w.identity.Put([]byte(p.row.Identity), id[:]); err != nil {
		return 0, err
	}
	loc := diskLocation(w.partition, rowID)
	if err := w.handles.Put(p.proof.handle[:], loc[:]); err != nil {
		return 0, err
	}
	return rowID, nil
}

func (w *diskWriter) refreshDeadline(rowID uint64, p *diskUpsert) error {
	old, next := p.previous, p.proof
	if p.rowID != 0 {
		if old.expiry == next.expiry && old.run == next.run {
			return nil
		}
		if err := w.removeDeadline(rowID, old); err != nil {
			return err
		}
	}
	key := diskDeadlineKey(next.expiry, w.partition, rowID)
	if err := w.expiry.Put(key[:], nil); err != nil {
		return err
	}
	return changeDiskCoverage(w.counts, next, 1)
}

func (w *diskWriter) removeDeadline(rowID uint64, proof diskProof) error {
	key := diskDeadlineKey(proof.expiry, w.partition, rowID)
	if err := w.expiry.Delete(key[:]); err != nil {
		return err
	}
	return changeDiskCoverage(w.counts, proof, -1)
}

func (w *diskWriter) erase(rowID uint64, identity string, proof diskProof) error {
	if err := w.removeDeadline(rowID, proof); err != nil {
		return err
	}
	if err := w.handles.Delete(proof.handle[:]); err != nil {
		return err
	}
	if err := w.identity.Delete([]byte(identity)); err != nil {
		return err
	}
	key := diskNumber(rowID)
	return w.rows.Delete(key[:])
}

func (w *diskWriter) byIdentity(identity string) (uint64, []byte, error) {
	id := w.identity.Get([]byte(identity))
	if id == nil {
		return 0, nil, nil
	}
	if len(id) != diskRowKeyBytes {
		return 0, nil, errDiskSchema
	}
	raw := w.rows.Get(id)
	if raw == nil {
		return 0, nil, errDiskSchema
	}
	return binary.BigEndian.Uint64(id), raw, nil
}
