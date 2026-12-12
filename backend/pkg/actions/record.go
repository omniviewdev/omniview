package actions

import (
	"errors"
	"strings"
	"sync"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Recorder commits a host-owned activity before a resource mutation can dispatch.
type Recorder interface {
	Begin(plugin string, input resourcev2.ActionRequest, presentation *sdkactivity.Presentation, parentID string) (Recording, error)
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

func (r *nativeRecorder) Begin(plugin string, input resourcev2.ActionRequest, presentation *sdkactivity.Presentation, parentID string) (Recording, error) {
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
	started, err := r.service.BeginOwnedTask(owner, sdkactivity.Spec{
		Presentation: *presentation,
		ParentID:     parentID,
		Source:       &sdkactivity.Source{PluginID: plugin, ConnectionID: input.Route.Connection, Resource: nil},
		Severity:     "",
	}, nil)
	if err != nil {
		return nil, err
	}
	return &nativeRecording{
		recorder:     r,
		owner:        owner,
		id:           started.ID,
		mu:           sync.Mutex{},
		committed:    started,
		presentation: started.Presentation,
		contextual:   started.Presentation.Actions,
		running:      false,
		terminal:     false,
	}, nil
}

type nativeRecording struct {
	recorder *nativeRecorder
	owner    string
	id       string

	mu           sync.Mutex
	committed    sdkactivity.Record
	presentation sdkactivity.Presentation // Last accepted presentation, even if progress is queued.
	contextual   []resourcev2.ActivityAction
	running      bool
	terminal     bool
}

func (r *nativeRecording) ID() string { return r.id }

func (r *nativeRecording) Current() sdkactivity.Record {
	// Completed history can be cleared or evicted before the starter reads
	// its result. Preserve the acknowledgment without restoring the history.
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.recorder.service.CurrentOwnedTaskOr(r.owner, r.id, r.committed)
}

func (r *nativeRecording) Observe(snapshot ActionSnapshot) {
	r.mu.Lock()
	unavailable, err := r.observe(snapshot)
	r.mu.Unlock()
	if err != nil && r.recorder.onError != nil {
		r.recorder.onError(strings.TrimPrefix(r.owner, nativeActionOwnerPrefix), r.id, err, unavailable)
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

	r.terminal = true
	outcome, ok := snapshot.Event.Type.Outcome()
	if !ok {
		outcome = sdkaction.OutcomeUnknown
	}
	finish := sdkactivity.FinishTaskRequest{ID: r.id, State: string(outcome), Presentation: nil, Data: nil}
	// Without a terminal presentation change, let the store fold in queued progress.
	if update != nil || snapshot.Event.Error != nil || snapshot.ResultUnavailable {
		presentation := mergeActivityPresentation(r.presentation, update, r.contextual)
		if snapshot.Event.Error != nil {
			// Hub snapshots already carry only public-safe error details.
			presentation.Details = snapshot.Event.Error.Detail
		}
		if snapshot.ResultUnavailable {
			presentation.Details = "The action completed, but its result could not be included in the activity update."
		}
		finish.Presentation = &presentation
	}
	var emptyPresentation sdkactivity.Presentation
	r.presentation = emptyPresentation
	r.contextual = nil
	record, err := r.recorder.service.FinishOwnedTask(r.owner, finish)
	unavailable := err != nil
	if errors.Is(err, hostactivity.ErrTaskPresentation) {
		// A rejected presentation must not erase a known terminal outcome.
		finish.Presentation = nil
		var fallbackErr error
		record, fallbackErr = r.recorder.service.FinishOwnedTask(r.owner, finish)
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
	_, err := r.recorder.service.ReportActionProgress(r.owner, report)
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
	_, fallbackErr := r.recorder.service.ReportActionProgress(r.owner, report)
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
