package actions

import (
	"context"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const actionPreviewDeadline = 30 * time.Second

// Preview asks what a finite action would change. It is a native call, not a
// run: no approval, operation ID, activity, journal entry or stream handle.
// Blockers are part of the answer, not a failure to obtain it.
func (h *Hub) Preview(ctx context.Context, pluginID string, input resourcev2.ActionRequest) (sdkaction.Preview, error) {
	ctx, span := h.startPreview(ctx)
	ctx, err := h.host.Admit(ctx, "resource.ActionPreview", actionTarget(pluginID, input))
	defer func() { endActionStage(span, err) }()
	if err != nil {
		return sdkaction.Preview{}, err
	}
	preview, err := h.previewAdmitted(ctx, pluginID, input)
	h.host.Finish(ctx, &err)
	if err != nil {
		return sdkaction.Preview{}, err
	}
	return preview, nil
}

func (h *Hub) previewAdmitted(ctx context.Context, pluginID string, input resourcev2.ActionRequest) (sdkaction.Preview, error) {
	if err := requireRuledCaller(ctx); err != nil {
		return sdkaction.Preview{}, err
	}
	release, err := h.runs.reserveGrant(ctx)
	if err != nil {
		return sdkaction.Preview{}, err
	}
	defer release()
	if h.runs.Blocked(pluginID) {
		return sdkaction.Preview{}, unavailableAction()
	}
	action, cleanup, err := h.resolve(ctx, pluginID, input, new(false))
	if err != nil {
		return sdkaction.Preview{}, err
	}
	defer cleanup()
	return h.previewResolved(action.Context, pluginID, &action)
}

type preparedActionPreviewer interface {
	PreviewActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (sdkaction.Preview, error)
}

// previewResolved stays inside the caller's admission and uses its exact
// source, descriptor and catalog pin. Neither dispatch path can call Action.
func (h *Hub) previewResolved(ctx context.Context, pluginID string, action *preparedAction) (sdkaction.Preview, error) {
	provider, ok := action.source.Provider.(resourcev2.ActionPreviewer)
	if !ok || !action.ActionPreview || action.Request.ExpectedDescriptor.Preview != sdkaction.PreviewDryRun {
		return sdkaction.Preview{}, actionRegistryUnsupported()
	}
	prepared, remote := provider.(preparedActionPreviewer)
	if remote && !action.PreparedActions {
		return sdkaction.Preview{}, actionRegistryUnsupported()
	}
	ctx, cancel := context.WithTimeout(ctx, min(actionPreviewDeadline, action.deadline()))
	defer cancel()
	// The SDK server enforces the pin on the wire. For an ordinary native
	// provider, validateActionDispatch rechecks its local declaration here.
	if err := h.validateActionDispatch(ctx, pluginID, *action, remote); err != nil {
		return sdkaction.Preview{}, err
	}
	sensitive := action.Type.History != nil && action.Type.History.Sensitive
	var preview sdkaction.Preview
	var err error
	if remote {
		preview, err = prepared.PreviewActionPrepared(ctx, action.Request, action.Type)
	} else {
		preview, err = provider.PreviewAction(ctx, action.Request)
	}
	if resourcev2.ErrorCode(err) == actionResetRequired {
		action.Invalidate()
	}
	if verifyErr := action.Verify(ctx); verifyErr != nil {
		return sdkaction.Preview{}, verifyErr
	}
	if err != nil {
		return sdkaction.Preview{}, err
	}
	if err = invocation.Recheck(ctx); err != nil {
		return sdkaction.Preview{}, err
	}
	if err = action.observation.checkAgainst(action.observation, action.Request.Action); err != nil {
		return sdkaction.Preview{}, err
	}
	return redactPreview(preview, sensitive)
}

// Bound the provider's answer before touching its text, then validate the
// host's own copy too: a replacement can grow a string or invalidate JSON.
func redactPreview(preview sdkaction.Preview, sensitive bool) (sdkaction.Preview, error) {
	if err := resourcev2.ValidateActionPreview(preview); err != nil {
		return sdkaction.Preview{}, err
	}
	preview.Changes = slices.Clone(preview.Changes)
	for i := range preview.Changes {
		c := &preview.Changes[i]
		c.Path = agentout.Redact(c.Path)
		c.Op = sdkaction.ChangeOp(agentout.Redact(string(c.Op)))
		if sensitive {
			c.Before, c.After = "", ""
		} else {
			c.Before, c.After = agentout.Redact(c.Before), agentout.Redact(c.After)
		}
	}
	preview.Warnings = slices.Clone(preview.Warnings)
	preview.Blockers = slices.Clone(preview.Blockers)
	for _, texts := range [][]string{preview.Warnings, preview.Blockers} {
		for i := range texts {
			texts[i] = agentout.Redact(texts[i])
		}
	}
	if sensitive {
		preview.Warnings = append(preview.Warnings, "Values are withheld for this sensitive resource type.")
	}
	if err := resourcev2.ValidateActionPreview(preview); err != nil {
		return sdkaction.Preview{}, err
	}
	return preview, nil
}
