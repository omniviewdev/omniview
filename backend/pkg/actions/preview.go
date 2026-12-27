package actions

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const actionPreviewDeadline = 30 * time.Second

// Preview asks what a finite action would change. It is a native call, not a
// run: no approval, operation ID, activity, journal entry or stream handle.
// Blockers are part of the answer, not a failure to obtain it. Bind the
// observation to a later run with WithActionObservation to require the same
// advertisement, target and parameters before asking for consent.
func (h *Hub) Preview(ctx context.Context, pluginID string, input resourcev2.ActionRequest) (sdkaction.Preview, ActionObservation, error) {
	ctx, span := h.startPreview(ctx)
	target, err := RunTarget(pluginID, input)
	if err == nil {
		ctx, err = h.host.Admit(ctx, "resource.ActionPreview", target)
	}
	defer func() { endActionStage(span, err) }()
	if err != nil {
		return sdkaction.Preview{}, ActionObservation{}, err
	}
	preview, observation, err := h.previewAdmitted(ctx, pluginID, input)
	h.host.Finish(ctx, &err)
	if err != nil {
		if OutcomeUnknown(err) {
			err = previewObservationLost(ctx, err)
		}
		return sdkaction.Preview{}, ActionObservation{}, err
	}
	return preview, observation, nil
}

func previewObservationLost(ctx context.Context, err error) error {
	request, _ := invocation.FromContext(ctx)
	problem := actionObservationLostEvent(request.ID()).Error
	problem.Err = err
	return problem
}

func lostPreviewReply(err error) bool {
	return err != nil && OutcomeUnknown(err) && unexpectedPreviewResult(err)
}

// ObservationLost is the refusal of a run whose outcome the host can no longer see, in the host's words: what it was
// asked to do may have been done.
func ObservationLost() *apperror.AppError {
	problem := actionObservationLostEvent("").Error
	problem.Detail = uncertainAction
	return problem
}

// Window previews have the same per-owner bound as runs but never allocate a
// run or retain a handle. Automations still share their grant's run budget.
func (r *Runs) reservePreview(ctx context.Context) (func(), error) {
	request, _ := invocation.FromContext(ctx)
	owner := request.Principal()
	if owner.Kind() != invocation.KindWindow {
		return r.reserveGrant(ctx)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.previews[owner] >= actionRealmQuota {
		return nil, tooManyActions()
	}
	r.previews[owner]++
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.previews[owner]--
		if r.previews[owner] == 0 {
			delete(r.previews, owner)
		}
	}, nil
}

func (h *Hub) previewAdmitted(ctx context.Context, pluginID string, input resourcev2.ActionRequest) (sdkaction.Preview, ActionObservation, error) {
	if err := requireRuledCaller(ctx); err != nil {
		return sdkaction.Preview{}, ActionObservation{}, err
	}
	release, err := h.runs.reservePreview(ctx)
	if err != nil {
		return sdkaction.Preview{}, ActionObservation{}, err
	}
	defer release()
	if h.runs.Blocked(pluginID) {
		return sdkaction.Preview{}, ActionObservation{}, unavailableAction()
	}
	action, cleanup, err := h.resolve(ctx, pluginID, input, new(false))
	if err != nil {
		return sdkaction.Preview{}, ActionObservation{}, err
	}
	defer cleanup()
	return h.previewResolved(action.Context, pluginID, &action)
}

type preparedActionPreviewer interface {
	PreviewActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (sdkaction.Preview, error)
}

// pluginDryRunError is a dry run that the plugin refused or failed: its sentence is the plugin's, not the host's.
type pluginDryRunError struct{ error }

func (f pluginDryRunError) Unwrap() error { return f.error }

// previewResolved stays inside the caller's admission and uses its exact
// source, descriptor and catalog pin. Neither dispatch path can call Action.
func (h *Hub) previewResolved(ctx context.Context, pluginID string, action *preparedAction) (sdkaction.Preview, ActionObservation, error) {
	provider, ok := action.source.Provider.(preparedActionPreviewer)
	if !ok || !action.ActionPreview || action.Request.ExpectedDescriptor.Preview != sdkaction.PreviewDryRun {
		return sdkaction.Preview{}, ActionObservation{}, actionRegistryUnsupported()
	}
	ctx, cancel := context.WithTimeout(ctx, min(actionPreviewDeadline, action.deadline()))
	defer cancel()
	// The SDK server enforces the pin on the wire.
	if err := h.validateActionDispatch(ctx, pluginID, *action, false); err != nil {
		return sdkaction.Preview{}, ActionObservation{}, err
	}
	observation := action.observation
	hash, err := h.registry.previewRequestHash(action.Request)
	if err != nil {
		return sdkaction.Preview{}, ActionObservation{}, err
	}
	observation.requestHash = hash
	sensitive := action.Type.History != nil && action.Type.History.Sensitive
	// Asked before the dry run, so that what judges it can be read beside it. A sensitive type tells no value anyway.
	var withholds func(sdkaction.Preview) []bool
	if !sensitive {
		if withholds, err = h.host.PreviewWithholds(ctx, pluginID, action.Request, action.Type); err != nil {
			return sdkaction.Preview{}, ActionObservation{}, err
		}
	}
	// After consent the host may already have allocated the write's cancellation
	// ID. Neither dry run is that operation; send the very same input both times.
	input := handedRequest(action.Request)
	input.OperationID = ""
	preview, err := provider.PreviewActionPrepared(ctx, input, action.Type)
	if err != nil && unexpectedPreviewResult(err) {
		h.host.Log(ctx, logging.LevelWarn, "Plugin returned a non-preview result for a dry run; action outcome unknown", logging.String("pluginID", pluginID))
		return sdkaction.Preview{}, ActionObservation{}, MarkOutcomeUnknown(err)
	}
	if resourcev2.ErrorCode(err) == actionResetRequired {
		action.Invalidate()
	}
	if verifyErr := action.Verify(ctx); verifyErr != nil {
		return sdkaction.Preview{}, ActionObservation{}, verifyErr
	}
	if err != nil {
		return sdkaction.Preview{}, ActionObservation{}, pluginDryRunError{err}
	}
	if err = invocation.Recheck(ctx); err != nil {
		return sdkaction.Preview{}, ActionObservation{}, err
	}
	if err = action.observation.checkAgainst(action.observation, action.Request.Action); err != nil {
		return sdkaction.Preview{}, ActionObservation{}, err
	}
	said, listed := preview.Warnings, len(preview.Changes)
	preview, err = redactPreview(preview, sensitive, withholds)
	if err != nil {
		return sdkaction.Preview{}, ActionObservation{}, err
	}
	// Kept as the plugin said them, within the SDK's bounds: the list that is shown may have given a place to the host's notice.
	action.warnings = slices.Clone(said)
	action.shortened = len(preview.Changes) < listed
	return preview, observation, nil
}

// The SDK reports a VALUE in place of preview_json (and any other
// unexpected response arm) as this local decoder failure. A provider's
// INVALID_REQUEST, even with identical text, carries a gRPC status in Err.
func unexpectedPreviewResult(err error) bool {
	var reply *resourcev2.ResourceOperationError
	return errors.As(err, &reply) && reply.Err == nil && reply.Code == "INVALID_REQUEST" && reply.Message == "unexpected response result"
}

// Bound the provider's answer before touching its text, then validate the
// host's own copy too: a replacement can grow a string or invalidate JSON.
func redactPreview(preview sdkaction.Preview, sensitive bool, withholds func(sdkaction.Preview) []bool) (sdkaction.Preview, error) {
	if err := resourcev2.ValidateActionPreview(preview); err != nil {
		return sdkaction.Preview{}, err
	}
	// The revision is opaque and the plugin's: a fix run is held to it as it is, and no window is told it.
	preview.Changes = slices.Clone(preview.Changes)
	notice := ""
	if !sensitive {
		notice = withholdValues(preview, withholds)
	}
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
	switch {
	case sensitive:
		return withSensitiveWarning(preview, "Values are withheld for this sensitive resource type.")
	case notice != "":
		return withSensitiveWarning(preview, notice)
	}
	if err := resourcev2.ValidateActionPreview(preview); err != nil {
		return sdkaction.Preview{}, err
	}
	return preview, nil
}

// withholdValues takes both values out of each change that is withheld, and returns what the preview says of it, or
// nothing where it took none.
func withholdValues(preview sdkaction.Preview, withholds func(sdkaction.Preview) []bool) string {
	if withholds == nil || len(preview.Changes) == 0 {
		return ""
	}
	withheld := withholds(preview)
	notice := "Values that may be secrets are withheld."
	// Without the object nothing was judged: every value is withheld, and no secret is claimed.
	if withheld == nil {
		notice = "Values are withheld: the object could not be read as it was previewed."
	}
	took := false
	for i := range preview.Changes {
		c := &preview.Changes[i]
		if (withheld == nil || withheld[i]) && (c.Before != "" || c.After != "") {
			c.Before, c.After, took = "", "", true
		}
	}
	if !took {
		return ""
	}
	return notice
}

// Keep the host notice inside both SDK budgets. Drop trailing warnings first.
// Escaped paths alone can fill the byte budget. Never remove a blocker.
func withSensitiveWarning(preview sdkaction.Preview, notice string) (sdkaction.Preview, error) {
	n := len(preview.Warnings)
	keep := min(n, sdkaction.MaxPreviewWarnings-1)
	preview.Warnings = append(preview.Warnings[:keep], notice)
	if keep < n {
		preview.Warnings[keep] = notice + " Some warnings were omitted."
	}
	for {
		err := resourcev2.ValidateActionPreview(preview)
		if err == nil {
			return preview, nil
		}
		switch {
		case !errors.Is(err, sdkaction.ErrLimit):
			return sdkaction.Preview{}, err
		case keep > 0:
			keep--
			preview.Warnings = preview.Warnings[:keep+1]
			preview.Warnings[keep] = notice + " Some warnings were omitted."
		case len(preview.Changes) > 0:
			preview.Changes = preview.Changes[:len(preview.Changes)-1]
			preview.Warnings[0] = notice + " Some changes were omitted."
			if n > 0 {
				preview.Warnings[0] = notice + " Some warnings and changes were omitted."
			}
		default:
			return sdkaction.Preview{}, err
		}
	}
}
