package actions

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	maxBulkTargets        = 50
	batchTerminalSequence = 2
	memberWait            = 5 * time.Minute
	actionForbiddenCode   = "FORBIDDEN"
	actionDeclinedCode    = apperror.CodeDeclined
	actionCancelledCode   = "CANCELLED"
)

// deniedBeforeDispatch reports whether a code is a host refusal that left the action undispatched: a refused permission, or the
// person's decline in the confirmation window. Both end the run as denied.
func deniedBeforeDispatch(code string) bool {
	return code == actionForbiddenCode || code == actionDeclinedCode
}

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

	if approved(ctx) {
		if ctx, err = h.admitBulkChild(ctx, pluginID, first); err != nil {
			return sdkactivity.Record{}, err
		}
	}
	ctx, done, err := h.confirmedInDialog(ctx, group, requests)
	if err != nil {
		return sdkactivity.Record{}, err
	}
	defer done()
	var record sdkactivity.Record
	admitted, record, err = h.confirmBulk(ctx, pluginID, group, requests, digest)
	if err != nil && record.ID == "" {
		h.recordUnseenRefusal(ctx, requests, err)
	}
	return record, err
}

// confirmBulk checks a batch, has it confirmed and starts it. The context it answers is the one that was admitted.
func (h *Hub) confirmBulk(ctx context.Context, pluginID string, group invocation.Target, requests []resourcev2.ActionRequest, digest string) (context.Context, sdkactivity.Record, error) {
	first := requests[0]
	var pin bulkPin
	admitted, pin, displayName, release, err := h.checkBulkSet(ctx, pluginID, requests, pin)
	if err != nil {
		return admitted, sdkactivity.Record{}, err
	}
	defer release()
	// Before the batch's question: every armed child is put to the provider in one bounded pass, and a denial of any of
	// them refuses the whole batch. Nobody is asked to confirm a batch that the provider says its credential cannot do.
	if err = h.checkBulkProviderAccess(admitted, pluginID, requests, pin.ActionObservation); err != nil {
		return admitted, sdkactivity.Record{}, err
	}
	var evidence []TargetEvidence
	// Nothing is counted for a yes that stands: the count is a courtesy of a question, and none follows.
	stamp := stampKey(pin.key.stamp, &first)
	if asksDependents(admitted, first.ExpectedDescriptor) && !h.batchYesStands(admitted, stamp, first.ExpectedDescriptor) {
		count := countingContext
		if hasDialog(admitted) {
			count = dialogCountingContext
		}
		counting, stop := count(admitted)
		targets := make([]DependentTarget, len(requests))
		for i := range requests {
			targets[i] = DependentTarget{Route: requests[i].Route, Reference: requests[i].Reference}
		}
		evidence = h.EvidenceEach(counting, pluginID, targets)
		stop()
	}
	confirmation, err := bulkConfirmation(group, pin.key.stamp, digest, displayName, requests, evidence)
	if err != nil {
		return admitted, sdkactivity.Record{}, err
	}
	// Where a rail holds, the batch is asked once, apart; else the window's dialog asks it.
	if hasDialog(admitted) {
		if admitted, err = h.askBatchInDialog(admitted, stamp, first.ExpectedDescriptor, confirmation, evidence); err != nil {
			return admitted, sdkactivity.Record{}, err
		}
		if !approved(admitted) {
			var leave context.CancelFunc
			admitted, leave = followAgain(admitted)
			defer leave()
		}
	}
	parent, children, approval, err := h.confirmBatch(admitted, pin.key.stamp.Generation, confirmation, requests, nil)
	if err != nil {
		if parent == nil {
			return admitted, sdkactivity.Record{}, err
		}
		return admitted, parent.Current(), err
	}

	approval.outliveWindow(requests)
	// Every target passes validation again before the first is sent.
	_, _, _, _, err = h.checkBulkSet(approval.ctx, pluginID, requests, pin)
	var runCtx context.Context
	if err == nil {
		runCtx, err = approval.commit()
	}
	if err != nil {
		finishBatchRefusal(approval.ctx, parent, children, err)
		approval.end()
		return admitted, parent.Current(), err
	}

	parent.Observe(ActionSnapshot{
		Sequence: 1, Event: ActionEventDTO{Type: sdkaction.EventReady, Data: nil, Error: nil, Activity: nil},
		Terminal: false, ResultUnavailable: false,
	})
	accepted := parent.Current()
	go h.runBulkChildren(runCtx, pluginID, requests, pin, approval, parent, children, accepted.Presentation.Title)
	return admitted, accepted, nil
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
		digest, arguments, err := validateBulkMember(ctx, request)
		if err != nil {
			return nil, "", err
		}
		address := request.Reference.Address
		if i == 0 {
			commonInput, commonDigest = arguments, digest
			owned[0] = ownActionRequest(request)
		} else {
			if !sameBulkRouteAndType(owned[0], request) || digest != commonDigest || !bytes.Equal(arguments, commonInput) {
				return nil, "", resourcev2.NewError("INVALID_REQUEST", "Batch targets must share a route, resource type, authority, action, and input.")
			}
			owned[i] = bulkRequestForReference(owned[0], request.Reference)
		}
		key, err := resourcev2.AddressKey(address)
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

func validateBulkMember(ctx context.Context, request resourcev2.ActionRequest) (string, []byte, error) {
	descriptor := request.ExpectedDescriptor
	if request.Scope() != sdkaction.ScopeInstance || descriptor == nil || descriptor.ID != request.Action || reservedActionID(request.Action) {
		return "", nil, resourcev2.NewError("INVALID_REQUEST", "Bulk actions require an exact advertised instance action for every resource.")
	}
	if err := TargetOfRequest("", request).Validate(); err != nil {
		return "", nil, err
	}
	if err := validateHostActionRequest(ctx, request); err != nil {
		return "", nil, err
	}
	if !descriptor.Bulk || descriptor.Effect != sdkaction.EffectWrite && descriptor.Effect != sdkaction.EffectDestructive {
		return "", nil, resourcev2.NewError("UNSUPPORTED", "This action is not advertised as a bulk mutation.")
	}
	digest, err := sdkaction.DescriptorDigest(*descriptor)
	if err != nil {
		return "", nil, resourcev2.NewError("INVALID_REQUEST", "The action descriptor cannot be pinned.")
	}
	arguments, err := request.Input.MarshalJSON()
	return digest, arguments, err
}

func sameBulkRouteAndType(first, next resourcev2.ActionRequest) bool {
	a, b := first.Reference.Address, next.Reference.Address
	return first.Route == next.Route && a.Provider == b.Provider && a.Type == b.Type && a.Authority == b.Authority
}

func bulkRequestForReference(common resourcev2.ActionRequest, reference resourcev2.ResourceReference) resourcev2.ActionRequest {
	reference.Address.Scope = slices.Clone(reference.Address.Scope)
	if incarnation := reference.Incarnation; incarnation != nil {
		reference.Incarnation = new(*incarnation)
	}
	common.Reference = reference
	return common
}

type batchConsentTarget struct {
	Reference resourcev2.ResourceReference `json:"reference"`
	// DependentCounts is what the graph counted of what depends on this target, for a destructive action. It is absent from the target of every other batch.
	DependentCounts *access.DependentCounts `json:"dependentCounts,omitempty"`
	// LinkedEvidence is what keys link to this target, under the same rule.
	LinkedEvidence *access.LinkedEvidence `json:"linkedEvidence,omitempty"`
}

type batchConsentArguments struct {
	Route   resourcev2.AccessRoute `json:"route"`
	Input   resourcev2.Value       `json:"input"`
	Targets []batchConsentTarget   `json:"targets"`
}

func bulkConfirmation(group invocation.Target, stamp Stamp, digest, displayName string, requests []resourcev2.ActionRequest, evidence []TargetEvidence) (access.Confirmation, error) {
	first := requests[0]
	targets := make([]batchConsentTarget, len(requests))
	for i, request := range requests {
		targets[i] = batchConsentTarget{Reference: request.Reference, DependentCounts: nil, LinkedEvidence: nil}
		if evidence != nil {
			targets[i].DependentCounts, targets[i].LinkedEvidence = &evidence[i].Counts, evidence[i].Linked
		}
	}
	arguments, err := json.Marshal(batchConsentArguments{Route: first.Route, Input: first.Input, Targets: targets})
	if err != nil {
		return access.Confirmation{}, resourcev2.NewError("INVALID_REQUEST", "The batch arguments cannot be confirmed.")
	}
	descriptor := first.ExpectedDescriptor
	text := sdkaction.Confirmation{Title: descriptor.Label, Message: descriptor.Description, Label: "Continue"}
	name := first.Reference.Address.ID
	if len(requests) > 1 {
		name = fmt.Sprintf("(%d selected)", len(requests))
	}
	if descriptor.Confirmation != nil {
		text = *descriptor.Confirmation
		text.Message = strings.ReplaceAll(text.Message, namePlaceholder, name)
	}
	generation, _ := stamp.Generation.Value(providerGenerationKey{}).(string)
	confirmation := humanConfirmation(group, generation, digest, string(arguments), stamp.Changes, descriptor.Effect, text, nil)
	confirmation.Stage = "action-batch"
	switch {
	case descriptor.Confirmation == nil:
	case len(requests) > 1: // The count is the host's words and not a value.
		confirmation.Title = strings.ReplaceAll(PlainQuestionTitle(text.Title, descriptor.Label), namePlaceholder, name)
	default:
		SetPlainTitle(&confirmation, text.Title, descriptor.Label, name)
	}
	subject := group
	subject.Object = first.Reference.Address.ID
	confirmation.Subject = resourceSubject(subject, displayName, len(requests))
	confirmation.ProviderDeclared = true
	// Many at once take their count, as the host's own deletes do. Declared by a plugin or not, nobody means that many by a slip.
	if descriptor.Effect == sdkaction.EffectDestructive && len(requests) > manyTargets {
		confirmation.TypedName = strconv.Itoa(len(requests))
	}
	if confirmation.Parameters, err = QuestionParameters(descriptor, first.Input); err != nil {
		return access.Confirmation{}, err
	}
	return confirmation, nil
}

func (h *Hub) admitBulkChild(ctx context.Context, pluginID string, input resourcev2.ActionRequest) (context.Context, error) {
	operation := "resource.Action"
	if input.ExpectedDescriptor.Streaming {
		operation = "resource.StreamAction"
	}
	target, err := RunTarget(pluginID, input)
	if err != nil {
		return ctx, err
	}
	ctx, err = h.admitActionPolicy(ctx, operation, target)
	if err != nil {
		return ctx, err
	}
	request, ok := invocation.FromContext(ctx)
	if !ok || !request.OwnedBy(ctx) || request.Principal().Kind() != invocation.KindWindow {
		return ctx, resourcev2.NewError(actionForbiddenCode, "Bulk actions require an admitted native window.")
	}
	return ctx, nil
}

func (h *Hub) checkBulkSet(ctx context.Context, pluginID string, requests []resourcev2.ActionRequest, pin bulkPin) (_ context.Context, _ bulkPin, _ string, _ func(), retErr error) {
	first := ctx
	var displayName string
	var release func()
	defer func() {
		if retErr != nil && release != nil {
			release()
		}
	}()
	approved := pin.registry != nil
	for i, request := range requests {
		admitted, err := h.admitBulkChild(ctx, pluginID, request)
		if err != nil {
			return admitted, bulkPin{}, "", nil, err
		}
		action, cleanup, err := h.prepareBulkAction(admitted, pluginID, request, pin, func(action preparedAction) error {
			if approved {
				// Refresh the common descriptor once, and recheck each member's own authority.
				return h.validateActionDispatch(action.Context, pluginID, action, i == 0)
			}
			return h.checkStart(action.Context, pluginID, action)
		})
		if err != nil {
			return admitted, bulkPin{}, "", nil, err
		}
		if pin.registry == nil {
			pin = bulkPin{ActionObservation: action.observation, plan: action.Plan}
		}
		if pin.key.stamp.Generation == nil || action.source.Lifetime != pin.key.stamp.Generation {
			cleanup()
			return admitted, bulkPin{}, "", nil, errRegistryChanged
		}
		if i == 0 && !approved {
			// The initial acquisition pins the source for all child recordings
			// without detaching consent from the original caller.
			// It observes no revision of the catalog: each member is held to the one that offers it.
			first, displayName, release = action.source.Context, action.Type.DisplayName, cleanup
		} else {
			cleanup()
		}
	}
	return first, pin, displayName, release, nil
}

// bulkPin is what a batch was shown of its action. The members after the yes are held to it.
type bulkPin struct {
	ActionObservation

	plan Plan
}

type bulkPreparation struct {
	action  preparedAction
	cleanup func()
	err     error
}

func (p bulkPreparation) discard() {
	if p.cleanup != nil {
		p.cleanup()
	}
}

// yesIsFor reports whether the call's yes is to this declaration on this connection, as its question was about.
func yesIsFor(ctx context.Context, stamp string, descriptor *sdkaction.Descriptor) bool {
	asked, _ := ctx.Value(askedStampKey{}).(string)
	return approvedFor(ctx, descriptor) && (asked == "" || asked == stamp)
}

// batchYesStands reports whether a batch came with a yes that no rail takes back: no question follows it.
func (h *Hub) batchYesStands(ctx context.Context, stamp string, descriptor *sdkaction.Descriptor) bool {
	return hasDialog(ctx) && !h.unbacked() && !h.bursting(ctx) && !mustAskApart(descriptor) && yesIsFor(ctx, stamp, descriptor)
}

// askBatchInDialog holds a window's yes to what its dialog was asked about, and answers the call with the question where it has none for that. The context it returns has no yes where the batch is asked
// apart: by a rail, by an action that hands something out, by values the small dialog cannot list whole, or by a burst that another change completed meanwhile.
func (h *Hub) askBatchInDialog(ctx context.Context, stamp string, descriptor *sdkaction.Descriptor, confirmation access.Confirmation, evidence []TargetEvidence) (context.Context, error) {
	apart := context.WithValue(ctx, approvedKey{}, false)
	if _, whole := showable(&confirmation); !whole || h.unbacked() || h.bursting(ctx) || mustAskApart(descriptor) {
		return apart, nil
	}
	if !yesIsFor(ctx, stamp, descriptor) {
		if slot, ok := ctx.Value(questionSlotKey{}).(*questionSlot); ok {
			slot.stamp = stamp
		}
		counts := make([]*access.DependentCounts, len(evidence))
		for i := range evidence {
			counts[i] = &evidence[i].Counts
		}
		confirmation.DependentCounts = totalDependents(counts)
		return ctx, putToWindow(ctx, &confirmation, nil)
	}
	// A batch is one change of the window's burst.
	if h.burst(ctx) {
		return apart, nil
	}
	return ctx, nil
}

// prepareBulkAction resolves one member as the batch was shown it. Where the catalog moved since, the member goes on as it is offered now if its action
// and its type are the same.
func (h *Hub) prepareBulkAction(ctx context.Context, pluginID string, input resourcev2.ActionRequest, pin bulkPin, validate func(preparedAction) error) (preparedAction, func(), error) {
	var action preparedAction
	var cleanup func()
	var changed atomic.Bool
	observed := pin.ActionObservation
	err := LookUntilStill(ctx, func() (bool, error) {
		var err error
		action, cleanup, err = h.prepareBulkMember(ctx, pluginID, input, observed, func(action preparedAction) error {
			if pin.registry != nil && (!samePlan(action.Plan, pin.plan) || !sameSource(pin.key.stamp, action.observation.key.stamp, &input)) {
				changed.Store(true)
				return errRegistryChanged
			}
			return validate(action)
		})
		var unpinned ActionObservation
		observed = unpinned
		return resourcev2.ErrorCode(err) == actionResetRequired && !changed.Load(), err
	})
	return action, cleanup, err
}

// The host takes over a new catalog once for all who read it: the others, such as the next members of a batch, look again when that is done.
const (
	catalogLooks = 5
	catalogWait  = 20 * time.Millisecond
)

// LookUntilStill looks at a catalog, and again a few times for as long as look says that it was moving meanwhile. Then the last answer stands.
func LookUntilStill(ctx context.Context, look func() (moving bool, err error)) error {
	for try := 1; ; try++ {
		moving, err := look()
		if !moving || try == catalogLooks {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(try) * catalogWait):
		}
	}
}

// prepareBulkMember keeps a blocked catalog read in the run quota until it
// returns, but lets the caller revoke or time out the read immediately.
// The worker can return only evidence. It never owns a dispatch proof.
func (h *Hub) prepareBulkMember(ctx context.Context, pluginID string, input resourcev2.ActionRequest, pin ActionObservation, validate func(preparedAction) error) (preparedAction, func(), error) {
	if pin.registry != nil {
		ctx = WithActionObservation(ctx, pin)
	}
	ctx, cancel := context.WithCancel(ctx)
	stopHub := watchCancellation(h.consentLifetime, cancel)
	abandon := func() { stopHub(); cancel() }
	wait, stopWait := context.WithTimeout(ctx, actionStartupTimeout)
	defer stopWait()
	// Nothing is sent yet, so a stop of the batch ends the read.
	defer context.AfterFunc(batchOver(ctx), stopWait)()

	request, _ := invocation.FromContext(ctx)
	reservation, err := h.runs.reserve(request, cancel)
	if err != nil {
		abandon()
		return preparedAction{}, nil, err
	}
	ready := make(chan bulkPreparation)
	go func() {
		streaming := input.ExpectedDescriptor.Streaming
		action, cleanup, resolveErr := h.resolve(ctx, pluginID, input, &streaming)
		if resolveErr == nil {
			resolveErr = validate(action)
		}
		h.runs.release(reservation)
		prepared := bulkPreparation{action: action, cleanup: cleanup, err: resolveErr}
		select {
		case ready <- prepared:
		case <-ctx.Done():
			prepared.discard()
		}
	}()

	select {
	case <-wait.Done():
		abandon()
		return preparedAction{}, nil, wait.Err()
	case prepared := <-ready:
		if waitErr := wait.Err(); waitErr != nil {
			prepared.err = waitErr
		}
		if prepared.err != nil {
			abandon()
			prepared.discard()
			return preparedAction{}, nil, prepared.err
		}
		return prepared.action, func() { prepared.discard(); abandon() }, nil
	}
}

// A child may dispatch once under the exact invocation issued for its approved
// request. No context value or serialized argument confers this authority.
type bulkChildProof struct {
	approval     *batchApproval
	runFence     *consentDispatchFence
	invocationID string
	expected     resourcev2.ActionRequest
	mu           sync.Mutex
	used         bool
}

func (p *bulkChildProof) consume(executionCtx, admissionCtx context.Context, input resourcev2.ActionRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := executionCtx.Err(); err != nil {
		return err
	}
	if err := p.approval.checkOwner(admissionCtx); err != nil {
		return err
	}
	request, _ := invocation.FromContext(admissionCtx)
	if request.ID() != p.invocationID || input.Route != p.expected.Route || input.Action != p.expected.Action ||
		!reflect.DeepEqual(input.Reference, p.expected.Reference) || p.used {
		return resourcev2.NewError(actionForbiddenCode, "The batch child admission does not match this invocation.")
	}
	if err := p.approval.commitChild(p.runFence); err != nil {
		return err
	}
	p.used = true
	return nil
}

type batchOverKey struct{}

// batchOver ends when what the members of a batch have begun is to be stopped, with the batch itself at the latest.
func batchOver(ctx context.Context) context.Context {
	if over, ok := ctx.Value(batchOverKey{}).(context.Context); ok {
		return over
	}
	return ctx
}

func (p *bulkChildProof) dispatched() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.used
}

//nolint:gocognit // One loop, as the members end the batch and each other.
func (h *Hub) runBulkChildren(ctx context.Context, pluginID string, requests []resourcev2.ActionRequest, pin bulkPin, approval *batchApproval, parent Recording, children []Recording, title string) {
	defer approval.end()
	batch := approval.batch
	over, stopFollowing := context.WithCancel(ctx)
	defer stopFollowing()
	ctx = context.WithValue(ctx, batchOverKey{}, over)
	batch.stopGently(stopFollowing)
	var tally batchTally
	reasons := batchReasons{total: len(requests), names: nil, order: nil}
	stop := false
	for i, request := range requests {
		child := children[i]
		if stop || batch.stopped.Load() || ctx.Err() != nil || h.consentLifetime.Err() != nil {
			markBatchSkipped(child)
			tally.skipped++
			continue
		}
		batch.last.Store(i == len(requests)-1)
		snapshot, sent := h.runBulkChild(ctx, pluginID, request, nil, child, pin, approval)
		stop = countMember(&tally, &reasons, child, request.Reference.Address.ID, snapshot, sent)
	}
	tally.reason = reasons.String()
	tally.own = tally.own || batch.stopped.Load()
	tally.stopped = batch.stopped.Load() || ctx.Err() != nil || h.consentLifetime.Err() != nil
	tally.finish(parent, title)
}

// countMember counts how one member of a batch ended, and says whether the rest are not to be sent.
func countMember(tally *batchTally, reasons *batchReasons, child Recording, name string, snapshot ActionSnapshot, sent bool) bool {
	if snapshot.Event.Type == sdkaction.EventProgress {
		tally.goesOn++
		return false
	}
	outcome := snapshotOutcome(snapshot)
	var code string
	if err := snapshot.Event.Error; err != nil {
		code = err.Code
	}
	if !sent && deniedBeforeDispatch(code) {
		outcome = sdkaction.OutcomeDenied
	}
	if !sent && refusedForEnd(snapshot) {
		tally.skipped++
		tally.own = true
		return true
	}
	if !sent && outcome == sdkaction.OutcomeCancelled {
		tally.skipped++
	} else {
		tally.add(outcome)
	}
	if outcome == sdkaction.OutcomeFailed || outcome == sdkaction.OutcomeDenied {
		// A plugin's own last words where it had some, else the cause; a denial keeps its cause beside the message.
		said := child.Current().Presentation
		if why := cmp.Or(said.Message, said.Details); why != "" {
			reasons.add(name, why)
		}
	}
	// A lost reply may still represent running work, and cancellation
	// after dispatch does not roll back any effects. Skip the rest.
	// A member that was ended from outside did not stop the batch, whose own stop ends ctx.
	return outcome == sdkaction.OutcomeUnknown || code == actionResetRequired || sent && code == actionCancelledCode
}

// refusedForEnd says that a member was not sent as an end was allowed, which had asked about the batch: that is no failure of it.
func refusedForEnd(snapshot ActionSnapshot) bool {
	return snapshot.Event.Error != nil && snapshot.Event.Error.Code == apperror.CodeEnding
}

// revision, where set, is the one that the write is held to.
func (h *Hub) runBulkChild(
	ctx context.Context, pluginID string, input resourcev2.ActionRequest, revision *string, recording Recording, pin bulkPin,
	approval *batchApproval,
) (ActionSnapshot, bool) {
	ctx, diagnostic, err := h.beginActionDiagnostic(ctx, "resource.Action.BulkChild", pluginID, input)
	if err != nil {
		return finishBulkChildPredispatch(ctx, recording, err), false
	}
	admitted, err := h.admitBulkChild(ctx, pluginID, input)
	var terminalSnapshot ActionSnapshot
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
	action, cleanup, err := h.prepareBulkAction(admitted, pluginID, input, pin, func(action preparedAction) error {
		return h.validateActionDispatch(action.Context, pluginID, action, true)
	})
	if err != nil {
		return finishBulkChildPredispatch(admitted, recording, err), false
	}
	defer cleanup()
	action.Request.ExpectedRevision = revision
	request, _ := invocation.FromContext(admitted)
	proof := &bulkChildProof{
		approval: approval, runFence: approval.childFence(recording.ID()),
		invocationID: request.ID(), expected: input, mu: sync.Mutex{}, used: false,
	}
	if action.ActionCancellation {
		action.Request.OperationID = recording.ID()
	}
	streaming := action.Request.ExpectedDescriptor.Streaming
	observe, terminal := bulkTerminalObserver(recording, proof, streaming)
	var sent bool
	if streaming {
		terminalSnapshot, sent, err = h.observeBulkStream(pluginID, action, recording, proof, observe, terminal)
	} else {
		terminalSnapshot, sent = h.observeBulkUnary(pluginID, action, recording, request, proof, observe, terminal)
	}
	return terminalSnapshot, sent
}

func bulkTerminalObserver(recording Recording, proof *bulkChildProof, streaming bool) (func(ActionSnapshot), <-chan ActionSnapshot) {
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
					markDispatched(recording)
					recordActionSnapshot(recording, snapshot)
				} else {
					recordBulkPredispatchSnapshot(recording, snapshot)
				}
			}
			terminal <- snapshot
		})
	}
	return observe, terminal
}

func (h *Hub) observeBulkStream(pluginID string, action preparedAction, recording Recording, proof *bulkChildProof, observe func(ActionSnapshot), terminal <-chan ActionSnapshot) (ActionSnapshot, bool, error) {
	settled := make(chan struct{})
	batch := &bulkStreamAdmission{recording: recording, proof: proof, settled: settled, held: make(chan struct{})}
	ctx := action.Context
	id, _, err := h.openStream(ctx, pluginID, action, nil, "", observe, streamPrivate, batch)
	if err != nil {
		select {
		case snapshot := <-terminal:
			return snapshot, proof.dispatched(), err
		default:
			return finishBulkChildPredispatch(ctx, recording, err), false, err
		}
	}
	// It has begun: a stop reaches it now, and before it would have cut the write that begins it.
	stopCancel := context.AfterFunc(batchOver(ctx), func() {
		if cancelErr := h.runs.requestCancellation(id); cancelErr != nil {
			actionDiagnosticFromContext(ctx).record(ctx, "cancel", resourceOutcomeError, cancelErr)
		}
	})
	defer stopCancel()
	leaves := action.Request.ExpectedDescriptor.Cancellation == sdkaction.CancellationDetach
	if counted := countedBatchIn(ctx); leaves && counted != nil && counted.last.Load() {
		counted.answered() // What has begun goes on without the app, and nothing is left to send.
	}
	if h.awaitMember(id, batch.held, settled, leaves) {
		request, _ := invocation.FromContext(ctx)
		h.registerTrackedStreamStop(ctx, request, recording, id, leaves)
		return ActionSnapshot{
			Sequence: 1, Event: ActionEventDTO{Type: sdkaction.EventProgress, Data: nil, Error: nil, Activity: nil, Run: nil},
			Terminal: false, ResultUnavailable: false,
		}, true, nil
	}
	// The private handle is gone, which the next reservation needs.
	return <-terminal, proof.dispatched(), nil
}

// awaitMember waits for the end of a member, and says true when the batch goes on without it instead: it stalled or is paused, or it only follows work
// that goes on by itself and took memberWait. While too many go on without their batch it waits until one of them ends.
func (h *Hub) awaitMember(id string, held, ended <-chan struct{}, leaves bool) bool {
	late := make(chan struct{})
	if leaves {
		timer := h.runs.after(memberWait, func() { close(late) })
		defer timer.Stop()
	}
	var changed <-chan struct{}
	for {
		select {
		case <-ended:
			return false
		case <-held:
			held = nil
		case <-late:
			late = nil
		case <-changed:
		}
		var gone bool
		if gone, changed = h.runs.letGo(id); gone {
			return true
		}
	}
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

	if action.Request.ExpectedDescriptor.Cancellation == sdkaction.CancellationStop {
		defer bulkUnaryInterrupt(executionCtx, action, request, proof, cancel)()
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

func bulkUnaryInterrupt(ctx context.Context, action preparedAction, request invocation.Request, proof *bulkChildProof, cancel context.CancelFunc) func() bool {
	canceller, ok := action.source.Provider.(resourcev2.ActionCanceller)
	if !ok || action.Request.OperationID == "" {
		// Legacy providers can only be interrupted through the call context.
		// Cancellation of a sent call is observation loss, not a stop acknowledgment: it is for a call that did not answer in time.
		return context.AfterFunc(action.Context, cancel)
	}
	stopNative := requestNativeCancellation(ctx, action.source.Lifetime, canceller, action.Request.OperationID, request.ID())
	return context.AfterFunc(batchOver(action.Context), func() {
		if !proof.dispatched() {
			cancel()
			return
		}
		if stopErr := stopNative(); stopErr != nil {
			actionDiagnosticFromContext(ctx).record(ctx, "cancel", resourceOutcomeError, stopErr)
		}
	})
}

func finishBulkChildPredispatch(ctx context.Context, recording Recording, err error) ActionSnapshot {
	request, _ := invocation.FromContext(ctx)
	snapshot := predispatchSnapshot(err, request.ID())
	recordBulkPredispatchSnapshot(recording, snapshot)
	return snapshot
}

func recordBulkPredispatchSnapshot(recording Recording, snapshot ActionSnapshot) {
	if snapshot.Event.Type == sdkaction.EventCancelled || refusedForEnd(snapshot) {
		markBatchSkipped(recording)
	} else {
		recordPredispatchSnapshot(recording, snapshot)
	}
}

// maxFixesMessage is the most of the message of a fix of several, under what a record takes.
const maxFixesMessage = 4000

type batchTally struct {
	succeeded int
	failed    int
	denied    int
	cancelled int
	unknown   int
	skipped   int
	goesOn    int // Without the batch.
	stopped   bool
	// own says that the person stopped the run by the run's own Cancel or by an end, which the record does not say (`stoppedByPerson`).
	own bool
	// ofFixes is a fix of several findings, whose record says fixed, refused, left out and not tried: left is how many the
	// question left out, and said what is said of them. It does not end green while one is not fixed.
	ofFixes bool
	left    int
	said    []string
	// done and gone are findings of such a run that needed no write any more, as another cleared them or took the object
	// away. They are no failure.
	done, gone int
	// reason is why those that failed did, each reason once, where the run's record says it.
	reason string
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
	case sdkaction.OutcomeUnknown:
		fallthrough
	default:
		t.unknown++
	}
}

func (t batchTally) presentation(title string) resourcev2.ActivityPresentation {
	// Where some failed, the headline says how many of how many, and the run lists each: neither that number nor the rest that succeeded is said again. The others are said, and where none failed, all.
	succeeded, denied, skipped := "succeeded", "denied", "skipped"
	if t.ofFixes {
		succeeded, denied, skipped = "fixed", "refused", "not tried"
	}
	var counts []string
	for _, count := range []struct {
		n        int
		word     string
		headline bool
	}{{t.succeeded, succeeded, true}, {t.failed, "failed", true}, {t.denied, denied, false}, {t.cancelled, "cancelled", false}, {t.unknown, "unknown", false}, {t.skipped, skipped, false}, {t.done, "already done", false}, {t.gone, "gone", false}, {t.left, "left out", false}} {
		if count.n > 0 && (!count.headline || t.failed == 0 || t.ofFixes) {
			counts = append(counts, fmt.Sprintf("%d %s", count.n, count.word))
		}
	}
	var said []string
	// The reason comes first: a place that has room for a part of the message shows it. A fix of several begins with
	// its counts.
	if t.reason != "" && !t.ofFixes {
		said = append(said, t.reason)
	}
	if len(counts) > 0 {
		said = append(said, strings.Join(counts, ", ")+".")
	}
	if t.goesOn > 0 {
		said = append(said, fmt.Sprintf("%d still running when the batch ended.", t.goesOn))
	}
	if t.reason != "" && t.ofFixes {
		said = append(said, t.reason)
	}
	said = append(said, t.said...)
	message := strings.Join(said, " ")
	if t.ofFixes && len(message) > maxFixesMessage {
		message = strings.ToValidUTF8(message[:maxFixesMessage], "") + "…"
	}
	return resourcev2.ActivityPresentation{
		Title: title, Message: message,
		Details: "", Progress: nil, Metrics: nil, Actions: nil,
	}
}

// finish records how the batch ended, and answers as what.
func (t batchTally) finish(parent Recording, title string) sdkaction.EventType {
	var event sdkaction.EventType
	byPerson := t.own || stoppedByPerson(parent)
	switch {
	case t.unknown > 0 && t.failed+t.denied == 0 && (byPerson || t.succeeded+t.goesOn == 0):
		event = sdkaction.EventUnknown
	case byPerson && t.failed+t.denied == 0 && t.cancelled+t.skipped+t.goesOn > 0:
		event = sdkaction.EventCancelled // Who stopped it is not told that it failed.
	case t.failed+t.denied+t.unknown > 0 || t.left > 0 && !byPerson && t.cancelled+t.skipped == 0 || t.succeeded+t.goesOn > 0 && (t.skipped > 0 || t.stopped && t.cancelled > 0):
		event = sdkaction.EventError
	case t.succeeded+t.goesOn == 0 && t.cancelled+t.skipped > 0:
		event = sdkaction.EventCancelled
	default:
		event = sdkaction.EventComplete
	}
	presentation := t.presentation(title)
	recordActionSnapshot(parent, ActionSnapshot{
		Sequence: batchTerminalSequence, Event: ActionEventDTO{Type: event, Data: nil, Error: nil, Activity: &presentation},
		Terminal: true, ResultUnavailable: false,
	})
	return event
}

// stoppedByPerson says whether a person asked to stop the batch, which only a window can.
func stoppedByPerson(parent Recording) bool {
	return parent.Current().Task.Cancellation == hostactivity.StopRequested
}

func markBatchSkipped(child Recording) {
	presentation := child.Current().Presentation
	presentation.Message = "Skipped before dispatch."
	skipBatchRecording(child, presentation)
}

// windowClosed is why a batch ended that nobody had said yes to.
const windowClosed = "The window that asked was closed or reloaded."

// notAskedAgain is why a batch ended whose yes did not hold, with nobody left to ask.
const notAskedAgain = "It had to be asked again, and the window that asked was closed or reloaded."

// recordUnseenRefusal records a batch that was said yes to in its window's dialog and refused before it had a record, where that window is closed
// or its call is over, as at a reload: nobody is left to tell.
func (h *Hub) recordUnseenRefusal(ctx context.Context, requests []resourcev2.ActionRequest, err error) {
	request, ok := invocation.FromContext(ctx)
	recorder, records := h.recorder.(batchRecorder)
	if err == nil || !ok || !records || !approved(ctx) || !askerIsGone(ctx, windowOf(ctx)) {
		return
	}
	confirmation := access.Confirmation{Title: actionRecordTitle(&requests[0])} //nolint:exhaustruct // Only the record's title is made of it.
	title := batchRecordTitle(confirmation, &requests[0], len(requests))
	parent, children, began := recorder.beginBatch(context.WithoutCancel(ctx), request.Target().Provider, title, requests, nil)
	if began == nil {
		finishBatchRefusal(ctx, parent, children, err)
	}
}

func finishBatchRefusal(ctx context.Context, parent Recording, children []Recording, err error) {
	if endRefused(err) {
		err = context.Canceled // The person who allowed the end is not told that the batch failed.
	}
	// The refusal belongs to the aggregate gate. No child reached its own gate.
	for _, child := range children {
		markBatchSkipped(child)
	}
	tally := batchTally{succeeded: 0, failed: 0, denied: 0, cancelled: 0, unknown: 0, skipped: len(children), goesOn: 0, stopped: false, own: false, reason: ""}
	if errors.Is(err, errWindowClosed) || errors.Is(context.Cause(ctx), errWindowClosed) {
		err = context.Canceled
		tally.said = []string{windowClosed}
	}
	if errors.Is(err, errAsked) {
		err = context.Canceled
		tally.said = []string{notAskedAgain}
	}
	request, _ := invocation.FromContext(ctx)
	snapshot := predispatchSnapshot(err, request.ID())
	if problem := snapshot.Event.Error; problem != nil && snapshot.Event.Type == sdkaction.EventError {
		tally.reason = problem.Detail
	}
	presentation := tally.presentation(parent.Current().Presentation.Title)
	snapshot.Event.Activity = &presentation
	recordPredispatchSnapshot(parent, snapshot)
}
