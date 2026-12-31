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

// askRefused asks again what a connection refused, if it is due: person says that a person asks for it, with a Refresh
// whose own read is made.
func (l *connectionLife) askRefused(pluginID, connectionID string, person bool) {
	if !l.refusedDue(pluginID, connectionID, person) {
		return
	}
	if person {
		// The page's own read takes the first turn, so that what is asked again comes after it.
		l.sources().retryTurn(askedTurns(pluginID, connectionID))
	}
	checked := l.refusedChecks().askRefused(pluginID, connectionID)
	recorded := l.refusedHistory().askRefused(pluginID, connectionID)
	if !checked && !recorded {
		// Nothing was refused: what is refused next is asked again as the first was.
		l.restartRefusedWaits(pluginID, connectionID)
	}
}

// askedTurns is the queue in which what a connection refused is opened again, one at a time (sourceRetrySpacing). It is
// not the queue of the sources that failed: many refused types make a long one, and a page's source waits behind none.
func askedTurns(pluginID, connectionID string) healthKey {
	return healthKey{"\x00asked\x00" + pluginID, connectionID}
}

// refusedDue says whether what a connection refused is to be asked now, and notes that it is.
func (l *connectionLife) refusedDue(pluginID, connectionID string, person bool) bool {
	now := l.connectionBook.health.clock()
	l.generations.pluginsMu.Lock()
	defer l.generations.pluginsMu.Unlock()
	state := l.generations.plugins[pluginID]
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
func (l *connectionLife) restartRefusedWaits(pluginID, connectionID string) {
	l.generations.pluginsMu.Lock()
	defer l.generations.pluginsMu.Unlock()
	state := l.generations.plugins[pluginID]
	if state == nil {
		return
	}
	if held, known := state.refused[connectionID]; known {
		held.wait = refusedAskFirst
		state.refused[connectionID] = held
	}
}

// forgetRefusedAsking begins the waits of a connection anew: it has a new client.
func (l *connectionLife) forgetRefusedAsking(pluginID, connectionID string) {
	l.generations.pluginsMu.Lock()
	defer l.generations.pluginsMu.Unlock()
	if state := l.generations.plugins[pluginID]; state != nil {
		delete(state.refused, connectionID)
	}
}
