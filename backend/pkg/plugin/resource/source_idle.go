package resource

import (
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A session that follows its source is a replica of a list. It stays open when its last reader has gone, for as long as the host has the memory for it: a reader that comes back is
// given the rows it still holds at once, where a session that had closed would make the plugin watch the source again and send every row again. An idle session is the host's, not a
// window's: it has no owner, no view, no search store of an owner and no route of the derived store, so it holds its rows for nobody, and what it gives a reader that joins it is given
// as to any reader that joins a session another reads: after the host has been asked about that reader, by its own principal (lockAdmitted, source_readers.go).
//
// Only a session that follows its source and holds a snapshot stays: one that reads once (update mode none, which QueryOnce uses) closes with its last reader, and so does one that
// has no rows to give a reader that returns (it is still opening, it failed, or its access was lost), and one that no reader can ask for again (unreachableLocked). So does one that fails while
// it is idle.
//
// What is bounded is the memory that the idle sessions of the host hold together (maxIdleBytes), and not how many sessions there are: when they hold more, the one that has been idle
// longest closes first. A session that has a reader is never closed for another, whoever reads it, so work in the background neither uses up the place of a page nor loses its own. An
// idle session closes at once when anything that its readers' access depends on changes: the connection stops, the plugin is replaced or stops, or the binding of the connection changes.
//
// A session of one object (readsOneLocked) closes also when it has been idle for idleObjectLifetime. It holds one row, so memory never bounds it, but it has watches of its own at the
// source, and a person passes many objects and returns to few. A list has no such limit: it is what a person returns to, and what costs most to read again.
//
// sourceSession.idle, sourceSession.idleStop and idleSeq change under the coordinator's lock.

const (
	// maxIdleBytes is what the idle sessions of the host hold together at most.
	maxIdleBytes = 256 << 20
	// idleStreamBytes is what an idle session is charged beside its rows: the stream that keeps them current costs the host and the plugin memory however few rows there are.
	idleStreamBytes = 1 << 20
	// idleObjectLifetime is how long a session of one object stays with no reader.
	idleObjectLifetime = 2 * time.Minute
)

// idleBytes is what the session counts for while it is idle.
func (s *sourceSession) idleBytes() int {
	return idleStreamBytes + s.memberLedger.held()
}

// keepIdleLocked lets the session, which has just lost its last reader, stay under its key. It reports whether it does: a session that does not follow its source, or holds no
// snapshot, closes with its last reader, and the caller closes it. The caller holds the coordinator's lock, and trims what is idle after.
func (sc *sourceCoordinator) keepIdleLocked(s *sourceSession) bool {
	if s.mode != resourcev2.SourceModeSnapshotAndUpdates || !s.warm.Load() || s.failed.Load() || sc.unreachableLocked(s) {
		return false
	}
	if s.idle.Load() == 0 {
		sc.idleSeq++
		s.idle.Store(sc.idleSeq)
		if seq := sc.idleSeq; s.readsOneLocked() {
			s.idleStop = sc.runAfterFunc(idleObjectLifetime, func() { sc.expireIdle(s, seq) })
		}
	}
	return true
}

// readsOneLocked says that the session reads one object: its binding names it, or its scope names it by its ID. The caller holds the coordinator's lock.
func (s *sourceSession) readsOneLocked() bool {
	if s.object != nil {
		return true
	}
	binding, _ := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
	_, one := resourcev2.PointReadAddress(s.target, binding.Descriptor)
	return one
}

// expireIdle closes a session of one object at the end of its lifetime, unless it had a reader since the wait numbered seq began.
func (sc *sourceCoordinator) expireIdle(s *sourceSession, seq uint64) {
	sc.mu.Lock()
	expired := s.idle.Load() == seq
	if expired {
		sc.removeSessionLocked(s)
	}
	sc.mu.Unlock()
	if expired {
		sc.closeSessions([]*sourceSession{s})
	}
}

// endIdleLocked says that the session is idle no more: it has a reader, or the coordinator lets it go. The caller holds the coordinator's lock.
func (s *sourceSession) endIdleLocked() {
	s.idle.Store(0)
	if s.idleStop != nil {
		s.idleStop()
		s.idleStop = nil
	}
}

// unreachableLocked says that no reader can ask for the session again: another took its key, or its key names a caller that is gone or that goes with its last call (an agent's session, a
// grant), under whose authority the source would be read on. The caller holds the coordinator's lock.
func (sc *sourceCoordinator) unreachableLocked(s *sourceSession) bool {
	if class := s.audience.Class(); class != access.ClassPerson && class != access.ClassPlugin {
		return true
	}
	return s.superseded
}

// trimIdleLocked takes idle sessions out of the coordinator until the rest hold no more than the host allows them, the one that has been idle longest first. The caller holds the
// coordinator's lock, and closes what it answers once it holds none.
func (sc *sourceCoordinator) trimIdleLocked() []*sourceSession {
	held := 0
	for _, s := range sc.sessions {
		if s.idle.Load() != 0 {
			held += s.idleBytes()
		}
	}
	var closing []*sourceSession
	for held > sc.maxIdle {
		var oldest *sourceSession
		for _, s := range sc.sessions {
			if s.idle.Load() != 0 && (oldest == nil || s.idle.Load() < oldest.idle.Load()) {
				oldest = s
			}
		}
		if oldest == nil {
			break
		}
		held -= oldest.idleBytes()
		sc.removeSessionLocked(oldest)
		closing = append(closing, oldest)
	}
	return closing
}

// settleIdle closes what the host no longer keeps after an idle session took more rows or failed: it follows its source, so it can outgrow the memory with nobody leaving, and one that
// failed has nothing to give a reader that returns. It runs in a goroutine of its own, because a session learns of both under its own lock, which the coordinator's lock may be waiting for.
func (sc *sourceCoordinator) settleIdle(s *sourceSession, failed bool) {
	sc.mu.Lock()
	var closing []*sourceSession
	if failed && s.idle.Load() != 0 {
		sc.removeSessionLocked(s)
		closing = append(closing, s)
	}
	closing = append(closing, sc.trimIdleLocked()...)
	sc.mu.Unlock()
	sc.closeSessions(closing)
}

// removeSessionLocked takes the session out of the sessions that the coordinator holds, if it is one of them. The caller holds the coordinator's lock, and closes the session once it
// holds none.
func (sc *sourceCoordinator) removeSessionLocked(s *sourceSession) {
	s.endIdleLocked()
	s.cancelRunRefreshLocked()
	if sc.sessions[s.key] == s {
		delete(sc.sessions, s.key)
		s.removed.Store(true)
	}
}

// closeIdle closes the idle sessions of a connection at once: a connection that stops, a plugin that is replaced and a binding that changes leave no reader to keep them for. An empty
// connection says every connection of the plugin.
func (sc *sourceCoordinator) closeIdle(pluginID, connectionID string) {
	sc.mu.Lock()
	var closing []*sourceSession
	for _, s := range sc.sessions {
		if s.idle.Load() != 0 && s.pluginID == pluginID && (connectionID == "" || s.target.Route.Connection == connectionID) {
			closing = append(closing, s)
		}
	}
	for _, s := range closing {
		sc.removeSessionLocked(s)
	}
	sc.mu.Unlock()
	sc.closeSessions(closing)
}
