package actions

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Recorder commits a host-owned activity before a resource mutation can dispatch.
type Recorder interface {
	Begin(ctx context.Context, plugin string, input resourcev2.ActionRequest, presentation *resourcev2.ActivityPresentation, parentID string) (Recording, error)
}

// Recording observes a single accepted action independently of any UI attachment.
type Recording interface {
	ID() string
	Observe(ActionSnapshot)
	Current() sdkactivity.Record
}

const nativeActionOwnerPrefix = "native:"

type actionCatalogResetKey struct{}

// hostPinKey carries the pin of a run of the host lane, which has no descriptor of a plugin to record it from.
type hostPinKey struct{}

// retryUnavailable does not distinguish a missing, foreign, changed or ineligible attempt.
func retryUnavailable() error {
	return resourcev2.NewError("CONFLICT", "The selected action attempt cannot be retried.")
}

// NewRecorder uses the native activity store. onError reports rejected or
// undurable updates; unavailable asks the caller to warn of an observation loss.
func NewRecorder(service *hostactivity.Service, onError func(plugin, id string, err error, unavailable bool), history RunHistory) Recorder {
	recorder := &nativeRecorder{service: service, onError: onError, history: history}
	if onError != nil {
		service.SetActionProgressErrorHandler(recorder.reportProgressError)
	}
	return recorder
}

type nativeRecorder struct {
	service *hostactivity.Service
	onError func(plugin, id string, err error, unavailable bool)
	history RunHistory
}

func (r *nativeRecorder) reportProgressError(owner, id string, err error) {
	// Terminal commit or history removal can supersede a queued progress error.
	current, lookupErr := r.service.CurrentOwnedTask(owner, id)
	r.onError(strings.TrimPrefix(owner, nativeActionOwnerPrefix), id, err, lookupErr == nil && current.FinishedAt == "")
}

//nolint:gocognit // One record is opened, step by step, with its deferred report.
func (r *nativeRecorder) Begin(ctx context.Context, plugin string, input resourcev2.ActionRequest, presentation *resourcev2.ActivityPresentation, parentID string) (_ Recording, retErr error) {
	recordCtx, span, diagnostic := traceStageFilterFromContext(ctx).beginRecordStage(ctx)
	defer func() { endActionStage(span, retErr) }()
	if presentation == nil {
		presentation = new(actionRecordPresentation(&input))
	}
	owner := nativeActionOwnerPrefix + plugin
	spec := sdkactivity.Spec{
		Presentation: *presentation,
		ParentID:     parentID,
		Source:       &sdkactivity.Source{PluginID: plugin, ConnectionID: input.Route.Connection, Resource: nil},
		Severity:     "",
	}
	// A run on a borrowed connection is recorded as an agent's is ([WithRecordedOwner]): the source names the plugin that ran
	// it and no connection, whose id would name one of that plugin's own, and the title names the owner and its connection.
	// Such a row pins no descriptor, which would be one of a connection, and so is not offered again.
	var via string
	lent := loanOf(ctx)
	if lent != nil {
		via = titleVia(spec.Presentation.Title, lent.record)
		spec.Presentation.Title, spec.Source.ConnectionID = via, ""
	}
	if err := requireRuledCaller(ctx); err != nil {
		return nil, err
	}
	caller, ok := invocation.FromContext(ctx)
	owned := ok && caller.OwnedBy(ctx)
	user := owned && caller.Principal().Kind() == invocation.KindWindow
	automation := owned && caller.Principal().Kind() == invocation.KindAutomation
	origin := originOf(ctx)
	retryOf := retryAction(ctx)
	var grantID string
	var started sdkactivity.Record
	var err error
	switch {
	case retryOf != "" && !user:
		return nil, resourcev2.NewError("FORBIDDEN", "Retry requires an admitted local caller.")
	case user && via != "":
		started, err = r.service.BeginUserActionTask(owner, spec, origin)
	case user:
		if pin, hosted := ctx.Value(hostPinKey{}).(*sdkactivity.ActionPin); hosted {
			started, err = r.service.BeginUserActionAttempt(owner, spec, *pin, "", origin)
		} else {
			started, err = r.beginUserAttempt(owner, spec, &input, retryOf, origin)
		}
	case automation:
		// The runs of a grant leave the last of the plugin's active tasks to the person, and are refused with the limit class, not as a failure of the provider.
		grantID, _, _ = caller.Principal().Grant()
		started, err = r.service.BeginAutomationTask(owner, spec, grantID, origin)
	case origin != nil:
		return nil, unattributedOrigin()
	default:
		started, err = r.service.BeginOwnedTask(owner, spec, nil)
	}
	if errors.Is(err, hostactivity.ErrActionRetryUnavailable) {
		return nil, retryUnavailable()
	}
	if err != nil {
		return nil, notBegun(err)
	}
	if lent != nil {
		r.service.LendOwnedTask(owner, started.ID, lent.record.owner, lent.record.connectionID)
	}
	if user {
		r.service.StartedIn(started.ID, caller.Principal())
	}
	if automation && input.Scope() == sdkaction.ScopeInstance {
		r.service.NameRunObject(started.ID, input.Reference.Address.ID)
	}
	recording := r.recording(ctx, owner, started)
	recording.diagnostic, recording.title = diagnostic, via
	if (user || automation) && r.history != nil {
		var evidence RunStart
		evidence.PluginID, evidence.Request, evidence.Origin = plugin, input, origin
		if automation {
			evidence.ActorKind, evidence.SessionLabel = runActorAutomation, grantID[:8]
		} else {
			evidence.ActorKind = runActorPerson
			if retryOf != "" {
				evidence.RetryOf = r.service.OwnedActionRetryRoot(owner, started.ID)
			}
		}
		evidence.Dispatched = recording.dispatched.Load
		recording.observer = bindRun(recordCtx, r.history, started, evidence)
	}
	return recording, nil
}

func (h *Hub) recordLostPreview(ctx context.Context, plugin string, action *preparedAction, presentation *resourcev2.ActivityPresentation, parentID string, cause error) Recording {
	recording := agentRecording(ctx)
	if recording == nil {
		var err error
		recording, err = h.recorder.Begin(context.WithoutCancel(ctx), plugin, action.Request, presentation, parentID)
		if err != nil {
			h.host.Log(ctx, logging.LevelWarn, "Could not record an unknown dry-run outcome", logging.String("pluginID", plugin))
			return nil
		}
	}
	recordPredispatchFailure(ctx, recording, cause)
	return recording
}

func (r *nativeRecorder) beginUserAttempt(owner string, spec sdkactivity.Spec, input *resourcev2.ActionRequest, retryOf string, origin *access.Origin) (sdkactivity.Record, error) {
	// Nil for a type-scoped action.
	spec.Source.Resource = recordedInstance(spec.Source.PluginID, input)
	descriptor := input.ExpectedDescriptor
	if descriptor == nil {
		if retryOf != "" {
			return sdkactivity.Record{}, hostactivity.ErrActionRetryUnavailable
		}
		// A host-owned operation such as a raw mutation has no advertised action.
		return r.service.BeginUserActionTask(owner, spec, origin)
	}
	if descriptor.ID != input.Action || descriptor.Scope != input.Scope() {
		return sdkactivity.Record{}, actionProtocolError("The admitted action does not match its recording.")
	}
	digest, err := sdkaction.DescriptorDigest(*descriptor)
	if err != nil {
		return sdkactivity.Record{}, actionProtocolError("The admitted action cannot be recorded.")
	}
	pin := sdkactivity.ActionPin{
		ID: descriptor.ID, Label: descriptor.Label, Streaming: descriptor.Streaming,
		Effect: descriptor.Effect, Scope: string(descriptor.Scope), Digest: digest,
	}
	if input.TypeTarget != nil {
		return r.service.BeginUserTypeActionAttempt(owner, spec, pin, *input.TypeTarget, retryOf, origin)
	}
	return r.service.BeginUserActionAttempt(owner, spec, pin, retryOf, origin)
}

func (r *nativeRecorder) beginBatch(ctx context.Context, plugin, title string, requests []resourcev2.ActionRequest, cancel func() error) (_ Recording, _ []Recording, retErr error) {
	caller, ok := invocation.FromContext(ctx)
	if !ok || !caller.OwnedBy(ctx) || caller.Principal().Kind() != invocation.KindWindow {
		return nil, nil, resourcev2.NewError("FORBIDDEN", "An admitted local caller is required to record a batch.")
	}
	if len(requests) == 0 {
		return nil, nil, resourcev2.NewError("INVALID_REQUEST", "A batch must have at least one action.")
	}
	target := caller.Target()
	if target.Provider != plugin || target.Connection != requests[0].Route.Connection {
		return nil, nil, resourcev2.NewError("FORBIDDEN", "The batch does not match the admitted route.")
	}
	if err := recheckActionPolicy(ctx); err != nil {
		return nil, nil, err
	}

	recordCtx, span, diagnostic := traceStageFilterFromContext(ctx).beginRecordStage(ctx)
	defer func() { endActionStage(span, retErr) }()
	if !validActionRecordTitle(title) {
		title = actionRecordTitle(&requests[0])
	}
	owner := nativeActionOwnerPrefix + plugin
	// A batch on a borrowed connection is recorded as a run on one is (see Begin): no connection and no object of the
	// plugin's own is named, and the title names the owner and its connection.
	lent := loanOf(ctx)
	var via string
	if lent != nil {
		via = titleVia(title, lent.record)
		title = via
	}
	parent := sdkactivity.Spec{
		Presentation: resourcev2.ActivityPresentation{Title: title, Message: saidYes(ctx), Details: "", Progress: nil, Metrics: nil, Actions: nil, Run: nil},
		Source:       &sdkactivity.Source{PluginID: plugin, ConnectionID: target.Connection, Resource: nil},
		Severity:     "",
		ParentID:     "",
	}
	children := make([]sdkactivity.Spec, len(requests))
	for i := range requests {
		input := &requests[i]
		if input.Route.Connection != target.Connection {
			return nil, nil, resourcev2.NewError("INVALID_REQUEST", "All batch actions must use the same connection.")
		}
		children[i] = sdkactivity.Spec{
			Presentation: actionRecordPresentation(input),
			Source:       &sdkactivity.Source{PluginID: plugin, ConnectionID: input.Route.Connection, Resource: recordedInstance(plugin, input)},
			Severity:     "",
			ParentID:     "",
		}
		if lent != nil {
			parent.Source.ConnectionID, children[i].Source.ConnectionID, children[i].Source.Resource = "", "", nil
			children[i].Presentation.Title = titleVia(children[i].Presentation.Title+" "+visibleText(input.Reference.Address.ID), lent.record)
		}
	}
	// The members of a run of several fixes each name their own finding.
	origins, _ := ctx.Value(batchOriginsKey{}).([]*access.Origin)
	started, startedChildren, err := r.service.BeginUserActionBatchForCaller(owner, caller, parent, children, cancel, origins...)
	if err != nil {
		return nil, nil, notBegun(err)
	}
	if lent != nil {
		r.service.LendOwnedTask(owner, started.ID, lent.record.owner, lent.record.connectionID)
		for _, child := range startedChildren {
			r.service.LendOwnedTask(owner, child.ID, lent.record.owner, lent.record.connectionID)
		}
	}
	r.service.StartedIn(started.ID, caller.Principal())
	if d := requests[0].ExpectedDescriptor; d != nil && d.Cancellation == sdkaction.CancellationDetach {
		r.service.StopLeavesWork(started.ID)
	}
	var evidence RunStart
	if r.history != nil {
		// The batch gate admitted one descriptor and parameter set for all
		// children. Only their activity IDs and target evidence differ.
		evidence.PluginID, evidence.ActorKind = plugin, runActorPerson
		evidence.DescriptorDigest = descriptorDigest(&requests[0], nil)
	}
	parentRecording := r.recording(ctx, owner, started)
	parentRecording.diagnostic = diagnostic
	if batches, told := r.history.(runBatchHistory); told && evidence.DescriptorDigest != "" {
		parentRecording.observer = batches.BindActionBatch(recordCtx, started.ID)
	}
	recordings := make([]Recording, len(startedChildren))
	for i, child := range startedChildren {
		recording := r.recording(ctx, owner, child)
		recording.diagnostic = diagnostic
		if evidence.DescriptorDigest != "" {
			if i < len(requests) {
				evidence.Request = requests[i]
				evidence.Dispatched = recording.dispatched.Load
				recording.observer = bindRun(recordCtx, r.history, child, evidence)
			} else {
				panic("activity batch has more children than admitted requests")
			}
		}
		recordings[i] = recording
	}
	return parentRecording, recordings, nil
}

// maxRecordTitle is the SDK's bound of a presentation's title.
const maxRecordTitle = 512

func validActionRecordTitle(title string) bool {
	return title != "" && len(title) <= maxRecordTitle
}

func actionRecordTitle(input *resourcev2.ActionRequest) string {
	if input.Action == DeleteActionID {
		return deleteResourceTitle
	}
	if input.Action == ApplyActionID {
		return applyResourceTitle
	}
	if d := input.ExpectedDescriptor; d != nil && validActionRecordTitle(d.Label) {
		return d.Label
	}
	if validActionRecordTitle(input.Action) {
		return input.Action
	}
	return "Resource action"
}

func actionRecordPresentation(input *resourcev2.ActionRequest) resourcev2.ActivityPresentation {
	return resourcev2.ActivityPresentation{Title: actionRecordTitle(input), Message: "", Details: "", Progress: nil, Metrics: nil, Actions: nil}
}

func recordedInstance(plugin string, input *resourcev2.ActionRequest) *resourcev2.ResourceNavigationIntent {
	if input.Scope() != sdkaction.ScopeInstance {
		return nil
	}
	// The SDK source carries replay identity, not a resolved navigation grant.
	return &resourcev2.ResourceNavigationIntent{
		PluginID: plugin, TargetID: input.Reference.Address.Type, Route: input.Route,
		Reference: input.Reference, Representation: "default",
	}
}

func (r *nativeRecorder) recording(ctx context.Context, owner string, started sdkactivity.Record) *nativeRecording {
	reset, _ := ctx.Value(actionCatalogResetKey{}).(func())
	return &nativeRecording{
		ownedRecording: newOwnedRecording(r.service, owner, started),
		onError:        r.onError,
		catalogReset:   reset,
		presentation:   started.Presentation,
		contextual:     started.Presentation.Actions,
		running:        false,
		title:          "",
	}
}

type ownedRecording struct {
	service    *hostactivity.Service
	owner      string
	id         string
	diagnostic *actionRecordDiagnostic
	dispatched atomic.Bool

	mu        sync.Mutex
	committed sdkactivity.Record
	outcome   sdkaction.Outcome
	observer  RunObserver
}

func newOwnedRecording(service *hostactivity.Service, owner string, started sdkactivity.Record) ownedRecording {
	return ownedRecording{
		service: service, owner: owner, id: started.ID, diagnostic: nil, dispatched: atomic.Bool{},
		mu: sync.Mutex{}, committed: started, outcome: "", observer: nil,
	}
}

func (r *ownedRecording) ID() string { return r.id }

// setAsking is best effort: a question is put whether or not the windows can be told of it.
func (r *ownedRecording) setAsking(question string, turn uint64) {
	_ = r.service.SetOwnedTaskAsking(r.owner, r.id, question, turn)
}

// Both native and relay attempts bind to their existing owned row.
func (r *ownedRecording) bindPreImage(changes []sdkaction.Change, previewedAt time.Time) error {
	if err := r.service.SetActionPreImage(r.owner, r.id, changes, previewedAt); err != nil {
		return resourcev2.NewError("UNAVAILABLE", "The action pre-image could not be saved.")
	}
	return nil
}

func (r *ownedRecording) Current() sdkactivity.Record {
	// Completed history can be cleared or evicted before the starter reads
	// its result. Preserve the acknowledgment without restoring the history.
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.service.CurrentOwnedTaskOr(r.owner, r.id, r.committed)
}

// The stream serializes validated frames with terminal delivery.
func (r *ownedRecording) observeAffected(frame *sdkaction.AffectedFrame) {
	r.mu.Lock()
	observer := r.observer
	r.mu.Unlock()
	if observer != nil {
		observer.Affected(frame)
	}
}

// The caller holds mu. Only the thread that takes the observer publishes it.
func (r *ownedRecording) takeFinishedRun() finishedRun {
	finish := finishedRun{observer: r.observer, outcome: r.outcome}
	r.observer = nil
	return finish
}

// The caller has chosen an immutable outcome under mu. Tell history before
// activity persistence so graph shutdown never needs to wait for activity IO.
func (r *ownedRecording) reserveRunFinish(finish finishedRun) {
	if reserver, ok := finish.observer.(runFinishReserver); ok {
		r.mu.Unlock()
		reserver.ReserveFinish(finish.outcome)
		r.mu.Lock()
	}
}

type nativeRecording struct {
	ownedRecording
	onError      func(plugin, id string, err error, unavailable bool)
	catalogReset func()

	presentation resourcev2.ActivityPresentation // Last accepted presentation, even if progress is queued.
	contextual   []resourcev2.ActivityAction
	running      bool
	// title is the title of a run on a borrowed connection, empty for every other.
	title string
}

func (r *nativeRecording) Observe(snapshot ActionSnapshot) {
	var outcome sdkaction.Outcome
	if snapshot.Terminal {
		outcome = snapshotOutcome(snapshot)
	}
	var reset func()
	if snapshot.Terminal {
		r.notePartial(&snapshot.Event)
	}
	r.update(outcome, func() (bool, error) {
		if snapshot.Terminal {
			if snapshot.Event.Error != nil && snapshot.Event.Error.Code == actionResetRequired {
				reset = r.catalogReset
			}
			r.catalogReset = nil
		}
		return r.observe(snapshot)
	})
	if reset != nil {
		reset()
	}
}

func (r *nativeRecording) update(outcome sdkaction.Outcome, apply func() (bool, error)) {
	r.mu.Lock()
	if r.outcome != "" {
		r.mu.Unlock()
		return
	}
	var finish finishedRun
	var span trace.Span
	if outcome != "" {
		r.outcome = outcome
		span = r.diagnostic.terminalSpan()
		finish = r.takeFinishedRun()
		r.reserveRunFinish(finish)
	}
	unavailable, err := apply()
	if outcome != "" {
		var empty resourcev2.ActivityPresentation
		r.presentation = empty
		r.contextual = nil
	}
	r.mu.Unlock()
	finish.publish()
	endActionStage(span, err)
	r.reportError(err, unavailable)
}

// Denial is a host outcome, not a provider stream event.
func denyRecording(recording Recording, presentation *resourcev2.ActivityPresentation) {
	switch r := recording.(type) {
	case *AgentRun:
		_ = r.Finish(sdkaction.OutcomeDenied)
	case *nativeRecording:
		r.update(sdkaction.OutcomeDenied, func() (bool, error) {
			if presentation != nil {
				presentation = new(mergeActivityPresentation(r.presentation, presentation, r.contextual))
			}
			return r.finish(sdkaction.OutcomeDenied, presentation)
		})
	}
}

// Skipping is a host outcome: the child never reached provider dispatch.
func skipBatchRecording(recording Recording, presentation resourcev2.ActivityPresentation) {
	if r, ok := recording.(*nativeRecording); ok {
		r.update(runOutcomeSkipped, func() (bool, error) { return r.finishSkipped(presentation) })
		return
	}
	event := cancelledActionEvent()
	event.Activity = &presentation
	recordActionSnapshot(recording, ActionSnapshot{Sequence: 1, Event: event, Terminal: true, ResultUnavailable: false})
}

func (r *nativeRecording) reportError(err error, unavailable bool) {
	if err != nil && r.onError != nil {
		r.onError(strings.TrimPrefix(r.owner, nativeActionOwnerPrefix), r.id, err, unavailable)
	}
}

func (r *nativeRecording) observe(snapshot ActionSnapshot) (bool, error) {
	update := snapshot.Event.Activity
	if !snapshot.Terminal {
		if update == nil && r.running {
			return false, nil // Data-only progress does not affect activity presentation.
		}
		presentation := mergeActivityPresentation(r.presentation, r.titled(update), r.contextual)
		presentation.Run = snapshot.Event.Run
		return r.progress(presentation)
	}

	// Without a terminal presentation change, let the store fold in queued progress.
	if update == nil && snapshot.Event.Error == nil && !snapshot.ResultUnavailable {
		return r.finish(r.outcome, nil)
	}
	if snapshot.Event.refused {
		r.service.MarkRunRefused(r.owner, r.id)
	}
	presentation := mergeActivityPresentation(r.presentation, r.titled(update), r.contextual)
	presentation.Run = snapshot.Event.Run
	if snapshot.Event.Error != nil {
		presentation = failedPresentation(presentation, update, snapshot.Event.Error)
		if snapshot.Event.notSent && presentation.Message == "" {
			// The host's own reason: nothing else was said of this run.
			presentation.Message = snapshot.Event.Error.Detail
		}
	}
	if snapshot.ResultUnavailable {
		presentation.Details = "The action completed, but its result could not be included in the activity update."
	}
	return r.finish(r.outcome, &presentation)
}

// failedPresentation is what the record of a run that ended in problem says: its cause as the message, unless the producer's last word has one of its own. What stood as the message before stays beside it:
// the note of who said yes, or what was said while the run went on.
func failedPresentation(p resourcev2.ActivityPresentation, last *resourcev2.ActivityPresentation, problem *apperror.AppError) resourcev2.ActivityPresentation {
	before := p.Message
	if last != nil && last.Message != "" {
		before = ""
	}
	note := hostactivity.SaidYes(before)
	if note {
		p.Message = ""
	}
	// Hub snapshots already carry only public-safe error details.
	p.Details = problem.Detail
	lost := last == nil && problem.Code == observationLostCode
	if lost {
		p = hostactivity.LostPresentation(p, lostWords(problem.Detail))
	}
	switch {
	case note:
		p.Message, p.Details = p.Details, before
	case !lost && before != "" && problem.Detail != "":
		p.Message, p.Details = problem.Detail, "Last message: "+before
	}
	return p
}

// lostWords is why a run was lost, by the detail of the event that ended it.
func lostWords(detail string) string {
	if detail == hostactivity.PluginStopped || detail == hostactivity.HostStopped || detail == hostactivity.TimedOut {
		return detail
	}
	return hostactivity.ContactLost
}

func snapshotOutcome(snapshot ActionSnapshot) sdkaction.Outcome {
	outcome, ok := snapshot.Event.Type.Outcome()
	if !ok {
		return sdkaction.OutcomeUnknown
	}
	return outcome
}

func (r *nativeRecording) finishSkipped(presentation resourcev2.ActivityPresentation) (bool, error) {
	if presentation.Actions == nil {
		presentation.Actions = r.contextual
	}
	return r.commitFinish(&presentation, func(update *resourcev2.ActivityPresentation) (sdkactivity.Record, error) {
		return r.service.FinishSkippedActionChild(r.owner, r.id, update)
	})
}

func (r *ownedRecording) finish(outcome sdkaction.Outcome, presentation *resourcev2.ActivityPresentation) (bool, error) {
	return r.commitFinish(presentation, func(update *resourcev2.ActivityPresentation) (sdkactivity.Record, error) {
		return r.service.FinishOwnedTask(r.owner, sdkactivity.FinishTaskRequest{
			ID: r.id, State: string(outcome), Presentation: update, Data: nil,
		})
	})
}

// The caller holds mu and has already reserved the terminal outcome. A
// rejected presentation must not discard a known outcome.
func (r *ownedRecording) commitFinish(presentation *resourcev2.ActivityPresentation, commit func(*resourcev2.ActivityPresentation) (sdkactivity.Record, error)) (bool, error) {
	record, err := commit(presentation)
	unavailable := err != nil
	if errors.Is(err, hostactivity.ErrTaskPresentation) {
		var fallbackErr error
		record, fallbackErr = commit(nil)
		err = errors.Join(err, fallbackErr)
		unavailable = fallbackErr != nil
	}
	if record.ID != "" {
		r.committed = record
	}
	return unavailable, err
}

func (r *nativeRecording) progress(presentation resourcev2.ActivityPresentation) (bool, error) {
	report := sdkactivity.ReportTaskRequest{
		ID: r.id, State: "running", Presentation: presentation, ObservedAt: "", Data: nil,
	}
	_, err := r.service.ReportActionProgress(r.owner, report)
	if err == nil {
		r.presentation = presentation.WithoutRun()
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

// titled keeps the title of a run on a borrowed connection: what a plugin reports never takes the owner out of it.
func (r *nativeRecording) titled(update *resourcev2.ActivityPresentation) *resourcev2.ActivityPresentation {
	if update == nil || r.title == "" {
		return update
	}
	kept := *update
	kept.Title = r.title
	return &kept
}

// titleVia is [agentOperationTitleVia] within the bound of a title: what a long one gives up is its own end, never the owner.
func titleVia(title string, lent recordedOwner) string {
	said := agentOperationTitleVia("", lent)
	if over := len(title) + len(said) - maxRecordTitle; over > 0 {
		title = strings.ToValidUTF8(title[:max(len(title)-over, 0)], "")
	}
	return title + said
}

func mergeActivityPresentation(current resourcev2.ActivityPresentation, update *resourcev2.ActivityPresentation, contextual []resourcev2.ActivityAction) resourcev2.ActivityPresentation {
	if update == nil {
		return current
	}
	presentation := *update
	if presentation.Actions == nil {
		presentation.Actions = contextual
	}
	return presentation
}
