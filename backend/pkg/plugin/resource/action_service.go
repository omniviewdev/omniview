package resource

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// StreamAction commits a public handle only after concrete native provider ready.
// The producer owns its lifetime before it starts; request cancellation is bridged
// through the commit, never reparented after a request-bound producer has started.
func (c *controller) StreamAction(ctx context.Context, pluginID string, input resource.ActionRequest) (id string, retErr error) {
	ctx, end := h3StartOperation(ctx, "resource.StreamAction.Open",
		attribute.String("plugin_id", pluginID),
		attribute.String("connection_id", input.Route.Connection),
	)
	defer end(&retErr)
	return c.streamAction(ctx, pluginID, input, nil)
}

// AdoptStreamAction installs a host observer before native-ready ownership commits.
// Its cancellation function requests provider cancellation without discarding observation.
func (c *controller) AdoptStreamAction(ctx context.Context, pluginID string, input resource.ActionRequest, observer func(ActionSnapshot)) (func() error, error) {
	id, err := c.streamAction(ctx, pluginID, input, observer)
	if err != nil {
		return nil, err
	}
	return func() error { return c.actions.requestCancellation(id) }, nil
}

func (c *controller) streamAction(ctx context.Context, pluginID string, input resource.ActionRequest, observer func(ActionSnapshot)) (id string, retErr error) {
	ctx, admission := c.beginActionDiagnostic(ctx, "resource.StreamAction.Admission", pluginID, input)
	defer func() { admission.finish(ctx, "admission", retErr) }()
	ctx, err := c.admit(ctx, "resource.StreamAction", actionTarget(pluginID, input))
	if err != nil {
		return "", err
	}
	defer func() {
		// Committed handles own the producer independently of the open request.
		if retErr != nil {
			finishResource(ctx, &retErr)
		}
	}()
	if validationErr := validateHostActionRequest(input); validationErr != nil {
		return "", validationErr
	}
	provider, generation, sessionCtx, cleanup, err := c.operationGeneration(ctx, pluginID, input.Route)
	if err != nil {
		return "", err
	}
	defer cleanup()
	streamer, ok := provider.(resource.StreamingActioner)
	if !ok {
		return "", ancillaryUnsupported()
	}
	authority, canonicalProvider := actionIdentity(input)
	sessionCtx, _, err = c.admitOperationCatalog(sessionCtx, pluginID, provider, generation, input.Route, authority, canonicalProvider, input)
	if err != nil {
		return "", err
	}
	actionDescriptor, err := resource.ResolveActionDescriptor(sessionCtx, provider, input, true)
	if err != nil {
		return "", err
	}
	input.ExpectedDescriptor = actionDescriptor
	validators, err := compileActionEventValidators(actionDescriptor)
	if err != nil {
		return "", err
	}
	if generationErr := c.currentGeneration(sessionCtx, pluginID, generation); generationErr != nil {
		return "", generationErr
	}
	producerCtx, cancelCause := context.WithCancelCause(context.WithoutCancel(sessionCtx))
	stopGeneration := context.AfterFunc(generation.ctx, func() { cancelCause(context.Canceled) })
	cancel := func() {
		stopGeneration()
		cancelCause(context.Canceled)
	}
	request, _ := invocation.FromContext(ctx)
	reservation, err := c.actions.reserve(request, cancel)
	if err != nil {
		cancel()
		return "", err
	}
	reservation.observer = observer
	var establishment sync.Mutex
	committed := false
	startupDeadline := time.Now().Add(actionStartupTimeout)
	stopOpen := context.AfterFunc(ctx, func() {
		establishment.Lock()
		if !committed {
			cancelCause(ctx.Err())
		}
		establishment.Unlock()
	})
	startup := time.AfterFunc(actionStartupTimeout, func() {
		establishment.Lock()
		if !committed {
			cancelCause(context.DeadlineExceeded)
		}
		establishment.Unlock()
	})
	transferred := false
	defer func() {
		stopOpen()
		startup.Stop()
		c.actions.release(reservation)
		if !transferred {
			cancel()
		}
	}()
	events := make(chan sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation], streamChannelBuffer)
	producerCtx, producerDiagnostic := c.beginActionDiagnostic(producerCtx, "resource.StreamAction", pluginID, input)
	producerDiagnostic.observationDone = make(chan struct{})
	defer func() {
		if !transferred {
			close(producerDiagnostic.observationDone)
		}
	}()
	result := make(chan error, 1)
	go func() {
		var producerErr error
		defer func() {
			<-producerDiagnostic.observationDone
			producerDiagnostic.finish(producerCtx, "producer_completion", producerErr)
		}()
		if producerErr = c.currentGeneration(sessionCtx, pluginID, generation); producerErr != nil {
			result <- producerErr
			return
		}
		producerErr = streamer.StreamAction(producerCtx, input, events)
		result <- producerErr
	}()
	var completed bool
	var resultErr error
	for {
		if completed && len(events) == 0 {
			if resultErr != nil {
				return "", resultErr
			}
			return "", actionProtocolError("The provider ended before accepting the action.")
		}
		select {
		case <-producerCtx.Done():
			return "", context.Cause(producerCtx)
		case resultErr = <-result:
			completed = true
			result = nil
		case event, ok := <-events:
			if !ok {
				// The event channel normally closes before the result arrives.
				events = nil
				continue
			}
			if event.Type == sdkaction.EventError {
				if event.Error != nil {
					return "", event.Error
				}
				return "", actionProtocolError("The provider rejected action establishment.")
			}
			if event.Type != sdkaction.EventReady {
				return "", actionProtocolError("The provider did not establish the action protocol.")
			}
			ready, readyErr := actionEvent(event, validators, request.ID())
			if readyErr != nil {
				if ready.Type == "" {
					return "", readyErr
				}
				admission.record(ctx, "payload", "omitted", readyErr)
			}
			reservation.ready = ready.Activity
			establishment.Lock()
			if err = ctx.Err(); err == nil {
				err = context.Cause(producerCtx)
			}
			if err == nil && !time.Now().Before(startupDeadline) {
				err = context.DeadlineExceeded
			}
			if err == nil {
				err = c.currentGeneration(sessionCtx, pluginID, generation)
			}
			var handle *actionHandle
			if err == nil {
				handle, err = c.actions.commit(reservation, producerCtx)
				committed = err == nil
			}
			establishment.Unlock()
			if err != nil {
				return "", err
			}
			stopOpen()
			startup.Stop()
			transferred = true
			go func() {
				if observer != nil && ready.Activity != nil {
					c.actions.update(handle, ready, false)
				}
				c.runActionStream(producerCtx, handle, events, result, completed, resultErr, validators)
			}()
			return handle.id, nil
		}
	}
}

func actionProtocolError(detail string) error {
	return &resource.ResourceOperationError{Code: "PROVIDER_ERROR", Title: "Provider operation failed", Message: detail}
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
		validators.progress, err = resource.CompileSchema(*descriptor.ProgressSchema)
		if err != nil {
			return actionEventValidators{}, err
		}
	}
	if descriptor.OutputSchema != nil {
		validators.output, err = resource.CompileSchema(*descriptor.OutputSchema)
		if err != nil {
			return actionEventValidators{}, err
		}
	}
	return validators, nil
}

// actionEvent validates the event before bounding its snapshot. A nonempty DTO
// with an error preserves a valid ready or terminal event without its payload.
func actionEvent(event sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation], validators actionEventValidators, requestID string) (ActionEventDTO, error) {
	validator, err := actionEventValidator(event, validators)
	if err != nil {
		return ActionEventDTO{}, err
	}
	if validator != nil && event.Data != nil {
		if validationErr := resource.ValidateCompiledSchemaValue(validator, *event.Data); validationErr != nil {
			return ActionEventDTO{}, validationErr
		}
	}
	if event.Activity != nil {
		if validationErr := resource.ValidateActivityPresentation(*event.Activity); validationErr != nil {
			return ActionEventDTO{}, actionProtocolError("The provider sent invalid activity presentation.")
		}
	}
	safe := ActionEventDTO{Type: event.Type, Data: event.Data, Error: nil, Activity: event.Activity}
	if event.Error != nil {
		safe.Error = apperror.ForResource(event.Error, requestID)
		safe.Error.Err = nil
	}
	if event.Data == nil && event.Activity == nil {
		return safe, nil
	}
	// Check the wire budget and make a private copy of provider-owned fields.
	// Value's JSON encoding validates its tagged shape even without a schema.
	encoded, err := json.Marshal(ActionSnapshot{
		Sequence: maxActionSnapshotSequence, Event: safe, Terminal: true, ResultUnavailable: false,
	})
	if err != nil {
		return ActionEventDTO{}, actionProtocolError("The provider sent invalid action data.")
	}
	if len(encoded) > actionSnapshotBudget {
		limitErr := apperror.New(apperror.TypeResourceLimit, http.StatusTooManyRequests, "Resource limit", "The action snapshot exceeds the host budget.")
		if event.Type == sdkaction.EventProgress {
			return ActionEventDTO{}, limitErr
		}
		return ActionEventDTO{Type: safe.Type, Data: nil, Error: safe.Error, Activity: nil}, limitErr
	}
	var snapshot ActionSnapshot
	if err = json.Unmarshal(encoded, &snapshot); err != nil {
		return ActionEventDTO{}, err
	}
	return snapshot.Event, nil
}

func actionEventValidator(event sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation], validators actionEventValidators) (*sdkaction.Validator, error) {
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

func (c *controller) runActionStream(ctx context.Context, handle *actionHandle, events <-chan sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation], result <-chan error, completed bool, resultErr error, validators actionEventValidators) {
	diagnostic := actionDiagnosticFromContext(ctx)
	if diagnostic != nil && diagnostic.observationDone != nil {
		defer close(diagnostic.observationDone)
	}
	done := ctx.Done()
	if handle.observer != nil {
		done = nil
	}
	for {
		if completed && len(events) == 0 {
			// EOF or an RPC error without a validated terminal event does
			// not establish the remote mutation's outcome.
			diagnostic.record(ctx, "observation", "unknown", resultErr)
			c.actions.update(handle, actionObservationLostEvent(handle.request.ID()), true)
			return
		}
		select {
		case <-handle.observationDone:
			diagnostic.record(ctx, "observation", "closed", nil)
			return
		case <-done:
			diagnostic.record(ctx, "observation", "unknown", context.Cause(ctx))
			c.actions.update(handle, actionObservationLostEvent(handle.request.ID()), true)
			return
		case resultErr = <-result:
			completed = true
			result = nil
		case event, ok := <-events:
			if !ok {
				// The event channel normally closes before the result arrives.
				events = nil
				continue
			}
			if c.observeActionStreamEvent(ctx, handle, diagnostic, event, validators) {
				return
			}
		}
	}
}

// observeActionStreamEvent reports whether the stream observation has ended.
func (c *controller) observeActionStreamEvent(
	ctx context.Context,
	handle *actionHandle,
	diagnostic *actionDiagnostic,
	event sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation],
	validators actionEventValidators,
) bool {
	var safe ActionEventDTO
	var err error
	if event.Type == sdkaction.EventReady {
		err = actionProtocolError("The provider repeated action readiness.")
	} else {
		safe, err = actionEvent(event, validators, handle.request.ID())
	}
	if err != nil {
		if safe.Type == "" {
			diagnostic.record(ctx, "observation", "unknown", err)
			c.actions.update(handle, actionObservationLostEvent(handle.request.ID()), true)
			return true
		}
		diagnostic.record(ctx, "payload", "omitted", err)
	}
	outcome, terminal := safe.Type.Outcome()
	c.actions.update(handle, safe, terminal)
	if !terminal {
		return false
	}

	label := resourceOutcomeSuccess
	var diagnosticErr error
	if event.Error != nil {
		diagnosticErr = event.Error
	}
	switch outcome {
	case sdkaction.OutcomeFailed:
		label = resourceOutcomeError
	case sdkaction.OutcomeCancelled:
		label, diagnosticErr = resourceOutcomeCanceled, context.Canceled
	case sdkaction.OutcomeUnknown:
		label = string(outcome)
	case sdkaction.OutcomeSucceeded, sdkaction.OutcomeDenied:
		// Complete keeps the success label. Denial has no stream event.
	}
	diagnostic.record(ctx, "terminal", label, diagnosticErr)
	return true
}

func (c *controller) actionInvocation(ctx context.Context, id, operation string) (context.Context, error) {
	handle, err := c.actions.owned(ctx, id)
	if err != nil {
		return ctx, apperror.ForResource(err, uuid.NewString())
	}
	return c.admit(ctx, operation, handle.request.Target())
}
func (c *controller) AttachStreamAction(ctx context.Context, id string) (snapshot ActionSnapshot, retErr error) {
	ctx, end := h3StartOperation(ctx, "resource.AttachStreamAction")
	defer end(&retErr)
	ctx, err := c.actionInvocation(ctx, id, "resource.AttachStreamAction")
	if err != nil {
		return ActionSnapshot{}, err
	}
	defer finishResource(ctx, &retErr)
	return c.actions.attach(ctx, id)
}
func (c *controller) CancelStreamAction(ctx context.Context, id string) (retErr error) {
	ctx, end := h3StartOperation(ctx, "resource.CancelStreamAction")
	defer end(&retErr)
	ctx, err := c.actionInvocation(ctx, id, "resource.CancelStreamAction")
	if err != nil {
		return err
	}
	defer finishResource(ctx, &retErr)
	return c.actions.cancelOwned(ctx, id)
}
