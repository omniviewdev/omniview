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

// pageAsk is what one call of a page puts to the person: the request, and the action whatever its target and input. The broker reads it when the question's turn
// comes, so that questions that were in the line already are held too, and tells it a no before the next one's turn.
type pageAsk struct {
	hub          *Hub
	same, action pageDeclineKey
	once         sync.Once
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
	place, err := json.Marshal([]any{pluginID, request.Action})
	if err != nil {
		return nil, false
	}
	same.edit = sha256.Sum256(input)
	return &pageAsk{
		hub: nil, same: same, action: pageDeclineKey{principal: same.principal, place: string(place), edit: [sha256.Size]byte{}},
		once: sync.Once{}, held: atomic.Int64{},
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

// answered remembers a no, and a question that nobody answered in time, once.
func (a *pageAsk) answered(reason string) {
	if a == nil || a.hub == nil || (reason != confirmationDenied && reason != confirmationTimedOut) {
		return
	}
	a.once.Do(func() { a.hub.pageDeclines.decline(a, a.hub.registry.now()) })
}

// pause is how long the page is answered without a question: the rest of the memory of the same request's no, or until fewer than pageDeclineLimit of the action's are held.
func (d *pageDeclines) pause(ask *pageAsk, now time.Time) time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	left := d.held[ask.same].until.Sub(now)
	if refused := d.ofAction[ask.action]; len(refused) == pageDeclineLimit {
		left = max(left, refused[0].Sub(now))
	}
	return max(left, 0)
}

// decline remembers the no to a request, and counts it for its action.
func (d *pageDeclines) decline(ask *pageAsk, now time.Time) {
	d.remember(ask.same, now, nil)
	d.mu.Lock()
	defer d.mu.Unlock()
	for key, refused := range d.ofAction {
		if !now.Before(refused[len(refused)-1]) {
			delete(d.ofAction, key)
		}
	}
	refused, known := d.ofAction[ask.action]
	if !known && len(d.ofAction) >= maxPageDeclines {
		return
	}
	if d.ofAction == nil {
		d.ofAction = make(map[pageDeclineKey][]time.Time)
	}
	refused = append(refused, now.Add(pageDeclineMemory))
	d.ofAction[ask.action] = refused[max(len(refused)-pageDeclineLimit, 0):]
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
