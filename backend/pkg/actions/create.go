package actions

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/runs"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// CreateActionID belongs to the host, as [ApplyActionID] does.
const CreateActionID = "omniview/resource.create.v1"

const (
	createOperation = "resource.Create"
	createLabel     = "Create"

	minPressBytes = 26
	maxPressBytes = 64

	// PressUsed is the code of a create whose press was used for something else, or for what nobody can read.
	PressUsed = "PRESS_USED"

	statusRun       = "run"
	statusRefused   = "refused"
	statusDenied    = "denied"
	statusCancelled = "cancelled"
	// statusUnknownPress answers a call that only asks: the host knows nothing of the press.
	statusUnknownPress = "unknown-press"

	createPageOnly       = "Only a page of a plugin can create this. Nothing was sent."
	createNoWindow       = "This build of Omniview cannot ask you about a create, so it creates nothing."
	createUnchecked      = "Could not check the account. Nothing was sent."
	createElsewhere      = "The connection now reaches another account. Nothing was sent."
	createLooksElsewhere = "The connection now reaches another account, so nobody can look here."
	createLookUnchecked  = "Could not check the account."
	createStillOpen      = "It still goes on."
	createNoSuchRun      = "This page has no such run."
	createPluginEnded    = "The plugin stopped. Nothing was sent."
	createUnreadable     = "Omniview cannot read what became of this."
	createNoFolder       = "Omniview cannot read its folder of creates, so it creates nothing."
	createTooSlow        = "The plugin did not answer in time. Nothing was sent."
	createEnded          = "Omniview had stopped waiting for it. Nothing was sent."
	createTooMany        = "Too many creates at once. Nothing was sent."
	createTooLarge       = "This object cannot be shown whole, so it cannot be confirmed. Nothing was sent."

	// createAnswerWithin is how long a page waits after the send. The run goes on.
	createAnswerWithin = 5 * time.Second
	// createChecksWithin is how long the plugin has for each of the two checks between the yes and the send.
	createChecksWithin = 15 * time.Second
	// createBeginWithin is how long the host waits for a begin of the lane write. Then the observer takes over.
	createBeginWithin = 30 * time.Second
	// withdrawnFor is how long a withdrawal that came before its create is kept.
	withdrawnFor  = time.Minute
	maxWithdrawns = 256

	// The arguments of a create that the catalog, the lane and a refusal name.
	createNameArgument  = "name"
	createRouteArgument = "route"
	createInvalidInput  = "INVALID_INPUT"
)

// CreateHubEntry is the host's create as the catalog lists it. A page runs it through a lane of its own, and nobody through this entry.
func CreateHubEntry() HubEntry {
	entry := ApplyHubEntry()
	entry.Descriptor.ID, entry.Descriptor.Label, entry.Descriptor.Scope = CreateActionID, createLabel, sdkaction.ScopeType
	entry.Descriptor.Description = "Create a resource."
	entry.Descriptor.Confirmation = &sdkaction.Confirmation{Title: "Create?", Message: "The resource will be created.", Label: createLabel}
	entry.Descriptor.ParamsSchema = sdkaction.Schema{
		Properties: map[string]sdkaction.SchemaProperty{
			createNameArgument: applyParam(sdkaction.SchemaString, "The name, where a person gives it."),
			applyObjectParam:   applyParam(sdkaction.SchemaObject, "The object to create."),
		},
		Required: []string{applyObjectParam}, Description: "", AdditionalProperties: new(false),
	}.Ptr()
	return entry
}

// CreateRequest is a create on its way through the door.
type CreateRequest struct {
	Press  string
	Route  resourcev2.AccessRoute
	Target resourcev2.TypeActionTarget
	Name   string
	Object resourcev2.Value
	// After is an earlier run that can have made the object: the question names it.
	After string
	// Known only asks what became of the press. It asks nobody, saves nothing and sends nothing.
	Known bool
	// Call names this one call of the press, for [Hub.WithdrawCreate].
	Call string
	// Sent, when set, is called once nothing keeps the page's place any more.
	Sent func()
}

// CreatePlace is which account a connection reaches, as far as somebody says so.
type CreatePlace struct {
	// State and Place are the plugin's ([types.PlaceReached]). An empty state says that the plugin has no way to tell.
	State, Place string
	// System and Hint are digests, and Moved is the last move that a person answered.
	System, Hint, Moved string
}

func (p CreatePlace) same(q CreatePlace) bool { return p == q }

// CreatePlan is assembled by the resource controller. Place, Recheck and Dispatch are called in this order after the yes.
type CreatePlan struct {
	Context, Lifetime               context.Context
	Generation, Digest, DisplayName string
	Revision                        uint64
	// IDDimension is the dimension of a list's scope that selects one name, where the type has one.
	IDDimension string
	// Exists says that an object of this name is there.
	Exists bool
	// Privacy, Covered and Sensitive are those of an [ApplyPlan].
	Privacy   ApplyScope
	Covered   func(resourcev2.Value) ([][]string, error)
	Sensitive bool
	// Writes says that the plugin declares this create: Facts are what it says, and the run can be looked at.
	Writes bool
	Facts  resourcev2.CreateFacts
	// Place asks which account the connection reaches now.
	Place func(context.Context) (CreatePlace, error)
	// DryRun is nil where the plugin has none for this create.
	DryRun   func(context.Context) (resourcev2.Record, error)
	Recheck  func(context.Context) error
	Dispatch func(context.Context, writegate.Pass, resourcev2.WriteHead) (resourcev2.RunAnswer, error)
	Release  func()
}

// CreateAnswer is what came of one press.
type CreateAnswer struct {
	Status            string            `json:"status"`
	Run               *runs.View        `json:"run,omitempty"`
	Message           string            `json:"message,omitempty"`
	Fields            map[string]string `json:"fields,omitempty"`
	Code              string            `json:"code,omitempty"`
	RetryAfterSeconds int               `json:"retryAfterSeconds,omitempty"`
}

func createRefused(code, message string) CreateAnswer {
	return CreateAnswer{Status: statusRefused, Run: nil, Message: message, Fields: nil, Code: code, RetryAfterSeconds: 0}
}

func createCancelled() CreateAnswer {
	return CreateAnswer{Status: statusCancelled, Run: nil, Message: "", Fields: nil, Code: "", RetryAfterSeconds: 0}
}

// createFlights are the presses that are asked about, and the withdrawals that came first. The zero value is ready.
type createFlights struct {
	mu        sync.Mutex
	calls     map[string]*createFlight
	withdrawn map[string]time.Time
}

// createFlight is one press from its call to its answer.
type createFlight struct {
	asked  string
	done   chan struct{}
	answer CreateAnswer

	mu      sync.Mutex
	calls   map[string]bool
	pending *pendingConsent
	taken   bool // Withdrawn.
}

// join is the flight of a press, and whether the caller is the one that flies it. gone says that this call was withdrawn before it came: whether anything was
// sent for its press is for the caller to find out. A call with other content is no part of the flight, so that its withdrawal takes nothing back.
func (f *createFlights) join(key, call, asked string, now time.Time) (_ *createFlight, first, gone bool) { //nolint:nonamedreturns // Their names tell the two apart.
	f.mu.Lock()
	defer f.mu.Unlock()
	if until, ok := f.withdrawn[key+"\x00"+call]; ok && call != "" {
		delete(f.withdrawn, key+"\x00"+call)
		gone = now.Before(until)
	}
	if one := f.calls[key]; one != nil {
		if one.asked == asked {
			one.mu.Lock()
			one.calls[call] = true
			one.mu.Unlock()
		}
		return one, false, gone
	}
	if f.calls == nil {
		f.calls = map[string]*createFlight{}
	}
	var unanswered CreateAnswer
	one := &createFlight{asked: asked, done: make(chan struct{}), answer: unanswered, mu: sync.Mutex{}, calls: map[string]bool{call: true}, pending: nil, taken: false}
	f.calls[key] = one
	return one, true, gone
}

// flying is the flight of a press, if it has one now.
func (f *createFlights) flying(key string) *createFlight {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[key]
}

func (f *createFlights) end(key string, one *createFlight) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.calls, key)
	close(one.done)
}

// withdraw takes back the question of a call. One that did not come yet is remembered, and taken back when it comes. It answers false where another call of
// the press has a question that stands.
func (f *createFlights) withdraw(key, call string, now time.Time) bool {
	f.mu.Lock()
	one := f.calls[key]
	if one == nil || !one.has(call) {
		defer f.mu.Unlock()
		return f.rememberLocked(key, call, now) && one == nil
	}
	f.mu.Unlock()
	return one.withdraw()
}

func (f *createFlights) rememberLocked(key, call string, now time.Time) bool {
	for old, until := range f.withdrawn {
		if !now.Before(until) {
			delete(f.withdrawn, old)
		}
	}
	if call == "" || len(f.withdrawn) >= maxWithdrawns {
		return false
	}
	if f.withdrawn == nil {
		f.withdrawn = map[string]time.Time{}
	}
	f.withdrawn[key+"\x00"+call] = now.Add(withdrawnFor)
	return true
}

// has says that the call is one of the flight. A withdrawal that names none is of whoever flies.
func (f *createFlight) has(call string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return call == "" || f.calls[call]
}

func (f *createFlight) withdraw() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pending != nil && !f.pending.withdraw() {
		return false
	}
	f.taken = true
	return true
}

type createFlightKey struct{}

func (f *createFlight) attach(pending *pendingConsent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pending = pending; f.taken {
		pending.withdraw()
	}
}

func (f *createFlight) isTaken() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.taken
}

func createKey(plugin, by, press string) string { return plugin + "\x00" + by + "\x00" + press }

// WithdrawCreate takes back the question of a press that nobody has answered yet. The call that made it answers what became of it.
func (h *Hub) WithdrawCreate(ctx context.Context, plugin, press, call string) (bool, error) {
	by, err := createCaller(ctx)
	if err != nil {
		return false, err
	}
	if !validPress(press) || len(call) > maxPressBytes {
		return false, invalidApply("A withdrawal needs the press of its create.")
	}
	taken := h.creates.withdraw(createKey(plugin, by, press), call, h.follow.clock.Now())
	// Asked last: a press that has a file was sent, or is about to be, and nothing of it is taken back.
	return taken && !h.sentPress(plugin, by, press), nil
}

// sentPress says that a press has a file. Until then nothing was sent for it, and only then may "cancelled" be said.
func (h *Hub) sentPress(plugin, by, press string) bool {
	if h.follow.files == nil {
		return false
	}
	_, known := h.follow.files.Press(plugin, by, press)
	return known
}

func validPress(press string) bool {
	return len(press) >= minPressBytes && len(press) <= maxPressBytes && !strings.ContainsFunc(press, func(r rune) bool {
		return r != '-' && (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z')
	})
}

// createCaller is who a create is by. An agent does not come through this door yet: the relay has its own.
func createCaller(ctx context.Context) (string, error) {
	principal, ok := invocation.PrincipalOf(ctx)
	if !ok || principal.Kind() != invocation.KindWindow {
		return "", resourcev2.NewError(actionForbiddenCode, createPageOnly)
	}
	return runs.ByPerson, nil
}

// RunNativeCreate is the door of every create of a page. One press is one run and one send: a press that is known answers what became
// of it, and two calls of one press are one. The host asks the person, always. The run is saved before it is sent, and a page is
// answered when the plugin is, or after a while with the run as it stands.
func (h *Hub) RunNativeCreate(ctx context.Context, plugin string, in CreateRequest, prepare func(context.Context, CreateRequest) (CreatePlan, error)) (_ CreateAnswer, retErr error) { //nolint:nonamedreturns // The span ends with the error.
	ctx, end := telemetryutil.StartOp(ctx, resourceTracer(), createOperation, attribute.String("plugin_id", plugin))
	defer end(&retErr)
	var unanswered CreateAnswer
	by, err := createCaller(ctx)
	if err != nil {
		return h.createEnd(err), nil
	}
	if !validPress(in.Press) || len(in.Call) > maxPressBytes {
		return unanswered, invalidApply("A create needs a press of 26 to 64 letters, digits and hyphens.")
	}
	files := h.follow.files
	if files == nil {
		if in.Known {
			return unanswered, resourcev2.NewError("UNAVAILABLE", createNoFolder)
		}
		return createRefused("UNAVAILABLE", createNoFolder), nil
	}
	asked := files.Asked(runs.Asked{
		Connection: in.Route.Connection, Provider: in.Target.Provider, Type: in.Target.Type, Name: in.Name, Scope: in.Target.Scope, Object: in.Object,
	})
	if in.Known {
		return h.knownCreate(ctx, plugin, by, asked, in.Press)
	}
	if files.Ready(plugin) != nil {
		if known, ok := files.Press(plugin, by, in.Press); ok {
			return h.knownPress(ctx, known, asked), nil
		}
		return createRefused("UNAVAILABLE", createNoFolder), nil
	}
	if asked == "" {
		return unanswered, invalidApply("The object cannot be created as it is.")
	}
	key := createKey(plugin, by, in.Press)
	one, first, gone := h.creates.join(key, in.Call, asked, h.follow.clock.Now())
	if !first {
		if gone && one.asked == asked {
			one.withdraw() // As if it had come first. The flight says what became of the press.
		}
		return one.answerTo(ctx, asked)
	}
	defer h.creates.end(key, one)
	// 1. The press is known by its file.
	if known, ok := files.Press(plugin, by, in.Press); ok {
		one.answer = h.knownPress(ctx, known, asked)
		return one.answer, nil
	}
	if gone {
		one.answer = createCancelled()
		return one.answer, nil
	}
	one.answer = h.create(context.WithValue(ctx, createFlightKey{}, one), plugin, by, asked, in, prepare)
	if one.answer.Status != statusRun && one.isTaken() && !h.sentPress(plugin, by, in.Press) {
		one.answer = createCancelled()
	}
	return one.answer, nil
}

// answerTo is what the flight answers another call of its press.
func (f *createFlight) answerTo(ctx context.Context, asked string) (CreateAnswer, error) {
	if f.asked != asked {
		return createRefused(PressUsed, "Already used for another create. Nothing more was sent."), nil
	}
	select {
	case <-f.done:
		return f.answer, nil
	case <-ctx.Done():
		var unanswered CreateAnswer
		return unanswered, ctx.Err() // Nobody hears it. The first call goes on.
	}
}

// knownCreate answers a call that only asks what became of its press. The flight comes first: it ends after the file is there. An error says that nobody can
// tell.
func (h *Hub) knownCreate(ctx context.Context, plugin, by, asked, press string) (CreateAnswer, error) {
	if one := h.creates.flying(createKey(plugin, by, press)); one != nil {
		return one.answerTo(ctx, asked)
	}
	var answer CreateAnswer
	if known, ok := h.follow.files.Press(plugin, by, press); ok {
		return h.knownPress(ctx, known, asked), nil
	}
	if h.follow.files.Ready(plugin) != nil {
		return answer, resourcev2.NewError("UNAVAILABLE", createNoFolder)
	}
	answer.Status = statusUnknownPress
	return answer, nil
}

// knownPress answers a press that has a file.
func (h *Hub) knownPress(ctx context.Context, known runs.Known, asked string) CreateAnswer {
	if known.Unreadable {
		return createRefused(PressUsed, createUnreadable)
	}
	if known.Later {
		answer := createRefused(PressUsed, "Already used, by a newer Omniview. Nothing more was sent.")
		answer.Run = new(runs.ViewOfNewer(known.Newer))
		return answer
	}
	f := known.File
	ctx, cancel := context.WithTimeout(ctx, createAnswerWithin)
	defer cancel()
	view := h.viewOf(ctx, f)
	if f.Asked != asked {
		what := "another create"
		if name := f.Called(); name != "" {
			what = name
		}
		answer := createRefused(PressUsed, "Already used for "+what+". Nothing more was sent.")
		answer.Run = &view
		return answer
	}
	return h.answerOf(f, view)
}

// answerOf is a run as its press is answered: a refusal is a refusal, today and after a restart.
func (h *Hub) answerOf(f runs.File, view runs.View) CreateAnswer {
	if f.Outcome == string(resourcev2.Refused) {
		said := h.follow.saidOf(f.RunID)
		answer := createRefused(f.Code, said.message)
		answer.Fields = said.fields
		if answer.Message == "" {
			answer.Message = apperror.WriteSentence(resourcev2.VerbCreate, f.Code)
		}
		return answer
	}
	return CreateAnswer{Status: statusRun, Run: &view, Message: "", Fields: nil, Code: "", RetryAfterSeconds: 0}
}

// replaces says that the plugin declares that the create can replace an object. The person is asked whether it may.
func (p CreatePlan) replaces() bool { return p.Writes && p.Facts.Overwrites == resourcev2.Yes }

// taken says that an object of the name is there, which the create cannot replace.
func (p CreatePlan) taken() bool { return p.Exists && !p.replaces() }

// reached is the account that the connection reaches right now.
func (p CreatePlan) reached(ctx context.Context) (CreatePlace, error) {
	place, err := p.Place(ctx)
	switch {
	case ctx.Err() != nil:
		return place, ctx.Err()
	case err != nil || place.State == types.PlaceNotKnown:
		return place, resourcev2.NewError("UNAVAILABLE", createUnchecked)
	}
	return place, nil
}

// unmoved says that the create can still be sent as the person was asked.
func (p CreatePlan) unmoved(ctx context.Context, asked CreatePlace) error {
	if err := p.reaches(ctx, asked); err != nil {
		return err
	}
	return p.Recheck(ctx)
}

// reaches says that the connection reaches the account that the person was asked about.
func (p CreatePlan) reaches(ctx context.Context, asked CreatePlace) error {
	now, err := p.reached(ctx)
	if err == nil && !now.same(asked) {
		err = resourcev2.NewError(actionResetRequired, createElsewhere)
	}
	return err
}

// unsentError is the host's own reason why the create of a saved run was not sent. It is no sentence of the plugin.
type unsentError struct{ error }

func (e unsentError) Unwrap() error { return e.error }

func unsent(err error) error { return resourcev2.WriteRefused(unsentError{err}) }

// inTime bounds what the plugin is asked between the yes and the send: a yes is not for long.
func (h *Hub) inTime(ctx context.Context, ask func(context.Context) error) error {
	asking, cancel := context.WithCancel(ctx)
	defer cancel()
	var late atomic.Bool
	defer h.follow.clock.AfterFunc(createChecksWithin, func() { late.Store(true); cancel() })()
	err := ask(asking)
	if late.Load() && ctx.Err() == nil {
		return resourcev2.NewError("UNAVAILABLE", createTooSlow)
	}
	return err
}

// send is the one send of a saved run. The SDK compares the account of a declared create, where the plugin names one. Any other create is compared here once
// more, after the save and everything else that takes time. What is left between the two is the call itself.
func (h *Hub) send(ctx context.Context, plan CreatePlan, asked CreatePlace, pass writegate.Pass, f runs.File) (resourcev2.RunAnswer, error) {
	var none resourcev2.RunAnswer
	if !plan.Writes || asked.State == "" {
		if err := h.inTime(ctx, func(ctx context.Context) error { return plan.reaches(ctx, asked) }); err != nil {
			return none, unsent(err)
		}
	}
	if !h.stillOpen(f.RunID) {
		return none, unsent(resourcev2.NewError(actionCancelledCode, createEnded))
	}
	return plan.Dispatch(ctx, pass, f.Head)
}

// stillOpen asks for a run under the lock that every end of it takes. The one rule of the send: once a run has ended, whoever ended it, nothing is sent for it.
// An end that comes after this finds a run that is being sent, and says that nobody knows.
func (h *Hub) stillOpen(run string) bool {
	open := false
	_, _ = h.follow.files.Change(run, func(f *runs.File) { open = f.Open }) // It changes nothing. A run that is gone has ended.
	return open
}

// askCreate asks the person, and holds their yes to what they were asked. The first error is why there is no yes, and the second why it is worth nothing any more.
func (h *Hub) askCreate(ctx context.Context, place *seat, question access.Confirmation, plan CreatePlan, plugin string, in CreateRequest, account CreatePlace) (unsaid, moved error) { //nolint:nonamedreturns // Their names tell the two apart.
	warnings := h.createWarnings(plan, plugin, in)
	for {
		if err := h.askSeated(ctx, place, withWarnings(question, warnings)); err != nil {
			return err, nil
		}
		// 7. The account first: what is another one is told as that, and not as a catalog that moved.
		if err := h.inTime(ctx, func(ctx context.Context) error { return plan.unmoved(ctx, account) }); err != nil {
			return nil, err
		}
		// Another create can have been sent while this question stood in the line. The person has not read of it, so their yes is none to it.
		now := h.createWarnings(plan, plugin, in)
		if slices.Equal(now, warnings) {
			return nil, nil
		}
		warnings = now
		var err error
		if place, err = h.reserveQuestion(ctx); err != nil {
			return err, nil
		}
	}
}

// create is the steps 2 to 10 of the door. Each that fails ends it, and until the save nothing is left behind.
//
//nolint:funlen,gocognit // The steps have one order, which is read here.
func (h *Hub) create(ctx context.Context, plugin, by, asked string, in CreateRequest, prepare func(context.Context, CreateRequest) (CreatePlan, error)) CreateAnswer {
	target := Target{PluginID: plugin, Subject: routeSubject(in.Route), TypeTarget: &in.Target}
	invoked := target.Invocation(resourcev2.VerbCreate)
	invoked.Object = in.Name
	ctx, err := h.host.Admit(ctx, applyAdmission, invoked)
	if err != nil {
		return h.createEnd(err)
	}
	if originOf(ctx) != nil {
		return h.createEnd(invalidApply("A create cannot have a run origin."))
	}
	// The name is part of what the person says no to: a no to one name is none to another.
	what := nullValue()
	what.Kind, what.Map = mcpMapKind, map[string]resourcev2.Value{createNameArgument: stringValue(in.Name), applyObjectParam: in.Object}
	ctx, page, err := h.askingPage(ctx, plugin, target.Request(CreateActionID, what))
	if err != nil {
		return h.createEnd(err)
	}
	if err = h.runs.refuses(plugin, "", in.Route.Connection); err != nil {
		return h.createEnd(err)
	}
	if !h.broker.canAskPerson() {
		return createRefused("UNSUPPORTED", createNoWindow)
	}
	// 2 and 3.
	plan, err := prepare(ctx, in)
	if err != nil {
		if ctx.Err() != nil {
			return h.createEnd(ctx.Err())
		}
		return createFailed(err)
	}
	release := sync.OnceFunc(plan.Release)
	sent := false
	defer func() {
		if !sent {
			release()
		}
	}()
	if plan.taken() {
		return createRefused(applyConflictCode, "A "+createKind(plan.DisplayName, in.Target.Type)+" named "+apperror.SpelledDisplayText(in.Name)+" is there already.")
	}
	pending, err := h.beginConsent(h.withTraceStageFilter(plan.Context), plan.Lifetime)
	if err != nil {
		return h.createEnd(err)
	}
	defer pending.end()
	if flight, ok := ctx.Value(createFlightKey{}).(*createFlight); ok {
		flight.attach(pending)
	}
	// ended is why nothing was sent: a plugin that died is not a person who gave up.
	ended := func(err error) CreateAnswer {
		if plan.Lifetime.Err() != nil {
			return createRefused("UNAVAILABLE", createPluginEnded)
		}
		return h.createEnd(err)
	}
	// failed is ended for what the plugin answered: a plugin that forbids it is no person who said no.
	failed := func(err error) CreateAnswer {
		if pending.ctx.Err() != nil {
			return ended(pending.ctx.Err())
		}
		return createFailed(err)
	}
	seat, err := h.reserveQuestion(pending.ctx)
	if err != nil {
		return ended(err)
	}
	defer seat.release()
	// 4.
	var stored *resourcev2.Value
	if plan.DryRun != nil {
		record, dryErr := plan.DryRun(pending.ctx)
		if dryErr != nil {
			return failed(dryErr)
		}
		stored = &record.Body
	}
	// 5.
	place, err := plan.reached(pending.ctx)
	if err != nil {
		return failed(err)
	}
	// 6.
	confirmation, err := h.createQuestion(plan, plugin, in, stored, place)
	if err != nil {
		return h.createEnd(err)
	}
	unsaid, moved := h.askCreate(pending.ctx, seat, confirmation, plan, plugin, in, place)
	if unsaid != nil {
		pending.answered(false)
		if page != nil && page.held.Load() > 0 {
			unsaid = pagePaused(page)
		}
		return ended(unsaid)
	}
	if moved != nil {
		return failed(moved)
	}
	pending.answered(true)
	f := h.newRun(plan, plugin, by, asked, in, place)
	send, answered, err := h.AwaitWrite(context.WithoutCancel(plan.Context), plugin, "", strings.TrimSpace(createLabel+" "+in.Name), nil)
	defer func() {
		if !sent {
			answered()
		}
	}()
	if err != nil {
		return ended(err)
	}
	pass, err := h.gate.Ask(send, plugin, in.Route.Connection, writegate.Write)
	if err != nil {
		return ended(err)
	}
	if err = pending.commit(); err != nil {
		return ended(err)
	}
	if err = KeepRunning(plan.Context); err != nil {
		return ended(err)
	}
	// 8.
	h.rememberRun(f.RunID, runs.HeldOf(in.Object, hiddenValues(confirmation.Context.Changes, in.Object), in.Name))
	h.follow.sending(f.RunID, true)
	if err = h.follow.files.Begin(f); err != nil {
		h.follow.sending(f.RunID, false)
		h.follow.forget(f.RunID)
		return h.unsavedCreate(ctx, plugin, by, in.Press, asked, err)
	}
	// 9 and 10 go on without the page.
	sent = true
	if in.Sent != nil {
		in.Sent()
	}
	settled := h.sendCreate(send, plan, place, pass, f, func() { answered(); release() })
	h.follow.within(createAnswerWithin, settled)
	f, _ = h.follow.files.Run(f.RunID)
	return h.answerOf(f, h.viewSent(f))
}

func stringValue(text string) resourcev2.Value {
	value := nullValue()
	value.Kind, value.String = applyStringKind, text
	return value
}

// newRun is the file of a create right before its send: open, and nothing known.
func (h *Hub) newRun(plan CreatePlan, plugin, by, asked string, in CreateRequest, place CreatePlace) runs.File {
	var f runs.File
	now := h.follow.clock.Now().UnixMilli()
	f.Format, f.RunID, f.Press, f.Asked, f.Plugin, f.By, f.Began, f.Heard = 1, resourcev2.NewRunID(), in.Press, asked, plugin, by, now, now
	f.Lane = runs.LaneMutate
	if plan.Writes {
		f.Lane, f.Effects = runs.LaneWrite, shownEffects(plan.Facts.Effects)
	}
	f.Head = resourcev2.WriteHead{
		Route: in.Route, RunID: f.RunID, Verb: resourcev2.VerbCreate, Target: in.Target, Name: in.Name, Place: place.Place, Followed: false,
	}
	f.System, f.Hint, f.Moved = place.System, place.Hint, place.Moved
	f.Open, f.Effect = true, string(resourcev2.EffectUnknown)
	return f
}

// unsavedCreate answers a create that could not be saved, of which nothing was sent.
func (h *Hub) unsavedCreate(ctx context.Context, plugin, by, press, asked string, err error) CreateAnswer {
	if errors.Is(err, runs.ErrKnown) {
		if known, ok := h.follow.files.Press(plugin, by, press); ok {
			return h.knownPress(ctx, known, asked)
		}
	}
	h.logRun(ctx, "A create could not be saved, so it was not sent", plugin, err)
	message := "Omniview could not write to its folder: " + diskReason(err) + ". Nothing was sent."
	if errors.Is(err, runs.ErrLeft) {
		message += " A line about it can stay."
	}
	return createRefused("UNAVAILABLE", message)
}

// createEnd is the answer of a create that sent nothing.
func (h *Hub) createEnd(err error) CreateAnswer {
	var expired expiredConfirmationError
	app := createProblem(err)
	switch {
	case errors.As(err, &expired), app.Code == actionDeclinedCode:
		answer := CreateAnswer{Status: statusDenied, Run: nil, Message: "", Fields: nil, Code: "", RetryAfterSeconds: 0}
		if app.RetryAfterSeconds > 0 {
			answer.Code, answer.RetryAfterSeconds = "PAUSED", app.RetryAfterSeconds
		}
		return answer
	case errors.Is(err, context.Canceled), app.Code == actionCancelledCode:
		return createCancelled()
	case !apperror.IsNotSent(err) && (app.Code == actionForbiddenCode || app.Code == actionUnauthorizedCode):
		return CreateAnswer{Status: statusDenied, Run: nil, Message: "", Fields: nil, Code: app.Code, RetryAfterSeconds: 0}
	}
	answer := createRefused(app.Code, app.Detail)
	answer.Fields = app.Fields
	return answer
}

// createFailed is the answer of a create that sent nothing because of what the plugin, or the host's look at it, answered: refused, with the sentence.
func createFailed(err error) CreateAnswer {
	app := createProblem(err)
	answer := createRefused(app.Code, app.Detail)
	if said, shown := apperror.PublicText(reasonOf(err).Message, saidRunes); shown {
		answer.Message = said
	}
	answer.Fields = app.Fields
	return answer
}

// createProblem is an error as the person who gave the input reads it, with the fields that the plugin named.
func createProblem(err error) *apperror.AppError {
	app := apperror.ForResource(err, "")
	var held *apperror.AppError
	if errors.As(err, &held) {
		app.RetryAfterSeconds = held.RetryAfterSeconds
	}
	if errors.As(apperror.WithFields(app), &held) {
		return held
	}
	return app
}
