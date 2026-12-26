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

// unmarkedAnswer reports that err is the provider's own answer to a write, of a class and with no mark of an unknown outcome. Where its class does not say whether the write was made, its words
// still say why it failed.
func unmarkedAnswer(err error) bool {
	var answer refusalError
	return errors.As(err, &answer) && refusalClass(answer.error) != ""
}

const (
	refusalReasonRunes     = 300
	actionUnauthorizedCode = "UNAUTHORIZED"
	actionInvalidCode      = "INVALID_REQUEST"
)

// refusalClass is the class of an error of a write, where the class can say that nothing was written. An error marked as of an unknown outcome says nothing of that, whatever its class: the mark wins.
func refusalClass(err error) string {
	if OutcomeUnknown(err) {
		return ""
	}
	return resourcev2.ErrorCode(err)
}

// WriteRefused reports whether the provider answered that it did not make the write.
func WriteRefused(err error) bool { return refused(err) }

// refused reports whether the provider answered that it did not make the write. Its refusals are outcomes; a timeout, a lost transport or an internal failure says nothing of the write. Neither does
// INVALID_REQUEST or UNSUPPORTED: the host's own reading of a reply says those too, of a write that was made.
func refused(err error) bool {
	var answer refusalError
	if !errors.As(err, &answer) {
		return false
	}
	switch refusalClass(answer.error) {
	// Not RESOURCE_LIMIT, though a server's rate limit (429) answers with it: the SDK says the same of a reply that is too large, which a delete that happened can have.
	case actionForbiddenCode, "PERMISSION_DENIED", actionUnauthorizedCode, "INVALID_INPUT", applyConflictCode, "NOT_FOUND":
		return true
	}
	return false
}

// refusedRun reports whether the provider's own answer to an action says that it was not made: a refusal ([refused]), or INVALID_REQUEST, which a provider says of a policy, a quota or its own reading of
// the object. A delete does not take that class ([refused]): the host says it too of a reply it cannot read. An error marked as of an unknown outcome is none, whatever its class. The caller knows that
// nothing of the run had been reported before: after that, a later error is no refusal of what was asked.
func refusedRun(err error) bool {
	if OutcomeUnknown(err) {
		return false
	}
	var answer refusalError
	return refused(err) || errors.As(err, &answer) && resourcev2.ErrorCode(answer.error) == actionInvalidCode
}
