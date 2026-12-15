package resource

import (
	"context"
	"reflect"
	"slices"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a session reads is read for every owner that reads it, so what each owner may be given of it is asked of the owner's own principal. The principal of the
// session is nobody's reader: it reads for the session, and it does not stand for the owners.
//
// Rows reach an owner in one way only. The session takes its lock through lockAdmitted, which asks the host about each owner that is given rows (the owners of views,
// and of the linked sources that are kept open), each by its own principal, retires the ones the host refuses (alone, with their views and their linked sources),
// and leaves the answers in the session's ticket until the lock is let go (unlockAdmitted). The session's publishers (deliverChangesLocked, deliverSnapshotLocked, and
// the search publication) give rows to the owners that the ticket admits and to no other: a change batch, a replacement snapshot, a cached snapshot that a refresh or a
// reset sends again, and the rows a linked source feeds to the derived store all pass there. A reader that the host refuses is not given what a read that it did not
// ask for produced, and is not given the rows the session already holds.
//
// The host's authorizer is never asked while a lock of the session or the coordinator is held. The answers are made for the owner set that was current when they
// were asked, and used under the session's lock only if it still is: an owner that came or left meanwhile has no answer, and the owners are asked again. An owner
// that was retired, and is gone from the set, is not in the ticket, so it is given nothing even while its views are still being taken out.
//
// Every frame that gives rows asks every owner of a view or a linked source again: the window boundary has no policy revision to cache an answer against, and a
// clock would be a guess. The cost is one call of the authorizer for each owner, for each frame that carries rows.

// readerSet is a set of owners.
type readerSet map[string]struct{}

func (r readerSet) has(owner string) bool {
	_, ok := r[owner]
	return ok
}

func (r *readerSet) add(owner string) {
	if *r == nil {
		*r = readerSet{}
	}
	(*r)[owner] = struct{}{}
}

// readerTicket is what the host answered of the owners of a session, for the owner set it was asked about.
type readerTicket struct {
	// owners is the owner set the answers were made for.
	owners *sourceOwners
	// admitted are the owners that are given rows: the owners of views and of linked sources that the host admits.
	admitted readerSet
	// search are the window owners that the host admits to observe the source: the owners whose search stores may be fed.
	search readerSet
	// refused are the owners of views or linked sources that the host refuses.
	refused []string
}

func (t readerTicket) admits(owner string) bool { return t.admitted.has(owner) }

// askReaders asks the host about the owners that read the session, each by its own principal, for the operation of opening the source on the target. A frame that gives
// no rows asks nothing. It holds no lock.
func (s *sourceSession) askReaders(target resourcev2.ReadTarget, rows, searchable bool) readerTicket {
	owners := s.owners.Load()
	ticket := readerTicket{owners: owners, admitted: nil, search: nil, refused: nil}
	if owners == nil || !rows {
		return ticket
	}
	c := s.coordinator.ctrl
	at := readTarget(s.pluginID, target)
	for owner, held := range *owners {
		given := held.views > 0 || held.demands > 0
		observes := searchable && held.window
		if !given && !observes {
			continue
		}
		_, err := c.boundary.Admit(context.WithoutCancel(held.ctx), observedWatchOperation, at)
		switch {
		case err != nil && given:
			ticket.refused = append(ticket.refused, owner)
		case err == nil:
			if given {
				ticket.admitted.add(owner)
			}
			if observes {
				ticket.search.add(owner)
			}
		}
	}
	return ticket
}

// targetNow is the target the session reads.
func (s *sourceSession) targetNow() resourcev2.ReadTarget {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.target
}

// lockAdmitted takes the session's lock with every owner that the host refuses retired, and the answers in the session's ticket. It returns false, holding no lock,
// when the host refused every owner there was: the session is closed. The caller lets the lock go with unlockAdmitted.
func (s *sourceSession) lockAdmitted(target resourcev2.ReadTarget, rows, searchable bool) bool {
	ticket := s.askReaders(target, rows, searchable)
	s.mu.Lock()
	for s.owners.Load() != ticket.owners {
		// An owner came or left while the host answered: ask again, under no lock.
		s.mu.Unlock()
		ticket = s.askReaders(target, rows, searchable)
		s.mu.Lock()
	}
	if len(ticket.refused) != 0 && s.retireRefusedLocked(ticket.refused) {
		s.mu.Unlock()
		s.closeWithoutJoin()
		return false
	}
	s.ticket = ticket
	return true
}

// unlockAdmitted lets go of the session's lock, and of the answers.
func (s *sourceSession) unlockAdmitted() {
	s.ticket = readerTicket{owners: nil, admitted: nil, search: nil, refused: nil}
	s.mu.Unlock()
}

// deliverChangesLocked gives a batch of changes to the views of the owners that the ticket admits.
func (s *sourceSession) deliverChangesLocked(upserts []sourceMember, removes []resourcev2.ResourceReference) {
	for _, v := range s.views {
		if s.ticket.admits(v.owner) {
			v.changesLocked(upserts, removes)
		}
	}
}

// deliverSnapshotLocked gives the snapshot the session holds to the views of the owners that the ticket admits.
func (s *sourceSession) deliverSnapshotLocked(reason string) {
	for _, v := range s.views {
		if s.ticket.admits(v.owner) {
			v.syncLocked(reason)
		}
	}
}

// retireRefusedLocked retires what the owners hold of the session: their views and the linked sources they keep open, with the interests that hold them. It says that
// the session is left with no owner: it is then no longer the coordinator's, and the caller closes it. The caller holds the session's lock. It closes the views it took
// out under that lock.
func (s *sourceSession) retireRefusedLocked(owners []string) bool {
	sc := s.coordinator
	sc.mu.Lock()
	var interests []*sourceInterest
	for id, v := range s.views {
		if slices.Contains(owners, v.owner) {
			if interest := sc.viewInterests[id]; interest != nil {
				interests = append(interests, interest)
			}
		}
	}
	for _, interest := range sc.interests {
		if interest.demand && interest.session == s && slices.Contains(owners, interest.owner) {
			interests = append(interests, interest)
		}
	}
	views := sc.retireReadersLocked(s, interests)
	empty := !sc.hasInterestsLocked(s)
	if empty && sc.sessions[s.key] == s {
		delete(sc.sessions, s.key)
	}
	sc.mu.Unlock()
	closeViews(views)
	return empty
}

// refreshView refreshes the session for the reader of a view, who was admitted for the target that the session read then. The view is still the session's, and the
// target is still the one admitted, or the refresh is not made: the reader may have left while the host answered, and the session may have been bound to a replacement
// target, which the reader was never admitted for. The caller asks the host again in the second case. Every owner of the session is asked before the refresh sends the
// snapshot the session holds again.
func (s *sourceSession) refreshView(ctx context.Context, v *sourceView, admitted resourcev2.ReadTarget) error {
	if !s.lockAdmitted(s.targetNow(), true, false) {
		return resourcev2.NewError("NOT_FOUND", "Source view not found.")
	}
	defer s.unlockAdmitted()
	if s.views[v.id] != v {
		return resourcev2.NewError("NOT_FOUND", "Source view not found.")
	}
	if !reflect.DeepEqual(s.target, admitted) {
		return errSourceViewRebound
	}
	return s.refreshBoundLocked(ctx)
}
