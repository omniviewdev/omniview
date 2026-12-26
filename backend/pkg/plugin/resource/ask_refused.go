package resource

import "time"

// What a connection refused to have read (a type that checks or the recording read, a signal source of the checks) is not
// asked again by the read that was refused: rights that are granted meanwhile would be noticed only by a disconnect and a
// connect. It is asked again from here, and only from here: at once when a person refreshes a page of the connection, and
// of itself only while the connection is used (a window reads it, or a start joins its client, as every call of an agent's
// does): refusedAskFirst after it was last asked, and then twice as long each time, to refusedAskLongest.

const (
	refusedAskFirst   = 5 * time.Minute
	refusedAskLongest = 30 * time.Minute
	// refusedAskGrowth is how much longer each wait is than the one before it.
	refusedAskGrowth = 2
	// refusedAskFloor is the least time between two askings that a person makes: one Refresh of a page reads several views.
	refusedAskFloor = 5 * time.Second
)

// refusedAsking is when what a connection refused was last asked, and how long it is until it is asked again of itself.
type refusedAsking struct {
	asked, refreshed time.Time
	wait             time.Duration
}

// askRefused asks again what a connection refused, if it is due: person says that a person asks for it.
func (c *controller) askRefused(pluginID, connectionID string, person bool) {
	if !c.refusedDue(pluginID, connectionID, person) {
		return
	}
	checked := c.checkHost.Load().askRefused(pluginID, connectionID)
	recorded := c.graphIngest.Load().askRefused(pluginID, connectionID)
	if !checked && !recorded {
		// Nothing was refused: what is refused next is asked again as the first was.
		c.restartRefusedWaits(pluginID, connectionID)
	}
}

// askedTurns is the queue in which what a connection refused is opened again, one at a time (sourceRetrySpacing). It is
// not the queue of the sources that failed: many refused types make a long one, and a page's source waits behind none.
func askedTurns(pluginID, connectionID string) healthKey {
	return healthKey{"\x00asked\x00" + pluginID, connectionID}
}

// askRefusedAfterRefresh is askRefused for a person's Refresh, once the page's own read is made: it takes the first turn,
// so that what is asked again comes after that read.
func (c *controller) askRefusedAfterRefresh(pluginID, connectionID string) {
	c.sources.retryTurn(askedTurns(pluginID, connectionID))
	c.askRefused(pluginID, connectionID, true)
}

// refusedDue says whether what a connection refused is to be asked now, and notes that it is.
func (c *controller) refusedDue(pluginID, connectionID string, person bool) bool {
	now := c.health.clock()
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	state := c.plugins[pluginID]
	if state == nil {
		return false
	}
	held, known := state.refused[connectionID]
	due := false
	switch {
	case person:
		if due = now.Sub(held.refreshed) >= refusedAskFloor; due {
			held = refusedAsking{asked: now, refreshed: now, wait: refusedAskFirst}
		}
	case !known:
		// The first use of the connection: the wait for it begins.
		held = refusedAsking{asked: now, refreshed: time.Time{}, wait: refusedAskFirst}
	case now.Sub(held.asked) >= held.wait:
		due = true
		held.asked, held.wait = now, min(refusedAskGrowth*held.wait, refusedAskLongest)
	}
	if state.refused == nil {
		state.refused = make(map[string]refusedAsking)
	}
	state.refused[connectionID] = held
	return due
}

// restartRefusedWaits makes the next wait of a connection the first one again.
func (c *controller) restartRefusedWaits(pluginID, connectionID string) {
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	state := c.plugins[pluginID]
	if state == nil {
		return
	}
	if held, known := state.refused[connectionID]; known {
		held.wait = refusedAskFirst
		state.refused[connectionID] = held
	}
}

// forgetRefusedAsking begins the waits of a connection anew: it has a new client.
func (c *controller) forgetRefusedAsking(pluginID, connectionID string) {
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	if state := c.plugins[pluginID]; state != nil {
		delete(state.refused, connectionID)
	}
}
