package signals

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// SourceID names what the health of a source is kept of: a provider's connection, and on it a datasource or, for a source
// that has none, the provider of the source. A test names a datasource alone, so ProviderID is empty for one.
type SourceID struct {
	Provider   access.Key
	ProviderID string
	Datasource string
}

// ClassIncomplete is a class of health alone: the source lacks something that it needs to be asked, a stored sign-in that
// cannot be read or a required setting that a test found no value of. It is not judged.
const ClassIncomplete Class = "incomplete"

// SourceHealth is what the hub has heard of one source, from the queries that were made of it and the tests of it as it
// is saved. It holds no text of a server or a plugin. A source that has no SourceHealth is not read yet.
type SourceHealth struct {
	Source SourceID
	// LastGood is when the source last answered, and zero when it has not.
	LastGood time.Time
	// Since is the first failure since LastGood, and zero while there is none. Class, of the last failure, Failures, the
	// count of them, and Stopped are empty with it.
	Since    time.Time
	Class    Class
	Failures int
	// Stopped are the connections whose reads of the source failed, at most [MaxStoppedConnections]; StoppedCut says that
	// there were more.
	Stopped    []access.Key
	StoppedCut bool
	// UnansweredSince is the first answer since LastGood that held nothing but rows that say "failed", and Unanswered the
	// count of them. Such an answer may be a refused query or a source that answers rubbish, so it is not a failure; only
	// a test can tell.
	UnansweredSince time.Time
	Unanswered      int
}

type sourceRecord struct {
	health SourceHealth
	// written orders the records by when they were last written.
	written uint64
}

// sourceState is what of a record a change of is told: whether it fails, and whether it gives no answer.
type sourceState struct{ failing, unanswered bool }

func (r *sourceRecord) state() sourceState {
	return sourceState{failing: !r.health.Since.IsZero(), unanswered: !r.health.UnansweredSince.IsZero()}
}

// verdict is what one answer says of its source. The zero verdict says nothing.
type verdict struct {
	good   bool
	failed Class
	// unanswered is an answer whose every row says "failed".
	unanswered bool
}

// sourceFailure is the class of a provider's error that says that its source does not work, and empty for any other. What
// a caller did (it gave up, or asked for what the source rightly refuses: a wrong query, a signal or a subject that it
// does not serve or know, or more than it can send) says nothing of the source. Unauthenticated, which no error that the
// SDK names has, is a source that cannot be asked for want of its sign-in. A native source that denies a read denies what
// was asked for, and not its sign-in.
func sourceFailure(err error, native bool) Class {
	if err == nil || errors.Is(err, context.Canceled) {
		return ""
	}
	switch grpcstatus.Code(err) { //nolint:exhaustive // The others have the class of the hub's table.
	case codes.Canceled:
		return ""
	case codes.Unauthenticated:
		return ClassIncomplete
	}
	switch class := ProviderClassOf(err); class { //nolint:exhaustive // The others are the caller's.
	case ClassUnavailable, ClassDeadline, ClassFailed:
		return class
	case ClassDenied:
		if !native {
			return class
		}
	}
	return ""
}

// judge is what the admitted frames of an answer, and the failure that came with them, say of the source. Data, or the
// word that it holds none, is a good answer, whatever else failed. "denied" is the source refusing the sign-in, except of
// a native source, which denies one resource. Frames and rows that all say "failed" are no answer; a mix with any other
// status says nothing.
func judge(frames []signals.Frame, failed Class, native bool) verdict {
	var seen answerStatuses
	for i := range frames {
		frame := &frames[i]
		if frame.Meta.Status != signals.StatusOK || frame.Meta.Kind != signals.KindNumeric {
			seen.add(frame.Meta.Status.Code())
			continue
		}
		for _, code := range frame.Fields[statusField].Codes {
			seen.add(int(code))
		}
	}
	switch {
	case seen.good:
		return verdict{good: true, failed: "", unanswered: false}
	case failed == "" && seen.denied && !native:
		failed = ClassDenied
	}
	return verdict{good: false, failed: failed, unanswered: failed == "" && seen.failed && !seen.denied && !seen.other}
}

// answerStatuses are the kinds of status that an answer holds.
type answerStatuses struct{ good, denied, failed, other bool }

func (s *answerStatuses) add(code int) {
	switch code {
	case signals.StatusOK.Code(), signals.StatusMissing.Code():
		s.good = true
	case signals.StatusDenied.Code():
		s.denied = true
	case signals.StatusFailed.Code():
		s.failed = true
	default:
		s.other = true
	}
}

// testVerdict is what a test of a saved datasource found of it. Settings that the source does not take are a source that
// does not work as it is saved.
func testVerdict(result *signals.TestResult) verdict {
	out := verdict{good: false, failed: "", unanswered: false}
	switch {
	case result == nil:
	case result.OK:
		out.good = true
	case len(result.Issues) == 0:
		out.failed = ClassFailed
	default:
		switch result.Issues[0].Code {
		case signals.IssueUnreachable:
			out.failed = ClassUnavailable
		case signals.IssueUnauthorized:
			out.failed = ClassDenied
		case signals.IssueRequired:
			out.failed = ClassIncomplete
		case signals.IssueInvalid:
			out.failed = ClassInvalid
		case signals.IssueFailed:
			out.failed = ClassFailed
		}
	}
	return out
}

// recordLocked writes what an answer said of a source. stopped is the connection that the answer was read for, which a
// failure keeps, and nil for a test.
func (h *Hub) recordLocked(id SourceID, heard verdict, stopped *access.Key) {
	if h.closed || (!heard.good && heard.failed == "" && !heard.unanswered) {
		return
	}
	record, created := h.health[id], false
	if record == nil {
		if len(h.health) >= MaxSourceRecords {
			h.dropOldestRecordLocked()
		}
		record, created = new(sourceRecord), true
		record.health.Source = id
		h.health[id] = record
	}
	record.written = h.sequenceLocked()
	before := record.state()
	health, now := &record.health, time.Now()
	switch {
	case heard.good:
		*health = SourceHealth{
			Source: id, LastGood: now, Since: time.Time{}, Class: "", Failures: 0, Stopped: nil, StoppedCut: false,
			UnansweredSince: time.Time{}, Unanswered: 0,
		}
	case heard.unanswered:
		if health.UnansweredSince.IsZero() {
			health.UnansweredSince = now
		}
		health.Unanswered++
	default:
		if health.Since.IsZero() {
			health.Since = now
		}
		health.Class = heard.failed
		health.Failures++
		switch {
		case stopped == nil || slices.Contains(health.Stopped, *stopped):
		case len(health.Stopped) < MaxStoppedConnections:
			health.Stopped = append(health.Stopped, *stopped)
		default:
			health.StoppedCut = true
		}
	}
	if created || before != record.state() {
		h.healthChangedLocked()
	}
}

// recordTest writes what a test of a saved datasource found, unless what was tested has been retired since.
func (h *Hub) recordTest(op *configOp, tested *signals.Datasource, heard verdict) {
	if tested == nil || !tested.ByID() {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if op.retired {
		return
	}
	id := SourceID{Provider: op.key, ProviderID: "", Datasource: tested.ID}
	failed := h.health[id] != nil && !h.health[id].health.Since.IsZero()
	h.recordLocked(id, heard, nil)
	if failed && heard.good {
		h.rereadLocked(op.key)
	}
}

// rereadLocked ends the watches that read the connection of a source that failed and now answers, so that they open again
// and read at once: at their next interval their charts would stay empty until then.
func (h *Hub) rereadLocked(provider access.Key) {
	reads := func(key access.Key) bool { return key == provider }
	for r := range h.readers {
		if p := h.pollers[r]; p != nil {
			if _, reading := r.catalogs[provider]; reading || p.matches(reads) {
				h.retireReaderLocked(r, EndReconfigured)
			}
		}
	}
	h.cache.invalidate(provider)
	h.scheduleLocked()
}

func (h *Hub) dropOldestRecordLocked() {
	var oldest *sourceRecord
	for _, record := range h.health {
		if oldest == nil || record.written < oldest.written {
			oldest = record
		}
	}
	delete(h.health, oldest.health.Source)
}

// forgetHealthLocked drops the records of what is retired, so that it reads as not read yet. A datasource that is named is
// the only one that changed.
func (h *Hub) forgetHealthLocked(matches func(access.Key) bool, datasource string) {
	gone := false
	for id, record := range h.health {
		switch {
		case matches(id.Provider) && (datasource == "" || id.Datasource == datasource):
			delete(h.health, id)
			gone = true
		case datasource == "":
			record.health.Stopped = slices.DeleteFunc(record.health.Stopped, matches)
		}
	}
	if gone {
		h.healthChangedLocked()
	}
}

// healthChangedLocked arms the telling of a change, unless one waits already: it then tells of this one too.
func (h *Hub) healthChangedLocked() {
	if h.closed || h.healthTold == nil || h.healthTimer != nil {
		return
	}
	h.healthTimer = time.AfterFunc(HealthEventInterval, h.tellHealth)
}

func (h *Hub) tellHealth() {
	h.mu.Lock()
	h.healthTimer = nil
	told, closed := h.healthTold, h.closed
	h.mu.Unlock()
	if !closed && told != nil {
		told()
	}
}

// OnHealthChanged has told that a source that [Hub.SourceHealth] answers appeared or went, or started or stopped failing
// or giving no answer, at most once each [HealthEventInterval]. It is told nothing of what changed, is called with no
// lock of the hub held, and replaces what was registered before.
func (h *Hub) OnHealthChanged(told func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.healthTold = told
}

// SourceHealth answers what the hub has heard of the sources, for a window and no other caller: the records of the
// connections that the rules let it read, and in each only the stopped connections that they let it read. It reads no
// source.
func (h *Hub) SourceHealth(caller invocation.Principal) ([]SourceHealth, error) {
	if caller.Kind() != invocation.KindWindow {
		return nil, denied()
	}
	all, err := h.healthRecords()
	if err != nil {
		return nil, err
	}
	refused := func(key access.Key) bool { return !h.policy.Permits(caller, key) }
	all = slices.DeleteFunc(all, func(one SourceHealth) bool { return refused(one.Source.Provider) })
	for i := range all {
		all[i].Stopped = slices.DeleteFunc(all[i].Stopped, refused)
	}
	slices.SortFunc(all, func(a, b SourceHealth) int {
		return cmp.Or(
			cmp.Compare(a.Source.Provider.Plugin, b.Source.Provider.Plugin),
			cmp.Compare(a.Source.Provider.Connection, b.Source.Provider.Connection),
			cmp.Compare(a.Source.ProviderID, b.Source.ProviderID),
			cmp.Compare(a.Source.Datasource, b.Source.Datasource),
		)
	})
	return all, nil
}

// healthRecords are copies of the records, so that the rules are asked under no lock.
func (h *Hub) healthRecords() ([]SourceHealth, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, NewError(ClassUnavailable)
	}
	out := make([]SourceHealth, 0, len(h.health))
	for _, record := range h.health {
		one := record.health
		one.Stopped = slices.Clone(one.Stopped)
		out = append(out, one)
	}
	return out, nil
}
