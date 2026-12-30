package resource

import (
	"context"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Lists are shared by every owner of one audience: the windows of the person, the callers of one plugin, the calls of one agent session.
// A reader of another audience never joins them.
//
// What a session keeps of the callers that read it is kept per owner: its views, its search actor, the owners the derived store routes visuals to. What it keeps of
// the upstream is kept once. The session runs under a principal of its own, never under a reader's, which a window's close would end with the window.
//
// LOCKS. The order is the order of this list, and nothing takes a lock named before one it holds. None is held across a call of a provider, a Wails emit or a
// callback of a timer that emits.
//
//	session.mu         one session: its members, its views, its status, its search actors
//	coordinator.mu     the sessions, the interests, the views and the retired owners; the owner set of every session changes only under it
//	pluginsMu, view.mu, the search store's mu, the derived engine's mu, the demand's mu   after both, in any order none of them holds across another's callback
//	health.mu          the checks of the connections: the last, it is held across no call but the one that arms a timer
//
// health.pub, which orders what the checks find, is before all of them.
//
// A reader of the owner set needs none of them: a set is never changed once a session has published it, so it is read with a load. The host's authorizer is never
// asked while the session's lock or the coordinator's is held (see frameAdmission): what it says of an owner is asked of the owner's own principal, under no lock, and
// used under the session's lock only if the owner set is still the one it was asked about.

// sourceOwner is what a session keeps of one owner that reads it.
type sourceOwner struct {
	// interests is how many interests the owner holds in the session: the views it reads, and the interests that read for it (a graph demand, a query, an ingest).
	interests int
	// visualReaders counts the interests that ask for linked sources. A one-off deletion review can share a list without starting or prolonging any of its watches.
	visualReaders int
	// views is how many of them are views. A view is given what the session reads, so the owner of one is asked again, whenever the session reads a new snapshot, whether
	// its own principal may still be given it.
	views int
	// demands is how many of them are kept open for the rows a session links to (a demand): an owner of one is asked again as an owner of a view is, since the rows
	// of the source it keeps open reach the derived store.
	demands int
	// window says that the owner is a window: the owners that the search store keeps a store of its own for.
	window bool
	// ctx is the context of the owner's first interest. It carries the principal of the owner, which is what the host is asked about, whenever the session needs to know
	// whether the owner may read what it reads: never the principal of the session, and never the principal of the owner that caused the read.
	ctx context.Context
}

// sourceOwners is the set of owners that read a session, with what the session holds of each. A value is not changed once it is published: a change makes the next
// value, and the session publishes it.
type sourceOwners map[string]sourceOwner

// ownerSet is the set of owners that read the session now. It is not changed: a reader keeps it as long as it needs it.
func (s *sourceSession) ownerSet() sourceOwners {
	if owners := s.owners.Load(); owners != nil {
		return *owners
	}
	return nil
}

// hasOwner says that the owner reads the session: it holds an interest in it. It is the test that an owner may read what a session holds for the owners that read it.
func (s *sourceSession) hasOwner(owner string) bool {
	_, reads := s.ownerSet()[owner]
	return reads
}

// addOwnerLocked counts the interest among those of its owner in the session, and the owner among the session's with its first. The caller holds the coordinator's lock.
func (s *sourceSession) addOwnerLocked(interest *sourceInterest) {
	current := s.ownerSet()
	next := make(sourceOwners, len(current)+1)
	maps.Copy(next, current)
	held, joined := current[interest.owner]
	if !joined {
		held = sourceOwner{interests: 0, visualReaders: 0, views: 0, demands: 0, window: interest.window, ctx: interest.ctx}
	}
	held.interests++
	visual := interest.wantsVisualDemand()
	if visual {
		held.visualReaders++
	}
	if interest.demand {
		held.demands++
	}
	next[interest.owner] = held
	s.owners.Store(&next)
	if visual && held.visualReaders == 1 {
		s.coordinator.ctrl.visualDemand.readersChanged(s)
	}
}

// addViewLocked counts the interest as a view of its owner. The coordinator's lock is held by the publication of the view, which is the one caller.
func (s *sourceSession) addViewLocked(interest *sourceInterest) {
	current := s.ownerSet()
	held, reads := current[interest.owner]
	if !reads || interest.holdsView {
		return
	}
	interest.holdsView = true
	next := maps.Clone(current)
	held.views++
	next[interest.owner] = held
	s.owners.Store(&next)
}

// dropOwnerLocked counts the interest out of those of its owner in the session, and the owner out of the set with its last. The caller holds the coordinator's lock.
func (s *sourceSession) dropOwnerLocked(interest *sourceInterest) {
	current := s.ownerSet()
	held, reads := current[interest.owner]
	if !reads {
		return
	}
	next := maps.Clone(current)
	visual := interest.wantsVisualDemand()
	if visual {
		held.visualReaders--
	}
	if held.interests <= 1 {
		delete(next, interest.owner)
	} else {
		held.interests--
		if interest.holdsView {
			held.views--
		}
		if interest.demand {
			held.demands--
		}
		next[interest.owner] = held
	}
	s.owners.Store(&next)
	if visual && held.visualReaders == 0 {
		s.coordinator.ctrl.visualDemand.readersChanged(s)
	}
}

// forgetOwnerLocked ends what the session keeps for an owner that left it: its views, its search actor and its route in the derived store. The caller holds the
// session's lock. The owner's views are taken out with the owner, who is gone, and returned for the caller to close once it holds no lock; a view of another owner is
// not touched.
func (s *sourceSession) forgetOwnerLocked(owner string) []*sourceView {
	var views []*sourceView
	for id, v := range s.views {
		if v.owner == owner {
			delete(s.views, id)
			views = append(views, v)
		}
	}
	s.visualViewsLocked()
	delete(s.searchActors, owner)
	return views
}

// hasListOfLocked says that a view of the owner reads the session for more than one object that a list holds: what the session holds is then searchable in its window. The caller holds the
// session's lock.
func (s *sourceSession) hasListOfLocked(owner string) bool {
	for _, v := range s.views {
		if v.owner == owner && (v.part == nil || v.part.object == nil) {
			return true
		}
	}
	return false
}

// viewOwnersLocked is the owners that read the session through a view, each once. The caller holds the session's lock.
func (s *sourceSession) viewOwnersLocked() []string {
	var owners []string
	for _, v := range s.views {
		if !slices.Contains(owners, v.owner) {
			owners = append(owners, v.owner)
		}
	}
	return owners
}

// attachInterestLocked makes the interest read the session, and its owner one of the session's owners. An idle session has a reader again. The caller
// holds the coordinator's lock.
func (sc *sourceCoordinator) attachInterestLocked(interest *sourceInterest, s *sourceSession) {
	interest.session = s
	s.addOwnerLocked(interest)
	s.endIdleLocked()
}

// closeInterestLocked ends an interest, and counts it out of the owners of its session. An interest that is closed is not closed again. The caller holds the
// coordinator's lock.
func (sc *sourceCoordinator) closeInterestLocked(interest *sourceInterest) {
	if interest.closed {
		return
	}
	interest.closed = true
	delete(sc.interests, interest.id)
	if s := interest.session; s != nil {
		s.dropOwnerLocked(interest)
	}
}

// sessionAudience says whom a session opened for a caller is shared with: the audience of the caller. A caller that names no audience is refused, and so is an
// automation: the calls of an automation are those of an action run, and no source view is among them, whatever the host's authorizer says.
func sessionAudience(caller invocation.Principal) (access.Audience, error) {
	audience := access.AudienceOf(caller)
	if audience.None() || audience.Class() == access.ClassAutomation {
		return access.Audience{}, resourcev2.NewError("FORBIDDEN", "Source interests are not opened for this caller.")
	}
	return audience, nil
}

// sessionScope issues the principal a new session runs under: one of its own, of the audience of the caller that opens the session, with the facts the audience is
// made of and no window. The audience of the principal is the audience of the caller. An agent's session runs under the call that opened it (sessionContext), so
// no principal is issued for one. It panics for an audience that sessionAudience refuses, and for an agent's.
func sessionScope(opener invocation.Principal, audience access.Audience) *invocation.Scope {
	switch audience.Class() {
	case access.ClassPerson:
		return invocation.NewScope(invocation.KindWindow)
	case access.ClassPlugin:
		return invocation.ForPlugin(opener.Plugin())
	case access.ClassAgent, access.NoAudience, access.ClassAutomation:
	}
	panic("invalid source session audience")
}
