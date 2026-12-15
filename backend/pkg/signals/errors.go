package signals

import (
	"context"
	"errors"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Class is what an error of the hub is, in a small set of words. One table, [Table], holds beside each class the frame status that a caller sees for a pair that the error
// concerns and the reason that a check gives for a value that it could not read, so that the three never disagree.
type Class string

const (
	// ClassUnsupported is a read that no provider of the connection answers for the signal or the subject.
	ClassUnsupported Class = "unsupported"
	// ClassDenied is a read that the caller's rules refuse. It is also the class of a connection that the caller may not read, whether or not the connection exists.
	ClassDenied Class = "denied"
	// ClassNotFound is a signal, a subject or a connection that the hub has no record of, for a caller that may read the connection.
	ClassNotFound Class = "not found"
	// ClassInvalid is a request that breaks a rule of its shape.
	ClassInvalid Class = "invalid"
	// ClassUnavailable is a provider, or the hub itself, that cannot answer now.
	ClassUnavailable Class = "unavailable"
	// ClassDeadline is a read that did not finish in the time it was given.
	ClassDeadline Class = "deadline"
	// ClassTooLarge is a read that passes a limit of the hub. It has the meaning of RESOURCE_LIMIT.
	ClassTooLarge Class = "too large"
	// ClassFailed is any other failure.
	ClassFailed Class = "failed"
)

// Reason is why a check could not read a value, in the words of the SDK's check results ("missing", "forbidden", "over-budget", "unavailable" and "invalid"). The hub imports
// no check package, so a test holds each word to the constant of the SDK.
type Reason string

// The reasons of a check, with the words of the SDK's check package.
const (
	ReasonMissing     Reason = "missing"
	ReasonForbidden   Reason = "forbidden"
	ReasonOverBudget  Reason = "over-budget"
	ReasonUnavailable Reason = "unavailable"
	ReasonInvalid     Reason = "invalid"
)

// Row is one line of the error table: a class, the status of a frame row that says it, and the reason of a check.
type Row struct {
	Class  Class
	Status signals.Status
	Reason Reason
}

// Table is the one table of errors: it lists every class of the hub with its status and its reason. The tests hold each class to its row, so that a status or a reason that
// is added to the SDK or to a check is met here.
func Table() []Row {
	return []Row{
		{ClassUnsupported, signals.StatusUnsupported, ReasonMissing},
		{ClassDenied, signals.StatusDenied, ReasonForbidden},
		{ClassNotFound, signals.StatusMissing, ReasonMissing},
		{ClassInvalid, signals.StatusInvalidContext, ReasonInvalid},
		{ClassUnavailable, signals.StatusFailed, ReasonUnavailable},
		{ClassDeadline, signals.StatusFailed, ReasonUnavailable},
		{ClassTooLarge, signals.StatusFailed, ReasonOverBudget},
		{ClassFailed, signals.StatusFailed, ReasonUnavailable},
	}
}

// ReasonOf says the reason of a check for a frame row of a status, and false for the status ok, which a check reads as a value. It covers the statuses that a provider answers
// with and the hub never makes itself (invalid mapping and ambiguous), which no class of [Table] has. A class that is too large is the one whose reason is not the status's: it
// is over budget, where a failed row is unavailable.
func ReasonOf(status signals.Status) (Reason, bool) {
	switch status {
	case signals.StatusOK:
		return "", false
	case signals.StatusMissing, signals.StatusUnsupported:
		return ReasonMissing, true
	case signals.StatusDenied:
		return ReasonForbidden, true
	case signals.StatusInvalidContext, signals.StatusInvalidMapping, signals.StatusAmbiguous:
		return ReasonInvalid, true
	case signals.StatusFailed:
		return ReasonUnavailable, true
	}
	return "", false
}

// Status is the status of a frame row that says an error of the class. A class that the table does not hold is failed.
func (c Class) Status() signals.Status {
	for _, row := range Table() {
		if row.Class == c {
			return row.Status
		}
	}
	return signals.StatusFailed
}

// Reason is the reason of a check for a value that an error of the class kept it from reading. A class that the table does not hold is unavailable.
func (c Class) Reason() Reason {
	for _, row := range Table() {
		if row.Class == c {
			return row.Reason
		}
	}
	return ReasonUnavailable
}

// Error is an error of the hub: a class and a sentence of the host's own words. The sentence never holds text that a provider sent, so an error may go to a window, a log
// and an agent as it is.
type Error struct {
	Class   Class
	Message string
	cause   error
}

// Unwrap exposes the host's refusal for errors.Is without adding it to the sentence.
func (e *Error) Unwrap() error { return e.cause }

// Error returns the class and the sentence.
func (e *Error) Error() string { return "signals: " + string(e.Class) + ": " + e.Message }

// Is says that two errors of the hub are the same when their classes are, so that errors.Is(err, &Error{Class: ClassDenied}) asks for the class.
func (e *Error) Is(target error) bool {
	var other *Error
	return errors.As(target, &other) && other.Class == e.Class && other.Message == ""
}

// NewError returns an error of a class with a sentence. The sentence is the host's own.
func NewError(class Class, message string) *Error {
	return &Error{Class: class, Message: message, cause: nil}
}

// ClassOf returns the class of an error: the class of an [Error] that it wraps, a deadline for context.DeadlineExceeded, and failed for any other error. It is called for
// an error that the hub made or that a provider returned, never for nil.
func ClassOf(err error) Class {
	var hubError *Error
	switch {
	case errors.As(err, &hubError):
		return hubError.Class
	case errors.Is(err, context.DeadlineExceeded):
		return ClassDeadline
	default:
		return ClassFailed
	}
}
