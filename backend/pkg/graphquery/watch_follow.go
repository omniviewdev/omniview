package graphquery

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// FollowPosition retains the exact caller, request and reach of a completed
// window or projected delta. It is not a wire cursor.
type FollowPosition struct {
	bound binding
	op    string
	start watchPosition
	paged bool
}

// Kept records a cut to a prefix of nodes, edges and runs. An unpaged answer
// can resume by time alone unless the first instant itself exceeds the budget.
// Otherwise both input feed cursors and the prefix within their page matter.
func (p FollowPosition) Kept(counts [3]int, split bool) FollowPosition {
	if p.paged || split {
		for i, n := range counts {
			p.start.skip[i] += n
		}
	}
	return p
}

// FollowAfter seals the original read's reach, not a fresh one: a change of
// reach between the last page and the next read must be reported as a reset.
// A cut page continues at the last instant kept, not the end of the full page.
func (h *Hub) FollowAfter(ctx context.Context, principal invocation.Principal, changes WatchChanges, position FollowPosition, settled Instant) (string, error) {
	if err := h.admits(ctx, principal, position.op); err != nil {
		return "", err
	}
	if micros, err := graphhistory.Instant(settled).Micros(); err != nil || micros == 0 {
		return "", Invalid("A watch follows from an instant that the window was complete up to.")
	}
	if err := changes.validate(); err != nil {
		return "", err
	}
	c := h.watchCall(principal, &changes, changes.targets())
	if c.bound != position.bound {
		return "", historyForbidden()
	}
	c.grants = position.start.grants
	if position.start.skip != [3]int{} {
		return c.sealPosition(&position.start), nil
	}
	return c.cursorAfter(graphhistory.Instant(settled), position.start.reach), nil
}
