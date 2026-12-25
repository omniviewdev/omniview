package actions

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// pageDeclineLimit is how many questions of one action the person refuses a plugin's pages in one window within pageDeclineMemory before no other one is asked. A no
// answers only the request it was given for, so without the limit a page that changes its input could ask without end.
const pageDeclineLimit = 3

// pagePluginDeclineLimit is the same for all actions of a plugin together, so that one with many actions asks no more for it.
const pagePluginDeclineLimit = 2 * pageDeclineLimit

// questionHeldBack is the detail of a run whose question was not put to the person, because they refused the like of it while it waited.
const questionHeldBack = "Not asked: refused a moment ago."

// pageAsk is what one call of a page puts to the person: the request, and the action and the plugin whatever the target and input. The broker reads it when the question's turn
// comes, so that questions that were in the line already are held too, and tells it a no before the next one's turn.
type pageAsk struct {
	hub                  *Hub
	same, action, plugin pageDeclineKey
	once                 sync.Once
	// shown is set when the question is put to the person.
	shown atomic.Bool
	// held is how long the page is to wait, set when the broker did not ask.
	held atomic.Int64
}

type pageAskKey struct{}

func pageAskIn(ctx context.Context) *pageAsk {
	ask, _ := ctx.Value(pageAskKey{}).(*pageAsk)
	return ask
}

// pageAskOf names what a page asks for: the same request is the same window, plugin, action, target and input. The incarnation that the page saw is not in it.
func pageAskOf(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (*pageAsk, bool) {
	same, named := pageDeclineKeyOf(ctx, pluginID, request)
	if !named {
		return nil, false
	}
	input, err := json.Marshal(request.Input)
	if err != nil {
		return nil, false
	}
	action, err := json.Marshal([]any{pluginID, request.Action})
	if err != nil {
		return nil, false
	}
	plugin, err := json.Marshal([]any{pluginID})
	if err != nil {
		return nil, false
	}
	same.edit = sha256.Sum256(input)
	return &pageAsk{
		hub: nil, same: same, action: pageDeclineKey{principal: same.principal, place: string(action), edit: [sha256.Size]byte{}},
		plugin: pageDeclineKey{principal: same.principal, place: string(plugin), edit: [sha256.Size]byte{}},
		once:   sync.Once{}, shown: atomic.Bool{}, held: atomic.Int64{},
	}, true
}

// paused says whether the question is not to be asked now, and keeps for how long.
func (a *pageAsk) paused() bool {
	if a == nil || a.hub == nil {
		return false
	}
	left := a.hub.pageDeclines.pause(a, a.hub.registry.now())
	a.held.Store(int64(left))
	return left > 0
}

// asking is paused for a question whose turn came: one that is not held is put to the person now.
func (a *pageAsk) asking() bool {
	if a.paused() {
		return false
	}
	if a != nil {
		a.shown.Store(true)
	}
	return true
}

// answered remembers, once, a no, a question that nobody answered in time, and one that was taken back after the person had seen it.
func (a *pageAsk) answered(reason string) {
	if a == nil || a.hub == nil {
		return
	}
	switch reason {
	case confirmationDenied, confirmationTimedOut:
	case confirmationCancelled:
		if !a.shown.Load() {
			return
		}
	default:
		return
	}
	a.once.Do(func() { a.hub.pageDeclines.answered(a, a.hub.registry.now(), reason) })
}

// pause is how long the page is answered without a question: the rest of the memory of the same request's no, or until fewer refused questions of the action
// and of the plugin than their limits are held.
func (d *pageDeclines) pause(ask *pageAsk, now time.Time) time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	left := d.held[ask.same].until.Sub(now)
	if refused := d.refusals[ask.action]; len(refused) == pageDeclineLimit {
		left = max(left, refused[0].Sub(now))
	}
	if refused := d.refusals[ask.plugin]; len(refused) == pagePluginDeclineLimit {
		left = max(left, refused[0].Sub(now))
	}
	return max(left, 0)
}

// answered counts a question that was not approved, for its action and its plugin, and remembers a no to its request. One that was taken back is no answer to the request.
func (d *pageDeclines) answered(ask *pageAsk, now time.Time, reason string) {
	if reason != confirmationCancelled {
		d.remember(ask.same, now, nil)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for key, refused := range d.refusals {
		if !now.Before(refused[len(refused)-1]) {
			delete(d.refusals, key)
		}
	}
	d.countLocked(ask.plugin, now, pagePluginDeclineLimit)
	d.countLocked(ask.action, now, pageDeclineLimit)
}

func (d *pageDeclines) countLocked(key pageDeclineKey, now time.Time, limit int) {
	refused, known := d.refusals[key]
	if !known && len(d.refusals) >= maxPageDeclines {
		return
	}
	if d.refusals == nil {
		d.refusals = make(map[pageDeclineKey][]time.Time)
	}
	refused = append(refused, now.Add(pageDeclineMemory))
	d.refusals[key] = refused[max(len(refused)-limit, 0):]
}

// askingPage starts what a page's call may put to the person, or answers it at once while it is held. The request that cannot be named is held against no one.
func (h *Hub) askingPage(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (context.Context, *pageAsk, error) {
	ask, named := pageAskOf(ctx, pluginID, request)
	if !named {
		return ctx, nil, nil
	}
	ask.hub = h
	if ask.paused() {
		return ctx, ask, pagePaused(ask)
	}
	return context.WithValue(ctx, pageAskKey{}, ask), ask, nil
}

// pagePaused is the answer to a call that nobody was asked about: the class of a decline, so that a page that knows no pause reads what it read before, and for how long.
func pagePaused(ask *pageAsk) error {
	denied := apperror.ForResource(resourcev2.NewError(actionDeclinedCode, pageDeclinedText), uuid.NewString())
	denied.NotDispatched = true
	denied.RetryAfterSeconds = int(math.Ceil(time.Duration(ask.held.Load()).Seconds()))
	return denied
}
