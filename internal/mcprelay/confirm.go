package mcprelay

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

const toolAuthorizationExpired = "tool authorization expired"

// A question waits for the place of the one it replaces for replacedPlaceWait, and looks every replacedPlaceLook.
const (
	replacedPlaceWait = time.Second
	replacedPlaceLook = 10 * time.Millisecond
)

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
	errConsentLeft        consentError = "left"
	errConsentRepeated    consentError = "repeated"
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
	case errConsentLeft:
		return "the agent left before the answer"
	case errConsentRepeated:
		return "the same request was asked again, and only the later one waits for an answer"
	default:
		return "the user denied this call"
	}
}

func (failure consentError) outcome() sdkaction.Outcome {
	// Nobody said no: the call was withdrawn, or no person was asked.
	if slices.Contains([]consentError{errConsentCancelled, errConsentMoved, errConsentBusy, errConsentUnseen, errConsentChanged, errConsentLeft, errConsentRepeated}, failure) {
		return sdkaction.OutcomeCancelled
	}
	return sdkaction.OutcomeDenied
}

// askConsent applies the private broker decision to this admission only. The
// authority checks the current stage, lifetime and policy again on approval.
func (r *Relay) askConsent(ctx context.Context, req access.Confirmation, approve func(context.Context) error) error {
	r.authority.Record(ctx, "consent-requested")
	asked, replaces, done := r.whileItHolds(ctx, r.authority.asksAbout(ctx))
	defer done()
	approved, reason := r.broker.Ask(asked, req)
	// The question that this one replaces may have had the agent's last place, which is free once the window has let go of it.
	for since := time.Now(); replaces && reason == string(errConsentBusy) && asked.Err() == nil && time.Since(since) < replacedPlaceWait; {
		time.Sleep(replacedPlaceLook)
		approved, reason = r.broker.Ask(asked, req)
	}
	var ended consentError
	if cause := context.Cause(asked); errors.As(cause, &ended) {
		r.authority.Record(ctx, "consent-"+string(ended))
		return cause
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
	if reason == string(errConsentCancelled) && r.authority.left(ctx) {
		reason = string(errConsentLeft)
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

// whyConsentEnded is what the activity of a run says of a question that ended with no answer; empty where its state says enough.
func whyConsentEnded(err error) string {
	var moved movedQuestionError
	if errors.As(err, &moved) {
		return moved.why
	}
	switch {
	case errors.Is(err, errConsentLeft):
		return "Agent left before the answer"
	case errors.Is(err, errConsentRepeated):
		return "Agent asked again"
	default:
		return ""
	}
}

// askedAbout is what a question is about: a connection, and the request of an agent.
type askedAbout struct {
	plugin, connection string
	request            askedRequest
	caller             *caller
}

// askedRequest is the same for two equal requests of one agent. resolved tells the question whether a group may go on from the one about what it found.
type askedRequest struct {
	session, tool, connection string
	resolved                  bool
	arguments                 [sha256.Size]byte
}

// whileItHolds is ctx for one question, and whether it takes the place of an equal one. It ends when the agent closes its connection, when the same agent asks the same again, and by ConnectionMoved.
func (r *Relay) whileItHolds(ctx context.Context, about askedAbout) (context.Context, bool, func()) {
	asked, cancel := context.WithCancelCause(ctx)
	question := &cancel
	r.askingMu.Lock()
	if r.asking == nil {
		r.asking = map[*context.CancelCauseFunc]askedAbout{}
	}
	replaces := false
	for end, other := range r.asking {
		if about.request.session != "" && other.request == about.request {
			replaces = true
			(*end)(errConsentRepeated)
		}
	}
	r.asking[question] = about
	r.askingMu.Unlock()
	unwatch := func() bool { return false }
	if about.caller != nil {
		unwatch = context.AfterFunc(about.caller.connection, func() { cancel(errConsentLeft) })
	}
	return asked, replaces, func() {
		unwatch()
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
		if connectionID != "" && about.plugin == pluginID && about.connection == connectionID {
			(*cancel)(movedQuestionError{why: why})
		}
	}
}
