package resource

import (
	"context"
	"maps"
	"slices"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A list that follows its source is not read again while its stream lives: a refresh tells the rows that the host holds, or opens a stream that the plugin may serve from a watch it has.
// Neither asks the server, which goes on with a watch whose reader has lost the right to list. So a person's refresh asks first, with a page of the plugin's finite read, and nothing asks on
// a timer.
//
// A refusal counts for what was asked. A list of several values of its scope (namespaces) is asked for each of them: the refused ones leave the list, which goes on with the others and says that
// it is partial (HostSourceStatus.Refused), and only a list with no value left is refused. A source that opens or ends with a refusal is divided the same way.
//
// A refusal is a fact (sourceRefusals): of a value, since a time, of the account that the session is bound to. Only an answer to the same question replaces it, a refusal or a good one, and it falls
// with the binding of the session. An error is no answer. It changes nothing, and the refresh that met it fails: its reader is told that it did not finish.

const (
	// sourceAskPage is how many records the question asks for. A page of one is a count to a plugin, which may keep the answer of a count.
	sourceAskPage = 2
	// sourceAskLimit bounds the question for one value, and sourceAskWhole that for all of them: a page waits 30 seconds for its refresh.
	sourceAskLimit = 10 * time.Second
	sourceAskWhole = 25 * time.Second
	// sourceAskParallel is how many values are asked for at once.
	sourceAskParallel = 8
	// maxRefusedTold is how many refused values a reader is told by name: it says those of its page, which may show a part of the list.
	maxRefusedTold = 64
)

// errNotAsked is the failure of a value that was not asked for, because the source had already left another without an answer.
var errNotAsked = resourcev2.NewError("UNAVAILABLE", "The source did not answer.")

// sourceAnswer is what the plugin said when a list was asked for.
type sourceAnswer struct {
	// asked is when the question began.
	asked time.Time
	// dimension is the one whose values were asked for one by one, and empty for a list that was asked for whole, which has the one value "".
	dimension string
	values    []string
	// failures has the failure of each value, and none for one that may be listed.
	failures map[string]error
	// dated says that each page that was answered names the revision of the source that it was read at. A page that names none can be of the plugin's memory.
	dated bool
}

// unanswered is a failure that says nothing of the right to list one of the values, and nil where each was answered. A list that is not divided has the value "" alone.
func (a sourceAnswer) unanswered(values []string) error {
	for _, value := range values {
		if failure := a.failures[value]; failure != nil && !isRefusal(failure) {
			return failure
		}
	}
	return nil
}

func isRefusal(err error) bool {
	if err == nil {
		return false
	}
	_, denied := sourceFailureClass(err)
	return denied
}

// sourceRefusal is that a value was refused, and since when that is known.
type sourceRefusal struct {
	err   error
	since time.Time
}

// sourceRefusals are the refused values of a session, by value: "" is a list that is not divided.
type sourceRefusals map[string]sourceRefusal

// after are the refusals once the answer is known. Each value stands for itself, and one that was not asked for stays as it is.
func (r sourceRefusals) after(answer sourceAnswer) sourceRefusals {
	next := make(sourceRefusals, len(r)+len(answer.values))
	maps.Copy(next, r)
	for _, value := range answer.values {
		held, stands := r[value]
		failure := answer.failures[value]
		switch refused := isRefusal(failure); {
		case stands && (failure != nil && !refused || answer.asked.Before(held.since)):
			// No answer, or one to a question from before it.
		case refused:
			next[value] = sourceRefusal{err: failure, since: answer.asked}
		case failure == nil:
			delete(next, value)
		}
	}
	return next
}

// same says that the same values are refused.
func (r sourceRefusals) same(other sourceRefusals) bool {
	return maps.EqualFunc(r, other, func(sourceRefusal, sourceRefusal) bool { return true })
}

// dividedScope is the dimension of a list that the host can take apart: it names more than one value, and the identity of a row says which one it is of.
func dividedScope(target resourcev2.ReadTarget, descriptor *resourcev2.ResourceType) (string, []string) {
	for _, identity := range descriptor.IdentityDimensions {
		if constraint := scopeConstraintOf(target.Scope, identity.Name); !identity.SelectsID && constraint != nil && constraint.Match == resourcev2.ScopeOneOf && constraint.Values != nil && len(*constraint.Values) > 1 {
			return identity.Name, *constraint.Values
		}
	}
	return "", []string{""}
}

// targetOf is the target with these values of the dimension alone.
func targetOf(target resourcev2.ReadTarget, dimension string, values []string) resourcev2.ReadTarget {
	if dimension != "" {
		target.Scope = slices.Clone(target.Scope)
		scopeConstraintOf(target.Scope, dimension).Values = &values
	}
	return target
}

// askSource asks the plugin for the first rows of a list, with the authority of ctx: of each value of its scope where it names several, and of those alone that part names, where it is not nil.
func (sc *sourceCoordinator) askSource(ctx context.Context, pluginID string, target resourcev2.ReadTarget, part resourcev2.QueryScope) (sourceAnswer, error) {
	ctx, cancel := context.WithTimeout(ctx, sourceAskWhole)
	defer cancel()
	var none sourceAnswer
	asked := sc.now()
	admission, catalog, err := sc.ctrl.routeCatalog(ctx, pluginID, target.Route)
	if err != nil {
		return none, err
	}
	request := resourcev2.EnumerateRequest{Target: target, PageSize: sourceAskPage, Cursor: nil}
	descriptor, err := resourcev2.AdmitCatalogOperation(catalog, request)
	if err != nil {
		return none, err
	}
	// The names of a list are asked for together, as each may be a right of its own.
	request.PageSize = min(max(request.PageSize, uint32(len(namedIDs(target.Scope, &descriptor)))), resourcev2.MaxPageRecords) //nolint:gosec // A scope is bounded.
	provider, _, opctx, cleanup, err := sc.ctrl.operationGenerationExpected(ctx, pluginID, target.Route, &admission.catalogAdmission)
	if err != nil {
		return none, err
	}
	defer cleanup()
	reader, ok := provider.(resourcev2.Enumerator)
	if !ok {
		return none, resourcev2.NewError(scopeCodeUnsupported, "The plugin answers no finite read.")
	}
	opctx = resourcev2.WithCatalogRevision(opctx, catalog.Revision)
	dimension, values := dividedScope(target, &descriptor)
	if wanted := scopeConstraintOf(part, dimension); wanted != nil && wanted.Values != nil {
		values = slices.DeleteFunc(slices.Clone(values), func(value string) bool { return !slices.Contains(*wanted.Values, value) })
	}
	failures, dated := make([]error, len(values)), make([]bool, len(values))
	var asks errgroup.Group
	asks.SetLimit(sourceAskParallel)
	var silent atomic.Bool
	for i, value := range values {
		ask := request
		ask.Target = targetOf(target, dimension, []string{value})
		asks.Go(func() error {
			if silent.Load() {
				failures[i] = errNotAsked
				return nil
			}
			one, done := context.WithTimeout(opctx, sourceAskLimit)
			defer done()
			page, askErr := reader.Enumerate(one, ask)
			if askErr == nil {
				askErr = resourcev2.ValidateOperationResult(ask, page, descriptor)
			}
			if one.Err() != nil {
				silent.Store(true) // The rest would wait as long.
			}
			failures[i], dated[i] = askErr, page.SourceRevision != nil
			return nil
		})
	}
	_ = asks.Wait() // Each failure is kept with its value.
	answer := sourceAnswer{asked: asked, dimension: dimension, values: values, failures: make(map[string]error, len(values)), dated: true}
	for i, value := range values {
		if failures[i] != nil {
			answer.failures[value] = failures[i]
		} else if !dated[i] {
			answer.dated = false
		}
	}
	return answer, nil
}

// askForReader asks the source of the session for a person who refreshes the view v, or for a reader that joins a session that was refused, all or a part (v is nil), and has the session read
// what may be read. It says whether the session has changed what it reads, or was refused, so that the reader has its answer. A question serves those who asked before it began, and nobody after:
// what a person did in between is not in its answer.
func (s *sourceSession) askForReader(waits context.Context, v *sourceView) (bool, error) {
	begun := s.asks.Load()
	if err := s.asking.LockContext(waits); err != nil {
		return false, err
	}
	defer s.asking.Unlock()
	s.mu.Lock()
	shared := s.asks.Load() != begun && s.answersFor(v)
	s.mu.Unlock()
	if shared {
		return s.shareAnswer(v)
	}
	s.mu.Lock()
	ctx, target := s.ctx, s.target
	due := s.askDueLocked()
	s.mu.Unlock()
	if !due || ctx.Err() != nil {
		return false, nil
	}
	s.asks.Add(1)
	return s.askNow(ctx, target, v)
}

// answersFor says that the last question was answered, and asked for all that the view v wants, or for the whole list where v is nil. Its caller holds asking and the session's lock.
func (s *sourceSession) answersFor(v *sourceView) bool {
	if s.askFailed != nil {
		return true
	}
	return len(s.answer.values) > 0 && !slices.ContainsFunc(s.wantedOf(v), func(value string) bool { return !slices.Contains(s.answer.values, value) })
}

// wantedOf are the values, of the dimension of the last answer, that the view v asked for, and all of the list where v is nil or reads it whole.
func (s *sourceSession) wantedOf(v *sourceView) []string {
	if s.answer.dimension == "" {
		return s.answer.values
	}
	if v != nil && v.part != nil {
		if constraint := scopeConstraintOf(v.part.scope, s.answer.dimension); constraint != nil && constraint.Values != nil {
			return *constraint.Values
		}
	}
	return *scopeConstraintOf(s.target.Scope, s.answer.dimension).Values
}

// shareAnswer is askNow for the view v where another reader has put its question: v is told of a refusal that the answer brought, and is settled then.
func (s *sourceSession) shareAnswer(v *sourceView) (bool, error) {
	if !s.lockAdmitted(true, false) {
		return false, nil
	}
	defer s.unlockAdmitted()
	if s.status.State != sourceStateFailed || !isDenialCode(s.readFailureCode) {
		s.confirmLocked(v, false)
		return false, s.unansweredForLocked(v)
	}
	if v != nil && s.views[v.id] == v {
		v.refreshes++
		v.statusLocked()
	}
	return true, s.unansweredForLocked(v)
}

// unansweredForLocked is why the last question has no answer for what the view v asked for, or for any value where v is nil. A value that v did not ask for is no failure of its refresh.
func (s *sourceSession) unansweredForLocked(v *sourceView) error {
	if s.askFailed != nil {
		return s.askFailed
	}
	return s.answer.unanswered(s.wantedOf(v))
}

// askNow puts the question, and has the session take its answer. Its caller holds asking.
func (s *sourceSession) askNow(ctx context.Context, target resourcev2.ReadTarget, v *sourceView) (bool, error) {
	// A reader of a part asks for that alone: what another value does is no matter of its page.
	var part resourcev2.QueryScope
	if v != nil && v.part != nil {
		part = v.part.scope
	}
	answer, err := s.coordinator.askSource(ctx, s.pluginID, target, part)
	if !s.lockAdmitted(true, false) {
		return false, nil
	}
	defer s.unlockAdmitted()
	s.answer, s.askFailed = sourceAnswer{}, nil //nolint:exhaustruct // No answer is one.
	if s.closed || s.readBindingRetired || s.ctx != ctx || ctx.Err() != nil {
		return false, nil // It is of another account now. Those who wait ask for themselves.
	}
	if v != nil && s.views[v.id] != v {
		v = nil // Its window is gone, and the answer is for the others.
	}
	s.answer, s.askFailed = answer, err
	unanswered := s.unansweredForLocked(v)
	if unanswered != nil && resourcev2.ErrorCode(unanswered) == scopeCodeUnsupported && s.status.State == sourceStateFailed {
		// A list that was refused, of a plugin that has no such question: to open its source is the only one.
		s.refuseLocked("", nil)
		s.answer, s.askFailed = sourceAnswer{}, nil //nolint:exhaustruct // No answer is one.
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s.confirmLocked(v, part == nil || s.answersFor(nil))
	switch s.answerReaderLocked(v, answer) {
	case answerRefused:
		return true, unanswered
	case answerDivides:
		// What the readers are told before the read has begun answers nothing (refreshViewFor).
		s.undated = !answer.dated
		if err = s.refreshBoundLocked(ctx); err != nil {
			return true, err
		}
		if v != nil {
			v.refreshes++
		}
		return true, unanswered // The refresh did not finish for a value that was not answered.
	case answerChangesNothing:
	}
	return false, unanswered
}

// confirmLocked dates the rows that the last answer confirmed: those of the session, or where the answer is not of the whole list, those of the view v that asked for its part.
func (s *sourceSession) confirmLocked(v *sourceView, whole bool) {
	if s.answer.unanswered(s.answer.values) != nil {
		return
	}
	switch following := s.status.State == sourceStateFollowing; {
	case !s.answer.dated || !following:
	case whole:
		s.confirmed.Store(s.answer.asked.UnixNano())
	case v != nil:
		v.confirmed.Store(s.answer.asked.UnixNano())
	}
}

// askDueLocked says that the source is to be asked for a reader: the session has rows, or reads them now, or was refused, all or a part. Any other is read again in any case, by the refresh itself.
// While the source is read again a press is asked too: the read began before it, and the plugin may serve it from a watch that knows nothing of the right.
func (s *sourceSession) askDueLocked() bool {
	switch {
	case s.closed || s.mode != resourcev2.SourceModeSnapshotAndUpdates || s.object != nil:
		return false
	case len(s.refusals) > 0:
		return true
	case s.status.State == sourceStateFailed:
		return isDenialCode(s.readFailureCode)
	}
	return s.hasSnapshot || s.readsForReaderLocked()
}

// answerReaderLocked is takeAnswerLocked with the mark of the view v counted first where the session is refused: what is told of it carries the mark.
func (s *sourceSession) answerReaderLocked(v *sourceView, answer sourceAnswer) sourceAnswerEffect {
	if v == nil {
		return s.takeAnswerLocked(answer)
	}
	v.refreshes++
	effect := s.takeAnswerLocked(answer)
	if effect != answerRefused {
		v.refreshes--
	}
	return effect
}

// sourceAnswerEffect is what an answer does to a session.
type sourceAnswerEffect uint8

const (
	// answerChangesNothing of what the session reads.
	answerChangesNothing sourceAnswerEffect = iota
	// answerRefused: the session was refused whole.
	answerRefused
	// answerDivides: the session reads another part of its scope, and its caller reads the source again.
	answerDivides
)

// takeAnswerLocked has the session read what the answer leaves of its scope. The caller holds the session's lock with the admission of its readers.
func (s *sourceSession) takeAnswerLocked(answer sourceAnswer) sourceAnswerEffect {
	next := s.refusals.after(answer)
	if len(next) == s.valuesOf(answer.dimension) {
		if !slices.ContainsFunc(answer.values, func(value string) bool { return isRefusal(answer.failures[value]) }) {
			return answerChangesNothing // Nothing of it is new.
		}
		s.refuseLocked(answer.dimension, next)
		s.endStreamLocked()
		s.statusLocked(sourceStateFailed, next[answer.values[0]].err)
		return answerRefused
	}
	if next.same(s.refusals) {
		return answerChangesNothing
	}
	s.refuseLocked(answer.dimension, next)
	s.dropRefusedLocked()
	return answerDivides
}

// valuesOf is how many values the list names of the dimension that it is divided by, and one where it is not.
func (s *sourceSession) valuesOf(dimension string) int {
	if dimension == "" {
		return 1
	}
	return len(*scopeConstraintOf(s.target.Scope, dimension).Values)
}

// refuseLocked has the refusals stand. What the source told of the others is not known of them any more, until it is read again.
func (s *sourceSession) refuseLocked(dimension string, refusals sourceRefusals) {
	s.divided, s.refusals, s.narrowed = dimension, refusals, false
}

// forgetRefusalsLocked is for a session that is bound to another account, connection or catalog: what was refused was refused to the one before.
func (s *sourceSession) forgetRefusalsLocked() {
	s.refuseLocked("", nil)
	s.undated = false
	for _, v := range s.views {
		v.confirmed.Store(0)
	}
}

// refusedValuesLocked are the values of the dimension divided that a reader of the scope asked for and that are refused, in their order.
func (s *sourceSession) refusedValuesLocked(scope resourcev2.QueryScope) []string {
	if len(s.refusals) == 0 || s.divided == "" {
		return nil
	}
	constraint := scopeConstraintOf(scope, s.divided)
	if constraint == nil || constraint.Values == nil {
		constraint = scopeConstraintOf(s.target.Scope, s.divided)
	}
	var refused []string
	for _, value := range *constraint.Values {
		if _, stands := s.refusals[value]; stands {
			refused = append(refused, value)
		}
	}
	return refused
}

// endStreamLocked ends what the source sends. A plugin may serve another stream from the same watch while this one is open.
func (s *sourceSession) endStreamLocked() {
	s.retireAttemptLocked()
	if s.stream != nil {
		s.stream.Close()
		s.stream = nil
	}
}

// dropRefusedLocked takes the rows of the refused values out of the session. The caller reads the source again, which tells the readers what is left.
func (s *sourceSession) dropRefusedLocked() {
	if len(s.refusals) == 0 {
		return
	}
	s.advanceReadLocked()
	lost := func(member sourceMember) bool {
		return slices.ContainsFunc(member.header.reference.Address.Scope, func(entry resourcev2.ScopeEntry) bool {
			_, refused := s.refusals[entry.Value]
			return refused && entry.Dimension == s.divided
		})
	}
	var gone []string
	for key, member := range s.members {
		if !lost(member) {
			continue
		}
		s.memberBytes -= member.size
		s.recordReadUpdateLocked(key, member, s.stale[key], nil, s.provenance, nil)
		s.visualLinkDeltaLocked(true, member, nil)
		member.release()
		delete(s.members, key)
		gone = append(gone, key)
	}
	s.visualDetachKeysLocked(gone)
	for key, member := range s.stale {
		if lost(member) {
			member.release()
			delete(s.stale, key)
		}
	}
	s.updateCount()
	s.notifyReadLocked()
}

// coverageOfLocked is the coverage that a source claims of what it was asked for, as one of all that the session is asked for. The caller holds the session's lock.
func (s *sourceSession) coverageOfLocked(claimed resourcev2.SourceCoverage) resourcev2.SourceCoverage {
	s.narrowed = len(s.refusals) > 0 && claimed.Enumeration == resourcev2.EnumerationExhausted
	if s.narrowed {
		claimed.Enumeration = resourcev2.EnumerationPartial
	}
	return claimed
}

// readTargetLocked is what the session asks its source for: its target without what was refused.
func (s *sourceSession) readTargetLocked() resourcev2.ReadTarget {
	refused := s.refusedValuesLocked(s.target.Scope)
	if len(refused) == 0 {
		return s.target
	}
	left := slices.DeleteFunc(slices.Clone(*scopeConstraintOf(s.target.Scope, s.divided).Values), func(value string) bool { return slices.Contains(refused, value) })
	if len(left) == 0 {
		return s.target // The whole list is refused, and is asked for whole.
	}
	return targetOf(s.target, s.divided, left)
}

// divideRefusalLocked has a list of several values go on with those that may be read, after its source was refused, and reports whether it does so: the refusal is then not told yet.
// The caller holds the session's lock.
func (s *sourceSession) divideRefusalLocked(generation string, refusal error) bool {
	if _, denied := sourceFailureClass(refusal); !denied || s.object != nil || s.mode != resourcev2.SourceModeSnapshotAndUpdates {
		return false
	}
	binding, ok := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
	if !ok {
		return false
	}
	dimension, asked := dividedScope(s.readTargetLocked(), &binding.Descriptor)
	if dimension == "" {
		return false
	}
	// The source refused what it was asked for. Until a value is answered for itself, that is of each.
	standing := maps.Clone(s.refusals)
	if standing == nil {
		standing = make(sourceRefusals, len(asked))
	}
	now := s.coordinator.now()
	for _, value := range asked {
		standing[value] = sourceRefusal{err: refusal, since: now}
	}
	go s.divide(s.ctx, s.target, generation, dimension, standing, refusal)
	return true
}

// divide asks for each value of the target, and has the session read those that may be read. Where the answers leave none or all of them, the refusal of the whole list is told.
func (s *sourceSession) divide(ctx context.Context, target resourcev2.ReadTarget, generation, dimension string, standing sourceRefusals, refusal error) {
	if s.asking.LockContext(ctx) != nil {
		return
	}
	defer s.asking.Unlock()
	// Of all that the list names, so that the answer is one to each refusal that stands.
	answer, err := s.coordinator.askSource(ctx, s.pluginID, target, nil)
	if !s.lockAdmitted(true, false) {
		return
	}
	defer s.unlockAdmitted()
	if !s.receivingLocked(generation) || s.ctx != ctx || ctx.Err() != nil {
		return
	}
	if next := standing.after(answer); err == nil && len(next) > 0 && len(next) < len(answer.values) {
		s.refuseLocked(dimension, next)
		s.dropRefusedLocked()
		if s.refreshBoundLocked(ctx) == nil {
			return
		}
	}
	s.refuseLocked(dimension, standing)
	s.statusLocked(sourceStateFailed, refusal)
}

// refusedScopeLocked is what a reader is told of the refused values, and nil where none that it asked for is.
func (v *sourceView) refusedScopeLocked() *viewdata.RefusedScope {
	refused := v.session.refusedValuesLocked(v.scopeLocked())
	if len(refused) == 0 || isDenialCode(v.session.readFailureCode) {
		return nil // A list that is refused whole says so itself.
	}
	told := refused[:min(len(refused), maxRefusedTold)]
	return &viewdata.RefusedScope{Dimension: v.session.divided, Values: slices.Clone(told), More: len(refused) - len(told)}
}

// scopeLocked is the scope that the reader asked for.
func (v *sourceView) scopeLocked() resourcev2.QueryScope {
	if v.part != nil && v.part.scope != nil {
		return v.part.scope
	}
	return v.session.target.Scope
}

// tellRefusedLocked says in the status what was refused of the reader's own scope. A reader of a part that was not refused is told that its part is whole.
func (v *sourceView) tellRefusedLocked(status *viewdata.HostSourceStatus) {
	status.Refused = v.refusedScopeLocked()
	if status.Refused != nil || !v.session.narrowed || status.Coverage == nil {
		return
	}
	coverage := *status.Coverage
	coverage.Enumeration = resourcev2.EnumerationExhausted
	status.Coverage, status.HeldEnumeration = &coverage, coverage.Enumeration
}

// confirmedAt is when the source last confirmed the rows that the reader has: with those of the session, or those of its own part by themselves.
func (v *sourceView) confirmedAt() time.Time {
	at := v.session.confirmedAt()
	if own := v.confirmed.Load(); own != 0 && own > at.UnixNano() {
		return time.Unix(0, own).UTC()
	}
	return at
}

// toldWholeLocked says that the source told all that it has at the address: of the list, or of its part that was not refused.
func (s *sourceSession) toldWholeLocked(address []resourcev2.ScopeEntry) bool {
	if s.provenance.coverage.Enumeration == resourcev2.EnumerationExhausted {
		return true
	}
	return s.narrowed && !slices.ContainsFunc(address, func(entry resourcev2.ScopeEntry) bool {
		_, refused := s.refusals[entry.Value]
		return refused && entry.Dimension == s.divided
	})
}
