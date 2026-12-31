package resource

import (
	"context"
	"encoding/json"
	"iter"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/union"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// sourceEventSnapshot is the kind of the events that carry the rows of a snapshot.
const sourceEventSnapshot = "snapshot"

// sourceResetClosed is the reason of the reset that tells a window that a view was closed.
const sourceResetClosed = "closed"

// sourceResetReopen is the reason of the reset that asks a window to open its binding again: the view tells it nothing more, and what it asked for may still be read.
const sourceResetReopen = "reopen"

type queuedSourceViewEvent struct {
	event viewdata.Event
	// fields and projection are what the view's reader takes of each record (see sourceView.projection), and lent is what a contributor's view lends. The worker sets them when it
	// takes the event off the queue.
	fields     sourceFieldMask
	projection viewdata.Projection
	lent       *lentRead
	member     *unionMember
	// Capture whether names are told with the binding under the session lock so sizing and delivery agree.
	named      bool
	bytes      int
	transient  int
	members    []sourceMember
	target     resourcev2.ReadTarget
	binding    resourcev2.Representation
	generation string
	provenance *sourceMemberProvenance
}

// deliveryCopies is how many copies of its bytes an event is charged on its way to its window: the encoded records, the copy that the bridge makes, and the room that both grow in.
const deliveryCopies = 4

// viewCharge is what an event takes of its window's scratch before it is encoded. The worker decodes one record at a time, so the event is charged for the largest of its records alone, and for the
// bytes of them all.
type viewCharge struct {
	decode int
	bytes  int
}

// with is the charge of the event with one more record.
func (c viewCharge) with(decode, bytes int) viewCharge {
	return viewCharge{decode: max(c.decode, decode), bytes: c.bytes + bytes}
}

func (c viewCharge) total() int { return c.decode + deliveryCopies*c.bytes }

// settle gives back what an encoded event was charged and does not hold: its records are decoded, and its bytes are known.
func (item *queuedSourceViewEvent) settle(ledger *sourceWindowScratch) {
	if held := deliveryCopies * item.bytes; held < item.transient {
		ledger.release(item.transient - held)
		item.transient = held
	}
}

type sourceSnapshotChunk struct {
	end       int
	bytes     int
	transient int
}

type sourceViewSnapshotStatus struct {
	viewdata.HostSourceStatus
	state      *viewdata.DataState
	bytes      int
	provenance *sourceMemberProvenance
	// route is the route the snapshot was read through, which its end tells once for every record of it. A snapshot that failed before it read one has none.
	route        *resourcev2.AccessRoute
	syncFailed   bool
	syncDeferred bool
}

type sourceView struct {
	session             *sourceSession
	ctrl                *controller
	transientLedger     *sourceWindowScratch
	id, owner, targetID string
	viewKey             viewdata.Key // Fixed when the view is published: the key of the binding it reads, or none.
	mu                  sync.Mutex
	syncParent          trace.SpanContext
	wake                chan struct{}
	queue               []queuedSourceViewEvent
	bytes               int
	confirmed           atomic.Int64 // When the source confirmed the part that the view reads, by itself, in nanoseconds (source_ask.go). The delivery reads it with no lock.
	control             *viewdata.Event
	reopened            *viewdata.Opened
	generation          string
	sequence            uint64
	deliveryRevision    uint64
	detached            atomic.Bool
	closed              bool
	unsubscribed        bool
	synced              bool
	rootRead            *extensionRootWatch
	snapshot            []sourceMember
	snapshotArrayBytes  int
	snapshotPinned      int
	snapshotOffset      int
	snapshotSequence    uint64
	snapshotChunks      []sourceSnapshotChunk
	snapshotStatus      *sourceViewSnapshotStatus
	snapshotTarget      resourcev2.ReadTarget
	snapshotBinding     resourcev2.Representation
	snapshotNamed       bool
	snapshotGeneration  string
	retryCancel         chan struct{}
	snapshotMode        string
	// resync says that the window was not told what the view made while it could not be reached, so the worker builds the view again (resyncLater).
	resync bool
	// refreshes counts the refreshes of the view's reader that the host has taken. The session's lock guards it.
	refreshes uint64
	// announce says that what the budget of the view's window says of the view changed, so the worker tells the window the view's status again (announceLater).
	announce bool
	// Only the owner's window queue reads and advances these, under its lock.
	cursors viewdata.Cursors
	// projection is the reader's own choice and does not change after publication, and fields is its body fields, compiled once: every record the view tells is pruned to them
	// when the worker builds it, and the session's own members are never touched, so the view of a reader that names none is told whole bodies.
	projection viewdata.Projection
	fields     sourceFieldMask
	// lent is set for the view of a contributor, and does not change after publication: what the view tells is a copy as the owner lends it (lent_view.go).
	lent *lentRead
	// member is set for the view of one connection of a list of several (union_view.go), and does not change after publication.
	member *unionMember
	// loaded ends the pause that the view's first load puts on background reads (pageLoading). A view that no window opened has none.
	loaded func()
	// hidden is the clock of the reader's panel (visibleView): a panel that stays hidden for viewdata.HiddenPause has its view closed.
	hidden *viewdata.Hidden
	// part is nil when the session reads just what the reader asked for. It does not change after publication.
	part *sourcePart
	// quiet says that the reader is not told that the view closed: its panel is hidden (hiddenView), or it was asked to open its binding again (leaveLocked). The mu guards it.
	quiet bool
	// A binding's listener is installed between Open and Sync. Under session.mu,
	// hold its first successful delivery until the listener is ready.
	awaitListener bool
	// streamed is how many entries of the session's stagedOrder the view was told of, or passed over, while the session has no snapshot. The view's lock guards it.
	streamed int
	// rowsReady says that the worker has a chunk of a loading session's rows to make (loadingRows). The view's lock guards it.
	rowsReady bool
}

// A window shares its slice of the session's scratch among all of its views.
// Check both limits under the session ledger lock, including charges retained
// by a native dispatch or an unacknowledged page reply after its view closed.
type sourceWindowScratch struct {
	session     *sourceSession
	owner       string
	views, used int
	pinned      atomic.Int64 // Snapshot arrays and changes queued behind them.
}

func (s *sourceSession) attachScratch(owner string) *sourceWindowScratch {
	s.viewTransientLedger.mu.Lock()
	defer s.viewTransientLedger.mu.Unlock()
	if s.viewScratch == nil {
		s.viewScratch = make(map[string]*sourceWindowScratch)
	}
	w := s.viewScratch[owner]
	if w == nil {
		w = new(sourceWindowScratch)
		w.session, w.owner = s, owner
		s.viewScratch[owner] = w
	}
	w.views++
	return w
}

func (w *sourceWindowScratch) limitLocked() int {
	return maxSourceTransientBytes / max(1, len(w.session.viewScratch))
}

func (w *sourceWindowScratch) limit() int {
	w.session.viewTransientLedger.mu.Lock()
	defer w.session.viewTransientLedger.mu.Unlock()
	return w.limitLocked()
}

func (w *sourceWindowScratch) fitsLocked(size int) bool {
	return size >= 0 && size <= w.limitLocked()-w.used && size <= maxSourceTransientBytes-w.session.viewTransientLedger.used
}

func (w *sourceWindowScratch) reserve(size int) bool {
	pool := &w.session.viewTransientLedger
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if !w.fitsLocked(size) {
		return false
	}
	pool.used += size
	w.used += size
	return true
}

func (w *sourceWindowScratch) release(size int) {
	if size == 0 {
		return
	}
	pool := &w.session.viewTransientLedger
	pool.mu.Lock()
	pool.used -= size
	w.used -= size
	w.removeUnusedLocked()
	pool.notifyLocked()
	pool.mu.Unlock()
}

func (w *sourceWindowScratch) detach() {
	pool := &w.session.viewTransientLedger
	pool.mu.Lock()
	w.views--
	w.removeUnusedLocked()
	pool.notifyLocked()
	pool.mu.Unlock()
}

func (w *sourceWindowScratch) removeUnusedLocked() {
	if w.views == 0 && w.used == 0 {
		delete(w.session.viewScratch, w.owner)
	}
}

func (w *sourceWindowScratch) whenAvailable(size int) <-chan struct{} {
	pool := &w.session.viewTransientLedger
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if w.views == 0 || w.fitsLocked(size) {
		return nil
	}
	if pool.changed == nil {
		pool.changed = make(chan struct{})
	}
	return pool.changed
}

func newSourceView(s *sourceSession, id, owner, targetID string) *sourceView {
	v := new(sourceView)
	v.session, v.ctrl, v.transientLedger = s, s.coordinator.ctrl, s.attachScratch(owner)
	v.id, v.owner, v.targetID = id, owner, targetID
	v.hidden = new(viewdata.Hidden)
	v.wake = make(chan struct{}, 1)
	return v
}

// sourcePart is what the reader of a view asked for of a session that reads more (joinWider): the rows of a scope, or one object. The host tells the reader that part alone, and its count.
type sourcePart struct {
	// scope is the scope of a list.
	scope resourcev2.QueryScope
	// named are the keys of the rows, for a list that names them by their IDs (namedRowKeys), and nil for any other.
	named map[string]struct{}
	// object is the one object, with its phase in what the session holds, and nil for a list. The session's lock guards the phase.
	object *sourceObject
}

// holds says that the row is one the reader asked for.
func (v *sourceView) holds(header *sourceMemberHeader) bool {
	switch {
	case v.part == nil:
		return true
	case v.part.object != nil:
		return header.key == v.part.object.key && v.part.object.phase == viewdata.PhaseReady
	case v.part.named != nil:
		_, named := v.part.named[header.key]
		return named
	default:
		return addressWithinScope(header.reference.Address, v.part.scope)
	}
}

// selects says that a reference is of a row of the list that the reader asked for.
func (p *sourcePart) selects(ref resourcev2.ResourceReference) bool {
	if p.named == nil {
		return addressWithinScope(ref.Address, p.scope)
	}
	key, err := sourceReferenceKey(ref)
	_, named := p.named[key]
	return err == nil && named
}

// rowsLocked are the rows of the session that the reader asked for, and how many there are. The caller holds the session's lock.
func (v *sourceView) rowsLocked() (iter.Seq[sourceMember], int) {
	members := v.session.members
	if v.part == nil {
		return maps.Values(members), len(members)
	}
	if object := v.part.object; object != nil {
		members = map[string]sourceMember{}
		if member := v.session.members[object.key]; member.header != nil {
			members[object.key] = member
		}
	} else if named := v.part.named; named != nil {
		members = make(map[string]sourceMember, len(named))
		for key := range named {
			if member := v.session.members[key]; member.header != nil {
				members[key] = member
			}
		}
	}
	count := 0
	for _, member := range members {
		if v.holds(member.header) {
			count++
		}
	}
	return func(yield func(sourceMember) bool) {
		for _, member := range members {
			if v.holds(member.header) && !yield(member) {
				return
			}
		}
	}, count
}

// changesOfPartLocked is what of a change of the session the reader is told, and whether it is told anything: an object that goes, comes back or is replaced is told with its new phase
// even when no row is. The caller holds the session's lock, and the change is made.
func (v *sourceView) changesOfPartLocked(members []sourceMember, refs []resourcev2.ResourceReference) ([]sourceMember, []resourcev2.ResourceReference, bool) {
	object := v.part.object
	if object == nil {
		members = slices.DeleteFunc(slices.Clone(members), func(member sourceMember) bool { return !v.holds(member.header) })
		refs = slices.DeleteFunc(slices.Clone(refs), func(ref resourcev2.ResourceReference) bool { return !v.part.selects(ref) })
		return members, refs, len(members)+len(refs) != 0
	}
	refs = slices.DeleteFunc(slices.Clone(refs), func(ref resourcev2.ResourceReference) bool {
		if ref.Address.ID != object.reference.Address.ID {
			return true
		}
		key, err := sourceReferenceKey(ref)
		return err != nil || key != object.key
	})
	at := slices.IndexFunc(members, func(member sourceMember) bool { return member.header.key == object.key })
	if at < 0 && len(refs) == 0 {
		return nil, nil, false
	}
	if object.phase != viewdata.PhaseReady {
		refs = nil // The reader was told no row that could go.
	}
	if at < 0 {
		object.observe(nil, true)
		return nil, refs, true
	}
	if !object.observe(members[at].header, true) {
		return nil, refs, true
	}
	return members[at : at+1], refs, true
}

// object is the one object that the view reads, and nil for a list.
func (v *sourceView) object() *sourceObject {
	if v.part != nil {
		return v.part.object
	}
	return v.session.object
}

// lostRowLocked says that a list that was read again no longer holds the one object of the view, or a row that the view names, and says that rows are missing: it cannot tell whether the row
// is gone. The caller holds the session's lock.
func (v *sourceView) lostRowLocked() bool {
	s := v.session
	lost := !s.holdsRowsLocked(v.part.named)
	if v.part.object != nil {
		lost = s.members[v.part.object.key].header == nil
	}
	return lost && s.status.State == sourceStateFollowing &&
		s.provenance != nil && s.provenance.coverage.Enumeration != resourcev2.EnumerationExhausted
}

// leaveLocked asks the reader of a part to open its binding again, because the session no longer reads the whole for it: the session failed or cannot tell of the object, or the host refuses
// the reader all that the session reads. The new view then reads a session of its own, which fails or is refused for what the reader asked and for nothing else. It does nothing for a view that reads
// all of its session. The caller holds the session's lock.
func (v *sourceView) leaveLocked() {
	if v.part == nil {
		return
	}
	v.resetLocked(sourceResetReopen, "The source of this view reads more than it, and ended.")
	v.mu.Lock()
	v.quiet = true
	v.mu.Unlock()
}

// statusNowLocked is the status of the session as the reader is told it: with the budget of its window, and the count of the rows it asked for. The caller holds the session's lock.
func (v *sourceView) statusNowLocked() viewdata.HostSourceStatus {
	status := v.session.status
	status.Degraded = v.degraded() || v.session.quietUntoldLocked()
	status.Unanswered = v.session.unansweredLocked()
	v.tellRefusedLocked(&status)
	if status.State == sourceStateFollowing || status.State == sourceStateFinished || status.State == sourceStateFailed {
		status.Answers = v.refreshes
	}
	if v.part != nil && status.Count.Kind == sourceCountExact {
		_, rows := v.rowsLocked()
		count := strconv.Itoa(rows)
		status.Count.Value = &count
	}
	if v.part != nil && v.part.object != nil && status.Coverage != nil {
		coverage := pointCoverage(*status.Coverage)
		status.Coverage = &coverage
	}
	return status
}

// Capture the object's disposition with the rows, under the session lock. A
// later update can replace or remove the object before the worker emits them.
func (v *sourceView) objectStateLocked(status viewdata.HostSourceStatus) *viewdata.DataState {
	object := v.object()
	if object == nil || status.State != sourceStateFollowing && status.State != sourceStateFinished {
		return nil
	}
	state := viewdata.StateOfSession(v.viewKey, status, v.confirmedAt())
	// An object that is there, of a server that stopped answering, stays unavailable.
	if object.phase != viewdata.PhaseReady || status.Unanswered.IsZero() {
		state.Phase = object.phase
	}
	if object.phase == viewdata.PhaseUnavailable {
		state.Freshness = viewdata.FreshnessStale
		state.Error = viewdata.NewStateError(sourceReadUnavailableCode, "The source did not confirm the requested object.")
	}
	return &state
}

// withState gives an event that carries the view's status the one state of the view's binding, and says how many bytes that adds to what the window is charged for the event. The
// state is the table of the source sessions (viewdata.StateOfSession) applied to the status the event carries and to when the session last confirmed its snapshot. An event of a
// view that reads no binding, and one that carries no status, is told as it is.
func (v *sourceView) withState(event *viewdata.Event) int {
	if event.Status == nil || event.State != nil || v.viewKey.Audience().None() {
		return 0
	}
	state := viewdata.StateOfSession(v.viewKey, *event.Status, v.confirmedAt())
	if sourceStatusDenied(event.Status) {
		// A denial outlives its view, and tells the reader nothing of what the others read: no time of the rows that it is not told.
		state.AsOf, state.HeldCoverage = time.Time{}, ""
	}
	if event.Kind == sourceEventSnapshot {
		state.Coverage = viewdata.CoveragePartial // Rows of a session that is still read (loadingRows).
	}
	event.State = &state
	return viewdata.StateBytes
}
func sourceReferenceKey(ref resourcev2.ResourceReference) (string, error) {
	return resourcev2.AddressKey(ref.Address)
}
func (v *sourceView) signal() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

// resyncLater asks the worker of the view to build it again, which tells the window a reset and every row the view holds: the window was not told what the view made while it
// could not be reached (see viewdata.Delivery, windowQueue.tell), so what it holds of the view is not known to be current. It holds no lock of the session.
func (v *sourceView) resyncLater() {
	v.mu.Lock()
	v.resync = true
	v.mu.Unlock()
	v.signal()
}

// takeResync says whether the view is to be built again, and takes the request.
func (v *sourceView) takeResync() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	resync := v.resync && !v.closed && (v.synced || v.streamed > 0)
	v.resync = false
	return resync
}

// degraded says that the budget of the view's window holds back what the window is told. It is asked of the delivery when the view makes a status, and not kept, so that no status is
// older than the window's budget: when the budget changes the delivery asks every view of the window to make its status again (announceLater).
func (v *sourceView) degraded() bool {
	return v.session.coordinator.delivery.Degraded(v.owner)
}

// announceLater asks the worker of the view to tell its window the view's status again. It holds no lock of the session.
func (v *sourceView) announceLater() {
	v.mu.Lock()
	v.announce = true
	v.mu.Unlock()
	v.signal()
}

// takeAnnounce says whether the window is to be told the view's status again, and takes the request. A view that is not built has no status to tell: its first one says what the budget
// says then.
func (v *sourceView) takeAnnounce() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	announce := v.announce && !v.closed && v.synced
	v.announce = false
	return announce
}

// A full queue is not itself an overflow. Keep the announcement pending and
// sample the current status again after the worker makes room.
func (v *sourceView) announceStatus() {
	s := v.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.views[v.id] != v {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed || !v.synced {
		return
	}
	event := v.nextLocked("status")
	status := v.statusNowLocked()
	event.Status = &status
	event.State = v.objectStateLocked(status)
	if !v.appendLocked(event) {
		// The sequence of an event that was never queued is not used: the window would take the gap for a loss.
		v.sequence--
		v.announce = true
		return
	}
	if status.Coverage != nil {
		v.queue[len(v.queue)-1].provenance = s.provenance.retain()
	}
}

// resyncAdmitted builds the view again from the rows the session holds, for a window that was not told what the view made: the host is asked about the reader first, as it is for a
// sync that the reader asks for, and a view that is no longer the session's is left as it is.
func (v *sourceView) resyncAdmitted() {
	s := v.session
	if !s.lockAdmitted(true, false) {
		return
	}
	defer s.unlockAdmitted()
	if s.views[v.id] != v {
		return
	}
	v.syncLocked("resync")
}

func (v *sourceView) nextLocked(kind string) viewdata.Event {
	v.sequence++
	return newViewEvent(v.id, v.generation, strconv.FormatUint(v.sequence, 10), kind)
}

// newViewEvent is an event of a view with its place in the view's order and its kind, and nothing else.
func newViewEvent(id, generation, sequence, kind string) viewdata.Event {
	return viewdata.Event{
		ViewID: id, ViewGeneration: generation, Sequence: sequence, Kind: kind,
		Records: nil, Upserts: nil, Removes: nil, Status: nil, Reset: nil, MemberRevisions: nil, ViewSyncFailed: false, Graph: nil, Read: nil, Schema: nil, State: nil,
	}
}

// sourceViewSize conservatively bounds JSON before serialization.
func sourceViewSize(value any, limit int) (int, bool) {
	size := 0
	valueType := reflect.TypeFor[resourcev2.Value]()
	kindField, _ := valueType.FieldByName("Kind")
	add := func(n int) bool {
		if n < 0 || n > limit-size {
			return false
		}
		size += n
		return true
	}
	text := func(n int) bool {
		return n <= (limit-size)/jsonByteExpansion && add(n*jsonByteExpansion+len(`""`))
	}
	var walk func(reflect.Value, int) bool
	walk = func(v reflect.Value, depth int) bool {
		if !v.IsValid() {
			return add(4)
		}
		// Each SDK value level adds a struct and a map or slice. Reserve
		// additional levels for the enclosing view event and its pointers.
		if depth > 2*resourcev2.MaxValueDepth+32 {
			return false
		}
		switch v.Kind() {
		case reflect.Interface, reflect.Pointer:
			if v.IsNil() {
				return add(4)
			}
			return walk(v.Elem(), depth+1)
		case reflect.String:
			return text(v.Len())
		case reflect.Struct:
			// Value.MarshalJSON emits fields tagged json:"-". Count every
			// variant and its tagged wrapper without materializing JSON.
			if v.Type() == valueType {
				if !add(128) {
					return false
				}
				// SDK protobuf decoding canonicalizes timestamps to UTC.
				// Bound that spelling without materializing the body again.
				if v.Field(kindField.Index[0]).String() == "timestamp" && !text(40) {
					return false
				}
				for i := range v.NumField() {
					if !walk(v.Field(i), depth+1) {
						return false
					}
				}
				return true
			}
			if !add(2) {
				return false
			}
			for i := range v.NumField() {
				field := v.Type().Field(i)
				if field.PkgPath != "" || field.Tag.Get("json") == "-" {
					continue
				}
				name := field.Tag.Get("json")
				if name == "" {
					name = field.Name
				}
				if !text(len(name)) || !add(2) || !walk(v.Field(i), depth+1) {
					return false
				}
			}
			return true
		case reflect.Map:
			if v.IsNil() {
				return add(4)
			}
			if !add(2) {
				return false
			}
			iter := v.MapRange()
			for iter.Next() {
				if !walk(iter.Key(), depth+1) || !add(2) || !walk(iter.Value(), depth+1) {
					return false
				}
			}
			return true
		case reflect.Slice, reflect.Array:
			if v.Kind() == reflect.Slice && v.IsNil() {
				return add(4)
			}
			if v.Type().Elem().Kind() == reflect.Uint8 {
				return text(v.Len())
			}
			if !add(2) {
				return false
			}
			for i := range v.Len() {
				if !add(1) || !walk(v.Index(i), depth+1) {
					return false
				}
			}
			return true
		default:
			return add(32)
		}
	}
	ok := walk(reflect.ValueOf(value), 0)
	return size, ok
}

func (v *sourceView) appendLocked(event viewdata.Event) bool {
	if len(v.queue) >= sourceViewQueueItems {
		return false
	}
	if _, ok := sourceViewSize(event, sourceViewQueueBytes-v.bytes); !ok {
		return false
	}
	size, err := sourceJSONSize(event)
	if err != nil {
		if v.ctrl != nil && v.ctrl.logger != nil {
			v.ctrl.logger.Warnw(
				context.Background(),
				"source view event encoding failed",
				"pluginID",
				v.session.pluginID,
				"errorClass",
				telemetryutil.ErrorClass(err),
			)
		}
		return false
	}
	if size > sourceViewQueueBytes-v.bytes || size > viewdata.BatchBytes {
		return false
	}
	var control queuedSourceViewEvent
	control.event, control.bytes = event, size
	v.queue = append(v.queue, control)
	v.bytes += size
	v.signal()
	return true
}

func (v *sourceView) releaseQueueLocked() {
	for i := range v.queue {
		v.queue[i].release(v.transientLedger)
		v.queue[i] = queuedSourceViewEvent{}
	}
	v.queue = nil
	v.bytes = 0
}

func (item queuedSourceViewEvent) release(ledger *sourceWindowScratch) {
	for _, member := range item.members {
		member.release()
	}
	item.provenance.release()
	ledger.release(item.transient)
}

// A sourceFieldMask is the pointers of a reader, compiled once. A nil subtree selects the
// entire value, including when another pointer names one of its children.
type sourceFieldMask map[string]sourceFieldMask

// anyElement names every element of a list in a pointer of a projection. In a map it is the name of a member, like any other.
const anyElement = "*"

// sourceFields is the mask of what a projection takes of a body: nil takes all of it, and a mask that selects no member takes none.
func sourceFields(projection viewdata.Projection) sourceFieldMask {
	if !projection.CutsBody() {
		return nil
	}
	root := make(sourceFieldMask)
	for _, path := range projection.Fields {
		node := root
		path = strings.TrimPrefix(path, "/")
		for {
			name, rest, more := strings.Cut(path, "/")
			name = strings.ReplaceAll(strings.ReplaceAll(name, "~1", "/"), "~0", "~")
			if !more {
				node[name] = nil
				break
			}
			child, exists := node[name]
			if !exists {
				child = make(sourceFieldMask)
				node[name] = child
			} else if child == nil {
				break
			}
			node, path = child, rest
		}
	}
	return root
}

// and takes what either mask takes.
func (mask sourceFieldMask) and(other sourceFieldMask) sourceFieldMask {
	if mask == nil || other == nil {
		return nil
	}
	both := maps.Clone(mask)
	for name, child := range other {
		if held, exists := both[name]; exists {
			child = held.and(child)
		}
		both[name] = child
	}
	return both
}

// cut takes out of a decoded value what the mask does not take, as the decoder does of a packed one (decodeSourceBody).
func (mask sourceFieldMask) cut(value *resourcev2.Value) {
	if mask == nil {
		return
	}
	switch value.Kind {
	case packedSourceMapKind:
		for name, member := range value.Map {
			next, selected := mask[name]
			if !selected || !next.reaches(member) {
				delete(value.Map, name)
				continue
			}
			next.cut(&member)
			value.Map[name] = member
		}
	case packedSourceListKind:
		end := 0
		for i := range value.List {
			next, selected := mask.element(i)
			if !selected || !next.reaches(value.List[i]) {
				var null resourcev2.Value
				null.Kind = packedSourceNullKind
				value.List[i] = null
				continue
			}
			next.cut(&value.List[i])
			end = i + 1
		}
		value.List = value.List[:end]
	default:
		var none resourcev2.Value
		none.Kind, none.Map = packedSourceMapKind, map[string]resourcev2.Value{}
		*value = none
	}
}

// reaches says whether the value can hold what the mask names, as within does of a packed one.
func (mask sourceFieldMask) reaches(value resourcev2.Value) bool {
	return mask == nil || value.Kind == packedSourceMapKind || value.Kind == packedSourceListKind
}

// Count the encoder's output without retaining a second copy of the value.
type sourceJSONBytes int

func (n *sourceJSONBytes) Write(p []byte) (int, error) {
	*n += sourceJSONBytes(len(p))
	return len(p), nil
}

func sourceJSONSize(value any) (int, error) {
	var encoded sourceJSONBytes
	if err := json.NewEncoder(&encoded).Encode(value); err != nil {
		return 0, err
	}
	return int(encoded) - 1, nil // Encode appends one newline.
}

// sourceCovers is what a delivery covers of each record: the fields its reader draws, by the places of the type.
type sourceCovers struct {
	fields [][]string
	places resourcecatalog.WriteOnly
}

// of takes out of body what is to be covered and names it; a nil receiver covers nothing.
func (c *sourceCovers) of(body *resourcev2.Value) []string {
	if c == nil {
		return nil
	}
	return coverFields(body, c.fields, c.places)
}

// coversOf is nil for a reader that did not ask to have covered what may be secret. A type whose schema the host has not
// read has every text of it covered: what the host has not judged is not shown. A plugin that resolves no schema marks
// nothing, so that names and shapes judge its values, as on the page of one object (ConcealedValues).
func (item *queuedSourceViewEvent) coversOf(ctrl *controller, pluginID string) *sourceCovers {
	// A list of several connections is told no value of a type that holds credentials, whatever its page asks for. The schema says which those are; until it is read every text is one (UnionArm.judge).
	withheld := item.member != nil && item.member.sensitive
	if !item.projection.Conceal && !withheld {
		return nil
	}
	places, _, known := ctrl.sensitivePlaces(pluginID, item.target.Route.Connection, item.target.Type)
	if !known && ctrl.resolvesSchemas(context.Background(), pluginID) {
		places = resourcecatalog.WriteOnly{Everything: true, Paths: nil}
	}
	covers := &sourceCovers{fields: make([][]string, 0, len(item.projection.Fields)), places: places}
	for _, pointer := range item.projection.Fields {
		steps := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
		for i := range steps {
			steps[i] = strings.ReplaceAll(strings.ReplaceAll(steps[i], "~1", "/"), "~0", "~")
		}
		covers.fields = append(covers.fields, steps)
	}
	return covers
}

// Only the delivery worker materializes bodies. Captured immutable handles and
// all decode/output scratch remain charged through synchronous delivery. Each
// record carries its visuals as the derived store holds them now, so a record is
// never older than a visual change emitted before it.
func (item *queuedSourceViewEvent) materialize(ctrl *controller, pluginID, owner, targetID string) (viewdata.Event, error) {
	event := item.event
	if event.Status != nil && event.Status.Coverage != nil {
		status := event.Status.CopyCoverage()
		event.Status = &status
	}
	if item.lent != nil {
		item.lent.clean(&event)
	}
	if len(item.members) == 0 {
		return event, nil
	}
	records := make([]viewdata.ViewRecord, 0, len(item.members))
	if h := item.members[0].header; h != nil && h.memberRevision != "" {
		event.MemberRevisions = make([]string, len(item.members))
	}
	covers := item.coversOf(ctrl, pluginID)
	// What is lent and what is covered is judged by the whole record: what names a value secret may lie beside it and be drawn by no column. Any other reader's is cut as it is decoded.
	whole := item.lent != nil || covers != nil
	mask := item.fields
	if whole {
		mask = nil
	}
	read := func(member sourceMember) (resourcev2.Record, error) {
		record, err := materializeSourceRecord(member, mask)
		return resourcev2.Record{
			Reference: record.Reference, Body: record.Body, Representation: item.binding,
			Coverage: record.Coverage, SourceRevision: record.SourceRevision, Derived: nil,
		}, err
	}
	// The records of a lent view are withheld together, so that the schema is read once for them, and before anything else looks at a body.
	var lent []resourcev2.Record
	var masked [][]string
	if item.lent != nil {
		lent = make([]resourcev2.Record, len(item.members))
		var err error
		for i, member := range item.members {
			if lent[i], err = read(member); err != nil {
				return event, err
			}
		}
		if lent, masked, err = item.lent.withhold(ctrl, item.binding.ID, lent); err != nil {
			return event, err
		}
	}
	for i, member := range item.members {
		var record resourcev2.Record
		var err error
		if lent != nil {
			record = lent[i]
		} else if record, err = read(member); err != nil {
			return event, err
		}
		covered := covers.of(&record.Body)
		if whole {
			item.fields.cut(&record.Body)
		}
		row, err := item.viewRecord(owner, targetID, member, record)
		if err != nil {
			return event, err
		}
		if item.lent != nil {
			// What the owner's plugin and the host made of the object beside its body is not lent.
			row.DisplayName, row.Facts = "", nil
		} else {
			row.Visuals = ctrl.visualsOf(row.AddressKey)
		}
		row.Covered = covered
		if masked != nil {
			row.Covered = slices.Concat(masked[i], covered)
		}
		records = append(records, row)
		if event.MemberRevisions != nil {
			event.MemberRevisions[i] = member.header.memberRevision
		}
	}
	if event.Kind == sourceEventSnapshot {
		event.Records = records
	} else {
		event.Upserts = records
	}
	// The reservation was a worst case, made before the row was encoded. The window pays for the event it actually receives.
	size, err := sourceJSONSize(event)
	if err != nil {
		return event, err
	}
	if item.bytes > viewdata.BatchBytes {
		size += viewdata.ControlBytes // An indivisible record leaves room for its controls.
	}
	if size > viewdata.BatchBytes {
		return event, resourcev2.NewError(scopeCodeResourceLimit, "Source view record exceeds the delivery limit.")
	}
	item.bytes = size
	return event, nil
}

// pinSnapshotLocked tracks charges that cannot be released by a dispatch or
// acknowledgment. A worker cannot wait on changes queued behind its snapshot.
func (v *sourceView) pinSnapshotLocked(bytes int) {
	v.snapshotPinned += bytes
	v.transientLedger.pinned.Add(int64(bytes))
}

// releaseSnapshotLocked drops references to un-emitted members and coverage.
func (v *sourceView) releaseSnapshotLocked() {
	if v.snapshotPinned != 0 {
		v.transientLedger.pinned.Add(-int64(v.snapshotPinned))
		v.snapshotPinned = 0
	}
	for i := range v.snapshot {
		v.snapshot[i].release()
	}
	v.snapshot = nil
	v.snapshotChunks = nil
	if status := v.snapshotStatus; status != nil {
		status.provenance.release()
		status.provenance = nil
	}
	if v.snapshotArrayBytes > 0 {
		v.transientLedger.release(v.snapshotArrayBytes)
		v.snapshotArrayBytes = 0
	}
}

// retrySnapshotLocked schedules a bounded view resynchronization without
// waiting under either the session or view lock. The full required capacity
// includes the array released here, avoiding self-wakeup retry loops.
func (v *sourceView) retrySnapshotLocked(required int) {
	v.withdrawStreamedLocked()
	v.releaseSnapshotLocked()
	v.snapshotBinding = resourcev2.Representation{}
	v.snapshotTarget = resourcev2.ReadTarget{}
	v.snapshotStatus = nil
	v.synced = false
	if v.retryCancel != nil {
		close(v.retryCancel)
	}
	cancel := make(chan struct{})
	v.retryCancel = cancel
	generation := v.generation
	go func() {
		for {
			changed := v.transientLedger.whenAvailable(required)
			if changed == nil {
				break
			}
			select {
			case <-changed:
			case <-cancel:
				return
			}
		}
		// The snapshot is built again from the rows the session holds: the host is asked about the reader before it is.
		if !v.session.lockAdmitted(true, false) {
			return
		}
		defer v.session.unlockAdmitted()
		v.mu.Lock()
		if v.closed || v.retryCancel != cancel || v.generation != generation {
			v.mu.Unlock()
			return
		}
		v.retryCancel = nil
		v.mu.Unlock()
		v.syncLocked("")
	}()
}

// Reset, replacement, failure and close all retire the previous delivery, including its selected root read.
func (v *sourceView) retireDeliveryLocked() {
	v.deliveryRevision++
	v.cancelRootReadLocked()
	if v.retryCancel != nil {
		close(v.retryCancel)
		v.retryCancel = nil
	}
}

func sourceStatusDenied(status *viewdata.HostSourceStatus) bool {
	if status.State != sourceStateFailed || status.Error == nil {
		return false
	}
	_, denied := sourceFailureClass(status.Error)
	return denied
}

// A retry waits for a pending retirement, but only a denial survives closure.
// Keep the retirement in the existing snapshot slot, not a second queue.
func (v *sourceView) retirementPendingLocked() bool {
	status := v.snapshotStatus
	return status != nil && (status.syncFailed || sourceStatusDenied(&status.HostSourceStatus))
}

// The session admitted the reader for a new authority. Keep its view and private pull cursor, but never reuse a label pinned to the old authority.
// Repeat the new identity on later resets too: the original reset may have been replaced or lost while the window was away.
func (v *sourceView) reopenLocked(target resourcev2.ReadTarget, mode string) {
	v.member.moved()
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return
	}
	v.targetID = uuid.NewString()
	v.reopened = &viewdata.Opened{ViewID: v.id, Mode: mode, PullCursor: "", Target: target, TargetID: v.targetID}
	if !v.retirementPendingLocked() {
		v.queueResetLocked("sourceReset", "Source binding changed.")
	}
}

func (v *sourceView) resetLocked(reason, message string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed || v.retirementPendingLocked() {
		return
	}
	v.queueResetLocked(reason, message)
}

func (v *sourceView) queueResetLocked(reason, message string) {
	if reason == "overflow" {
		ctx := v.session.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		telemetry.RecordPluginStreamEvent(ctx, v.session.pluginID, "source", "overflow")
		if v.ctrl != nil && v.ctrl.logger != nil {
			v.ctrl.logger.Warnw(ctx, "source view queue overflow", "pluginID", v.session.pluginID)
		}
	}
	v.retireDeliveryLocked()
	if v.generation == "" {
		v.generation = uuid.NewString()
	}
	event := v.nextLocked(viewdata.KindReset)
	event.Reset = &viewdata.HostSourceViewReset{Reason: reason, Message: message, Provider: "", Authority: "", Mode: ""}
	if opened := v.reopened; opened != nil {
		event.Route, event.TargetID = &opened.Target.Route, opened.TargetID
		event.Reset.Provider, event.Reset.Authority, event.Reset.Mode = opened.Target.Provider, opened.Target.Authority, opened.Mode
	}
	v.releaseQueueLocked()
	v.releaseSnapshotLocked()
	v.snapshotBinding = resourcev2.Representation{}
	v.snapshotTarget = resourcev2.ReadTarget{}
	v.snapshotStatus = nil
	v.control = &event
	v.synced = false
	v.streamed, v.rowsReady = 0, false
	v.signal()
}

// failSnapshotLocked emits a terminal, empty snapshot rather than repeatedly
// resynchronizing an envelope that can never fit. code is why, for a list of several connections.
func (v *sourceView) failSnapshotLocked(message, code string) {
	// Envelope construction can fail on the delivery worker after Sync returned.
	if v.syncParent.IsValid() {
		ctx := trace.ContextWithSpanContext(context.Background(), v.syncParent)
		_, span := tracer.Start(ctx, telemetrykeys.SpanViewdataSync)
		endSourceSpan(span, "SOURCE_SYNC_FAILED")
	}
	if v.ctrl != nil && v.ctrl.logger != nil {
		v.ctrl.logger.Warnw(
			context.Background(),
			"source view snapshot failed",
			"pluginID",
			v.session.pluginID,
			"errorClass",
			"other",
		)
	}
	v.withdrawStreamedLocked()
	v.retireDeliveryLocked()
	v.releaseSnapshotLocked()
	v.snapshotBinding = resourcev2.Representation{}
	v.snapshotTarget = resourcev2.ReadTarget{}
	v.snapshotOffset = 0
	v.snapshotSequence = 0
	v.sequence = 1
	v.snapshotStatus = &sourceViewSnapshotStatus{
		HostSourceStatus: viewdata.HostSourceStatus{
			State:      sourceStateFailed,
			Mode:       v.snapshotMode,
			Continuity: "",
			Coverage:   nil,
			Count:      resourcev2.Count{Kind: sourceCountUnknown, Value: nil},
			Error:      &resourcev2.ResourceOperationError{Err: nil, Code: scopeCodeResourceLimit, Title: "", Message: message, Suggestions: nil},
			Degraded:   false,
			Answers:    v.refreshes,
			// The view holds no answer once it failed to make one.
			HeldEnumeration: "",
		},
		state:        nil,
		bytes:        viewdata.ControlBytes,
		provenance:   nil,
		route:        nil,
		syncFailed:   true,
		syncDeferred: false,
	}
	v.synced = false
	v.member.untold(code)
	v.signal()
}
func (v *sourceView) snapshotMemberTransient(member sourceMember) (int, bool) {
	cost := member.transient
	if member.header != nil && member.header.memberRevision != "" {
		// String header in the event array plus decimal JSON output and allocator rounding.
		if cost < 0 || cost > maxSourceTransientBytes-64 {
			return 0, false
		}
		cost += 64
	}
	return cost, cost >= 0 && cost <= maxSourceTransientBytes
}

// sourceViewRecordSize is a bound of what a record adds to an event. It adds up what the member was measured at when it was admitted, because a snapshot asks it for every row that the
// session holds, under the session's lock.
func (v *sourceView) sourceViewRecordSize(member sourceMember, binding resourcev2.Representation, limit int) (int, bool) {
	h := member.header
	if h == nil {
		return 0, false
	}
	output := member.bodyOutput
	if v.fields != nil {
		var ok bool
		output, ok = v.fields.projectedBound(member.body, 0)
		if !ok {
			return 0, false
		}
	}
	if output < 0 || output > limit {
		return 0, false
	}
	if h.memberRevision != "" {
		stampBytes := len(h.memberRevision) + len(`"",`) // Decimal digits, quotes and array separator.
		if stampBytes > limit-output {
			return 0, false
		}
		output += stampBytes
	}
	visuals := visualsJSONBound(member)
	if visuals > limit-output {
		return 0, false
	}
	output += visuals
	facts := factBytes(member.facts, v.projection.Facts)
	if facts > limit-output {
		return 0, false
	}
	output += facts
	name := h.toldName(v.projection, v.session.searchNamed)
	output += h.output + (len(binding.ID)+len(binding.Revision)+len(name))*jsonByteExpansion
	if v.lent != nil && v.lent.marked.Load() {
		output *= lentGrowth
	}
	return output, output <= limit
}

func (v *sourceView) logError(stage string, err error) {
	if v.ctrl != nil && v.ctrl.logger != nil {
		v.ctrl.logger.Debugw(
			context.Background(),
			"source view processing failed",
			"pluginID",
			v.session.pluginID,
			"stage",
			stage,
			"errorClass",
			telemetryutil.ErrorClass(err),
		)
	}
}

// untellable is why a record is not told whose size was refused, for a list of several connections: a body that cannot be read has no size either.
func (v *sourceView) untellable(member sourceMember) string {
	if v.fields != nil {
		if _, readable := v.fields.projectedBound(member.body, 0); !readable {
			return union.CodeUnreadable
		}
	}
	return scopeCodeResourceLimit
}

func (v *sourceView) snapshotRecordSize(member sourceMember, cost, limit int) (int, string) {
	if !v.transientLedger.reserve(cost) {
		return 0, "Source view transient exceeds host limits."
	}
	defer v.transientLedger.release(cost)
	size, ok := v.sourceViewRecordSize(member, v.snapshotBinding, limit)
	if !ok {
		return 0, "Source view record exceeds host limits."
	}
	return size, ""
}

func (v *sourceView) syncLocked(reason string) {
	if v.part != nil && (v.session.status.State == sourceStateFailed || v.lostRowLocked()) {
		v.leaveLocked()
		return
	}
	// No source membership is authoritative before the first snapshot boundary.
	// Keep an established snapshot available while a refresh is in progress.
	if !v.session.hasSnapshot && v.session.status.State != "failed" && v.session.status.State != "finished" {
		if reason != "" {
			v.restartStreamed(reason, "Source view resynchronized.")
		}
		v.offerRowsLocked()
		return
	}
	if !v.member.admits(v) {
		return
	}
	// The rows the session holds are copied out only for a reader that the host admitted in this critical section (see admitsLocked). A session that holds no rows has none
	// to give, and an empty snapshot still tells a reader that access was lost.
	if len(v.session.members) != 0 && !v.session.admitsLocked(v.owner) {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return
	}
	if v.retirementPendingLocked() {
		if !v.snapshotStatus.syncFailed {
			return
		}
		if !sourceStatusDenied(&v.session.status) {
			v.snapshotStatus.syncDeferred = true
			return
		}
		// Access loss is authoritative for the source and supersedes local failure.
		v.queueResetLocked("sourceReset", "Source access was lost.")
	} else if reason != "" && v.synced {
		v.queueResetLocked(reason, "Source view resynchronized.")
	}
	streamed := v.streamed
	if streamed == 0 {
		v.retireDeliveryLocked()
		v.generation = uuid.NewString()
		v.sequence = 0
		v.releaseQueueLocked()
	}
	v.synced = true
	v.rowsReady = false
	v.releaseSnapshotLocked()
	v.snapshotMode = v.session.mode
	if object := v.object(); v.part != nil && object != nil {
		object.observe(v.session.members[object.key].header, v.session.provenance != nil && v.session.provenance.coverage.Enumeration == resourcev2.EnumerationExhausted)
	}
	rows, count := v.rowsLocked()
	if streamed > 0 {
		rows, count = v.session.unstreamedLocked(streamed)
	}
	limit := v.transientLedger.limit()
	if count > 0 {
		const arrayOverhead = 256
		perMember := int(unsafe.Sizeof(sourceMember{})) + 32
		if count > (limit-arrayOverhead)/perMember {
			v.failSnapshotLocked("Source view snapshot exceeds host limits.", scopeCodeResourceLimit)
			return
		}
		bytes := arrayOverhead + count*perMember
		if !v.transientLedger.reserve(bytes) {
			v.retrySnapshotLocked(bytes)
			return
		}
		v.snapshotArrayBytes = bytes
	}
	v.snapshot = make([]sourceMember, 0, count)
	v.snapshotTarget = v.session.target
	v.snapshotNamed = v.session.searchNamed
	v.snapshotGeneration = v.session.pluginGeneration.generationID
	if len(v.session.members) > 0 {
		v.snapshotBinding = v.session.ctx.Value(sourceBindingKey{}).(sourceBinding).Representation
	}
	base := newViewEvent(v.id, v.generation, "18446744073709551615", sourceEventSnapshot)
	baseBytes, ok := sourceViewSize(base, sourceViewQueueBytes)
	chunk := viewCharge{decode: 0, bytes: baseBytes}
	chunkTransientLimit := limit - v.snapshotArrayBytes
	chunkStart := 0
	for member := range rows {
		cost, valid := v.snapshotMemberTransient(member)
		if !valid || cost > chunkTransientLimit {
			v.failSnapshotLocked("Source view record transient exceeds host limits.", scopeCodeResourceLimit)
			return
		}
		size, failure := v.snapshotRecordSize(member, cost, sourceViewQueueBytes-baseBytes-1)
		if failure == "Source view transient exceeds host limits." {
			v.retrySnapshotLocked(v.snapshotArrayBytes + cost)
			return
		}
		if !ok || failure != "" {
			if failure == "" {
				failure = "Source view record exceeds host limits."
			}
			v.failSnapshotLocked(failure, v.untellable(member))
			return
		}
		if len(v.snapshot) > chunkStart && (len(v.snapshot)-chunkStart == sourceViewChunkRecords || size+1 > viewdata.BatchBytes-chunk.bytes || chunk.with(cost, size+1).total() > chunkTransientLimit) {
			v.snapshotChunks = append(v.snapshotChunks, sourceSnapshotChunk{end: len(v.snapshot), bytes: chunk.bytes, transient: chunk.total()})
			chunkStart = len(v.snapshot)
			chunk = viewCharge{decode: 0, bytes: baseBytes}
		}
		member.retain()
		v.snapshot = append(v.snapshot, member)
		chunk = chunk.with(cost, size+1)
	}
	if len(v.snapshot) > chunkStart {
		v.snapshotChunks = append(v.snapshotChunks, sourceSnapshotChunk{end: len(v.snapshot), bytes: chunk.bytes, transient: chunk.total()})
	}
	route := v.snapshotTarget.Route
	status := &sourceViewSnapshotStatus{HostSourceStatus: v.statusNowLocked(), state: nil, bytes: 0, provenance: nil, route: &route, syncFailed: false, syncDeferred: false}
	status.state = v.objectStateLocked(status.HostSourceStatus)
	base.Kind = "snapshotEnd"
	base.Status, base.State = &status.HostSourceStatus, status.state
	base.Route, base.TargetID = status.route, v.targetID
	if status.bytes, ok = sourceViewSize(base, viewdata.BatchBytes); !ok {
		v.failSnapshotLocked("Source view status exceeds host limits.", scopeCodeResourceLimit)
		return
	}
	if status.Coverage != nil {
		status.provenance = v.session.provenance.retain()
	}
	v.snapshotStatus = status
	if v.snapshotArrayBytes != 0 {
		v.pinSnapshotLocked(v.snapshotArrayBytes)
	}
	v.synced = !v.retirementPendingLocked()
	v.streamed = 0
	v.snapshotOffset = 0
	v.snapshotSequence = v.sequence
	v.sequence += uint64(len(v.snapshotChunks) + 1)
	v.signal()
}
func (v *sourceView) statusLocked() {
	v.member.tell(v)
	v.mu.Lock()
	if v.rootRead != nil && (v.session.status.State != sourceStateFollowing || v.session.status.Error != nil) {
		v.cancelRootReadLocked()
	}
	if v.closed {
		v.mu.Unlock()
		return
	}
	failed := v.session.status.State == sourceStateFailed
	if !v.synced || v.part != nil && failed {
		v.mu.Unlock()
		if failed {
			v.syncLocked("")
		}
		return
	}
	event := v.nextLocked("status")
	status := v.statusNowLocked()
	event.Status = &status
	event.State = v.objectStateLocked(status)
	if !v.appendLocked(event) {
		v.mu.Unlock()
		v.resetLocked("overflow", "Source view queue overflowed.")
		v.syncLocked("")
		return
	}
	if status.Coverage != nil {
		v.queue[len(v.queue)-1].provenance = v.session.provenance.retain()
	}
	v.mu.Unlock()
}
func (v *sourceView) failChangesLocked(event viewdata.Event, message, code string) {
	if v.ctrl != nil && v.ctrl.logger != nil {
		v.ctrl.logger.Warnw(
			context.Background(),
			"source view change publication failed",
			"pluginID",
			v.session.pluginID,
			"errorClass",
			"other",
		)
	}
	event.Kind = viewdata.KindReset
	event.State = nil
	event.Upserts = nil
	event.Removes = nil
	event.Reset = &viewdata.HostSourceViewReset{Reason: "resync", Message: message}
	v.releaseQueueLocked()
	v.control = &event
	v.generation = uuid.NewString()
	v.failSnapshotLocked(message, code)
}

// viewChangeEvents is how many events of several changes a reader's scratch holds at least, so that a few of large objects can wait for a slow reader.
const viewChangeEvents = 8

// changeOutputSize is the size of the event with the members that go in it, and how many those are: as many, in order, as one batch and a share of the scratch hold.
// It is false when the event alone is over a batch.
func (v *sourceView) changeOutputSize(event viewdata.Event, members []sourceMember) (int, int, bool) {
	size, ok := sourceViewSize(event, viewdata.BatchBytes)
	if !ok {
		return 0, 0, false
	}
	binding := v.session.ctx.Value(sourceBindingKey{}).(sourceBinding).Representation
	share := v.transientLedger.limit() / viewChangeEvents
	charge := viewCharge{decode: 0, bytes: size}
	for held, member := range members {
		record, fits := v.sourceViewRecordSize(member, binding, viewdata.BatchBytes-charge.bytes-1)
		next := charge.with(member.transient, record+1)
		if !fits || held > 0 && next.total() > share {
			return charge.bytes, held, true
		}
		charge = next
	}
	return charge.bytes, len(members), true
}

func (v *sourceView) changeTransientEstimate(members []sourceMember, refs []resourcev2.ResourceReference, input int) (int, bool) {
	identity, ok := sourceViewSize(struct {
		Generation, Owner, TargetID string
		Target                      resourcev2.ReadTarget
	}{v.session.pluginGeneration.generationID, v.owner, v.targetID, v.session.target}, sourceViewQueueBytes)
	if !ok {
		return 0, false
	}
	size := 0
	add := func(n, multiplier int) bool {
		if n < 0 || multiplier <= 0 || n > (maxSourceTransientBytes-size)/multiplier {
			return false
		}
		size += n * multiplier
		return true
	}
	// Account for decoded input, canonical addresses, envelope keys, JSON scratch,
	// and slice growth before any envelope or removal is constructed.
	if !add(input, 8) || !add(len(members)+len(refs), 512) {
		return 0, false
	}
	for range members {
		if !add(identity, 8) {
			return 0, false
		}
	}
	for range refs {
		if !add(identity, 8) {
			return 0, false
		}
	}
	decode := 0 // The worker decodes one record at a time.
	for _, member := range members {
		decode = max(decode, member.transient)
	}
	if !add(decode, 1) {
		return 0, false
	}
	for _, ref := range refs {
		member, err := sourceMemberTransientEstimate(resourcev2.SourceObservation{Record: resourcev2.SourceRecord{Reference: ref}}, maxSourceTransientBytes)
		if err != nil || !add(member, 1) {
			return 0, false
		}
	}
	return size, true
}

// changesLocked tells the reader of a batch of changes, in as many events as their bytes need. The removals go with the first.
func (v *sourceView) changesLocked(members []sourceMember, refs []resourcev2.ResourceReference) {
	if !v.session.admitsLocked(v.owner) {
		return
	}
	if v.part != nil {
		var told bool
		if members, refs, told = v.changesOfPartLocked(members, refs); !told {
			return
		}
	}
	v.member.tell(v)
	for {
		told, overflow := v.queueChangesLocked(members, refs)
		if overflow {
			v.resetLocked("overflow", "Source view queue overflowed.")
			v.syncLocked("")
			return
		}
		if members, refs = members[told:], nil; len(members) == 0 {
			return
		}
	}
}

// removals names the rows of the view that the references are of.
func (v *sourceView) removals(refs []resourcev2.ResourceReference) ([]viewdata.HostRecordRemoval, error) {
	removes := make([]viewdata.HostRecordRemoval, len(refs))
	for i, ref := range refs {
		key, address, err := v.member.rowIdentity(v.session.pluginGeneration.generationID, v.owner, v.targetID, v.session.target, ref)
		if err != nil {
			return nil, err
		}
		removes[i] = viewdata.HostRecordRemoval{Key: key, AddressKey: address}
	}
	return removes, nil
}

// queueChangesLocked queues one event with the removals and the members that fit beside them, and says how many those are. An overflow says that the queue cannot
// hold the event, or that no event can hold the first member.
func (v *sourceView) queueChangesLocked(members []sourceMember, refs []resourcev2.ResourceReference) (int, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if w := v.rootRead; w != nil && v.session.members[w.header.key].header != w.header {
		v.cancelRootReadLocked()
	}
	if v.closed || !v.synced {
		return len(members), false
	}
	event := v.nextLocked("changes")
	if v.object() != nil {
		event.State = v.objectStateLocked(v.statusNowLocked())
	}
	size, told, ok := v.changeOutputSize(event, members)
	if !ok {
		return 0, true
	}
	referenceBytes, ok := sourceViewSize(refs, sourceViewQueueBytes-size)
	if !ok {
		return 0, true
	}
	transient, ok := v.changeTransientEstimate(members[:told], refs, size+referenceBytes)
	if !ok {
		v.failChangesLocked(event, "Source view transient exceeds host limits.", scopeCodeResourceLimit)
		return len(members), false
	}
	if !v.transientLedger.reserve(transient) {
		return 0, true
	}
	defer func() {
		if transient > 0 {
			v.transientLedger.release(transient)
		}
	}()
	if len(refs) > 0 {
		removes, err := v.removals(refs)
		if err != nil {
			v.logError("removal_identity", err)
			v.failChangesLocked(event, "Source view removal could not be enveloped.", union.CodeUnreadable)
			return len(members), false
		}
		event.Removes = removes
		// The removals take room: what no longer fits beside them goes in the next event.
		size, told, ok = v.changeOutputSize(event, members[:told])
	}
	if !ok || told == 0 && len(refs) == 0 && len(members) > 0 || len(v.queue) >= sourceViewQueueItems || size > sourceViewQueueBytes-v.bytes {
		return 0, true
	}
	for _, member := range members[:told] {
		member.retain()
	}
	binding, _ := v.session.ctx.Value(sourceBindingKey{}).(sourceBinding)
	var queued queuedSourceViewEvent
	queued.event, queued.bytes, queued.transient, queued.members = event, size, transient, slices.Clone(members[:told])
	queued.named, queued.generation = v.session.searchNamed, v.session.pluginGeneration.generationID
	queued.target, queued.binding = v.session.target, binding.Representation
	v.queue = append(v.queue, queued)
	v.bytes += size
	if len(v.snapshotChunks) > 0 {
		v.pinSnapshotLocked(transient)
	}
	transient = 0
	v.signal()
	return told, false
}

func (v *sourceView) close() {
	v.stop(false)
}

// A page that explicitly closed its view will never pull its final controls.
// A host-initiated close, in contrast, must tell a still-mounted consumer.
func (v *sourceView) stop(unsubscribe bool) {
	// The pause of the reader's panel ends with its view, on every path that closes it.
	v.hidden.Stop()
	if v.lent != nil {
		v.lent.cancel()
	}
	v.mu.Lock()
	v.unsubscribed = v.unsubscribed || unsubscribe
	if !v.closed {
		v.closed = true
		v.transientLedger.detach()
		// Only access loss must be delivered ahead of the closed reset.
		if v.snapshotStatus == nil || !sourceStatusDenied(&v.snapshotStatus.HostSourceStatus) {
			v.finishCloseLocked()
		}
	}
	v.mu.Unlock()
	if v.loaded != nil {
		v.loaded()
	}
	v.session.coordinator.delivery.Cancel(v)
	v.member.ended()
}

func (v *sourceView) finishCloseLocked() {
	v.retireDeliveryLocked()
	if v.generation == "" {
		v.generation = uuid.NewString()
	}
	event := v.nextLocked(viewdata.KindReset)
	event.Reset = &viewdata.HostSourceViewReset{Reason: sourceResetClosed, Message: "Source view closed."}
	v.releaseQueueLocked()
	v.releaseSnapshotLocked()
	v.snapshotBinding = resourcev2.Representation{}
	v.snapshotTarget = resourcev2.ReadTarget{}
	v.snapshotStatus = nil
	if !v.quiet {
		v.control = &event
	}
	v.signal()
}

// waitChunkLocked releases the view lock before waiting. Only a queue overflow
// that would still block progress after every outstanding delivery drains needs
// a new snapshot. Normal delivery pressure leaves the chunk and sequence intact.
func (v *sourceView) waitChunkLocked(transient int) {
	limit := v.transientLedger.limit()
	if v.transientLedger.pinned.Load() > int64(limit-transient) {
		// A newly attached window may have reduced the share since sizing.
		// Retry with smaller chunks instead of waiting for an impossible fit.
		required := min(limit, v.snapshotArrayBytes+transient)
		v.queueResetLocked("overflow", "Source view queue overflowed.")
		v.retrySnapshotLocked(required)
		v.mu.Unlock()
		return
	}
	changed := v.transientLedger.whenAvailable(transient)
	v.mu.Unlock()
	if changed != nil {
		select {
		case <-changed:
		case <-v.wake: // Changes, resync and close must also wake this worker.
		}
	}
}

func (v *sourceView) emitLoop() {
	// A snapshot cannot display its rows until snapshotEnd, so its end is never paced. Chunks, resets and live changes are.
	defer func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.retireDeliveryLocked()
		v.releaseQueueLocked()
		v.closed = true
		v.control = nil
		v.snapshotStatus = nil
		v.snapshotBinding = resourcev2.Representation{}
		v.snapshotTarget = resourcev2.ReadTarget{}
		v.releaseSnapshotLocked()
	}()
	for {
		<-v.wake
	drain:
		for {
			if v.takeResync() {
				v.resyncAdmitted()
			}
			if v.takeAnnounce() {
				v.announceStatus()
			}
			v.mu.Lock()
			var item queuedSourceViewEvent
			var retirement *sourceViewSnapshotStatus
			immediate, awaitEnd := false, false
			switch {
			case v.control != nil:
				item.event = *v.control
				v.control = nil
			case v.snapshotStatus != nil:
				if v.snapshotOffset < len(v.snapshot) {
					chunk := v.snapshotChunks[0]
					if !v.transientLedger.reserve(chunk.transient) {
						v.waitChunkLocked(chunk.transient)
						continue
					}
					item.event.Kind = sourceEventSnapshot
					awaitEnd = len(v.snapshotChunks) == 1
					item.transient, item.bytes = chunk.transient, chunk.bytes
					item.target, item.binding, item.generation = v.snapshotTarget, v.snapshotBinding, v.snapshotGeneration
					item.named = v.snapshotNamed
					// Transfer references into a bounded chunk. A concurrent reset
					// cannot release these handles or retain the full snapshot array.
					members := v.snapshot[v.snapshotOffset:chunk.end]
					item.members = append([]sourceMember(nil), members...)
					clear(members)
					v.snapshotOffset = chunk.end
					v.snapshotChunks = v.snapshotChunks[1:]
				} else {
					item.event.Kind = "snapshotEnd"
					immediate = true
					item.bytes = v.snapshotStatus.bytes
					item.event.Status = &v.snapshotStatus.HostSourceStatus
					item.event.State = v.snapshotStatus.state
					if route := v.snapshotStatus.route; route != nil {
						item.event.Route, item.event.TargetID = route, v.targetID
					}
					item.event.ViewSyncFailed = v.snapshotStatus.syncFailed
					item.provenance = v.snapshotStatus.provenance
					v.snapshotStatus.provenance = nil
					v.releaseSnapshotLocked()
					v.snapshotBinding = resourcev2.Representation{}
					v.snapshotTarget = resourcev2.ReadTarget{}
					if v.retirementPendingLocked() {
						retirement = v.snapshotStatus
					} else {
						v.snapshotStatus = nil
					}
				}
				v.snapshotSequence++
				item.event.ViewID, item.event.ViewGeneration = v.id, v.generation
				item.event.Sequence = strconv.FormatUint(v.snapshotSequence, 10)
			case v.rowsReady:
				v.rowsReady = false
				v.mu.Unlock()
				rows, current := v.loadingRows()
				v.mu.Lock()
				if len(rows.members) == 0 || current != v.deliveryRevision {
					v.mu.Unlock()
					rows.release(v.transientLedger)
					continue
				}
				item = rows
			case len(v.queue) > 0:
				item = v.queue[0]
				v.queue[0] = queuedSourceViewEvent{}
				v.queue = v.queue[1:]
				v.bytes -= item.bytes
			default:
				closed := v.closed
				v.mu.Unlock()
				if closed {
					return
				}
				break drain
			}
			revision, targetID := v.deliveryRevision, v.targetID
			item.fields, item.projection, item.lent, item.member = v.fields, v.projection, v.lent, v.member
			v.mu.Unlock()
			func() {
				// The event gives back what it holds (its members, its provenance and its transient charge) when the window has been told it, or it is let go.
				release := func() { item.release(v.transientLedger) }
				event, err := item.materialize(v.ctrl, v.session.pluginID, v.owner, targetID)
				if err != nil {
					v.logError("materialize", err)
				} else {
					item.settle(v.transientLedger)
				}
				v.mu.Lock()
				// Resets are controls for the next generation, not payloads
				// belonging to the generation they replace.
				if revision != v.deliveryRevision && event.Kind != viewdata.KindReset {
					v.mu.Unlock()
					release()
					return
				}
				if retirement != nil {
					v.snapshotStatus = nil
					if v.closed {
						v.finishCloseLocked()
						retirement = nil // No catch-up after closure.
					} else if !retirement.syncFailed {
						v.synced = true
					}
				}
				if err != nil {
					message, code := "Source view record could not be decoded.", union.CodeUnreadable
					if resourcev2.ErrorCode(err) == scopeCodeResourceLimit {
						message, code = "Source view record exceeds the delivery limit.", scopeCodeResourceLimit
					}
					event.Kind = viewdata.KindReset
					event.State = nil
					event.Records, event.Upserts, event.Removes, event.MemberRevisions = nil, nil, nil, nil
					event.Reset = &viewdata.HostSourceViewReset{Reason: "resync", Message: message}
					item.bytes = viewdata.ControlBytes
					v.releaseQueueLocked()
					v.generation = uuid.NewString()
					v.failSnapshotLocked(message, code)
				}
				v.mu.Unlock()
				// This worker orders admitted deliveries ahead of the next control. The event is given to the delivery of the view's window, which tells the window in order,
				// and no lock is held across the call that tells it.
				bytes := max(item.bytes, viewdata.ControlBytes) + v.withState(&event)
				v.session.coordinator.delivery.Add(viewdata.Item{
					View: v, Revision: revision, Event: event, Bytes: bytes,
					Retained: event.Status != nil && sourceStatusDenied(event.Status), Immediate: immediate, AwaitImmediate: awaitEnd && err == nil, Done: release,
				})
				if immediate && v.loaded != nil {
					v.loaded()
				}
				if retirement != nil && (!retirement.syncFailed || retirement.syncDeferred) {
					s := v.session
					// The catch-up builds the snapshot again from the rows the session holds: the host is asked about the reader first.
					if s.lockAdmitted(true, false) {
						v.mu.Lock()
						current := !v.closed && v.deliveryRevision == revision
						v.mu.Unlock()
						// Honor a deferred sync during local failure; after denial,
						// catch up if the provider state changed before delivery, or if the
						// denial answered a refresh that came after it was made.
						if current && (retirement.syncFailed || s.status.Error != retirement.Error || v.refreshes != retirement.Answers) {
							v.resetLocked("resync", "Source view resynchronized.")
							v.syncLocked("")
						}
						s.unlockAdmitted()
					}
				}
			}()
		}
	}
}
