package checks

import (
	"cmp"
	"context"
	"hash/maphash"
	"iter"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// Retention is how long the store keeps a resolved finding, by the injected clock. Until the graph history keeps what
// happened to a finding, a resolved finding that fires again reopens with its id and its history only within this
// time.
const Retention = 7 * 24 * time.Hour

// MaxResolved is how many resolved findings the store keeps of a connection: the one resolved longest ago is dropped first.
const MaxResolved = 2000

// MaxTransitions is how many of its latest transitions a finding keeps. A finding owns less than 2 KiB of memory without
// its evidence when its sentence is at check.MaxMessageBytes, the detail of its stale mark at eval.MaxDetailBytes, its part at the
// longest text the SDK allows and it holds MaxTransitions transitions: 7 is the most that fits. The store does not clip
// the sentence or the detail, because the evaluator holds them to those bounds, and it caps the evidence there too. What
// a finding shares with the others of its subject and its check is held once.
const MaxTransitions = 7

// State is where a finding stands.
type State string

const (
	// StateOpen says the finding holds: the check fired on its subject.
	StateOpen State = "open"
	// StateSuppressed says a suppression covers a finding that holds. It is still evaluated and still recorded, and it
	// stays out of the counts.
	StateSuppressed State = "suppressed"
	// StateResolved says the check evaluated clear, or the engine stopped running it, or its subject is gone. The store
	// keeps it for Retention, or not at all when the engine drops resolved findings.
	StateResolved State = "resolved"
)

// Live reports whether the state is open or suppressed: the findings the store holds for as long as they hold.
func (s State) Live() bool { return s == StateOpen || s == StateSuppressed }

// Cause says why a live finding is stale: the population of its type was relisted, or the next evaluation was unknown
// for one of the five reasons of check.Reason, which a cause is spelled as, or its check was quarantined (over-budget).
type Cause string

// CauseRelist says the source of the subjects relisted, or listed a part without this one, so what the finding says is
// not confirmed until the next pass.
const CauseRelist Cause = "relist"

// Stale is the mark on a live finding that the engine cannot confirm. The finding stays in its state: unknown never reads
// as healthy and never resolves. A mark is never changed once it is set: a new cause or detail is a new mark.
type Stale struct {
	// Cause says why.
	Cause Cause
	// Detail is the detail of the evaluation that was unknown: at most eval.MaxDetailBytes.
	Detail string
	// At is when the finding went stale, by the injected clock. It does not move while the mark stays.
	At time.Time
}

// Finding is one check firing on one subject, or on one part of it. A *Finding that the store gives out is never changed
// again: the store replaces a finding with a new value when it changes. Read it from any goroutine, and copy it before
// changing anything.
type Finding struct {
	// ID is the fingerprint, check.Fingerprint: the same on every restart for a durable subject.
	ID string
	// Plugin is the owner of the check: the plugin that ships it, or user.
	Plugin string
	// Check is the id of the check.
	Check string
	// Version is the version of the check at the last firing.
	Version string
	// Connection is the connection the finding was found through. Two connections that observe one environment have
	// findings with equal ids, one in each.
	Connection string
	// Type is the type of the subject.
	Type string
	// Key is the key of the subject, from the code that observes it.
	Key string
	// Reference is the reference of the subject at the last firing, for a later read or a fix. It is not identity.
	Reference resourcev2.ResourceReference
	// inputVersion is the subject's facts version at the last firing, not part of the fingerprint.
	inputVersion uint64
	// Part is the part of the subject that a check with Each judged, or nil.
	Part *resourcev2.Part
	// Stable says Key is a durable key, so the finding outlives a restart. A connection-local finding is not stable.
	Stable bool
	// Reread says that the finding was cleared by a version of the subject that it had not fired on: the object was read
	// since, and the clear is not of the clock or of what was held. A provider without versions never sets it.
	Reread bool
	// Count is how many times the finding has opened: one for the first, and one more for each reopening,
	// which stops at the most that the field holds.
	Count uint16
	// revision is a mark of the provider's version of the subject that the finding last fired on, zero for none. readAt
	// is when the latest such version that was new to the finding was read, and clearRead when the version that Reread
	// speaks of was; both in seconds since 1970.
	revision  uint32
	readAt    uint32
	clearRead uint32
	// Severity is the severity of the finding: the check's, or the one a person set for it.
	Severity severity.Severity
	// Declared is the severity the check declares, set only when a person overrode it and Severity says otherwise.
	Declared severity.Severity
	// Message is the sentence of the finding at the last firing: at most check.MaxMessageBytes.
	Message string
	// reasons are those of [Finding.Reasons], nil for a check with no explains: a finding of such a check pays a word.
	reasons *[]string
	// Evidence is the evidence of the last firing, ordered by name. It is the storage of the evaluation that gave it,
	// which nothing changes again.
	Evidence []check.EvidenceItem
	// State is where the finding stands.
	State State
	// Stale is the mark of a live finding that is not confirmed. It is nil for one that is.
	Stale *Stale
	// SuppressedBy is the id of the suppression that covers a suppressed finding.
	SuppressedBy string
	// FirstSeen is when the finding first opened.
	FirstSeen time.Time
	// LastSeen is when a check last fired on it.
	LastSeen time.Time
	// Resolved is when the finding was resolved. It is the zero time unless State is StateResolved.
	Resolved time.Time
	// Transitions are the latest MaxTransitions transitions, oldest first.
	Transitions []Step
}

// Reasons are the reasons of the explains of the check, filled, at the last firing: in the order of the explains, and
// nil for a check with none.
func (f *Finding) Reasons() []string {
	if f.reasons == nil {
		return nil
	}
	return *f.reasons
}

func reasonsOf(ev *eval.Evaluation) *[]string {
	if len(ev.Result.Reasons) == 0 {
		return nil
	}
	// The evaluation is the caller's to reuse: the slice is kept by a header of its own.
	reasons := ev.Result.Reasons
	return &reasons
}

// IsStale reports whether the finding carries a stale mark.
func (f *Finding) IsStale() bool { return f.Stale != nil }

// FindingCheck is what a finding records of the check it came from, as the engine loaded it and the settings leave it
// for one connection.
type FindingCheck struct {
	// Plugin is the owner of the check: the plugin that ships it, or user. It is the plugin of the fingerprint.
	Plugin string
	// ID is the id of the check.
	ID string
	// Version is the version of the check.
	Version string
	// Major is the major number of Version, which the fingerprint holds.
	Major int
	// Severity is the severity a finding of the check has on this connection: the declared one, or the one a person set.
	Severity severity.Severity
	// Declared is the severity the check declares when it differs from Severity. It is empty otherwise.
	Declared severity.Severity
}

// Verdict is what one check decided on one subject: the Evaluations that one call of evaluate gave for it, one for the
// subject as a whole or one for each part of it. The engine hands over what the evaluator gave, as it came.
type Verdict struct {
	// Subject is the object the check was evaluated on. The store reads it during the call and keeps copies of its
	// key, its type and its reference, and nothing else of it.
	Subject *Subject
	// Check is the check the evaluations came from.
	Check FindingCheck
	// Evaluations are what the check gave for the subject, in the order it gave them. The store reads the id of the check
	// from Check, and does not read Evaluation.Check. It keeps the evidence of a result that fires, and a part by a copy
	// of it. An unknown evaluation with no part concerns every part the check has a finding on, as Evaluation.Part says.
	Evaluations []eval.Evaluation
	// OnePart says that one part alone was judged, so that what is decided of it decides nothing of the object.
	OnePart bool
}

// SuppressionScope says what a suppression covers.
type SuppressionScope string

const (
	// SuppressByFinding covers the finding whose id is Suppression.Finding.
	SuppressByFinding SuppressionScope = "finding"
	// SuppressBySubject covers every finding on the subject whose key is Suppression.Subject.
	SuppressBySubject SuppressionScope = "subject"
	// SuppressByCheck covers every finding of the check Suppression.Check.
	SuppressByCheck SuppressionScope = "check"
	// SuppressByCheckIn covers the findings of the check Suppression.Check on the subjects whose scope has Dimension equal
	// to Value, such as the namespace of a pod.
	SuppressByCheckIn SuppressionScope = "check-in"
	// SuppressByConnection covers every finding of the connection the suppressions were set for.
	SuppressByConnection SuppressionScope = "connection"
)

// SuppressionReason is the category a person gave for a suppression.
type SuppressionReason string

const (
	// SuppressAcceptedRisk says the problem is known and accepted.
	SuppressAcceptedRisk SuppressionReason = "accepted-risk"
	// SuppressFalsePositive says the check is wrong about the subject.
	SuppressFalsePositive SuppressionReason = "false-positive"
	// SuppressNotApplicable says the check does not apply to the subject.
	SuppressNotApplicable SuppressionReason = "not-applicable"
	// SuppressHandledElsewhere says something else takes care of the problem.
	SuppressHandledElsewhere SuppressionReason = "handled-elsewhere"
	// SuppressOther is any other reason.
	SuppressOther SuppressionReason = "other"
)

// Suppression is a decision to hide findings, as the settings give it. The store marks the findings it covers
// suppressed, and lifts that when the suppression ends or goes. Creating, listing and exporting suppressions is not the
// store's.
type Suppression struct {
	// ID names the suppression. Where more than one covers a finding, the one with the least id applies.
	ID string
	// Scope says what the suppression covers, and which of the fields below it reads.
	Scope SuppressionScope
	// Finding is the id of the finding, for SuppressByFinding.
	Finding string
	// Subject is the key of the subject, for SuppressBySubject.
	Subject string
	// Check is the id of the check, for SuppressByCheck and SuppressByCheckIn.
	Check string
	// Dimension and Value are a dimension of the scope of a subject and its value, for SuppressByCheckIn.
	Dimension, Value string
	// Reason is the category the person gave.
	Reason SuppressionReason
	// Expires is when the suppression ends. The zero time means it does not.
	Expires time.Time
}

// Covers reports whether the suppression, set for the finding's connection, covers it.
func (s Suppression) Covers(f *Finding) bool { return s.covers(f) }

// active reports whether the suppression holds at now.
func (s *Suppression) active(now time.Time) bool {
	return s.Expires.IsZero() || now.Before(s.Expires)
}

// covers reports whether the suppression covers f, within the connection it was set for.
func (s *Suppression) covers(f *Finding) bool {
	switch s.Scope {
	case SuppressByFinding:
		return f.ID == s.Finding
	case SuppressBySubject:
		return f.Key == s.Subject
	case SuppressByCheck:
		return f.Check == s.Check
	case SuppressByCheckIn:
		return f.Check == s.Check && inScope(f.Reference.Address.Scope, s.Dimension, s.Value)
	case SuppressByConnection:
		return true
	}
	return false
}

func inScope(entries []resourcev2.ScopeEntry, dimension, value string) bool {
	for i := range entries {
		if entries[i].Dimension == dimension && entries[i].Value == value {
			return true
		}
	}
	return false
}

// Query says which findings a read wants.
type Query struct {
	// Connection limits the read to one connection. It is empty for every connection.
	Connection string
	// Check limits it to the findings of one check.
	Check string
	// Subject limits it to the findings on the subject with this key.
	Subject string
	// ID limits it to the findings with this id: at most one for each connection.
	ID string
	// State limits it to one state. It is empty for the live findings, open and suppressed.
	State State
	// MinSeverity limits it to findings at least as severe. It is empty for every severity.
	MinSeverity severity.Severity
	// After limits it to the findings that come after a position in the order of a Snapshot.
	After *Position
}

// Position is a place in the order of a Snapshot. It is not a finding: what was there may be gone.
type Position struct {
	Severity       severity.Severity
	Check, Subject string
	Part           *resourcev2.Part
	Connection     string
}

// PositionOf is the place of a finding.
func PositionOf(f *Finding) Position {
	return Position{Severity: f.Severity, Check: f.Check, Subject: f.Key, Part: f.Part, Connection: f.Connection}
}

// precedes reports whether f comes after the position.
func (p *Position) precedes(f *Finding) bool {
	// Only what the order reads is set.
	//nolint:exhaustruct // See above.
	at := Finding{Severity: p.Severity, Check: p.Check, Key: p.Subject, Part: p.Part, Connection: p.Connection}
	return compareFindings(&at, f) < 0
}

func (q Query) keeps(f *Finding) bool {
	switch {
	case q.Check != "" && f.Check != q.Check, q.Subject != "" && f.Key != q.Subject, q.ID != "" && f.ID != q.ID:
		return false
	case q.After != nil && !q.After.precedes(f):
		return false
	case q.State == "":
		if !f.State.Live() {
			return false
		}
	case f.State != q.State:
		return false
	}
	return f.Severity.Rank() >= q.MinSeverity.Rank()
}

// Snapshot is the answer to a Query: findings in a fixed order, by severity from the most severe, then check id, subject
// key, part and connection. It is immutable: it holds findings that the store never changes again, so a reader may keep
// it while the store goes on.
type Snapshot struct {
	findings []*Finding
}

// Len returns how many findings the snapshot holds.
func (s Snapshot) Len() int { return len(s.findings) }

// At returns the i-th finding. It panics if i is out of range, as indexing does.
func (s Snapshot) At(i int) *Finding { return s.findings[i] }

// All iterates the findings in order.
func (s Snapshot) All() iter.Seq[*Finding] {
	return func(yield func(*Finding) bool) {
		for _, f := range s.findings {
			if !yield(f) {
				return
			}
		}
	}
}

// Stats counts what the store holds and what it has yet to tell.
type Stats struct {
	// Open, Suppressed and Resolved count the findings in each state.
	Open, Suppressed, Resolved int
	// Stale counts the live findings that carry a stale mark.
	Stale int
	// Queued counts the events not yet told to the sink, one being told included.
	Queued int
	// Delivering counts the goroutines that are telling the sink: zero at rest.
	Delivering int
}

// partition is what the store holds for one connection.
type partition struct {
	connection string
	// bySubject holds the findings of each subject, ordered by check and part.
	bySubject map[string][]*Finding
	// live counts the live findings of each check.
	live map[string]int
	// rows is the coverage of each type and check.
	rows map[rowKey]*coverageRow
	// quarantined holds the checks that do not run on the connection.
	quarantined map[string]Quarantine
	// relisting holds the types whose population waits for its next full pass.
	relisting map[string]struct{}
	// passes counts the passes that completed.
	passes       uint64
	suppressions []Suppression
	// applied is the time up to which the suppressions that ended have been lifted.
	applied time.Time
	// resolved holds the findings that resolved, the one resolved longest ago first, for a store that keeps them. One that
	// has reopened or been dropped since is no longer the finding of its subject, and is passed over. kept counts the
	// resolved findings the partition holds.
	resolved []*Finding
	kept     int
	// lastResolved is the time of the latest resolution: the next is given no earlier one.
	lastResolved time.Time
	// held counts the live findings of each plugin: what the budget of a plugin counts.
	held map[string]int
	// refused holds the plugins that fired on the connection while the store had no room for a finding of theirs, until the
	// engine takes them (see Refused).
	refused map[string]struct{}
	// view is the findings in the order of a Snapshot, shared by every snapshot until the partition changes. A change
	// lets go of it, so that it keeps no finding that is replaced or dropped.
	view []*Finding
}

// Store keeps the findings of the engine, the coverage of its passes and the queue in front of its sink.
//
// A finding is open, suppressed or resolved. It is created by a firing and found again by the fingerprint of its
// check, subject and part, so a resolved finding that fires again reopens with its id and its history. Only a clear
// resolves a finding by evaluation: an unknown evaluation marks it stale and leaves it where it is. The store keeps
// live findings for as long as they hold, and resolved ones, without their evidence, for Retention of the injected clock
// and no more than MaxResolved of a connection.
//
// The store keeps one copy of the strings that findings of one subject share, and no entry at all for a subject with no
// finding, so its size is that of its findings. A finding that changes is replaced by a new value, so a Snapshot and a
// Transition hold findings that never change under them.
//
// It is safe for concurrent use. A transition is told to the sink after the lock is released (see FindingSink).
//
// It takes no more than a bounded number of live findings of one plugin on one connection (MaxPluginFindings): a plugin
// that names as many objects as it likes cannot make the store hold as many findings. What the store has no room for is
// not kept, and the connection says so (see Refused). What resolved has its own bound, so that a source that makes and
// deletes objects without end takes no room of the plugin's.
type Store struct {
	mu    sync.RWMutex
	idle  *sync.Cond
	ctx   context.Context
	clock Clock
	sink  FindingSink
	// retention is how long a resolved finding is kept, and budget how many findings the checks of one plugin may hold on
	// one connection.
	retention time.Duration
	budget    int
	parts     map[string]*partition
	queues    map[string]*sinkQueue
	pending   int
	active    int
	closed    bool
}

// NewStore returns an empty store that reads time from clock and tells sink what it does. A nil sink is told nothing.
// ctx is passed to the sink; when it ends, what is queued is dropped. It keeps a resolved finding for Retention and takes
// MaxPluginFindings of a plugin on a connection.
func NewStore(ctx context.Context, clock Clock, sink FindingSink) *Store {
	return newStore(ctx, clock, sink, Retention, MaxPluginFindings)
}

// newStore is NewStore for a store that keeps resolved findings for retention, and takes
// budget findings of a plugin on a connection.
func newStore(ctx context.Context, clock Clock, sink FindingSink, retention time.Duration, budget int) *Store {
	s := new(Store)
	s.idle = sync.NewCond(&s.mu)
	s.ctx = ctx
	s.clock = clock
	s.sink = sink
	s.retention = retention
	s.budget = budget
	s.parts = make(map[string]*partition)
	s.queues = make(map[string]*sinkQueue)
	return s
}

// partition returns the partition of a connection, making it if there is none. The lock is held.
func (s *Store) partition(connection string) *partition {
	if p := s.parts[connection]; p != nil {
		return p
	}
	p := new(partition)
	p.connection = strings.Clone(connection)
	p.bySubject = make(map[string][]*Finding)
	p.live = make(map[string]int)
	p.rows = make(map[rowKey]*coverageRow)
	p.quarantined = make(map[string]Quarantine)
	p.relisting = make(map[string]struct{})
	p.held = make(map[string]int)
	p.refused = make(map[string]struct{})
	s.parts[p.connection] = p
	return p
}

// Apply records what evaluations decided, in order, under one hold of the lock: a reader sees all of the verdicts or
// none. Each evaluation is counted in the coverage of its type and check.
//
//   - A fire opens a finding, reopens a resolved one, or confirms a live one.
//   - A clear resolves a live finding and does nothing to a resolved one or to none.
//   - An unknown marks a live finding stale with its reason and never resolves, reopens or opens one.
//
// Apply keeps the evidence of an evaluation that fires, and the caller does not change it afterwards: evaluate allocates
// the evidence of each firing, so nothing else holds it. Apply keeps nothing else of the verdicts that is not a copy, so
// the caller may reuse them, the slice of evaluations and the subject when it returns.
func (s *Store) Apply(verdicts []Verdict) {
	if len(verdicts) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	// A pass judges the subjects of one type of one connection against one check, so the verdicts of a turn share a
	// partition and a row: the lookups are made again only when one of them changes.
	var current *partition
	var row *coverageRow
	for i := range verdicts {
		v := &verdicts[i]
		if current == nil || current.connection != v.Subject.Connection {
			current, row = s.partition(v.Subject.Connection), nil
		}
		if row == nil || row.typ != v.Subject.Type || row.checkID != v.Check.ID {
			row = current.row(v.Subject.Type, v.Check.ID)
		}
		var cannot check.Reason
		for j := range v.Evaluations {
			cannot = cmp.Or(cannot, s.apply(current, row, v, &v.Evaluations[j], now))
		}
		switch {
		case cannot != "":
			row.cannot(v.Subject.Key, cannot)
		case !v.OnePart:
			row.decided(v.Subject.Key)
		}
	}
	s.sweep(now)
}

// apply records one evaluation of a verdict, and returns why it could not decide, empty where it did.
func (s *Store) apply(p *partition, row *coverageRow, v *Verdict, ev *eval.Evaluation, now time.Time) check.Reason {
	// What is due is dropped before the verdict is matched: a batch and its single steps end the same, and no firing
	// reopens what retention or MaxResolved has ended.
	p.purge(now, s.retention)
	switch ev.Result.Outcome {
	case check.OutcomeFire:
		row.fired++
		row.evidenceErrors += failedEvidence(ev.Result.Evidence)
		s.fire(p, v, ev, now)
	case check.OutcomeClear:
		row.cleared++
		s.clear(p, v, ev, now)
	case check.OutcomeUnknown:
		reason := ev.Result.Reason
		if !reason.Valid() {
			reason = check.ReasonInvalid
		}
		row.unknown++
		s.unknown(p, v, ev, reason, now)
		return reason
	}
	return ""
}

func failedEvidence(items []check.EvidenceItem) uint64 {
	var failed uint64
	for i := range items {
		if items[i].Reason != "" {
			failed++
		}
	}
	return failed
}

func (s *Store) fire(p *partition, v *Verdict, ev *eval.Evaluation, now time.Time) {
	recs := p.bySubject[v.Subject.Key]
	at, found := findSlot(recs, v.Check.ID, ev.Part)
	if !found {
		s.open(p, recs, at, v, ev, now)
		return
	}
	prev := recs[at]
	if prev.State == StateResolved {
		s.reopen(p, prev, v, ev, now)
		return
	}
	s.confirm(p, prev, v, ev, now)
}

// open makes the finding of a check, subject and part that the store has none of. recs are the findings of the subject
// and at is where the new one belongs among them. A plugin that holds as many findings on the connection as the budget
// allows has none: the store notes it for the engine, which quarantines the plugin's checks, and keeps nothing of the
// firing.
func (s *Store) open(p *partition, recs []*Finding, at int, v *Verdict, ev *eval.Evaluation, now time.Time) {
	if p.held[v.Check.Plugin] >= s.budget {
		p.refused[v.Check.Plugin] = struct{}{}
		return
	}
	key, reference := subjectIdentity(recs, v.Subject)
	f := &Finding{
		ID:           check.Fingerprint(v.Check.Plugin, v.Check.ID, v.Check.Major, v.Subject.Key, ev.Part),
		Plugin:       v.Check.Plugin,
		Check:        v.Check.ID,
		Version:      v.Check.Version,
		Connection:   p.connection,
		Type:         v.Subject.Type,
		Key:          key,
		Reference:    reference,
		inputVersion: v.Subject.Version,
		revision:     revisionMark(v.Subject.Revision),
		readAt:       seconds(v.Subject.Read),
		clearRead:    0,
		Reread:       false,
		Part:         clonePart(ev.Part),
		Stable:       v.Subject.Durable,
		Severity:     v.Check.Severity,
		Declared:     v.Check.Declared,
		Message:      ev.Result.Message,
		reasons:      reasonsOf(ev),
		Evidence:     ev.Result.Evidence,
		State:        StateOpen,
		Stale:        nil,
		SuppressedBy: "",
		FirstSeen:    now,
		LastSeen:     now,
		Resolved:     time.Time{},
		Count:        1,
		Transitions:  []Step{{Kind: TransitionOpened, At: now}},
	}
	p.insert(recs, at, f)
	s.announce(p, TransitionOpened, f, now)
	s.suppressIfCovered(p, f, now)
}

// reopen opens a resolved finding again, with its id and its history. It needs room in the budget of its plugin as a new
// finding does.
func (s *Store) reopen(p *partition, prev *Finding, v *Verdict, ev *eval.Evaluation, now time.Time) {
	if p.held[prev.Plugin] >= s.budget {
		p.refused[prev.Plugin] = struct{}{}
		return
	}
	next := *prev
	observeFiring(&next, v, ev, now)
	next.State = StateOpen
	next.Resolved, next.Reread = time.Time{}, false
	if next.Count < math.MaxUint16 {
		next.Count++
	}
	next.Transitions = pushStep(prev.Transitions, Step{Kind: TransitionReopened, At: now})
	p.swap(prev, &next)
	s.announce(p, TransitionReopened, &next, now)
	s.suppressIfCovered(p, &next, now)
}

// confirm takes a firing of a check on a live finding. It lifts a stale mark, and tells a change of sentence or
// severity. A firing that changes neither still refreshes the observation without announcing a transition.
func (s *Store) confirm(p *partition, prev *Finding, v *Verdict, ev *eval.Evaluation, now time.Time) {
	next := *prev
	observeFiring(&next, v, ev, now)
	var kind TransitionKind
	switch {
	case prev.IsStale():
		next.Stale = nil
		kind = TransitionConfirmed
	case next.Message != prev.Message || next.Severity != prev.Severity || next.Declared != prev.Declared:
		kind = TransitionUpdated
	}
	if kind != "" {
		next.Transitions = pushStep(prev.Transitions, Step{Kind: kind, At: now})
	}
	p.swap(prev, &next)
	if kind != "" {
		s.announce(p, kind, &next, now)
	}
}

// observeFiring copies what the latest firing says into next, which is a copy of the finding it replaces.
func observeFiring(next *Finding, v *Verdict, ev *eval.Evaluation, now time.Time) {
	next.Version = v.Check.Version
	next.inputVersion = v.Subject.Version
	if mark := revisionMark(v.Subject.Revision); mark != next.revision {
		next.revision, next.readAt = mark, seconds(v.Subject.Read)
	}
	next.Severity = v.Check.Severity
	next.Declared = v.Check.Declared
	next.Message = ev.Result.Message
	next.reasons = reasonsOf(ev)
	next.Evidence = ev.Result.Evidence
	next.LastSeen = now
	if referenceChanged(next.Reference, v.Subject.Reference) {
		next.Reference = cloneReference(v.Subject.Reference)
	}
}

func (s *Store) clear(p *partition, v *Verdict, ev *eval.Evaluation, now time.Time) {
	recs := p.bySubject[v.Subject.Key]
	if len(recs) == 0 {
		return
	}
	at, found := findSlot(recs, v.Check.ID, ev.Part)
	if !found {
		return
	}
	prev := recs[at]
	mark := revisionMark(v.Subject.Revision)
	reread := mark != 0 && prev.revision != 0 && mark != prev.revision
	switch {
	case prev.State.Live():
		next := *prev
		next.Reread, next.clearRead = reread, 0
		if reread {
			next.clearRead = seconds(v.Subject.Read)
		}
		s.resolve(p, &next, TransitionCleared, now)
	// A version that comes after the clear and still clears says that the object was read.
	case reread && seconds(v.Subject.Read) > prev.clearRead+rereadStep && len(prev.Transitions) != 0 && prev.Transitions[len(prev.Transitions)-1].Kind == TransitionCleared:
		next := *prev
		next.Reread, next.clearRead = true, seconds(v.Subject.Read)
		p.swap(prev, &next)
		if queued := slices.Index(p.resolved, prev); queued >= 0 {
			p.resolved[queued] = &next
		}
		s.announce(p, TransitionReread, &next, now)
	}
}

// rereadStep is how much later, in seconds, a version that still clears a finding is read for it to be told again.
const rereadStep = 10

// ClearReadAt is when the version of the subject that [Finding.Reread] speaks of was read, to the second, and zero
// without one.
func (f *Finding) ClearReadAt() time.Time { return fromSeconds(f.clearRead) }

// Versioned says that the provider of the subject gives versions, without which nothing is ever read anew.
func (f *Finding) Versioned() bool { return f.revision != 0 }

// ReadAt is when the latest version of the subject that was new to the finding, and that it fired on, was read. It is
// zero where the source of the subject does not say.
func (f *Finding) ReadAt() time.Time { return fromSeconds(f.readAt) }

func fromSeconds(at uint32) time.Time {
	if at == 0 {
		return time.Time{}
	}
	return time.Unix(int64(at), 0)
}

func seconds(at time.Time) uint32 {
	if at.IsZero() {
		return 0
	}
	return uint32(at.Unix()) //nolint:gosec // Holds until 2106.
}

//nolint:gochecknoglobals // The seed of the marks of one process.
var revisionSeed = maphash.MakeSeed()

// revisionMark marks a provider's version, and is zero for none. Two versions with one mark read as one, which proves
// nothing.
func revisionMark(revision string) uint32 {
	if revision == "" {
		return 0
	}
	return uint32(maphash.String(revisionSeed, revision)) | 1 //nolint:gosec // A part of the hash is meant.
}

// resolve resolves a live finding for the reason kind says.
func (s *Store) resolve(p *partition, prev *Finding, kind TransitionKind, now time.Time) {
	// The queue of resolved findings is in the order of their times, which a clock that steps back would break.
	if now.Before(p.lastResolved) {
		now = p.lastResolved
	}
	p.lastResolved = now
	next := *prev
	next.State = StateResolved
	next.Stale = nil
	next.SuppressedBy = ""
	next.Evidence = nil
	next.Resolved = now
	next.Transitions = pushStep(prev.Transitions, Step{Kind: kind, At: now})
	p.swap(prev, &next)
	p.resolved = append(p.resolved, &next)
	s.announce(p, kind, &next, now)
}

func (s *Store) unknown(p *partition, v *Verdict, ev *eval.Evaluation, reason check.Reason, now time.Time) {
	recs := p.bySubject[v.Subject.Key]
	if len(recs) == 0 {
		return
	}
	cause, detail := Cause(reason), ev.Result.Detail
	at, found := findSlot(recs, v.Check.ID, ev.Part)
	if ev.Part != nil {
		if found {
			s.markStale(p, recs[at], cause, detail, now)
		}
		return
	}
	// No part: the check as a whole could not decide, so every finding of it on the subject is unconfirmed. Its findings
	// are together in recs, from the one with no part to the ones with parts.
	for ; at < len(recs) && recs[at].Check == v.Check.ID; at++ {
		s.markStale(p, recs[at], cause, detail, now)
	}
}

// markStale marks a live finding stale, or changes the cause of its mark. The same mark is not told again.
func (s *Store) markStale(p *partition, prev *Finding, cause Cause, detail string, now time.Time) {
	if !prev.State.Live() || (prev.IsStale() && prev.Stale.Cause == cause && prev.Stale.Detail == detail) {
		return
	}
	next := *prev
	since := now
	if prev.IsStale() {
		since = prev.Stale.At
	}
	next.Stale = &Stale{Cause: cause, Detail: detail, At: since}
	next.Transitions = pushStep(prev.Transitions, Step{Kind: TransitionStale, At: now})
	p.swap(prev, &next)
	s.announce(p, TransitionStale, &next, now)
}

// Gone resolves the live findings on a subject that a complete list of its population no longer names. It is told once
// the engine has the whole list: a part of a list must never resolve anything.
func (s *Store) Gone(connection, key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	p := s.parts[connection]
	if p == nil {
		return
	}
	for _, row := range p.rows {
		row.decided(key)
	}
	recs := p.bySubject[key]
	for i := range recs {
		if recs[i].State.Live() {
			s.resolve(p, recs[i], TransitionSubjectGone, now)
		}
	}
	s.sweep(now)
}

// Withdraw resolves the live findings of a check that the engine no longer runs on a connection, and drops its coverage
// and its quarantine. A check turned off, removed or replaced by a new major version is withdrawn: nothing was found to
// be well, so this is not a clear.
func (s *Store) Withdraw(connection, checkID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	p := s.parts[connection]
	if p == nil {
		return
	}
	p.each(func(f *Finding) {
		if f.Check == checkID && f.State.Live() {
			s.resolve(p, f, TransitionWithdrawn, now)
		}
	})
	for key := range p.rows {
		if key.checkID == checkID {
			delete(p.rows, key)
		}
	}
	s.release(p, checkID, now)
	s.sweep(now)
}

// Forget drops everything the store holds for a connection that the engine stops observing. Its live findings are
// withdrawn first, so the sink hears of each, and its quarantines are released.
func (s *Store) Forget(connection string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	p := s.parts[connection]
	if p == nil {
		return
	}
	p.each(func(f *Finding) {
		if f.State.Live() {
			s.resolve(p, f, TransitionWithdrawn, now)
		}
	})
	for _, checkID := range slices.Sorted(maps.Keys(p.quarantined)) {
		s.release(p, checkID, now)
	}
	delete(s.parts, connection)
}

// ForgetType drops what the store holds of one type of a connection, its coverage with it. The live findings are
// withdrawn first, so the sink hears of each.
func (s *Store) ForgetType(connection, typ string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	p := s.parts[connection]
	if p == nil {
		return
	}
	p.each(func(f *Finding) {
		if f.Type == typ && f.State.Live() {
			s.resolve(p, f, TransitionWithdrawn, now)
		}
	})
	p.forget(func(f *Finding) bool { return f.Type == typ })
	for key := range p.rows {
		if key.typ == typ {
			delete(p.rows, key)
		}
	}
	delete(p.relisting, typ)
	s.sweep(now)
}

// ForgetPluginType drops what the store holds of the checks of one plugin on one type of a connection, as ForgetType
// does for every check of it: their live findings are withdrawn first.
func (s *Store) ForgetPluginType(connection, typ, plugin string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	p := s.parts[connection]
	if p == nil {
		return
	}
	of := func(f *Finding) bool { return f.Type == typ && f.Plugin == plugin }
	p.each(func(f *Finding) {
		if of(f) && f.State.Live() {
			s.resolve(p, f, TransitionWithdrawn, now)
		}
	})
	p.forget(of)
	for key := range p.rows {
		if key.typ == typ && strings.HasPrefix(key.checkID, plugin+"/") {
			delete(p.rows, key)
		}
	}
	s.sweep(now)
}

// WithdrawFrom takes back what one check holds of one type of a connection, as [Store.Withdraw] does of every type: its
// live findings are withdrawn and its counts of the type are gone.
func (s *Store) WithdrawFrom(connection, typ, checkID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock.Now()
	p := s.parts[connection]
	if p == nil {
		return
	}
	p.each(func(f *Finding) {
		if f.Type == typ && f.Check == checkID && f.State.Live() {
			s.resolve(p, f, TransitionWithdrawn, now)
		}
	})
	delete(p.rows, rowKey{typ: typ, checkID: checkID})
	s.sweep(now)
}

// forget drops the records of the findings that of picks, which are resolved.
func (p *partition) forget(of func(*Finding) bool) {
	for key, records := range p.bySubject {
		kept := records[:0]
		for _, f := range records {
			if of(f) {
				// A finding that is forgotten is resolved, and leaves the count of the ones kept.
				p.kept--
				continue
			}
			kept = append(kept, f)
		}
		clear(records[len(kept):])
		if len(kept) == 0 {
			delete(p.bySubject, key)
		} else {
			p.bySubject[key] = kept
		}
	}
	// A place in the queue would hold the sentence of a finding that is forgotten.
	p.resolved = slices.DeleteFunc(p.resolved, of)
	p.view = nil
}

// SetSuppressions replaces the suppressions of a connection and marks the findings they cover suppressed, and the ones
// they no longer cover open.
func (s *Store) SetSuppressions(connection string, list []Suppression) {
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.partition(connection)
	p.suppressions = slices.Clone(list)
	slices.SortFunc(p.suppressions, func(a, b Suppression) int { return strings.Compare(a.ID, b.ID) })
	s.rematch(p, now)
	p.applied = now
}

// Expire lifts the suppressions that have ended by the clock, which opens the findings they covered again, and drops
// the resolved findings that were kept past Retention. It returns the next time a suppression ends, if one will. The
// engine arms one timer for that time and calls Expire when it fires and after the suppressions change: nothing runs
// in the store while no suppression is about to end.
func (s *Store) Expire() (time.Time, bool) {
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	var next time.Time
	var ahead bool
	for _, p := range s.parts {
		if p.endedSince(p.applied, now) {
			s.rematch(p, now)
		}
		p.applied = now
		if due, ok := p.nextEnd(now); ok && (!ahead || due.Before(next)) {
			next, ahead = due, true
		}
	}
	s.sweep(now)
	return next, ahead
}

// rematch makes every live finding of the partition agree with its suppressions at now.
func (s *Store) rematch(p *partition, now time.Time) {
	p.each(func(f *Finding) {
		if !f.State.Live() {
			return
		}
		covering := p.covering(f, now)
		switch {
		case covering == nil && f.State == StateSuppressed:
			s.unsuppress(p, f, now)
		case covering != nil && (f.State == StateOpen || f.SuppressedBy != covering.ID):
			s.suppress(p, f, covering.ID, now)
		}
	})
}

func (s *Store) suppressIfCovered(p *partition, f *Finding, now time.Time) {
	if covering := p.covering(f, now); covering != nil {
		s.suppress(p, f, covering.ID, now)
	}
}

func (s *Store) suppress(p *partition, prev *Finding, id string, now time.Time) {
	next := *prev
	next.State = StateSuppressed
	next.SuppressedBy = id
	next.Transitions = pushStep(prev.Transitions, Step{Kind: TransitionSuppressed, At: now})
	p.swap(prev, &next)
	s.announce(p, TransitionSuppressed, &next, now)
}

func (s *Store) unsuppress(p *partition, prev *Finding, now time.Time) {
	next := *prev
	next.State = StateOpen
	next.SuppressedBy = ""
	next.Transitions = pushStep(prev.Transitions, Step{Kind: TransitionUnsuppressed, At: now})
	p.swap(prev, &next)
	s.announce(p, TransitionUnsuppressed, &next, now)
}

// announce tells the sink that f is what the finding became by kind.
func (s *Store) announce(p *partition, kind TransitionKind, f *Finding, now time.Time) {
	if s.listening() {
		s.enqueue(p.connection, Transition{Step: Step{Kind: kind, At: now}, Finding: f})
	}
}

// sweep drops what time has made stale in every partition, and what a store that keeps no resolved finding has resolved.
// The lock is held.
func (s *Store) sweep(now time.Time) {
	for _, p := range s.parts {
		p.purge(now, s.retention)
	}
}

// liveSubjects returns the keys of the subjects of a type that have a live finding, in no order.
func (s *Store) liveSubjects(connection, typ string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p := s.parts[connection]
	if p == nil {
		return nil
	}
	var keys []string
	for key, recs := range p.bySubject {
		if slices.ContainsFunc(recs, func(f *Finding) bool { return f.State.Live() && f.Type == typ }) {
			keys = append(keys, key)
		}
	}
	return keys
}

// Findings answers a query with the findings in the order of a Snapshot. The answer does not change when the store does.
func (s *Store) Findings(query Query) Snapshot {
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep(now)
	var views [][]*Finding
	if query.Connection != "" {
		if p := s.parts[query.Connection]; p != nil {
			views = append(views, p.frozen())
		}
	} else {
		for _, p := range s.parts {
			views = append(views, p.frozen())
		}
	}
	return Snapshot{findings: mergeViews(views, query)}
}

// Parts returns the parts of a subject that a check has a live finding on, ordered by kind and name. They are the parts
// that an evaluation of a check with Each clears when its list no longer has them: the engine gives them to evaluate as
// the parts that fired.
func (s *Store) Parts(connection, key, checkID string) []resourcev2.Part {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.parts[connection]
	if p == nil {
		return nil
	}
	var parts []resourcev2.Part
	recs := p.bySubject[key]
	for at, _ := findSlot(recs, checkID, nil); at < len(recs) && recs[at].Check == checkID; at++ {
		if f := recs[at]; f.Part != nil && f.State.Live() {
			parts = append(parts, *f.Part)
		}
	}
	return parts
}

// Open returns how many live findings a check holds on a connection.
func (s *Store) Open(connection, checkID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.parts[connection]; p != nil {
		return p.live[checkID]
	}
	return 0
}

// Refused returns the plugins that fired on a connection while the store had no room for a finding of theirs, since it was
// last asked, ordered by name, and forgets them. The checks of a plugin that gets here are the engine's to stop: the store
// held as many of its findings as it may, and a half of what they found would say nothing true.
func (s *Store) Refused(connection string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.parts[connection]
	if p == nil || len(p.refused) == 0 {
		return nil
	}
	plugins := slices.Sorted(maps.Keys(p.refused))
	clear(p.refused)
	return plugins
}

// Stats counts what the store holds and what it has yet to tell.
func (s *Store) Stats() Stats {
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweep(now)
	stats := Stats{Open: 0, Suppressed: 0, Resolved: 0, Stale: 0, Queued: s.pending, Delivering: s.active}
	for _, p := range s.parts {
		for _, recs := range p.bySubject {
			for _, f := range recs {
				switch f.State {
				case StateOpen:
					stats.Open++
				case StateSuppressed:
					stats.Suppressed++
				case StateResolved:
					stats.Resolved++
				}
				if f.State.Live() && f.IsStale() {
					stats.Stale++
				}
			}
		}
	}
	return stats
}

// findSlot returns where the finding of a check and a part is among the findings of one subject, which are ordered by check
// and part. When there is none it returns where one would go, and false.
func findSlot(recs []*Finding, checkID string, part *resourcev2.Part) (int, bool) {
	return slices.BinarySearchFunc(recs, checkID, func(f *Finding, id string) int {
		return cmp.Or(strings.Compare(f.Check, id), comparePartOrNone(f.Part, part))
	})
}

// comparePart orders parts by kind and then by name.
func comparePart(a, b resourcev2.Part) int {
	return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.Name, b.Name))
}

// comparePartOrNone orders the parts of findings: the finding on a subject as a whole has no part, and comes before the
// ones that have.
func comparePartOrNone(a, b *resourcev2.Part) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return comparePart(*a, *b)
}

// compareFindings is the order of a Snapshot. It is total: no two findings of a store are equal in it.
func compareFindings(a, b *Finding) int {
	return cmp.Or(
		cmp.Compare(b.Severity.Rank(), a.Severity.Rank()),
		strings.Compare(a.Check, b.Check),
		strings.Compare(a.Key, b.Key),
		comparePartOrNone(a.Part, b.Part),
		strings.Compare(a.Connection, b.Connection),
	)
}

// mergeViews joins views, each in the order of a Snapshot, into one that is, keeping the findings the query keeps.
func mergeViews(views [][]*Finding, query Query) []*Finding {
	total := 0
	for _, view := range views {
		total += len(view)
	}
	merged := make([]*Finding, 0, total)
	heads := make([]int, len(views))
	for {
		best := -1
		for i, view := range views {
			for heads[i] < len(view) && !query.keeps(view[heads[i]]) {
				heads[i]++
			}
			if heads[i] == len(view) {
				continue
			}
			if best < 0 || compareFindings(view[heads[i]], views[best][heads[best]]) < 0 {
				best = i
			}
		}
		if best < 0 {
			return merged
		}
		merged = append(merged, views[best][heads[best]])
		heads[best]++
	}
}

// row returns the coverage row of a type and a check, making it if there is none.
func (p *partition) row(typ, checkID string) *coverageRow {
	key := rowKey{typ: typ, checkID: checkID}
	row := p.rows[key]
	if row == nil {
		row = newCoverageRow(typ, checkID)
		p.rows[key] = row
	}
	return row
}

// insert adds a new live finding among those of its subject, at the place find gave.
func (p *partition) insert(recs []*Finding, at int, f *Finding) {
	p.bySubject[f.Key] = slices.Insert(recs, at, f)
	p.live[f.Check]++
	p.held[f.Plugin]++
	p.view = nil
}

// swap replaces a finding with its next value and keeps the counts of live and resolved findings.
func (p *partition) swap(prev, next *Finding) {
	recs := p.bySubject[prev.Key]
	at, _ := findSlot(recs, prev.Check, prev.Part)
	recs[at] = next
	p.view = nil
	switch {
	case prev.State.Live() && !next.State.Live():
		p.live[prev.Check]--
		p.kept++
		if p.held[prev.Plugin]--; p.held[prev.Plugin] <= 0 {
			delete(p.held, prev.Plugin)
		}
	case !prev.State.Live() && next.State.Live():
		p.live[prev.Check]++
		p.held[prev.Plugin]++
		p.kept--
	}
}

// each visits every finding of the partition in one order: by subject key, then check and part. visit may replace the
// finding it is given, and may not add or drop one.
func (p *partition) each(visit func(f *Finding)) {
	for _, key := range slices.Sorted(maps.Keys(p.bySubject)) {
		recs := p.bySubject[key]
		for i := range recs {
			visit(recs[i])
		}
	}
}

// covering returns the suppression that covers f at now: the one with the least id.
func (p *partition) covering(f *Finding, now time.Time) *Suppression {
	for i := range p.suppressions {
		if sup := &p.suppressions[i]; sup.active(now) && sup.covers(f) {
			return sup
		}
	}
	return nil
}

// endedSince reports whether a suppression ended after since and by now.
func (p *partition) endedSince(since, now time.Time) bool {
	for i := range p.suppressions {
		if end := p.suppressions[i].Expires; !end.IsZero() && end.After(since) && !end.After(now) {
			return true
		}
	}
	return false
}

// nextEnd returns the first time after now that a suppression ends.
func (p *partition) nextEnd(now time.Time) (time.Time, bool) {
	var next time.Time
	var found bool
	for i := range p.suppressions {
		if end := p.suppressions[i].Expires; end.After(now) && (!found || end.Before(next)) {
			next, found = end, true
		}
	}
	return next, found
}

// purge drops the resolved findings that are past retention or past MaxResolved, the one resolved longest ago first. It
// reads no finding that it does not drop or pass over, but for the first that stays.
func (p *partition) purge(now time.Time, retention time.Duration) {
	for len(p.resolved) > 0 {
		f := p.resolved[0]
		// The head is looked up only when it is due: every verdict passes here.
		if p.kept <= MaxResolved && now.Before(f.Resolved.Add(retention)) {
			break
		}
		if at, held := p.holds(f); held {
			p.drop(f.Key, at)
		}
		p.resolved[0] = nil
		p.resolved = p.resolved[1:]
	}
	// Findings that reopened leave their place behind the first that stays. They are taken out once they are as many as
	// the findings the store keeps, so that the work for each is constant.
	if len(p.resolved) > 2*MaxResolved {
		p.resolved = slices.DeleteFunc(p.resolved, func(f *Finding) bool {
			_, held := p.holds(f)
			return !held
		})
	}
}

// holds reports whether f is still the finding of its subject, check and part, and where.
func (p *partition) holds(f *Finding) (int, bool) {
	recs := p.bySubject[f.Key]
	at, found := findSlot(recs, f.Check, f.Part)
	return at, found && recs[at] == f
}

// drop forgets one resolved finding.
func (p *partition) drop(key string, at int) {
	recs := slices.Delete(p.bySubject[key], at, at+1)
	if len(recs) == 0 {
		delete(p.bySubject, key)
	} else {
		p.bySubject[key] = recs
	}
	p.kept--
	p.view = nil
}

// frozen returns the findings of the partition in the order of a Snapshot. The slice is made again only after the
// partition changed, and a slice that was given out is never changed.
func (p *partition) frozen() []*Finding {
	if p.view != nil {
		return p.view
	}
	total := 0
	for _, recs := range p.bySubject {
		total += len(recs)
	}
	view := make([]*Finding, 0, total)
	for _, recs := range p.bySubject {
		view = append(view, recs...)
	}
	slices.SortFunc(view, compareFindings)
	p.view = view
	return view
}

// subjectIdentity returns the key and the reference a new finding on the subject keeps. The key is the one that the
// findings of the subject already hold, so that they share its bytes: a durable key is about 321 bytes for a pod, and
// the store holds it once for each subject with a finding, not once for each finding.
func subjectIdentity(recs []*Finding, subject *Subject) (string, resourcev2.ResourceReference) {
	if len(recs) == 0 {
		return strings.Clone(subject.Key), cloneReference(subject.Reference)
	}
	sibling := recs[0]
	if referenceChanged(sibling.Reference, subject.Reference) {
		return sibling.Key, cloneReference(subject.Reference)
	}
	return sibling.Key, sibling.Reference
}

// referenceChanged reports whether the observation of a subject differs in what a read or a fix needs: the authority it
// is reached through, and its incarnation. The identity of the object is in its key.
func referenceChanged(held, observed resourcev2.ResourceReference) bool {
	if held.Address.Authority != observed.Address.Authority {
		return true
	}
	if held.Incarnation == nil || observed.Incarnation == nil {
		return held.Incarnation != observed.Incarnation
	}
	return *held.Incarnation != *observed.Incarnation
}

// cloneReference returns a reference that shares no memory with the caller's.
func cloneReference(reference resourcev2.ResourceReference) resourcev2.ResourceReference {
	reference.Address.Scope = slices.Clone(reference.Address.Scope)
	if reference.Incarnation != nil {
		incarnation := strings.Clone(*reference.Incarnation)
		reference.Incarnation = &incarnation
	}
	return reference
}

func clonePart(part *resourcev2.Part) *resourcev2.Part {
	if part == nil {
		return nil
	}
	owned := resourcev2.Part{Kind: strings.Clone(part.Kind), Name: strings.Clone(part.Name)}
	return &owned
}

// pushStep returns the transitions with step added at the end and the oldest dropped if there are more than MaxTransitions.
// It always makes a new slice: the old one may be held by a Snapshot or a Transition.
func pushStep(steps []Step, step Step) []Step {
	kept := steps
	if len(kept) >= MaxTransitions {
		kept = kept[len(kept)-MaxTransitions+1:]
	}
	next := make([]Step, len(kept), len(kept)+1)
	copy(next, kept)
	return append(next, step)
}
