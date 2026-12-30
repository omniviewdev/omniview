package actions

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const streamChannelBuffer = 16

// streamStopGrace is how long the end of a call that was not accepted waits for the plugin to take the request to stop.
const streamStopGrace = 2 * time.Second

type actionStreamEvent = sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]

type preparedStreamingActioner interface {
	StreamActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType, chan<- actionStreamEvent) error
}

// StreamAction commits a public handle only after concrete native provider ready.
// The producer owns its lifetime before it starts; request cancellation is bridged
// through the commit, never reparented after a request-bound producer has started.
func (h *Hub) StreamAction(ctx context.Context, pluginID string, input resourcev2.ActionRequest) (string, error) {
	ctx, end := telemetryutil.StartOp(ctx, resourceTracer(), "resource.StreamAction.Open",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(input.Route.Connection))
	var err error
	defer end(&err)
	id, err := h.streamAction(ctx, pluginID, input, nil)
	return id, err
}

// AdoptStreamAction installs a host observer before native-ready ownership commits.
// Its cancellation function requests provider cancellation without discarding observation.
func (h *Hub) AdoptStreamAction(ctx context.Context, pluginID string, input resourcev2.ActionRequest, observer func(ActionSnapshot)) (func() error, error) {
	id, err := h.streamAction(ctx, pluginID, input, observer)
	if err != nil {
		return nil, err
	}
	return func() error { return h.runs.requestCancellation(id) }, nil
}

func (h *Hub) streamAction(ctx context.Context, pluginID string, input resourcev2.ActionRequest, observer func(ActionSnapshot)) (string, error) {
	ctx, diagnostic, err := h.beginActionDiagnostic(ctx, "resource.StreamAction.Admission", pluginID, input)
	if err != nil {
		return "", err
	}
	defer func() { diagnostic.finish(ctx, "admission", err) }()
	ctx, err = h.admitActionPolicy(ctx, "resource.StreamAction", diagnostic.target)
	if err != nil {
		return "", err
	}
	id, err := h.openResolvedStream(ctx, pluginID, input, observer)
	// Committed handles own the producer independently of the open request.
	if err != nil {
		h.host.Finish(ctx, &err)
	}
	return id, err
}

func (h *Hub) openResolvedStream(ctx context.Context, pluginID string, input resourcev2.ActionRequest, observer func(ActionSnapshot)) (string, error) {
	request, admitted := invocation.FromContext(ctx)
	if admitted && !localKind(request.Principal().Kind()) {
		return "", resourcev2.NewError("UNSUPPORTED", "External resource actions must be unary.")
	}
	streaming := true
	action, cleanup, err := h.resolve(ctx, pluginID, input, &streaming)
	if err != nil {
		return "", err
	}
	defer cleanup()
	publication := streamPublic
	if observer != nil {
		publication = streamPrivate
	}
	id, _, err := h.openStream(ctx, pluginID, action, nil, "", observer, publication, nil)
	return id, err
}

type streamPublication uint8

const (
	streamPublic streamPublication = iota
	streamPrivate
	streamTracked
)

type bulkStreamAdmission struct {
	recording Recording
	proof     *bulkChildProof
	settled   chan struct{}
	held      chan struct{} // Closed when the member stalls or is paused, once.
}

//nolint:funlen,gocognit // The reservation, its deferred release and the producer's start share one scope.
func (h *Hub) openStream(ctx context.Context, pluginID string, action preparedAction, presentation *resourcev2.ActivityPresentation, parentID string, observer func(ActionSnapshot), publication streamPublication, batch *bulkStreamAdmission) (_ string, _ Recording, err error) {
	ctx, stopOpening := context.WithCancel(ctx)
	defer stopOpening()
	validators, err := compileActionEventValidators(action.Request.ExpectedDescriptor)
	if err != nil {
		return "", nil, err
	}
	dispatch, err := selectStreamDispatch(action)
	if err != nil {
		return "", nil, err
	}
	reservationCtx, cancel := action.detachedLifetime()
	request, _ := invocation.FromContext(ctx)
	reservation, err := h.runs.reserve(request, cancel)
	if err != nil {
		cancel()
		return "", nil, err
	}
	var opening streamEstablishment
	var producerDiagnostic *actionDiagnostic
	var recording Recording
	var transferred, nativeReply bool
	defer func() {
		if !transferred {
			sent := opening.abort(cancel)
			snapshot := streamOpeningFailure(reservation.request.ID(), err, sent, nativeReply, action.writes())
			h.finishStreamOpening(ctx, reservation, producerDiagnostic, recording, snapshot, err, sent, action.consent, batch != nil)
			// The call answers what the record says, as a run that is one call does.
			if sent && snapshot.Event.Type == sdkaction.EventUnknown {
				err = MarkOutcomeUnknown(err)
			}
		}
	}()

	recording, proof, err := h.admitStreamExecution(reservationCtx, pluginID, &action, presentation, parentID, reservation, batch)
	if err != nil {
		return "", recording, err
	}
	if action.admitted != nil {
		action.admitted(recording)
	}

	opening.recording = recording
	producerBase, stopProducer := context.WithTimeout(reservationCtx, action.deadline())
	defer func() {
		if !transferred {
			stopProducer()
		}
	}()
	producerCtx, cancelCause := context.WithCancelCause(producerBase)
	nativeStop := configureStreamReservation(producerCtx, reservation, action, cancelCause, recording, observer, publication != streamPublic)
	if batch != nil {
		record, hold := reservation.record, sync.OnceFunc(func() { close(batch.held) })
		reservation.record = func(snapshot ActionSnapshot) {
			record(snapshot)
			if hostactivity.Held(snapshot.Event.Run) {
				hold()
			}
		}
	}
	if nativeStop {
		opening.nativeStop = reservation.requestCancel
	}
	startup := actionStartupTimeout
	if action.writes() {
		startup = actionWriteStartupTimeout
	}
	stopBridge := opening.bridge(ctx, cancelCause, startup)
	defer stopBridge()
	defer func() {
		if !transferred && !nativeReply {
			opening.stopNative()
		}
	}()

	if descriptor := action.Request.ExpectedDescriptor; endsWithHost(descriptor) {
		if err = h.runs.track(reservation, &stoppableRun{
			plugin: reservation.provider, connection: request.Target().Connection, label: descriptor.Label, owner: descriptor.ConnectionOwner,
			where:     h.connectionName(cmp.Or(descriptor.ConnectionOwner, reservation.provider), request.Target().Connection),
			recording: recording, stopOpening: stopOpening, order: 0, awaited: false, within: batchIn(ctx),
		}); err != nil {
			return "", recording, err
		}
	} else if action.writes() {
		// Its first event is the answer that is outstanding.
		var answered func()
		answered, err = h.awaitAnswer(ctx, reservation.provider, descriptor.ConnectionOwner, descriptor.Label, recording, stopOpening)
		if err != nil {
			return "", recording, err
		}
		defer answered()
	}

	observationCtx, producerDiagnostic := h.startActionDiagnostic(producerBase, "resource.StreamAction", actionDiagnosticFromContext(ctx).target)
	producerDiagnostic.observationDone = make(chan struct{})
	producerCtx = trace.ContextWithSpan(producerCtx, producerDiagnostic.span)
	// Start waiting before the producer can send its first frame. This span
	// ends on native readiness or failure, not on stream termination.
	readyCtx, span := startActionStage(producerCtx, actionFirstEventSpan)
	inbox := h.startStreamProducer(ctx, producerCtx, &opening, producerDiagnostic, pluginID, action, dispatch, proof)
	fence := actionStreamFence{verify: action.Verify, invalidate: action.Invalidate, reads: !action.writes()}

	reservation.ready, nativeReply, err = inbox.awaitReady(ctx, readyCtx, &opening, validators, fence, reservation.request.ID())
	if err != nil && opening.expired.Load() {
		err = context.DeadlineExceeded // What the plugin says of the host's own stop is not why it ended.
	}
	endActionStage(span, err)
	if err != nil {
		return "", recording, err
	}
	handle, err := opening.commit(ctx, producerCtx, h.runs, reservation, fence.verify)
	if err != nil {
		return "", recording, err
	}
	transferred = true
	if publication == streamTracked && (nativeStop || reservation.detachOnly) {
		h.registerTrackedStreamStop(observationCtx, reservation.request, recording, handle.id, reservation.detachOnly)
	}
	go func() {
		if batch != nil {
			defer close(batch.settled)
		}
		defer stopProducer()
		h.runs.observeReady(handle)
		h.runActionStream(observationCtx, handle, inbox.events, inbox.result, inbox.completed, inbox.resultErr, validators, fence)
	}()
	return handle.id, recording, nil
}

func (h *Hub) admitStreamExecution(ctx context.Context, pluginID string, action *preparedAction, presentation *resourcev2.ActivityPresentation, parentID string, reservation *actionReservation, batch *bulkStreamAdmission) (Recording, *bulkChildProof, error) {
	if batch != nil {
		return batch.recording, batch.proof, h.runs.beginRecord(reservation)
	}
	recording, err := h.admitExecution(ctx, pluginID, action, presentation, parentID, reservation)
	return recording, nil, err
}

func configureStreamReservation(ctx context.Context, reservation *actionReservation, action preparedAction, cancelCause context.CancelCauseFunc, recording Recording, observer func(ActionSnapshot), private bool) bool {
	reservation.observer = observer
	reservation.private = private
	mode := action.Request.ExpectedDescriptor.Cancellation
	reservation.detachOnly = mode == sdkaction.CancellationDetach
	if recording != nil {
		reservation.record = func(snapshot ActionSnapshot) { recordActionSnapshot(recording, snapshot) }
		reservation.affected, _ = recording.(actionAffectedObserver)
		reservation.leave = func() *resourcev2.ActivityPresentation {
			said := recording.Current().Presentation
			said.Message = hostactivity.WorkGoesOn
			return &said
		}
	}
	canceller, ok := action.source.Provider.(resourcev2.ActionCanceller)
	if ok && action.ActionCancellation && action.Request.OperationID != "" && mode == sdkaction.CancellationStop {
		reservation.requestCancel = requestNativeCancellation(ctx, action.source.Lifetime, canceller, action.Request.OperationID, reservation.request.ID())
		return true
	}
	if recording != nil || observer != nil {
		reservation.requestCancel = func() error {
			// Interrupt a producer that has no native stop, but retain observation until a native
			// terminal reply, transport loss, or the execution deadline.
			cancelCause(context.Canceled)
			return nil
		}
	}
	return false
}

func (h *Hub) registerTrackedStreamStop(ctx context.Context, caller invocation.Request, recording Recording, handleID string, leavesWork bool) {
	r, ok := recording.(*nativeRecording)
	if !ok {
		return
	}
	principal := caller.Principal()
	if principal.Kind() != invocation.KindWindow || !caller.OwnedBy(ctx) || principal.WindowLifetime().Done() == nil {
		return
	}
	if leavesWork {
		r.service.StopLeavesWork(r.id)
	}
	if err := r.service.RegisterUserActionStop(r.owner, r.id, caller, func() error {
		return h.runs.requestCancellation(handleID)
	}); err != nil {
		// The native stream is already committed; losing the stop control
		// cannot turn its accepted launch into a failure.
		actionDiagnosticFromContext(ctx).record(ctx, "stop_registration", resourceOutcomeError, err)
	}
}

func (h *Hub) finishStreamOpening(ctx context.Context, reservation *actionReservation, producerDiagnostic *actionDiagnostic, recording Recording, snapshot ActionSnapshot, err error, sent bool, consent *pendingConsent, batch bool) {
	if reservation.record != nil {
		if sent {
			reservation.record(snapshot)
		} else if batch {
			recordBulkPredispatchSnapshot(recording, snapshot)
		} else {
			recordPredispatchSnapshot(recording, snapshot)
		}
	}
	consent.end()
	// Retirement waits for durable delivery, not native producer exit or a
	// voluntary observer. Never hold an establishment lock across delivery.
	h.runs.release(reservation)
	if reservation.record != nil {
		if snapshot.Event.Type == sdkaction.EventUnknown {
			actionDiagnosticFromContext(ctx).record(ctx, "observation", "unknown", err)
		}
		if reservation.observer != nil {
			reservation.observer(snapshot)
		}
	}
	if producerDiagnostic != nil {
		close(producerDiagnostic.observationDone)
	}
}

func streamOpeningFailure(requestID string, err error, sent, nativeReply, writes bool) ActionSnapshot {
	if !sent {
		return predispatchSnapshot(err, requestID)
	}
	var event ActionEventDTO
	if nativeReply {
		event = nativeActionFailureEvent(err, requestID, writes)
	} else {
		event = unobservedActionEvent(err, requestID)
	}
	return ActionSnapshot{Sequence: 1, Terminal: true, Event: event, ResultUnavailable: false}
}

// streamEstablishment serializes the cancellation bridge, the dispatch gate and
// the ready transfer. It never holds its lock across provider or observer calls.
type streamEstablishment struct {
	mu         sync.Mutex
	deadline   time.Time
	dispatched bool
	committed  bool
	recording  Recording
	// nativeStop asks the plugin to stop the action, and is nil when it cannot be asked. It is set before the bridge.
	nativeStop func() error
	stopOnce   sync.Once
	expired    atomic.Bool // The host waited too long for readiness.
}

// stopNative asks the plugin once to stop an action that was sent and will not be accepted. It comes before the end of the call: a plugin
// that only loses its caller may go on with work that outlives a lost host. A plugin that does not answer holds the end for streamStopGrace.
func (s *streamEstablishment) stopNative() {
	if s.nativeStop == nil || !s.wasDispatched() {
		return
	}
	s.stopOnce.Do(func() {
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = s.nativeStop() // The call ends next, whatever the plugin says.
		}()
		grace := time.NewTimer(streamStopGrace)
		defer grace.Stop()
		select {
		case <-done:
		case <-grace.C:
		}
	})
}

func (s *streamEstablishment) bridge(ctx context.Context, cancel context.CancelCauseFunc, startup time.Duration) func() {
	s.deadline = time.Now().Add(startup)
	// Once ctx or the deadline ended, checkOpen lets nothing be sent or committed any more, so the lock need not be held for the plugin's answer.
	cancelOpening := func(err error) {
		s.mu.Lock()
		committed := s.committed
		s.mu.Unlock()
		if !committed {
			s.stopNative()
			cancel(err)
		}
	}
	stopOpen := context.AfterFunc(ctx, func() { cancelOpening(ctx.Err()) })
	expiry := time.AfterFunc(startup, func() {
		s.expired.Store(true)
		cancelOpening(context.DeadlineExceeded)
	})
	return func() {
		expiry.Stop()
		stopOpen()
	}
}

func (s *streamEstablishment) checkOpen(ctx, producerCtx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if cause := context.Cause(producerCtx); cause != nil {
		return cause
	}
	if !time.Now().Before(s.deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

// stillOpen reports that nothing has ended the opening, for a second send: a plugin is asked to stop before producerCtx ends.
func (s *streamEstablishment) stillOpen(ctx, producerCtx context.Context) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkOpen(ctx, producerCtx) == nil
}

func (s *streamEstablishment) beginDispatch(ctx, producerCtx context.Context, action preparedAction, proof *bulkChildProof) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.checkOpen(ctx, producerCtx)
	if err == nil {
		err = keepWrite(ctx, action)
	}
	if err == nil {
		err = action.consent.commit()
	}
	if err == nil && proof != nil {
		err = proof.consume(producerCtx, ctx, action.Request)
	}
	s.dispatched = err == nil
	if s.dispatched {
		markDispatched(s.recording)
	}
	return err
}

func (s *streamEstablishment) commit(ctx, producerCtx context.Context, runs *Runs, reservation *actionReservation, verify func(context.Context) error) (*actionHandle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkOpen(ctx, producerCtx); err != nil {
		return nil, err
	}
	if err := verify(producerCtx); err != nil {
		return nil, err
	}
	handle, err := runs.commit(producerCtx, reservation)
	s.committed = err == nil
	return handle, err
}

func (s *streamEstablishment) wasDispatched() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dispatched
}

func (s *streamEstablishment) abort(cancel context.CancelFunc) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	cancel()
	return s.dispatched
}

func selectStreamDispatch(action preparedAction) (preparedStreamingActioner, error) {
	streamer, ok := action.source.Provider.(preparedStreamingActioner)
	if !ok {
		return nil, ErrCannotRunActions
	}
	return streamer, nil
}

type streamInbox struct {
	events    <-chan actionStreamEvent
	result    <-chan error
	completed bool
	resultErr error
}

func (h *Hub) startStreamProducer(ctx, producerCtx context.Context, opening *streamEstablishment, diagnostic *actionDiagnostic, pluginID string, action preparedAction, dispatch preparedStreamingActioner, proof *bulkChildProof) streamInbox {
	events := make(chan actionStreamEvent, streamChannelBuffer)
	result := make(chan error, 1)
	go func() {
		var producerErr error
		defer func() {
			<-diagnostic.observationDone
			diagnostic.finish(producerCtx, "producer_completion", producerErr)
		}()
		producerErr = h.produceStream(ctx, producerCtx, opening, pluginID, action, dispatch, events, proof)
		result <- producerErr
	}()
	return streamInbox{events: events, result: result, completed: false, resultErr: nil}
}

func (h *Hub) produceStream(ctx, producerCtx context.Context, opening *streamEstablishment, pluginID string, action preparedAction, dispatch preparedStreamingActioner, events chan<- actionStreamEvent, proof *bulkChildProof) (retErr error) {
	if err := h.validateActionDispatch(producerCtx, pluginID, action, false); err != nil {
		return err
	}
	pass, err := h.mayDispatch(producerCtx, pluginID, action)
	if err != nil {
		return err
	}
	if err = opening.beginDispatch(ctx, producerCtx, action, proof); err != nil {
		return err
	}
	producerCtx, span := startActionStage(producerCtx, actionDispatchSpan)
	defer func() { endActionStage(span, retErr) }()
	err = action.sendStream(producerCtx, pluginID, pass, dispatch, events)
	// The proof is of a stream that the plugin did not begin, so it has sent no event.
	if again, moved := h.toSendAgain(producerCtx, pluginID, action, err); moved && opening.stillOpen(ctx, producerCtx) {
		action = again
		sending := catalogContext(producerCtx, action.Request.Route, action.observation.key.stamp.Revision)
		next, refused := h.mayDispatch(sending, pluginID, action)
		switch {
		case refused != nil:
			err = refused
		case !Stopped(producerCtx) && opening.stillOpen(ctx, producerCtx): // Else the plugin's proof that nothing was made stands.
			pass = next
			err = action.sendStream(sending, pluginID, pass, dispatch, events)
		}
	}
	err = UnsentIfStopped(producerCtx, err)
	if resourcev2.ErrorCode(err) == actionResetRequired {
		action.Invalidate()
	}
	return err
}

func (in *streamInbox) awaitReady(ctx, producerCtx context.Context, opening *streamEstablishment, validators actionEventValidators, fence actionStreamFence, requestID string) (*resourcev2.ActivityPresentation, bool, error) {
	for {
		if in.completed && len(in.events) == 0 {
			reply, err := in.endedBeforeReady(producerCtx, opening.wasDispatched(), fence.verify)
			return nil, reply, err
		}
		select {
		case <-producerCtx.Done():
			return nil, false, context.Cause(producerCtx)
		case in.resultErr = <-in.result:
			in.completed = true
			in.result = nil
		case event, ok := <-in.events:
			if !ok {
				// A transport may close the event channel before its result arrives.
				in.events = nil
				continue
			}
			return checkStreamReady(ctx, producerCtx, event, validators, fence, requestID)
		}
	}
}

func (in *streamInbox) endedBeforeReady(ctx context.Context, dispatched bool, verify func(context.Context) error) (bool, error) {
	// The host's own refusal of a second send is of no source that could have moved.
	if dispatched && !apperror.IsNotSent(in.resultErr) {
		if err := verify(ctx); err != nil {
			return false, err
		}
	}
	if in.resultErr != nil {
		return true, in.resultErr
	}
	return false, actionProtocolError("The provider ended before accepting the action.")
}

func checkStreamReady(ctx, producerCtx context.Context, event actionStreamEvent, validators actionEventValidators, fence actionStreamFence, requestID string) (*resourcev2.ActivityPresentation, bool, error) {
	if event.Type != sdkaction.EventReady && event.Type != sdkaction.EventError {
		return nil, false, actionProtocolError("The provider did not establish the action protocol.")
	}
	safe, eventErr := actionEvent(event, validators, requestID)
	if eventErr != nil {
		if safe.Type == "" {
			return nil, false, eventErr
		}
		actionDiagnosticFromContext(ctx).record(ctx, "payload", "omitted", eventErr)
	}
	if safe.Type == sdkaction.EventError {
		if resourcev2.ErrorCode(event.Error) == actionResetRequired {
			fence.invalidate()
		}
		if err := fence.verify(producerCtx); err != nil {
			return nil, false, err
		}
		return nil, true, event.Error
	}
	if safe.Run != nil && safe.Activity != nil {
		safe.Activity.Run = safe.Run // The copy of the event is private; splitRun takes it out again.
	}
	return safe.Activity, false, nil
}

// Concurrent stop requests share one RPC result. After an RPC error, only a
// new explicit stop request can try again.
func requestNativeCancellation(ctx, lifetime context.Context, provider resourcev2.ActionCanceller, operationID, requestID string) func() error {
	type attempt struct {
		done chan struct{}
		err  error
	}
	var mu sync.Mutex
	var inFlight *attempt
	var delivered bool
	return func() error {
		mu.Lock()
		if delivered {
			mu.Unlock()
			return nil
		}
		if pending := inFlight; pending != nil {
			mu.Unlock()
			<-pending.done
			return pending.err
		}
		pending := &attempt{done: make(chan struct{}), err: nil}
		inFlight = pending
		mu.Unlock()

		pending.err = sendNativeCancellation(ctx, lifetime, provider, operationID, requestID)

		mu.Lock()
		delivered = pending.err == nil
		inFlight = nil
		close(pending.done)
		mu.Unlock()
		return pending.err
	}
}

func sendNativeCancellation(ctx, lifetime context.Context, provider resourcev2.ActionCanceller, operationID, requestID string) error {
	// A confirmed terminal can close the producer before this RPC replies.
	// Let the acknowledgement survive the producer, not its generation.
	cancelCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), actionStartupTimeout)
	defer stop()
	unlink := context.AfterFunc(lifetime, stop)
	defer unlink()
	if err := lifetime.Err(); err != nil {
		return apperror.ForResource(err, requestID)
	}
	// Only the stream reports a terminal outcome. A nil error, even with a
	// false response, means the provider handled the request.
	if _, err := provider.CancelAction(cancelCtx, operationID); err != nil {
		app := apperror.ForResource(err, requestID)
		app.Err = nil
		return app
	}
	return nil
}

func actionProtocolError(detail string) error {
	return &resourcev2.ResourceOperationError{Err: nil, Code: "PROVIDER_ERROR", Title: "Provider operation failed", Message: detail, Suggestions: nil}
}

type actionEventValidators struct {
	progress *sdkaction.Validator
	output   *sdkaction.Validator
}

func compileActionEventValidators(descriptor *sdkaction.Descriptor) (actionEventValidators, error) {
	var validators actionEventValidators
	if descriptor == nil {
		return validators, nil
	}
	var err error
	if descriptor.ProgressSchema != nil {
		validators.progress, err = resourcev2.CompileSchema(*descriptor.ProgressSchema)
		if err != nil {
			return actionEventValidators{}, err
		}
	}
	if descriptor.OutputSchema != nil {
		validators.output, err = resourcev2.CompileSchema(*descriptor.OutputSchema)
		if err != nil {
			return actionEventValidators{}, err
		}
	}
	return validators, nil
}

// splitRun takes the run out of a presentation: it has its own bounds, and takes no part in the budget of a snapshot.
func splitRun(activity *resourcev2.ActivityPresentation) (*resourcev2.ActivityPresentation, *resourcev2.ActivityRun) {
	if activity == nil || activity.Run == nil {
		return activity, nil
	}
	return new(activity.WithoutRun()), activity.Run
}

// actionEvent validates the event before bounding its snapshot. A nonempty DTO
// with an error preserves a valid ready or terminal event without its payload.
func actionEvent(event actionStreamEvent, validators actionEventValidators, requestID string) (ActionEventDTO, error) {
	validator, err := actionEventValidator(event, validators)
	if err != nil {
		return ActionEventDTO{}, err
	}
	if validator != nil && event.Data != nil {
		if validationErr := resourcev2.ValidateCompiledSchemaValue(validator, *event.Data); validationErr != nil {
			return ActionEventDTO{}, validationErr
		}
	}
	if event.Activity != nil {
		event.Activity = new(event.Activity.WithReceivedRun()) // A run is only shown: nothing in it ends the action.
		if validationErr := resourcev2.ValidateActivityPresentation(*event.Activity); validationErr != nil {
			return ActionEventDTO{}, actionProtocolError("The provider sent invalid activity presentation.")
		}
	}
	activity, run := splitRun(event.Activity)
	safe := ActionEventDTO{Type: event.Type, Data: event.Data, Error: nil, Activity: activity, Run: run}
	if event.Error != nil {
		safe.Error = apperror.ForResource(event.Error, requestID)
		safe.Error.Err = nil
	}
	if event.Data == nil && event.Activity == nil {
		return safe, nil
	}
	// Check the wire budget and make a private copy of provider-owned fields.
	// Value's JSON encoding validates its tagged shape even without a schema.
	encoded, err := json.Marshal(ActionSnapshot{Sequence: maxActionSnapshotSequence, Event: safe, Terminal: true, ResultUnavailable: false})
	if err != nil {
		return ActionEventDTO{}, actionProtocolError("The provider sent invalid action data.")
	}
	if len(encoded) > actionSnapshotBudget {
		limitErr := apperror.New(apperror.TypeResourceLimit, http.StatusTooManyRequests, "Resource limit", "The action snapshot exceeds the host budget.")
		if event.Type == sdkaction.EventProgress {
			return ActionEventDTO{}, limitErr
		}
		return ActionEventDTO{Type: safe.Type, Data: nil, Error: safe.Error, Activity: nil, Run: safe.Run}, limitErr
	}
	var snapshot ActionSnapshot
	if err = json.Unmarshal(encoded, &snapshot); err != nil {
		return ActionEventDTO{}, err
	}
	snapshot.Event.Run = safe.Run
	return snapshot.Event, nil
}

func actionEventValidator(event actionStreamEvent, validators actionEventValidators) (*sdkaction.Validator, error) {
	if event.Affected != nil {
		return nil, actionProtocolError("The provider mixed affected-resource evidence with another event.")
	}
	var validator *sdkaction.Validator
	switch event.Type {
	case sdkaction.EventReady, sdkaction.EventCancelled:
		if event.Data != nil || event.Error != nil {
			return nil, actionProtocolError("The provider sent unexpected action data or error.")
		}
	case sdkaction.EventProgress:
		if event.Error != nil || (event.Data == nil && event.Activity == nil) {
			return nil, actionProtocolError("The provider sent invalid action progress.")
		}
		validator = validators.progress
	case sdkaction.EventComplete:
		if event.Error != nil {
			return nil, actionProtocolError("The provider attached an error to a completed action.")
		}
		validator = validators.output
	case sdkaction.EventError:
		if event.Data != nil || event.Error == nil {
			return nil, actionProtocolError("The provider sent an invalid action error.")
		}
	case sdkaction.EventUnknown:
		if event.Data != nil {
			return nil, actionProtocolError("The provider attached data to an unknown action outcome.")
		}
	default:
		return nil, actionProtocolError("The provider sent an invalid action event.")
	}
	return validator, nil
}

type actionStreamFence struct {
	verify     func(context.Context) error
	invalidate func()
	// reads says that the action changes nothing.
	reads bool
}

func (h *Hub) runActionStream(ctx context.Context, handle *actionHandle, events <-chan actionStreamEvent, result <-chan error, completed bool, resultErr error, validators actionEventValidators, fence actionStreamFence) {
	diagnostic := actionDiagnosticFromContext(ctx)
	if diagnostic != nil && diagnostic.observationDone != nil {
		defer close(diagnostic.observationDone)
	}
	var affected sdkaction.AffectedSequence
	for {
		if completed && len(events) == 0 {
			// EOF or an RPC error without a validated terminal event does
			// not establish the native mutation's outcome.
			h.loseStreamObservation(ctx, handle, diagnostic, resultErr)
			return
		}
		select {
		case <-handle.observationDone:
			diagnostic.record(ctx, "observation", "closed", nil)
			return
		case <-ctx.Done():
			h.loseStreamObservation(ctx, handle, diagnostic, context.Cause(ctx))
			return
		case resultErr = <-result:
			completed = true
			result = nil
		case event, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if h.observeActionStreamEvent(ctx, handle, diagnostic, event, validators, fence, &affected) {
				return
			}
		}
	}
}

func (h *Hub) loseStreamObservation(ctx context.Context, handle *actionHandle, diagnostic *actionDiagnostic, err error) {
	diagnostic.record(ctx, "observation", "unknown", err)
	h.runs.update(handle, unobservedActionEvent(err, handle.request.ID()), true)
}

// observeActionStreamEvent reports whether the stream observation has ended.
func (h *Hub) observeActionStreamEvent(ctx context.Context, handle *actionHandle, diagnostic *actionDiagnostic, event actionStreamEvent, validators actionEventValidators, fence actionStreamFence, affected *sdkaction.AffectedSequence) bool {
	if event.Type == sdkaction.EventAffected {
		if event.Data != nil || event.Error != nil || event.Activity != nil || affected.Accept(event.Affected) != nil {
			h.loseStreamObservation(ctx, handle, diagnostic, actionProtocolError("The provider sent invalid affected-resource evidence."))
			return true
		}
		if err := h.runs.observeAffected(ctx, handle, event.Affected, fence.verify); err != nil {
			h.loseStreamObservation(ctx, handle, diagnostic, err)
			return true
		}
		return false
	}
	if event.Type == sdkaction.EventReady {
		h.loseStreamObservation(ctx, handle, diagnostic, actionProtocolError("The provider repeated action readiness."))
		return true
	}
	safe, err := actionEvent(event, validators, handle.request.ID())
	if err != nil {
		if safe.Type == "" {
			h.loseStreamObservation(ctx, handle, diagnostic, err)
			return true
		}
		diagnostic.record(ctx, "payload", "omitted", err)
	}
	if verifyErr := fence.verify(ctx); verifyErr != nil {
		h.loseStreamObservation(ctx, handle, diagnostic, verifyErr)
		return true
	}
	if safe.Error != nil && safe.Error.Code == actionResetRequired {
		fence.invalidate()
	}
	// Where neither a proof of the plugin nor the class of its error says how the write ended, nobody knows. A run that ends itself as partly done says in its own words what was done.
	if !fence.reads && safe.Type == sdkaction.EventError && resourcev2.ErrorCode(event.Error) != "PARTIAL_RESULT" && unsettled(event.Error) {
		lost := unobservedActionEvent(event.Error, handle.request.ID())
		lost.Activity, lost.Run = safe.Activity, safe.Run
		// What the plugin said of why stays: it is what a person can act on.
		if resourcev2.ErrorCode(event.Error) != actionCancelledCode && safe.Error.Detail != "" {
			lost.Error.Detail = uncertainAction + " " + safe.Error.Detail
		}
		safe = lost
	}
	safe.wroteNothing = resourcev2.IsWriteRefused(event.Error)
	outcome, terminal := safe.Type.Outcome()
	h.runs.update(handle, safe, terminal)
	if !terminal {
		return false
	}

	label := telemetryutil.OutcomeSuccess
	var diagnosticErr error
	if event.Error != nil {
		diagnosticErr = event.Error
	}
	switch outcome {
	case sdkaction.OutcomeFailed:
		label = resourceOutcomeError
	case sdkaction.OutcomeCancelled:
		label, diagnosticErr = telemetryutil.OutcomeCanceled, context.Canceled
	case sdkaction.OutcomeUnknown:
		label = string(outcome)
	case sdkaction.OutcomeSucceeded, sdkaction.OutcomeDenied:
		// Complete keeps the success label. Denial has no stream event.
	}
	diagnostic.record(ctx, "terminal", label, diagnosticErr)
	return true
}

func (h *Hub) actionInvocation(ctx context.Context, id, operation string) (context.Context, error) {
	handle, err := h.runs.owned(ctx, id)
	if err != nil {
		return ctx, apperror.ForResource(err, uuid.NewString())
	}
	return h.host.Admit(ctx, operation, handle.request.Target())
}

func (h *Hub) AttachStreamAction(ctx context.Context, id string) (ActionSnapshot, error) {
	ctx, end := telemetryutil.StartOp(ctx, resourceTracer(), "resource.AttachStreamAction")
	var err error
	defer end(&err)
	ctx, err = h.actionInvocation(ctx, id, "resource.AttachStreamAction")
	if err != nil {
		return ActionSnapshot{}, err
	}
	snapshot, err := h.runs.attach(ctx, id)
	h.host.Finish(ctx, &err)
	return snapshot, err
}

func (h *Hub) CancelStreamAction(ctx context.Context, id string) error {
	ctx, end := telemetryutil.StartOp(ctx, resourceTracer(), "resource.CancelStreamAction")
	var err error
	defer end(&err)
	ctx, err = h.actionInvocation(ctx, id, "resource.CancelStreamAction")
	if err != nil {
		return err
	}
	err = h.runs.cancelOwned(ctx, id)
	h.host.Finish(ctx, &err)
	return err
}
