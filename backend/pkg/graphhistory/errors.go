package graphhistory

import "errors"

// The errors an implementation returns. Callers compare them with [errors.Is]. The host never shows the text of an
// error to a person: it classifies the error, so an implementation may put what it likes in the text, and the host
// logs the class and never the text, because a file error names a path.
var (
	// ErrUnavailable means the call cannot be served now: the history is not built into this host, or its file
	// cannot be used. An error that matches it is an *UnavailableError, which says why.
	ErrUnavailable = errors.New("graph history: unavailable")
	// ErrInvalid means the request is malformed or breaks a bound of this package: an empty allow list, a text that
	// is not valid, an instant that is not canonical, a count over its maximum. Nothing was read or changed.
	ErrInvalid = errors.New("graph history: invalid request")
	// ErrNotFound means the resource, or the population, is not in the recorded history, or the caller may not read
	// it. The two are never told apart, so that the history of a resource a caller may not read reads as a resource that was
	// never recorded.
	ErrNotFound = errors.New("graph history: not found")
	// ErrLimit means the answer or the work would pass a bound that the implementation holds for itself, over those
	// of this package, such as the time it may spend. The host shows it as a resource limit.
	ErrLimit = errors.New("graph history: over a limit")
	// ErrClosed means the backend was closed. After Close every call fails with it.
	ErrClosed = errors.New("graph history: closed")
	// ErrRelist is returned by a Sink call about a population that must be listed again: the sink dropped, or never
	// took, what it was given before, so that a change that follows cannot be told from one that does not. It is a state, not
	// a failure: the call took nothing, and the caller lists the population again and sends the listing as a
	// snapshot. Until it does, every call about the population returns ErrRelist again, except a reset.
	ErrRelist = errors.New("graph history: list the population again")
	// ErrStopped is returned by a Sink call while recording is stopped for want of disk space. It is a state, not a
	// failure: the call took nothing, the caller tells the person and calls Resume when there is room.
	ErrStopped = errors.New("graph history: recording is stopped")
)

// UnavailableError is the error behind ErrUnavailable.
type UnavailableError struct {
	// Reason says why the history cannot be served.
	Reason Reason
}

// Error returns the reason, in words that carry no path and no person's data.
func (e *UnavailableError) Error() string {
	return "graph history: unavailable: " + string(e.Reason)
}

// Is reports whether target is ErrUnavailable.
func (e *UnavailableError) Is(target error) bool { return target == ErrUnavailable }

// Unavailable returns the error that says history cannot be served for reason.
func Unavailable(reason Reason) error { return &UnavailableError{Reason: reason} }

// ReasonOf returns the reason an error says history is unavailable for, and false for an error that does not say so.
func ReasonOf(err error) (Reason, bool) {
	var unavailable *UnavailableError
	if errors.As(err, &unavailable) {
		return unavailable.Reason, true
	}
	return "", false
}
