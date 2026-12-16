package resource

import (
	"context"
	"io"
	"sync"
	"sync/atomic"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A detail page that opens an object while a list of its collection is open reads the object from the list, and opens no stream of its own: the plugin is asked once.
//
// The object is still a session of its own, with its own readers, its own admission of each reader and its own phase (ready, replaced, not found or unavailable). What changes is
// where it reads from. Its opener (sourceTapOpener) looks first for a session that covers it (source_cover.go: the same audience, plugin generation and representation, a scope that
// holds the object, a snapshot read, a source that is followed), and if there is one it reads a tap on it: a stream that the host makes of that session's own rows. The tap begins
// with the object as the cover holds it, tells every later change of it, and is never given another row. The frames of a tap are those of a plugin's stream, and the object's session
// applies them as it applies any: only the facts that a row carries travel beside the frame, because a member that is read back from the cover does not hold the facts that the
// plugin derived.
//
// A tap lives while the cover has a reader. When the cover loses its last one, and would linger or close, each tap is handed over: the object's session opens the stream of its own
// that it would have opened with no cover. Its last confirmed rows are stale until the new stream replaces them. A tap that ends
// any other way (the cover lost its continuity, failed or was closed) ends the object's stream as a plugin's stream ends: the session resets, and opens again, from a cover if one is
// synced then and from the plugin if not.
//
// LOCKS. Lock the list before the coordinator, then the tap registry (tapsMu). A closing detail can unlink under the registry alone.
// The tap's own lock is a leaf. Never lock the detail while holding the list or registry, including during hand-over.

// sourceTapItems is how many changes a tap holds for its reader. A reader that falls further behind loses the tap, and its session resets.
const sourceTapItems = 64

// tapHeld is what a tap has told its reader of the object.
type tapHeld struct {
	present     bool
	absent      bool // A deletion or exhaustive snapshot proved absence.
	incarnation *string
	revision    *string
}

// noTapHeld is what a tap has told its reader when it has told it nothing of the object, or that it is gone.
func noTapHeld(confirmed bool) tapHeld {
	var held tapHeld
	held.absent = confirmed
	return held
}

func tapHeldOf(member sourceMember) tapHeld {
	return tapHeld{present: true, absent: false, incarnation: copySourceToken(member.header.reference.Incarnation), revision: copySourceToken(member.header.sourceRevision)}
}

// current says that the member is what the reader holds: the same incarnation at the same source revision. A member that names no revision is never known to be what the reader holds.
func (h tapHeld) current(member sourceMember) bool {
	return h.present && sameIncarnation(h.incarnation, member.header.reference.Incarnation) &&
		h.revision != nil && member.header.sourceRevision != nil && *h.revision == *member.header.sourceRevision
}

// tapItem is what the cover tells a tap of one change: the member that replaces the object (retained), the reference that it no longer has, and the coverage of its snapshot.
type tapItem struct {
	upsert   sourceMember
	remove   *resourcev2.ResourceReference
	coverage *resourcev2.SourceCoverage
	omitted  string // Enumeration of the snapshot that omitted this object, before any coverage merges.
}

func (i tapItem) empty() bool { return i.upsert.header == nil && i.remove == nil && i.coverage == nil }

// tapCoverage is how complete the cover's snapshot was, for the session that reads from it. It tells how much was read and never why not: what the plugin says of the cover's population
// may speak of rows that the reader of one object is not admitted to read.
func tapCoverage(coverage resourcev2.SourceCoverage) resourcev2.SourceCoverage {
	coverage.Limitations = nil
	return coverage
}

// sourceTap is what a cover keeps of one session that reads an object from it.
type sourceTap struct {
	cover *sourceSession
	owner *sourceSession
	// generation is the generation of the attempt of the owner that this tap feeds.
	generation string
	key        string
	// The cover's lock guards the last membership and sanitized coverage sent.
	held         tapHeld
	lastCoverage resourcev2.SourceCoverage
	// initial is the object as the cover held it when the tap began, with the coverage and continuity of the snapshot it was in. They are the beginning of the stream.
	initial    sourceMember
	coverage   resourcev2.SourceCoverage
	continuity string
	mu         sync.Mutex
	items      []tapItem
	wake       chan struct{}
	end        error
	closed     bool
}

func (t *sourceTap) signalLocked() {
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

func (t *sourceTap) releaseLocked() {
	for _, item := range t.items {
		item.upsert.release()
	}
	t.items = nil
	t.initial.release()
	var none sourceMember
	t.initial = none
}

func (t *sourceTap) failure() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.end != nil {
		return t.end
	}
	if t.closed {
		return io.EOF
	}
	return nil
}

// push gives the tap a change, and reports whether it holds it. A tap that is full, or dead, ends.
func (t *sourceTap) push(item tapItem) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case t.closed || t.end != nil:
	case item.coverage != nil && item.upsert.header == nil && item.remove == nil && item.omitted == "" && len(t.items) != 0:
		t.items[len(t.items)-1].coverage = item.coverage
		return true
	case len(t.items) >= sourceTapItems:
		t.end = io.EOF
		t.releaseLocked()
		t.signalLocked()
	default:
		t.items = append(t.items, item)
		t.signalLocked()
		return true
	}
	item.upsert.release()
	return false
}

// fail ends the tap with the error its reader is told.
func (t *sourceTap) fail(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.end != nil {
		return
	}
	t.end = err
	t.releaseLocked()
	t.signalLocked()
}

// close ends the tap for its reader, which has stopped reading it.
func (t *sourceTap) close() {
	t.mu.Lock()
	t.closed = true
	t.releaseLocked()
	t.signalLocked()
	t.mu.Unlock()

	t.cover.tapsMu.Lock()
	delete(t.cover.taps, t)
	t.cover.tapsMu.Unlock()
}

// next is the next change of the tap, with ok set, or the error that ends it. Neither means that the reader waits.
func (t *sourceTap) next() (tapItem, bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var none tapItem
	if t.closed || t.end != nil {
		if t.end != nil {
			return none, false, t.end
		}
		return none, false, io.EOF
	}
	if len(t.items) == 0 {
		return none, false, nil
	}
	item := t.items[0]
	t.items[0] = none
	t.items = t.items[1:]
	return item, true, nil
}

func (t *sourceTap) takeInitial() (sourceMember, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	member := t.initial
	var none sourceMember
	t.initial = none
	return member, member.header != nil
}

// The steps of a tap's stream: the beginning of the snapshot, the object in it, the end of it, and then the changes.
const (
	tapStepBegin = iota
	tapStepSnapshot
	tapStepEnd
	tapStepChanges
)

// sourceTapStream is the stream of a tap: the frames of a plugin's source stream, made of the rows of the cover.
type sourceTapStream struct {
	tap      *sourceTap
	ctx      context.Context
	request  resourcev2.SourceOpenRequest
	step     int
	sequence uint64
	// Side information for the last frame, read by the session before its next Recv.
	facts   *derived.FactSet
	omitted string
}

func (st *sourceTapStream) frame(frame resourcev2.SourceFrame) resourcev2.SourceFrame {
	st.sequence++
	frame.SessionID, frame.Generation, frame.Sequence = st.request.SessionID, st.request.Generation, st.sequence
	return frame
}

// The detail owns the decoding work, independent of pressure on the list.
func (st *sourceTapStream) materialize(member sourceMember) (resourcev2.SourceObservation, error) {
	ledger := &st.tap.owner.viewTransientLedger
	if !ledger.reserve(member.transient) {
		return resourcev2.SourceObservation{}, resourcev2.NewError("RESOURCE_LIMIT", "Object decoding exceeds host limits.")
	}
	defer ledger.release(member.transient)
	return materializeSourceMember(member)
}

func (st *sourceTapStream) snapshotFrame() (resourcev2.SourceFrame, bool, error) {
	var none resourcev2.SourceFrame
	member, held := st.tap.takeInitial()
	if !held {
		return none, false, nil
	}
	defer member.release()
	observation, err := st.materialize(member)
	if err != nil {
		return resourcev2.SourceFrame{}, false, err
	}
	st.facts = member.facts
	var frame resourcev2.SourceFrame
	frame.Snapshot = &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{observation}}
	return st.frame(frame), true, nil
}

func (st *sourceTapStream) changesFrame(item tapItem) (resourcev2.SourceFrame, error) {
	defer item.upsert.release()
	changes := new(resourcev2.SourceChanges)
	if item.remove != nil {
		var change resourcev2.SourceChange
		change.Kind, change.Reference = resourcev2.SourceChangeRemove, item.remove
		changes.Changes = append(changes.Changes, change)
	}
	if item.upsert.header != nil {
		observation, err := st.materialize(item.upsert)
		if err != nil {
			return resourcev2.SourceFrame{}, err
		}
		st.facts = item.upsert.facts
		var change resourcev2.SourceChange
		change.Kind, change.Observation = resourcev2.SourceChangeUpsert, &observation
		changes.Changes = append(changes.Changes, change)
	}
	changes.Coverage = item.coverage
	st.omitted = item.omitted
	var frame resourcev2.SourceFrame
	frame.Changes = changes
	return st.frame(frame), nil
}

// Recv is the next frame of the stream: the beginning, the object as the cover held it, the end of that snapshot, and then each change of the object, in the order the cover made them.
func (st *sourceTapStream) Recv() (resourcev2.SourceFrame, error) {
	st.facts, st.omitted = nil, ""
	frame, err := st.recv()
	// Failure can release the initial member or race its decoding. Neither
	// case is proof of an empty, successfully completed snapshot.
	if end := st.tap.failure(); end != nil {
		return resourcev2.SourceFrame{}, end
	}
	return frame, err
}

func (st *sourceTapStream) recv() (resourcev2.SourceFrame, error) {
	t := st.tap
	if st.step == tapStepBegin {
		st.step = tapStepSnapshot
		var frame resourcev2.SourceFrame
		frame.Begin = &resourcev2.SourceBegin{Mode: st.request.Mode}
		return st.frame(frame), nil
	}
	if st.step == tapStepSnapshot {
		st.step = tapStepEnd
		if frame, ok, err := st.snapshotFrame(); ok || err != nil {
			return frame, err
		}
	}
	if st.step == tapStepEnd {
		st.step = tapStepChanges
		var frame resourcev2.SourceFrame
		frame.SnapshotEnd = &resourcev2.SourceSnapshotEnd{Coverage: t.coverage, Continuity: t.continuity}
		return st.frame(frame), nil
	}
	for {
		item, ok, err := t.next()
		if err != nil {
			return resourcev2.SourceFrame{}, err
		}
		if ok {
			return st.changesFrame(item)
		}
		select {
		case <-t.wake:
		case <-st.ctx.Done():
			return resourcev2.SourceFrame{}, st.ctx.Err()
		}
	}
}

// Close unlinks the tap even if the list never sends another frame.
func (st *sourceTapStream) Close() { st.tap.close() }

// sourceTapOpener opens the stream of an object's session: a tap on a session that covers it, or the plugin's own stream when none does.
type sourceTapOpener struct {
	sc      *sourceCoordinator
	session *sourceSession
	inner   resourcev2.SourceStreamOpener
	// own makes the next open the plugin's, once: the cover let go of the session's reader.
	own atomic.Bool
}

// Both initial acquisition and binding recovery install the same opener.
func (s *sourceSession) setOpener(inner resourcev2.SourceStreamOpener, mode string) {
	s.opener = inner
	if s.object != nil && mode == resourcev2.SourceModeSnapshotAndUpdates {
		opener := new(sourceTapOpener)
		opener.sc, opener.session, opener.inner = s.coordinator, s, inner
		s.opener = opener
	}
}

func (o *sourceTapOpener) OpenSourceStream(ctx context.Context, request resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
	if !o.own.Swap(false) && request.Mode == resourcev2.SourceModeSnapshotAndUpdates {
		if stream := o.sc.tapCover(ctx, o.session, request); stream != nil {
			return stream, nil
		}
	}
	return o.inner.OpenSourceStream(ctx, request)
}

// tapCover makes a tap on the first session that covers the object of the session, and nil when none does.
func (sc *sourceCoordinator) tapCover(ctx context.Context, object *sourceSession, request resourcev2.SourceOpenRequest) resourcev2.SourceStream {
	binding, ok := ctx.Value(sourceBindingKey{}).(sourceBinding)
	if !ok || object.object == nil {
		return nil
	}
	object.mu.Lock()
	generation := object.pluginGeneration
	object.mu.Unlock()
	want := sourceCover{pluginID: object.pluginID, audience: object.audience, generation: generation, binding: binding, target: request.Target, live: true, exact: false}
	for _, cover := range sc.coverCandidates(want, object) {
		if stream := cover.tapFor(ctx, sc, want, object, request); stream != nil {
			return stream
		}
	}
	return nil
}

// tapFor attaches a tap of the object to the session, if the session still covers it and has a reader to keep it open. The session's lock is taken before the coordinator's, as
// every check of a session that is joined is.
func (s *sourceSession) tapFor(ctx context.Context, sc *sourceCoordinator, want sourceCover, object *sourceSession, request resourcev2.SourceOpenRequest) resourcev2.SourceStream {
	s.mu.Lock()
	defer s.mu.Unlock()
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.sessions[s.key] != s || ctx.Err() != nil || !sc.coverUsableLocked(s, want) {
		return nil
	}
	if s.status.Continuity != resourcev2.SourceGuaranteeForTarget(want.binding.Descriptor, request.Target) {
		return nil
	}
	tap := new(sourceTap)
	tap.cover, tap.owner, tap.generation = s, object, request.Generation
	tap.key = object.object.key
	tap.wake = make(chan struct{}, 1)
	tap.continuity = s.status.Continuity
	tap.coverage = tapCoverage(s.provenance.coverage)
	tap.lastCoverage = tap.coverage
	tap.held = noTapHeld(tap.coverage.Enumeration == resourcev2.EnumerationExhausted)
	if member, found := s.members[tap.key]; found {
		member.retain()
		tap.initial, tap.held = member, tapHeldOf(member)
	}
	s.tapsMu.Lock()
	defer s.tapsMu.Unlock()
	if s.taps == nil {
		s.taps = make(map[*sourceTap]struct{})
	}
	for previous := range s.taps {
		if previous.failure() != nil {
			delete(s.taps, previous)
		}
	}
	s.taps[tap] = struct{}{}
	stream := new(sourceTapStream)
	stream.tap, stream.ctx, stream.request = tap, ctx, request
	return stream
}

// Publish only changes to the coverage a detail may see. An empty
// replacement must carry its coverage even if the two snapshots agree.
func (s *sourceSession) tellTapLocked(tap *sourceTap, item tapItem, coverage *resourcev2.SourceCoverage) {
	if coverage != nil && (item.omitted != "" || coverage.Enumeration != tap.lastCoverage.Enumeration || coverage.Consistency != tap.lastCoverage.Consistency) {
		told := tapCoverage(*coverage)
		tap.lastCoverage = told
		item.coverage = &told
	}
	if !item.empty() && !tap.push(item) {
		delete(s.taps, tap)
	}
}

// Use the committed transaction, not the list view's removals: deleting a
// stale or never-seen address is also authoritative for the detail.
func (s *sourceSession) tapChangesLocked(touched map[string]*sourceMember, coverage *resourcev2.SourceCoverage) {
	s.tapsMu.Lock()
	defer s.tapsMu.Unlock()
	for tap := range s.taps {
		var item tapItem
		if member, changed := touched[tap.key]; changed {
			if member == nil {
				// The list already resolved incarnation and operation order.
				ref := tap.owner.object.reference
				ref.Incarnation = nil
				item.remove, tap.held = &ref, noTapHeld(true)
			} else {
				member.retain()
				item.upsert, tap.held = *member, tapHeldOf(*member)
			}
		}
		s.tellTapLocked(tap, item, coverage)
	}
}

// A partial omission withdraws the current object without proving it gone.
// Reevaluate even an empty detail if the new snapshot changes that proof.
func (s *sourceSession) tapSnapshotLocked() {
	s.tapsMu.Lock()
	defer s.tapsMu.Unlock()
	for tap := range s.taps {
		var item tapItem
		coverage := &s.provenance.coverage
		exhausted := coverage.Enumeration == resourcev2.EnumerationExhausted
		member, found := s.members[tap.key]
		switch {
		case found && !tap.held.current(member):
			member.retain()
			item.upsert, tap.held = member, tapHeldOf(member)
		case !found && (tap.held.present || tap.held.absent != exhausted):
			item.omitted, tap.held = coverage.Enumeration, noTapHeld(exhausted)
		}
		s.tellTapLocked(tap, item, coverage)
	}
}

// endTapsLocked ends the taps of the session as a stream ends that lost its continuity: the sessions that read them reset. The caller holds the session's lock.
func (s *sourceSession) endTapsLocked() {
	s.tapsMu.Lock()
	defer s.tapsMu.Unlock()
	for tap := range s.taps {
		tap.fail(io.EOF)
	}
	s.taps = nil
}

// settleTaps hands over the taps of a session that has no reader left, which is about to linger or close.
func (s *sourceSession) settleTaps() {
	if len(s.ownerSet()) != 0 {
		return
	}
	s.tapsMu.Lock()
	if len(s.ownerSet()) != 0 {
		s.tapsMu.Unlock()
		return
	}
	taps := s.taps
	s.taps = nil
	s.tapsMu.Unlock()
	for tap := range taps {
		if tap.failure() == nil {
			tap.handOver()
		}
	}
}

// handOver lets the session that reads the tap go on without its cover. A session that nobody reads is closed, since it would only open a stream for no reader. One that is read opens
// its own stream and readmits its readers before replaying the last confirmed rows as stale.
func (t *sourceTap) handOver() {
	object := t.owner
	sc := object.coordinator
	sc.mu.Lock()
	idle := object.lingering != nil || !sc.hasInterestsLocked(object)
	if idle && sc.sessions[object.key] == object {
		sc.removeSessionLocked(object)
	}
	sc.mu.Unlock()
	if idle {
		object.closeWithoutJoin()
	} else if object.lockAdmitted(true, false) {
		if !object.closed && object.generation == t.generation {
			object.switchUpstreamLocked()
		}
		object.unlockAdmitted()
	}
	t.close()
}

// Retire the old delivery before opening. A sync and a queued page reply
// must agree that the last confirmed rows are no longer being followed.
func (s *sourceSession) switchUpstreamLocked() {
	if opener, ok := s.opener.(*sourceTapOpener); ok {
		opener.own.Store(true)
	}
	s.attempts, s.autoReopening = nil, false
	s.retireAttemptLocked()
	if s.stream != nil {
		s.stream.Close()
		s.stream = nil
	}
	s.staleReadRowsLocked()
	for _, v := range s.views {
		v.resetLocked("resync", "Object source changed.")
		s.coordinator.delivery.Cancel(v)
	}
	s.openAttemptLocked(nil)
	s.deliverSnapshotLocked("")
}
