package actions

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The call of a press on chosen objects answers once, at its end. How far its writes are is told beside it.

// planProgressEvent is what the window that pressed is told under.
const planProgressEvent = "action/plan-progress"

// PlanProgress is the write of a press that begins: Writing of Of, counted from 1. Both are zero where the person is asked
// again, about what is left. Token is the press's own name, which only its window knows.
type PlanProgress struct {
	Token   string `json:"token"`
	Writing int    `json:"writing"`
	Of      int    `json:"of"`
}

type planProgressKey struct{}

// withPlanProgress has the run of ctx tell the window of the press how far its writes are.
func (s *Service) withPlanProgress(ctx context.Context, caller invocation.Principal, token string) context.Context {
	window, _ := ctx.Value(application.WindowKey).(application.Window) // Already authenticated by admit.
	return context.WithValue(ctx, planProgressKey{}, func(writing, of int) {
		if !s.windows.CallerCurrent(ctx, caller) {
			return
		}
		said := PlanProgress{Token: token, Writing: writing, Of: of}
		// A page of a browser is told by broadcast: the token matches the one that pressed.
		if invocation.IsBrowserPage(window) {
			window.EmitEvent(planProgressEvent, said)
		} else {
			window.DispatchWailsEvent(&application.CustomEvent{Name: planProgressEvent, Data: said, Sender: ""})
		}
	})
}

// planProgress tells what [Service.withPlanProgress] has the press of ctx told; a press nobody follows is told nothing.
func planProgress(ctx context.Context, writing, of int) {
	if tell, ok := ctx.Value(planProgressKey{}).(func(int, int)); ok {
		tell(writing, of)
	}
}
