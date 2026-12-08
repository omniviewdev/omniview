package graphhistory

import "errors"

// The errors an implementation returns. Callers compare them with [errors.Is]. The host never shows the text of an
// error to a person: it classifies the error, so an implementation may put what it likes in the text, and the host
// logs the class and never the text, because a file error names a path. The one thing of an error that may reach a
// person is the [Diagnostic] of a statement, which the implementation supplies through [RefuseStatement].
var (
	// ErrUnavailable means the call cannot be served now: the history is off, not built into this host, or its file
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

// Diagnostic says what is wrong with a statement, so that an editor can show it beside the text the person wrote. It
// is the one text of an implementation that reaches a window, and what makes that safe is a rule the implementation
// keeps, not a check the host can make:
//
// A diagnostic describes the statement the caller itself wrote, and nothing else. Its message names the fault in the
// statement, in one sentence, from what the statement says: it holds no data of the history (no name, label or value
// that was read), no file path and no name of the implementation's own, such as a table, a function or a version of its
// layout. A fault that cannot be said that way is not given a diagnostic.
//
// The host holds what it can check to the shape: it keeps the message only when its own filter for text shown to a
// person admits it (which refuses a credential and a path into a home directory), cut to MaxDiagnosticRunes, and the
// position only when it lies in the statement. A diagnostic that fails either is treated as none, and the call is the
// fixed words for an invalid request, as for any error that carries no diagnostic.
type Diagnostic struct {
	// Message is one sentence that says what is wrong, at most MaxDiagnosticRunes characters.
	Message string `json:"message"`
	// Line and Column say where, counted from one: the line of the statement text, and the character of that line,
	// as Unicode code points. Zero means not known. A column needs a line.
	Line   int `json:"line"`
	Column int `json:"column"`
}

// StatementError is the error behind [ErrInvalid] that carries a [Diagnostic]. An implementation returns one, from
// [RefuseStatement], for a statement it refuses and can say why. Every other error of a statement is told by its class
// alone, and its text never reaches a window.
type StatementError struct {
	Diagnostic Diagnostic
}

// Error returns the fixed words of an invalid request: the diagnostic is read with [DiagnosticOf], and the text of an
// error is never logged or shown.
func (e *StatementError) Error() string { return ErrInvalid.Error() }

// Is reports whether target is ErrInvalid.
func (e *StatementError) Is(target error) bool { return target == ErrInvalid }

// RefuseStatement returns the error that says a statement is not valid, and why, in the words of diagnostic.
func RefuseStatement(diagnostic Diagnostic) error { return &StatementError{Diagnostic: diagnostic} }

// DiagnosticOf returns the diagnostic an error carries, and false for an error that carries none.
func DiagnosticOf(err error) (Diagnostic, bool) {
	var refused *StatementError
	if errors.As(err, &refused) {
		return refused.Diagnostic, true
	}
	return Diagnostic{Message: "", Line: 0, Column: 0}, false
}
