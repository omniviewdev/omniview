package resource

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// estateInventoryPageLoad is a page that loads through a connection. The scan of that connection pauses while it does.
type estateInventoryPageLoad struct{ until time.Time }

// pageLoading says that a page of a window loads through a connection, and returns what says that it has. Only a window's own read counts.
func (c *controller) pageLoading(ctx context.Context, pluginID, connection string) func() {
	s := c.estateInventory.Load()
	if caller, ok := invocation.FromContext(ctx); s == nil || !ok || caller.Principal().Kind() != invocation.KindWindow {
		return func() {}
	}
	return s.pageLoading(observedSearchRouteKey{pluginID, connection})
}

func (s *EstateInventory) pageLoading(key observedSearchRouteKey) func() {
	load := &estateInventoryPageLoad{until: time.Now().Add(estateInventoryPageLimit)}
	s.mu.Lock()
	s.pages[key] = append(s.pages[key], load)
	s.mu.Unlock()
	return sync.OnceFunc(func() { s.pageLoaded(key, load) })
}

func (s *EstateInventory) pageLoaded(key observedSearchRouteKey, load *estateInventoryPageLoad) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if loads := slices.DeleteFunc(s.pages[key], func(l *estateInventoryPageLoad) bool { return l == load }); len(loads) != 0 {
		s.pages[key] = loads
	} else {
		delete(s.pages, key)
	}
	if lane := s.lanes[key]; lane != nil {
		lane.held = time.Time{}
	}
	signalEstateInventory(s.wake)
}

// heldLocked is when the scan of a lane may go on: once its first scan may start, and no page loads through its connection. A page that never finishes holds it for the page limit alone.
func (s *EstateInventory) heldLocked(lane *estateInventoryLane) time.Time {
	held := lane.held
	for _, load := range s.pages[lane.key] {
		if load.until.After(held) {
			held = load.until
		}
	}
	return held
}

// beginLaneLocked starts a lane for a connection that just started. What an earlier start of it refused may be allowed now.
func (s *EstateInventory) beginLaneLocked(lane *estateInventoryLane) {
	lane.refused = nil
	lane.held = time.Now().Add(s.options.PageWait)
}
