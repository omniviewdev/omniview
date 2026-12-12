package namesearch

import (
	"bytes"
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
// OwnerQuota identifies saturation by the owner limit, not the file limit.
// Replaced means a commit withdrew a previous handle from the partition.
// Revision is the highest receipt revision committed by this page, or zero
// if no input was committed.
type DiskAdmission struct {
	Admitted    int
	Omitted     int
	Retained    int
	RunRetained int
	Quota       bool
	OwnerQuota  bool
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
	partition   uint64
	rows        *bolt.Bucket
	identity    *bolt.Bucket
	postings    *bolt.Bucket
	counts      *bolt.Bucket
	handles     *bolt.Bucket
	expiry      *bolt.Bucket
	compact     *diskCompactBatch
	postCursor  *bolt.Cursor
	identityCur *bolt.Cursor
	postKey     []byte
	identityKey []byte
	withdraw    diskPostingEntry
	budgetDelta int64
	publish     diskPostingEntry
}

func newDiskWriter(tx *bolt.Tx, part *bolt.Bucket, id uint64) diskWriter {
	var w diskWriter
	w.partition, w.rows, w.identity = id, part.Bucket(diskRows), part.Bucket(diskIdentities)
	w.postings, w.counts = part.Bucket(diskPostings), part.Bucket(diskCounts)
	w.handles, w.expiry = tx.Bucket(diskHandles), tx.Bucket(diskExpiry)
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
	instanceQuota, ownerQuota, rejected := false, false, false
	pageSize := len(rows)
	for len(rows) != 0 {
		batch, err := s.writeDiskBatch(ctx, partition, rows, run, pageSize-len(rows))
		if batch.retained.valid {
			report.Retained, report.RunRetained = batch.retained.total, batch.retained.run
		}
		rejected = rejected || batch.rejected
		switch {
		case err == nil:
			report.addCommittedBatch(&batch)
		case errors.Is(err, ErrDiskQuota), errors.Is(err, ErrDiskOwnerQuota):
			if errors.Is(err, ErrDiskOwnerQuota) {
				ownerQuota = true
			} else {
				instanceQuota = true
			}
			if batch.processed == 0 {
				batch.processed = len(rows)
			}
			report.Omitted += batch.processed
		default:
			report.Omitted += len(rows)
			return report, err
		}
		rows = rows[batch.processed:]
	}
	report.Quota = (instanceQuota || ownerQuota) && !rejected && report.Admitted == 0
	report.OwnerQuota = report.Quota && !instanceQuota
	return report, nil
}

type diskBatch struct {
	processed, admitted int
	rejected, replaced  bool
	retained            diskRetention
	revision            uint64
	included            diskPageBits
}

func (a *DiskAdmission) addCommittedBatch(batch *diskBatch) {
	a.Admitted += batch.admitted
	a.Omitted += batch.processed - batch.admitted
	a.Replaced = a.Replaced || batch.replaced
	if batch.admitted == 0 {
		return
	}
	a.Revision = batch.revision
	for i, bits := range batch.included {
		a.included[i] |= bits
	}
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
		if len(rows) > 1 {
			w.compact = &s.compact
			defer s.compact.reset()
		}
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
		if flushErr := w.flushCompact(ctx); flushErr != nil {
			return flushErr
		}
		if err := s.changePartitionBudget(tx, part, w.budgetDelta); err != nil {
			return err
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

func (w *diskWriter) postingsCursor() *bolt.Cursor {
	if w.postCursor == nil {
		w.postCursor = w.postings.Cursor()
	}
	return w.postCursor
}

func (entry *diskPostingEntry) work() int {
	rankedSuffix := len(entry.rank) + diskRowKeyBytes
	// Charge a full expanded bitmap for each edit, even if the final
	// value is sparse or the transaction combines several edits.
	var total int
	for _, ref := range entry.groups {
		group := entry.group(ref)
		suffix, value := rankedSuffix, 0
		if diskCompactKind(group[0]) {
			suffix, value = diskCompactLongBlockBytes, diskCompactValueBytes
		}
		if len(group)+suffix > bolt.MaxKeySize {
			return maxDiskBatchBytes + 1
		}
		total += len(group) + suffix + value + diskPostingOverhead
	}
	for _, gram := range entry.grams {
		total += diskGramKeySize(gram) + diskCompactLongBlockBytes + diskCompactValueBytes + diskPostingOverhead
	}
	return total
}

func (w *diskWriter) changePostings(row uint64, entry *diskPostingEntry, add bool) error {
	id := diskNumber(row)
	for _, ref := range entry.groups {
		group := entry.group(ref)
		if diskCompactKind(group[0]) {
			if err := w.changeCompact(row, group, 0, add); err != nil {
				return err
			}
			continue
		}
		key := w.postKey[:0]
		key = append(key, group...)
		key = append(key, entry.rank...)
		key = append(key, id[:]...)
		w.postKey = key
		if err := w.changeRanked(key, add); err != nil {
			return err
		}
	}
	for _, gram := range entry.grams {
		if err := w.changeCompact(row, nil, gram, add); err != nil {
			return err
		}
	}
	return nil
}

func (w *diskWriter) changeRanked(key []byte, add bool) error {
	if add {
		w.budgetDelta += int64(len(key) + diskBudgetLeafBytes)
		return w.postings.Put(key, nil) // bbolt owns the key copy.
	}
	cursor := w.postingsCursor()
	if found, _ := cursor.Seek(key); bytes.Equal(found, key) {
		w.budgetDelta -= int64(len(key) + diskBudgetLeafBytes)
		return cursor.Delete()
	}
	return nil
}

type diskUpsert struct {
	oldRowID uint64
	row      DiskRow
	identity []byte // Borrows the writer's key scratch until this plan is applied.
	rowID    uint64
	size     int
	oldSize  int
	work     int
	replace  bool
	proof    diskProof
	previous diskProof
	withdraw bool
	publish  bool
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
	plan.identity = w.identityBytes(input.Identity)
	rowID, raw, err := w.byIdentity(plan.identity)
	if err != nil {
		return plan, false, err
	}
	plan.row, plan.size, plan.work = *input, size, size+diskPostingOverhead
	plan.proof.expiry, plan.proof.run = diskTime(input.ExpiresAt), input.Run
	if raw != nil {
		valid, readErr := w.usePrevious(&plan, raw, rowID, diskTime(now))
		if readErr != nil || !valid {
			return plan, valid, readErr
		}
	}
	if plan.rowID == 0 {
		plan.proof.handle, err = uuid.NewRandom()
		if err != nil {
			return plan, false, err
		}
		if plan.replace && plan.proof.handle == plan.previous.handle {
			return plan, false, errDiskHandleCollision
		}
		plan.row.Document.ID = plan.proof.handle.String()
	}
	if plan.rowID == 0 || plan.withdraw {
		if !w.publish.prepare(&plan.row.Document) {
			return plan, false, nil
		}
		plan.publish = true
		plan.work += w.publish.work()
	}
	if plan.withdraw {
		plan.work += w.withdraw.work()
	}
	return plan, true, nil
}

func (w *diskWriter) usePrevious(p *diskUpsert, raw []byte, rowID uint64, now uint64) (bool, error) {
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
	p.oldSize = len(raw)
	if same && live {
		p.rowID, p.proof.handle, p.row.Document.ID = rowID, prev.handle, old.Document.ID
		if p.row.Document != old.Document {
			p.withdraw = w.withdraw.prepare(&old.Document)
		}
	} else {
		p.replace = true
		p.withdraw = w.withdraw.prepare(&old.Document)
	}
	return true, nil
}

func (w *diskWriter) upsert(p *diskUpsert) error {
	rowID := p.rowID
	if p.withdraw {
		if err := w.changePostings(p.oldRowID, &w.withdraw, false); err != nil {
			return err
		}
	}
	if p.replace {
		if err := w.erase(p.oldRowID, p.identity, p.previous, p.oldSize); err != nil {
			return err
		}
	}
	if rowID == 0 {
		var err error
		rowID, err = w.allocateRow(p)
		if err != nil {
			return err
		}
		w.budgetDelta += diskRowBudget(p.size, len(p.row.Identity))
	} else {
		w.budgetDelta += int64(p.size - p.oldSize)
	}
	if p.publish {
		if err := w.changePostings(rowID, &w.publish, true); err != nil {
			return err
		}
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
	if err := w.identity.Put(p.identity, id[:]); err != nil {
		return 0, err
	}
	if err := putDiskHandle(w.handles, p.proof.handle, w.partition, rowID); err != nil {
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
	return w.changeDiskCoverage(next, 1)
}

func (w *diskWriter) removeDeadline(rowID uint64, proof diskProof) error {
	key := diskDeadlineKey(proof.expiry, w.partition, rowID)
	if err := w.expiry.Delete(key[:]); err != nil {
		return err
	}
	return w.changeDiskCoverage(proof, -1)
}

func (w *diskWriter) erase(rowID uint64, identity []byte, proof diskProof, size int) error {
	if err := w.removeDeadline(rowID, proof); err != nil {
		return err
	}
	if err := deleteDiskHandle(w.handles, proof.handle); err != nil {
		return err
	}
	if err := w.identity.Delete(identity); err != nil {
		return err
	}
	w.budgetDelta -= diskRowBudget(size, len(identity))
	key := diskNumber(rowID)
	return w.rows.Delete(key[:])
}

func (w *diskWriter) identityBytes(identity string) []byte {
	w.identityKey = append(w.identityKey[:0], identity...)
	return w.identityKey
}

func (w *diskWriter) byIdentity(key []byte) (uint64, []byte, error) {
	if w.identityCur == nil {
		w.identityCur = w.identity.Cursor()
	}
	found, id := w.identityCur.Seek(key)
	if id == nil || !bytes.Equal(found, key) {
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
