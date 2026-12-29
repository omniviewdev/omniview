package apperror

import (
	"errors"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// notSentError is the host's own refusal to send something to a plugin. It is a type of its own because a provider's
// FORBIDDEN never shows its words, and these are the host's.
type notSentError struct{ error }

func (e notSentError) Unwrap() error { return e.error }

// NotSent is the refusal of a write or a session that the host did not hand to the plugin. detail is what a person reads.
// It carries the proof that nothing was written, so that no lane says of it that the outcome is not known.
func NotSent(detail string) error { return unsent("FORBIDDEN", detail) }

// CancelledUnsent is [NotSent] of a write or a session whose caller gave up before the host handed it to the plugin.
func CancelledUnsent(detail string) error { return unsent("CANCELLED", detail) }

// ChangedUnsent is [NotSent] of a write or a session whose connection is no longer the one it was for. Its class is not
// that of a conflict, which says that the object moved: a lane reads that one as a reason to read it and send again.
func ChangedUnsent(detail string) error { return unsent("RESET_REQUIRED", detail) }

// unsent is an [AppError] from the start: whichever lane answers it as it is, a window gets the title and the words.
func unsent(code, detail string) error {
	return ForResource(notSentError{resource.WriteRefused(resource.NewError(code, detail))}, "")
}

// OnlyNotSent is the refusal that err holds, without what was put around it, or nil where it holds none.
func OnlyNotSent(err error) error {
	var refusal notSentError
	if !errors.As(err, &refusal) {
		return nil
	}
	return ForResource(refusal, "")
}

// IsNotSent says that err is such a refusal.
func IsNotSent(err error) bool {
	var refusal notSentError
	return errors.As(err, &refusal)
}
