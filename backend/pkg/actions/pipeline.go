package actions

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Host bridges resource invocation and provider ownership into the action pipeline.
type Host interface {
	Admit(context.Context, string, invocation.Target) (context.Context, error)
	Finish(context.Context, *error)
	Acquire(context.Context, string, resourcev2.AccessRoute) (Source, func(), error)
	Log(context.Context, string, ...any)
}

// Hub owns resource action admission, execution and run observation.
type Hub struct {
	host     Host
	runs     *Runs
	registry *Registry
	recorder Recorder
	tracer   trace.Tracer
}

func New(host Host, emit func(string, ActionSnapshot)) *Hub {
	return &Hub{host: host, runs: newRuns(emit), registry: NewRegistry(), recorder: nil, tracer: resourceTracer()}
}

func (h *Hub) Runs() *Runs         { return h.runs }
func (h *Hub) Registry() *Registry { return h.registry }

// SetRecorder configures durable writes before the hub begins serving requests.
func (h *Hub) SetRecorder(recorder Recorder) { h.recorder = recorder }

type preparedActioner interface {
	ActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (resourcev2.Value, error)
}

const actionExecutionDeadline = 600 * time.Second

func (a preparedAction) writes() bool {
	effect := a.Request.ExpectedDescriptor.Effect
	return effect == sdkaction.EffectWrite || effect == sdkaction.EffectDestructive
}

func (a preparedAction) deadline() time.Duration {
	if seconds := a.Request.ExpectedDescriptor.DeadlineSeconds; seconds != 0 {
		return time.Duration(seconds) * time.Second
	}
	return actionExecutionDeadline
}

// detachedContext keeps the admitted invocation and route but transfers ownership
// of execution to the provider generation and the descriptor's deadline.
func (a preparedAction) detachedContext() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(a.Context), a.deadline())
	stop := context.AfterFunc(a.source.Lifetime, cancel)
	return ctx, func() { stop(); cancel() }
}

func (h *Hub) checkStart(ctx context.Context, pluginID string, a preparedAction) error {
	if h.runs.Blocked(pluginID) {
		return unavailableAction()
	}
	return a.Check(ctx)
}

func missingRecorder() error {
	return resourcev2.NewError("UNAVAILABLE", "Durable action recording is unavailable.")
}

// beginRecording commits activity for an admitted write action.
func (h *Hub) beginRecording(ctx context.Context, pluginID string, a *preparedAction, presentation *sdkactivity.Presentation, parentID string, pending *actionReservation) (Recording, error) {
	if h.recorder == nil {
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
	// Activity IDs can be observed across windows. Keep stop callbacks on
	// owner-bound action handles until the activity surface authenticates owners.
	recording, err := h.recorder.Begin(pluginID, a.Request, presentation, parentID)
	if err != nil {
		return nil, err
	}
	if a.ActionCancellation {
		a.Request.OperationID = recording.ID()
	}
	return recording, nil
}

func (h *Hub) Action(ctx context.Context, pluginID string, input resourcev2.ActionRequest) (_ resourcev2.Value, retErr error) {
	ctx, diagnostic := h.beginActionDiagnostic(ctx, "resource.Action", pluginID, input)
	defer func() { diagnostic.finish(ctx, "completion", retErr) }()
	ctx, err := h.host.Admit(ctx, "resource.Action", diagnostic.target)
	if err != nil {
		return resourcev2.Value{}, err
	}
	defer h.host.Finish(ctx, &retErr)
	streaming := false
	action, cleanup, err := h.resolve(ctx, pluginID, input, &streaming)
	if err != nil {
		return resourcev2.Value{}, err
	}
	defer cleanup()
	var recording Recording
	if action.writes() {
		recording, err = h.beginRecording(action.Context, pluginID, &action, nil, "", nil)
		if err != nil {
			return resourcev2.Value{}, err
		}
	}
	executionCtx, stop := context.WithTimeout(action.Context, action.deadline())
	defer stop()
	return h.executePreparedAction(executionCtx, pluginID, action, recording, nil)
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

func (h *Hub) executePreparedAction(ctx context.Context, pluginID string, action preparedAction, recording Recording, observer func(ActionSnapshot)) (resourcev2.Value, error) {
	var observation *unaryObservation
	if recording != nil || observer != nil {
		request, _ := invocation.FromContext(ctx)
		observation = &unaryObservation{delivered: sync.Once{}, requestID: request.ID(), recording: recording, observer: observer}
	}
	prepared, hasPrepared := action.source.Provider.(preparedActioner)
	usePrepared := hasPrepared && action.PreparedActions
	var admissionErr error
	if !usePrepared {
		admissionErr = action.revalidate(ctx)
	}
	if admissionErr == nil {
		admissionErr = h.checkStart(ctx, pluginID, action)
	}
	if admissionErr != nil {
		if observation != nil {
			observation.publish(ctx, failedActionEvent(admissionErr, observation.requestID), false, admissionErr)
		}
		return resourcev2.Value{}, admissionErr
	}
	if observation != nil {
		stop := context.AfterFunc(ctx, func() {
			observation.publish(ctx, actionObservationLostEvent(observation.requestID), false, ctx.Err())
		})
		defer stop()
	}

	value, replyErr := action.callUnary(ctx, prepared, usePrepared)
	if resourcev2.ErrorCode(replyErr) == actionResetRequired {
		action.Invalidate()
	}
	if validationErr := action.validateUnaryReply(ctx, value, replyErr); validationErr != nil {
		if observation != nil {
			observation.publish(ctx, unobservedActionEvent(validationErr, observation.requestID), false, validationErr)
		}
		return resourcev2.Value{}, validationErr
	}
	if replyErr != nil {
		if observation != nil {
			observation.publish(ctx, nativeActionFailureEvent(replyErr, observation.requestID, hasPrepared && !usePrepared), false, replyErr)
		}
		return resourcev2.Value{}, replyErr
	}
	if observation != nil {
		observation.complete(ctx, &value)
	}
	return value, nil
}

func (a preparedAction) callUnary(ctx context.Context, prepared preparedActioner, usePrepared bool) (resourcev2.Value, error) {
	if usePrepared {
		return prepared.ActionPrepared(ctx, a.Request, a.Type)
	}
	provider, ok := a.source.Provider.(resourcev2.Actioner)
	if !ok {
		return resourcev2.Value{}, actionRegistryUnsupported()
	}
	return provider.Action(ctx, a.Request)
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

func (o *unaryObservation) complete(ctx context.Context, value *resourcev2.Value) {
	complete := ActionEventDTO{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
	if o.observer == nil {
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

// Legacy servers use the same reset code for admission and for a catalog fence
// after the action ran. Once dispatched, the host cannot distinguish those cases.
func nativeActionFailureEvent(err error, requestID string, legacyRemote bool) ActionEventDTO {
	var unknown interface{ ActionOutcomeUnknown() bool }
	if errors.As(err, &unknown) && unknown.ActionOutcomeUnknown() {
		return unobservedActionEvent(err, requestID)
	}
	var reply *resourcev2.ResourceOperationError
	if !errors.As(err, &reply) || reply == nil || reply.Code == "INTERNAL" || !resourcev2.IsErrorCode(reply.Code) {
		return unobservedActionEvent(err, requestID)
	}
	if legacyRemote && reply.Code == actionResetRequired {
		return unobservedActionEvent(err, requestID)
	}
	if reply.Code == "CANCELLED" {
		return ActionEventDTO{Type: sdkaction.EventCancelled, Data: nil, Error: nil, Activity: nil}
	}
	return failedActionEvent(err, requestID)
}

func unobservedActionEvent(err error, requestID string) ActionEventDTO {
	event := actionObservationLostEvent(requestID)
	if resourcev2.ErrorCode(err) == actionResetRequired {
		event.Error.Code = actionResetRequired
	}
	return event
}

func failedActionEvent(err error, requestID string) ActionEventDTO {
	app := apperror.ForResource(err, requestID)
	app.Err = nil
	return ActionEventDTO{Type: sdkaction.EventError, Data: nil, Error: app, Activity: nil}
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
// Unary actions return after the activity commits; streams also wait for readiness.
func (h *Hub) StartResourceAction(ctx context.Context, input sdkactivity.StartResourceActionRequest) (sdkactivity.Record, error) {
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

func (h *Hub) startTrackedAction(ctx context.Context, pluginID string, input resourcev2.ActionRequest, presentation *sdkactivity.Presentation, parentID string, observer func(ActionSnapshot), staged bool) (activityLaunch, error) {
	ctx, diagnostic := h.beginActionDiagnostic(ctx, "resource.Action.Prepare", pluginID, input)
	var err error
	defer func() { diagnostic.finish(ctx, "admission", err) }()
	ctx, err = h.host.Admit(ctx, "resource.Action", diagnostic.target)
	var launch activityLaunch
	if err != nil {
		return launch, err
	}
	launch, err = h.launchTrackedAction(ctx, pluginID, input, presentation, parentID, observer, staged, diagnostic.target)
	if err != nil {
		h.host.Finish(ctx, &err)
	}
	return launch, err
}

func (h *Hub) launchTrackedAction(ctx context.Context, pluginID string, input resourcev2.ActionRequest, presentation *sdkactivity.Presentation, parentID string, observer func(ActionSnapshot), staged bool, target invocation.Target) (activityLaunch, error) {
	var launch activityLaunch
	request, _ := invocation.FromContext(ctx)
	if request.Principal().Origin() == invocation.ExternalAgent {
		return launch, apperror.Forbidden("Access denied", "Tracked resource actions require a local invocation.")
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
		return h.startTrackedStream(pluginID, action, presentation, parentID, observer, target)
	}
	if staged {
		if startErr := h.checkStart(action.Context, pluginID, action); startErr != nil {
			return launch, startErr
		}
		launch.start = sync.OnceFunc(func() {
			go h.runTrackedAction(pluginID, action, nil, observer)
		})
		return launch, nil
	}
	recording, err := h.beginRecording(action.Context, pluginID, &action, presentation, parentID, nil)
	if err != nil {
		return launch, err
	}
	launch.recording = recording
	if contextErr := ctx.Err(); contextErr != nil {
		recordActionSnapshot(recording, failedActionSnapshot(contextErr, request.ID()))
		return launch, contextErr
	}
	go h.runTrackedAction(pluginID, action, recording, observer)
	return launch, nil
}

func (h *Hub) startTrackedStream(pluginID string, action preparedAction, presentation *sdkactivity.Presentation, parentID string, observer func(ActionSnapshot), target invocation.Target) (activityLaunch, error) {
	streamCtx, diagnostic := h.startActionDiagnostic(action.Context, "resource.StreamAction.Admission", target)
	var err error
	defer func() { diagnostic.finish(streamCtx, "admission", err) }()
	streamCtx, err = h.host.Admit(streamCtx, "resource.StreamAction", diagnostic.target)
	var launch activityLaunch
	if err != nil {
		return launch, err
	}
	action.Context = streamCtx
	id, recording, err := h.openStream(streamCtx, pluginID, action, presentation, parentID, observer, true)
	launch.recording = recording
	if err != nil {
		h.host.Finish(streamCtx, &err)
	} else {
		launch.cancel = func() error { return h.runs.requestCancellation(id) }
	}
	return launch, err
}

func (h *Hub) runTrackedAction(pluginID string, action preparedAction, recording Recording, observer func(ActionSnapshot)) {
	ctx, stop := action.detachedContext()
	defer stop()
	ctx, diagnostic := h.startActionDiagnostic(ctx, "resource.Action", actionDiagnosticFromContext(ctx).target)
	var err error
	defer func() { diagnostic.finish(ctx, "completion", err) }()
	if recording == nil {
		// A staged preparation may be abandoned. Commit only when it starts.
		recording, err = h.beginRecording(ctx, pluginID, &action, nil, "", nil)
		if err != nil {
			if observer != nil {
				request, _ := invocation.FromContext(ctx)
				observer(failedActionSnapshot(err, request.ID()))
			}
			return
		}
	}
	_, err = h.executePreparedAction(ctx, pluginID, action, recording, observer)
}
