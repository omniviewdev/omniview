package viewdata

import (
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Phase says where a binding is in answering its reader. The words are the plan's, and not-found is added for a binding whose subject is gone, or never was.
type Phase string

// The phases. They are declared together, in one block of one file, because the binding generator orders the members of an enum by where they are declared.
const (
	// PhaseIdle means no upstream runs for the binding: it is not opened yet, or it was closed.
	PhaseIdle Phase = "idle"
	// PhaseLoading means the first answer is on its way, or a new one is replacing the old.
	PhaseLoading Phase = "loading"
	// PhaseReady means the owner has answered. A ready binding with no rows is an empty result.
	PhaseReady Phase = "ready"
	// PhaseFailed means the owner could not answer, and asking again may help. It is an error, and it never looks like an empty result.
	PhaseFailed Phase = "failed"
	// PhaseDenied means the caller may not read what the binding names.
	PhaseDenied Phase = "denied"
	// PhaseUnavailable means the owner cannot be reached now and may be later.
	PhaseUnavailable Phase = "unavailable"
	// PhaseNotFound means the object or the graph subject that the binding names is gone, or never was.
	PhaseNotFound Phase = "not-found"
	// PhaseReplaced means the address exists, but it belongs to a different incarnation than the one the binding names.
	PhaseReplaced Phase = "replaced"
)

// Freshness says how the rows a reader holds stand to their owner: kept current, the last that the owner confirmed, or not kept while the panel is hidden.
type Freshness string

// The freshness words. They are declared together, in one block of one file.
const (
	// FreshnessLive means the owner keeps the data current and tells the reader of every change.
	FreshnessLive Freshness = "live"
	// FreshnessStale means the data is the last that the owner confirmed, which AsOf dates, and the owner is not keeping it current now.
	FreshnessStale Freshness = "stale"
	// FreshnessPaused means the reader's panel has been hidden past the hidden pause, and the reader is told no changes until it is shown. The host closes the view of a panel that stays hidden
	// ([HiddenPause]), so no arm tells it of a reader that is open: the word is the plan's, and is kept for a reader that holds its view while its panel is hidden.
	FreshnessPaused Freshness = "paused"
)

// Coverage says whether the data is all of what the binding names. Unknown is never a healthy answer: the data may be incomplete, and nothing says so.
type Coverage string

// The coverage words. They are declared together, in one block of one file.
const (
	// CoverageComplete means the owner says that it has read all of what the binding names.
	CoverageComplete Coverage = "complete"
	// CoveragePartial means the owner says that some of it is missing.
	CoveragePartial Coverage = "partial"
	// CoverageUnknown means the owner does not say, or has not answered yet.
	CoverageUnknown Coverage = "unknown"
)

// Truncation says which bound cut the data short: no bound did when it is empty.
type Truncation string

// The truncation causes. They are declared together, in one block of one file.
const (
	// TruncationNone means no bound cut the data.
	TruncationNone Truncation = ""
	// TruncationLimit means a cap on the size of the answer withheld some of it.
	TruncationLimit Truncation = "limit"
	// TruncationBudget means a budget of work or of bytes ended the read before it was done.
	TruncationBudget Truncation = "budget"
	// TruncationReach means the caller's reach withheld some of it.
	TruncationReach Truncation = "reach"
	// TruncationTime means the owner's records begin later than the time that was asked for.
	TruncationTime Truncation = "time"
)

// StateBytes is what the DataState of an event is taken to weigh on the wire: the delivery's budget charges it with the event, whatever the text of its key and error.
const StateBytes = 512

// DataOwner says which owner of the data answers a binding: the source sessions, the graph hub, the action hub or the catalog. It is not the owner of a window's
// views. Each arm names the owner that it routes to, and adds its own word here with its mapping table.
type DataOwner string

// The owners of data. They are declared together, in one block of one file.
const (
	// OwnerSessions is the source sessions of the resource service.
	OwnerSessions DataOwner = "sessions"
	// OwnerCatalog is the resource catalog of the host: what each plugin says of the schemas of its types. It answers the bindings of the source schema.
	OwnerCatalog DataOwner = "catalog"
	// OwnerActions is the action hub: it answers a read binding by running a read action.
	OwnerActions DataOwner = "actions"
	// OwnerGraph is the graph hub.
	OwnerGraph DataOwner = "graph"
	// OwnerProblems is the list of problems.
	OwnerProblems DataOwner = "problems"
	// OwnerOrganization is what the host keeps of the connections as a person organized them.
	OwnerOrganization DataOwner = "organization"
)

// DataState is what one binding reports to the reader that holds it. Every arm maps its owner's own words onto it with one table, and each table has a test: a page
// reads this value and never the owner's words.
type DataState struct {
	// Phase says where the binding is in answering.
	Phase Phase `json:"phase"`
	// Freshness says how the data stands to its owner.
	Freshness Freshness `json:"freshness"`
	// Coverage says whether the data is all of what the binding names.
	Coverage Coverage `json:"coverage"`
	// Truncated says which bound cut the data short. It is left out when none did.
	Truncated Truncation `json:"truncated,omitempty"`
	// AsOf is when the owner last confirmed the data. It is left out when the owner never has.
	AsOf time.Time `json:"asOf,omitzero"`
	// HeldCoverage says, of the answer that AsOf dates, how much of it there was when the owner confirmed it, where Coverage no longer says it: in a state that
	// holds the answer over while it is read again or its owner is away. It is complete or partial, and left out where that was not known.
	HeldCoverage Coverage `json:"heldCoverage,omitempty"`
	// Source says which owner answers the binding, and under which key.
	Source StateSource `json:"source"`
	// Error is the code and the sentence of a failure. It is left out unless the phase is a failure.
	Error *StateError `json:"error,omitempty"`
}

// StateSource is the owner that answers a binding and the key of its upstream, for the provenance line and the debugger. The key names the audience of the reader and
// a digest, and nothing of the binding's own fields.
type StateSource struct {
	Owner DataOwner `json:"owner"`
	Key   string    `json:"key"`
}

// StateError is the failure of a binding, in the host's own words. The code is one of the host's reviewed error codes and the sentence is the host's: text that a
// plugin wrote never reaches a page through it.
type StateError struct {
	Code string `json:"code"`
	// Class says what the failure asks of the reader: whether asking again helps, and whether there is anything for the person to change.
	Class   apperror.Class `json:"class"`
	Message string         `json:"message"`
	// Reason identifies a known cause of a graph read failure without exposing the request or provider diagnostics.
	Reason string `json:"reason,omitempty"`
}

// NewStateError is the failure of a code, with the class of the code.
func NewStateError(code, message string) *StateError {
	return &StateError{Code: code, Class: apperror.ClassOf(code), Message: message, Reason: ""}
}

// SessionState is a word that a source session says of its own state.
type SessionState string

// The states of a source session. They are declared together, in one block of one file.
const (
	// SessionOpening means the session is being opened.
	SessionOpening SessionState = "opening"
	// SessionSnapshotting means the snapshot of the session is being read.
	SessionSnapshotting SessionState = "snapshotting"
	// SessionFollowing means the snapshot is read and the session follows its source.
	SessionFollowing SessionState = "following"
	// SessionFinished means the snapshot is read and the session follows nothing.
	SessionFinished SessionState = "finished"
	// SessionResetRequired means the session lost its continuity and is being opened again.
	SessionResetRequired SessionState = "resetRequired"
	// SessionFailed means the session failed, with the error that its status carries.
	SessionFailed SessionState = "failed"
	// SessionClosed means the session is closed.
	SessionClosed SessionState = "closed"
)

const codeInternal = "INTERNAL"

// StateOfSession maps what a source session says of itself onto a [DataState], for the reader of the binding whose upstream key is key. What a session says is a
// [HostSourceStatus], the one status type: the status that a view tells its window is the session's status with the mark that its rows are not kept current now
// (Degraded: the window is over its budget of bytes, or the server does not answer), and that is the status to map for a reader. The table reads the state word, the coverage that the snapshot's end reported, the error of a failed session
// and that mark. It does not read the count, which says how many and not how things stand, nor the mode, nor the continuity, which says how a source follows its
// snapshot: the table already says that a session is followed or is not. A state word is read as the session writes it, and a word that is not a [SessionState] is not
// trusted. asOf is when the session last confirmed the data, and the zero time when it has not.
//
// The table, by the session's state word:
//
//	opening        loading      stale  coverage unknown
//	snapshotting   loading      stale  coverage unknown
//	following      ready        live   coverage that the source last reported; stale while Degraded
//	finished       ready        stale  coverage of the snapshot
//	resetRequired  loading      stale  coverage unknown
//	failed         denied, unavailable or failed, by the error's code; stale; coverage unknown; the error
//	closed         idle         stale  coverage unknown
//	any other      failed       stale  coverage unknown; INTERNAL
//
// Only a session that has read its snapshot, and follows or is finished, says anything of coverage: the enumeration it reported is complete when it was exhausted,
// partial when it was partial, and unknown when it was unknown or was never reported. A session says no truncation: a partial enumeration is a partial coverage, and
// the byte budget holds events back and cuts none. A session that is followed is live; every other state holds the last that the session confirmed, or nothing.
//
// A state that holds an answer over (it has an asOf, says unknown coverage and is neither ready nor denied) says in HeldCoverage what that coverage was when it was
// last confirmed: complete or partial by the enumeration that the session held, and nothing where the source never said.
//
// The rows say what the four flags that the runtime derives from the same words say today: syncing is loading, synced is ready, live is ready and live, and a source
// error is a failure, a denial or an unavailable source. The additions are Degraded, which is told as stale, and Unanswered: unavailable and stale, as of then or of the
// snapshot, whichever is later.
func StateOfSession(key Key, status HostSourceStatus, asOf time.Time) DataState {
	var s DataState
	s.Coverage, s.Truncated, s.AsOf = CoverageUnknown, TruncationNone, asOf
	s.Source = StateSource{Owner: OwnerSessions, Key: key.String()}
	s.Freshness = FreshnessStale
	switch SessionState(status.State) {
	case SessionOpening, SessionSnapshotting, SessionResetRequired:
		s.Phase = PhaseLoading
	case SessionFollowing:
		s.Phase, s.Coverage = PhaseReady, coverageOf(status.Coverage)
		if !status.Degraded {
			s.Freshness = FreshnessLive
		}
	case SessionFinished:
		s.Phase, s.Coverage = PhaseReady, coverageOf(status.Coverage)
	case SessionFailed:
		s.Phase, s.Error = failureOf(status.Error)
	case SessionClosed:
		s.Phase = PhaseIdle
	default:
		s.Phase = PhaseFailed
		s.Error = NewStateError(codeInternal, "The owner of this data reported a state that the host does not know.")
	}
	// A server that stopped answering: the rows are the last known, and the reader is told so, and since when, beside them.
	if !status.Unanswered.IsZero() && (s.Phase == PhaseReady || s.Phase == PhaseLoading || s.Phase == PhaseFailed) {
		s.Phase, s.Error = failureOfCode("UNAVAILABLE")
		s.Freshness = FreshnessStale
		if status.Unanswered.After(s.AsOf) {
			s.AsOf = status.Unanswered.UTC()
		}
	}
	if s.Coverage == CoverageUnknown && s.Phase != PhaseReady && s.Phase != PhaseDenied && !s.AsOf.IsZero() {
		if held := coverageOfEnumeration(status.HeldEnumeration); held != CoverageUnknown {
			s.HeldCoverage = held
		}
	}
	return s
}

// coverageOf maps the enumeration that a snapshot reported. Anything but a word that says exhausted or partial, and a coverage that was never reported, is unknown.
func coverageOf(coverage *resourcev2.SourceCoverage) Coverage {
	if coverage == nil {
		return CoverageUnknown
	}
	return coverageOfEnumeration(coverage.Enumeration)
}

func coverageOfEnumeration(enumeration string) Coverage {
	switch enumeration {
	case resourcev2.EnumerationExhausted:
		return CoverageComplete
	case resourcev2.EnumerationPartial:
		return CoveragePartial
	default:
		return CoverageUnknown
	}
}

// failureOf maps the error of a failed session onto the phase it is a failure of, and the host's own words for it. The code of an error that is not one of the host's
// reviewed codes is INTERNAL; what the error says is never read.
func failureOf(err *resourcev2.ResourceOperationError) (Phase, *StateError) {
	code := codeInternal
	if err != nil {
		code = resourcev2.ErrorCode(err)
	}
	return failureOfCode(code)
}

// failureOfCode is failureOf for the code of a failure that an owner reports in its own words: the same classes, and the same sentences of the host.
func failureOfCode(code string) (Phase, *StateError) {
	switch apperror.ClassOf(code) {
	case apperror.ClassDenied:
		return PhaseDenied, NewStateError(code, "Access to this data was refused.")
	case apperror.ClassOffline:
		return PhaseUnavailable, NewStateError(code, "This data cannot be reached right now.")
	case apperror.ClassRetrying, apperror.ClassBusy, apperror.ClassInvalid, apperror.ClassInternal:
	}
	return PhaseFailed, NewStateError(code, "This data could not be read.")
}
