package actions

import (
	"cmp"
	"context"
	"errors"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Host bridges resource invocation and provider ownership into the action pipeline.
type Host interface {
	Admit(context.Context, string, invocation.Target) (context.Context, error)
	Finish(context.Context, *error)
	Acquire(context.Context, string, resourcev2.AccessRoute) (Source, func(), error)
	Log(context.Context, logging.Level, string, ...logging.Field)
	// PreviewWithholds says which changes of a dry run of the request are never told: those with a value that may be a
	// secret, by the object that the dry run was made of. It is asked before the dry run. The answer of what it gives is by
	// the index of the change, and nil where the object could not be read: then no value is told.
	PreviewWithholds(context.Context, string, resourcev2.ActionRequest, resourcev2.ResourceType) (func(sdkaction.Preview) []bool, error)
}

// Hub owns resource action admission, execution and run observation.
type Hub struct {
	host             Host
	gate             *writegate.Gate
	runs             *Runs
	deletions        deleteFlights
	registry         *Registry
	recorder         Recorder
	tracer           trace.Tracer
	traceStageFilter TraceStageFilter
	broker           *Broker
	dependents       DependentCounter
	dependentsBound  time.Duration
	countSlots       countSlots
	consentLifetime  context.Context
	stopConsent      context.CancelFunc
	consentMu        sync.Mutex
	// bursts is when each window made its last changes, which decides whether the next one is asked.
	bursts pageBursts
	// yeses are the confirmed reads that stand for more (read_yes.go), and windowFocused says that the person is at the window of a call.
	yeses         readYeses
	windowFocused func(context.Context) bool
	// unbackedUI says that an enabled plugin runs code in the window and has no backend of its own ([Hub.SetUnbackedUI]).
	unbackedUI     func() bool
	pendingConsent sync.WaitGroup
	activeBatches  sync.WaitGroup
	pageDeclines   pageDeclines
	pageRefusals   pageDeclines
	pageApplies    pageApplyFlights
	pageStreams    pageStreams
	// accessDeadline bounds the host's wait for one provider access answer, and bulkAccessDeadline the wait of a whole
	// batch's pass. The host stops waiting at the deadline whether or not the provider honours its context.
	accessDeadline     time.Duration
	bulkAccessDeadline time.Duration
	// providerCalls counts the provider access calls still running, including those the host stopped waiting for.
	providerCalls sync.WaitGroup
	delegator     Delegator
	planDelegator Delegator
	borrowing     Borrowing
	pluginNames   func(pluginID string) string
	grants        liveGrants
	// creates are the presses of creates that are asked about, and follow the runs that came of them (create_follow.go).
	creates createFlights
	follow  runFollow
}

func New(host Host, emit func(string, ActionSnapshot)) *Hub {
	lifetime, stop := context.WithCancel(context.Background())
	registry := NewRegistry()
	if host != nil {
		registry.log = host.Log
	}
	return &Hub{
		host: host, gate: writegate.New(), runs: newRuns(emit), deletions: deleteFlights{mu: sync.Mutex{}, entries: nil},
		registry: registry, recorder: nil, tracer: resourceTracer(), traceStageFilter: nil,
		broker: nil, dependents: nil, dependentsBound: dependentsReadBound, countSlots: countSlots{mu: sync.Mutex{}, total: 0, byOwner: nil}, consentLifetime: lifetime, stopConsent: stop, consentMu: sync.Mutex{},
		pendingConsent: sync.WaitGroup{}, activeBatches: sync.WaitGroup{}, pageDeclines: pageDeclines{mu: sync.Mutex{}, held: nil, refusals: nil}, pageRefusals: pageDeclines{mu: sync.Mutex{}, held: nil, refusals: nil},
		accessDeadline: actionAccessDeadline, bulkAccessDeadline: bulkAccessDeadline,
		delegator: nil, borrowing: nil, pluginNames: nil, grants: liveGrants{mu: sync.Mutex{}, closed: false, live: nil},
		creates: createFlights{mu: sync.Mutex{}, calls: nil, withdrawn: nil}, follow: runFollow{
			files: nil, clock: wallClock{}, source: nil, rows: nil, emit: nil, mu: sync.Mutex{}, memories: nil, recalled: nil, named: nil, calling: nil,
			watches: nil, atOnce: nil, shown: nil, owed: nil, rowing: sync.Mutex{}, told: nil, ctx: nil, stop: nil, timer: nil, looks: sync.WaitGroup{},
		},
	}
}

// WriteGate is the one gate of the host's writes and sessions: the hub asks it, and so does every controller that sends
// something to a plugin.
func (h *Hub) WriteGate() *writegate.Gate { return h.gate }

func (h *Hub) Runs() *Runs         { return h.runs }
func (h *Hub) Registry() *Registry { return h.registry }

// SetRecorder configures durable writes before the hub begins serving requests.
func (h *Hub) SetRecorder(recorder Recorder) { h.recorder = recorder }

// Declared is [Registry.Declared] of the hub's registry.
func (h *Hub) Declared(plugin string, route resourcev2.AccessRoute, typ, id string) (sdkaction.Descriptor, bool) {
	return h.registry.Declared(plugin, route, typ, id)
}

// SetBroker installs the consent broker before the hub begins serving requests.
func (h *Hub) SetBroker(broker *Broker) { h.broker = broker }

// SetPluginNames installs what the host's records call a plugin, before the hub begins serving requests. A question about a plugin itself says that
// name, or the id where there is none.
func (h *Hub) SetPluginNames(name func(pluginID string) string) { h.pluginNames = name }

// SetTraceStageFilter configures stage tracing before the hub serves requests.
func (h *Hub) SetTraceStageFilter(filter TraceStageFilter) { h.traceStageFilter = filter }

// StopConsent revokes pending approvals and waits for their local activity
// outcomes, not for any operation already admitted to provider execution.
func (h *Hub) StopConsent() {
	h.revokeConsent()
	h.pendingConsent.Wait()
}

func (h *Hub) revokeConsent() {
	h.consentMu.Lock()
	h.stopConsent()
	h.consentMu.Unlock()
}

// ShutdownActions closes admission and drains local terminal observations.
// A provider stuck in pre-dispatch validation must not hold history open.
func (h *Hub) ShutdownActions(ctx context.Context) error {
	h.revokeConsent()
	h.grants.close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.runs.StopAll()
		h.pendingConsent.Wait()
		h.WaitForActionBatches()
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	if recorder, ok := h.recorder.(*nativeRecorder); ok && recorder.history != nil {
		if joined, queued := recorder.history.(*joinedRunHistory); queued {
			return joined.shutdown(ctx)
		}
	}
	return ctx.Err()
}

// WaitForActionBatches drains durable parent and child outcomes after StopConsent
// closes admission and Runs.StopAll ends native observation.
func (h *Hub) WaitForActionBatches() {
	<-h.consentLifetime.Done()
	h.activeBatches.Wait()
}

type preparedActioner interface {
	ActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (resourcev2.Value, error)
}

const ExecutionDeadline = 600 * time.Second

func (a preparedAction) writes() bool {
	effect := a.Request.ExpectedDescriptor.Effect
	return effect == sdkaction.EffectWrite || effect == sdkaction.EffectDestructive
}

func (a preparedAction) deadline() time.Duration {
	if seconds := a.Request.ExpectedDescriptor.DeadlineSeconds; seconds != 0 {
		return time.Duration(seconds) * time.Second
	}
	return ExecutionDeadline
}

// detachedContext keeps the admitted invocation and route but transfers ownership
// of execution to the provider generation and the descriptor's deadline.
func (a preparedAction) detachedContext() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(a.Context), a.deadline())
	stop := watchCancellation(a.source.Lifetime, cancel)
	return ctx, func() { stop(); cancel() }
}

func (a preparedAction) detachedLifetime() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(a.Context))
	stop := watchCancellation(a.source.Lifetime, cancel)
	return ctx, func() { stop(); cancel() }
}

func (h *Hub) admitActionPolicy(ctx context.Context, operation string, target invocation.Target) (context.Context, error) {
	ends := target
	if borrowedRoute(ctx) && operation != applyAdmission {
		// It is another plugin's: checkStart and AwaitWrite know whose, and refuse a run on it that ends. A plan's write names the owner itself.
		ends.Connection = ""
	}
	if err := h.runs.refusesEnding(ends); err != nil {
		return ctx, err
	}
	checkCtx, span := startActionStage(ctx, actionPolicySpan)
	admitted, err := h.host.Admit(checkCtx, operation, target)
	endActionStage(span, err)
	return restoreActionSpan(admitted, ctx, span), err
}

func recheckActionPolicy(ctx context.Context) error {
	ctx, span := startActionStage(ctx, actionPolicySpan)
	err := invocation.Recheck(ctx)
	endActionStage(span, err)
	return err
}

func (h *Hub) checkStart(ctx context.Context, pluginID string, a preparedAction) error {
	if err := h.runs.refuses(pluginID, ownerOf(a.Request.ExpectedDescriptor), a.Request.Route.Connection); err != nil {
		return err
	}
	if err := a.Check(ctx); err != nil {
		return err
	}
	if a.observation.requestHash != "" {
		return a.observation.checkRequest(a.Request)
	}
	return nil
}

// validateActionDispatch is the check right before a dispatch. With fresh set it takes new evidence of the action first, as
// a bulk set and a read check do; a run of one action rests on its plan, whose pin the plugin verifies.
func (h *Hub) validateActionDispatch(ctx context.Context, pluginID string, action preparedAction, fresh bool) error {
	if action.consent != nil {
		fenced, cancel := context.WithCancel(ctx)
		defer cancel()
		defer watchCancellation(action.consent.ctx, cancel)()
		ctx = fenced
	}
	if fresh {
		if err := action.revalidate(ctx); err != nil {
			return err
		}
	}
	if err := requireRuledCaller(ctx); err != nil {
		return err
	}
	if askedInvocation(ctx) {
		if err := h.consentLifetime.Err(); err != nil {
			return err
		}
		if err := recheckActionPolicy(ctx); err != nil {
			return err
		}
	}
	return h.checkStart(ctx, pluginID, action)
}

func missingRecorder() error {
	return resourcev2.NewError("UNAVAILABLE", "Durable action recording is unavailable.")
}

// beginRecording commits activity for an admitted write action.
func (h *Hub) beginRecording(ctx context.Context, pluginID string, a *preparedAction, presentation *resourcev2.ActivityPresentation, parentID string, pending *actionReservation) (Recording, error) {
	recording := agentRecording(ctx)
	if recording == nil && h.recorder == nil {
		return nil, missingRecorder()
	}
	if err := h.checkStart(ctx, pluginID, *a); err != nil {
		return nil, err
	}
	if pending != nil {
		if err := h.runs.beginRecord(pending); err != nil {
			return nil, err
		}
	}
	if recording == nil {
		var err error
		recording, err = h.recorder.Begin(ctx, pluginID, a.Request, presentation, parentID)
		if err != nil {
			return nil, err
		}
	}
	if a.ActionCancellation {
		a.Request.OperationID = recording.ID()
	}
	return recording, nil
}

func (h *Hub) Action(ctx context.Context, pluginID string, input resourcev2.ActionRequest) (resourcev2.Value, error) {
	if pageLaneOf(ctx) != "" {
		value, _, err := h.RunPageAction(ctx, pluginID, input)
		return value, err
	}
	value, _, err := h.action(ctx, pluginID, input)
	return value, err
}

// action runs an action and answers its value. A streaming action of a page's run is answered when it is ready, with a null value and the id of its record.
func (h *Hub) action(ctx context.Context, pluginID string, input resourcev2.ActionRequest) (_ resourcev2.Value, _ string, retErr error) {
	ctx, diagnostic, err := h.beginActionDiagnostic(ctx, "resource.Action", pluginID, input)
	if err != nil {
		return resourcev2.Value{}, "", err
	}
	defer func() { diagnostic.finish(ctx, "completion", retErr) }()
	var sent bool
	defer func() {
		// Finish normalizes provider errors before the host attests dispatch.
		// A VALUE instead of a dry-run reply cannot attest non-dispatch.
		if !sent && lostPreviewReply(retErr) {
			retErr = previewObservationLost(ctx, retErr)
			return
		}
		var problem *apperror.AppError
		if errors.As(retErr, &problem) {
			problem.NotDispatched = !sent
			problem.Unchanged = !sent || !unsettled(retErr)
		}
	}()
	ctx, err = h.admitActionPolicy(ctx, "resource.Action", diagnostic.target)
	if err != nil {
		return resourcev2.Value{}, "", err
	}
	started := false
	defer func() {
		// Finish makes an error of a caller that has gone. A run that goes on is never told as one.
		if !started {
			h.host.Finish(ctx, &retErr)
		}
	}()
	release, err := h.runs.reserveGrant(ctx)
	if err != nil {
		return resourcev2.Value{}, "", err
	}
	defer release()
	streaming := new(false)
	if pageLaneOf(ctx) == laneRun {
		streaming = nil // The descriptor says how a page's run goes.
	}
	action, cleanup, err := h.resolve(ctx, pluginID, input, streaming)
	if err != nil {
		return resourcev2.Value{}, "", err
	}
	defer cleanup()
	if action.Request.ExpectedDescriptor.Streaming {
		activityID, dispatched, startErr := h.startPageStream(ctx, pluginID, action, diagnostic.target)
		sent, started = dispatched, activityID != ""
		return nullValue(), activityID, startErr
	}
	recording, err := h.admitExecution(action.source.Lifetime, pluginID, &action, nil, "", nil)
	if err != nil {
		return resourcev2.Value{}, "", err
	}
	executionCtx, stop := context.WithTimeout(action.Context, action.deadline())
	defer stop()
	value, dispatched, err := h.executePreparedAction(executionCtx, pluginID, action, recording, nil, nil)
	sent = dispatched
	return value, "", err
}

type unaryObservation struct {
	delivered sync.Once
	requestID string
	recording Recording
	observer  func(ActionSnapshot)
}

func (o *unaryObservation) publish(ctx context.Context, event ActionEventDTO, unavailable bool, err error) {
	o.delivered.Do(func() {
		snapshot := ActionSnapshot{Sequence: 1, Event: event, Terminal: true, ResultUnavailable: unavailable}
		if o.recording != nil {
			recordActionSnapshot(o.recording, snapshot)
		}
		if event.Type == sdkaction.EventUnknown {
			actionDiagnosticFromContext(ctx).record(ctx, "observation", "unknown", err)
		}
		if o.observer != nil {
			o.observer(snapshot)
		}
	})
}

func (h *Hub) executePreparedAction(ctx context.Context, pluginID string, action preparedAction, recording Recording, observer func(ActionSnapshot), proof *bulkChildProof) (resourcev2.Value, bool, error) {
	defer action.consent.end()
	var observation *unaryObservation
	if recording != nil || observer != nil {
		request, _ := invocation.FromContext(ctx)
		observation = &unaryObservation{delivered: sync.Once{}, requestID: request.ID(), recording: recording, observer: observer}
	}
	prepared, ok := action.source.Provider.(preparedActioner)
	var pass writegate.Pass
	send, answered, admissionErr := ctx, func() {}, ErrCannotRunActions
	if ok {
		send, answered, pass, admissionErr = h.commitUnaryDispatch(ctx, pluginID, action, recording, proof)
	}
	defer answered()
	if admissionErr != nil {
		if observation != nil {
			observation.reject(admissionErr, action.consent)
		}
		return resourcev2.Value{}, false, admissionErr
	}
	unwatch := func() bool { return false }
	defer func() { unwatch() }()
	value, dispatched, replyErr := h.callUnary(send, pluginID, action, pass, prepared, func() {
		markDispatched(recording)
		if observation != nil {
			// Only of a call that is made can the end of its context leave open what became of it.
			unwatch = context.AfterFunc(ctx, func() {
				observation.publish(ctx, actionObservationLostEvent(observation.requestID), false, ctx.Err())
			})
		}
	})
	reached := true
	if again, moved := h.toSendAgain(send, pluginID, action, replyErr); moved {
		action = again
		send = catalogContext(send, action.Request.Route, action.observation.key.stamp.Revision)
		// The first call was made, whatever becomes of this one.
		next, refused := h.ownPass(send, pluginID, action)
		switch {
		case refused != nil:
			reached, replyErr = false, refused
		case !Stopped(send): // The gate can wait too.
			value, reached, replyErr = h.callUnary(send, pluginID, action, next, prepared, func() {})
		}
	}
	replyErr = UnsentIfStopped(send, replyErr)
	if !dispatched {
		// The grant of a borrowed connection could not be made: nothing reached the plugin, as for any refusal before dispatch.
		if observation != nil {
			observation.reject(replyErr, action.consent)
		}
		return resourcev2.Value{}, false, replyErr
	}
	if resourcev2.ErrorCode(replyErr) == actionResetRequired {
		action.Invalidate()
	}
	if validationErr := action.validateUnaryReply(ctx, value, replyErr); reached && validationErr != nil {
		if observation != nil {
			observation.publish(ctx, unobservedActionEvent(validationErr, observation.requestID), false, validationErr)
		}
		return resourcev2.Value{}, true, MarkOutcomeUnknown(validationErr)
	}
	if replyErr != nil {
		if observation != nil {
			event := nativeActionFailureEvent(replyErr, observation.requestID, action.writes())
			observation.publish(ctx, event, false, replyErr)
			if event.Type == sdkaction.EventUnknown {
				replyErr = MarkOutcomeUnknown(replyErr)
			}
		}
		return resourcev2.Value{}, true, replyErr
	}
	if observation != nil {
		// A batch observes only the validated outcome, not the result data.
		observation.complete(ctx, &value, proof == nil)
	}
	return value, true, nil
}

// commitUnaryDispatch passes the last gates before the one call to the provider. It answers the context the call is made under, what is called once it
// has answered, and the pass of an action on a connection of its own plugin.
func (h *Hub) commitUnaryDispatch(
	ctx context.Context, pluginID string, action preparedAction, recording Recording, proof *bulkChildProof,
) (context.Context, func(), writegate.Pass, error) {
	send, answered := ctx, func() {}
	var pass writegate.Pass
	admissionCtx := ctx
	if proof != nil {
		// Batch preparation already refreshed the native evidence under a
		// cancellable wait. Retain the caller fence until the dispatch commits.
		admissionCtx = action.Context
	}
	if err := h.validateActionDispatch(admissionCtx, pluginID, action, false); err != nil {
		return send, answered, pass, err
	}
	// Before the write is kept: a caller that gave up while the gate was asked sends nothing. Nothing below waits.
	pass, err := h.ownPass(ctx, pluginID, action)
	if err != nil {
		return send, answered, pass, err
	}
	if err = keepWrite(ctx, action); err != nil {
		return send, answered, pass, err
	}
	// Before the commit: a write that an end refuses here was not sent, and is recorded so.
	if action.writes() {
		descriptor := action.Request.ExpectedDescriptor
		if send, answered, err = h.AwaitWrite(ctx, pluginID, descriptor.ConnectionOwner, descriptor.Label, recording); err != nil {
			return send, answered, pass, err
		}
	}
	if err = action.consent.commit(); err != nil {
		return send, answered, pass, err
	}
	if proof != nil {
		return send, answered, pass, proof.consume(ctx, admissionCtx, action.Request)
	}
	return send, answered, pass, nil
}

// ownPass asks the gate for one send of an action on a connection of its own plugin. An action that borrows its connection has no pass yet: its own is
// asked for once its grant is made ([Hub.callGranted]).
func (h *Hub) ownPass(ctx context.Context, pluginID string, a preparedAction) (writegate.Pass, error) {
	if borrows(a.Request.ExpectedDescriptor) {
		return writegate.Pass{}, nil
	}
	return h.mayDispatch(ctx, pluginID, a)
}

// callUnary is the one call to the provider. onDispatch runs as the call is about to reach it. It answers whether the call was made:
// an action that borrows a connection takes the narrow path of callDelegated, which can refuse. pass is of any other ([Hub.ownPass]).
func (h *Hub) callUnary(ctx context.Context, pluginID string, a preparedAction, pass writegate.Pass, prepared preparedActioner, onDispatch func()) (resourcev2.Value, bool, error) {
	if !borrows(a.Request.ExpectedDescriptor) {
		onDispatch()
		value, err := a.callUnary(ctx, pluginID, pass, prepared)
		return value, true, err
	}
	return h.callDelegated(ctx, pluginID, a, prepared, onDispatch)
}

func (a preparedAction) callUnary(ctx context.Context, pluginID string, pass writegate.Pass, prepared preparedActioner) (_ resourcev2.Value, retErr error) {
	ctx, span := startActionStage(ctx, actionDispatchSpan)
	defer func() { endActionStage(span, retErr) }()
	return a.send(ctx, pluginID, pass, prepared)
}

// mayDispatch asks the gate for one send of the action, right before it. A dry run and a cached read send nothing that it guards, and do not ask.
func (h *Hub) mayDispatch(ctx context.Context, pluginID string, a preparedAction) (writegate.Pass, error) {
	effect := writegate.Write
	switch a.Request.ExpectedDescriptor.Effect {
	case sdkaction.EffectRead, sdkaction.EffectOpenUI:
		effect = writegate.Read
	case sdkaction.EffectWrite, sdkaction.EffectDestructive:
	}
	return h.gate.Ask(ctx, a.connectionOwner(pluginID), a.Request.Route.Connection, effect)
}

// connectionOwner is the plugin whose connection the action is on: another than the one that runs it, for a borrowed connection.
func (a preparedAction) connectionOwner(pluginID string) string {
	return cmp.Or(a.Request.ExpectedDescriptor.ConnectionOwner, pluginID)
}

// send hands the action to the plugin.
func (a preparedAction) send(ctx context.Context, pluginID string, pass writegate.Pass, prepared preparedActioner) (resourcev2.Value, error) {
	if err := pass.Take(a.connectionOwner(pluginID), a.Request.Route.Connection); err != nil {
		return resourcev2.Value{}, err
	}
	return prepared.ActionPrepared(ctx, handedRequest(a.Request), a.Type)
}

// sendStream hands a streaming action to the plugin.
func (a preparedAction) sendStream(ctx context.Context, pluginID string, pass writegate.Pass, dispatch preparedStreamingActioner, events chan<- actionStreamEvent) error {
	if err := pass.Take(a.connectionOwner(pluginID), a.Request.Route.Connection); err != nil {
		return err
	}
	return dispatch.StreamActionPrepared(ctx, handedRequest(a.Request), a.Type, events)
}

func (a preparedAction) validateUnaryReply(ctx context.Context, value resourcev2.Value, replyErr error) error {
	var resultErr error
	if replyErr == nil {
		resultErr = resourcev2.ValidateOperationResult(a.Request, value, a.Type)
		if resultErr == nil {
			resultErr = resourcev2.ValidateResolvedActionOutput(a.Request.ExpectedDescriptor, value)
		}
	}
	if err := a.Verify(ctx); err != nil {
		return err
	}
	return resultErr
}

func (o *unaryObservation) reject(err error, consent *pendingConsent) {
	snapshot := predispatchSnapshot(err, o.requestID)
	if o.recording != nil {
		recordPredispatchSnapshot(o.recording, snapshot)
	}
	consent.end()
	if o.observer != nil {
		o.observer(snapshot)
	}
}

func (o *unaryObservation) complete(ctx context.Context, value *resourcev2.Value, includeResult bool) {
	complete := ActionEventDTO{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
	if o.observer == nil || !includeResult {
		o.publish(ctx, complete, false, nil)
		return
	}
	event, err := actionEvent(
		actionStreamEvent{Type: sdkaction.EventComplete, Data: value, Error: nil, Activity: nil},
		actionEventValidators{progress: nil, output: nil},
		o.requestID,
	)
	if err != nil {
		// The native result was validated. A snapshot budget failure does not
		// change the remote outcome or the original caller's result.
		actionDiagnosticFromContext(ctx).record(ctx, "result", "unavailable", err)
		event = complete
	}
	o.publish(ctx, event, err != nil, err)
}

type unobservedOutcomeError struct{ error }

func (e unobservedOutcomeError) Unwrap() error            { return e.error }
func (unobservedOutcomeError) ActionOutcomeUnknown() bool { return true }

// MarkOutcomeUnknown preserves a native error when execution may have occurred
// but the host cannot establish its outcome.
func MarkOutcomeUnknown(err error) error { return unobservedOutcomeError{error: err} }

// OutcomeUnknown says that err is of an operation that may have run, and whose outcome the host cannot establish.
func OutcomeUnknown(err error) bool {
	var unknown interface{ ActionOutcomeUnknown() bool }
	return errors.As(err, &unknown) && unknown.ActionOutcomeUnknown()
}

const (
	// stoppedMayBeDone is what a person reads who stopped a write that may have been made.
	stoppedMayBeDone = "Stopped. It may have been done."
	// uncertainAction is what a person reads of an action that may have been made, before why it is not known.
	uncertainAction = "It is not known whether this was done."
)

// nativeActionFailureEvent is how a run that was sent to a plugin ended with err. writes says that the action changes something.
func nativeActionFailureEvent(err error, requestID string, writes bool) ActionEventDTO {
	if writes && unsettled(err) || !writes && noReply(err) {
		return unobservedActionEvent(err, requestID)
	}
	if resourcev2.ErrorCode(err) == actionCancelledCode {
		return cancelledActionEvent()
	}
	// Only a call's one reply and a stream that never opened come here: nothing of the run was reported before either.
	event := failedActionEvent(err, requestID)
	event.refused = refusedRun(MarkRefused(err))
	event.wroteNothing = resourcev2.IsWriteRefused(err)
	return event
}

func unobservedActionEvent(err error, requestID string) ActionEventDTO {
	event := actionObservationLostEvent(requestID)
	if resourcev2.ErrorCode(err) == actionResetRequired {
		event.Error.Code = actionResetRequired
	}
	// The transport to a plugin is a pipe on this machine: it is unavailable once the plugin's process is gone. A plugin that answers has an error of its own.
	var reply *resourcev2.ResourceOperationError
	if status.Code(err) == codes.Unavailable && !errors.As(err, &reply) {
		event.Error.Detail = hostactivity.PluginStopped
	} else if errors.Is(err, context.DeadlineExceeded) || status.Code(err) == codes.DeadlineExceeded {
		event.Error.Detail = hostactivity.TimedOut
	} else if errors.As(err, &reply) && reply != nil && reply.Code == actionCancelledCode {
		// The plugin answers this to a person's Stop.
		event.Error.Detail = stoppedMayBeDone
	} else if errors.As(err, &reply) && reply != nil && reply.Code == actionLimitedCode {
		event.Error.Detail = uncertainAction + " " + apperror.ResourceSentence(reply.Code)
	}
	return event
}

func failedActionEvent(err error, requestID string) ActionEventDTO {
	app := apperror.ForResource(err, requestID)
	app.Err = nil
	return ActionEventDTO{Type: sdkaction.EventError, Data: nil, Error: app, Activity: nil, Run: nil, refused: false, wroteNothing: false, notSent: apperror.IsNotSent(err)}
}

func failedActionSnapshot(err error, requestID string) ActionSnapshot {
	return ActionSnapshot{Sequence: 1, Event: failedActionEvent(err, requestID), Terminal: true, ResultUnavailable: false}
}

func recordActionSnapshot(recording Recording, snapshot ActionSnapshot) {
	// Action data belongs to the invocation or to its owner-bound observer,
	// never to durable activity or a progress projection.
	snapshot.Event.Data = nil
	recording.Observe(snapshot)
}

type activityLaunch struct {
	recording Recording
	cancel    func() error
	start     func()
}

// StartResourceAction runs an advertised mutation with its host-owned activity.
// A window is answered after admission and consent; a stream started for another caller also waits for readiness.
func (h *Hub) StartResourceAction(ctx context.Context, input sdkactivity.StartResourceActionRequest) (sdkactivity.Record, error) {
	if input.ParentID != "" {
		return sdkactivity.Record{}, resourcev2.NewError("INVALID_REQUEST", "Action activity parents are assigned by the host.")
	}
	if err := resourcev2.ValidateActivityPresentation(input.Presentation); err != nil {
		return sdkactivity.Record{}, err
	}
	launch, err := h.startTrackedAction(ctx, input.PluginID, input.Request, &input.Presentation, input.ParentID, nil, false)
	if launch.recording == nil {
		return sdkactivity.Record{}, err
	}
	return launch.recording.Current(), err
}

// PrepareActivityAction is the trusted host adoption path. Streaming actions
// establish inline; a finite action starts once when the returned function runs.
func (h *Hub) PrepareActivityAction(ctx context.Context, pluginID string, input resourcev2.ActionRequest, observer func(ActionSnapshot)) (func() error, func(), error) {
	launch, err := h.startTrackedAction(ctx, pluginID, input, nil, "", observer, true)
	return launch.cancel, launch.start, err
}

func (h *Hub) startTrackedAction(ctx context.Context, pluginID string, input resourcev2.ActionRequest, presentation *resourcev2.ActivityPresentation, parentID string, observer func(ActionSnapshot), staged bool) (activityLaunch, error) {
	ctx, diagnostic, err := h.beginActionDiagnostic(ctx, "resource.Action.Prepare", pluginID, input)
	if err != nil {
		return activityLaunch{}, err
	}
	defer func() { diagnostic.finish(ctx, "admission", err) }()
	ctx, err = h.admitActionPolicy(ctx, "resource.Action", diagnostic.target)
	var launch activityLaunch
	if err != nil {
		return launch, err
	}
	launch, err = h.launchTrackedAction(ctx, pluginID, input, presentation, parentID, observer, staged, diagnostic.target)
	if err != nil {
		h.host.Finish(ctx, &err)
		if lostPreviewReply(err) {
			err = previewObservationLost(ctx, err)
		}
	}
	return launch, err
}

//nolint:gocognit // The steps of one tracked launch are read in the order they run.
func (h *Hub) launchTrackedAction(ctx context.Context, pluginID string, input resourcev2.ActionRequest, presentation *resourcev2.ActivityPresentation, parentID string, observer func(ActionSnapshot), staged bool, target invocation.Target) (activityLaunch, error) {
	var launch activityLaunch
	request, admitted := invocation.FromContext(ctx)
	if admitted && !trackedKind(request.Principal().Kind()) ||
		retryAction(ctx) != "" && (!request.OwnedBy(ctx) || request.Principal().Kind() != invocation.KindWindow) {
		return launch, apperror.Forbidden("Access denied", "Tracked resource actions require a local invocation.")
	}
	if id := retryAction(ctx); id != "" {
		if err := h.checkRetryAttempt(pluginID, id); err != nil {
			return launch, err
		}
	}
	action, cleanup, err := h.resolve(ctx, pluginID, input, nil)
	if err != nil {
		return launch, err
	}
	defer cleanup()
	if !action.writes() {
		return launch, resourcev2.NewError("UNSUPPORTED", "Read actions do not create activities.")
	}
	if h.recorder == nil {
		return launch, missingRecorder()
	}
	if action.Request.ExpectedDescriptor.Streaming {
		publication := streamTracked
		if staged {
			publication = streamPrivate
		}
		return h.startTrackedStream(pluginID, action, presentation, parentID, observer, publication, target)
	}
	if staged {
		if startErr := h.checkStart(action.Context, pluginID, action); startErr != nil {
			return launch, startErr
		}
		launch.start = sync.OnceFunc(func() {
			go h.runStagedAction(ctx, pluginID, action, observer)
		})
		return launch, nil
	}
	release, err := h.runs.reserveGrant(ctx)
	if err != nil {
		return launch, err
	}
	recording, err := h.admitExecution(action.source.Lifetime, pluginID, &action, presentation, parentID, nil)
	launch.recording = recording
	if err != nil {
		release()
		tellNeverStarted(action.Context, recording, observer, err)
		return launch, err
	}
	// The run is on its way from here, and the window is answered: the end of its call, which the answer is, ends it no more. Where the call had ended
	// before, nothing is sent.
	if err = keepWrite(ctx, action); err == nil {
		err = action.Context.Err()
	}
	if err == nil {
		err = action.consent.detachCaller()
	}
	// A shutdown waits for a fix run until the observer was told how it ended.
	done := func() {}
	if _, fix := ctx.Value(fixHooksKey{}).(fixHooks); fix && err == nil {
		done, err = h.countAccepted()
	}
	if err != nil {
		release()
		recordPredispatchFailure(action.Context, recording, err)
		action.consent.end()
		tellNeverStarted(action.Context, recording, observer, err)
		return launch, err
	}
	go func() {
		defer done()
		defer release()
		h.runTrackedAction(pluginID, action, recording, observer)
	}()
	return launch, nil
}

// tellNeverStarted tells the observer of a run that has a record and never started how it was recorded.
func tellNeverStarted(ctx context.Context, recording Recording, observer func(ActionSnapshot), err error) {
	if recording == nil || observer == nil {
		return
	}
	request, _ := invocation.FromContext(ctx)
	observer(predispatchSnapshot(err, request.ID()))
}

func (h *Hub) startTrackedStream(pluginID string, action preparedAction, presentation *resourcev2.ActivityPresentation, parentID string, observer func(ActionSnapshot), publication streamPublication, target invocation.Target) (activityLaunch, error) {
	streamCtx, diagnostic := h.startActionDiagnostic(action.Context, "resource.StreamAction.Admission", target)
	var err error
	defer func() { diagnostic.finish(streamCtx, "admission", err) }()
	streamCtx, err = h.admitActionPolicy(streamCtx, "resource.StreamAction", diagnostic.target)
	var launch activityLaunch
	if err != nil {
		return launch, err
	}
	action.Context = streamCtx
	open := func(ctx context.Context, action preparedAction) (activityLaunch, error) {
		id, recording, openErr := h.openStream(ctx, pluginID, action, presentation, parentID, observer, publication, nil)
		opened := activityLaunch{recording: recording, cancel: nil, start: nil}
		if openErr != nil {
			h.host.Finish(ctx, &openErr)
		} else {
			opened.cancel = func() error { return h.runs.requestCancellation(id) }
		}
		return opened, openErr
	}
	if publication == streamTracked && parentID == "" && observer == nil && windowRun(streamCtx) {
		return answerAtAdmission(streamCtx, action, open)
	}
	launch, err = open(streamCtx, action)
	return launch, err
}

// windowRun says whether a call is a run that the person's own window asked for and waits for.
func windowRun(ctx context.Context) bool {
	request, ok := invocation.FromContext(ctx)
	return ok && request.Principal().Kind() == invocation.KindWindow && pageLaneOf(ctx) == ""
}

// answerAtAdmission runs open and answers as soon as the run is admitted: asked and approved where it is asked, recorded, and about to be sent. A stream's
// first event may be far off, and a window that waited for it would take a page left meanwhile for the end of an action that goes on. From the admission on
// the record tells what becomes of the run, as for a write that is one call.
func answerAtAdmission(call context.Context, action preparedAction, open func(context.Context, preparedAction) (activityLaunch, error)) (activityLaunch, error) {
	ctx, release := FollowCaller(call)
	admitted := make(chan Recording, 1)
	action.Context = ctx
	action.admitted = func(recording Recording) {
		// A call that ended by now takes the run with it: open says so.
		if KeepRunning(ctx) == nil {
			admitted <- recording
		}
	}
	type opened struct {
		launch activityLaunch
		err    error
	}
	done := make(chan opened, 1)
	go func() {
		defer release()
		launch, err := open(ctx, action)
		done <- opened{launch, err}
	}()
	select {
	case recording := <-admitted:
		return activityLaunch{recording: recording, cancel: nil, start: nil}, nil
	case result := <-done:
		select {
		case recording := <-admitted:
			return activityLaunch{recording: recording, cancel: nil, start: nil}, nil
		default:
			return result.launch, result.err
		}
	}
}

func (h *Hub) runTrackedAction(pluginID string, action preparedAction, recording Recording, observer func(ActionSnapshot)) {
	ctx, stop := action.detachedContext()
	defer stop()
	if _, fix := ctx.Value(fixHooksKey{}).(fixHooks); fix {
		// A shutdown ends the observation of the run it waits for: the one notice then says that the outcome is unknown.
		counted, cancel := context.WithCancel(ctx)
		defer cancel()
		defer watchCancellation(h.consentLifetime, cancel)()
		ctx = counted
	}
	ctx, diagnostic := h.startActionDiagnostic(ctx, "resource.Action", actionDiagnosticFromContext(ctx).target)
	var err error
	defer func() { diagnostic.finish(ctx, "completion", err) }()
	_, _, err = h.executePreparedAction(ctx, pluginID, action, recording, observer, nil)
}

// A staged preparation may be abandoned. Commit and ask only when it starts.
func (h *Hub) runStagedAction(caller context.Context, pluginID string, action preparedAction, observer func(ActionSnapshot)) {
	ctx, stop := action.detachedLifetime()
	defer stop()
	ctx, diagnostic := h.startActionDiagnostic(ctx, "resource.Action", actionDiagnosticFromContext(ctx).target)
	var err error
	defer func() { diagnostic.finish(ctx, "completion", err) }()
	action.Context = ctx
	asked := askedInvocation(ctx)
	if asked {
		// A staged host operation can outlive its caller. An approval
		// cannot: it still belongs to the request until consent commits.
		consentCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		defer watchCancellation(caller, cancel)()
		action.Context = consentCtx
	}
	release, err := h.runs.reserveGrant(ctx)
	var recording Recording
	if err == nil {
		defer release()
		recording, err = h.admitExecution(action.source.Lifetime, pluginID, &action, nil, "", nil)
	}
	if err == nil && asked && caller.Err() != nil {
		err = caller.Err()
		recordPredispatchFailure(ctx, recording, err)
		action.consent.end()
	}
	if err != nil {
		if observer != nil {
			request, _ := invocation.FromContext(ctx)
			observer(predispatchSnapshot(err, request.ID()))
		}
		return
	}
	executionCtx, finish := context.WithTimeout(ctx, action.deadline())
	defer finish()
	_, _, err = h.executePreparedAction(executionCtx, pluginID, action, recording, observer, nil)
}
