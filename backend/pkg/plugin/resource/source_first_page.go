package resource

import (
	"context"
	"reflect"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The early first page of a resources binding that asks for one (first: "page"). A list of thousands of rows is told to a reader only when its snapshot has been read to the end. A reader
// that asks for an early page is told the first rows of the source while the session reads the snapshot: one page, read once for every reader of the session, and replaced whole by the snapshot
// when it ends. The design says no more than that ("one page read in Go, shared by every reader, replaced at the snapshot's end"); what it leaves open is decided here, each time the stricter way:
//
//   - The page is read for the session and never for a reader: under the session's own principal, admitted for the operation and the target that opened the session, and bound to the stream's plugin
//     generation and connection epoch. A page that is refused, that fails or that is read after the snapshot is let go, and nothing of it is told: the reader is told what it would be told
//     without a page, and the session's own state stays the only word on a denial.
//   - A reader is told the page only the way it is told rows: the session asks the host about the reader's owner (lockAdmitted) before the page is copied into its view, the delivery asks again at
//     hand-off, and a browser page's pull asks again. The read is shared by the readers of the upstream; the page is not: each view is told its own copy, with the keys of its own owner's rows.
//   - The page is told once, before the view's first snapshot. A view that is built from a snapshot is told none, so a reader that joins a session that holds one is told the snapshot at once, and a
//     page that is read after the snapshot is committed, or that is queued behind it, is never told: the snapshot's own delivery retires it.
//   - The page is the first rows in the order the source answered them, cut at firstPageRecords rows and at one batch of bytes, and the host never sorts it. A reader's projection cuts a
//     row's body as it cuts the rows of the snapshot. The page tells no display name, no fact and no visual: the source's enumeration carries none of them, and only the snapshot's rows
//     have been checked against the type's declaration.
//   - The page weighs on the window as a chunk of a snapshot does: its bytes are charged to the window's budget and to the window's share of the session's scratch, it is paced and never coalesced,
//     and it is never taken for a flow of changes that puts the window over its budget.
//   - The page says its count is unknown, its coverage is partial, and it was cut by a limit when the source offered more (viewdata.StateOfPage). It never says an exact count.
const (
	// firstPageRecords is the most records of a page: as many as a chunk of a snapshot holds.
	firstPageRecords = sourceViewChunkRecords
	// firstPageBytes is the most bytes of records that a page holds, so that a page is told in one batch whatever the records weigh.
	firstPageBytes = viewdata.BatchBytes - 64<<10
	// firstPageDeadline ends a read that does not answer.
	firstPageDeadline = finiteQueryDeadline
)

// sourcePage is the early first page of a session: the records of one page of the source, as the source answered them, and what the session was when it was read.
type sourcePage struct {
	// records are shared by the views that are told the page and never changed: a view that cuts a body copies it first.
	records []resourcev2.Record
	// more says that the source offered more than the page holds, or that the page was cut for its bytes.
	more bool
	// stamp is the session as it was when the page was read. A page is told only while the session is still that (samePage).
	stamp readerStamp
	// generation is the id of the plugin generation that answered, which a record's key is made with.
	generation string
	readAt     time.Time
}

// samePage says that the session is still the one that a page was read for: the same target, under the same plugin generation and connection epoch. The stream attempt that the session is on does
// not matter, because the page is read for the session and not for an attempt.
func (a readerStamp) samePage(b readerStamp) bool {
	return a.admission == b.admission && reflect.DeepEqual(a.target, b.target)
}

// loadingLocked says that the session reads its first snapshot, the only time a page is of use. The session's lock is held.
func (s *sourceSession) loadingLocked() bool {
	return !s.closed && !s.hasSnapshot && (s.status.State == sourceStateOpening || s.status.State == sourceStateSnapshotting)
}

// startPageLocked begins the one read of the session's early page, when a reader asks for one and the session has begun to read its snapshot and holds none. It never waits: the read runs on its
// own, and the snapshot never waits for it. The session's lock is held.
func (s *sourceSession) startPageLocked() {
	if s.pageStarted || !s.loadingLocked() {
		return
	}
	s.pageStarted = true
	ctx, cancel := context.WithTimeout(s.ctx, firstPageDeadline)
	s.pageCancel = cancel
	stamp := s.stampLocked()
	ctrl := s.coordinator.ctrl
	go func() {
		defer cancel()
		s.finishPage(ctrl.readFirstPage(ctx, s.pluginID, stamp))
	}()
}

// finishPage tells the views that asked for the page what it holds. The host is asked about every owner of the session first, as for every frame that gives rows, and an owner that it refuses is
// retired alone. A page that the session has moved on from (it closed, was bound to another target or stream, or committed its snapshot) is let go.
func (s *sourceSession) finishPage(page *sourcePage) {
	if page == nil || !s.lockAdmitted(true, false) {
		return
	}
	defer s.unlockAdmitted()
	if !s.loadingLocked() || !page.stamp.samePage(s.stampLocked()) {
		return
	}
	s.page = page
	for _, v := range s.views {
		v.pageLocked(page)
	}
}

// dropPageLocked lets go of the page, and ends a read that is still on its way: the session holds rows, or none that it may give. The session's lock is held.
func (s *sourceSession) dropPageLocked() {
	s.page = nil
	if s.pageCancel != nil {
		s.pageCancel()
		s.pageCancel = nil
	}
}

// readFirstPage reads the first page of the target that the stamp says, for the session whose context carries the session's own principal. It reads nothing for search and observes nothing: it is no
// read of a window. Any failure, a refusal included, is no page.
func (c *controller) readFirstPage(ctx context.Context, pluginID string, stamp readerStamp) *sourcePage {
	var err error
	target := stamp.target
	ctx, err = c.admit(ctx, sourceOpenOperation, readTarget(pluginID, target))
	if err != nil {
		return nil
	}
	defer finishResource(ctx, &err)
	request := resourcev2.EnumerateRequest{Target: target, PageSize: firstPageRecords, Cursor: nil}
	if err = resourcev2.ValidateEnumerateRequest(request); err != nil {
		return nil
	}
	provider, generation, ctx, cleanup, err := c.operationGenerationExpected(ctx, pluginID, target.Route, &stamp.admission)
	if err != nil {
		return nil
	}
	defer cleanup()
	enumerator, ok := provider.(resourcev2.Enumerator)
	if !ok {
		return nil
	}
	ctx, descriptor, err := c.admitEnumerationCatalog(ctx, pluginID, provider, generation, request, nil)
	if err != nil {
		return nil
	}
	answer, err := enumerator.Enumerate(ctx, request)
	if err != nil {
		return nil
	}
	if err = resourcev2.ValidateOperationResult(request, answer, descriptor); err != nil {
		return nil
	}
	if err = c.currentGeneration(ctx, pluginID, generation); err != nil {
		return nil
	}
	page := &sourcePage{
		records: make([]resourcev2.Record, 0, len(answer.Records)), more: answer.NextCursor != nil,
		stamp: stamp, generation: generation.generationID, readAt: c.sources.now(),
	}
	bytes := 0
	for _, record := range answer.Records {
		// The facts stay with the source: the page tells none.
		record.Derived = nil
		size, fits := sourceViewSize(record, firstPageBytes-bytes)
		if !fits {
			page.more = true
			break
		}
		bytes += size
		page.records = append(page.records, record)
	}
	if len(page.records) == 0 {
		return nil
	}
	return page
}

// pageLocked tells the window of a view that asked for the early page the page the session holds, once, and only while the view has been told no snapshot. The page is copied into the view
// only for an owner that the host admitted in this critical section (admitsLocked), and the view's own queue and the window's budget carry it from here. The session's lock is held.
func (v *sourceView) pageLocked(page *sourcePage) {
	s := v.session
	if !v.firstPage || page == nil || !s.loadingLocked() || !s.admitsLocked(v.owner) || !page.stamp.samePage(s.stampLocked()) {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed || v.synced || v.paged {
		return
	}
	records := make([]viewdata.ViewRecord, 0, len(page.records))
	for i := range page.records {
		record := page.records[i]
		if v.fields != nil {
			record.Body = cloneValue(record.Body)
			v.fields.keep(&record.Body)
		}
		key, addressKey, err := rowIdentity(page.generation, v.owner, v.targetID, page.stamp.target, record.Reference)
		if err != nil {
			return
		}
		row := viewdata.ViewRecord{Key: key, AddressKey: addressKey, Record: record, Visuals: nil, DisplayName: "", Facts: nil, ProjectedFrom: ""}
		projectRecordHeader(&row, nil, v.projection, false)
		records = append(records, row)
	}
	v.generation, v.sequence = uuid.NewString(), 0
	event := v.nextLocked(viewdata.KindPage)
	event.Records = records
	status := sourceStatusOf(sourceStateSnapshotting, s.mode)
	status.Count = resourcev2.Count{Kind: sourceCountUnknown, Value: nil}
	status.Degraded = v.degraded()
	event.Status = &status
	state := viewdata.StateOfPage(s.viewKey, page.readAt, page.more)
	event.State = &state
	size, fits := sourceViewSize(event, viewdata.BatchBytes)
	if !fits || !v.transientLedger.reserve(size) {
		return
	}
	if !v.appendReservedLocked(event, size) {
		v.transientLedger.release(size)
		return
	}
	v.paged = true
}

// cloneValue copies a value's containers, so that a copy can be cut without changing the value that other views are told.
func cloneValue(value resourcev2.Value) resourcev2.Value {
	if value.List != nil {
		list := make([]resourcev2.Value, len(value.List))
		for i := range value.List {
			list[i] = cloneValue(value.List[i])
		}
		value.List = list
	}
	if value.Map != nil {
		entries := make(map[string]resourcev2.Value, len(value.Map))
		for name, child := range value.Map {
			entries[name] = cloneValue(child)
		}
		value.Map = entries
	}
	return value
}
