package actions

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// RunOperation is the operation under which the hub admits the run of an action: the name that anything which asks whether a caller may run an action admits the caller for.
const RunOperation = "resource.Action"

// RunTarget is the invocation target that the hub admits a run of the request for: the connection, the resource or the type that the action is about, and the action's id, in the words the
// policy is written in. A reader of what a read action answers is admitted for it before it is told the answer, and again each time the answer is told, so that it is told nothing of a run it
// could not make itself.
//
// A request whose target is not valid has none, so that nothing is admitted for it: every lane that admits a run, a preview or a read of an action asks for the target before it admits.
// Discovery, which lists the actions of a connection or a type, names no action target and builds its own.
func RunTarget(pluginID string, request resourcev2.ActionRequest) (invocation.Target, error) {
	target := TargetOfRequest(pluginID, request)
	if err := target.Validate(); err != nil {
		return invocation.Target{}, err
	}
	return target.Invocation(request.Action), nil
}

// CheckRead checks a reader's admitted, pinned unary request without dispatching it. Even a
// prepared provider gets the native pre-dispatch check: no provider call will check the
// reader's evidence when a cached answer serves the request.
func (h *Hub) CheckRead(ctx context.Context, plugin string, request resourcev2.ActionRequest) error {
	streaming := false
	action, release, err := h.resolve(ctx, plugin, request, &streaming)
	if err != nil {
		return err
	}
	defer release()
	return h.validateActionDispatch(action.Context, plugin, action, false)
}
