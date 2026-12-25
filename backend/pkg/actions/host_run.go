package actions

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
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
	hostRunUnobserved = "The host does not know whether the change was made."

	// maxHostRunNameBytes bounds the name and the kind of what a prepared run changes.
	maxHostRunNameBytes = 512
)

// HubRun is how a hub entry that the host lane runs does it.
type HubRun interface {
	// Prepare decodes the input and resolves what it names. It changes nothing, and ends with ctx. A refusal the window is to read is made
	// with Refuse; every other error is replaced with a fixed sentence.
	Prepare(ctx context.Context, input []byte) (HubCall, error)
}

// HubCall is one prepared run: what the person is asked and what a yes does.
type HubCall struct {
	// Plugin is who does the work: the plugin whose stop refuses the run, and the host for a change of the host's own,
	// whatever plugin it is about. Plugin and Connection are what the question and the record name. The connection is
	// empty for an entry that declares it has none.
	Plugin, Connection string
	// Subject and Kind name the one thing that is changed, and what it is. They are cleaned before they are shown.
	Subject, Kind string
	// Title and Message are the host's words. A label that another wrote may stand in the message, quoted and with who
	// wrote it, cleaned and bounded by the entry.
	Title, Message string
	// Arguments is shown to the person, and is the place for every other text of a plugin.
	Arguments json.RawMessage
	// Commit makes the change, after checking its target again, and ends with its context. An error is taken as an unknown outcome,
	// unless it wraps ErrNothingWritten. The context still names the window that asked, which may have closed since, and the change
	// is the host's by then: the caller was checked for the last time before the run was accepted, so Commit does not call
	// invocation.Recheck, nor anything else that ends with that window.
	Commit func(context.Context) error
}

// ErrNothingWritten is wrapped by an error of a Commit that changed nothing.
var ErrNothingWritten = errors.New("the host action wrote nothing")

var errHostRunPanicked = errors.New("the host action did not end")

// Refuse is a refusal that the host makes itself, which the window is shown. Its code and sentence hold no value of the input or of a plugin.
func Refuse(code, sentence string) error { return &hostRefusalError{code: code, sentence: sentence} }

type hostRefusalError struct{ code, sentence string }

func (r *hostRefusalError) Error() string { return r.sentence }

// complete says whether the question and the record can be made of the call: what either refuses is not asked about.
func (c *HubCall) complete(noConnection bool) bool {
	return c.Plugin != "" && (c.Connection == "") == noConnection && c.Subject != "" && len(c.Subject) <= maxHostRunNameBytes &&
		c.Kind != "" && len(c.Kind) <= maxHostRunNameBytes && validActionRecordTitle(c.Title) && c.Message != "" && c.Commit != nil &&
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
	// Nothing is prepared or asked that could not be recorded.
	if h.recorder == nil {
		return record, missingRecorder()
	}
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
	call, err := h.prepareHostRun(pending.ctx, entry, input)
	if err != nil {
		return record, err
	}
	if !call.complete(entry.noConnection) {
		return record, resourcev2.NewError("UNAVAILABLE", hostRunUnprepared)
	}
	target := invocation.Target{Provider: call.Plugin, Connection: call.Connection, ResourceType: "", Object: "", Action: entry.descriptor.ID, Scope: nil}
	admitted, err := h.admitActionPolicy(pending.ctx, hostRunOperation, target)
	if err != nil {
		return record, err
	}
	confirmation := humanConfirmation(target, "", entry.digest, string(call.Arguments), 0, entry.descriptor.Effect,
		sdkaction.Confirmation{Title: call.Title, Message: call.Message, Label: entry.descriptor.Label}, nil)
	kind := call.Kind + " of " + call.Plugin
	if entry.noConnection {
		kind += ", no connection"
	}
	confirmation.Subject = &access.Subject{Name: call.Subject, Kind: kind, Meta: call.Connection}
	confirmation.PluginName = consentText(call.Plugin, subjectLabelRunes)
	if err = h.askSeated(admitted, place, confirmation); err != nil {
		return record, err
	}
	if err = h.runs.refuses(call.Plugin, "", call.Connection); err != nil {
		return record, err
	}
	if err = invocation.Recheck(admitted); err != nil {
		return record, err
	}
	done, err := pending.accept()
	if err != nil {
		return record, err
	}
	defer done()
	return h.commitHostRun(admitted, entry, call)
}

// accept counts an approved run until done is called, so that a shutdown waits for its terminal record, unless the question's lifetime
// or the hub has ended.
func (p *pendingConsent) accept() (func(), error) {
	p.hub.consentMu.Lock()
	defer p.hub.consentMu.Unlock()
	if err := p.hub.consentLifetime.Err(); err != nil {
		return nil, err
	}
	if err := p.ctx.Err(); err != nil {
		return nil, err
	}
	p.committed = true
	done := p.hub.countAcceptedLocked()
	p.end()
	return done, nil
}

// countAccepted counts a run that a shutdown waits for until done is called, unless the shutdown has begun.
func (h *Hub) countAccepted() (func(), error) {
	h.consentMu.Lock()
	defer h.consentMu.Unlock()
	if err := h.consentLifetime.Err(); err != nil {
		return nil, err
	}
	return h.countAcceptedLocked(), nil
}

// countAcceptedLocked is countAccepted under consentMu, which a shutdown takes before it waits.
func (h *Hub) countAcceptedLocked() func() {
	h.activeBatches.Add(1)
	return h.activeBatches.Done
}

// commitHostRun records an accepted run and commits it. Past the yes, the change and its record end with the host, not with the window.
func (h *Hub) commitHostRun(ctx context.Context, entry hostRunEntry, call HubCall) (sdkactivity.Record, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), actionExecutionDeadline)
	defer cancel()
	defer watchCancellation(h.consentLifetime, cancel)()
	// The action has no resource: its record holds the connection and the entry, and no input.
	var run resourcev2.ActionRequest
	run.Route.Connection, run.Action, run.Input.Kind = call.Connection, entry.descriptor.ID, valueKindNull
	recording, err := h.recorder.Begin(context.WithValue(ctx, hostPinKey{}, entry.pin(run.Scope())), call.Plugin, run,
		&resourcev2.ActivityPresentation{Title: call.Title, Message: "", Details: "", Progress: nil, Metrics: nil, Actions: nil}, "")
	if err != nil {
		var none sdkactivity.Record
		return none, err
	}
	request, _ := invocation.FromContext(ctx)
	var event ActionEventDTO
	// Nothing is dispatched once a shutdown has begun, or once the record took the time the change had.
	if err = cmp.Or(h.consentLifetime.Err(), ctx.Err()); err != nil {
		event = cancelledActionEvent()
	} else {
		markDispatched(recording)
		event, err = h.dispatchHostRun(ctx, entry, call, request.ID())
	}
	recordActionSnapshot(recording, ActionSnapshot{Sequence: 1, Event: event, Terminal: true, ResultUnavailable: false})
	return recording.Current(), err
}

// dispatchHostRun makes the change and says how it ended. The entry's error may hold what a plugin said: neither the caller nor the
// record is told it.
func (h *Hub) dispatchHostRun(ctx context.Context, entry hostRunEntry, call HubCall, requestID string) (ActionEventDTO, error) {
	// A panic leaves this error: what was written is not known.
	failure := errHostRunPanicked
	h.guardHook(ctx, entry.descriptor.ID, func() { failure = call.Commit(ctx) })
	switch {
	case failure == nil:
		return ActionEventDTO{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}, nil
	case errors.Is(failure, ErrNothingWritten):
		err := resourcev2.NewError("UNAVAILABLE", hostRunFailed)
		return failedActionEvent(err, requestID), err
	default:
		return actionObservationLostEvent(requestID), resourcev2.NewError("UNAVAILABLE", hostRunUnobserved)
	}
}

// guardHook runs a part that a host action or a fix run brings and recovers its panic, so that the run still ends.
func (h *Hub) guardHook(ctx context.Context, action string, part func()) {
	defer func() {
		if recover() != nil {
			h.host.Log(ctx, logging.LevelError, "A hook of an action panicked", logging.String("action", action))
		}
	}()
	part()
}

// prepareHostRun runs an entry's preparation, bounded as a question is: a slow one holds a question's place. Only a refusal the host made
// with Refuse is shown; every other error is replaced with a fixed sentence.
func (h *Hub) prepareHostRun(ctx context.Context, entry hostRunEntry, input []byte) (HubCall, error) {
	ctx, cancel := context.WithTimeout(ctx, confirmationTimeout)
	defer cancel()
	var call HubCall
	// A panic leaves this error.
	err := errHostRunPanicked
	h.guardHook(ctx, entry.descriptor.ID, func() { call, err = entry.run.Prepare(ctx, input) })
	if cause := ctx.Err(); cause != nil {
		return call, cause
	}
	var refusal *hostRefusalError
	switch {
	case err == nil:
		return call, nil
	case errors.As(err, &refusal):
		return call, resourcev2.NewError(refusal.code, refusal.sentence)
	default:
		return call, resourcev2.NewError("UNAVAILABLE", hostRunUnprepared)
	}
}
