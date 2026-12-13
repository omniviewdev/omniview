package actions

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourceregistry "github.com/omniviewdev/omniview/backend/pkg/plugin/resource/registry"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const maxBulkTargets = 50

// BulkRequest names one homogeneous set of advertised instance mutations.
type BulkRequest struct {
	Requests []resourcev2.ActionRequest `json:"requests"`
}

// RunBulk returns the aggregate activity after consent and dispatch admission.
// The accepted batch owns its observation and records each child's terminal outcome.
func (h *Hub) RunBulk(ctx context.Context, pluginID string, input BulkRequest) (_ sdkactivity.Record, retErr error) {
	requests, digest, err := ownBulkRequests(ctx, input.Requests)
	if err != nil {
		return sdkactivity.Record{}, apperror.ForResource(err, "")
	}
	first := requests[0]
	group := invocation.Target{
		Provider: pluginID, Connection: first.Route.Connection, ResourceType: first.Reference.Address.Type,
		Object: "", Action: first.Action, Scope: nil,
	}
	ctx, diagnostic := h.startActionDiagnostic(ctx, "resource.Action.Bulk", group)
	admitted := ctx
	defer func() {
		if retErr != nil {
			h.host.Finish(admitted, &retErr)
		}
		diagnostic.finish(ctx, "admission", retErr)
	}()

	admitted, pin, err := h.checkBulkSet(ctx, pluginID, requests, ActionObservation{})
	if err != nil {
		return sdkactivity.Record{}, err
	}
	confirmation, err := bulkConfirmation(group, pin.key.stamp, digest, requests)
	if err != nil {
		return sdkactivity.Record{}, err
	}
	parent, children, approval, err := h.confirmBatch(admitted, pin.key.stamp.Generation, confirmation, requests, nil)
	if err != nil {
		if parent == nil {
			return sdkactivity.Record{}, err
		}
		return parent.Current(), err
	}

	// The original window owns the entire question until every target passes
	// post-consent validation. No transport detachment is possible before this gate.
	_, _, err = h.checkBulkSet(approval.ctx, pluginID, requests, pin)
	var runCtx context.Context
	if err == nil {
		runCtx, err = approval.commit()
	}
	if err != nil {
		finishBatchRefusal(approval.ctx, parent, children, err)
		approval.end()
		return parent.Current(), err
	}

	parent.Observe(ActionSnapshot{
		Sequence: 1, Event: ActionEventDTO{Type: sdkaction.EventReady, Data: nil, Error: nil, Activity: nil},
		Terminal: false, ResultUnavailable: false,
	})
	accepted := parent.Current()
	go h.runBulkChildren(runCtx, pluginID, requests, pin, approval, parent, children, accepted.Presentation.Title)
	return accepted, nil
}

func ownBulkRequests(ctx context.Context, input []resourcev2.ActionRequest) ([]resourcev2.ActionRequest, string, error) {
	if len(input) == 0 || len(input) > maxBulkTargets {
		return nil, "", resourcev2.NewError("INVALID_REQUEST", "Select between 1 and 50 distinct resources for a batch action.")
	}
	owned := make([]resourcev2.ActionRequest, len(input))
	seen := make(map[string]struct{}, len(input))
	var commonInput []byte
	var commonDigest string
	for i, request := range input {
		descriptor := request.ExpectedDescriptor
		if request.Scope() != sdkaction.ScopeInstance || descriptor == nil || descriptor.ID != request.Action {
			return nil, "", resourcev2.NewError("INVALID_REQUEST", "Bulk actions require an exact advertised instance action for every resource.")
		}
		if err := validateHostActionRequest(ctx, request); err != nil {
			return nil, "", err
		}
		if !descriptor.Bulk || descriptor.Effect != sdkaction.EffectWrite && descriptor.Effect != sdkaction.EffectDestructive {
			return nil, "", resourcev2.NewError("UNSUPPORTED", "This action is not advertised as a bulk mutation.")
		}
		digest, err := sdkaction.DescriptorDigest(*descriptor)
		if err != nil {
			return nil, "", resourcev2.NewError("INVALID_REQUEST", "The action descriptor cannot be pinned.")
		}
		arguments, err := request.Input.MarshalJSON()
		if err != nil {
			return nil, "", err
		}
		address := request.Reference.Address
		if i == 0 {
			commonInput, commonDigest = arguments, digest
			owned[0] = ownActionRequest(request)
		} else {
			common := owned[0]
			first := common.Reference.Address
			if request.Route != common.Route || address.Provider != first.Provider || address.Type != first.Type ||
				address.Authority != first.Authority || digest != commonDigest || !bytes.Equal(arguments, commonInput) {
				return nil, "", resourcev2.NewError("INVALID_REQUEST", "Batch targets must share a route, resource type, authority, action, and input.")
			}
			common.Reference = request.Reference
			common.Reference.Address.Scope = slices.Clone(address.Scope)
			if incarnation := request.Reference.Incarnation; incarnation != nil {
				common.Reference.Incarnation = new(*incarnation)
			}
			owned[i] = common
		}
		key, err := resourceregistry.CanonicalAddressKey(address)
		if err != nil {
			return nil, "", err
		}
		if _, duplicate := seen[key]; duplicate {
			return nil, "", resourcev2.NewError("INVALID_REQUEST", "The batch contains the same resource address more than once.")
		}
		seen[key] = struct{}{}
	}
	return owned, commonDigest, nil
}

type batchConsentTarget struct {
	Reference resourcev2.ResourceReference `json:"reference"`
}

type batchConsentArguments struct {
	Route   resourcev2.AccessRoute `json:"route"`
	Input   resourcev2.Value       `json:"input"`
	Targets []batchConsentTarget   `json:"targets"`
}

func bulkConfirmation(group invocation.Target, stamp Stamp, digest string, requests []resourcev2.ActionRequest) (Confirmation, error) {
	first := requests[0]
	targets := make([]batchConsentTarget, len(requests))
	for i, request := range requests {
		targets[i] = batchConsentTarget{Reference: request.Reference}
	}
	arguments, err := json.Marshal(batchConsentArguments{Route: first.Route, Input: first.Input, Targets: targets})
	if err != nil {
		return Confirmation{}, resourcev2.NewError("INVALID_REQUEST", "The batch arguments cannot be confirmed.")
	}
	descriptor := first.ExpectedDescriptor
	text := sdkaction.Confirmation{Title: descriptor.Label, Message: descriptor.Description, Label: "Continue"}
	if descriptor.Confirmation != nil {
		text = *descriptor.Confirmation
		name := first.Reference.Address.ID
		if len(requests) > 1 {
			name = fmt.Sprintf("(%d selected)", len(requests))
		}
		text.Title = strings.ReplaceAll(text.Title, "{name}", name)
		text.Message = strings.ReplaceAll(text.Message, "{name}", name)
	}
	generation, _ := stamp.Generation.Value(providerGenerationKey{}).(string)
	confirmation := humanConfirmation(group, generation, digest, string(arguments), stamp.Changes, descriptor.Effect, text, nil)
	confirmation.Stage = "action-batch"
	confirmation.ProviderDeclared = true
	return confirmation, nil
}

func (h *Hub) admitBulkChild(ctx context.Context, pluginID string, input resourcev2.ActionRequest) (context.Context, error) {
	operation := "resource.Action"
	if input.ExpectedDescriptor.Streaming {
		operation = "resource.StreamAction"
	}
	ctx, err := h.host.Admit(ctx, operation, actionTarget(pluginID, input))
	if err != nil {
		return ctx, err
	}
	request, ok := invocation.FromContext(ctx)
	if !ok || !request.OwnedBy(ctx) || request.Principal().Origin() != invocation.TrustedUI {
		return ctx, resourcev2.NewError("FORBIDDEN", "Bulk actions require an admitted native window.")
	}
	return ctx, nil
}

func (h *Hub) checkBulkSet(ctx context.Context, pluginID string, requests []resourcev2.ActionRequest, pin ActionObservation) (context.Context, ActionObservation, error) {
	first := ctx
	approved := pin.registry != nil
	for i, request := range requests {
		admitted, err := h.admitBulkChild(ctx, pluginID, request)
		if err != nil {
			return admitted, ActionObservation{}, err
		}
		if i == 0 {
			first = admitted
		}
		if pin.registry != nil {
			admitted = WithActionObservation(admitted, pin)
		}
		streaming := request.ExpectedDescriptor.Streaming
		action, cleanup, err := h.resolve(admitted, pluginID, request, &streaming)
		if err != nil {
			return admitted, ActionObservation{}, err
		}
		if pin.registry == nil {
			pin = action.observation
		}
		if pin.key.stamp.Generation == nil || action.source.Lifetime != pin.key.stamp.Generation {
			cleanup()
			return admitted, ActionObservation{}, errRegistryChanged
		}
		if approved {
			// The descriptor is common. Refresh its native evidence once here,
			// and independently recheck each target immediately before its send.
			err = h.validateActionDispatch(action.Context, pluginID, action, i != 0)
		} else {
			err = h.checkStart(action.Context, pluginID, action)
		}
		cleanup()
		if err != nil {
			return admitted, ActionObservation{}, err
		}
	}
	return first, pin, nil
}

// A child may dispatch once under the exact invocation issued for its approved
// request. No context value or serialized argument confers this authority.
type bulkChildProof struct {
	approval     *batchApproval
	invocationID string
	expected     resourcev2.ActionRequest
	mu           sync.Mutex
	used         bool
}

func (p *bulkChildProof) consume(ctx context.Context, input resourcev2.ActionRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.approval.checkOwner(ctx); err != nil {
		return err
	}
	request, _ := invocation.FromContext(ctx)
	if request.ID() != p.invocationID || input.Route != p.expected.Route || input.Action != p.expected.Action ||
		!reflect.DeepEqual(input.Reference, p.expected.Reference) || p.used {
		return resourcev2.NewError("FORBIDDEN", "The batch child admission does not match this invocation.")
	}
	p.used = true
	return nil
}

func (p *bulkChildProof) dispatched() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.used
}

func (h *Hub) runBulkChildren(ctx context.Context, pluginID string, requests []resourcev2.ActionRequest, pin ActionObservation, approval *batchApproval, parent Recording, children []Recording, title string) {
	defer approval.end()
	var tally batchTally
	stop := false
	for i, request := range requests {
		child := children[i]
		if stop || ctx.Err() != nil {
			markBatchSkipped(child)
			tally.skipped++
			continue
		}
		snapshot, sent := h.runBulkChild(ctx, pluginID, request, child, pin, approval)
		outcome := snapshotOutcome(snapshot)
		if !sent && snapshot.Event.Error != nil && snapshot.Event.Error.Code == "FORBIDDEN" {
			outcome = sdkaction.OutcomeDenied
		}
		if !sent && outcome == sdkaction.OutcomeCancelled {
			tally.skipped++
		} else {
			tally.add(outcome)
		}
		// A lost reply may still represent running work. Do not start other
		// children or replay the action after losing that observation.
		stop = outcome == sdkaction.OutcomeUnknown || snapshot.Event.Error != nil && snapshot.Event.Error.Code == actionResetRequired
	}
	tally.finish(parent, title)
}

func (h *Hub) runBulkChild(ctx context.Context, pluginID string, input resourcev2.ActionRequest, recording Recording, pin ActionObservation, approval *batchApproval) (terminalSnapshot ActionSnapshot, sent bool) {
	ctx, diagnostic := h.beginActionDiagnostic(ctx, "resource.Action.BulkChild", pluginID, input)
	admitted, err := h.admitBulkChild(ctx, pluginID, input)
	defer func() {
		if err == nil {
			if terminalSnapshot.Event.Error != nil {
				err = terminalSnapshot.Event.Error
			} else if terminalSnapshot.Event.Type == sdkaction.EventCancelled {
				err = context.Canceled
			}
		}
		diagnostic.finish(ctx, "completion", err)
	}()
	if err != nil {
		return finishBulkChildPredispatch(admitted, recording, err), false
	}
	streaming := input.ExpectedDescriptor.Streaming
	action, cleanup, err := h.resolve(WithActionObservation(admitted, pin), pluginID, input, &streaming)
	if err != nil {
		return finishBulkChildPredispatch(admitted, recording, err), false
	}
	defer cleanup()
	request, _ := invocation.FromContext(admitted)
	proof := &bulkChildProof{approval: approval, invocationID: request.ID(), expected: input, mu: sync.Mutex{}, used: false}
	if action.ActionCancellation {
		action.Request.OperationID = recording.ID()
	}
	terminal := make(chan ActionSnapshot, 1)
	var delivered sync.Once
	observe := func(snapshot ActionSnapshot) {
		if !snapshot.Terminal {
			return
		}
		snapshot.Event.Data = nil
		delivered.Do(func() {
			if !streaming {
				if proof.dispatched() {
					recordActionSnapshot(recording, snapshot)
				} else {
					recordBulkPredispatchSnapshot(recording, snapshot)
				}
			}
			terminal <- snapshot
		})
	}
	if streaming {
		settled := make(chan struct{})
		batch := &bulkStreamAdmission{recording: recording, proof: proof, settled: settled}
		var id string
		id, _, err = h.openStream(action.Context, pluginID, action, nil, "", observe, true, batch)
		if err != nil {
			select {
			case snapshot := <-terminal:
				return snapshot, proof.dispatched()
			default:
				return finishBulkChildPredispatch(admitted, recording, err), false
			}
		}
		stopCancel := context.AfterFunc(action.Context, func() {
			if cancelErr := h.runs.requestCancellation(id); cancelErr != nil {
				diagnostic.record(ctx, "cancel", resourceOutcomeError, cancelErr)
			}
		})
		defer stopCancel()
		snapshot := <-terminal
		<-settled // Allow the next reservation only after the private handle is gone.
		return snapshot, proof.dispatched()
	}
	return h.observeBulkUnary(pluginID, action, recording, request, proof, observe, terminal)
}

func (h *Hub) observeBulkUnary(pluginID string, action preparedAction, recording Recording, request invocation.Request, proof *bulkChildProof, observe func(ActionSnapshot), terminal <-chan ActionSnapshot) (ActionSnapshot, bool) {
	executionCtx, cancel := action.detachedContext()
	defer cancel()
	reservation, err := h.runs.reserve(request, cancel)
	if err != nil {
		return finishBulkChildPredispatch(action.Context, recording, err), false
	}
	defer h.runs.release(reservation)
	if err = h.runs.beginRecord(reservation); err != nil {
		return finishBulkChildPredispatch(action.Context, recording, err), false
	}

	if canceller, ok := action.source.Provider.(resourcev2.ActionCanceller); ok &&
		action.Request.OperationID != "" && action.Request.ExpectedDescriptor.Cancellation == sdkaction.CancellationStop {
		stopNative := requestNativeCancellation(executionCtx, action.source.Lifetime, canceller, action.Request.OperationID, request.ID())
		stop := context.AfterFunc(action.Context, func() {
			if proof.dispatched() {
				if err := stopNative(); err != nil {
					actionDiagnosticFromContext(executionCtx).record(executionCtx, "cancel", resourceOutcomeError, err)
				}
			}
		})
		defer stop()
	}

	// Native cancellation requests a stop without cancelling observation.
	// The hard execution deadline or provider retirement still fences a lost reply.
	go func() { _, _, _ = h.executePreparedAction(executionCtx, pluginID, action, nil, observe, proof) }()
	select {
	case snapshot := <-terminal:
		return snapshot, proof.dispatched()
	case <-executionCtx.Done():
		snapshot := predispatchSnapshot(executionCtx.Err(), request.ID())
		if proof.dispatched() {
			snapshot.Event = actionObservationLostEvent(request.ID())
		}
		observe(snapshot)
		return <-terminal, proof.dispatched()
	}
}

func finishBulkChildPredispatch(ctx context.Context, recording Recording, err error) ActionSnapshot {
	request, _ := invocation.FromContext(ctx)
	snapshot := predispatchSnapshot(err, request.ID())
	recordBulkPredispatchSnapshot(recording, snapshot)
	return snapshot
}

func recordBulkPredispatchSnapshot(recording Recording, snapshot ActionSnapshot) {
	if snapshot.Event.Type == sdkaction.EventCancelled {
		markBatchSkipped(recording)
	} else {
		recordPredispatchSnapshot(recording, snapshot)
	}
}

type batchTally struct {
	succeeded int
	failed    int
	denied    int
	cancelled int
	unknown   int
	skipped   int
}

func (t *batchTally) add(outcome sdkaction.Outcome) {
	switch outcome {
	case sdkaction.OutcomeSucceeded:
		t.succeeded++
	case sdkaction.OutcomeFailed:
		t.failed++
	case sdkaction.OutcomeDenied:
		t.denied++
	case sdkaction.OutcomeCancelled:
		t.cancelled++
	default:
		t.unknown++
	}
}

func (t batchTally) presentation(title string) sdkactivity.Presentation {
	return sdkactivity.Presentation{
		Title: title, Message: fmt.Sprintf("%d succeeded, %d failed, %d denied, %d cancelled, %d unknown, %d skipped.",
			t.succeeded, t.failed, t.denied, t.cancelled, t.unknown, t.skipped),
		Details: "", Progress: nil, Metrics: nil, Actions: nil,
	}
}

func (t batchTally) finish(parent Recording, title string) {
	var event sdkaction.EventType
	switch {
	case t.unknown > 0 && t.succeeded+t.failed+t.denied == 0:
		event = sdkaction.EventUnknown
	case t.failed+t.denied+t.unknown > 0 || t.succeeded > 0 && t.cancelled+t.skipped > 0:
		event = sdkaction.EventError
	case t.cancelled+t.skipped > 0:
		event = sdkaction.EventCancelled
	default:
		event = sdkaction.EventComplete
	}
	presentation := t.presentation(title)
	recordActionSnapshot(parent, ActionSnapshot{
		Sequence: 2, Event: ActionEventDTO{Type: event, Data: nil, Error: nil, Activity: &presentation},
		Terminal: true, ResultUnavailable: false,
	})
}

func markBatchSkipped(child Recording) {
	presentation := child.Current().Presentation
	presentation.Message = "Skipped before dispatch."
	skipBatchRecording(child, presentation)
}

func finishBatchRefusal(ctx context.Context, parent Recording, children []Recording, err error) {
	for _, child := range children {
		markBatchSkipped(child)
	}
	tally := batchTally{succeeded: 0, failed: 0, denied: 0, cancelled: 0, unknown: 0, skipped: len(children)}
	presentation := tally.presentation(parent.Current().Presentation.Title)
	request, _ := invocation.FromContext(ctx)
	snapshot := predispatchSnapshot(err, request.ID())
	snapshot.Event.Activity = &presentation
	recordPredispatchSnapshot(parent, snapshot)
}
