package actions

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	hostRunOperation = "resource.HostAction"
	// maxHostRunBytes bounds a request of the host lane, and what a prepared run shows of its arguments.
	maxHostRunBytes = 16 << 10

	hostRunUnknown    = "This host action cannot be run here."
	hostRunUnprepared = "The action could not be prepared."
	hostRunFailed     = "The change was not completed."
)

// HubRun is how a hub entry that the host lane runs does it. Its errors are the host's own and hold no value of the input or of a plugin.
type HubRun interface {
	// Prepare decodes the input and resolves what it names. It changes nothing.
	Prepare(ctx context.Context, input []byte) (HubCall, error)
}

// HubCall is one prepared run: what the person is asked and what a yes does.
type HubCall struct {
	// Plugin and Connection are what the question and the record name.
	Plugin, Connection string
	// Title and Message are the host's words.
	Title, Message string
	// Arguments is shown to the person, and is the only place for a plugin's text.
	Arguments json.RawMessage
	// Commit makes the change, after checking its target again.
	Commit func(context.Context) error
}

func (c *HubCall) complete() bool {
	return c.Plugin != "" && c.Connection != "" && c.Title != "" && c.Message != "" && c.Commit != nil &&
		len(c.Arguments) <= maxHostRunBytes && json.Valid(c.Arguments)
}

// runHost decodes `{action, input}` strictly, bounded before the decode, and runs the named hub entry. A request that is refused before a
// record exists was not dispatched.
func (s *Service) runHost(ctx context.Context, pluginID, encoded string) (RunResult, error) {
	refuse := func(code, message string) (RunResult, error) {
		err := apperror.ForResource(resourcev2.NewError(code, message), uuid.NewString())
		return RunResult{}, classifyRunError(finishRunDecode(ctx, hostRunOperation, "", err), true)
	}
	if pluginID != ident.HostPlugin {
		return refuse("INVALID_REQUEST", hostRunUnknown)
	}
	if len(encoded) > maxHostRunBytes {
		return refuse("RESOURCE_LIMIT", "Encoded host action JSON exceeds byte limit.")
	}
	var action string
	var input json.RawMessage
	if err := decodeRunObject(ctx, hostRunOperation, pluginID, laneHost, encoded, runObject{
		{name: "action", destination: &action, optional: false},
		{name: mcpInputArgument, destination: &input, optional: false},
	}); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	entry, found := s.hostCatalog.hubRun(action)
	controller, ok := s.controller.(interface {
		runHostAction(context.Context, hostRunEntry, []byte) (sdkactivity.Record, error)
	})
	if !found || !ok {
		return refuse("NOT_FOUND", hostRunUnknown)
	}
	record, err := controller.runHostAction(ctx, entry, input)
	if record.ID == "" {
		return RunResult{}, classifyRunError(err, true)
	}
	return recordRun(record, err)
}

// runHostAction admits the caller for one run of a hub entry and makes it.
func (h *Hub) runHostAction(ctx context.Context, entry hostRunEntry, input []byte) (sdkactivity.Record, error) {
	ctx, err := h.admitActionPolicy(h.withTraceStageFilter(ctx), hostRunOperation,
		invocation.Target{Provider: "", Connection: "", ResourceType: "", Object: "", Action: entry.descriptor.ID, Scope: nil})
	if err != nil {
		var none sdkactivity.Record
		return none, err
	}
	record, err := h.askAndCommit(ctx, entry, input)
	h.host.Finish(ctx, &err)
	return record, err
}

// askAndCommit prepares the run, asks the person, and only after a yes records it and commits it. No lock is held while the entry's
// code, the question or the record runs.
func (h *Hub) askAndCommit(ctx context.Context, entry hostRunEntry, input []byte) (sdkactivity.Record, error) {
	var record sdkactivity.Record
	place, err := h.reserveQuestion(ctx)
	if err != nil {
		return record, err
	}
	defer place.release()
	// The question's lifetime is the window's and the hub's: what closes either ends the preparation and the question.
	pending, err := h.beginConsent(ctx, context.Background())
	if err != nil {
		return record, err
	}
	defer pending.end()
	call, err := entry.run.Prepare(pending.ctx, input)
	if err != nil {
		return record, hostPrepareError(pending.ctx, err)
	}
	if !call.complete() {
		return record, resourcev2.NewError("UNAVAILABLE", hostRunUnprepared)
	}
	target := invocation.Target{Provider: call.Plugin, Connection: call.Connection, ResourceType: "", Object: "", Action: entry.descriptor.ID, Scope: nil}
	admitted, err := h.admitActionPolicy(pending.ctx, hostRunOperation, target)
	if err != nil {
		return record, err
	}
	confirmation := humanConfirmation(target, "", entry.digest, string(call.Arguments), 0, entry.descriptor.Effect,
		sdkaction.Confirmation{Title: call.Title, Message: call.Message, Label: entry.descriptor.Label}, nil)
	confirmation.Subject = &access.Subject{Name: entry.descriptor.Label, Kind: "Host action", Meta: call.Connection}
	if err = h.askSeated(admitted, place, confirmation); err != nil {
		return record, err
	}
	if h.runs.Blocked(call.Plugin) {
		return record, unavailableAction()
	}
	if err = invocation.Recheck(admitted); err != nil {
		return record, err
	}
	if err = pending.commit(); err != nil {
		return record, err
	}

	// Past the yes, the change and its record end with the host, not with the window.
	commitCtx, cancel := context.WithCancel(context.WithoutCancel(admitted))
	defer cancel()
	defer watchCancellation(h.consentLifetime, cancel)()
	// The action has no resource: its record holds the connection and the entry, and no input.
	var run resourcev2.ActionRequest
	run.Route.Connection, run.Action, run.Input.Kind = call.Connection, entry.descriptor.ID, valueKindNull
	recording, err := h.recorder.Begin(commitCtx, call.Plugin, run,
		&sdkactivity.Presentation{Title: call.Title, Message: "", Details: "", Progress: nil, Metrics: nil, Actions: nil}, "")
	if err != nil {
		return record, err
	}
	markDispatched(recording)
	event := ActionEventDTO{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
	if call.Commit(commitCtx) != nil {
		// The entry's error may hold what a plugin said: neither the caller nor the record is told it.
		err = resourcev2.NewError("UNAVAILABLE", hostRunFailed)
		request, _ := invocation.FromContext(commitCtx)
		event = failedActionEvent(err, request.ID())
	}
	recordActionSnapshot(recording, ActionSnapshot{Sequence: 1, Event: event, Terminal: true, ResultUnavailable: false})
	return recording.Current(), err
}

// hostPrepareError passes on the host's own classified refusals and replaces any other error with a fixed sentence.
func hostPrepareError(ctx context.Context, err error) error {
	if cause := ctx.Err(); cause != nil {
		return cause
	}
	var classified *resourcev2.ResourceOperationError
	var app *apperror.AppError
	if errors.As(err, &classified) || errors.As(err, &app) {
		return err
	}
	return resourcev2.NewError("UNAVAILABLE", hostRunUnprepared)
}
