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
// that it would have opened with no cover, and tells its readers nothing until that stream's snapshot replaces what the tap gave it, so that a reader sees no gap. A tap that ends
// any other way (the cover lost its continuity, failed or was closed) ends the object's stream as a plugin's stream ends: the session resets, and opens again, from a cover if one is
// synced then and from the plugin if not.
//
// LOCKS. The cover's lock guards its taps. A tap's own lock is a leaf: nothing is taken while it is held, and it is taken under the cover's lock (to tell the tap) and under the object
// session's (to close it). The object's session is never locked while its cover is, except to attach a tap, which takes the cover's first.

// sourceTapItems is how many changes a tap holds for its reader. A reader that falls further behind loses the tap, and its session resets.
const sourceTapItems = 64

// tapHeld is what a tap has told its reader of the object.
type tapHeld struct {
	present  bool
	ref      resourcev2.ResourceReference
	revision *string
}

// noTapHeld is what a tap has told its reader when it has told it nothing of the object, or that it is gone.
func noTapHeld() tapHeld {
	var held tapHeld
	return held
}

func tapHeldOf(member sourceMember) tapHeld {
	return tapHeld{present: true, ref: copySourceReference(member.header.reference), revision: copySourceToken(member.header.sourceRevision)}
}

// current says that the member is what the reader holds: the same incarnation at the same source revision. A member that names no revision is never known to be what the reader holds.
func (h tapHeld) current(member sourceMember) bool {
	return h.present && sameIncarnation(h.ref.Incarnation, member.header.reference.Incarnation) &&
		h.revision != nil && member.header.sourceRevision != nil && *h.revision == *member.header.sourceRevision
}

// tapItem is what the cover tells a tap of one change: the member that replaces the object (retained), the reference that it no longer has, and the coverage of its snapshot.
type tapItem struct {
	upsert   sourceMember
	remove   *resourcev2.ResourceReference
	coverage *resourcev2.SourceCoverage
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
	key, id    string
	// held, and the members of the cover that the tap reads, are guarded by the cover's lock.
	held tapHeld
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

// dead says that nothing reads the tap any more.
func (t *sourceTap) dead() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed || t.end != nil
}

// push gives the tap a change, and reports whether it holds it. A tap that is full, or dead, ends.
func (t *sourceTap) push(item tapItem) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case t.closed || t.end != nil:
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
	defer t.mu.Unlock()
	t.closed = true
	t.releaseLocked()
	t.signalLocked()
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
	// facts are the facts of the member that the frame returned last carries.
	facts *derived.FactSet
}

func (st *sourceTapStream) frame(frame resourcev2.SourceFrame) resourcev2.SourceFrame {
	st.sequence++
	frame.SessionID, frame.Generation, frame.Sequence = st.request.SessionID, st.request.Generation, st.sequence
	return frame
}

// materialize reads a member back as an observation. The cover's scratch is charged for the decoding, as it is for a read of its rows.
func (st *sourceTapStream) materialize(member sourceMember) (resourcev2.SourceObservation, error) {
	ledger := &st.tap.cover.viewTransientLedger
	if !ledger.reserve(member.transient) {
		return resourcev2.SourceObservation{}, io.EOF
	}
	defer ledger.release(member.transient)
	observation, err := materializeSourceMember(member)
	if err != nil {
		return resourcev2.SourceObservation{}, io.EOF
	}
	return observation, nil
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
	var frame resourcev2.SourceFrame
	frame.Changes = changes
	return st.frame(frame), nil
}

// Recv is the next frame of the stream: the beginning, the object as the cover held it, the end of that snapshot, and then each change of the object, in the order the cover made them.
func (st *sourceTapStream) Recv() (resourcev2.SourceFrame, error) {
	st.facts = nil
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

// Close stops the reading of the tap. The cover forgets it when it next has a change to tell.
func (st *sourceTapStream) Close() { st.tap.close() }

// tapFactsOf are the facts that travel beside the frame that a stream returned last: those of the member of a tap's frame, and none of a plugin's.
func tapFactsOf(stream resourcev2.SourceStream) (*derived.FactSet, bool) {
	if tap, ok := stream.(*sourceTapStream); ok {
		return tap.facts, true
	}
	return nil, false
}

// sourceTapOpener opens the stream of an object's session: a tap on a session that covers it, or the plugin's own stream when none does.
type sourceTapOpener struct {
	sc      *sourceCoordinator
	session *sourceSession
	inner   resourcev2.SourceStreamOpener
	// own makes the next open the plugin's, once: the cover let go of the session's reader.
	own atomic.Bool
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
	if sc.sessions[s.key] != s || s.lingering != nil || len(s.ownerSet()) == 0 || ctx.Err() != nil || !sc.coverUsableLocked(s, want) {
		return nil
	}
	if s.status.Continuity != resourcev2.SourceGuaranteeForTarget(want.binding.Descriptor, request.Target) {
		return nil
	}
	tap := new(sourceTap)
	tap.cover, tap.owner, tap.generation = s, object, request.Generation
	tap.key, tap.id = object.object.key, object.object.id
	tap.wake = make(chan struct{}, 1)
	tap.continuity = s.status.Continuity
	tap.coverage = tapCoverage(s.provenance.coverage)
	if member, found := s.members[tap.key]; found {
		member.retain()
		tap.initial, tap.held = member, tapHeldOf(member)
	}
	if s.taps == nil {
		s.taps = make(map[*sourceTap]struct{})
	}
	s.taps[tap] = struct{}{}
	stream := new(sourceTapStream)
	stream.tap, stream.ctx, stream.request = tap, ctx, request
	return stream
}

// tapChangesLocked tells the taps of the session what a batch of changes did to the objects they follow. The caller holds the session's lock.
func (s *sourceSession) tapChangesLocked(upserts []sourceMember, removes []resourcev2.ResourceReference, coverage *resourcev2.SourceCoverage) {
	for tap := range s.taps {
		if tap.dead() {
			delete(s.taps, tap)
			continue
		}
		var item tapItem
		for _, ref := range removes {
			if key, err := sourceReferenceKey(ref); err == nil && key == tap.key {
				removed := copySourceReference(ref)
				item.remove, tap.held = &removed, noTapHeld()
			}
		}
		for _, member := range upserts {
			if member.header.key == tap.key {
				member.retain()
				item.upsert, tap.held = member, tapHeldOf(member)
			}
		}
		if coverage != nil {
			told := tapCoverage(*coverage)
			item.coverage = &told
		}
		if !item.empty() && !tap.push(item) {
			delete(s.taps, tap)
		}
	}
}

// tapSnapshotLocked tells the taps of the session what a snapshot that replaced its rows did to the objects they follow: it tells a change for an object that differs from what the
// tap told, and nothing for one that does not. The caller holds the session's lock.
func (s *sourceSession) tapSnapshotLocked() {
	for tap := range s.taps {
		if tap.dead() {
			delete(s.taps, tap)
			continue
		}
		var item tapItem
		member, found := s.members[tap.key]
		switch {
		case found && !tap.held.current(member):
			member.retain()
			item.upsert, tap.held = member, tapHeldOf(member)
		case !found && tap.held.present && s.stale[tap.key].header == nil:
			// A snapshot that did not read every row keeps the rows it did not see, as stale: such an object is not known to be gone.
			removed := tap.held.ref
			item.remove, tap.held = &removed, noTapHeld()
		}
		if s.provenance != nil {
			told := tapCoverage(s.provenance.coverage)
			item.coverage = &told
		}
		if !item.empty() && !tap.push(item) {
			delete(s.taps, tap)
		}
	}
}

// endTapsLocked ends the taps of the session as a stream ends that lost its continuity: the sessions that read them reset. The caller holds the session's lock.
func (s *sourceSession) endTapsLocked() {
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
	s.mu.Lock()
	taps := make([]*sourceTap, 0, len(s.taps))
	for tap := range s.taps {
		taps = append(taps, tap)
	}
	s.taps = nil
	s.mu.Unlock()
	for _, tap := range taps {
		tap.handOver()
	}
}

// handOver lets the session that reads the tap go on without its cover. A session that nobody reads is closed, since it would only open a stream for no reader. One that is read opens
// its own stream, and tells its readers nothing until that stream's snapshot has replaced what the tap gave.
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
	} else {
		object.mu.Lock()
		if !object.closed && object.generation == t.generation {
			object.switchUpstreamLocked()
		}
		object.mu.Unlock()
	}
	t.close()
}

// switchUpstreamLocked reads the session from a stream of its own. It is made like any new attempt, but the readers are not told that it opens or reads its snapshot: they keep the
// rows the session holds, and are told the snapshot when it replaces them (silent, source_session.go). The caller holds the session's lock.
func (s *sourceSession) switchUpstreamLocked() {
	if opener, ok := s.opener.(*sourceTapOpener); ok {
		opener.own.Store(true)
	}
	s.attempts, s.autoReopening = nil, false
	s.silentNext = true
	s.retireAttemptLocked()
	if s.stream != nil {
		s.stream.Close()
		s.stream = nil
	}
	s.openAttemptLocked(nil)
}
