package resource

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

// A type that has no source of updates is polled: the host lists it, and follows nothing. Most of what a connection reads from a cloud account is of this kind, and a plugin opts a type in to being recorded
// from its lists with [resourcev2.HistoryPolicy.RecordListings], or declares keys on it and has its keys kept for the host's live index.
//
// A polled source lists its type when its connection connects, and once more whenever it is asked to ([ingestSource.listAgain]). Nothing asks on a timer, and a list that failed is not tried again by
// the host: it is listed again when a person's refresh, or a read that finds the index older than its bound, asks. The standing session that a source of updates holds is not held: each list opens a session
// that lists the type once, and lets it go, so that what a polled type costs the host between two lists is nothing but what it wrote.
//
// What a list writes is what a listing of a type that is followed writes: a snapshot of each unit, begun, told in parts and ended, which is complete only when the plugin said its enumeration was exhaustive. A
// list that is cut, or fails after it began, is not complete: it closes no resource that it did not name, and a resource that is absent from a list that failed is never recorded as deleted. Every list ends,
// complete or not, with the units reset as stopped, so that the time between two lists is a gap in which the history claims nothing (see [graphhistory.Version.FromGap]): the resources stay as the last
// state that was seen, and a change that is first seen by a later list is dated to the gap and not to the list.
//
// A polled source is observed from its first list that was whole until a list outdates it, which is not when a list fails: what the history holds of the type is what the last whole list saw, and a read
// of it says when. A source that is followed for its keys alone writes the same frames to the feed of keys, which is told when each list was made.

// poll follows the polled type of the source, until the source ends. It is listing from the moment the source is made, which is the list of the connecting, and from each request it takes
// to the end of the list that answers it.
func (s *ingestSource) poll() {
	defer s.listing.Store(false)
	for {
		err := s.listOnce()
		if s.ctx.Err() != nil {
			s.finish(s.ctx.Err())
			return
		}
		s.listingEnded()
		if !s.listEnded(err) {
			return
		}
		// A history request may already have queued the next poll. Only clear the reservation when no request owns it.
		s.mu.Lock()
		s.listing.Store(len(s.relist) != 0)
		s.mu.Unlock()
		select {
		case <-s.ctx.Done():
			s.finish(s.ctx.Err())
			return
		case <-s.relist:
		}
	}
}

// listAgain asks a polled source to list its type once more. It never waits. A request that comes while a list is under way is one more list after it, and requests that come while one is kept are one.
func (s *ingestSource) listAgain() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listing.Store(true)
	select {
	case s.relist <- struct{}{}:
	default:
	}
}

// busy says that a list of the type is under way, or asked for and not begun: a request to list it again joins that list, and makes none of its own.
func (s *ingestSource) busy() bool { return s.listing.Load() }

// listOnce takes one list of the type: it opens a session that lists it, waits for the list to end, writes it, and lets the session go.
func (s *ingestSource) listOnce() error {
	s.conn.ingest.awaitListing(s, true)
	// A list that failed is taken anew when it is asked for, and nothing is kept until then.
	defer s.conn.ingest.stopAwaiting(s)
	interest, err := s.acquire()
	if err != nil {
		return err
	}
	defer s.conn.ingest.ctrl.sources.releaseInterest(interest)
	return s.listFrom(interest)
}

// listFrom writes the list of the session when it has ended, and returns the error that ended it, or none when the list was written.
func (s *ingestSource) listFrom(interest *sourceInterest) error {
	changed := interest.changes()
	ctx := invocation.HostContext(s.ctx)
	for {
		s.prepareKeys(ctx)
		var done bool
		err := interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
			var passErr error
			done, passErr = s.pollPass(ctx, snapshot)
			return passErr
		})
		s.reportLeftOut()
		var turn <-chan struct{}
		if errors.Is(err, errIngestAwaitsTurn) {
			turn, err = s.turn, nil
		}
		if err != nil || done {
			return err
		}
		select {
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-turn:
		case _, open := <-changed:
			if !open {
				return ingestReadEnd(interest)
			}
		}
	}
}

// pollPass writes the list that the session holds, and says that it did. A session that is still listing is waited for.
func (s *ingestSource) pollPass(ctx context.Context, snapshot *sourceReadSnapshot) (bool, error) {
	if err := snapshot.err(); err != nil {
		return false, err
	}
	if snapshot.state == sourceStateOpening || snapshot.state == sourceStateSnapshotting {
		return false, nil
	}
	if !snapshot.freshness().synchronized {
		return false, errSourceReadResetRequired
	}
	if err := s.list(ctx, snapshot, snapshot.coverage().state == readCoverageComplete); err != nil {
		return false, err
	}
	return true, nil
}

// listEnded settles a list: what it wrote is reset as stopped, so that the time until the next list is a gap, and the source waits to be asked again. It reports false when the source ends, which is when the
// history is gone, the plugin refuses the host the type, or the catalog is not the one the source was planned from, and the decision of the connection starts it again.
func (s *ingestSource) listEnded(err error) bool {
	s.recordPoll(err)
	if err == nil {
		s.resetUnits(graphhistory.ResetStopped)
		// What the source remembers of the members is for telling a change from a repeat, which a source that lists whole each time has no use for.
		clear(s.members)
		s.refused.Store(false)
		s.askedMeanwhile.Store(false)
		s.failures = 0
		s.setRetrying(false)
		return true
	}
	s.suspendKeys()
	reason, action := s.classify(err)
	if action != ingestRetry {
		s.finish(err)
		return false
	}
	// A list that failed is not a state of the type: what the history holds of it stays as the last whole list saw it, and the units that the list had begun end, not complete.
	s.refused.Store(reason == graphhistory.ResetAccessLost)
	s.resetUnits(reason)
	s.conn.ingest.log.Warnw(s.ctx, "graph history could not list a type", "pluginID", s.conn.key.pluginID, "connection_id", s.conn.key.connection, "type", s.typ.typ,
		"errorClass", telemetryutil.ErrorClass(err))
	if errors.Is(err, errIngestCatalogChanged) {
		s.conn.wake()
	}
	s.setRetrying(true)
	return true
}
