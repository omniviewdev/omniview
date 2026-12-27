package actions

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// pageStreamQuota is the most streaming runs that the pages of one plugin have going on in one window. A page's run gives its place in actionPageRunQuota back when
// it is ready, and may go on for hours: without this bound a page could take every stream of its window (actionRealmQuota) from the person and from other plugins.
const pageStreamQuota = 8

const pageStreamsFullText = "This plugin has 8 runs going on in this window. Wait until one ends."

// pageStreamOwner is whose runs are counted together: the pages of one plugin in one window.
type pageStreamOwner struct {
	principal invocation.Principal
	plugin    string
}

// pageStream is one streaming run of a page. All but opened and key is held by the lock of pageStreams; id, refusal and sent are settled when opened is closed.
type pageStream struct {
	owner  pageStreamOwner
	key    pageDeclineKey
	opened chan struct{} // Closed when the run was started, or was not.
	id     string        // The record, empty until it was started and when it was not.
	// refusal is why the run was not started, for the calls that waited for it, and sent says whether the plugin was sent the action. It is nil when the caller
	// had left: that is no answer to the others.
	refusal error
	sent    bool
	ended   bool
	// unheard says that the caller had gone when the run was started, so nobody was told of it. Such a run is kept until a call hears of it, or until a while after its end.
	unheard bool
	until   time.Time
}

// pageStreams are the streaming runs of pages that are being started, go on, or ended unheard. The same intent (window, plugin, action, target and input) is one run
// while it is held: a page that asks again because it did not hear the answer never starts it twice. The zero value is ready.
type pageStreams struct {
	mu   sync.Mutex
	held map[pageStreamOwner][]*pageStream
}

// enter takes a place for one run, or answers the run of the same intent (false). It refuses a run past the bound.
func (p *pageStreams) enter(owner pageStreamOwner, key pageDeclineKey, now time.Time) (*pageStream, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	held := slices.DeleteFunc(p.held[owner], func(run *pageStream) bool { return run.ended && run.id != "" && !now.Before(run.until) })
	for _, run := range held {
		if run.key == key {
			return run, false, nil
		}
	}
	if len(held) >= pageStreamQuota {
		return nil, false, apperror.New(apperror.TypeResourceLimit, http.StatusTooManyRequests, "Resource limit", pageStreamsFullText)
	}
	run := &pageStream{owner: owner, key: key, opened: make(chan struct{}), id: "", refusal: nil, sent: false, ended: false, unheard: false, until: time.Time{}}
	if p.held == nil {
		p.held = make(map[pageStreamOwner][]*pageStream)
	}
	p.held[owner] = append(held, run)
	return run, true, nil
}

// failed gives the place of a run back that was not started, and settles why.
func (p *pageStreams) failed(run *pageStream, refusal error, sent bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	run.refusal, run.sent = refusal, sent
	p.removeLocked(run)
	close(run.opened)
}

// started settles the record of a run. It may have ended already.
func (p *pageStreams) started(run *pageStream, id string, heard bool, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	run.id, run.unheard, run.until = id, !heard, now.Add(pageDeclineMemory)
	if run.ended && heard {
		p.removeLocked(run)
	}
	close(run.opened)
}

func (p *pageStreams) end(run *pageStream, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	run.ended, run.until = true, now.Add(pageDeclineMemory)
	if run.id != "" && !run.unheard {
		p.removeLocked(run)
	}
}

// heard says that a call was answered with the run.
func (p *pageStreams) heard(run *pageStream) {
	p.mu.Lock()
	defer p.mu.Unlock()
	run.unheard = false
	if run.ended {
		p.removeLocked(run)
	}
}

func (p *pageStreams) removeLocked(run *pageStream) {
	held := slices.DeleteFunc(p.held[run.owner], func(other *pageStream) bool { return other == run })
	if len(held) == 0 {
		delete(p.held, run.owner)
		return
	}
	p.held[run.owner] = held
}

// startPageStream starts the streaming action of a page's run as the tracked lane does, and answers when the plugin is ready: the id of the record, which ends by
// the plugin's word whether or not the page is still there. It says whether the action was sent. A run of the same intent that is held already is the answer.
// A stream that only reads has no record, so no page could learn how it ended.
func (h *Hub) startPageStream(ctx context.Context, pluginID string, action preparedAction, target invocation.Target) (string, bool, error) {
	if !action.writes() {
		return "", false, resourcev2.NewError("UNSUPPORTED", "A page runs a streaming action only when it changes something.")
	}
	key, named := pageDeclineKeyOf(ctx, pluginID, action.Request)
	if named {
		key, named = pageEditKeyOf(key, ApplyRequest{Route: action.Request.Route, Reference: action.Request.Reference, Input: action.Request.Input})
	}
	if !named {
		return "", false, resourcev2.NewError("INVALID_REQUEST", "The action request cannot be named.")
	}
	run, err := h.enterPageStream(ctx, pageStreamOwner{principal: key.principal, plugin: pluginID}, key)
	if err != nil {
		return "", false, err
	}
	if run.refusal != nil {
		return "", run.sent, run.refusal
	}
	if run.id != "" {
		return run.id, true, nil
	}
	launch, err := h.startTrackedStream(pluginID, action, nil, "", func(snapshot ActionSnapshot) {
		if snapshot.Terminal {
			h.pageStreams.end(run, h.registry.now())
		}
	}, streamTracked, target)
	if err != nil {
		recording, ok := launch.recording.(*nativeRecording)
		sent := ok && recording.dispatched.Load()
		refusal := err
		if ctx.Err() != nil {
			refusal = nil
		}
		h.pageStreams.failed(run, refusal, sent)
		return "", sent, err
	}
	id := launch.recording.ID()
	h.pageStreams.started(run, id, ctx.Err() == nil, h.registry.now())
	return id, true, nil
}

// enterPageStream answers a run to start, which has neither an id nor a refusal, or one of the same intent once it was started or refused.
func (h *Hub) enterPageStream(ctx context.Context, owner pageStreamOwner, key pageDeclineKey) (*pageStream, error) {
	for {
		run, first, err := h.pageStreams.enter(owner, key, h.registry.now())
		if err != nil || first {
			return run, err
		}
		select {
		case <-run.opened:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if run.id == "" && run.refusal == nil {
			continue // Its caller left before it was started, so this call may start its own.
		}
		if ctx.Err() == nil {
			h.pageStreams.heard(run)
		}
		return run, nil
	}
}
