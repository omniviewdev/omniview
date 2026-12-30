package activity

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	frontendProducerLease = 30 * time.Second
	frontendLeaseInterval = 5 * time.Second
	maxFrontendSessions   = 128
)

// Actor is the host's attribution for an action. The session label is display
// text only; activity views do not expose the full session or grant ID.
type Actor struct {
	Kind         string `json:"kind"`
	SessionLabel string `json:"sessionLabel,omitempty"`
}

// QuestionExpired is the detail of a run whose question nobody answered in time.
const QuestionExpired = "The confirmation expired."

// QuestionDeclined is the detail of a run whose question was not answered with yes.
const QuestionDeclined = "The request was not approved."

// QuestionInLine stands for the id of a question that waits for its turn: no window shows it.
const QuestionInLine = "in line"

// StoppedByPerson is why a run ended that a person stopped.
const StoppedByPerson = "Stopped by you."

// StopRequested is the cancellation of a run that somebody asked to stop and that has not ended.
const StopRequested = cancellationRequested

// WorkGoesOn is what a run says at its end that a person only stopped following.
const WorkGoesOn = "What it started goes on."

// What the record of a change says of its yes where nobody was asked in a window apart: the window's dialog, a form's button, or a page.
const (
	ConfirmedInDialog = "Confirmed in the window"
	StartedFromForm   = "Started from a form"
	ConfirmedOnSheet  = "Confirmed on the page's sheet"
	StartedFromPage   = "Started from the page"
)

// SaidYes reports whether a record's message is what the host wrote of the yes, and no words of anyone about the run.
func SaidYes(message string) bool {
	switch message {
	case ConfirmedInDialog, StartedFromForm, ConfirmedOnSheet, StartedFromPage:
		return true
	}
	return false
}

// Why nobody can say how a run ended.
const (
	PluginStopped = "The plugin stopped."
	HostStopped   = "Omniview stopped."
	ContactLost   = "Contact lost."
	TimedOut      = "No answer in time."
)

// endedPresentation says in p why the observation of a run ended, where the host knows.
func endedPresentation(p resourcev2.ActivityPresentation, final bool, why string) resourcev2.ActivityPresentation {
	switch why {
	case "":
		return p
	case StoppedByPerson:
		return stoppedPresentation(p, final)
	}
	return LostPresentation(p, why)
}

// stoppedPresentation says that a person stopped the run of p. final says that p is what its producer said at the end, and not on the way: that is kept as it is.
func stoppedPresentation(p resourcev2.ActivityPresentation, final bool) resourcev2.ActivityPresentation {
	switch {
	case p.Message == "":
		p.Message = StoppedByPerson
	case final || p.Details != "":
		p.Message = StoppedByPerson + " " + p.Message
		redactText(&p.Message, maxMessageBytes)
	default:
		return LostPresentation(p, StoppedByPerson)
	}
	return p
}

// LostPresentation says why the run of p was lost. What it said last is no news of it any more, and is kept as that.
func LostPresentation(p resourcev2.ActivityPresentation, why string) resourcev2.ActivityPresentation {
	if p.Message == "" {
		p.Details = why
		return p
	}
	p.Details, p.Message = "Last message: "+p.Message, why
	return p
}

// Record is the activity view. Producers only report and receive SDK records.
type Record struct {
	sdk.Record
	Actor           *Actor                       `json:"actor,omitempty"`
	Origin          *access.Origin               `json:"origin,omitempty"`
	RetryRootID     string                       `json:"retryRootId,omitempty"`
	Attempt         uint32                       `json:"attempt,omitempty"`
	RetryEligible   bool                         `json:"retryEligible,omitempty"`
	RetrySuperseded bool                         `json:"retrySuperseded,omitempty"`
	TypeTarget      *resourcev2.TypeActionTarget `json:"typeTarget,omitempty"`
	BatchSize       int                          `json:"batchSize,omitempty"`
	BatchChild      bool                         `json:"batchChild,omitempty"`
	BatchSkipped    bool                         `json:"batchSkipped,omitempty"`
	// Unanswered says that the run never began, because nobody answered its question in time. Its saved state is "failed".
	Unanswered bool `json:"unanswered,omitempty"`
	// Declined says that the run never began, because the person who started it said no to its question. Its saved state is "denied".
	Declined bool `json:"declined,omitempty"`
	// Refused says that the provider answered that it did not make the write, before anything of the run was reported: it can be asked again. Its saved state is "failed". It is held in memory only.
	Refused bool `json:"refused,omitempty"`
	// Unfollowed says that a person stopped following the run, whose work goes on. Its saved state is "cancelled".
	Unfollowed bool `json:"unfollowed,omitempty"`
	// StopPending says that the person's stop is not known to have reached the plugin. The host gives it again while the run lives. It is held in memory only.
	StopPending bool        `json:"stopPending,omitempty"`
	Run         *RunSummary `json:"run,omitempty"`
	// Asking says that the run waits for the answer to its question. It is held in memory only.
	Asking bool `json:"asking,omitempty"`
	// Turn is the place of that question in the line, the lowest first: the host's order, which no list makes again. It is held in memory only.
	Turn uint64 `json:"turn,omitempty"`
	// AnsweredAt is when the question before the run was answered: the work began then. It is held in memory only.
	AnsweredAt string `json:"answeredAt,omitempty"`
	// Count is how often a message was told within a minute of the time before, where that is more than once. It is held in memory only.
	Count int `json:"count,omitempty"`
	// RepeatedAt is when it was told last, where that is more than once. It is held in memory only.
	RepeatedAt string `json:"repeatedAt,omitempty"`
	// Via says which way it came: from the host, from the process of the plugin that its source names, or from a page, which proves nothing of whose it is.
	Via string `json:"via,omitempty"`
	// Page is the plugin that a page says it is of. Code in a window says so, which is no proof.
	Page string `json:"page,omitempty"`
	// Lender is the plugin and the connection that the run borrowed, where Source names none. It is held in memory only.
	Lender *sdk.Source `json:"lender,omitempty"`
}

type Snapshot struct {
	Revision uint64   `json:"revision"`
	Records  []Record `json:"records"`
}

type Subscription struct {
	ID       string   `json:"id"`
	Snapshot Snapshot `json:"snapshot"`
}

type Change struct {
	Revision   uint64   `json:"revision"`
	Records    []Record `json:"records,omitempty"`
	RemovedIDs []string `json:"removedIds,omitempty"`
}

type frontendSession struct {
	caller        invocation.WindowIdentity
	viewOwner     string
	producerOwner string
	lastHeartbeat time.Time
}

// FrontendService admits only native host-window calls. A subscription ID is also
// an unguessable producer-session capability, bound to its issuing caller: the native window,
// or in server mode the browser document (invocation.CallerOf), which keeps its identity when its
// events socket drops and returns and Wails makes it another window.
// This keeps document reloads and different webviews from renewing each other's
// report-only work. The capability never grants plugin producer authority.
type FrontendService struct {
	Service *Service
	Realm   invocation.ContextScope
	// Feeds are the ones that the emit of Service delivers to. Without them the emit hears each change by itself.
	Feeds *WindowFeeds
	// Front brings the window of a question to the front, by its id, when it is the one that is asked now, and else says whether another is. Without it this build
	// shows none.
	Front func(question string) (shown, another bool)
	// Stops asks before a run is stopped. Without it no window of the host stops one.
	Stops StopJudge

	mu       sync.Mutex
	sessions map[string]frontendSession
	stop     context.CancelFunc
}

func (f *FrontendService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	leaseContext, stop := context.WithCancel(ctx)
	f.stop = stop
	go f.watchProducerLeases(leaseContext)
	return nil
}

func (f *FrontendService) ServiceShutdown() error {
	if f.stop != nil {
		f.stop()
	}
	// The retirement that follows publishes, and the windows are going away.
	f.Feeds.closeAll()
	return f.Service.Shutdown()
}

func (f *FrontendService) watchProducerLeases(ctx context.Context) {
	ticker := time.NewTicker(frontendLeaseInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case at := <-ticker.C:
			f.expireProducerSessions(at)
		}
	}
}

func (f *FrontendService) expireProducerSessions(at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, session := range f.sessions {
		if at.Sub(session.lastHeartbeat) <= frontendProducerLease {
			continue
		}
		// Keep the expired session for retry if durable retirement fails. Its
		// producer is already fenced, so no late report can claim an outcome.
		if err := f.Service.retire(session.producerOwner); err != nil {
			continue
		}
		f.Service.DropSubscriptions(session.viewOwner)
		f.Feeds.close(id)
		delete(f.sessions, id)
	}
}

func (f *FrontendService) caller(ctx context.Context) (application.Window, error) {
	if f.Realm == nil || ctx == nil {
		return nil, errors.New("native activity caller required")
	}
	window, ok := ctx.Value(application.WindowKey).(application.Window)
	if !ok || window == nil {
		return nil, errors.New("native activity caller required")
	}
	return window, nil
}

// A report-only session survives an events reconnect; permission to cancel an
// aggregate does not. Bind view controls to the actual current window scope.
func (f *FrontendService) viewPrincipal(ctx context.Context) invocation.Principal {
	_, principal := f.authenticatedWindow(ctx)
	return principal
}

func (f *FrontendService) authenticatedWindow(ctx context.Context) (invocation.AuthenticatedWindows, invocation.Principal) {
	var windows invocation.AuthenticatedWindows
	switch realm := f.Realm.(type) {
	case *invocation.WindowRealm:
		windows = invocation.NewAuthenticatedWindows(realm)
	case invocation.AuthenticatedWindows:
		windows = realm
	case *invocation.AuthenticatedWindows:
		windows = *realm
	default:
		return windows, invocation.Principal{}
	}
	_, scope, err := windows.AdmitCaller(ctx)
	if err != nil {
		return windows, invocation.Principal{}
	}
	return windows, scope.Principal()
}

func currentObserverWindow(ctx context.Context, windows invocation.AuthenticatedWindows, principal invocation.Principal) func() bool {
	if principal.Owner() == "" {
		return nil
	}
	return func() bool { return windows.CallerCurrent(ctx, principal) }
}

func (f *FrontendService) session(ctx context.Context, id string, renew bool) (frontendSession, error) {
	window, err := f.caller(ctx)
	if err != nil {
		return frontendSession{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	session, ok := f.sessions[id]
	if !ok || session.caller != invocation.CallerOf(ctx, window) {
		return frontendSession{}, errors.New("activity session unavailable")
	}
	if time.Since(session.lastHeartbeat) > frontendProducerLease {
		return frontendSession{}, errors.New("activity producer lease expired")
	}
	if renew {
		session.lastHeartbeat = time.Now()
		f.sessions[id] = session
	}
	return session, nil
}

// Heartbeat renews only the specified document's report-only producer lease
// and refreshes its projection if the document reconnected.
func (f *FrontendService) Heartbeat(ctx context.Context, id string) error {
	session, err := f.session(ctx, id, true)
	if err != nil {
		return err
	}
	windows, principal := f.authenticatedWindow(ctx)
	if current := currentObserverWindow(ctx, windows, principal); current != nil && f.Service.rebindView(session.viewOwner, id, principal, current) {
		f.Feeds.flushAll(id) // As in rebindViews.
	}
	return nil
}

// Snapshot, Subscribe and Attach leave out the texts of messages, and so do the events of a subscription that they armed: a plugin
// writes them freely, and the audit gateway passes these calls and these events on. A page of the app asks with the calls below.
func (f *FrontendService) Snapshot(ctx context.Context) (Snapshot, error) {
	snapshot, err := f.SnapshotWithText(ctx)
	return withoutTexts(snapshot), err
}

func (f *FrontendService) SnapshotWithText(ctx context.Context) (Snapshot, error) {
	window, err := f.caller(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	windows, principal := f.authenticatedWindow(ctx)
	// The browser reads a snapshot after reconnecting. Rebind its existing
	// listeners before publishing again, not the batches' cancellation owners.
	if current := currentObserverWindow(ctx, windows, principal); current != nil {
		f.rebindViews(invocation.CallerOf(ctx, window), principal, current)
	}
	return f.Service.snapshotFor(principal), nil
}

func (f *FrontendService) rebindViews(caller invocation.WindowIdentity, principal invocation.Principal, current func() bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	at := time.Now()
	for id, session := range f.sessions {
		if session.caller == caller && at.Sub(session.lastHeartbeat) <= frontendProducerLease &&
			f.Service.rebindView(session.viewOwner, id, principal, current) {
			// Views made for the former principal must not join a change that is newer than the snapshot that follows.
			f.Feeds.flushAll(id)
		}
	}
}

func (f *FrontendService) Subscribe(ctx context.Context) (Subscription, error) {
	subscription, err := f.SubscribeWithText(ctx)
	subscription.Snapshot = withoutTexts(subscription.Snapshot)
	return subscription, err
}

func (f *FrontendService) SubscribeWithText(ctx context.Context) (Subscription, error) {
	window, err := f.caller(ctx)
	if err != nil {
		return Subscription{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sessions) >= maxFrontendSessions {
		return Subscription{}, errors.New("activity session limit reached")
	}
	owner := "view:" + newID()
	subscription, err := f.Service.subscribeFor(owner, f.viewPrincipal(ctx))
	if err != nil {
		return Subscription{}, err
	}
	if f.sessions == nil {
		f.sessions = make(map[string]frontendSession)
	}
	producerOwner := "ui:" + newID()
	f.sessions[subscription.ID] = frontendSession{
		caller:        invocation.CallerOf(ctx, window),
		viewOwner:     owner,
		producerOwner: producerOwner,
		lastHeartbeat: time.Now(),
	}
	if err := f.Service.ActivateProducer(producerOwner); err != nil {
		delete(f.sessions, subscription.ID)
		_ = f.Service.Unsubscribe(owner, subscription.ID)
		return Subscription{}, err
	}
	return subscription, nil
}

// Attach arms publication under the same lock used to capture the snapshot.
// Clients install their subscription listener before calling this barrier.
func (f *FrontendService) Attach(ctx context.Context, id string) (Snapshot, error) {
	snapshot, err := f.attach(ctx, id, false)
	return withoutTexts(snapshot), err
}

// AttachWithText is Attach for a page of the app, which then listens to [textTopic].
func (f *FrontendService) AttachWithText(ctx context.Context, id string) (Snapshot, error) {
	return f.attach(ctx, id, true)
}

func (f *FrontendService) attach(ctx context.Context, id string, withText bool) (Snapshot, error) {
	session, err := f.session(ctx, id, false)
	if err != nil {
		return Snapshot{}, err
	}
	window, err := f.caller(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	f.Feeds.bind(id, window)
	windows, principal := f.authenticatedWindow(ctx)
	snapshot, err := f.Service.attachFor(session.viewOwner, id, principal, currentObserverWindow(ctx, windows, principal), withText)
	if err != nil {
		f.Feeds.close(id)
	}
	return snapshot, err
}

// Unsubscribe removes a view, never cancels work or immediately retires producers.
func (f *FrontendService) Unsubscribe(ctx context.Context, id string) error {
	session, err := f.session(ctx, id, false)
	if err != nil {
		return err
	}
	if err = f.Service.Unsubscribe(session.viewOwner, id); err != nil {
		return err
	}
	f.Feeds.close(id)
	return nil
}

func validateFrontendSource(spec sdk.Spec) error {
	if spec.Source != nil && (spec.Source.PluginID != "" || spec.Source.Resource != nil) {
		return errors.New("frontend observations cannot claim plugin provenance")
	}
	return nil
}

func (f *FrontendService) BeginTask(ctx context.Context, sessionID, encoded string) (sdk.Record, error) {
	session, sessionErr := f.session(ctx, sessionID, true)
	if sessionErr != nil {
		return sdk.Record{}, sessionErr
	}
	var request sdk.BeginTaskRequest
	if err := transportjson.Decode(encoded, &request); err != nil {
		return sdk.Record{}, err
	}
	if err := validateReportOnlyBeginTask(request); err != nil {
		return sdk.Record{}, err
	}
	if err := validateFrontendSource(request.Spec); err != nil {
		return sdk.Record{}, err
	}
	return f.Service.BeginOwnedTask(session.producerOwner, request.Spec, nil)
}

func (f *FrontendService) ReportTask(ctx context.Context, sessionID, encoded string) (sdk.Record, error) {
	session, err := f.session(ctx, sessionID, true)
	if err != nil {
		return sdk.Record{}, err
	}
	var request sdk.ReportTaskRequest
	if err := transportjson.Decode(encoded, &request); err != nil {
		return sdk.Record{}, err
	}
	return f.Service.ReportOwnedTask(session.producerOwner, request)
}

func (f *FrontendService) FinishTask(ctx context.Context, sessionID, encoded string) (sdk.Record, error) {
	session, err := f.session(ctx, sessionID, true)
	if err != nil {
		return sdk.Record{}, err
	}
	var request sdk.FinishTaskRequest
	if err := transportjson.Decode(encoded, &request); err != nil {
		return sdk.Record{}, err
	}
	return f.Service.FinishOwnedTask(session.producerOwner, request)
}

func (f *FrontendService) PublishMessage(ctx context.Context, sessionID, encoded string) (sdk.Record, error) {
	session, err := f.session(ctx, sessionID, true)
	if err != nil {
		return sdk.Record{}, err
	}
	var request sdk.Spec
	if err := transportjson.Decode(encoded, &request); err != nil {
		return sdk.Record{}, err
	}
	if request.Source != nil && request.Source.Resource != nil {
		return sdk.Record{}, errors.New("frontend observations cannot claim plugin provenance")
	}
	return f.Service.publishMessage(session.producerOwner, request)
}

func (f *FrontendService) UpsertAlert(ctx context.Context, sessionID, encoded string) (sdk.Record, error) {
	session, err := f.session(ctx, sessionID, true)
	if err != nil {
		return sdk.Record{}, err
	}
	var request sdk.AlertRequest
	if err := transportjson.Decode(encoded, &request); err != nil {
		return sdk.Record{}, err
	}
	if err := validateFrontendSource(request.Spec); err != nil {
		return sdk.Record{}, err
	}
	return f.Service.upsertAlert(session.producerOwner, request)
}

func (f *FrontendService) ResolveAlert(ctx context.Context, sessionID string, request sdk.ResolveAlertRequest) (sdk.Record, error) {
	session, err := f.session(ctx, sessionID, true)
	if err != nil {
		return sdk.Record{}, err
	}
	return f.Service.resolveAlert(session.producerOwner, request)
}

func (f *FrontendService) SetPresentation(ctx context.Context, request sdk.SetPresentationRequest) (Record, error) {
	if _, err := f.caller(ctx); err != nil {
		return Record{}, err
	}
	return f.Service.setPresentationFor(request, f.viewPrincipal(ctx))
}

// MarkRead keeps that a person has seen records, for every window.
func (f *FrontendService) MarkRead(ctx context.Context, ids []string) error {
	if _, err := f.caller(ctx); err != nil {
		return err
	}
	return f.Service.markRead(ids)
}

func (f *FrontendService) ClearHistory(ctx context.Context) error {
	if _, err := f.caller(ctx); err != nil {
		return err
	}
	return f.Service.ClearHistory()
}

// QuestionShown says what became of the wish to see the question of a run.
type QuestionShown struct {
	// Shown says that its window is at the front.
	Shown bool `json:"shown"`
	// Another says that the question which is asked now is not of this run. Other is the run it is of, where it is of one.
	Another bool   `json:"another"`
	Other   string `json:"other,omitempty"`
}

// ShowQuestion brings the window that asks about a run to the front, for the person to answer there. It takes no answer, and never brings up the question of
// another run in its place.
func (f *FrontendService) ShowQuestion(ctx context.Context, id string) (QuestionShown, error) {
	none := QuestionShown{Shown: false, Another: false, Other: ""}
	if _, err := f.caller(ctx); err != nil || f.Front == nil {
		return none, err
	}
	shown, another := f.Front(f.Service.QuestionOf(id))
	if shown || !another {
		return QuestionShown{Shown: shown, Another: false, Other: ""}, nil
	}
	return QuestionShown{Shown: false, Another: true, Other: f.Service.askingTask()}, nil
}

// RequestCancellation stops a run for the window that started it, and a task that its producer reports itself for any window. It is the one way that the runtime
// of a plugin reaches.
func (f *FrontendService) RequestCancellation(ctx context.Context, id string) (Record, error) {
	if _, err := f.caller(ctx); err != nil {
		return Record{}, err
	}
	windows, principal := f.authenticatedWindow(ctx)
	return f.Service.requestCancellation(id, principal, func() bool {
		return windows.CallerCurrent(ctx, principal)
	}, false)
}

// StopQuestion is what the window puts to the person before a run is stopped, in its own words. ID is for the yes, which is good once. Apart says that the
// question is asked in a window of the host's: the window draws none and answers with ID at once. None says that there is nothing to ask, as the stop ends only
// the watching of work that goes on: ID is empty, and the window stops the run at once.
// The host cannot tell the press of a person from a call of other code in the window, so such code can end the watching too, of the run of any window. The row says
// so, and no work is interrupted.
type StopQuestion struct {
	ID    string `json:"id"`
	Apart bool   `json:"apart,omitempty"`
	None  bool   `json:"none,omitempty"`
}

// StopVerdict is what became of a question: yes, or another one where the host holds it no more, or neither when the person said no.
type StopVerdict struct {
	Yes      bool
	Question *StopQuestion
}

// StopCaller is the window that asks to stop a run: whether the host made it, and whether the run was started in another window. Watching says that the stop
// ends only the watching of work that goes on. It is the host's own finding from the action it pinned, and never what a window says.
type StopCaller struct{ OfHost, Elsewhere, Watching bool }

// StopJudge has the person asked before a run is stopped. ctx carries the principal of the window, and ends with the run.
type StopJudge interface {
	AskStop(ctx context.Context, record *Record, by StopCaller) (StopQuestion, error)
	AnswerStop(ctx context.Context, record *Record, by StopCaller, question string) (StopVerdict, error)
}

// StopAnswer is the record of the run that was asked to stop, or the question that is to be answered instead. It has neither when the person said no.
type StopAnswer struct {
	Record   *Record       `json:"record,omitempty"`
	Question *StopQuestion `json:"question,omitempty"`
}

// AskStop answers the question that comes before a stop, to a window that may stop the run. It stops nothing, in no build.
func (f *FrontendService) AskStop(ctx context.Context, id string) (StopQuestion, error) {
	none := StopQuestion{ID: "", Apart: false, None: false}
	if _, err := f.caller(ctx); err != nil {
		return none, err
	}
	windows, principal := f.authenticatedWindow(ctx)
	record, by, err := f.Service.stoppable(id, principal, func() bool { return windows.CallerCurrent(ctx, principal) })
	if err != nil || f.Stops == nil {
		return none, errCancellationUnavailable
	}
	return f.Stops.AskStop(windows.Context(ctx), &record, by)
}

// StopRun stops a run for a person who said yes to its question ([FrontendService.AskStop]) in the host's own interface, in whichever window that is. Without a
// question that the host holds it stops nothing, but for a run whose stop has none ([StopQuestion.None]). A run that has ended meanwhile is answered as it is: nothing went wrong.
func (f *FrontendService) StopRun(ctx context.Context, id, question string) (StopAnswer, error) {
	if _, err := f.caller(ctx); err != nil {
		return StopAnswer{Record: nil, Question: nil}, err
	}
	windows, principal := f.authenticatedWindow(ctx)
	answer, err := f.stopRun(ctx, windows, principal, id, question)
	if err != nil {
		if record, ok := f.Service.ended(id, principal); ok {
			return StopAnswer{Record: &record, Question: nil}, nil
		}
	}
	return answer, err
}

func (f *FrontendService) stopRun(ctx context.Context, windows invocation.AuthenticatedWindows, principal invocation.Principal, id, question string) (StopAnswer, error) {
	none := StopAnswer{Record: nil, Question: nil}
	current := func() bool { return windows.CallerCurrent(ctx, principal) }
	record, by, err := f.Service.stoppable(id, principal, current)
	if err != nil || f.Stops == nil || question == "" && !by.Watching {
		return none, errCancellationUnavailable
	}
	if record.Task.Cancellation == cancellationRequested {
		return StopAnswer{Record: &record, Question: nil}, nil
	}
	asking, release := f.Service.whileStoppable(windows.Context(ctx), id)
	defer release()
	verdict, judgeErr := f.Stops.AnswerStop(asking, &record, by, question)
	if judgeErr == nil && !verdict.Yes {
		return StopAnswer{Record: nil, Question: verdict.Question}, nil
	}
	if judgeErr != nil && (asking.Err() == nil || ctx.Err() != nil) {
		return none, judgeErr
	}
	// Where the question ended with the run, or with a stop of another window, there is no yes: only what became of the run is answered.
	if judgeErr != nil {
		record, _, err = f.Service.stoppable(id, principal, current)
	} else {
		record, err = f.Service.requestCancellation(id, principal, current, true)
	}
	if err != nil {
		return none, err
	}
	return StopAnswer{Record: &record, Question: nil}, nil
}
