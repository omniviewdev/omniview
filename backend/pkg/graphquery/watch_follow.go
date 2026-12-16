package graphquery

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// FollowAfter is the cursor of a watch of changes that begins after an instant: the cursor a caller that read a window of the same changes to its last page gives to [Hub.Watch], so that
// the watch goes on where the window ended, with no change missed between the two and none told twice. The instant is the Settled of that last page, which the window's own cursor never
// gives, since a window that has no more pages has no cursor. It holds nothing and reads nothing of the history but, for changes around a root that names an incarnation, the newest version of
// the root: it computes what the caller may read of what the changes name, as [Hub.Watch] does, and seals the position for that reach, so that a reach that is another by the time the watch is
// read is told as a reset. The cursor is the hub's own, sealed for the caller and for these changes, like every other: no other caller, and no watch of other changes, continues it. The call
// is made as part of the read of the window, so it is admitted for [OperationChanges].
func (h *Hub) FollowAfter(ctx context.Context, principal invocation.Principal, changes WatchChanges, settled Instant) (string, error) {
	if err := h.admits(ctx, principal, OperationChanges); err != nil {
		return "", err
	}
	if micros, err := graphhistory.Instant(settled).Micros(); err != nil || micros == 0 {
		return "", Invalid("A watch follows from an instant that the window was complete up to.")
	}
	if err := changes.validate(); err != nil {
		return "", err
	}
	n := newWatchFor{
		principal: principal, request: &WatchRequest{Changes: &changes, State: nil, Notify: false, Load: "", Replaces: "", Cursor: ""}, state: nil, detail: DetailTrimmed,
		reach: access.Reach{}, admission: nil,
		base: 0, gen: 0, agentGen: 0, start: "", cleared: "", resumed: false, swap: false,
	}
	c, err := h.beginWatch(ctx, principal, &changes, &n)
	if err != nil {
		return "", err
	}
	return c.cursorAfter(graphhistory.Instant(settled), n.base), nil
}
