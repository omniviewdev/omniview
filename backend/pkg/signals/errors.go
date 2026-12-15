package signals

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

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

// Row is how the host reports a class to a frame, a check, telemetry and a person.
type Row struct {
	Class    Class
	Status   signals.Status
	Reason   Reason
	Code     codes.Code
	Sentence string
}

// Table gives each class a single host-owned sentence. In particular no denial says whether a connection exists.
func Table() []Row {
	return []Row{
		{ClassUnsupported, signals.StatusUnsupported, ReasonMissing, codes.Unimplemented, "the requested signal is not supported"},
		{ClassDenied, signals.StatusDenied, ReasonForbidden, codes.PermissionDenied, "the caller may not read the signals of this connection"},
		{ClassNotFound, signals.StatusMissing, ReasonMissing, codes.NotFound, "the requested signal or subject was not found"},
		{ClassInvalid, signals.StatusInvalidContext, ReasonInvalid, codes.InvalidArgument, "the signal request is invalid"},
		{ClassUnavailable, signals.StatusFailed, ReasonUnavailable, codes.Unavailable, "signals are unavailable now"},
		{ClassDeadline, signals.StatusFailed, ReasonUnavailable, codes.DeadlineExceeded, "the signal read did not finish in time"},
		{ClassTooLarge, signals.StatusFailed, ReasonOverBudget, codes.ResourceExhausted, "the signal read exceeds a limit"},
		{ClassFailed, signals.StatusFailed, ReasonUnavailable, codes.Internal, "the signal read failed"},
	}
}

func (c Class) row() Row {
	var fallback Row
	for _, row := range Table() {
		if row.Class == c {
			return row
		}
		if row.Class == ClassFailed {
			fallback = row
		}
	}
	return fallback
}

// frameSentence replaces a provider's message. A failed status alone cannot distinguish a timeout or a limit from any other failure.
func frameSentence(status signals.Status) string {
	if status == signals.StatusInvalidMapping {
		return "the source could not map the requested subject"
	}
	if status == signals.StatusAmbiguous {
		return "the source found more than one match for the requested subject"
	}
	if status != signals.StatusFailed {
		for _, row := range Table() {
			if row.Status == status {
				return row.Sentence
			}
		}
	}
	return ClassFailed.row().Sentence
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
func (c Class) Status() signals.Status { return c.row().Status }

// Reason is the reason of a check for a value that an error of the class kept it from reading. A class that the table does not hold is unavailable.
func (c Class) Reason() Reason { return c.row().Reason }

// Error is an error of the hub. Its class selects the host's words; the caller cannot supply a message.
type Error struct {
	Class Class
	cause error
}

// Unwrap exposes the host's refusal for errors.Is without adding it to the sentence.
func (e *Error) Unwrap() error { return e.cause }

// Error returns the class and the sentence.
func (e *Error) Error() string {
	row := e.Class.row()
	return "signals: " + string(row.Class) + ": " + row.Sentence
}

// GRPCStatus gives the host's resource and telemetry boundaries the code of this class.
func (e *Error) GRPCStatus() *grpcstatus.Status {
	row := e.Class.row()
	return grpcstatus.New(row.Code, row.Sentence)
}

// Is says that two errors of the hub are the same when their classes are, so that errors.Is(err, &Error{Class: ClassDenied}) asks for the class.
func (e *Error) Is(target error) bool {
	var other *Error
	return errors.As(target, &other) && other.Class == e.Class
}

// NewError returns a hub error with the host sentence for its class.
func NewError(class Class) *Error { return &Error{Class: class, cause: nil} }

// ClassOf classifies a trusted host error. Use [ProviderClassOf] for an error returned by a provider.
func ClassOf(err error) Class {
	var hubError *Error
	if errors.As(err, &hubError) {
		return hubError.Class.row().Class
	}
	return statusClass(err)
}

// ProviderClassOf trusts a transport code, never the text or a purported host error from an in-process provider.
func ProviderClassOf(err error) Class {
	var hubError *Error
	if errors.As(err, &hubError) {
		// Error implements GRPCStatus itself, so this check must precede the transport lookup.
		return ClassFailed
	}
	return statusClass(err)
}

func statusClass(err error) Class {
	if errors.Is(err, context.DeadlineExceeded) {
		return ClassDeadline
	}
	code := grpcstatus.Code(err)
	for _, row := range Table() {
		if row.Code == code {
			return row.Class
		}
	}
	return ClassFailed
}
