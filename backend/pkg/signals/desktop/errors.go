package desktop

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The codes of an AppError that this service answers, which are the host's codes of the resource calls.
const (
	codeUnsupported = "UNSUPPORTED"
	codeForbidden   = "FORBIDDEN"
	codeNotFound    = "NOT_FOUND"
	codeInvalid     = "INVALID_REQUEST"
	codeUnavailable = "UNAVAILABLE"
	codeTimeout     = "TIMEOUT"
	codeLimit       = "RESOURCE_LIMIT"
	codeInternal    = "INTERNAL"
)

// appError is an error of the hub as a window is told it. A call that was cancelled says so; every other error is told
// by its class, with the sentence of the hub's table and nothing of the error's own text.
func appError(err error) error {
	if errors.Is(err, context.Canceled) {
		return apperror.ForResource(context.Canceled, "")
	}
	return classError(hub.ClassOf(err))
}

func classError(class hub.Class) error {
	var code string
	switch class {
	case hub.ClassUnsupported:
		code = codeUnsupported
	case hub.ClassDenied:
		code = codeForbidden
	case hub.ClassNotFound:
		code = codeNotFound
	case hub.ClassInvalid:
		code = codeInvalid
	case hub.ClassUnavailable:
		code = codeUnavailable
	case hub.ClassDeadline:
		code = codeTimeout
	case hub.ClassTooLarge:
		code = codeLimit
	case hub.ClassFailed:
		code = codeInternal
	default:
		class, code = hub.ClassFailed, codeInternal
	}
	out := apperror.ForResource(resourcev2.NewError(code, ""), "")
	for _, row := range hub.Table() {
		if row.Class == class {
			out.Detail = row.Sentence
		}
	}
	out.Err = hub.NewError(class)
	return out
}

// The sentences of what a window is refused of its sessions.
const (
	sentenceNoSession       = "The session was not found."
	sentenceSessionTaken    = "The session id is taken."
	sentenceTooManySessions = "The window has too many sessions."
)

// sessionError is a refusal of a class with its own sentence.
func sessionError(class hub.Class, sentence string) error {
	out := classError(class)
	var refused *apperror.AppError
	if errors.As(out, &refused) {
		refused.Detail = sentence
	}
	return out
}

// admissionError is the refusal of a reference by the route's catalog. The resource controller's error can carry a
// plugin's sentence, so only its code is read.
func admissionError(err error) error {
	switch apperror.ForResource(err, "").Code {
	case "CANCELLED":
		return apperror.ForResource(context.Canceled, "")
	case codeForbidden, "UNAUTHORIZED":
		return classError(hub.ClassDenied)
	case codeNotFound:
		return classError(hub.ClassNotFound)
	case codeInvalid:
		return classError(hub.ClassInvalid)
	case codeUnsupported:
		return classError(hub.ClassUnsupported)
	case codeLimit:
		return classError(hub.ClassTooLarge)
	case codeTimeout:
		return classError(hub.ClassDeadline)
	case codeUnavailable, "CONNECTION_ERROR", "RESET_REQUIRED":
		return classError(hub.ClassUnavailable)
	}
	return classError(hub.ClassFailed)
}

// windowError is the refusal of a call that no authenticated window made.
func windowError(err error) error {
	switch {
	case errors.Is(err, invocation.ErrBrowserWindowPending):
		return classError(hub.ClassUnavailable)
	case errors.Is(err, invocation.ErrWindowLimit):
		return classError(hub.ClassTooLarge)
	}
	return classError(hub.ClassDenied)
}
