package actions

import (
	"errors"
	"strings"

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
	actionLimitedCode      = "RESOURCE_LIMIT"
	actionInvalidCode      = "INVALID_REQUEST"
	actionUnsupportedCode  = "UNSUPPORTED"
	actionNotFoundCode     = "NOT_FOUND"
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

// unsettled reports that a write that was sent and failed with err may have been made, as an action is judged: the mark of an unknown outcome says that nobody knows; else a proof says that nothing was
// written ([resourcev2.IsWriteRefused]); else only a class that names an answer to the request settles it ([answersRequest]). An edit of a resource takes one class less for an answer
// ([WriteUnsettled]), and a delete takes far fewer ([refused]).
func unsettled(err error) bool {
	if OutcomeUnknown(err) {
		return true
	}
	if resourcev2.IsWriteRefused(err) {
		return false
	}
	var reply *resourcev2.ResourceOperationError
	return !errors.As(err, &reply) || reply == nil || !answersRequest(reply.Code)
}

// answersRequest reports a class that names an answer to the request, as the SDK takes them where it marks every other. A plugin on an SDK from before those marks sends none, so any other class of its says
// nothing of the write: a failure, a deadline, a cancel, a lost cluster. Not RESOURCE_LIMIT, which is a server's rate limit and a reply that is too large alike.
func answersRequest(code string) bool {
	switch code {
	case actionNotFoundCode, "ALREADY_EXISTS", "PERMISSION_DENIED", actionForbiddenCode, actionUnauthorizedCode, applyConflictCode, "INVALID_INPUT", actionInvalidCode, "FILTER_UNKNOWN_FIELD",
		"FILTER_INVALID_OPERATOR", actionUnsupportedCode, "CONTINUATION_EXPIRED", actionResetRequired, "GRANT_DENIED", "CONNECTION_NOT_STARTED", "OWNER_UNAVAILABLE", "DELEGATION_NOT_ACTIVE":
		return true
	}
	return false
}

// noReply reports that the plugin gave no answer of its own. Of a read, which changes nothing, only that leaves a run not observed.
func noReply(err error) bool {
	var reply *resourcev2.ResourceOperationError
	return !errors.As(err, &reply) || reply == nil || !resourcev2.IsErrorCode(reply.Code)
}

// WriteUnsettled is [unsettled] for a write of a resource that the host sent to a plugin itself. Only the plugin's answer ([MarkRefused]) can settle it: an error of the host's own after the send,
// such as of a reply it cannot read, leaves it unknown. Neither do RESET_REQUIRED, INVALID_REQUEST and UNSUPPORTED with no proof: a plugin from before the marks checks what it stored after it
// stored it, and answers these of a write that was made.
func WriteUnsettled(err error) bool {
	var answer refusalError
	if !errors.As(err, &answer) || unsettled(answer.error) {
		return true
	}
	switch refusalClass(answer.error) {
	case actionResetRequired, actionInvalidCode, actionUnsupportedCode:
		return !resourcev2.IsWriteRefused(answer.error)
	}
	return false
}

// PluginAnswered reports that err is the plugin's own answer to a write ([MarkRefused]), with no mark of an unknown outcome: its class still says why the write failed, whether it settles it or not.
func PluginAnswered(err error) bool { return unmarkedAnswer(err) }

// RefusedForCatalog reports the plugin's proof that it did not make a write because its catalog is another one than the write names.
func RefusedForCatalog(err error) bool {
	return resourcev2.ErrorCode(err) == actionResetRequired && resourcev2.IsWriteRefused(err)
}

const untoldChange = "It is not known whether the change was made."

// UntoldChange says before the reason of a failed change that nobody knows whether it was made, once. Words of the host's that call it refused are worded as what the plugin answered.
func UntoldChange(reason string) string {
	if strings.HasPrefix(reason, untoldChange) {
		return reason
	}
	return strings.TrimSpace(untoldChange + " " + untoldWords.Replace(reason))
}

// UntoldDeletion is what a person reads of a delete that may have been made: that nobody knows, and why where the provider's answer in cause says it. The words of the class alone would say that
// nothing was deleted.
func UntoldDeletion(problem *apperror.AppError, cause error) {
	why := problem.Detail
	problem.Title, problem.Detail, problem.Suggestions = "Action outcome unknown", uncertainDeletion, nil
	switch {
	case problem.Code == actionCancelledCode:
		problem.Detail = stoppedMayBeDone
	case unmarkedAnswer(cause) && why != "":
		problem.Detail += " " + why
	}
}

// MayBeMade is said, the host's words for what a plugin answered to a write, for a write that may have been made all the same.
func MayBeMade(said error) error {
	var reply *resourcev2.ResourceOperationError
	if !errors.As(said, &reply) || reply == nil {
		return MarkOutcomeUnknown(said)
	}
	untold := *reply
	untold.Message = UntoldChange(untold.Message)
	return MarkOutcomeUnknown(&untold)
}

// refused reports whether the provider answered that it did not make the write, with a proof or with a class that says so. Its refusals are outcomes; a timeout, a lost transport or an internal failure
// says nothing of the write. Neither does INVALID_REQUEST or UNSUPPORTED without a proof: the host's own reading of a reply says those too, of a write that was made.
func refused(err error) bool {
	var answer refusalError
	if !errors.As(err, &answer) {
		return false
	}
	// A mark of an unknown outcome takes a proof away.
	if resourcev2.IsWriteRefused(answer.error) {
		return true
	}
	switch refusalClass(answer.error) {
	// Not RESOURCE_LIMIT, though a server's rate limit (429) answers with it: the SDK says the same of a reply that is too large, which a delete that happened can have.
	case actionForbiddenCode, "PERMISSION_DENIED", actionUnauthorizedCode, "INVALID_INPUT", applyConflictCode, actionNotFoundCode:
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
