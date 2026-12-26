package actions

import (
	"cmp"
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// A person's yes to a confirmed read of one object, asked for by its plugin's page, stands for that object's other reads of the same declared group, as revealing and copying a value are: the same
// incarnation on the same connection, from the same window, while the person is at that window and the rails of an unasked change hold, until a page of the
// window closes or the machine sleeps, and for readYesLife at most. Nothing else is ever kept as allowed.
const readYesLife = 10 * time.Minute

type readYesKey struct {
	window invocation.Principal
	// object is the reference as sent, which holds the incarnation.
	plugin, connection, object, stamp, generation, group string
}

type readYeses struct {
	mu   sync.Mutex
	held map[readYesKey]time.Time // when the yes was given
}

func (r *readYeses) give(key readYesKey, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.held == nil {
		r.held = make(map[readYesKey]time.Time)
	}
	for held, at := range r.held {
		if now.Sub(at) >= readYesLife {
			delete(r.held, held)
		}
	}
	r.held[key] = now
}

func (r *readYeses) stands(key readYesKey, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	at, ok := r.held[key]
	return ok && now.Sub(at) < readYesLife
}

func (r *readYeses) forget(of func(readYesKey) bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for key := range r.held {
		if of(key) {
			delete(r.held, key)
		}
	}
}

// SetWindowFocused tells the hub how to know that the window a call came from is the one the person is at. Without it no yes is used a second time.
func (h *Hub) SetWindowFocused(focused func(context.Context) bool) { h.windowFocused = focused }

// ForgetReads drops the yeses of a window: a page of it closed or moved to another object.
func (h *Hub) ForgetReads(window invocation.Principal) {
	h.yeses.forget(func(key readYesKey) bool { return key.window == window })
}

// ForgetAllReads drops every yes: the machine is going to sleep.
func (h *Hub) ForgetAllReads() { h.yeses.forget(func(readYesKey) bool { return true }) }

// readYesKeyOf is what a yes to this run would stand for, and false where none is kept: anything but a confirmed read of one object's incarnation, from a page of
// the plugin itself, while no plugin without a process of its own runs code in the window.
func (h *Hub) readYesKeyOf(ctx context.Context, plugin string, action *preparedAction) (readYesKey, bool) {
	var none readYesKey
	request, ok := invocation.FromContext(ctx)
	mark, page := ctx.Value(pageLaneKey{}).(pageLaneMark)
	descriptor := action.Request.ExpectedDescriptor
	if !ok || !page || descriptor == nil || request.Principal().Kind() != invocation.KindWindow || h.unbacked() {
		return none, false
	}
	incarnation := action.Request.Reference.Incarnation
	if descriptor.Effect != sdkaction.EffectRead || descriptor.Streaming || descriptor.Scope != sdkaction.ScopeInstance || incarnation == nil || *incarnation == "" ||
		!DescriptorRequiresConfirmation(*descriptor) || borrows(descriptor) || loanOf(ctx) != nil || originOf(ctx) != nil || retryAction(ctx) != "" {
		return none, false
	}
	stamp, err := sourceStamp(ctx, action.source)
	if err != nil {
		return none, false
	}
	object, err := json.Marshal(action.Request.Reference)
	if err != nil {
		return none, false
	}
	generation, _ := action.source.Lifetime.Value(providerGenerationKey{}).(string)
	return readYesKey{
		window: mark.window, plugin: plugin, connection: action.Request.Route.Connection, object: string(object),
		stamp: stampKey(stamp), generation: generation, group: cmp.Or(descriptor.Group, descriptor.ID),
	}, true
}

// readStands says that a yes given before covers this run: it is there, the person is at the window, and this is not one of a burst.
func (h *Hub) readStands(ctx context.Context, key readYesKey) bool {
	return h.windowFocused != nil && h.windowFocused(ctx) && h.yeses.stands(key, h.registry.now()) && h.bursts.count(key.window, h.registry.now())
}

// withEarlierReadYes has a read's question look, when its turn in the line comes, for a yes that was given while it waited, and keeps the yes the person gives
// to it before the next one's turn. Only a yes that was not there when the read came counts, and no focus is asked for it: such a yes was given to the host's own
// question for the same thing, which the person was looking at and which had the focus when the read was pressed. A yes that stood already is judged where the
// read is admitted, with the focus.
func (h *Hub) withEarlierReadYes(ctx context.Context, plugin string, key readYesKey, action *preparedAction) context.Context {
	stood := h.yeses.stands(key, h.registry.now())
	return context.WithValue(ctx, earlierYesKey{}, &earlierYes{
		stands: func() bool {
			return !stood && h.yeses.stands(key, h.registry.now()) && h.bursts.count(key.window, h.registry.now())
		},
		keep: func() { h.keepReadYes(ctx, plugin, key, action) }, stood: false,
	})
}

// readYesFacts is what the question of a read says its yes will stand for.
func readYesFacts(object string) []access.Fact {
	value := func(text, note string) []access.FactValue {
		return []access.FactValue{{Text: text, Was: "", Note: note, Help: "", Warn: "", Address: false}}
	}
	return []access.Fact{
		{Label: "Covers", Values: value("all of "+object, "")},
		{Label: "Until", Values: value("10 minutes", "or a page closes, or the computer sleeps")},
	}
}

// keepReadYes records once that the object was opened, with nothing of what is read, and keeps the yes. A yes that cannot be recorded is not kept.
func (h *Hub) keepReadYes(ctx context.Context, plugin string, key readYesKey, action *preparedAction) {
	caller, ok := invocation.FromContext(ctx)
	if !ok || h.recorder == nil {
		return
	}
	request := action.Request
	// It is the host's own record of the opening, and no attempt of an action: a read has none. The input names what is read.
	request.ExpectedDescriptor = nil
	request.Input = nullValue()
	presentation := actionRecordPresentation(&request)
	// The read has not answered yet: the record says what was allowed, not that anything was read.
	presentation.Title = "Allowed reading " + caller.Target().Object
	recording, err := h.recorder.Begin(context.WithoutCancel(ctx), plugin, request, &presentation, "")
	if err != nil {
		return
	}
	markDispatched(recording)
	recordActionSnapshot(recording, ActionSnapshot{
		Sequence: 1, Event: ActionEventDTO{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil, Run: nil}, Terminal: true, ResultUnavailable: false,
	})
	h.yeses.give(key, h.registry.now())
}
