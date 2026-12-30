package resource

import (
	"errors"
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/leftopen"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the sessions hold of the objects that are left open (backend/pkg/leftopen). Each object is looked up by its key: no
// session is scanned. Nothing is read from a plugin and no connection is started.

// LeftOpen answers what the sessions hold of watched objects, and takes the watcher that is told what they commit. The
// watcher is given before plugins load.
func LeftOpen(ctrl Controller) (leftopen.Connections, func(leftopen.Watcher), error) {
	c, ok := ctrl.(*controller)
	if !ok {
		return nil, nil, errors.New("the resource controller does not watch objects")
	}
	return leftOpenConnections{c}, func(watcher leftopen.Watcher) { c.leftOpen = watcher }, nil
}

type leftOpenConnections struct{ c *controller }

func (l leftOpenConnections) Reach(pluginID, connection string) leftopen.Reach {
	c := l.c
	var reach leftopen.Reach
	c.targets.mu.Lock()
	defer c.targets.mu.Unlock()
	reach.Target = c.acceptedLocked(pluginID)[connection]
	_, reach.Moved = c.targets.moves[[2]string{pluginID, connection}]
	return reach
}

func (l leftOpenConnections) Name(pluginID, connection string) string {
	return l.c.connectionNameOf(pluginID, connection)
}

// currentRowsLocked says that what the session holds stands as current.
func (s *sourceSession) currentRowsLocked() bool {
	return s.hasSnapshot && !s.closed && s.ctx.Err() == nil && !s.readCurrentStale &&
		(s.status.State == sourceStateFollowing || s.status.State == sourceStateFinished)
}

// sessionsOf are the sessions of a connection.
func (l leftOpenConnections) sessionsOf(pluginID, connection string) []*sourceSession {
	sc := l.c.sources
	sc.mu.Lock()
	defer sc.mu.Unlock()
	var sessions []*sourceSession
	for _, session := range sc.sessions {
		if session.pluginID == pluginID && session.target.Route.Connection == connection {
			sessions = append(sessions, session)
		}
	}
	return sessions
}

func (l leftOpenConnections) Held(pluginID, connection string, watch leftopen.Watch) ([]leftopen.Sighting, bool) {
	var held []leftopen.Sighting
	all := true
	for _, session := range l.sessionsOf(pluginID, connection) {
		if !session.mu.TryLock() {
			all = false
			continue
		}
		if seen, ok := session.sightLocked(watch, nil); ok && session.currentRowsLocked() {
			held = append(held, seen)
		}
		session.mu.Unlock()
	}
	return held, all
}

func (l leftOpenConnections) Look(pluginID, connection string, watches []leftopen.Watch) []leftopen.Sighting {
	var sightings []leftopen.Sighting
	for _, session := range l.sessionsOf(pluginID, connection) {
		session.mu.Lock()
		if session.currentRowsLocked() {
			for _, watch := range watches {
				if seen, ok := session.sightLocked(watch, nil); ok {
					sightings = append(sightings, seen)
				}
			}
		}
		session.mu.Unlock()
	}
	return sightings
}

// leftOpenKey is the key that the session holds a watched object by, and false for one that it cannot hold.
func (s *sourceSession) leftOpenKey(address resourcev2.ResourceAddress) (string, bool) {
	if address.Type != s.target.Type || address.Provider != s.target.Provider {
		return "", false
	}
	// The connection's authority is named anew at every connect.
	address.Authority = s.target.Authority
	key, err := resourcev2.AddressKey(address)
	return key, err == nil
}

// sightLocked is what the session holds of a watched object, of those in only when that is given. s.mu is held.
func (s *sourceSession) sightLocked(watch leftopen.Watch, only map[string]*sourceMember) (leftopen.Sighting, bool) {
	var none leftopen.Sighting
	key, ok := s.leftOpenKey(watch.Address)
	if !ok || only != nil && only[key] == nil {
		return none, false
	}
	binding, _ := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
	if watch.Representation != "" && binding.Representation.ID != watch.Representation {
		return none, false
	}
	seen := s.sighting(watch)
	seen.Representation = binding.Representation.ID
	seen.Follows = s.mode == resourcev2.SourceModeSnapshotAndUpdates && s.status.State == sourceStateFollowing
	member, held := s.members[key]
	if held && member.header != nil {
		seen.Reference, seen.Coverage = member.header.reference, member.header.coverage
		seen.Body = func() (resourcev2.Value, error) { return decodeSourceBody(member, nil) }
		if member.header.sourceRevision != nil {
			seen.Revision = *member.header.sourceRevision
		}
		return seen, true
	}
	// Only a whole listing that began after the run says that there is no such object.
	if only != nil || !seen.Newer || s.object != nil || s.provenance == nil ||
		s.provenance.coverage.Enumeration != resourcev2.EnumerationExhausted || !scopeHolds(s.target.Scope, watch.Address.Scope) {
		return none, false
	}
	seen.Absent = true
	return seen, true
}

func (s *sourceSession) sighting(watch leftopen.Watch) leftopen.Sighting {
	var seen leftopen.Sighting
	// A follower that misses no change would have told of one, while its server answers. A stall that the host has not
	// noticed yet counts as following: a known limit.
	seen.AsOf = s.confirmedAt()
	if s.mode == resourcev2.SourceModeSnapshotAndUpdates && s.status.State == sourceStateFollowing &&
		exactSourceState(s.status.State, s.status.Continuity) {
		seen.AsOf = s.coordinator.now()
		if s.quiet {
			seen.AsOf = s.answered
		}
	}
	seen.ID, seen.Source = watch.ID, s.generation+"/"+strconv.FormatInt(s.opened.UnixNano(), 36)
	seen.Newer = !watch.Since.IsZero() && s.opened.After(watch.Since) && s.confirmed.Load() >= s.opened.UnixNano()
	return seen
}

func scopeHolds(query resourcev2.QueryScope, address []resourcev2.ScopeEntry) bool {
	for _, constraint := range query {
		if constraint.Match == resourcev2.ScopeAny {
			continue
		}
		at := slices.IndexFunc(address, func(entry resourcev2.ScopeEntry) bool { return entry.Dimension == constraint.Dimension })
		if at < 0 || constraint.Values == nil || !slices.Contains(*constraint.Values, address[at].Value) {
			return false
		}
	}
	return true
}

// tellLeftOpenLocked tells what a commit says of the watched objects: the members of only, or with a nil only all that are
// watched, and the objects that the commit removed. s.mu is held.
func (s *sourceSession) tellLeftOpenLocked(only map[string]*sourceMember, removed []resourcev2.ResourceReference) {
	watcher := s.coordinator.ctrl.leftOpen
	if watcher == nil {
		return
	}
	connection := s.target.Route.Connection
	watches := watcher.Watches(s.pluginID, connection)
	if len(watches) == 0 {
		return
	}
	// Once, and not for each watched object: many are removed in one commit.
	gone := make(map[string]resourcev2.ResourceReference, len(removed))
	for _, reference := range removed {
		if key, err := resourcev2.AddressKey(reference.Address); err == nil {
			gone[key] = reference
		}
	}
	var sightings []leftopen.Sighting
	for _, watch := range watches {
		key, ok := s.leftOpenKey(watch.Address)
		if !ok {
			continue
		}
		if reference, is := gone[key]; is {
			seen := s.sighting(watch)
			seen.Gone, seen.Reference = true, reference
			sightings = append(sightings, seen)
		}
		if seen, held := s.sightLocked(watch, only); held {
			sightings = append(sightings, seen)
		}
	}
	if len(sightings) != 0 {
		watcher.Saw(s.pluginID, connection, sightings)
	}
}

// removedByListing are the watched members that a whole listing does not have any more, or has as another object.
func (s *sourceSession) removedByListing(previous map[string]sourceMember) []resourcev2.ResourceReference {
	watcher := s.coordinator.ctrl.leftOpen
	if watcher == nil {
		return nil
	}
	var removed []resourcev2.ResourceReference
	for _, watch := range watcher.Watches(s.pluginID, s.target.Route.Connection) {
		key, ok := s.leftOpenKey(watch.Address)
		if !ok {
			continue
		}
		before, held := previous[key]
		if !held || before.header == nil {
			continue
		}
		if now, kept := s.members[key]; !kept || now.header != nil && !sameIncarnation(before.header.reference.Incarnation, now.header.reference.Incarnation) {
			removed = append(removed, before.header.reference)
		}
	}
	return removed
}

func (s *sourceSession) lostLeftOpenLocked() {
	if watcher := s.coordinator.ctrl.leftOpen; watcher != nil && s.hasSnapshot {
		watcher.Lost(s.pluginID, s.target.Route.Connection)
	}
}
