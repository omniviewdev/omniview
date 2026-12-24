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

// SourceID names what the health of a source is kept of: a provider's connection and a datasource of it. An empty
// datasource is the connection's own source.
type SourceID struct {
	Provider   access.Key
	Datasource string
}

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
}

type sourceRecord struct {
	health SourceHealth
	// written orders the records by when they were last written.
	written uint64
}

// verdict is what one answer says of its source. The zero verdict says nothing.
type verdict struct {
	good   bool
	failed Class
}

// sourceFailure is the class of a provider's error that says that its source does not work, and empty for any other. What
// a caller did (it gave up, or asked for what the source rightly refuses: a wrong query, a signal or a subject that it
// does not serve or know, or more than it can send) says nothing of the source.
func sourceFailure(err error) Class {
	if err == nil || errors.Is(err, context.Canceled) || grpcstatus.Code(err) == codes.Canceled {
		return ""
	}
	switch class := ProviderClassOf(err); class { //nolint:exhaustive // The others are the caller's.
	case ClassUnavailable, ClassDeadline, ClassDenied, ClassFailed:
		return class
	}
	return ""
}

// judge is what the admitted frames of an answer, and the failure that came with them, say of the source. Data, or the
// word that it holds none, is a good answer, whatever else failed. A frame or a row that is only "failed" may be a query
// that the source refused, so it says nothing; "denied" is the source refusing the sign-in.
func judge(frames []signals.Frame, failed Class) verdict {
	refused := false
	for i := range frames {
		frame := &frames[i]
		switch {
		case frame.Meta.Status == signals.StatusDenied:
			refused = true
		case frame.Meta.Status == signals.StatusMissing:
			return verdict{good: true, failed: ""}
		case frame.Meta.Status != signals.StatusOK:
		case frame.Meta.Kind != signals.KindNumeric:
			return verdict{good: true, failed: ""}
		default:
			for _, code := range frame.Fields[statusField].Codes {
				switch int(code) {
				case signals.StatusOK.Code(), signals.StatusMissing.Code():
					return verdict{good: true, failed: ""}
				case signals.StatusDenied.Code():
					refused = true
				}
			}
		}
	}
	if failed == "" && refused {
		failed = ClassDenied
	}
	return verdict{good: false, failed: failed}
}

// testVerdict is what a test of a saved datasource found of it. Settings that the source does not take are a source that
// does not work as it is saved.
func testVerdict(result *signals.TestResult) verdict {
	switch {
	case result == nil:
		return verdict{good: false, failed: ""}
	case result.OK:
		return verdict{good: true, failed: ""}
	case len(result.Issues) == 0:
		return verdict{good: false, failed: ClassFailed}
	}
	class := ClassFailed
	switch result.Issues[0].Code {
	case signals.IssueUnreachable:
		class = ClassUnavailable
	case signals.IssueUnauthorized:
		class = ClassDenied
	case signals.IssueRequired, signals.IssueInvalid:
		class = ClassInvalid
	case signals.IssueFailed:
	}
	return verdict{good: false, failed: class}
}

// recordLocked writes what an answer said of a source. waiting are the pairs that the answer was for, of which a failure
// keeps the connections.
func (h *Hub) recordLocked(id SourceID, heard verdict, waiting []*demand) {
	if h.closed || (!heard.good && heard.failed == "") {
		return
	}
	record := h.health[id]
	if record == nil {
		if len(h.health) >= MaxSourceRecords {
			h.dropOldestRecordLocked()
		}
		record = new(sourceRecord)
		record.health.Source = id
		h.health[id] = record
	}
	record.written = h.sequenceLocked()
	health, now := &record.health, time.Now()
	if heard.good {
		*health = SourceHealth{Source: id, LastGood: now, Since: time.Time{}, Class: "", Failures: 0, Stopped: nil, StoppedCut: false}
	} else {
		if health.Since.IsZero() {
			health.Since = now
		}
		health.Class = heard.failed
		health.Failures++
		for _, p := range waiting {
			switch {
			case slices.Contains(health.Stopped, p.key.owner):
			case len(health.Stopped) < MaxStoppedConnections:
				health.Stopped = append(health.Stopped, p.key.owner)
			default:
				health.StoppedCut = true
			}
		}
	}
	h.healthChangedLocked()
}

// recordTest writes what a test of a saved datasource found, unless what was tested has been retired since.
func (h *Hub) recordTest(op *configOp, tested *signals.Datasource, heard verdict) {
	if tested == nil || !tested.ByID() {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !op.retired {
		h.recordLocked(SourceID{Provider: op.key, Datasource: tested.ID}, heard, nil)
	}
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

// forgetHealthLocked drops the records of what is retired, so that it reads as not read yet. A write of one datasource
// (writing) changes that datasource alone.
func (h *Hub) forgetHealthLocked(matches func(access.Key) bool, writing *configOp) {
	changed := false
	for id, record := range h.health {
		if matches(id.Provider) && (writing == nil || id.Datasource == writing.datasource) {
			delete(h.health, id)
			changed = true
		} else if writing == nil {
			before := len(record.health.Stopped)
			record.health.Stopped = slices.DeleteFunc(record.health.Stopped, matches)
			changed = changed || before != len(record.health.Stopped)
		}
	}
	if changed {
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

// OnHealthChanged has told that what [Hub.SourceHealth] answers has changed, at most once each [HealthEventInterval]. It
// is told nothing of what changed, is called with no lock of the hub held, and replaces what was registered before.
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
