package resource

import (
	"context"
	"reflect"
	"slices"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a session reads is read for every owner that reads it, so what each owner may be given of it is asked of the owner's own principal. The principal of the
// session is nobody's reader: it reads for the session, and it does not stand for the owners. The owners are asked about at the two places where the session gives
// something to an owner that the owner did not ask for in a call of its own:
//
//   - at each frame that the search stores of windows are fed from (a snapshot boundary or a batch of changes): the window whose principal the host refuses is not fed;
//   - at each snapshot boundary, the replacement snapshot that a reader's view is given: a reader whose principal the host refuses is retired, with its view, and is not
//     given the snapshot. A refresh that another reader made, or a reconnection that nobody asked for, is a new read of the plugin, and no reader is given what it
//     could not have read itself.
//
// The host's authorizer is never asked while a lock of the session or the coordinator is held. The answers are made for the owner set that was current when they were
// asked, and used under the session's lock only if it still is: an owner that came or left meanwhile has no answer, and the frame is asked again.

// frameAdmission is what the host answered of the owners of a session for one frame.
type frameAdmission struct {
	// owners is the owner set the answers were made for.
	owners *sourceOwners
	// search are the window owners that the host admits to observe the source: the owners whose search stores the frame may be published to.
	search []string
	// refused are the owners of views that the host refuses, asked at a snapshot boundary only.
	refused []string
}

// admitFrame asks the host about the owners that read the session, each by its own principal, for the operation of opening the source on the target the session reads.
// It asks nothing of a frame that gives nothing to an owner, and nothing of an owner that the frame gives nothing to.
func (s *sourceSession) admitFrame(target resourcev2.ReadTarget, frame resourcev2.SourceFrame, searchable bool) frameAdmission {
	owners := s.owners.Load()
	admission := frameAdmission{owners: owners, search: nil, refused: nil}
	boundary := frame.SnapshotEnd != nil
	search := searchable && (boundary || frame.Changes != nil)
	if owners == nil || (!boundary && !search) {
		return admission
	}
	c := s.coordinator.ctrl
	at := readTarget(s.pluginID, target)
	for owner, held := range *owners {
		views := boundary && held.views > 0
		observes := search && held.window
		if !views && !observes {
			continue
		}
		_, err := c.boundary.Admit(context.WithoutCancel(held.ctx), observedWatchOperation, at)
		switch {
		case err == nil && observes:
			admission.search = append(admission.search, owner)
		case err != nil && views:
			admission.refused = append(admission.refused, owner)
		}
	}
	return admission
}

// retireRefusedLocked retires the views that the owners hold, with the interests that hold them, and says that the session is left with no owner: it is then no longer
// the coordinator's, and the caller closes it. The caller holds the session's lock. It closes the views it took out under that lock.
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
// target, which the reader was never admitted for. The caller asks the host again in the second case.
func (s *sourceSession) refreshView(ctx context.Context, v *sourceView, admitted resourcev2.ReadTarget) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.views[v.id] != v {
		return resourcev2.NewError("NOT_FOUND", "Source view not found.")
	}
	if !reflect.DeepEqual(s.target, admitted) {
		return errSourceViewRebound
	}
	return s.refreshBoundLocked(ctx)
}
