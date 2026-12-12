package mcprelay

import (
	"context"
	"errors"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

const toolAuthorizationExpired = "tool authorization expired"

var errToolCallTimedOut = errors.New("MCP tool call timed out")

type consentError string

const (
	errConsentCancelled   consentError = "cancelled"
	errConsentTimedOut    consentError = "timeout"
	errConsentUnavailable consentError = "unavailable"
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
	default:
		return "the user denied this call"
	}
}

func (failure consentError) outcome() sdkaction.Outcome {
	if failure == errConsentCancelled {
		return sdkaction.OutcomeCancelled
	}
	return sdkaction.OutcomeDenied
}

// askConsent applies the private broker decision to this admission only. The
// authority checks the current stage, lifetime and policy again on approval.
func (r *Relay) askConsent(ctx context.Context, req actions.Confirmation, approve func(context.Context) error) error {
	r.authority.Record(ctx, "consent-requested")
	approved, reason := r.broker.Ask(ctx, req)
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

func setConsentText(req *actions.Confirmation, tool ToolInfo) {
	req.Title = tool.Title
	if req.Title == "" {
		req.Title = tool.MCPName
	}
	if tool.Group != "" {
		req.Label = "Continue"
		req.Message = "Allow the agent to start the selected connection and resolve this request. This does not approve an exact resource operation."
		return
	}

	req.Label = "Run"
	question := tool.confirmation
	if tool.isResourceAction() {
		question = tool.Resource.ActionDescriptor.Confirmation
	}
	if question != nil {
		req.Title = strings.ReplaceAll(question.Title, "{name}", req.Target.Object)
		req.Message = strings.ReplaceAll(question.Message, "{name}", req.Target.Object)
		req.Label = question.Label
	} else if req.Effect == string(sdkaction.EffectDestructive) {
		req.Message = "The agent asks to run a destructive operation. This can delete data or disrupt workloads."
	}
}
