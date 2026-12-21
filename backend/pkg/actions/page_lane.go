package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// laneRun is the lane of a plugin page's `runAction`. It is a window's unary run that the page started: the page shares the window's JavaScript realm, so the host
// cannot tell the page's call from the window's own, and the lane is not a security boundary. It narrows what the sanctioned runtime call asks for, and it holds
// the host to the rule that the call means what its lane says: an action of a resource or a resource type (never a connection or a plugin, and never an id of the
// host's own namespace), asked and recorded as a row menu's run is, with a bound on what a page can put in front of the person.
const laneRun = "run"

// actionPageRunQuota is the most runs of the run lane that one window has in flight at once, from the call to its outcome, which includes the person's wait in the
// native confirmation. A page that asks for more waits for one to end: it cannot queue questions for the person without end. The broker also holds the questions
// of all pages to a share of the line (confirmationPageLimit), so that many windows together cannot fill it.
const actionPageRunQuota = 4

// pageDeclineMemory is how long a page's run that the person declined (or let expire) is answered as a denial without asking again. Without it a page that loops
// on `runAction` would put up a prompt for each pass. The person's own press is never held back by it: only a call of the run lane is.
const pageDeclineMemory = 30 * time.Second

// maxPageDeclines bounds what the hub remembers of declines. When it is full of unexpired ones, a new decline is not remembered.
const maxPageDeclines = 256

const (
	pageTargetRefusal = "A page runs actions on a resource or a resource type."
	pageHostRefusal   = "A page cannot run an action of the host."
	pageDeclinedText  = "The request was not approved."
	pageExpiredText   = "The confirmation expired."
)

type pageLaneKey struct{}

// pageLaneMark is what marks a call of the run lane: the window that holds the page. The hub reads it before it admits the call, when the window's principal is not
// yet in the request.
type pageLaneMark struct {
	window invocation.Principal
}

// withPageLane marks a call as made through the run lane. Only the Wails service sets it, with the window it admitted.
func withPageLane(ctx context.Context, window invocation.Principal) context.Context {
	return context.WithValue(ctx, pageLaneKey{}, pageLaneMark{window: window})
}

// pageLaneOf is the lane that a call was made through: laneRun, or "" for a call that no page made.
func pageLaneOf(ctx context.Context) string {
	if _, marked := ctx.Value(pageLaneKey{}).(pageLaneMark); marked {
		return laneRun
	}
	return ""
}

// requirePageRequest refuses a request of a page lane that is not about a resource or a resource type, and one that names an action of the host. The registry refuses
// a host id too; the lane says it first, as a refusal of the page's own, so that the page reads it as it reads every other refusal.
func requirePageRequest(request resourcev2.ActionRequest) error {
	if inHostNamespace(request.Action) {
		return resourcev2.NewError(actionForbiddenCode, pageHostRefusal)
	}
	if scope := request.Scope(); scope != sdkaction.ScopeInstance && scope != sdkaction.ScopeType {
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
func (s *Service) runPageLane(ctx context.Context, principal invocation.Principal, pluginID, encoded string) (RunResult, error) {
	var request resourcev2.ActionRequest
	if err := decodeRun(ctx, "resource.Action", pluginID, laneRun, encoded, &request); err != nil {
		return RunResult{}, err
	}
	if err := requirePageRequest(request); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	release, err := s.pageRuns.enter(principal)
	if err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	defer release()
	value, err := s.controller.Action(withPageLane(ctx, principal), pluginID, request)
	if err != nil {
		return RunResult{}, err
	}
	return RunResult{Value: &value, Handle: "", Record: nil, Delete: nil}, nil
}

// pageDeclines is what the hub remembers of the declines of pages' runs: for each window and each action on each target, until when the same call is answered
// as a denial without a question. The zero value is ready.
type pageDeclines struct {
	mu    sync.Mutex
	until map[pageDeclineKey]time.Time
}

type pageDeclineKey struct {
	principal invocation.Principal
	place     string
}

// pageDeclineKeyOf names what a page asks for, without its input or the incarnation it saw: asking again with other input is asking the same question. A request
// that cannot be named is held against no one.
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
	return pageDeclineKey{principal: mark.window, place: string(place)}, true
}

func (d *pageDeclines) holds(key pageDeclineKey, now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return now.Before(d.until[key])
}

func (d *pageDeclines) remember(key pageDeclineKey, now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for held, until := range d.until {
		if !now.Before(until) {
			delete(d.until, held)
		}
	}
	if len(d.until) >= maxPageDeclines {
		return
	}
	if d.until == nil {
		d.until = make(map[pageDeclineKey]time.Time)
	}
	d.until[key] = now.Add(pageDeclineMemory)
}

// pageDenied is the answer to a page's run that was not approved: the class of the person's decline, and the host's attestation that nothing was dispatched.
func pageDenied(text string) error {
	denied := apperror.ForResource(resourcev2.NewError(actionDeclinedCode, text), uuid.NewString())
	denied.NotDispatched = true
	return denied
}

// pageRun is Action for a call of the run lane. It answers a call that the person declined a moment ago without asking again, tells the person's silence from
// the host's own deadlines (an expired confirmation is a denial, the same class as a decline; a deadline of the host's work keeps its class), and remembers a
// decline. Time is the registry's clock, so that a test sets it.
func (h *Hub) pageRun(ctx context.Context, pluginID string, input resourcev2.ActionRequest) (resourcev2.Value, error) {
	key, named := pageDeclineKeyOf(ctx, pluginID, input)
	if named && h.pageDeclines.holds(key, h.registry.now()) {
		return resourcev2.Value{}, pageDenied(pageDeclinedText)
	}
	value, err := h.action(ctx, pluginID, input)
	if err == nil {
		return value, nil
	}
	var expired expiredConfirmationError
	var app *apperror.AppError
	switch {
	case errors.As(err, &expired):
		err = pageDenied(pageExpiredText)
	case errors.As(err, &app) && app.Code == actionDeclinedCode:
	default:
		return resourcev2.Value{}, err
	}
	if named {
		h.pageDeclines.remember(key, h.registry.now())
	}
	return resourcev2.Value{}, err
}
