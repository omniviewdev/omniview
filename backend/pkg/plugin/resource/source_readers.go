package resource

import (
	"context"
	"reflect"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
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
// clock would be a guess. A queued batch can outlive that answer, so each sink asks again for just the recipient at handoff.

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

// readerStamp is what the session was when the host was asked: the target it reads, the stream it is on and the binding (plugin generation and epoch) it is under. An
// answer is for that, and is used only while the session is still that.
type readerStamp struct {
	target     resourcev2.ReadTarget
	generation string
	admission  catalogAdmission
}

// stampLocked is what the session is now. The caller holds the session's lock.
func (s *sourceSession) stampLocked() readerStamp {
	var admission catalogAdmission
	if s.ctx != nil {
		admission = captureCatalogAdmission(s.ctx, s.pluginGeneration)
	}
	return readerStamp{target: s.target, generation: s.generation, admission: admission}
}

func (a readerStamp) same(b readerStamp) bool {
	return a.generation == b.generation && a.admission == b.admission && reflect.DeepEqual(a.target, b.target)
}

// readerTicket is what the host answered of the owners of a session, for the owner set and the session it was asked about.
type readerTicket struct {
	// stamp is the session the answers were made for.
	stamp readerStamp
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

// A delivery asks only about its recipient. Publication also asks about the
// opening interest, which does not hold a view yet. A frame needs neither.
type readerSelection struct {
	recipient string
	pending   *sourceInterest
	page      *stagedPage
}

// An object binding never changes its address on recovery. Its immutable
// reference grant is required in addition to the collection the stream reads,
// and alone for a point read, which reads nothing but that record.
func (s *sourceSession) admitReader(ctx context.Context, operation string, target resourcev2.ReadTarget) error {
	boundary := s.coordinator.ctrl.boundary
	_, err := boundary.Admit(ctx, operation, sourceAccess(s.pluginID, target, s.object))
	if err == nil && s.object != nil && !s.object.point {
		_, err = boundary.Admit(ctx, operation, s.object.grant)
	}
	return err
}

// readmit asks the host again for the admission that let in an interest that holds no view: its own principal and operation, for what it asked to read, under the
// binding its session has now.
func (i *sourceInterest) readmit() error {
	s := i.session
	target := i.target
	s.mu.Lock()
	target.Provider, target.Authority = s.target.Provider, s.target.Authority
	s.mu.Unlock()
	_, err := s.coordinator.ctrl.boundary.Admit(context.WithoutCancel(i.ctx), i.operation, sourceAccess(s.pluginID, target, s.object))
	return err
}

// refuseDenied ends an interest whose read ended because it may no longer be made, with the host's refusal, and leaves any other end to the interest's owner. A
// source it leaves with no reader is closed at once: it does not linger for a reader that was refused.
func (i *sourceInterest) refuseDenied(end error) {
	if _, denied := sourceFailureClass(end); !denied {
		return
	}
	s := i.session
	sc := s.coordinator
	s.mu.Lock()
	sc.mu.Lock()
	if i.closed {
		sc.mu.Unlock()
		s.mu.Unlock()
		return
	}
	i.refused = true
	views := sc.retireReadersLocked(s, []*sourceInterest{i})
	last := !sc.hasInterestsLocked(s) && sc.sessions[s.key] == s
	if last {
		sc.removeSessionLocked(s)
	}
	sc.mu.Unlock()
	s.mu.Unlock()
	closeViews(views)
	if last {
		s.closeWithoutJoin()
	}
}

// maxOpenAdmissionRounds is how many times admitOpen asks about the readers of a session, those that came while it was asking included, before it gives the session
// up.
const maxOpenAdmissionRounds = 4

// openHolder is one interest that holds a session, as the host is asked about it before the session is opened.
type openHolder struct {
	interest *sourceInterest
	// given says that the interest holds a view or keeps a linked source open: it is asked as its owner is at a frame.
	given bool
}

var errSourceOpenContended = resourcev2.NewError(scopeCodeResetRequired, "The readers of this source changed while it was opened. Open it again.")

// admitOpen asks the host, immediately before a session asks its plugin to open it (the first open, a refresh, a recovery, the reopen after a backoff), about every
// interest that holds the session, each as itself, and then about the principal that the open is made as. A refusal is of one interest: that one is retired with the
// host's refusal, and the session is opened for the others. It returns the context the plugin is asked with, and false when the open is not to be made.
//
//   - The answers are of the attempt, target and binding they were asked for, and are applied only while the session is still those, and only once every interest
//     that holds it has one: readers that came meanwhile are asked in a further round. A session that still has unasked readers after maxOpenAdmissionRounds is
//     given up, and its readers are told to read again.
//   - The open is made as the session's own principal. An agent has no principal but its calls: its session is opened as a call that holds it and is admitted, the
//     one it was last opened as while that one is, and is that call's from then on.
//   - The principal the open is made as is asked last, and nothing is waited for between its answer and the open.
//   - A session that nobody is left to read is closed.
//
// The host is asked under no lock.
func (s *sourceSession) admitOpen(ctx context.Context, generation string) (context.Context, bool) {
	answers := openAnswers{stamp: readerStamp{}, holders: make(map[*sourceInterest]bool), opened: nil, carrier: nil, refusal: nil} //nolint:exhaustruct // The zero stamp is of no session.
	for round := 0; ; round++ {
		holders, unasked, step := s.settleOpen(&answers, generation, round == maxOpenAdmissionRounds)
		switch step {
		case openDropped:
			return nil, false
		case openReady:
			return answers.opened, true
		case openAsk:
		}
		for _, holder := range unasked {
			answers.holders[holder.interest] = s.askOpenHolder(holder, answers.stamp.target)
		}
		answers.opened, answers.carrier, answers.refusal = s.askOpenPrincipal(ctx, answers.stamp.target, holders, answers.holders)
	}
}

// openAnswers is what the host has answered about a session that is about to be opened.
type openAnswers struct {
	// stamp is the attempt, target and binding the answers are of.
	stamp   readerStamp
	holders map[*sourceInterest]bool
	// opened is the context of the open, and carrier the interest whose call an agent's session is opened as.
	opened  context.Context
	carrier *sourceInterest
	// refusal is the host's answer when it refuses the session's own principal.
	refusal error
}

type openStep uint8

const (
	openDropped openStep = iota // The open is not made.
	openAsk                     // The host has readers or a principal to be asked about.
	openReady                   // The open is made now.
)

// settleOpen applies the answers to the session as it is now, under its locks, and says what comes next: the holders there are and the ones the host has yet to be
// asked about, when it is to be asked. A holder it refused is retired. last says that the host is not asked again.
func (s *sourceSession) settleOpen(answers *openAnswers, generation string, last bool) ([]openHolder, []openHolder, openStep) {
	sc := s.coordinator
	s.mu.Lock()
	if s.closed || s.generation != generation {
		s.mu.Unlock()
		return nil, nil, openDropped
	}
	sc.mu.Lock()
	if !s.objectReadCurrentLocked() {
		s.retireObjectReadLocked()
		sc.mu.Unlock()
		s.mu.Unlock()
		return nil, nil, openDropped
	}
	if current := s.stampLocked(); !current.same(answers.stamp) {
		answers.stamp, answers.opened, answers.carrier, answers.refusal = current, nil, nil, nil
		clear(answers.holders)
	}
	holders, unasked, refused := sc.openHoldersLocked(s, answers.holders)
	views := sc.retireReadersLocked(s, refused)
	ready := len(unasked) == 0 && (answers.refusal != nil || answers.opened != nil && (answers.carrier == nil || !answers.carrier.closed))
	unheld := len(holders) == 0
	closing := unheld && sc.sessions[s.key] == s
	switch {
	case closing:
		sc.removeSessionLocked(s)
	case unheld:
	case ready && answers.carrier != nil:
		s.passToLocked(answers.carrier)
	case !ready && last:
		s.rebindFailedLocked(errSourceOpenContended)
		sc.leaveKeyLocked(s)
	}
	sc.mu.Unlock()
	s.mu.Unlock()
	closeViews(views)
	switch {
	case closing:
		s.closeWithoutJoin()
		return nil, nil, openDropped
	case unheld:
		return nil, nil, openDropped
	case ready && answers.refusal != nil:
		s.receiveError(generation, nil, answers.refusal)
		return nil, nil, openDropped
	case ready:
		return nil, nil, openReady
	case last:
		return nil, nil, openDropped
	}
	return holders, unasked, openAsk
}

// openHoldersLocked sorts the interests that hold the session by what the host answered of them: those it has not refused, those of them it has not been asked
// about, and those it refused, which are marked. The caller holds the session's lock and the coordinator's.
func (sc *sourceCoordinator) openHoldersLocked(s *sourceSession, answers map[*sourceInterest]bool) ([]openHolder, []openHolder, []*sourceInterest) {
	var holders, unasked []openHolder
	var refused []*sourceInterest
	for _, interest := range sc.interests {
		if interest.session != s || interest.closed {
			continue
		}
		admitted, asked := answers[interest]
		if asked && !admitted {
			interest.refused = true
			refused = append(refused, interest)
			continue
		}
		holder := openHolder{interest: interest, given: interest.holdsView || interest.demand}
		holders = append(holders, holder)
		if !asked {
			unasked = append(unasked, holder)
		}
	}
	return holders, unasked, refused
}

// passToLocked makes the session, from now on, that of the call it is opened as. The caller holds the session's lock.
func (s *sourceSession) passToLocked(carrier *sourceInterest) {
	if held, _ := invocation.FromContext(s.ctx); held.Principal() != carrier.ctxPrincipal() {
		s.ctx, _ = invocation.Carry(s.ctx, carrier.ctx)
		s.principal = carrier.ctxPrincipal()
	}
}

// askOpenHolder asks the host whether the interest may still be given what the session reads, as itself: the owner of a view or of a linked source as at a frame, and
// any other by the admission that let it in. The host is asked under no lock.
func (s *sourceSession) askOpenHolder(holder openHolder, target resourcev2.ReadTarget) bool {
	if holder.given {
		return s.admitReader(context.WithoutCancel(holder.interest.ctx), observedWatchOperation, target) == nil
	}
	return holder.interest.readmit() == nil
}

// askOpenPrincipal asks the host about the principal that the session is opened as, and returns the context of the open. For an agent's session it is one of the
// calls that hold the session, which is returned too: a call that the host refuses here is refused as a reader, in answers. For any other it is the session's own, and
// refusal is the host's answer when it refuses that. It returns no context when there is nobody to open it as yet. The host is asked under no lock.
func (s *sourceSession) askOpenPrincipal(ctx context.Context, target resourcev2.ReadTarget, holders []openHolder, answers map[*sourceInterest]bool) (context.Context, *sourceInterest, error) {
	c := s.coordinator.ctrl
	read := sourceAccess(s.pluginID, target, s.object)
	if s.audience.Class() != access.ClassAgent {
		if _, err := c.boundary.Admit(ctx, sourceOpenOperation, read); err != nil {
			return nil, nil, err
		}
		return ctx, nil, nil
	}
	held, _ := invocation.FromContext(ctx)
	if i := slices.IndexFunc(holders, func(h openHolder) bool { return h.interest.ctxPrincipal() == held.Principal() }); i > 0 {
		holders[0], holders[i] = holders[i], holders[0]
	}
	for _, holder := range holders {
		if !answers[holder.interest] {
			continue
		}
		if !s.askOpenHolder(holder, target) {
			answers[holder.interest] = false
			continue
		}
		carried, ok := invocation.Carry(ctx, holder.interest.ctx)
		if !ok {
			continue
		}
		// The relay admits a call for the operation it is bound to, and the open reads all that the session reads.
		if opened, err := c.admit(carried, holder.interest.operation, read); err == nil {
			return opened, holder.interest, nil
		}
	}
	return nil, nil, nil
}

// ctxPrincipal is the principal that the interest was let in as.
func (i *sourceInterest) ctxPrincipal() invocation.Principal {
	request, _ := invocation.FromContext(i.ctx)
	return request.Principal()
}

// askReaders asks the host about the owners that read the session, each by its own principal, for the operation of opening the source on the target. A frame that gives
// no rows asks nothing. It holds no lock.
func (s *sourceSession) askReaders(stamp readerStamp, rows, searchable bool, selection readerSelection) readerTicket {
	owners := s.owners.Load()
	ticket := readerTicket{stamp: stamp, owners: owners, admitted: nil, search: nil, refused: nil}
	if owners == nil || !rows {
		return ticket
	}
	// Every owner of a point read is given what it reads, the follows of a record that hold no view included: each is asked.
	point := s.object != nil && s.object.point
	ask := func(owner string, held sourceOwner) {
		given := held.views > 0 || held.demands > 0 || point
		if pending := selection.pending; pending != nil && owner == pending.owner {
			given, held.ctx = true, pending.ctx
		}
		observes := searchable && held.window
		if !given && !observes {
			return
		}
		ctx := context.WithoutCancel(held.ctx)
		err := s.admitReader(ctx, observedWatchOperation, stamp.target)
		if err == nil && selection.page != nil {
			err = selection.page.admitReferences(ctx)
		}
		ticket.record(owner, given, observes, err)
	}
	if recipient := selection.recipient; recipient != "" {
		// A recipient that left the session before it was asked is not asked: it is given nothing.
		if held, reads := (*owners)[recipient]; reads {
			ask(recipient, held)
		}
	} else {
		for owner, held := range *owners {
			ask(owner, held)
		}
	}
	return ticket
}

func (t *readerTicket) record(owner string, given, observes bool, err error) {
	if err != nil {
		if given {
			t.refused = append(t.refused, owner)
		}
		return
	}
	if given {
		t.admitted.add(owner)
	}
	if observes {
		t.search.add(owner)
	}
}

// lockAdmitted takes the session's lock with every owner that the host refuses retired, and the answers in the session's ticket. The answers are used, and the refusals
// applied, only if the session is still what it was when the host was asked: the same owners, target, stream and binding. If it is not, the host is asked again, under no
// lock. It returns false, holding no lock, when the host refused every owner there was: the session is closed. The caller lets the lock go with unlockAdmitted.
func (s *sourceSession) lockAdmitted(rows, searchable bool) bool {
	ticket, ok := s.lockReaderTicket(rows, searchable, readerSelection{recipient: "", pending: nil, page: nil})
	if ok {
		s.ticket = ticket
	}
	return ok
}

// AdmitDelivery uses the same principal, target, stamp validation and refusal
// path as publication, but a batch belongs to only one window. It is the session's answer
// to the delivery of a view (viewdata.Admitter).
func (s *sourceSession) AdmitDelivery(owner string) bool {
	ticket, ok := s.lockReaderTicket(true, false, readerSelection{recipient: owner, pending: nil, page: nil})
	if !ok {
		return false
	}
	defer s.mu.Unlock()
	return !s.closed && ticket.admits(owner) && s.objectDeliversLocked()
}

func (s *sourceSession) lockReaderTicket(rows, searchable bool, selection readerSelection) (readerTicket, bool) {
	s.mu.Lock()
	if !rows {
		return readerTicket{stamp: s.stampLocked(), owners: s.owners.Load(), admitted: nil, search: nil, refused: nil}, true
	}
	var ticket readerTicket
	for {
		stamp := s.stampLocked()
		if selection.page != nil && !selection.page.stamp.same(stamp) {
			s.mu.Unlock()
			return ticket, false
		}
		s.mu.Unlock()
		ticket = s.askReaders(stamp, rows, searchable, selection)
		s.mu.Lock()
		if selection.page != nil && !selection.page.currentLocked() {
			s.mu.Unlock()
			return ticket, false
		}
		if s.owners.Load() == ticket.owners && s.stampLocked().same(stamp) {
			break
		}
	}
	if len(ticket.refused) != 0 && s.retireRefusedLocked(ticket.refused) {
		s.mu.Unlock()
		s.closeWithoutJoin()
		return ticket, false
	}
	return ticket, true
}

// unlockAdmitted lets go of the session's lock, and of the answers.
func (s *sourceSession) unlockAdmitted() {
	var none readerTicket
	s.ticket = none
	s.mu.Unlock()
}

// admitsLocked says whether the rows the session holds may be given to the owner: the ticket of this critical section admits it. The ticket was validated against the
// session when the lock was taken (lockAdmitted), and is let go with the lock, so it never outlives the target, stream and binding it was made for. It is the one question
// that a view asks before it copies rows out of the session (sourceView.syncLocked, sourceView.changesLocked), so a path that gives rows to a reader without the host's
// answers gives it nothing.
func (s *sourceSession) admitsLocked(owner string) bool {
	return s.ticket.admits(owner) && s.objectDeliversLocked()
}

// objectDeliversLocked says that the session may give its readers what it holds: anything but an object session that a catalog commit fenced and that is not retired
// yet (objectReadCurrentLocked). A retired one holds no row, and tells its readers that it failed. The caller holds the session's lock.
func (s *sourceSession) objectDeliversLocked() bool {
	return s.objectRetired || s.objectReadCurrentLocked()
}

// deliverChangesLocked gives a batch of changes to the views of the session.
func (s *sourceSession) deliverChangesLocked(upserts []sourceMember, removes []resourcev2.ResourceReference) {
	for _, v := range s.views {
		v.changesLocked(upserts, removes)
	}
}

// deliverSnapshotLocked builds the views of the session from the snapshot it holds.
func (s *sourceSession) deliverSnapshotLocked(reason string) {
	for _, v := range s.views {
		// A fast source can finish before Open returns. Publishing then would
		// make the first Sync reset and replay the same snapshot a batch later.
		// Sync rechecks admission and reads the latest membership under this lock.
		if v.awaitListener && s.hasSnapshot && s.status.Error == nil {
			continue
		}
		v.syncLocked(reason)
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
	point := s.object != nil && s.object.point
	for _, interest := range sc.interests {
		if (interest.demand || point) && interest.session == s && slices.Contains(owners, interest.owner) {
			interests = append(interests, interest)
		}
	}
	for _, interest := range interests {
		interest.refused = true
	}
	views := sc.retireReadersLocked(s, interests)
	empty := !sc.hasInterestsLocked(s)
	if empty {
		// The host refused every reader that there was: what they read it through changed, and the session does not linger.
		sc.removeSessionLocked(s)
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
	return s.refreshViewFor(ctx, v, admitted, false)
}

// refreshViewFor reads the session again for a reader that asks, or, when the read is shared, lets a read that began a moment ago serve it (readsForReaderLocked).
func (s *sourceSession) refreshViewFor(ctx context.Context, v *sourceView, admitted resourcev2.ReadTarget, shared bool) error {
	if !s.lockAdmitted(true, false) {
		return resourcev2.NewError("NOT_FOUND", "Source view not found.")
	}
	defer s.unlockAdmitted()
	if s.views[v.id] != v {
		return resourcev2.NewError("NOT_FOUND", "Source view not found.")
	}
	if !reflect.DeepEqual(s.target, admitted) {
		return errSourceViewRebound
	}
	if shared && s.readsForReaderLocked() {
		return ctx.Err()
	}
	return s.refreshBoundLocked(ctx)
}

// readsForReaderLocked says that the session began to read its source again within the last sourceRunRefreshInterval and has not failed since, so that the read serves a reader that asks
// for one now: a refresh is made at most once in that interval for an upstream, however many readers ask, and each of them is told what it reads. A session that failed, or lost its
// continuity, is read again whenever a reader asks: the reader asks to retry. The session's lock is held.
func (s *sourceSession) readsForReaderLocked() bool {
	if s.readAt.IsZero() || s.coordinator.now().Sub(s.readAt) >= sourceRunRefreshInterval {
		return false
	}
	switch s.status.State {
	case sourceStateOpening, sourceStateSnapshotting, sourceStateFollowing, sourceStateFinished:
		return true
	default:
		return false
	}
}
