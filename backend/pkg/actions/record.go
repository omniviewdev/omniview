package actions

import (
	"context"
	"errors"
	"strings"
	"sync"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Recorder commits a host-owned activity before a resource mutation can dispatch.
type Recorder interface {
	Begin(ctx context.Context, plugin string, input resourcev2.ActionRequest, presentation *sdkactivity.Presentation, parentID string) (Recording, error)
}

// Recording observes a single accepted action independently of any UI attachment.
type Recording interface {
	ID() string
	Observe(ActionSnapshot)
	Current() sdkactivity.Record
}

const nativeActionOwnerPrefix = "native:"

// NewRecorder uses the native activity store. onError reports rejected or
// undurable updates; unavailable asks the caller to warn of an observation loss.
func NewRecorder(service *hostactivity.Service, onError func(plugin, id string, err error, unavailable bool)) Recorder {
	recorder := &nativeRecorder{service: service, onError: onError}
	if onError != nil {
		service.SetActionProgressErrorHandler(recorder.reportProgressError)
	}
	return recorder
}

type nativeRecorder struct {
	service *hostactivity.Service
	onError func(plugin, id string, err error, unavailable bool)
}

func (r *nativeRecorder) reportProgressError(owner, id string, err error) {
	// Terminal commit or history removal can supersede a queued progress error.
	current, lookupErr := r.service.CurrentOwnedTask(owner, id)
	r.onError(strings.TrimPrefix(owner, nativeActionOwnerPrefix), id, err, lookupErr == nil && current.FinishedAt == "")
}

func (r *nativeRecorder) Begin(ctx context.Context, plugin string, input resourcev2.ActionRequest, presentation *sdkactivity.Presentation, parentID string) (Recording, error) {
	if presentation == nil {
		title := input.Action
		if d := input.ExpectedDescriptor; d != nil && d.Label != "" && len(d.Label) <= 512 {
			title = d.Label
		}
		if title == "" || len(title) > 512 {
			title = "Resource action"
		}
		presentation = &sdkactivity.Presentation{Title: title, Message: "", Details: "", Progress: nil, Metrics: nil, Actions: nil}
	}
	owner := nativeActionOwnerPrefix + plugin
	// The generic activity cancel path does not check resource action ownership.
	// Only the owner-checked stream path may request native cancellation.
	spec := sdkactivity.Spec{
		Presentation: *presentation,
		ParentID:     parentID,
		Source:       &sdkactivity.Source{PluginID: plugin, ConnectionID: input.Route.Connection, Resource: nil},
		Severity:     "",
	}
	var started sdkactivity.Record
	var err error
	if request, ok := invocation.FromContext(ctx); ok && request.OwnedBy(ctx) && request.Principal().Origin() == invocation.TrustedUI {
		started, err = r.service.BeginUserActionTask(owner, spec)
	} else {
		started, err = r.service.BeginOwnedTask(owner, spec, nil)
	}
	if err != nil {
		return nil, err
	}
	return &nativeRecording{
		ownedRecording: newOwnedRecording(r.service, owner, started),
		onError:        r.onError,
		presentation:   started.Presentation,
		contextual:     started.Presentation.Actions,
		running:        false,
		terminal:       false,
	}, nil
}

type ownedRecording struct {
	service *hostactivity.Service
	owner   string
	id      string

	mu        sync.Mutex
	committed sdkactivity.Record
}

func newOwnedRecording(service *hostactivity.Service, owner string, started sdkactivity.Record) ownedRecording {
	return ownedRecording{service: service, owner: owner, id: started.ID, mu: sync.Mutex{}, committed: started}
}

func (r *ownedRecording) ID() string { return r.id }

func (r *ownedRecording) Current() sdkactivity.Record {
	// Completed history can be cleared or evicted before the starter reads
	// its result. Preserve the acknowledgment without restoring the history.
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.service.CurrentOwnedTaskOr(r.owner, r.id, r.committed)
}

type nativeRecording struct {
	ownedRecording
	onError func(plugin, id string, err error, unavailable bool)

	presentation sdkactivity.Presentation // Last accepted presentation, even if progress is queued.
	contextual   []resourcev2.ActivityAction
	running      bool
	terminal     bool
}

func (r *nativeRecording) Observe(snapshot ActionSnapshot) {
	r.mu.Lock()
	unavailable, err := r.observe(snapshot)
	r.mu.Unlock()
	r.reportError(err, unavailable)
}

// Denial is a host outcome, not a provider stream event.
func denyRecording(recording Recording) {
	switch r := recording.(type) {
	case *AgentRun:
		_ = r.Finish(sdkaction.OutcomeDenied)
	case *nativeRecording:
		r.mu.Lock()
		unavailable, err := r.finish(sdkaction.OutcomeDenied, nil)
		r.mu.Unlock()
		r.reportError(err, unavailable)
	}
}

func (r *nativeRecording) reportError(err error, unavailable bool) {
	if err != nil && r.onError != nil {
		r.onError(strings.TrimPrefix(r.owner, nativeActionOwnerPrefix), r.id, err, unavailable)
	}
}

func (r *nativeRecording) observe(snapshot ActionSnapshot) (bool, error) {
	if r.terminal {
		return false, nil
	}
	update := snapshot.Event.Activity
	if !snapshot.Terminal {
		if update == nil && r.running {
			return false, nil // Data-only progress does not affect activity presentation.
		}
		return r.progress(mergeActivityPresentation(r.presentation, update, r.contextual))
	}

	outcome := snapshotOutcome(snapshot)
	// Without a terminal presentation change, let the store fold in queued progress.
	if update == nil && snapshot.Event.Error == nil && !snapshot.ResultUnavailable {
		return r.finish(outcome, nil)
	}
	presentation := mergeActivityPresentation(r.presentation, update, r.contextual)
	if snapshot.Event.Error != nil {
		// Hub snapshots already carry only public-safe error details.
		presentation.Details = snapshot.Event.Error.Detail
	}
	if snapshot.ResultUnavailable {
		presentation.Details = "The action completed, but its result could not be included in the activity update."
	}
	return r.finish(outcome, &presentation)
}

func snapshotOutcome(snapshot ActionSnapshot) sdkaction.Outcome {
	outcome, ok := snapshot.Event.Type.Outcome()
	if !ok {
		return sdkaction.OutcomeUnknown
	}
	return outcome
}

func (r *nativeRecording) finish(outcome sdkaction.Outcome, presentation *sdkactivity.Presentation) (bool, error) {
	if r.terminal {
		return false, nil
	}
	r.terminal = true
	var emptyPresentation sdkactivity.Presentation
	r.presentation = emptyPresentation
	r.contextual = nil
	return r.ownedRecording.finish(outcome, presentation)
}

// The caller holds mu. A rejected presentation need not lose a known outcome.
func (r *ownedRecording) finish(outcome sdkaction.Outcome, presentation *sdkactivity.Presentation) (bool, error) {
	finish := sdkactivity.FinishTaskRequest{ID: r.id, State: string(outcome), Presentation: presentation, Data: nil}
	record, err := r.service.FinishOwnedTask(r.owner, finish)
	unavailable := err != nil
	if errors.Is(err, hostactivity.ErrTaskPresentation) {
		// A rejected presentation must not erase a known terminal outcome.
		finish.Presentation = nil
		var fallbackErr error
		record, fallbackErr = r.service.FinishOwnedTask(r.owner, finish)
		err = errors.Join(err, fallbackErr)
		unavailable = fallbackErr != nil
	}
	if record.ID != "" {
		r.committed = record
	}
	return unavailable, err
}

func (r *nativeRecording) progress(presentation sdkactivity.Presentation) (bool, error) {
	report := sdkactivity.ReportTaskRequest{
		ID: r.id, State: "running", Presentation: presentation, ObservedAt: "", Data: nil,
	}
	_, err := r.service.ReportActionProgress(r.owner, report)
	if err == nil {
		r.presentation = presentation
		r.running = true
		return false, nil
	}
	if !errors.Is(err, hostactivity.ErrTaskPresentation) {
		return true, err
	}
	if r.running {
		return false, err // Rejected updates leave accepted progress untouched.
	}
	// A malformed presentation must not keep established work in "starting".
	report.Presentation = r.presentation
	_, fallbackErr := r.service.ReportActionProgress(r.owner, report)
	r.running = fallbackErr == nil
	return fallbackErr != nil, errors.Join(err, fallbackErr)
}

func mergeActivityPresentation(current sdkactivity.Presentation, update *sdkactivity.Presentation, contextual []resourcev2.ActivityAction) sdkactivity.Presentation {
	if update == nil {
		return current
	}
	presentation := *update
	if presentation.Actions == nil {
		presentation.Actions = contextual
	}
	return presentation
}
