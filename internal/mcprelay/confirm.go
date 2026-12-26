package mcprelay

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

const toolAuthorizationExpired = "tool authorization expired"

var errToolCallTimedOut = errors.New("MCP tool call timed out")

type consentError string

const (
	errConsentCancelled   consentError = "cancelled"
	errConsentTimedOut    consentError = "timeout"
	errConsentUnavailable consentError = "unavailable"
	errConsentMoved       consentError = "moved"
	errConsentBusy        consentError = "busy"
	errConsentUnseen      consentError = "unseen"
	errConsentChanged     consentError = "changed"
)

func (failure consentError) Error() string { return failure.message() }

func (failure consentError) message() string {
	switch failure {
	case errConsentCancelled:
		return toolAuthorizationExpired
	case errConsentTimedOut:
		return "confirmation timed out after 2 minutes"
	case errConsentUnavailable:
		return "confirmation window is unavailable"
	case errConsentMoved:
		return "the connection now points at another cluster, so a yes can no longer work"
	case errConsentBusy:
		return "too many confirmations are waiting; nobody was asked"
	case errConsentUnseen:
		return "the confirmation was not shown in time; nobody was asked"
	case errConsentChanged:
		return "what the confirmation was about has changed; ask again"
	default:
		return "the user denied this call"
	}
}

func (failure consentError) outcome() sdkaction.Outcome {
	// Nobody said no: the call was withdrawn, or no person was asked.
	if slices.Contains([]consentError{errConsentCancelled, errConsentMoved, errConsentBusy, errConsentUnseen, errConsentChanged}, failure) {
		return sdkaction.OutcomeCancelled
	}
	return sdkaction.OutcomeDenied
}

// askConsent applies the private broker decision to this admission only. The
// authority checks the current stage, lifetime and policy again on approval.
func (r *Relay) askConsent(ctx context.Context, req access.Confirmation, approve func(context.Context) error) error {
	r.authority.Record(ctx, "consent-requested")
	asked, done := r.whileNotMoved(ctx, r.authority.reaches(ctx))
	defer done()
	approved, reason := r.broker.Ask(asked, req)
	var moved movedQuestionError
	if errors.As(context.Cause(asked), &moved) {
		r.authority.Record(ctx, "consent-"+string(errConsentMoved))
		return moved
	}
	if approved {
		if err := approve(ctx); err == nil {
			r.authority.Record(ctx, "consent-approved")
			return nil
		}
		reason = string(errConsentCancelled)
	}
	if reason == string(errConsentCancelled) && errors.Is(context.Cause(ctx), errToolCallTimedOut) {
		reason = string(errConsentTimedOut)
	}
	r.authority.Record(ctx, "consent-"+reason)
	return consentError(reason)
}

func consentEffect(tool ToolInfo) string {
	switch {
	case tool.ReadOnly:
		return string(sdkaction.EffectRead)
	case tool.Destructive && tool.Group == "":
		return string(sdkaction.EffectDestructive)
	default:
		return string(sdkaction.EffectWrite)
	}
}

func setConsentText(req *access.Confirmation, tool ToolInfo) {
	req.Title = tool.Title
	if req.Title == "" {
		req.Title = tool.MCPName
	}
	if tool.Group != "" {
		req.Label = "Continue"
		req.Message = "Starts the connection. Does not approve an operation."
		return
	}

	req.Label = "Run"
	question := tool.confirmation
	if tool.isResourceAction() {
		question = tool.Resource.ActionDescriptor.Confirmation
	}
	if question != nil {
		// The object is what the agent named: it stands in the question as one line, so that it ends none of the host's.
		name := apperror.CleanDisplayText(req.Target.Object)
		actions.SetPlainTitle(req, question.Title, req.Title, name)
		req.Message = strings.ReplaceAll(question.Message, "{name}", name)
		req.Label = question.Label
	} else if req.Effect == string(sdkaction.EffectDestructive) {
		req.Message = "Can delete data or disrupt workloads."
	}
}

// movedQuestionError is a question that was closed because its connection now reaches another system; why is what is said of the move.
type movedQuestionError struct{ why string }

func (q movedQuestionError) Error() string { return q.why + " A yes can no longer work." }
func (q movedQuestionError) Unwrap() error { return errConsentMoved }

// reached is a connection that a question is about.
type reached struct{ plugin, connection string }

// whileNotMoved is ctx for one question about a connection: ConnectionMoved ends it.
func (r *Relay) whileNotMoved(ctx context.Context, about reached) (context.Context, func()) {
	asked, cancel := context.WithCancelCause(ctx)
	if about.connection == "" {
		return asked, func() { cancel(nil) }
	}
	question := &cancel
	r.askingMu.Lock()
	if r.asking == nil {
		r.asking = map[*context.CancelCauseFunc]reached{}
	}
	r.asking[question] = about
	r.askingMu.Unlock()
	return asked, func() {
		r.askingMu.Lock()
		delete(r.asking, question)
		r.askingMu.Unlock()
		cancel(nil)
	}
}

// ConnectionMoved ends the questions that wait about a connection that now reaches another system: a yes to one could no longer work.
// why says the move in one sentence.
func (r *Relay) ConnectionMoved(pluginID, connectionID, why string) {
	// Nothing to say: the move was undone before this ran.
	if why == "" {
		return
	}
	r.askingMu.Lock()
	defer r.askingMu.Unlock()
	for cancel, about := range r.asking {
		if about.plugin == pluginID && about.connection == connectionID {
			(*cancel)(movedQuestionError{why: why})
		}
	}
}
