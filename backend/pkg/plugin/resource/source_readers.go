package resource

import (
	"context"
	"maps"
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

// asks is what the interest asked to read, under the binding that current names.
func (i *sourceInterest) asks(current resourcev2.ReadTarget) resourcev2.ReadTarget {
	target := i.target
	target.Provider, target.Authority = current.Provider, current.Authority
	return target
}

// readmit asks the host again for the admission that let in an interest that holds no view: its own principal and operation, for what it asked to read, under the
// binding its session has now.
func (i *sourceInterest) readmit() error {
	s := i.session
	s.mu.Lock()
	target := i.asks(s.target)
	s.mu.Unlock()
	_, err := s.coordinator.ctrl.boundary.Admit(context.WithoutCancel(i.ctx), i.operation, sourceAccess(s.pluginID, target, s.object))
	return err
}

// refuseDenied ends an interest whose read ended because it may no longer be made, with the host's refusal, and leaves any other end to the interest's owner. A
// source it leaves with no reader is closed at once: it does not stay idle for a reader that was refused.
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

const (
	// maxOpenAdmissionRounds is how many rounds with a loss admitOpen goes through before it gives a session up: a reader refused or gone, a call lost while the
	// open was made as it, or readers of which none could make the open.
	maxOpenAdmissionRounds = 4
	// maxOpenReruns is how many times admitOpen asks about the readers again because who reads changed, a reader that came included, before it gives a session up.
	// A page that starts brings many readers, so it is far above what one does, and only readers that never stop coming reach it.
	maxOpenReruns = 64
)

// openHolder is one interest that holds a session, as the host is asked about it before the session is opened.
type openHolder struct {
	interest *sourceInterest
	// given says that the interest holds a view or keeps a linked source open: it is asked as its owner is at a frame.
	given bool
}

var errSourceOpenContended = resourcev2.NewError(scopeCodeResetRequired, "The readers of this source changed while it was opened. Open it again.")

// admitOpen asks the host, immediately before a session asks its plugin to open it (the first open, a refresh, a recovery, the reopen after a backoff), about every
// interest that holds the session, each as itself, and then about the principal that the open is made as, and makes the open. A refusal is of one interest: that one
// is retired with the host's refusal, and the session is opened for the others. It returns what open returned, and false when the open is not to be made.
//
//   - The answers are of the attempt, target and binding they were asked for, and of the interests there were then, each as it held the session. When any of those
//     changes, every one is asked again, and nobody is retired or admitted on the answers before; only the answer of a principal that the host admits whatever it
//     asks stands, as none could differ. A session that loses readers through more than maxOpenAdmissionRounds rounds, or is asked about again more than
//     maxOpenReruns times, is given up, and its readers are told to read again.
//   - The open is made as the session's own principal. An agent has no principal but its calls: its session is opened as a call that holds it and is admitted, the
//     one it was last opened as while that one is, and is that call's from then on.
//   - The refused readers are torn down first, the principal the open is made as is asked last, and a call's open lasts only as long as the call does
//     (dispatchOpen).
//   - A session that nobody is left to read is closed.
//
// The host is asked under no lock.
func (s *sourceSession) admitOpen(ctx context.Context, generation string, open func(context.Context) (resourcev2.SourceStream, error)) (resourcev2.SourceStream, bool, error) {
	answers := openAnswers{stamp: readerStamp{}, holders: make(map[*sourceInterest]openAnswer), asked: false, opened: nil, carrier: nil, refusal: nil, losses: 0, reruns: 0} //nolint:exhaustruct // The zero stamp is of no session.
	for {
		holders, step := s.settleOpen(&answers, generation)
		switch step {
		case openDropped:
			return nil, false, nil
		case openAskHolders:
			for _, holder := range holders {
				if _, answered := answers.holders[holder.interest]; !answered {
					answers.holders[holder.interest] = openAnswer{given: holder.given, admitted: s.askOpenHolder(holder, answers.stamp.target)}
				}
			}
		case openAskPrincipal:
			answers.asked = true
			answers.opened, answers.carrier, answers.refusal = s.askOpenPrincipal(ctx, answers.stamp.target, holders, answers.holders)
		case openReady:
			stream, lost, err := s.dispatchOpen(&answers, open)
			if !lost {
				s.passTo(generation, answers.carrier)
				return stream, true, err
			}
			// The call the open was made as is gone: everyone is asked again.
			answers.losses++
			clear(answers.holders)
			answers.forgetPrincipal()
		}
	}
}

// openAnswer is what the host answered of one interest, and how the interest held the session when it was asked.
type openAnswer struct{ given, admitted bool }

// openAnswers is what the host has answered about a session that is about to be opened.
type openAnswers struct {
	// stamp is the attempt, target and binding the answers are of.
	stamp   readerStamp
	holders map[*sourceInterest]openAnswer
	// asked says that the principal of the open was asked about since the holders last changed. opened is then the context of the open, carrier the interest whose
	// call an agent's session is opened as, and refusal the host's answer when it refuses the session's own principal.
	asked   bool
	opened  context.Context
	carrier *sourceInterest
	refusal error
	// losses is how many rounds lost a reader, and reruns how many times the holders were to be asked again because who holds the session changed.
	losses, reruns int
}

func (a *openAnswers) forgetPrincipal() {
	a.asked, a.opened, a.carrier, a.refusal = false, nil, nil, nil
}

type openStep uint8

const (
	openDropped      openStep = iota // The open is not made.
	openAskHolders                   // The host is to be asked about every holder.
	openAskPrincipal                 // The host is to be asked about the principal of the open.
	openReady                        // The open is made now.
)

// next says what comes after the answers, for the holders there are now, and which of them the host refused. It forgets the answers that no longer hold.
//
// The exception to asking again: a principal that the host admits whatever it asks (its windows and itself, invocation.Boundary.Unconditional) is validated once per
// open, and that answer is reused through later joins and role changes (of says the same of roles). Every principal that could be refused is asked again on every change.
func (a *openAnswers) next(holders []openHolder) ([]*sourceInterest, openStep) {
	if !a.of(holders) {
		if a.lost() {
			a.losses++
		} else {
			a.reruns++
		}
		maps.DeleteFunc(a.holders, func(interest *sourceInterest, _ openAnswer) bool { return !interest.unconditional || interest.closed })
		a.forgetPrincipal()
		return nil, openAskHolders
	}
	var refused []*sourceInterest
	for _, holder := range holders {
		if !a.holders[holder.interest].admitted {
			refused = append(refused, holder.interest)
			delete(a.holders, holder.interest)
		}
	}
	switch {
	case len(refused) != 0:
		// The principal of the open is asked once they are gone.
		a.losses++
		a.forgetPrincipal()
		return refused, openAskPrincipal
	case !a.asked:
		return nil, openAskPrincipal
	case a.refusal != nil || a.opened != nil:
		return nil, openReady
	}
	// Nobody who holds the session could open all of it.
	a.losses++
	clear(a.holders)
	a.forgetPrincipal()
	return nil, openAskHolders
}

// of says that there is an answer for each of the holders, as it holds the session now, and for nobody else. How a principal that the host admits whatever it asks
// holds the session changes no answer.
func (a *openAnswers) of(holders []openHolder) bool {
	if len(holders) != len(a.holders) {
		return false
	}
	for _, holder := range holders {
		if answer, asked := a.holders[holder.interest]; !asked || answer.given != holder.given && !holder.interest.unconditional {
			return false
		}
	}
	return true
}

// lost says that a holder the policy could refuse has left since it was asked about. How an interest holds its session only ever grows (a view it takes, it holds
// until it is released), so a holder that stays has lost nothing. The caller holds the coordinator's lock.
func (a *openAnswers) lost() bool {
	for interest := range a.holders {
		if !interest.unconditional && interest.closed {
			return true
		}
	}
	return false
}

// settleOpen applies the answers to the session as it is now, under its locks, and says what comes next, with the holders there are to ask about. The holders the
// host refused are retired, and torn down, before it returns.
func (s *sourceSession) settleOpen(answers *openAnswers, generation string) ([]openHolder, openStep) {
	sc := s.coordinator
	s.mu.Lock()
	if s.closed || s.generation != generation {
		s.mu.Unlock()
		return nil, openDropped
	}
	sc.mu.Lock()
	if !s.objectReadCurrentLocked() {
		s.retireObjectReadLocked()
		sc.mu.Unlock()
		s.mu.Unlock()
		return nil, openDropped
	}
	if current := s.stampLocked(); !current.same(answers.stamp) {
		answers.stamp = current
		clear(answers.holders)
	}
	holders := sc.openHoldersLocked(s)
	refused, step := answers.next(holders)
	for _, interest := range refused {
		interest.refused = true
	}
	views := sc.retireReadersLocked(s, refused)
	holders = slices.DeleteFunc(holders, func(h openHolder) bool { return h.interest.closed })
	unheld := len(holders) == 0
	closing := unheld && sc.sessions[s.key] == s
	switch {
	case closing:
		sc.removeSessionLocked(s)
	case unheld:
	case step != openReady && step != openDropped && (answers.losses > maxOpenAdmissionRounds || answers.reruns > maxOpenReruns):
		s.rebindFailedLocked(errSourceOpenContended)
		sc.leaveKeyLocked(s)
		step = openDropped
	}
	sc.mu.Unlock()
	s.mu.Unlock()
	closeViews(views)
	switch {
	case closing:
		s.closeWithoutJoin()
		return nil, openDropped
	case unheld:
		return nil, openDropped
	case step == openReady && answers.refusal != nil:
		s.receiveError(generation, answers.refusal)
		return nil, openDropped
	}
	return holders, step
}

// openHoldersLocked is every interest that holds the session. The caller holds the session's lock and the coordinator's.
func (sc *sourceCoordinator) openHoldersLocked(s *sourceSession) []openHolder {
	var holders []openHolder
	for _, interest := range sc.interests {
		if interest.session == s && !interest.closed {
			holders = append(holders, openHolder{interest: interest, given: interest.holdsView || interest.demand})
		}
	}
	return holders
}

// dispatchOpen makes the open that the host admitted. The open of an agent's session is made as a call, and holds only as long as that call does: it is abandoned
// when the call ends or is revoked while it is made, and a stream that was opened as a call the host no longer admits is closed. The second result says so: the open
// is then still to be made.
func (s *sourceSession) dispatchOpen(answers *openAnswers, open func(context.Context) (resourcev2.SourceStream, error)) (resourcev2.SourceStream, bool, error) {
	if answers.carrier == nil {
		stream, err := open(answers.opened)
		return stream, false, err
	}
	call := answers.carrier.ctx
	ctx, cancel := context.WithCancel(answers.opened)
	stop := context.AfterFunc(call, cancel)
	var stream resourcev2.SourceStream
	if call.Err() == nil {
		var err error
		stream, err = open(ctx)
		// The call stays linked to the open until the host has said for the last time that it is admitted: it may end while the host answers.
		if invocation.Recheck(ctx) == nil && call.Err() == nil && stop() {
			// The stream that was made lives on after the call, on a context that ends with the attempt.
			if err != nil {
				cancel()
			}
			return stream, false, err
		}
	}
	stop()
	cancel()
	if stream != nil {
		stream.Close()
	}
	return nil, true, nil
}

// passTo makes the session, from now on, that of the call it was opened as.
func (s *sourceSession) passTo(generation string, carrier *sourceInterest) {
	if carrier == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if held, _ := invocation.FromContext(s.ctx); s.generation == generation && held.Principal() != carrier.ctxPrincipal() {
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
// calls that hold the session and have not ended, which is returned too: a call that the host refuses as a reader is so answered. For any other it is the session's
// own, and the error is the host's answer when it refuses that. It returns no context when there is nobody who can open the session. The host is asked under no lock.
func (s *sourceSession) askOpenPrincipal(ctx context.Context, target resourcev2.ReadTarget, holders []openHolder, answers map[*sourceInterest]openAnswer) (context.Context, *sourceInterest, error) {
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
		if holder.interest.ctx.Err() != nil {
			continue
		}
		if !s.askOpenHolder(holder, target) {
			answers[holder.interest] = openAnswer{given: holder.given, admitted: false}
			continue
		}
		carried, ok := invocation.Carry(ctx, holder.interest.ctx)
		if !ok {
			continue
		}
		// The relay admits a call for the operation it is bound to, and the open reads all that the session reads.
		opened, err := c.admit(carried, holder.interest.operation, read)
		if err == nil {
			return opened, holder.interest, nil
		}
		// A refusal of the very grant that makes the call a reader ends that. One of more than it asked for only says that it cannot open the source.
		if _, denied := sourceFailureClass(err); denied && s.readsBy(holder, target, read) {
			answers[holder.interest] = openAnswer{given: holder.given, admitted: false}
			continue
		}
	}
	return nil, nil, nil
}

// readsBy says that the holder reads the session by the grant that the open asks for: its own operation on read.
func (s *sourceSession) readsBy(holder openHolder, target resourcev2.ReadTarget, read invocation.Target) bool {
	if holder.given {
		return holder.interest.operation == observedWatchOperation
	}
	return reflect.DeepEqual(sourceAccess(s.pluginID, holder.interest.asks(target), s.object), read)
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
	ticket, ok := s.lockReaderTicket(rows, searchable, readerSelection{recipient: "", pending: nil})
	if ok {
		s.ticket = ticket
	}
	return ok
}

// AdmitDelivery uses the same principal, target, stamp validation and refusal
// path as publication, but a batch belongs to only one window. It is the session's answer
// to the delivery of a view (viewdata.Admitter).
func (s *sourceSession) AdmitDelivery(owner string) bool {
	ticket, ok := s.lockReaderTicket(true, false, readerSelection{recipient: owner, pending: nil})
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
		s.mu.Unlock()
		ticket = s.askReaders(stamp, rows, searchable, selection)
		s.mu.Lock()
		if s.owners.Load() != ticket.owners || !s.stampLocked().same(stamp) {
			continue
		}
		if len(ticket.refused) == 0 {
			return ticket, true
		}
		views, empty := s.retireRefusedLocked(ticket.refused)
		if len(views) == 0 && !empty {
			return ticket, true
		}
		// The refused readers are out of the session with the lock held, and are given nothing from here. Their views are closed under no lock of the session, which
		// may move meanwhile, so the host is asked again.
		s.mu.Unlock()
		closeViews(views)
		if empty {
			s.closeWithoutJoin()
			return ticket, false
		}
		s.mu.Lock()
	}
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

// retireRefusedLocked retires what the owners hold of the session: their views and the linked sources they keep open, with the interests that hold them. It returns the
// views it took out, which the caller closes once it holds no lock, and says that the session is left with no owner: it is then no longer the coordinator's, and the
// caller closes it. The caller holds the session's lock.
func (s *sourceSession) retireRefusedLocked(owners []string) ([]*sourceView, bool) {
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
		// The host refused every reader that there was: what they read it through changed, and the session does not stay.
		sc.removeSessionLocked(s)
	}
	sc.mu.Unlock()
	return views, empty
}

// refreshViewFor reads the session again for a reader that asks, or, when the read is shared, lets a read that began a moment ago serve it (readsForReaderLocked). It answers the
// reader's mark: what the view tells of a verdict from then on carries it (statusNowLocked), and nothing that it told of the read before does.
// The read is made only while the session still holds the view and reads the admitted target: a session can be bound to a replacement target, which
// the reader was never admitted for, so the caller then asks the host again.
func (s *sourceSession) refreshViewFor(ctx context.Context, v *sourceView, admitted resourcev2.ReadTarget, shared bool) (uint64, error) {
	if !s.lockAdmitted(true, false) {
		return 0, resourcev2.NewError("NOT_FOUND", "Source view not found.")
	}
	defer s.unlockAdmitted()
	if s.views[v.id] != v {
		return 0, resourcev2.NewError("NOT_FOUND", "Source view not found.")
	}
	if !reflect.DeepEqual(s.target, admitted) {
		return 0, errSourceViewRebound
	}
	if shared && s.readsForReaderLocked() {
		// The read that serves this reader may be over: its verdict is told again, with the mark.
		v.refreshes++
		v.statusLocked()
		return v.refreshes, ctx.Err()
	}
	// So is one that reads a part of a wider list that is followed: the source answered for the part (askForReader), and to read the whole again would have it wait for the others.
	if s.recordedLocked() || v.part != nil && s.status.State == sourceStateFollowing {
		v.refreshes++
		v.resetLocked("sourceReset", "Source refreshed.")
		v.syncLocked("")
		return v.refreshes, ctx.Err()
	}
	// The read tells the readers what the session holds before it begins (refreshLocked), which answers nothing: the mark is counted once it has begun.
	// Where the source could not date its answer, the rows that come now are not newer for it.
	s.undated = shared && len(s.answer.values) > 0 && !s.answer.dated
	if err := s.refreshBoundLocked(ctx); err != nil {
		return 0, err
	}
	v.refreshes++
	return v.refreshes, nil
}

// answeredViewFor is the mark of a reader whose refresh the answer of the source settled (askForReader). A reader of a part of a session that was refused opens its binding again.
func (s *sourceSession) answeredViewFor(v *sourceView) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.views[v.id] != v || v.part != nil && s.status.State == sourceStateFailed {
		return 0, errSourceViewRebound
	}
	return v.refreshes, nil
}

// recordedLocked says that the host itself follows the session now, as graph ingest does, and records each change that its source tells. No window's page breaks that stream: a change
// between the old one and the next would be lost to the record. The rows that the session holds are what the source says now, so a page that asks for a refresh is told them again.
// A session that failed, or is still reading its snapshot, has no such stream to break, and a finite query that covers itself from the session pins the revision it reads. The
// session's lock is held.
func (s *sourceSession) recordedLocked() bool {
	if s.status.State != sourceStateFollowing {
		return false
	}
	for interest := range s.readers {
		if interest.joinPolicy != joinExactCover {
			return true
		}
	}
	return false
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
