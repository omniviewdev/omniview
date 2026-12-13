package actions

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/registry"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const hostActionPrefix = "@host/"

// DeleteActionID belongs to the host, never to a provider action handler.
const DeleteActionID = hostActionPrefix + "delete"

func reservedHostActionID(id string) bool { return strings.HasPrefix(id, hostActionPrefix) }

const (
	deleteAccepted  = "accepted"
	deleteFailed    = "failed"
	deleteUncertain = "uncertain"
	deleteSkipped   = "skipped"
)

// DeleteBatchRequest carries exact targets for one route. It cannot supply
// consent, presentation, arbitrary mutation input, or an activity parent.
type DeleteBatchRequest struct {
	Route   resourcev2.AccessRoute `json:"route"`
	Targets []DeleteBatchTarget    `json:"targets"`
	Token   string                 `json:"token"`
}

type DeleteBatchTarget struct {
	Reference        resourcev2.ResourceReference `json:"reference"`
	ExpectedRevision *string                      `json:"expectedRevision,omitempty"`
}

// UnmarshalJSON refuses case aliases and explicit null preconditions.
func (t *DeleteBatchTarget) UnmarshalJSON(data []byte) error {
	if err := resourcev2.ValidateJSON(data); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return invalidDelete("Invalid deletion target.")
	}
	reference, ok := fields["reference"]
	if !ok {
		return invalidDelete("A deletion target must supply a reference.")
	}
	var result DeleteBatchTarget
	if err := json.Unmarshal(reference, &result.Reference); err != nil {
		return err
	}
	if revision, ok := fields["expectedRevision"]; ok {
		if err := json.Unmarshal(revision, &result.ExpectedRevision); err != nil || result.ExpectedRevision == nil {
			return invalidDelete("Invalid deletion revision.")
		}
		delete(fields, "expectedRevision")
	}
	if len(fields) != 1 {
		return invalidDelete("Unknown deletion target field.")
	}
	*t = result
	return nil
}

type DeleteBatchOutcome struct {
	Target    DeleteBatchTarget             `json:"target"`
	Status    string                        `json:"status"`
	Reference *resourcev2.ResourceReference `json:"reference,omitempty"`
	Error     *apperror.AppError            `json:"error,omitempty"`
}

type DeleteBatchResult struct {
	Record   sdkactivity.Record   `json:"record"`
	Outcomes []DeleteBatchOutcome `json:"outcomes"`
}

// DeleteEvidence is a bounded provider observation. Absence makes no claim
// about dependents, finalizers, or actual propagation policy.
type DeleteEvidence struct {
	Propagation string                         `json:"propagation,omitempty"`
	Finalizers  []string                       `json:"finalizers,omitempty"`
	Dependents  []resourcev2.ResourceReference `json:"dependents,omitempty"`
	Warnings    []string                       `json:"warnings,omitempty"`
}

// NativeDeletePlan is assembled by the resource controller, not decoded from a
// window. Dispatch calls its single-use gate with the final source fence before
// sending the exact mutation. Release drops the captured acquisition.
type NativeDeletePlan struct {
	Lifetime   context.Context
	Generation string
	Digest     string
	Revision   uint64
	Evidence   []*DeleteEvidence
	Recheck    func(context.Context) error
	Dispatch   func(context.Context, resourcev2.MutationRequest, DeleteDispatchGate) (resourcev2.ResourceReference, error)
	Release    func()
}

// DeleteDispatchGate consumes one private child approval. The resource source
// fence runs after final authorization and quota reservation, before dispatch.
type DeleteDispatchGate func(context.Context, func() error) error

type deleteApprovalTarget struct {
	DeleteBatchTarget
	Evidence *DeleteEvidence `json:"evidence,omitempty"`
}

type deleteApprovalArguments struct {
	Route   resourcev2.AccessRoute `json:"route"`
	Input   resourcev2.Value       `json:"input"`
	Targets []deleteApprovalTarget `json:"targets"`
}

func invalidDelete(message string) error {
	return resourcev2.NewError("INVALID_REQUEST", message)
}

func ownDeleteBatch(input DeleteBatchRequest) ([]resourcev2.MutationRequest, error) {
	if len(input.Targets) == 0 || len(input.Targets) > maxBulkTargets {
		return nil, invalidDelete("Select between 1 and 50 resources to delete.")
	}
	requests := make([]resourcev2.MutationRequest, len(input.Targets))
	seen := make(map[string]struct{}, len(input.Targets))
	first := input.Targets[0].Reference.Address
	for i, target := range input.Targets {
		address := target.Reference.Address
		if address.Provider != first.Provider || address.Authority != first.Authority || address.Type != first.Type {
			return nil, invalidDelete("All deletion targets must share a provider, authority, and resource type.")
		}
		if target.Reference.Incarnation == nil || target.ExpectedRevision == nil {
			return nil, invalidDelete("Deletion requires an exact incarnation and source revision for each target.")
		}
		var options resourcev2.Value
		options.Kind = "null"
		request := resourcev2.MutationRequest{Route: input.Route, Reference: target.Reference, Operation: "delete", Input: options, ExpectedRevision: target.ExpectedRevision}
		if err := resourcev2.ValidateMutationRequest(request); err != nil {
			return nil, err
		}
		key, err := registry.CanonicalAddressKey(address)
		if err != nil {
			return nil, err
		}
		if _, exists := seen[key]; exists {
			return nil, invalidDelete("Deletion targets must have distinct resource addresses.")
		}
		seen[key] = struct{}{}
		requests[i] = ownDelete(request)
	}
	return requests, nil
}

// RunNativeDeleteBatch runs the reserved destructive builtin for an admitted
// window. Ordinary provider action lanes cannot approve or dispatch it.
func (h *Hub) RunNativeDeleteBatch(ctx context.Context, pluginID string, input DeleteBatchRequest, prepare func(context.Context, []resourcev2.MutationRequest) (NativeDeletePlan, error)) (result DeleteBatchResult, retErr error) {
	ctx, end := startOperation(ctx, "resource.Mutate", attribute.String("plugin_id", pluginID))
	defer end(&retErr)
	defer func() {
		if retErr != nil {
			// Only failures before the dispatch loop escape as lane errors.
			request, _ := invocation.FromContext(ctx)
			problem := apperror.ForResource(retErr, request.ID())
			problem.NotDispatched = true
			retErr = problem
		}
	}()

	token, err := parseDeleteToken(input.Token)
	if err != nil {
		return result, err
	}
	requests, err := ownDeleteBatch(input)
	if err != nil {
		return result, err
	}
	first := requests[0]
	firstTarget := referenceTarget(pluginID, first.Route, first.Reference)
	firstTarget.Action = first.Operation
	ctx, err = h.host.Admit(ctx, "resource.Mutate", firstTarget)
	if err != nil {
		return result, err
	}
	if !humanInvocation(ctx) {
		return result, resourcev2.NewError("FORBIDDEN", "Deletion requires an admitted window.")
	}
	if h.runs.Blocked(pluginID) {
		return result, unavailableAction()
	}
	caller, _ := invocation.FromContext(ctx)
	ctx, cancel := context.WithTimeout(ctx, actionExecutionDeadline)
	defer cancel()
	key := deleteFlightKey{owner: caller.Principal(), plugin: pluginID, token: token}
	if err = h.deletions.begin(key, cancel); err != nil {
		return result, err
	}
	defer h.deletions.finish(key)
	stopWindow := watchCancellation(caller.Principal().WindowLifetime(), cancel)
	defer stopWindow()
	if err = invocation.Recheck(ctx); err != nil {
		return result, err
	}

	plan, err := prepare(ctx, requests)
	if err != nil {
		return result, err
	}
	defer plan.Release()
	confirmation, records, err := deleteBatchConfirmation(firstTarget, plan, requests)
	if err != nil {
		return result, err
	}
	parent, children, approval, err := h.confirmBatch(ctx, plan.Lifetime, confirmation, records, nil)
	if err != nil {
		if parent != nil {
			result.Record = parent.Current()
		}
		return result, err
	}
	defer approval.end()
	var runCtx context.Context
	if err = plan.Recheck(approval.ctx); err == nil {
		runCtx, err = approval.commit()
	}
	if err == nil {
		err = h.deletions.commit(ctx, key)
	}
	if err != nil {
		finishBatchRefusal(approval.ctx, parent, children, err)
		result.Record = parent.Current()
		return result, err
	}
	return h.runNativeDeleteChildren(runCtx, approval, plan, requests, parent, children), nil
}

func (h *Hub) runNativeDeleteChildren(ctx context.Context, approval *batchApproval, plan NativeDeletePlan, requests []resourcev2.MutationRequest, parent Recording, children []Recording) DeleteBatchResult {
	ctx, stop := context.WithTimeout(ctx, actionExecutionDeadline)
	defer stop()
	recordActionSnapshot(parent, ActionSnapshot{
		Sequence: 1, Event: ActionEventDTO{Type: sdkaction.EventReady, Data: nil, Error: nil, Activity: nil},
		Terminal: false, ResultUnavailable: false,
	})
	outcomes := make([]DeleteBatchOutcome, len(requests))
	var tally batchTally
	for i, request := range requests {
		outcome, snapshot := h.runNativeDeleteChild(ctx, approval, plan, request, stop)
		outcomes[i] = outcome
		switch outcome.Status {
		case deleteAccepted:
			tally.succeeded++
		case deleteUncertain:
			tally.unknown++
		case deleteSkipped:
			tally.skipped++
			markBatchSkipped(children[i])
			continue
		case deleteFailed:
			if outcome.Error.Code == "FORBIDDEN" {
				tally.denied++
			} else {
				tally.failed++
			}
		}
		recordDeleteChild(children[i], outcome, snapshot)
	}
	tally.finish(parent, parent.Current().Presentation.Title)
	return DeleteBatchResult{Record: parent.Current(), Outcomes: outcomes}
}

func recordDeleteChild(child Recording, outcome DeleteBatchOutcome, snapshot ActionSnapshot) {
	if problem := outcome.Error; problem != nil {
		presentation := child.Current().Presentation
		presentation.Message = problem.Detail
		if outcome.Status == deleteUncertain {
			presentation.Message = "Deletion outcome is unknown. " + presentation.Message
		}
		if problem.RequestID != "" {
			presentation.Message += " Request ID: " + problem.RequestID + "."
		}
		snapshot.Event.Activity = &presentation
		snapshot.Event.Error = nil
		if problem.NotDispatched && problem.Code == "FORBIDDEN" {
			if native, ok := child.(*nativeRecording); ok {
				native.mu.Lock()
				unavailable, err := native.finish(sdkaction.OutcomeDenied, &presentation)
				native.mu.Unlock()
				native.reportError(err, unavailable)
				return
			}
		}
	}
	recordActionSnapshot(child, snapshot)
}

func deleteBatchConfirmation(target invocation.Target, plan NativeDeletePlan, requests []resourcev2.MutationRequest) (Confirmation, []resourcev2.ActionRequest, error) {
	first := requests[0]
	text := sdkaction.Confirmation{Title: "Delete resource", Message: "Deleting this resource cannot be undone. Acceptance does not mean removal is complete.", Label: "Delete"}
	incarnation := first.Reference.Incarnation
	if len(requests) > 1 {
		target.Object, target.Scope, incarnation = "", nil, nil
		text.Title = "Delete resources"
		text.Message = "Deleting these resources cannot be undone. Acceptance does not mean all resources are removed."
	}
	target.Action = DeleteActionID
	args := deleteApprovalArguments{Route: first.Route, Input: first.Input, Targets: make([]deleteApprovalTarget, len(requests))}
	records := make([]resourcev2.ActionRequest, len(requests))
	for i, request := range requests {
		args.Targets[i] = deleteApprovalTarget{DeleteBatchTarget: DeleteBatchTarget{Reference: request.Reference, ExpectedRevision: request.ExpectedRevision}, Evidence: plan.Evidence[i]}
		records[i] = resourcev2.ActionRequest{
			Route: request.Route, Reference: request.Reference, TypeTarget: nil, Action: DeleteActionID,
			Input: request.Input, ExpectedDescriptor: nil, OperationID: "",
		}
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		return Confirmation{}, nil, invalidDelete("Deletion arguments cannot be confirmed.")
	}
	if err := resourcev2.ValidateJSON(encoded); err != nil {
		return Confirmation{}, nil, err
	}
	confirmation := humanConfirmation(target, plan.Generation, plan.Digest, string(encoded), plan.Revision, sdkaction.EffectDestructive, text, incarnation)
	confirmation.Stage = "resource-delete"
	return confirmation, records, nil
}

func (h *Hub) runNativeDeleteChild(ctx context.Context, approval *batchApproval, plan NativeDeletePlan, request resourcev2.MutationRequest, cancel context.CancelFunc) (DeleteBatchOutcome, ActionSnapshot) {
	outcome := DeleteBatchOutcome{
		Target: DeleteBatchTarget{Reference: request.Reference, ExpectedRevision: request.ExpectedRevision},
		Status: deleteFailed, Reference: nil, Error: nil,
	}
	admitted, _ := invocation.FromContext(ctx)
	var reserved *actionReservation
	defer func() {
		if reserved != nil {
			h.runs.release(reserved)
		}
	}()
	var attempted, sent bool
	commit := func(child context.Context, fence func() error) error {
		if attempted {
			return resourcev2.NewError("FORBIDDEN", "The deletion approval has already been consumed.")
		}
		attempted = true
		admitted, _ = invocation.FromContext(child)
		if err := approval.check(child); err != nil {
			return err
		}
		target := admitted.Target()
		exact := referenceTarget(target.Provider, request.Route, request.Reference)
		if admitted.Operation() != "resource.Mutate" || target.Action != request.Operation || target.Object != exact.Object ||
			target.Scope["resource-scope"] != exact.Scope["resource-scope"] || target.Scope[invocationAuthority] != exact.Scope[invocationAuthority] {
			return resourcev2.NewError("FORBIDDEN", "The approval does not cover this deletion target.")
		}
		var err error
		reserved, err = h.runs.reserve(admitted, cancel)
		if err != nil {
			return err
		}
		if err := fence(); err != nil {
			return err
		}
		if err := child.Err(); err != nil {
			return err
		}
		sent = true
		return nil
	}
	var reference resourcev2.ResourceReference
	err := ctx.Err()
	if err == nil {
		reference, err = plan.Dispatch(ctx, request, commit)
	}
	var event ActionEventDTO
	requestID := admitted.ID()
	if problem, ok := err.(*apperror.AppError); ok && problem.RequestID != "" {
		// The native adapter normalizes its errors before returning. Its
		// request ID is available even when the child never reaches the gate.
		requestID = problem.RequestID
	}
	switch {
	case err == nil && sent:
		outcome.Status, outcome.Reference = deleteAccepted, &reference
		event = ActionEventDTO{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
	case sent:
		outcome.Status = deleteUncertain
		outcome.Error = apperror.ForResource(err, requestID)
		event = ActionEventDTO{Type: sdkaction.EventUnknown, Data: nil, Error: nil, Activity: nil}
	default:
		if err == nil {
			err = unavailableAction()
		}
		outcome.Error = apperror.ForResource(err, requestID)
		outcome.Error.NotDispatched = true
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			outcome.Status = deleteSkipped
			event = cancelledActionEvent()
		} else {
			event = ActionEventDTO{Type: sdkaction.EventError, Data: nil, Error: nil, Activity: nil}
		}
	}
	return outcome, ActionSnapshot{Sequence: 1, Event: event, Terminal: true, ResultUnavailable: false}
}
