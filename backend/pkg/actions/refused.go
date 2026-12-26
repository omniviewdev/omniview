package actions

import (
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// refusalError is what a provider answered to a write it was sent.
type refusalError struct{ error }

func (e refusalError) Unwrap() error { return e.error }

// MarkRefused marks an error as the provider's own answer to a write. Only the call that reached the provider says so: an error of the host's after a reply is no answer about the write.
func MarkRefused(err error) error {
	if err == nil {
		return nil
	}
	return refusalError{err}
}

// refusalReason is the sentence the provider gave with its refusal, or nothing where it cannot be shown as it is. The class's own words say less than the server did of why a delete was refused.
func refusalReason(err error) string {
	var answer *resourcev2.ResourceOperationError
	if !refused(err) || !errors.As(err, &answer) {
		return ""
	}
	said, shown := apperror.PublicText(answer.Message, refusalReasonRunes)
	if !shown {
		return ""
	}
	return said
}

const refusalReasonRunes = 300

// refused reports whether the provider answered that it did not make the write. Its refusals are outcomes; a timeout, a lost transport or an internal failure says nothing of the write.
func refused(err error) bool {
	var answer refusalError
	if !errors.As(err, &answer) {
		return false
	}
	switch resourcev2.ErrorCode(answer.error) {
	case actionForbiddenCode, "UNAUTHORIZED", "INVALID_REQUEST", "CONFLICT", "NOT_FOUND", "UNSUPPORTED":
		return true
	}
	return false
}
