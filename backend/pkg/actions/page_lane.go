package actions

import (
	"context"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The two lanes of a plugin page. Both are a window's unary run: the page shares the window's JavaScript realm, so the host cannot tell the page's call from
// the window's own, and neither lane is a security boundary. They narrow what the sanctioned runtime calls ask for, and they hold the host to the rule that each
// call means what its lane says.
//
//   - laneRead is `callAction`, the quiet read: an action that reads, and nothing that changes anything.
//   - laneRun is `runAction`: an action that reads or changes its target, asked and recorded as a row menu's run is.
//
// Both take a resource target (an instance or a type), never a connection or a plugin, and never an id of the host's own namespace (the registry refuses it).
// An action that opens the host's own view is no unary run on either lane, for the same reason.
const (
	laneRead = "read"
	laneRun  = "run"
)

// actionPageRunQuota is the most runs of the run lane that one window has in flight at once, from the call to its outcome, which includes the person's wait in the
// native confirmation. A page that asks for more waits for one to end: it cannot queue questions for the person without end.
const actionPageRunQuota = 4

const (
	pageReadRefusal   = "This call runs only actions that read."
	pageTargetRefusal = "A page runs actions on a resource or a resource type."
	pageHostRefusal   = "A page cannot run an action of the host."
)

type pageLaneKey struct{}

// withPageLane marks a call as made through a page lane. Only the Wails service sets it, from the lane the window named.
func withPageLane(ctx context.Context, lane string) context.Context {
	return context.WithValue(ctx, pageLaneKey{}, lane)
}

func pageLaneOf(ctx context.Context) string {
	lane, _ := ctx.Value(pageLaneKey{}).(string)
	return lane
}

// requirePageLane holds the quiet-read lane to its meaning: it runs an action that reads. It reads the descriptor that the registry resolved and pinned for the
// run, never what the request says of the action, and it is called where every run takes its descriptor, before anything is asked. A call with no page lane,
// and a call of the run lane, are not held to it.
func requirePageLane(ctx context.Context, descriptor *sdkaction.Descriptor) error {
	if pageLaneOf(ctx) == laneRead && descriptor.Effect != sdkaction.EffectRead {
		return resourcev2.NewError(actionForbiddenCode, pageReadRefusal)
	}
	return nil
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
		return nil, tooManyActions()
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
	var request resourcev2.ActionRequest
	if err := decodeRun(ctx, "resource.Action", pluginID, lane, encoded, &request); err != nil {
		return RunResult{}, err
	}
	if err := requirePageRequest(request); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	if lane == laneRun {
		release, err := s.pageRuns.enter(principal)
		if err != nil {
			return RunResult{}, classifyRunError(err, true)
		}
		defer release()
	}
	value, err := s.controller.Action(withPageLane(ctx, lane), pluginID, request)
	if err != nil {
		return RunResult{}, err
	}
	return RunResult{Value: &value, Handle: "", Record: nil, Delete: nil}, nil
}
