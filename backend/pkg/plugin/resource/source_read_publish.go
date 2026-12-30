package resource

import "github.com/omniviewdev/omniview/backend/pkg/apperror"

const (
	maxSourceReadMetadataBytes = 32 << 20
	maxSourceReadDirtyKeys     = 1024
	maxSourceReadDirtyBytes    = 1 << 20
	maxSourceReadPreimages     = 2048
	maxSourceReadPreimageBytes = 16 << 20
	sourceReadPreimageOverhead = 192
	sourceReadDirtyOverhead    = 320
)

type sourceReadChangeCause string

const (
	sourceReadUpsert  sourceReadChangeCause = "upsert"
	sourceReadStaled  sourceReadChangeCause = "staled"
	sourceReadRemoved sourceReadChangeCause = "removed"
	sourceReadRetired sourceReadChangeCause = "retired"
)

type sourceReadChange struct {
	addressKey         string
	provenance         sourceReadProvenance
	cause              sourceReadChangeCause
	incarnationChanged bool
}

type sourceReadDirtyEntry struct {
	change        sourceReadChange
	before, after *string
}

func (e sourceReadDirtyEntry) bytes() int {
	p := e.change.provenance
	return sourceReadDirtyOverhead + len(e.change.addressKey) + len(p.bindingKey) + len(p.pluginGeneration) +
		len(p.sessionID) + len(p.generation) + sourceTokenBytes(p.sourceRevision) + sourceTokenBytes(e.before) + sourceTokenBytes(e.after)
}

func sourceTokenBytes(value *string) int {
	if value == nil {
		return 0
	}
	return len(*value)
}

type sourceReadDirty struct {
	entries map[string]sourceReadDirtyEntry
	bytes   int
	resetAt uint64
}

func (d *sourceReadDirty) release(ledger *sourceMemberLedger) {
	if d.bytes != 0 {
		ledger.release(d.bytes)
	}
	*d = sourceReadDirty{entries: nil, bytes: 0, resetAt: 0}
}

func (d *sourceReadDirty) reset(ledger *sourceMemberLedger, revision uint64) {
	d.release(ledger)
	d.resetAt = revision
}

func (d *sourceReadDirty) add(ledger *sourceMemberLedger, entry sourceReadDirtyEntry, revision uint64) {
	if d.resetAt != 0 {
		return
	}
	key := entry.change.addressKey
	old, exists := d.entries[key]
	bytes := 0
	if exists {
		entry.before = old.before
		bytes = -old.bytes()
	}
	bytes += entry.bytes()
	if (!exists && len(d.entries) >= maxSourceReadDirtyKeys) || bytes > maxSourceReadDirtyBytes-d.bytes ||
		(bytes > 0 && !ledger.reserveLimit(bytes, maxSourceReadMetadataBytes)) {
		d.reset(ledger, revision)
		return
	}
	if bytes < 0 {
		ledger.release(-bytes)
	}
	if d.entries == nil {
		d.entries = make(map[string]sourceReadDirtyEntry)
	}
	d.entries[key] = entry
	d.bytes += bytes
}

// View detaches the prefix in O(1). On abort, fold only changes since its
// start into that prefix; the last cause wins without losing baseline identity.
func (d *sourceReadDirty) merge(later *sourceReadDirty, ledger *sourceMemberLedger, revision uint64) sourceReadDirty {
	if reset := max(d.resetAt, later.resetAt); reset != 0 {
		d.release(ledger)
		later.reset(ledger, reset)
		return *later
	}
	if len(d.entries) == 0 {
		return *later
	}
	for _, entry := range later.entries {
		bytes := entry.bytes()
		ledger.release(bytes)
		later.bytes -= bytes
		d.add(ledger, entry, revision)
		if d.resetAt != 0 {
			break
		}
	}
	later.release(ledger)
	return *d
}

func (x *sourceReadSnapshot) changed(since sourceReadWatermark, visit func(sourceReadChange) error) error {
	s := x.interest.session
	s.mu.Lock()
	if err := x.checkLocked(); err != nil {
		s.mu.Unlock()
		x.traversed(false)
		return err
	}
	if since.epoch == "" || since != x.baseline || since.epoch != x.watermark.epoch || x.dirty.resetAt != 0 {
		s.mu.Unlock()
		return errSourceReadResetRequired
	}
	completed := false
	defer func() { x.traversed(completed) }()
	// The dirty charge includes the borrowed key backing and slice handles.
	// Account for them until the traversal returns, even after invalidation.
	size := x.dirty.bytes
	if !x.interest.reads().scratch.reserveLimit(size, maxSourceReadScratchBytes) {
		s.mu.Unlock()
		return apperror.Busy(errSourceReadLimit)
	}
	defer x.interest.reads().scratch.release(size)
	keys := make([]string, 0, len(x.dirty.entries))
	for key := range x.dirty.entries {
		keys = append(keys, key)
	}
	s.mu.Unlock()
	for _, key := range keys {
		change, err := x.changeAt(key)
		if err != nil {
			return err
		}
		if visitErr := visit(change); visitErr != nil {
			return visitErr
		}
	}
	completed = true
	return nil
}

func (x *sourceReadSnapshot) changeAt(key string) (sourceReadChange, error) {
	s := x.interest.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := x.checkLocked(); err != nil {
		return sourceReadChange{}, err
	}
	entry := x.dirty.entries[key]
	change := entry.change
	change.incarnationChanged = entry.before != nil && entry.after != nil && *entry.before != *entry.after
	change.provenance.sourceRevision = copySourceToken(change.provenance.sourceRevision)
	return change, nil
}

func (s *sourceSession) advanceReadLocked() {
	if s.graphRevision == ^uint64(0) {
		stale := s.readCurrentStale
		observed, refreshed := s.readObservedAt, s.readLastRefreshAt
		s.endReadEpochLocked(errSourceReadTransition)
		s.readCurrentStale = stale
		s.readObservedAt, s.readLastRefreshAt = observed, refreshed
	}
	s.graphRevision++
}

func (s *sourceSession) notifyReadLocked() {
	for i := range s.readers {
		select {
		case i.read.notify <- struct{}{}:
		default:
		}
	}
}

func (x *sourceReadSnapshot) preserveLocked(key string, old sourceReadMember) {
	if x.end != nil {
		return
	}
	if _, saved := x.undo[key]; saved {
		return
	}
	ledger := &x.interest.reads().metadata
	bytes := sourceReadPreimageOverhead + len(key)
	if len(x.undo) >= maxSourceReadPreimages || bytes+old.member.size > maxSourceReadPreimageBytes-x.undoBytes {
		x.end = errSourceReadLimit
	} else if !ledger.reserveLimit(bytes, maxSourceReadMetadataBytes) {
		x.end = apperror.Busy(errSourceReadLimit)
	}
	if x.end != nil {
		x.releasePreimagesLocked()
		return
	}
	if x.undo == nil {
		x.undo = make(map[string]sourceReadMember)
	}
	old.member.retain()
	x.undo[key] = old
	x.undoBytes += bytes + old.member.size
}

func (x *sourceReadSnapshot) releasePreimagesLocked() {
	x.coverageRef.release()
	x.coverageRef = nil
	if x.undo == nil {
		return
	}
	bytes := x.undoBytes
	for _, old := range x.undo {
		old.member.release()
		bytes -= old.member.size
	}
	x.interest.reads().metadata.release(bytes)
	x.undo, x.undoBytes = nil, 0
}

func (s *sourceSession) recordReadChangeLocked(key string, old sourceReadMember, cause sourceReadChangeCause, provenance sourceReadProvenance, incarnation *string) {
	var entry sourceReadDirtyEntry
	entry.change.addressKey, entry.change.cause, entry.change.provenance = key, cause, provenance
	entry.after = incarnation
	if old.member.header != nil {
		entry.before = old.member.header.reference.Incarnation
	}
	for i := range s.readers {
		state := i.read
		if x := state.active; x != nil {
			x.preserveLocked(key, old)
		} else if state.baseline.epoch == "" {
			// Until the first View, this interest can only take a baseline.
			continue
		}
		state.dirty.add(&i.reads().metadata, entry, s.graphRevision)
	}
}

func (s *sourceSession) recordReadUpsertLocked(key string, old sourceReadMember, next *sourceMemberHeader, stamp *sourceMemberProvenance) {
	provenance := sourceReadProvenance{sourceProvenanceIdentity: stamp.sourceProvenanceIdentity, sourceRevision: next.sourceRevision}
	s.recordReadChangeLocked(key, old, sourceReadUpsert, provenance, next.reference.Incarnation)
}

func (s *sourceSession) recordReadOmissionLocked(key string, old sourceReadMember, cause sourceReadChangeCause) {
	var incarnation *string
	if cause == sourceReadStaled {
		incarnation = old.member.header.reference.Incarnation
	}
	s.recordReadChangeLocked(key, old, cause, old.provenance(), incarnation)
}

func (s *sourceSession) recordReadUpdateLocked(key string, old, stale sourceMember, next *sourceMember, stamp *sourceMemberProvenance, removedRevisions map[string]*string) {
	before := sourceReadMember{member: old, stale: s.readCurrentStale}
	if old.header == nil {
		before = sourceReadMember{member: stale, stale: stale.header != nil}
	}
	if next != nil {
		s.recordReadUpsertLocked(key, before, next.header, stamp)
		return
	}
	provenance := before.provenance()
	if revision, fromBatch := removedRevisions[key]; fromBatch {
		provenance = sourceReadProvenance{sourceProvenanceIdentity: stamp.sourceProvenanceIdentity, sourceRevision: revision}
	}
	s.recordReadChangeLocked(key, before, sourceReadRemoved, provenance, nil)
}

func (s *sourceSession) trackReadReplacementLocked(exhausted bool, stamp *sourceMemberProvenance) {
	minChanges := len(s.staging)
	if exhausted {
		minChanges = max(minChanges, len(s.members)+len(s.stale))
	} else if !s.readCurrentStale {
		minChanges = max(minChanges, len(s.members))
	}
	if !s.trackReadBulkLocked(minChanges) {
		return
	}
	for key, member := range s.staging {
		s.recordReadUpsertLocked(key, s.readMemberLocked(key), member.header, stamp)
	}
	for key, member := range s.members {
		if _, seen := s.staging[key]; seen {
			continue
		}
		old := sourceReadMember{member: member, stale: s.readCurrentStale}
		if exhausted {
			s.recordReadOmissionLocked(key, old, sourceReadRetired)
		} else if !old.stale {
			s.recordReadOmissionLocked(key, old, sourceReadStaled)
		}
	}
	if exhausted {
		for key, member := range s.stale {
			if _, seen := s.staging[key]; !seen {
				old := sourceReadMember{member: member, stale: true}
				s.recordReadOmissionLocked(key, old, sourceReadRetired)
			}
		}
	}
}

func (s *sourceSession) staleReadRowsLocked() {
	if s.readCurrentStale {
		return
	}
	if s.trackReadBulkLocked(len(s.members)) {
		for key, member := range s.members {
			s.recordReadOmissionLocked(key, sourceReadMember{member: member, stale: false}, sourceReadStaled)
		}
	}
	s.readCurrentStale = true
}

// Every staged address changes, as does every previous member at a complete
// cutover. If that lower bound already exceeds both limits, no per-row work
// can help a reader. The source cutover can still publish normally.
func (s *sourceSession) trackReadBulkLocked(minChanges int) bool {
	if minChanges <= maxSourceReadDirtyKeys {
		return len(s.readers) != 0
	}
	needPreimages := false
	for interest := range s.readers {
		state := interest.read
		if state.baseline.epoch != "" || state.active != nil {
			state.dirty.reset(&interest.reads().metadata, s.graphRevision)
		}
		if x := state.active; x != nil && x.end == nil {
			if minChanges > maxSourceReadPreimages {
				x.end = errSourceReadLimit
				x.releasePreimagesLocked()
			} else {
				needPreimages = true
			}
		}
	}
	return needPreimages
}
