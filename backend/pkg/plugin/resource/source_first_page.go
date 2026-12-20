package resource

import (
	"context"
	"unsafe"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
)

// The snapshot owns the rows. Keep only their arrival order, including for a page reader that
// joins a loading collection after its first frame. The keys themselves belong to staging.
const stagingOrderBytes = sourceViewChunkRecords * int(unsafe.Sizeof(""))

func (s *sourceSession) rememberStagedKeyLocked(key string) {
	if s.hasSnapshot || s.object != nil || s.viewKey.Audience().None() || len(s.stagingOrder) == sourceViewChunkRecords {
		return
	}
	if s.stagingOrder == nil {
		if len(s.staging) != 0 || !s.memberLedger.reserve(stagingOrderBytes) {
			return
		}
		s.stagingOrder = make([]string, 0, sourceViewChunkRecords)
	}
	s.stagingOrder = append(s.stagingOrder, key)
}

func (s *sourceSession) dropStagingOrderLocked() {
	if s.stagingOrder != nil {
		s.stagingOrder = nil
		s.memberLedger.release(stagingOrderBytes)
	}
}

// Sync and the first nonempty frame can arrive in either order. Only the second of them
// wakes the view worker. Neither Open nor the stream waits for a page admission or decode.
func (v *sourceView) offerPageLocked() {
	if !v.waitingPage || len(v.session.stagingOrder) == 0 {
		return
	}
	v.waitingPage = false
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.closed && !v.synced && v.generation == "" {
		v.pagePending = true
		v.signal()
	}
}

// A page has its own admission key in the window queue. Its exact prefix depends on the
// reader's projection. A ticket for the collection or for another view cannot stand for it.
// The queue item owns the handles and their charges through dispatch, replay or discard.
type stagedPage struct {
	*sourceView
	stamp   readerStamp
	members []sourceMember
}

func (p *stagedPage) Admitter() viewdata.Admitter { return p }

func (p *stagedPage) AdmitDelivery(owner string) bool {
	if owner != p.owner || !p.lockAdmitted() {
		return false
	}
	p.unlockAdmitted()
	return true
}

func (p *stagedPage) admitReferences(ctx context.Context) error {
	for _, member := range p.members {
		target := referenceTarget(p.session.pluginID, p.stamp.target.Route, member.header.reference)
		if _, err := p.ctrl.boundary.Admit(ctx, observedWatchOperation, target); err != nil {
			return err
		}
	}
	return nil
}

// A policy answer for a retired staging attempt must not retire a replacement reader.
func (p *stagedPage) currentLocked() bool {
	s := p.session
	if s.closed || s.hasSnapshot || s.views[p.id] != p.sourceView || !p.stamp.same(s.stampLocked()) {
		return false
	}
	for _, member := range p.members {
		if s.staging[member.header.key].header != member.header {
			return false
		}
	}
	return true
}

// The stream validated every staged reference against the same provider, authority and
// type. Hold the live binding fence through enqueue, or through the delivery decision.
func (p *stagedPage) liveLocked() bool {
	s, c := p.session, p.ctrl
	t := p.stamp.target
	return c.currentGenerationLocked(s.ctx, s.pluginID, s.pluginGeneration) == nil &&
		c.authorityCurrentLocked(s.pluginID, t.Route, t.Provider, t.Type, t.Authority)
}

func (p *stagedPage) lockAdmitted() bool {
	s := p.session
	ticket, ok := s.lockReaderTicket(true, false, readerSelection{recipient: p.owner, pending: nil, page: p})
	if !ok {
		return false
	}
	p.ctrl.pluginsMu.RLock()
	if !ticket.admits(p.owner) || !p.liveLocked() {
		p.ctrl.pluginsMu.RUnlock()
		s.mu.Unlock()
		return false
	}
	s.ticket = ticket
	return true
}

func (p *stagedPage) unlockAdmitted() {
	p.ctrl.pluginsMu.RUnlock()
	p.session.unlockAdmitted()
}

// Size the actual projected row envelopes, reserving room for the larger (truncated)
// state up front. Like snapshot chunks, the page pins the session's already packed members
// and charges their decode scratch to this window. It never copies a provider's storage.
func (v *sourceView) stagedPageLocked() queuedSourceViewEvent {
	s := v.session
	var item queuedSourceViewEvent
	if s.closed || s.hasSnapshot || s.views[v.id] != v || len(s.stagingOrder) == 0 {
		return item
	}
	event := newViewEvent(v.id, uuid.NewString(), "1", viewdata.KindPage)
	status := sourceStatusOf(sourceStateSnapshotting, s.mode)
	status.Count.Kind = sourceCountUnknown
	status.Degraded = v.degraded()
	state := viewdata.StateOfPage(s.viewKey, s.coordinator.now(), true)
	event.Status, event.State = &status, &state
	size, fits := sourceViewSize(event, viewdata.BatchBytes)
	if !fits {
		return item
	}
	binding := s.staging[s.stagingOrder[0]].header.representation
	count, scratch := 0, size
	for _, key := range s.stagingOrder {
		member := s.staging[key]
		// Like a snapshot chunk, try a single indivisible row against its actual JSON
		// when the conservative bound alone would exclude it.
		bytes, ok := v.sourceViewRecordSize(member, binding, sourceViewQueueBytes-size-1, true)
		if !ok || count > 0 && bytes+1 > viewdata.BatchBytes-size {
			break
		}
		size += bytes + 1
		scratch += member.transient
		count++
		if size >= viewdata.BatchBytes {
			break
		}
	}
	if count == len(s.staging) {
		state.Truncated = viewdata.TruncationNone
	}
	if !v.transientLedger.reserve(scratch) {
		return item
	}
	members := make([]sourceMember, count)
	for i, key := range s.stagingOrder[:count] {
		members[i] = s.staging[key]
		members[i].retain()
	}
	item.page = &stagedPage{sourceView: v, stamp: s.stampLocked(), members: members}
	item.event, item.members, item.transient, item.bytes = event, members, scratch, size
	item.target, item.binding, item.generation = s.target, binding, s.pluginGeneration.generationID
	return item
}

// Run on the view worker. Admission calls out with no locks held. A snapshot, reset or
// close that wins the race takes precedence and this page never consumes a sequence.
func (v *sourceView) publishPage() {
	s := v.session
	s.mu.Lock()
	item := v.stagedPageLocked()
	s.mu.Unlock()
	if item.page == nil {
		return
	}
	if !item.page.lockAdmitted() {
		item.release(v.transientLedger)
		return
	}
	defer item.page.unlockAdmitted()
	v.mu.Lock()
	defer v.mu.Unlock()
	if !s.admitsLocked(v.owner) || v.closed || v.synced || v.generation != "" || len(v.queue) >= sourceViewQueueItems || item.bytes > sourceViewQueueBytes-v.bytes {
		item.release(v.transientLedger)
		return
	}
	v.queue = append(v.queue, item)
	v.bytes += item.bytes
	v.generation, v.sequence = item.event.ViewGeneration, 1
}

// A page has no second chunk. If the encoded event still exceeds one batch, keep the
// longest prefix that fits, including the limit marker. The original item releases all
// the pins; delivery asks only about the records the window can actually receive.
func (item *queuedSourceViewEvent) cutPage(event viewdata.Event) (viewdata.Event, error) {
	rows := event.Records
	event.Records = nil
	event.State.Truncated = viewdata.TruncationLimit
	size, err := sourceJSONSize(event)
	if err != nil {
		return event, err
	}
	size += len(`,"records":[]`)
	count := 0
	for _, row := range rows {
		n, rowErr := sourceJSONSize(row)
		if rowErr != nil {
			return event, rowErr
		}
		if n+1 > viewdata.BatchBytes-size {
			break
		}
		size += n + 1
		count++
	}
	clear(rows[count:])
	event.Records = rows[:count]
	item.page.members = item.page.members[:count]
	item.bytes = size
	return event, nil
}
