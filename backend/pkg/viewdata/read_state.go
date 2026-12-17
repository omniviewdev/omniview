package viewdata

import (
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// RunState is what the runs of a read binding's action say of the answer that a reader holds. It is the word of the owner of a read binding, the action hub, and [StateOfRun] maps it
// onto the [DataState] of a reader.
type RunState string

// The states of the runs of an action. They are declared together, in one block of one file.
const (
	// RunLoading means no run has ended yet: the first answer is on its way.
	RunLoading RunState = "loading"
	// RunAnswered means the last run ended with an answer, which the binding holds.
	RunAnswered RunState = "answered"
	// RunFailed means the last run ended with an error. NOT_FOUND clears the answer; other failures retain the last successful answer.
	RunFailed RunState = "failed"
	// RunClosed means the binding's upstream is closed.
	RunClosed RunState = "closed"
)

// unknownRunStateSentence is what a reader is told when the runs report a state that the host does not know: the same words as every arm tells for the state of its owner.
const unknownRunStateSentence = "The owner of this data reported a state that the host does not know."

// RunStatus is what the runs of an action say of a binding, for [StateOfRun].
type RunStatus struct {
	// State says where the runs are.
	State RunState
	// Following says that the action's follow declaration holds: what it follows is watched, and a change of it makes a run owed. An action that follows nothing, and one whose follow
	// ended, hold the answer of the last run and nothing keeps it current.
	Following bool
	// Code is the host's error code of the last run's failure. It is read only for a failed state, and a code that is not one of the host's reviewed codes is INTERNAL.
	Code string
}

// StateOfRun maps what the runs of a read binding's action say onto a [DataState], for the reader of the binding whose upstream key is key. asOf is when a run last ended with an answer,
// and the zero time when none has.
//
// The table, by the state of the runs:
//
//	loading    loading      stale  coverage unknown
//	answered   ready        live when the action's follow holds, else stale  coverage complete
//	failed     NOT_FOUND: not-found; unavailable or failed by the error's code; stale; coverage unknown; the error
//	closed     idle         stale  coverage unknown
//	any other  failed       stale  coverage unknown; INTERNAL
//
// A run that answers has read all of what the action reads: the arm gives no answer that it cut short, and a longer answer than it holds fails the run. The action says that the object it is
// about is gone with NOT_FOUND, which is a phase and not a failure, as it is for an object binding. The words of the failure are the host's own: what the plugin wrote of it is
// never read, and the code is the only part of it that is.
func StateOfRun(key Key, run RunStatus, asOf time.Time) DataState {
	var s DataState
	s.Coverage, s.Truncated, s.AsOf = CoverageUnknown, TruncationNone, asOf
	s.Source = StateSource{Owner: OwnerActions, Key: key.String()}
	s.Freshness = FreshnessStale
	switch run.State {
	case RunLoading:
		s.Phase = PhaseLoading
	case RunAnswered:
		s.Phase, s.Coverage = PhaseReady, CoverageComplete
		if run.Following {
			s.Freshness = FreshnessLive
		}
	case RunFailed:
		if run.Code == codeNotFound {
			s.Phase = PhaseNotFound
			break
		}
		s.Phase, s.Error = failureOf(&resourcev2.ResourceOperationError{Code: run.Code, Message: "", Err: nil, Title: "", Suggestions: nil})
		if s.Phase == PhaseDenied {
			// A refused action does not revoke the reader's membership. Only
			// admission can send the terminal access codes used by the store.
			s.Phase = PhaseFailed
			s.Error = &StateError{Code: "PROVIDER_ERROR", Message: "The read action was refused.", Reason: ""}
		}
	case RunClosed:
		s.Phase = PhaseIdle
	default:
		s.Phase = PhaseFailed
		s.Error = &StateError{Code: codeInternal, Message: unknownRunStateSentence, Reason: ""}
	}
	return s
}

// sameState says whether a reader that was told the first state is told the second a change of it. The time a run last answered changes with every run, and a binding that is live is
// followed: a run that confirms the same answer tells such a reader nothing. One that is not live is dated by that time, and a reader that asked for a run is told it moved.
func sameState(told, now DataState) bool {
	if told.Phase != now.Phase || told.Freshness != now.Freshness || told.Coverage != now.Coverage || told.Truncated != now.Truncated || told.Source != now.Source {
		return false
	}
	if (told.Error == nil) != (now.Error == nil) || told.Error != nil && *told.Error != *now.Error {
		return false
	}
	return now.Freshness == FreshnessLive || told.AsOf.Equal(now.AsOf)
}
