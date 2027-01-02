package actions

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// laneRun is the lane of a plugin page's `runAction`. It is a window's run that the page started, unary or, for a streaming action, tracked: the page shares the window's JavaScript realm, so the host
// cannot tell the page's call from the window's own, and the lane is not a security boundary. It narrows what the sanctioned runtime call asks for, and it holds
// the host to the rule that the call means what its lane says: an action of a resource, a resource type or the plugin itself (never a connection, and never an id of the
// host's own namespace), asked and recorded as a row menu's run is, with a bound on what a page can put in front of the person.
const laneRun = "run"

// laneFront is [laneRun] from the page the person is at: on screen in the focused window. A change that needs their yes is asked by the window's own dialog ([Question]) and not in a window apart.
const laneFront = "front"

// laneRead is the lane of a plugin page's `callAction`, the quiet read. It is the same window's unary run, narrowed the same way (no connection as its target, no id of the
// host), and the host holds its meaning too: it runs an action whose descriptor, as the host holds it, says that it reads, and no other.
const laneRead = "read"

// actionPageRunQuota is the most runs of the run lane that one window has in flight at once, from the call to its answer (the outcome of a finite action, the
// readiness of a streaming one), which includes the person's wait in the native confirmation. A page that asks for more waits for one to end: it cannot queue questions for the person without end. The broker also holds the questions
// of all pages to a share of the line (confirmationPageLimit), so that many windows together cannot fill it.
const actionPageRunQuota = 4

// pageDeclineMemory is how long a page's call that the person declined (or let expire) is answered as a denial without asking again. Without it a page that loops
// on `runAction` or on a confirming `callAction` would put up a prompt for each pass. The key is the window, plugin, action, target and input, not the lane, and pageDeclineLimit and pagePluginDeclineLimit bound the questions of one action and of one plugin whatever their input (page_pause.go). The person's own
// press is never held back by it: only a call of a page lane is.
const pageDeclineMemory = 30 * time.Second

// maxPageDeclines bounds what the hub remembers of declines. When it is full of unexpired ones, a new decline is not remembered.
const maxPageDeclines = 256

const (
	pageTargetRefusal = "A page runs actions on a resource, a resource type or its plugin."
	pageApplyRefusal  = "A page applies an edit to one resource."
	pageHostRefusal   = "A page cannot run an action of the host."
	pageReadRefusal   = "This call runs only actions that read. Use runAction to run an action that changes something."
	pageDeclinedText  = "The request was not approved."
	pageExpiredText   = hostactivity.QuestionExpired
	pageWithdrawnText = "The page changed before the request was approved."
	pageApplyWaiting  = "An apply of this resource from this window is already waiting."
)

type pageLaneKey struct{}

// pageLaneMark is what marks a call of a page lane: the lane, and the window that holds the page. The hub reads it before it admits the call, when the window's
// principal is not yet in the request.
type pageLaneMark struct {
	lane   string
	window invocation.Principal
	// front says that the page is the one the person is at ([laneFront]).
	front bool
}

// withPageLane marks a call as made through a page lane. Only the Wails service sets it, with the lane the window named and the window it admitted.
func withPageLane(ctx context.Context, lane string, window invocation.Principal) context.Context {
	// [laneFront] is the run lane from the page the person is at, and is the run lane to everything but the rails.
	mark := pageLaneMark{lane: lane, window: window, front: lane == laneFront}
	if mark.front {
		mark.lane = laneRun
	}
	return context.WithValue(ctx, pageLaneKey{}, mark)
}

// pageLaneOf is the lane that a call was made through: laneRun, laneRead, or "" for a call that no page made.
func pageLaneOf(ctx context.Context) string {
	mark, _ := ctx.Value(pageLaneKey{}).(pageLaneMark)
	return mark.lane
}

// requirePageLane holds the read lane to its meaning: it runs an action that reads. It reads the descriptor that the registry resolved and pinned for the run, never
// what the request says of the action, and it is called where every run takes its descriptor, before anything is asked or recorded. Only the effect `read` is a read:
// a descriptor with no effect, or one this host does not know, is not, so the rule fails closed. A call with no page lane, and a call of the run lane, are not held to it.
func requirePageLane(ctx context.Context, descriptor *sdkaction.Descriptor) error {
	if pageLaneOf(ctx) == laneRead && descriptor.Effect != sdkaction.EffectRead {
		return readLaneRefusalError{resourcev2.NewError(actionForbiddenCode, pageReadRefusal)}
	}
	return nil
}

// readLaneRefusalError is the refusal of the read lane. It is a FORBIDDEN to every caller that reads only the class. A FORBIDDEN shows only the class's own words
// once it is made public, so the Wails service gives this one its sentence (an author's to read: it names runAction) when it answers the page.
type readLaneRefusalError struct{ error }

func (e readLaneRefusalError) Unwrap() error { return e.error }

// readLaneRefusal is what the page is told of a read-lane refusal: the class FORBIDDEN, the sentence that says where a write goes, and the host's attestation that
// nothing was dispatched.
func readLaneRefusal() error {
	refusal := apperror.ForResource(resourcev2.NewError(actionForbiddenCode, pageReadRefusal), uuid.NewString())
	refusal.Detail = pageReadRefusal
	return classifyRunError(refusal, true)
}

// requirePageRequest refuses a request of a page lane that is about a connection, and one that names an action of the host, but for one: the
// run lane takes the host's apply on one resource (pageApplies). The registry refuses a host id too; the lane says it first, as a refusal of the page's own, so that
// the page reads it as it reads every other refusal.
//
// A request with neither a connection nor a target is about the plugin itself. It is looked up in the plugin's own actions alone and reaches a handler that has no
// client of a connection, so an action of a connection never runs as one. A resource or a type with no connection is not valid.
func requirePageRequest(lane string, request resourcev2.ActionRequest) error {
	if lane == laneRun && request.Action == ApplyActionID {
		if request.Scope() != sdkaction.ScopeInstance || request.ExpectedDescriptor != nil || request.DelegationToken != nil {
			return resourcev2.NewError(actionForbiddenCode, pageApplyRefusal)
		}
		return nil
	}
	if inHostNamespace(request.Action) {
		return resourcev2.NewError(actionForbiddenCode, pageHostRefusal)
	}
	if request.Scope() == sdkaction.ScopeConnection {
		return resourcev2.NewError(actionForbiddenCode, pageTargetRefusal)
	}
	return nil
}

// pageRunQuota counts the runs of the run lane in flight for each window. The zero value is ready.
type pageRunQuota struct {
	mu     sync.Mutex
	active map[invocation.Principal]int
}

// enter takes a place for one run, or refuses it with the limit error when the window has actionPageRunQuota in flight. The function it returns gives the
// place back.
func (q *pageRunQuota) enter(principal invocation.Principal) (func(), error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.active[principal] >= actionPageRunQuota {
		return nil, apperror.ForResource(resourcev2.NewError("RESOURCE_LIMIT", "Too many active actions."), uuid.NewString())
	}
	if q.active == nil {
		q.active = make(map[invocation.Principal]int)
	}
	q.active[principal]++
	return sync.OnceFunc(func() { q.leave(principal) }), nil
}

func (q *pageRunQuota) leave(principal invocation.Principal) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.active[principal] > 1 {
		q.active[principal]--
		return
	}
	delete(q.active, principal)
}

// runPageLane runs a page's call through the unary run of the hub as the window that holds the page.
func (s *Service) runPageLane(ctx context.Context, principal invocation.Principal, pluginID, lane, encoded string) (RunResult, error) {
	// What the request is held to is the run lane's, from whichever page.
	from := lane
	if lane == laneFront {
		lane = laneRun
	}
	var request resourcev2.ActionRequest
	if err := decodeRun(ctx, "resource.Action", pluginID, lane, encoded, &request); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	if err := requirePageRequest(lane, request); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	// Only a run holds a place in the window's count; a read holds none, and what it can put in front of the person is held to the pages' share in the broker.
	if lane == laneRun {
		release, err := s.pageRuns.enter(principal)
		if err != nil {
			return RunResult{}, classifyRunError(err, true)
		}
		defer release()
	}
	if request.Action == ApplyActionID {
		return s.runPageApply(withPageLane(ctx, from, principal), principal, pluginID, request)
	}
	value, activityID, err := s.controller.RunPageAction(withPageLane(ctx, from, principal), pluginID, request)
	if err != nil {
		var refused readLaneRefusalError
		if errors.As(err, &refused) {
			return RunResult{}, readLaneRefusal()
		}
		if lane == laneRun {
			err = withPluginFields(request.Action, err)
		}
		return RunResult{}, err
	}
	return RunResult{Value: &value, Handle: "", Record: nil, Delete: nil, ActivityID: activityID, Question: nil, Message: "", Sent: nil}, nil
}

// runPageWithdraw withdraws the window's page apply of one resource that the person has not approved yet: the window asks it when the page that asked is no
// longer the page on screen with that record. The answer says whether a question was withdrawn; after the person's yes, nothing is, and the run answers its
// own outcome. A withdrawal holds no place in the window's count.
func (s *Service) runPageWithdraw(ctx context.Context, principal invocation.Principal, pluginID, encoded string) (RunResult, error) {
	var request resourcev2.ActionRequest
	if err := decodeRun(ctx, "resource.Action", pluginID, laneRunWithdraw, encoded, &request); err != nil {
		return RunResult{}, err
	}
	if request.Action != ApplyActionID {
		return RunResult{}, classifyRunError(resourcev2.NewError(actionForbiddenCode, pageApplyRefusal), true)
	}
	if err := requirePageRequest(laneRun, request); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	withdrawn, err := s.controller.WithdrawPageApply(withPageLane(ctx, laneRun, principal), pluginID, ApplyRequest{Route: request.Route, Reference: request.Reference, Input: request.Input}, request.OperationID)
	if err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	return boolRunResult(withdrawn), nil
}

// runPageApply runs a page's apply on the window's own apply path, with every fence of it: only a window the host made, the stored object read at the revision the
// page names, the change list asked of the person in the native window, one fenced update, and the run recorded. The page is told the outcome, never the record.
// That the resource is one the page shows is the window's to check before it sends the request (the page shares the window's realm, so the lane is not a boundary);
// that it is a resource of the page's own plugin is the catalog's to check here.
func (s *Service) runPageApply(ctx context.Context, principal invocation.Principal, pluginID string, request resourcev2.ActionRequest) (RunResult, error) {
	if err := s.requireHostWindow(ctx, principal); err != nil {
		return RunResult{}, err
	}
	ctx = context.WithValue(ctx, pageApplyNonceKey{}, request.OperationID)
	if _, err := s.controller.RunApply(ctx, pluginID, ApplyRequest{Route: request.Route, Reference: request.Reference, Input: request.Input}); err != nil {
		return RunResult{}, classifyRunError(err, false)
	}
	return RunResult{Value: new(nullValue()), Handle: "", Record: nil, Delete: nil, ActivityID: "", Question: nil, Message: "", Sent: nil}, nil
}

func nullValue() resourcev2.Value {
	return resourcev2.Value{Kind: valueKindNull, Bool: false, String: "", Int: "", Uint: "", Double: 0, Timestamp: "", List: nil, Map: nil}
}

// pageDeclines is what the hub remembers of pages' runs for a while: for each window and each action on each target, until when the same call is answered
// without a question. It holds the declines, answered as a denial, or the refused dry runs of pages' applies, answered with their refusal; each has its own
// bound, so that refusals never push a decline out. The zero value is ready.
type pageDeclines struct {
	mu   sync.Mutex
	held map[pageDeclineKey]pageMemory
	// refusals holds, for each window and action and for each window and plugin, until when the last refused questions count, the oldest first and at most as many as the limit.
	refusals map[pageDeclineKey][]time.Time
}

type pageMemory struct {
	until time.Time
	// refusal is what a refused dry run answered; a decline has none.
	refusal *apperror.AppError
}

type pageDeclineKey struct {
	principal invocation.Principal
	place     string
	// edit is the digest of the input that a decline is of, or of what a refused dry run was asked about.
	edit [sha256.Size]byte
}

// pageEditKeyOf names one edit of the place of key: the object's incarnation and the apply's input, the expected revision with it.
func pageEditKeyOf(key pageDeclineKey, input ApplyRequest) (pageDeclineKey, bool) {
	encoded, err := json.Marshal([]any{input.Reference.Incarnation, input.Input})
	if err != nil {
		return key, false
	}
	key.edit = sha256.Sum256(encoded)
	return key, true
}

// pageDeclineKeyOf names the place of what a page asks for: the window, the plugin, the action and the target, without the input or the incarnation the page saw.
func pageDeclineKeyOf(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (pageDeclineKey, bool) {
	var none pageDeclineKey
	mark, _ := ctx.Value(pageLaneKey{}).(pageLaneMark)
	var instance string
	if !zeroReference(request.Reference) {
		var err error
		if instance, err = resourcev2.AddressKey(request.Reference.Address); err != nil {
			return none, false
		}
	}
	var typeTarget []any
	if target := request.TypeTarget; target != nil {
		// The key names the target, not how its scope was written: dimensions and the values of a selection are sorted (on copies).
		scope := make([][]any, 0, len(target.Scope))
		for _, constraint := range target.Scope {
			var values []string
			if constraint.Values != nil {
				values = slices.Sorted(slices.Values(*constraint.Values))
			}
			scope = append(scope, []any{constraint.Dimension, string(constraint.Match), constraint.Values != nil, values})
		}
		slices.SortFunc(scope, func(a, b []any) int {
			return strings.Compare(fmt.Sprint(a), fmt.Sprint(b))
		})
		typeTarget = []any{target.Provider, target.Authority, target.Type, scope}
	}
	place, err := json.Marshal([]any{pluginID, request.Action, request.Route.Connection, instance, typeTarget})
	if err != nil {
		return none, false
	}
	return pageDeclineKey{principal: mark.window, place: string(place), edit: [sha256.Size]byte{}}, true
}

// refused is a copy of the refusal remembered for key, or nil.
func (d *pageDeclines) refused(key pageDeclineKey, now time.Time) *apperror.AppError {
	d.mu.Lock()
	defer d.mu.Unlock()
	memory := d.held[key]
	if !now.Before(memory.until) || memory.refusal == nil {
		return nil
	}
	refusal := *memory.refusal
	return &refusal
}

func (d *pageDeclines) remember(key pageDeclineKey, now time.Time, refusal *apperror.AppError) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for held, memory := range d.held {
		if !now.Before(memory.until) {
			delete(d.held, held)
		}
	}
	if len(d.held) >= maxPageDeclines {
		return
	}
	if d.held == nil {
		d.held = make(map[pageDeclineKey]pageMemory)
	}
	d.held[key] = pageMemory{until: now.Add(pageDeclineMemory), refusal: refusal}
}

// pageDenied is the answer to a page's run that was not approved: the class of the person's decline, and the host's attestation that nothing was dispatched.
func pageDenied(text string) error {
	denied := apperror.ForResource(resourcev2.NewError(actionDeclinedCode, text), uuid.NewString())
	denied.NotDispatched = true
	return denied
}

// pageApplyFlight is a page's apply in flight: the window's nonce for it, the question it waits on once it is asked, and whether the window withdrew it.
type pageApplyFlight struct {
	mu        sync.Mutex
	nonce     string
	pending   *pendingConsent
	withdrawn bool
	// refusedDryRun says that the plugin's dry run of it answered a failure.
	refusedDryRun bool
}

func (f *pageApplyFlight) refuseDryRun() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refusedDryRun = true
}

func (f *pageApplyFlight) dryRunRefused() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refusedDryRun
}

type pageApplyFlightKey struct{}

// pageApplyNonceKey holds the window's nonce for a page's apply (its operation id): a withdrawal names the apply by it.
type pageApplyNonceKey struct{}

// attach gives the flight its question. A flight the window withdrew before the question was asked withdraws it at once.
func (f *pageApplyFlight) attach(pending *pendingConsent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pending = pending
	if f.withdrawn {
		pending.withdraw()
	}
}

// withdraw withdraws the flight unless the person's yes already committed it, and says whether it did.
func (f *pageApplyFlight) withdraw() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.withdrawn || (f.pending != nil && !f.pending.withdraw()) {
		return false
	}
	f.withdrawn = true
	return true
}

func (f *pageApplyFlight) isWithdrawn() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.withdrawn
}

// pageApplyFlights are the pages' applies in flight, one for each window and resource. The zero value is ready.
type pageApplyFlights struct {
	mu      sync.Mutex
	flights map[pageDeclineKey]*pageApplyFlight
}

// begin holds the place of a page's apply of a resource, or says that one is already waiting.
func (a *pageApplyFlights) begin(key pageDeclineKey, nonce string) (*pageApplyFlight, func(), bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, waiting := a.flights[key]; waiting {
		return nil, nil, false
	}
	if a.flights == nil {
		a.flights = map[pageDeclineKey]*pageApplyFlight{}
	}
	flight := &pageApplyFlight{mu: sync.Mutex{}, nonce: nonce, pending: nil, withdrawn: false, refusedDryRun: false}
	a.flights[key] = flight
	return flight, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.flights, key)
	}, true
}

// withdraw withdraws the apply of the key that the window named by its nonce. A stale nonce (of an earlier apply of the same record) or none matches nothing.
func (a *pageApplyFlights) withdraw(key pageDeclineKey, nonce string) bool {
	a.mu.Lock()
	flight := a.flights[key]
	a.mu.Unlock()
	return flight != nil && nonce != "" && flight.nonce == nonce && flight.withdraw()
}

// WithdrawPageApply withdraws the calling window's page apply of one resource, named by the window's nonce for it, unless the person's answer already
// stands (anything but a yes) or the work was committed, and says whether it did. Nothing in flight, or another apply, is a withdrawal of nothing.
func (h *Hub) WithdrawPageApply(ctx context.Context, pluginID string, input ApplyRequest, nonce string) (bool, error) {
	key, named := pageDeclineKeyOf(ctx, pluginID, resourcev2.ActionRequest{
		Route: input.Route, Reference: input.Reference, TypeTarget: nil, Action: ApplyActionID, Input: input.Input, OperationID: "", ExpectedDescriptor: nil,
		DelegationToken: nil,
	})
	return named && h.pageApplies.withdraw(key, nonce), nil
}

// pageApply is RunNativeApply for a page's run: a decline is remembered and the same apply is denied without a question for a while, and an expired question is a
// denial, as RunPageAction does for a page's action. A window has one apply of a resource waiting at a time, and may withdraw it before the person's yes
// (WithdrawPageApply): the run is then a denial before dispatch, which is no decline to remember.
func (h *Hub) pageApply(ctx context.Context, pluginID string, input ApplyRequest, run func(context.Context) (sdkactivity.Record, error)) (sdkactivity.Record, error) {
	var none sdkactivity.Record
	request := resourcev2.ActionRequest{
		Route: input.Route, Reference: input.Reference, TypeTarget: nil, Action: ApplyActionID, Input: input.Input, OperationID: "", ExpectedDescriptor: nil,
		DelegationToken: nil, ExpectedRevision: nil,
	}
	key, named := pageDeclineKeyOf(ctx, pluginID, request)
	ctx, ask, err := h.askingPage(ctx, pluginID, request)
	if err != nil {
		return none, err
	}
	// An edit whose dry run was refused a moment ago is answered with that refusal: the plugin is not asked again, and another edit is.
	var edit pageDeclineKey
	var editNamed bool
	if named {
		if edit, editNamed = pageEditKeyOf(key, input); editNamed {
			if refusal := h.pageRefusals.refused(edit, h.registry.now()); refusal != nil {
				return none, refusal
			}
		}
	}
	var flight *pageApplyFlight
	if named {
		var release func()
		var ok bool
		nonce, _ := ctx.Value(pageApplyNonceKey{}).(string)
		if flight, release, ok = h.pageApplies.begin(key, nonce); !ok {
			return none, applyProblem(ctx, resourcev2.NewError("RESOURCE_LIMIT", pageApplyWaiting), false)
		}
		defer release()
		ctx = context.WithValue(ctx, pageApplyFlightKey{}, flight)
	}
	record, err := run(ctx)
	if err == nil {
		return record, nil
	}
	if flight != nil && flight.isWithdrawn() {
		return record, pageDenied(pageWithdrawnText)
	}
	var app *apperror.AppError
	// A right is no part of the edit: one given back a moment later must reach the plugin.
	if editNamed && flight != nil && flight.dryRunRefused() && errors.As(err, &app) && app.Code != actionForbiddenCode {
		h.pageRefusals.remember(edit, h.registry.now(), app)
		return record, err
	}
	var expired expiredConfirmationError
	switch {
	case errors.As(err, &expired):
		err = pageDenied(pageExpiredText)
	case ask != nil && ask.held.Load() > 0:
		err = pagePaused(ask)
	}
	return record, err
}

// RunPageAction is Action for a call of a page lane, and answers the id of the record of a run that goes on after the answer (a streaming action).
// It serves the run lane and the read lane (a read that confirms asks the person too, and a decline through either is the person's
// answer to the same question). It answers a call that the person declined a moment ago without asking again, tells the person's silence from
// the host's own deadlines (an expired confirmation is a denial, the same class as a decline; a deadline of the host's work keeps its class), and remembers a
// decline. Time is the registry's clock, so that a test sets it.
func (h *Hub) RunPageAction(ctx context.Context, pluginID string, input resourcev2.ActionRequest) (resourcev2.Value, string, error) {
	ctx, ask, err := h.askingPage(ctx, pluginID, input)
	if err != nil {
		return resourcev2.Value{}, "", err
	}
	value, activityID, err := h.action(ctx, pluginID, input)
	if err == nil {
		return value, activityID, nil
	}
	var expired expiredConfirmationError
	switch {
	case errors.As(err, &expired):
		err = pageDenied(pageExpiredText)
	case ask != nil && ask.held.Load() > 0:
		err = pagePaused(ask)
	}
	return resourcev2.Value{}, "", err
}
