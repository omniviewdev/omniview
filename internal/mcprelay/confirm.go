package mcprelay

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const toolAuthorizationExpired = "tool authorization expired"

// A question waits for the place of the one it replaces for replacedPlaceWait, longer than a window takes to close, and looks every replacedPlaceLook.
const (
	replacedPlaceWait = 3 * time.Second
	replacedPlaceLook = 10 * time.Millisecond
)

// errStoppedByPerson ends a write that a person stopped in Activity.
var errStoppedByPerson = errors.New("stopped by the person")

// stoppedWriteError is how such a write ended for its agent, whatever came back of it.
type stoppedWriteError struct {
	cause error
	said  string
}

func (e stoppedWriteError) Error() string { return e.said }

// saidOfStopped is what the agent hears of it, which is what Activity says.
func saidOfStopped(run *actions.AgentRun) string {
	if run != nil {
		switch outcome, _ := run.Outcome(); outcome {
		case sdkaction.OutcomeSucceeded:
			return writeEndedFirst
		case sdkaction.OutcomeCancelled:
			return writeNotBegun
		case sdkaction.OutcomeFailed, sdkaction.OutcomeUnknown, sdkaction.OutcomeDenied:
		}
	}
	return writeStopped
}

func (e stoppedWriteError) Unwrap() error { return e.cause }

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
	errConsentRunning     consentError = "running"
	errConsentStopped     consentError = "stopped"
	errConsentNotThere    consentError = "not-there"
	errConsentReplaced    consentError = "replaced"
	errConsentRestless    consentError = "restless"
	errConsentUnread      consentError = "unread"
	// errConsentDisconnected and errConsentPluginEnded end a question while it stands.
	errConsentDisconnected consentError = "disconnected"
	errConsentPluginEnded  consentError = "plugin-ended"
	errConsentPaused       consentError = "paused"
	errConsentDenied       consentError = "denied"
)

func (failure consentError) Error() string { return failure.message() }

func (failure consentError) message() string {
	switch failure {
	case errConsentCancelled:
		return toolAuthorizationExpired
	case errConsentTimedOut:
		return "nobody answered the confirmation in time"
	case errConsentUnavailable:
		return errQuestionUnshown.Error()
	case errConsentMoved:
		return movedQuestionError{why: "", reaches: "cluster"}.message()
	case errConsentBusy:
		return "too many confirmations are waiting; nobody was asked"
	case errConsentUnseen:
		return "the confirmation was not shown in time; nobody was asked"
	case errConsentChanged:
		return "what the person was asked about has changed, so nothing was done. Read the catalog again and ask anew"
	case errConsentLeft:
		return "the agent left before the answer"
	case errConsentRepeated:
		return "the same request was asked again, and only the later one waits for an answer"
	case errConsentRunning:
		return "the same request is already running; nothing was started, and nobody was asked. When it is over, check the result before you ask again"
	case errConsentStopped:
		return "the person stopped the same request a few minutes ago, and it may still be at work: it runs again only after their yes, and nobody was asked now"
	case errConsentNotThere:
		return "there is no such object now, or it is not the one that you named; nobody was asked. Read it again before you ask"
	case errConsentReplaced:
		return "the object changed since the person was asked, so nothing was done. Read it again and ask anew"
	case errConsentRestless:
		return "the object is written to all the time, so the update could not be done and nothing was changed. Try again later"
	case errConsentUnread:
		return "the person said yes, but the plugin or its connection could not be read just then, so nothing was done. Ask again when it can"
	case errConsentDisconnected:
		return "the person asked to disconnect the connection, so nothing was done"
	case errConsentPluginEnded:
		return "the plugin ended or was started anew before the answer, so nothing was done. Ask again"
	case errConsentPaused:
		return "the person said no three times in a row, so nobody is asked for up to 10 minutes; do not repeat the request"
	default:
		return "the user denied this call"
	}
}

func (failure consentError) outcome() sdkaction.Outcome {
	// Nobody said no: the call was withdrawn, or no person was asked.
	if slices.Contains([]consentError{errConsentCancelled, errConsentMoved, errConsentBusy, errConsentUnseen, errConsentChanged, errConsentLeft, errConsentRepeated, errConsentRunning, errConsentStopped, errConsentNotThere, errConsentReplaced, errConsentRestless, errConsentUnread, errConsentDisconnected, errConsentPluginEnded, errConsentPaused, errConsentUnavailable}, failure) {
		return sdkaction.OutcomeCancelled
	}
	return sdkaction.OutcomeDenied
}

// askConsent applies the private broker decision to this admission only. The
// authority checks the current stage, lifetime and policy again on approval.
func (r *Relay) askConsent(ctx context.Context, call *agentCall, req access.Confirmation, approve func(context.Context) error) error {
	r.authority.Record(ctx, "consent-requested")
	if !r.authority.starts(ctx) {
		return r.endConsent(ctx, r.withdrawn(ctx))
	}
	asked, end := context.WithCancelCause(ctx)
	defer end(nil)
	plugin, connection := r.authority.reaches(ctx)
	replaces, err := r.requests.ask(call, plugin, connection, end)
	if err != nil {
		return r.endConsent(ctx, err)
	}
	approved, reason := r.broker.Ask(asked, req)
	// The question that this one replaces may have had the agent's last place, which is free once the window has let go of it.
	for since := time.Now(); replaces && reason == string(errConsentBusy) && asked.Err() == nil && time.Since(since) < replacedPlaceWait; {
		time.Sleep(replacedPlaceLook)
		approved, reason = r.broker.Ask(asked, req)
	}
	var ended consentError
	if cause := r.requests.answered(asked, call); errors.As(cause, &ended) {
		return r.endConsent(ctx, cause)
	}
	if approved && req.Stage == stageExact {
		r.requests.approved(call)
	}
	if reason == string(errConsentUnavailable) && req.StoppedAt != nil {
		reason = string(errConsentStopped)
	}
	if answered := approved && req.Stage == stageExact; answered || reason == string(errConsentDenied) {
		// A yes to go on is not yet one to what the agent wants.
		r.requests.said(call, answered)
	}
	if approved {
		if err := approve(ctx); err == nil {
			r.authority.Record(ctx, "consent-approved")
			return nil
		}
		reason = string(errConsentCancelled)
	}
	if reason == string(errConsentCancelled) {
		return r.endConsent(ctx, r.withdrawn(ctx))
	}
	return r.endConsent(ctx, consentError(reason))
}

// withdrawn is why a call may not go on that nobody said no to.
func (r *Relay) withdrawn(ctx context.Context) consentError {
	switch {
	case errors.Is(context.Cause(ctx), errToolCallTimedOut):
		return errConsentTimedOut
	case r.authority.left(ctx):
		return errConsentLeft
	case r.authority.pluginEnded(ctx):
		return errConsentPluginEnded
	default:
		return errConsentCancelled
	}
}

// endConsent has the audit say why a question ended without a yes.
func (r *Relay) endConsent(ctx context.Context, err error) error {
	var ended consentError
	errors.As(err, &ended)
	r.authority.Record(ctx, "consent-"+string(ended))
	return err
}

func consentEffect(tool ToolInfo) string {
	switch {
	case tool.ReadOnly:
		return string(sdkaction.EffectRead)
	case tool.Destructive && tool.Group == "" && !tool.creates():
		return string(sdkaction.EffectDestructive)
	default:
		return string(sdkaction.EffectWrite)
	}
}

// creates says that the tool makes a new object of a resource type.
func (t ToolInfo) creates() bool {
	return t.Resource != nil && t.Resource.Operation == opResourceMutate && t.Resource.Verb == resourcev2.VerbCreate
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

	if tool.creates() {
		actions.SetCreateTitle(req, tool.Resource.Descriptor.DisplayName, tool.Resource.Type, apperror.CleanDisplayText(req.Target.Object))
		req.Facts = append(req.Facts, actions.NothingToldOfCreate(cmp.Or(req.PluginName, req.PluginID)))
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

// movedQuestionError is a question whose connection now reaches another system, which reaches is the host's word for. why is what is said of a
// move that closed the question, empty where the move was found after the yes.
type movedQuestionError struct{ why, reaches string }

func (q movedQuestionError) Error() string {
	if q.why == "" {
		return q.message()
	}
	return q.why + " A yes can no longer work."
}
func (q movedQuestionError) Unwrap() error { return errConsentMoved }

// message is what the agent is told.
func (q movedQuestionError) message() string {
	return "the connection now points at another " + q.reaches + ", so a yes can no longer work"
}

// stageExact is the stage of a question about the change itself, and not whether a group may look for it.
const stageExact = "exact"

// agentLeft is what the activity says of a run whose agent did not wait for it to begin.
const agentLeft = "Agent left before the answer"

// whyConsentEnded is what the activity of a run says of a question that ended with no answer; empty where its state says enough.
func whyConsentEnded(err error) string {
	var moved movedQuestionError
	if errors.As(err, &moved) && moved.why != "" {
		return moved.why
	}
	switch {
	case errors.Is(err, errConsentLeft):
		return agentLeft
	case errors.Is(err, errConsentRepeated):
		return "Agent asked again"
	case errors.Is(err, errConsentRunning):
		return "Already running"
	case errors.Is(err, errConsentStopped):
		return "Stopped by you before"
	case errors.Is(err, errConsentNotThere):
		return "Not found, or not the one named"
	case errors.Is(err, errConsentReplaced):
		return "Changed since you were asked"
	case errors.Is(err, errConsentRestless):
		return "Object is too busy"
	case errors.Is(err, errConsentChanged):
		return "Its action or type changed since you were asked"
	case errors.Is(err, errConsentUnread):
		return "Its plugin could not be read"
	case errors.Is(err, errConsentMoved):
		return "Its connection reaches another system since you were asked"
	case errors.Is(err, errConsentDisconnected):
		return "Disconnect asked"
	case errors.Is(err, errConsentPluginEnded):
		return "Its plugin ended"
	case errors.Is(err, errConsentPaused):
		return "Paused after 3 refusals"
	default:
		return ""
	}
}

// ConnectionStopped ends the questions that wait about a connection that a person disconnected: no yes connects it again.
func (r *Relay) ConnectionStopped(pluginID, connectionID string) {
	r.requests.moved(pluginID, connectionID, errConsentDisconnected)
}

// ConnectionMoved ends the questions that wait about a connection that now reaches another system: a yes to one could no longer work.
// why says the move in one sentence.
func (r *Relay) ConnectionMoved(pluginID, connectionID, why string) {
	// Nothing to say: the move was undone before this ran.
	if why == "" {
		return
	}
	r.requests.moved(pluginID, connectionID, movedQuestionError{why: why, reaches: r.reachedNoun(pluginID, connectionID)})
}
