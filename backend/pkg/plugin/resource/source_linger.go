package resource

import (
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A session that follows its source stays open for a while when its last reader has gone. A reader that comes back within the linger is given the rows the session still holds
// at once, where a session that had closed would make the plugin watch the source again and send every row again. A lingering session is the host's, not a window's: it has no
// owner, no view, no search store of an owner and no route of the derived store, so it holds its rows for nobody, and what it gives a reader that joins it is given as to any
// reader that joins a session another reads: after the host has been asked about that reader, by its own principal (lockAdmitted, source_readers.go).
//
// Only a session that follows its source and holds a snapshot lingers: one that reads once (update mode none, which QueryOnce uses) closes with its last reader, and so does one that
// has no rows to give a reader that returns (it is still opening, or its access was lost). A session that fails while it lingers is not joined: the reader that finds it opens a
// session of its own, as it would have if the session had closed with its last reader.
//
// A lingering session counts toward the limit on the sessions of its connection (maxSourceSessions), and is the first to go when the limit is reached. It is closed at once, and
// not left to run out, when anything that its readers' access depends on changes: the connection stops, the plugin is replaced or stops, or the binding of the connection changes.
//
// The coordinator's lock guards sourceSession.lingering and lingerSeq. The linger runs on the coordinator's clock (sc.after): a session that lingers holds one goroutine that waits for
// it and for the end of the linger, and a coordinator whose sessions all have readers holds none.

const (
	// sourceSessionLinger is how long a session that follows its source stays open with no reader. The runtime keeps a view that its page released for a time of its own
	// (VIEW_LINGER_MS), which is a view of one window and does not change this.
	sourceSessionLinger = 30 * time.Second
	// maxSourceSessions is how many sessions one connection of one plugin holds open at once, the ones that are read and the ones that linger together.
	maxSourceSessions = 64
)

// sourceLinger is the linger of one session.
type sourceLinger struct {
	// stop is closed when the linger ends before its time: a reader joined the session, or the session was taken out of the coordinator by another path.
	stop chan struct{}
	// seq orders the sessions that linger by when each began. The least is the one that has lingered longest.
	seq uint64
}

// lingerLocked lets the session, which has just lost its last reader, stay under its key for the linger. It reports whether it does. A session that does not follow its source, or
// holds no snapshot, closes with its last reader, and the caller closes it. The caller holds the coordinator's lock.
func (sc *sourceCoordinator) lingerLocked(s *sourceSession) bool {
	if sc.linger <= 0 || s.mode != resourcev2.SourceModeSnapshotAndUpdates || !s.warm.Load() {
		return false
	}
	if s.lingering != nil {
		return true
	}
	sc.lingerSeq++
	linger := &sourceLinger{stop: make(chan struct{}), seq: sc.lingerSeq}
	s.lingering = linger
	go sc.lingerFor(s, linger)
	return true
}

// lingerFor closes the session when its linger runs out, unless the linger ended before: a reader that joined the session closes stop, and so does any path that takes the session
// out of the coordinator. A session that lingers again after it was joined is another linger, and this one has nothing to close.
func (sc *sourceCoordinator) lingerFor(s *sourceSession, linger *sourceLinger) {
	select {
	case <-sc.after(sc.linger):
	case <-linger.stop:
		return
	}
	sc.mu.Lock()
	if s.lingering != linger {
		sc.mu.Unlock()
		return
	}
	sc.removeSessionLocked(s)
	sc.mu.Unlock()
	sc.closeSessions([]*sourceSession{s})
}

// stopLingerLocked ends the linger of the session, if it has one: it has a reader again, or it is going. The caller holds the coordinator's lock.
func (sc *sourceCoordinator) stopLingerLocked(s *sourceSession) {
	if linger := s.lingering; linger != nil {
		s.lingering = nil
		close(linger.stop)
	}
}

// removeSessionLocked takes the session out of the sessions that the coordinator holds, if it is one of them, and ends its linger. The caller holds the
// coordinator's lock, and closes the session once it holds none.
func (sc *sourceCoordinator) removeSessionLocked(s *sourceSession) {
	sc.stopLingerLocked(s)
	s.cancelRunRefreshLocked()
	if sc.sessions[s.key] == s {
		delete(sc.sessions, s.key)
	}
}

// closeLingering closes the sessions of a connection that linger, at once: a connection that stops, a plugin that is replaced and a binding that changes leave no reader to keep
// them for. An empty connection says every connection of the plugin.
func (sc *sourceCoordinator) closeLingering(pluginID, connectionID string) {
	sc.mu.Lock()
	var closing []*sourceSession
	for _, s := range sc.sessions {
		if s.lingering != nil && s.pluginID == pluginID && (connectionID == "" || s.target.Route.Connection == connectionID) {
			closing = append(closing, s)
		}
	}
	for _, s := range closing {
		sc.removeSessionLocked(s)
	}
	sc.mu.Unlock()
	sc.closeSessions(closing)
}

// A lingering session can be reclaimed by makeRoomLocked.
func (sc *sourceCoordinator) tickRoomLocked(pluginID, connection string) bool {
	if len(sc.sessions) < maxSourceSessions {
		return true
	}
	active := 0
	for _, s := range sc.sessions {
		if s.pluginID == pluginID && s.target.Route.Connection == connection && s.lingering == nil {
			active++
			if active >= maxSourceSessions {
				return false
			}
		}
	}
	return true
}

// makeRoomLocked sees that one more session of the connection may open. A connection holds at most maxSourceSessions, the ones that are read and the ones that linger together.
// When it holds that many, the session that has lingered longest is taken out of the coordinator to make room, and the caller closes it once it holds no lock. When none lingers, the
// open is refused with RESOURCE_LIMIT, as every limit is: a session that is read is not closed for a reader that is not yet one. The caller holds the coordinator's lock.
func (sc *sourceCoordinator) makeRoomLocked(pluginID, connection string) ([]*sourceSession, error) {
	held := 0
	var oldest *sourceSession
	for _, s := range sc.sessions {
		if s.pluginID != pluginID || s.target.Route.Connection != connection {
			continue
		}
		held++
		if s.lingering != nil && (oldest == nil || s.lingering.seq < oldest.lingering.seq) {
			oldest = s
		}
	}
	if held < maxSourceSessions {
		return nil, nil
	}
	if oldest == nil {
		return nil, sourceAdmissionError{"connection_sessions", resourcev2.NewError(scopeCodeResourceLimit, "Source session limit reached.")}
	}
	sc.removeSessionLocked(oldest)
	return []*sourceSession{oldest}, nil
}
