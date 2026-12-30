package resource

import (
	"iter"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// While a session reads its first snapshot, each view is told the rows it holds so far, as chunks of the snapshot that the view is told the end of when the session commits it. The first
// chunk carries the status, which says that the rows are some of the list; the end follows with the rows that no chunk held (syncLocked). A reset takes them all back.

// stageRowLocked keeps the order in which the rows of the first snapshot arrived. A row that a later one replaced stays in the order and is passed over. A source that lists the same rows over
// and over has the replaced ones dropped, which starts the views again.
func (s *sourceSession) stageRowLocked(header *sourceMemberHeader) {
	if s.hasSnapshot || s.object != nil {
		return
	}
	s.stagedOrder = append(s.stagedOrder, header)
	if len(s.stagedOrder) <= 2*len(s.staging)+sourceViewChunkRecords {
		return
	}
	s.stagedOrder = slices.DeleteFunc(s.stagedOrder, func(staged *sourceMemberHeader) bool { return s.staging[staged.key].header != staged })
	for _, v := range s.views {
		v.restartStreamed("sourceReset", "Source snapshot repeats its rows.")
	}
}

// offerRowsLocked wakes the view's worker for the first rows of a loading session, and then for each full chunk of them. It does nothing for a view that waits for its listener, or that reads a
// part: the session of a part holds its snapshot. A connection of a list of several gives its first rows once, whole. The caller holds the session's lock.
func (v *sourceView) offerRowsLocked() {
	if v.member != nil {
		v.member.tell(v) // How many rows there are at least: a list that has no room for them reads no more.
		return
	}
	if v.session.hasSnapshot || v.awaitListener || v.part != nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	ready := len(v.session.stagedOrder) - v.streamed
	if !v.closed && ready > 0 && (v.streamed == 0 || ready >= sourceViewChunkRecords) {
		v.rowsReady = true
		v.signal()
	}
}

// loadingRows is the next chunk of the rows that the session has read of its first snapshot, or no event when there is none to tell: a commit, a reset or a close that came first takes
// precedence, and rows that find no room now go with the end of the snapshot. It runs on the view's worker, which is what puts the view's events in order.
func (v *sourceView) loadingRows() (queuedSourceViewEvent, uint64) {
	var item queuedSourceViewEvent
	s := v.session
	if !s.lockAdmitted(true, false) {
		return item, 0
	}
	defer s.unlockAdmitted()
	if s.hasSnapshot || s.views[v.id] != v || !s.admitsLocked(v.owner) || !s.bindingCurrentLocked() {
		return item, 0
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed || v.control != nil || v.snapshotStatus != nil || v.streamed == len(s.stagedOrder) {
		return item, 0
	}
	if v.streamed == 0 {
		v.generation, v.sequence = uuid.NewString(), 0
	}
	event := newViewEvent(v.id, v.generation, strconv.FormatUint(v.sequence+1, 10), sourceEventSnapshot)
	if v.streamed == 0 {
		status := v.statusNowLocked()
		status.Count = resourcev2.Count{Kind: sourceCountUnknown, Value: nil}
		event.Status = &status
	}
	size, ok := sourceViewSize(event, viewdata.BatchBytes)
	if !ok {
		return item, 0
	}
	binding, _ := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
	next, charge := v.streamed, viewCharge{decode: 0, bytes: size}
	var members []sourceMember
	for ; next < len(s.stagedOrder) && len(members) < sourceViewChunkRecords; next++ {
		header := s.stagedOrder[next]
		member := s.staging[header.key]
		if member.header != header {
			continue
		}
		cost, valid := v.snapshotMemberTransient(member)
		row, fits := v.sourceViewRecordSize(member, binding.Representation, viewdata.BatchBytes-charge.bytes-1)
		if !valid || !fits {
			break
		}
		members = append(members, member)
		charge = charge.with(cost, row+1)
	}
	if len(members) == 0 || !v.transientLedger.reserve(charge.total()) {
		return item, 0
	}
	for _, member := range members {
		member.retain()
	}
	v.streamed = next
	v.sequence++
	v.rowsReady = len(s.stagedOrder)-next >= sourceViewChunkRecords
	item.event, item.members, item.transient, item.bytes = event, members, charge.total(), charge.bytes
	item.target, item.binding, item.generation = s.target, binding.Representation, s.pluginGeneration.generationID
	item.named = s.searchNamed
	return item, v.deliveryRevision
}

// unstreamedLocked are the rows of the snapshot that a view is told at its end, when it was told the first of them while the snapshot was read, and how many there are at most: those it was not
// told, and those that it was told without the visuals that the host knows since the commit.
func (s *sourceSession) unstreamedLocked(streamed int) (iter.Seq[sourceMember], int) {
	return func(yield func(sourceMember) bool) {
		for i, header := range s.stagedOrder {
			if i < streamed && s.coordinator.ctrl.visualsOf(header.key) == nil {
				continue
			}
			if member := s.members[header.key]; member.header == header && !yield(member) {
				return
			}
		}
	}, len(s.stagedOrder)
}

// restartStreamed takes back the rows that the view was told of a snapshot that is still read, so that it is told them again from the first.
func (v *sourceView) restartStreamed(reason, message string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.streamed > 0 && !v.closed && !v.retirementPendingLocked() {
		v.queueResetLocked(reason, message)
	}
}

// withdrawStreamedLocked takes back the rows that the view was told of a snapshot that it cannot be told the end of. What the view is told next is of another generation.
func (v *sourceView) withdrawStreamedLocked() {
	if v.streamed > 0 {
		v.queueResetLocked("resync", "Source view resynchronized.")
		v.generation = uuid.NewString()
	}
}

// bindingCurrentLocked says that the plugin and the authority that the session reads through are still the live ones, which a commit asks of every row (prevalidateFrameReference).
func (s *sourceSession) bindingCurrentLocked() bool {
	c, t := s.coordinator.ctrl, s.target
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	return c.currentGenerationLocked(s.ctx, s.pluginID, s.pluginGeneration) == nil && c.authorityCurrentLocked(s.pluginID, t.Route, t.Provider, t.Type, t.Authority)
}
