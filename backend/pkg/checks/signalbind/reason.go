package signalbind

import (
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Reason is why the checks of a connection cannot use what a binding of theirs reads.
type Reason string

const (
	// ReasonWaiting says that nothing has been read yet.
	ReasonWaiting Reason = "waiting"
	// ReasonUnsupported says that no source serves the signal.
	ReasonUnsupported Reason = "unsupported"
	// ReasonDenied says that the source refuses the read.
	ReasonDenied Reason = "denied"
	// ReasonUnavailable says that the source could not be read.
	ReasonUnavailable Reason = "unavailable"
	// ReasonOverLimit says that the objects are more than a round reads.
	ReasonOverLimit Reason = "over-limit"
	// ReasonNoProvider says that the plugin of the connection serves no signals.
	ReasonNoProvider Reason = "no-provider"
	// ReasonIncomplete says that a list of events may lack some.
	ReasonIncomplete Reason = "incomplete"
	// ReasonNotConnected says that a source a person saved for the connection is not connected.
	ReasonNotConnected Reason = "not-connected"
)

// Source says what keeps the checks of a connection from a source of signals.
type Source struct {
	// Check and Binding are the binding of the check that reads nothing, and are empty for a source that is not
	// connected, which any of them might have read.
	Check, Binding string
	Kind           check.Kind
	Reason         Reason
	// Subjects is how many objects the reason keeps a value from.
	Subjects int
	// Since is when the reason was first found.
	Since time.Time
	// Source is the connection that is not connected, for ReasonNotConnected.
	Source access.Key
}

// refusal is what a whole call that failed says to the subjects it asked about and to the sources.
func refusal(err error) (check.Reason, Reason) {
	class := hubsignals.ClassOf(err)
	switch class {
	case hubsignals.ClassDenied:
		return check.ReasonForbidden, ReasonDenied
	case hubsignals.ClassUnsupported, hubsignals.ClassNotFound:
		return checkReason(class.Reason()), ReasonUnsupported
	case hubsignals.ClassInvalid, hubsignals.ClassUnavailable, hubsignals.ClassDeadline, hubsignals.ClassTooLarge,
		hubsignals.ClassFailed:
	}
	return checkReason(class.Reason()), ReasonUnavailable
}

// claimed is what a catalog says of a signal whose claim is not ok.
func claimed(status signals.Status) (check.Reason, Reason) {
	switch status {
	case signals.StatusDenied:
		return check.ReasonForbidden, ReasonDenied
	case signals.StatusUnsupported:
		return check.ReasonMissing, ReasonUnsupported
	case signals.StatusOK, signals.StatusMissing, signals.StatusInvalidContext, signals.StatusInvalidMapping,
		signals.StatusAmbiguous, signals.StatusFailed:
	}
	return statusReason(status), ReasonUnavailable
}

// statusSource is why a status of a row or a frame says that the source could not be read, and empty for one that says
// something of the subject.
func statusSource(status signals.Status) Reason {
	switch status {
	case signals.StatusDenied:
		return ReasonDenied
	case signals.StatusFailed:
		return ReasonUnavailable
	case signals.StatusUnsupported:
		return ReasonUnsupported
	case signals.StatusOK, signals.StatusMissing, signals.StatusInvalidContext, signals.StatusInvalidMapping,
		signals.StatusAmbiguous:
	}
	return ""
}

// statusReason is the reason of a row or a frame whose status is not ok.
func statusReason(status signals.Status) check.Reason {
	reason, ok := hubsignals.ReasonOf(status)
	if !ok {
		return check.ReasonUnavailable
	}
	return checkReason(reason)
}

// checkReason is the check's word for the hub's, which is the same word. Over budget counts towards the quarantine of a
// check, and no size of an answer is the check's doing, so it is unavailable.
func checkReason(reason hubsignals.Reason) check.Reason {
	if check.Reason(reason) == check.ReasonOverBudget {
		return check.ReasonUnavailable
	}
	return check.Reason(reason)
}
