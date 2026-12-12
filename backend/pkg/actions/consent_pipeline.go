package actions

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type providerGenerationKey struct{}

// WithProviderGeneration marks a native provider lifetime with its opaque ID.
func WithProviderGeneration(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, providerGenerationKey{}, id)
}

func humanInvocation(ctx context.Context) bool {
	request, ok := invocation.FromContext(ctx)
	return ok && request.Principal().Origin() == invocation.TrustedUI
}

func watchCancellation(lifetime context.Context, cancel context.CancelFunc) func() bool {
	if lifetime.Err() != nil {
		cancel()
	}
	return context.AfterFunc(lifetime, cancel)
}

// A pending consent owns the cancellation and durable pre-dispatch outcome
// until the native dispatch gate commits it.
type pendingConsent struct {
	hub      *Hub
	lifetime context.Context
	ctx      context.Context
	unlink   func()
	done     sync.Once
}

func (h *Hub) beginConsent(ctx, lifetime context.Context) (*pendingConsent, error) {
	h.consentMu.Lock()
	if err := h.consentLifetime.Err(); err != nil {
		h.consentMu.Unlock()
		return nil, err
	}
	h.pendingConsent.Add(1)
	h.consentMu.Unlock()

	wait, unlink := h.consentContext(ctx, lifetime)
	return &pendingConsent{hub: h, lifetime: lifetime, ctx: wait, unlink: unlink, done: sync.Once{}}, nil
}

func (h *Hub) consentContext(ctx, lifetime context.Context) (context.Context, func()) {
	request, _ := invocation.FromContext(ctx)
	wait, cancel := context.WithCancel(ctx)
	stopLifetime := watchCancellation(lifetime, cancel)
	stopWindow := watchCancellation(request.Principal().WindowLifetime(), cancel)
	stopHub := watchCancellation(h.consentLifetime, cancel)
	return wait, func() {
		stopLifetime()
		stopWindow()
		stopHub()
		cancel()
	}
}

func (p *pendingConsent) end() {
	if p != nil {
		p.done.Do(func() {
			p.unlink()
			p.hub.pendingConsent.Done()
		})
	}
}

// Acknowledging a tracked unary launch ends the request lifetime, but the
// window, provider and controller still own any pre-dispatch validation.
func (p *pendingConsent) detachCaller() error {
	if p == nil {
		return nil
	}
	p.hub.consentMu.Lock()
	defer p.hub.consentMu.Unlock()
	if err := p.hub.consentLifetime.Err(); err != nil {
		return err
	}
	if err := p.ctx.Err(); err != nil {
		return err
	}
	wait, unlink := p.hub.consentContext(context.WithoutCancel(p.ctx), p.lifetime)
	p.unlink()
	p.ctx, p.unlink = wait, unlink
	return wait.Err()
}

func (p *pendingConsent) commit() error {
	if p == nil {
		return nil
	}
	p.hub.consentMu.Lock()
	defer p.hub.consentMu.Unlock()
	if err := p.hub.consentLifetime.Err(); err != nil {
		return err
	}
	if err := p.ctx.Err(); err != nil {
		return err
	}
	p.end()
	return nil
}

func (h *Hub) askHumanConsent(ctx context.Context, confirmation Confirmation) error {
	request, _ := invocation.FromContext(ctx)
	principal := request.Principal()
	confirmation.Origin = string(principal.Origin())
	confirmation.SessionID = principal.Owner()
	confirmation.InvocationID = request.ID()

	approved, reason := h.broker.Ask(ctx, confirmation)
	if err := ctx.Err(); err != nil {
		return err
	}
	if approved {
		return nil
	}
	switch reason {
	case confirmationDenied:
		return resourcev2.NewError("FORBIDDEN", "The request was not approved.")
	case confirmationCancelled:
		return context.Canceled
	case confirmationTimedOut:
		return resourcev2.NewError("TIMEOUT", "The confirmation expired.")
	default:
		return resourcev2.NewError("UNAVAILABLE", "The confirmation window is unavailable.")
	}
}

func humanConfirmation(target invocation.Target, generation, digest, arguments string, revision uint64, effect sdkaction.Effect, text sdkaction.Confirmation, incarnation *string) Confirmation {
	var instance string
	if incarnation != nil {
		instance = *incarnation
	}
	return Confirmation{
		ID: "", MCPName: "", PluginID: target.Provider, PluginName: "", ConnectionID: target.Connection, ConnectionName: "",
		ArgumentsJSON: arguments, RequestedAt: time.Time{}, Origin: "", CredentialID: "", SessionID: "", InvocationID: "",
		Target: target, PolicyRevision: 0, CatalogRevision: revision,
		Title: text.Title, Message: text.Message, Label: text.Label, Effect: string(effect), DescriptorDigest: digest, Generation: generation,
		Stage: "exact", ProviderDeclared: false, Incarnation: instance,
	}
}

type actionConsentArguments struct {
	Reference  *resourcev2.ResourceReference `json:"reference,omitempty"`
	TypeTarget *resourcev2.TypeActionTarget  `json:"typeTarget,omitempty"`
	Input      resourcev2.Value              `json:"input"`
}

func actionConfirmation(action *preparedAction, target invocation.Target, revision uint64) (Confirmation, error) {
	request := &action.Request
	descriptor := request.ExpectedDescriptor
	digest, err := sdkaction.DescriptorDigest(*descriptor)
	if err != nil {
		return Confirmation{}, actionProtocolError("The admitted action cannot be confirmed.")
	}
	display := actionConsentArguments{Reference: nil, TypeTarget: request.TypeTarget, Input: request.Input}
	if descriptor.Scope == sdkaction.ScopeInstance {
		display.Reference = &request.Reference
	}
	arguments, err := json.Marshal(display)
	if err != nil {
		return Confirmation{}, resourcev2.NewError("INVALID_REQUEST", "The action arguments cannot be confirmed.")
	}
	text := sdkaction.Confirmation{Title: descriptor.Label, Message: descriptor.Description, Label: "Continue"}
	if confirmation := descriptor.Confirmation; confirmation != nil {
		text = *confirmation
		text.Title = strings.ReplaceAll(text.Title, "{name}", target.Object)
		text.Message = strings.ReplaceAll(text.Message, "{name}", target.Object)
	}
	generation, _ := action.source.Lifetime.Value(providerGenerationKey{}).(string)
	confirmation := humanConfirmation(target, generation, digest, string(arguments), revision, descriptor.Effect, text, request.Reference.Incarnation)
	confirmation.ProviderDeclared = true
	return confirmation, nil
}

func (h *Hub) admitExecution(lifetime context.Context, plugin string, action *preparedAction, presentation *sdkactivity.Presentation, parentID string, pending *actionReservation) (Recording, error) {
	original := action.Context
	ctx := original
	var err error
	// An external invocation already passed the relay's exact authorization gate.
	// Only native provenance, not a request field, can skip human consent.
	if humanInvocation(ctx) && DescriptorRequiresConfirmation(*action.Request.ExpectedDescriptor) {
		action.consent, err = h.beginConsent(ctx, lifetime)
		if err != nil {
			return nil, err
		}
		ctx = action.consent.ctx
	}
	var recording Recording
	if action.writes() {
		recording, err = h.beginRecording(ctx, plugin, action, presentation, parentID, pending)
		if err != nil {
			action.consent.end()
			return nil, err
		}
	}
	if action.consent == nil {
		return recording, nil
	}
	err = h.approveAction(ctx, plugin, action)
	// Refresh can replace the plan. Execution still owns the original context
	// and catalog pin, not the revocable pre-dispatch approval lifetime.
	action.Context = original
	if err != nil {
		recordPredispatchFailure(ctx, recording, err)
		action.consent.end()
	}
	return recording, err
}

func (h *Hub) approveAction(ctx context.Context, plugin string, action *preparedAction) error {
	stamp, err := sourceStamp(ctx, action.source)
	if err != nil {
		return err
	}
	if err = h.checkStart(ctx, plugin, *action); err != nil {
		return err
	}
	if err = action.observation.checkAgainst(action.observation, action.Request.Action); err != nil {
		return err
	}
	request, _ := invocation.FromContext(ctx)
	confirmation, err := actionConfirmation(action, request.Target(), stamp.Changes)
	if err != nil {
		return err
	}
	if err = h.askHumanConsent(ctx, confirmation); err != nil {
		return err
	}
	if err = invocation.Recheck(ctx); err != nil {
		return err
	}
	return h.refreshApprovedAction(ctx, plugin, action, stamp)
}

func recordPredispatchFailure(ctx context.Context, recording Recording, err error) {
	if recording == nil {
		return
	}
	request, _ := invocation.FromContext(ctx)
	recordPredispatchSnapshot(recording, predispatchSnapshot(err, request.ID()))
}

func predispatchSnapshot(err error, requestID string) ActionSnapshot {
	snapshot := failedActionSnapshot(err, requestID)
	if snapshot.Event.Error.Code == "CANCELLED" {
		snapshot.Event = cancelledActionEvent()
	}
	return snapshot
}

func recordPredispatchSnapshot(recording Recording, snapshot ActionSnapshot) {
	if snapshot.Event.Error != nil && snapshot.Event.Error.Code == "FORBIDDEN" {
		denyRecording(recording)
		return
	}
	recordActionSnapshot(recording, snapshot)
}

func cancelledActionEvent() ActionEventDTO {
	return ActionEventDTO{Type: sdkaction.EventCancelled, Data: nil, Error: nil, Activity: nil}
}

// DeleteConsent retains a pending native deletion and its durable activity.
type DeleteConsent struct {
	pending   *pendingConsent
	recording Recording
}

// Context owns pre-dispatch validation after the user approves the request.
func (c *DeleteConsent) Context() context.Context { return c.pending.ctx }

// Commit transfers the approved operation to native execution. Use the original
// mutation context for dispatch, not the pre-dispatch validation context.
func (c *DeleteConsent) Commit() error { return c.pending.commit() }

// ConfirmDelete owns the exact admitted mutation while a native window asks for
// consent. The caller must finish any returned attempt, including local refusal.
func (h *Hub) ConfirmDelete(ctx, lifetime context.Context, generation, digest string, revision uint64, input resourcev2.MutationRequest) (resourcev2.MutationRequest, *DeleteConsent, error) {
	if !humanInvocation(ctx) {
		return input, nil, resourcev2.NewError("FORBIDDEN", "Human confirmation requires an admitted window.")
	}
	request, _ := invocation.FromContext(ctx)
	target := request.Target()
	if h.recorder == nil {
		return input, nil, missingRecorder()
	}
	if h.runs.Blocked(target.Provider) {
		return input, nil, unavailableAction()
	}
	pending, err := h.beginConsent(ctx, lifetime)
	if err != nil {
		return input, nil, err
	}
	var activity resourcev2.ActionRequest
	activity.Route, activity.Action = input.Route, "Delete resource"
	recording, err := h.recorder.Begin(pending.ctx, target.Provider, activity, nil, "")
	if err != nil {
		pending.end()
		return input, nil, err
	}
	attempt := &DeleteConsent{pending: pending, recording: recording}
	input = ownDelete(input)
	if err = h.askDelete(pending.ctx, input, target, generation, digest, revision); err != nil {
		attempt.Finish(err, false)
		return input, nil, err
	}
	return input, attempt, nil
}

func ownDelete(input resourcev2.MutationRequest) resourcev2.MutationRequest {
	input.Reference.Address.Scope = slices.Clone(input.Reference.Address.Scope)
	if input.Reference.Incarnation != nil {
		input.Reference.Incarnation = new(*input.Reference.Incarnation)
	}
	if input.ExpectedRevision != nil {
		input.ExpectedRevision = new(*input.ExpectedRevision)
	}
	input.Input = ownActionValue(input.Input)
	return input
}

func (h *Hub) askDelete(ctx context.Context, input resourcev2.MutationRequest, target invocation.Target, generation, digest string, revision uint64) error {
	arguments, err := json.Marshal(input)
	if err != nil {
		return resourcev2.NewError("INVALID_REQUEST", "The deletion arguments cannot be confirmed.")
	}
	text := sdkaction.Confirmation{Title: "Delete resource", Message: "This deletes the selected resource.", Label: "Delete"}
	confirmation := humanConfirmation(target, generation, digest, string(arguments), revision, sdkaction.EffectDestructive, text, input.Reference.Incarnation)
	return h.askHumanConsent(ctx, confirmation)
}

// Finish records the outcome before releasing an undispatched consent attempt.
func (c *DeleteConsent) Finish(err error, sent bool) {
	defer c.pending.end()
	ctx := c.pending.ctx
	if !sent {
		recordPredispatchFailure(ctx, c.recording, err)
		return
	}
	event := ActionEventDTO{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
	if err != nil {
		// Mutate does not distinguish a provider failure from a lost reply or
		// from a catalog fence that failed after the native change.
		request, _ := invocation.FromContext(ctx)
		event = unobservedActionEvent(err, request.ID())
	}
	recordActionSnapshot(c.recording, ActionSnapshot{Sequence: 1, Event: event, Terminal: true, ResultUnavailable: false})
}
