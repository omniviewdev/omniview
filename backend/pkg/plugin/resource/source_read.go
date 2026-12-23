package resource

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	maxSourceReadViews        = 64
	maxSourceReadScratchBytes = 32 << 20
	sourceReadKeyBytes        = 16 // One string handle. The admission ledger owns the backing string.
	sourceReadUnavailableCode = "UNAVAILABLE"
)

var (
	errSourceReadClosed        = sourceReadError{code: "CANCELLED", detail: "Source interest closed.", kind: nil}
	errSourceReadLimit         = sourceReadError{code: scopeCodeResourceLimit, detail: "Source read capacity exceeded.", kind: nil}
	errSourceReadDenied        = sourceReadError{code: errorCodeForbidden, detail: "Source read access retired.", kind: nil}
	errSourceReadResetRequired = sourceReadError{code: scopeCodeResetRequired, detail: "Source read requires a new baseline.", kind: nil}
	errSourceReadTransition    = sourceReadError{code: scopeCodeResetRequired, detail: "Source read binding retired.", kind: errSourceReadResetRequired}
	errSourceReadInvalid       = sourceReadError{code: scopeCodeInvalidRequest, detail: "Invalid source read.", kind: nil}
	errSourceReadUnsupported   = sourceReadError{code: scopeCodeUnsupported, detail: "Source read unsupported.", kind: nil}
	errSourceReadUnavailable   = sourceReadError{code: sourceReadUnavailableCode, detail: "Source read unavailable.", kind: nil}
)

// Classification is immutable. errors.As returns a fresh domain error, never
// the stored status error or the provider's (possibly private) diagnostics.
type sourceReadError struct {
	code, detail string
	kind         error
}

func (e sourceReadError) Error() string { return e.detail }
func (e sourceReadError) Unwrap() error { return e.kind }
func (e sourceReadError) As(target any) bool {
	switch v := target.(type) {
	case **resourcev2.ResourceOperationError:
		*v = &resourcev2.ResourceOperationError{Code: e.code, Message: e.detail, Err: nil, Title: "", Suggestions: nil}
	case **apperror.AppError:
		*v = apperror.ForResource(resourcev2.NewError(e.code, e.detail), "")
	default:
		return false
	}
	return true
}

func sourceReadFailure(code string) error {
	var kind error
	switch code {
	case scopeCodeInvalidRequest, "INVALID_INPUT", "FILTER_UNKNOWN_FIELD", "FILTER_INVALID_OPERATOR":
		kind = errSourceReadInvalid
	case scopeCodeUnsupported:
		kind = errSourceReadUnsupported
	case errorCodeForbidden, errorCodeDenied, unauthorizedCode, "GRANT_DENIED", "DELEGATION_NOT_ACTIVE":
		kind = errSourceReadDenied
	case scopeCodeResourceLimit:
		kind = errSourceReadLimit
	case scopeCodeResetRequired:
		kind = errSourceReadResetRequired
	case sourceReadUnavailableCode, "CONNECTION_ERROR", "CONNECTION_NOT_STARTED", "OWNER_UNAVAILABLE", "PROVIDER_ERROR", "INTERNAL":
		kind = errSourceReadUnavailable
	}
	return sourceReadError{code: code, detail: "Source session failed.", kind: kind}
}

func sourceReadFailureCode(err error) string {
	var classified *resourcev2.ResourceOperationError
	if errors.As(err, &classified) && classified != nil && resourcev2.IsErrorCode(classified.Code) {
		return classified.Code
	}
	return apperror.ForResource(err, "").Code
}

type sourceReadWatermark struct {
	epoch    string
	revision uint64
}

type sourceReadCoverage struct {
	state, consistency, continuity string
	attempt                        string
	limitations                    []string
}

type sourceReadFreshness struct {
	mode                      string
	observedAt, lastRefreshAt time.Time
	synchronized              bool
}

type sourceReadProvenance struct {
	sourceProvenanceIdentity
	sourceRevision *string
}

type sourceReadRow struct {
	addressKey  string
	observation resourcev2.SourceObservation
	provenance  sourceReadProvenance
	stale       bool
}

// Trusted native readers can inspect immutable handles before materialization.
// Consumer-facing rows materialize just one owned observation.
type sourceReadMember struct {
	member sourceMember
	stale  bool
}

func (s *sourceSession) readMemberLocked(key string) sourceReadMember {
	if member, ok := s.members[key]; ok {
		return sourceReadMember{member: member, stale: s.readCurrentStale}
	}
	member := s.stale[key]
	return sourceReadMember{member: member, stale: member.header != nil}
}

func (r sourceReadMember) provenance() sourceReadProvenance {
	var p sourceReadProvenance
	p.sourceRevision = r.member.header.sourceRevision
	if r.member.ref != nil && r.member.ref.provenance != nil {
		p.sourceProvenanceIdentity = r.member.ref.provenance.sourceProvenanceIdentity
	}
	return p
}

type sourceInterestRead struct {
	notify   chan struct{}
	end      error
	baseline sourceReadWatermark
	dirty    sourceReadDirty
	active   *sourceReadSnapshot
}

// sourceReads is what reads of the sessions may hold at once: the reads that are under way, what they borrow, and what changed between one and the next.
type sourceReads struct {
	views             atomic.Int32
	metadata, scratch sourceMemberLedger
}

func (i *sourceInterest) reads() *sourceReads {
	if i.background {
		return &i.session.coordinator.backgroundReads
	}
	return &i.session.coordinator.pageReads
}

// Native subscriptions use the existing interest reservation and source. A
// renderer interest need not allocate native notification or dirty state.
func (sc *sourceCoordinator) attachReadInterest(interest *sourceInterest) error {
	s := interest.session
	s.mu.Lock()
	defer s.mu.Unlock()
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.ctrl.pluginsMu.RLock()
	defer sc.ctrl.pluginsMu.RUnlock()
	if err := interest.readAdmissionLocked(); err != nil {
		return err
	}
	if interest.read != nil {
		return nil
	}
	if sourceStatusDenied(&s.status) {
		return sourceReadFailure(s.readFailureCode)
	}
	if s.readBindingRetired {
		return errSourceReadTransition
	}
	if s.readEpoch == "" {
		s.readEpoch = uuid.NewString()
	}
	interest.read = new(sourceInterestRead)
	interest.read.notify = make(chan struct{}, 1)
	sc.retainReadRoute(interest.readAdmission)
	if s.readers == nil {
		s.readers = make(map[*sourceInterest]struct{})
	}
	s.readers[interest] = struct{}{}
	return nil
}

func (i *sourceInterest) changes() <-chan struct{} {
	i.session.mu.Lock()
	defer i.session.mu.Unlock()
	return i.read.notify
}

// Check both the original admission and the current session. The renderer
// bridge may follow a rebind; an old native interest never follows it.
func (i *sourceInterest) readAccessLocked() error {
	sc := i.session.coordinator
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.ctrl.pluginsMu.RLock()
	defer sc.ctrl.pluginsMu.RUnlock()
	return i.readAdmissionLocked()
}

// Caller holds the session, coordinator and plugin generation fences.
func (i *sourceInterest) readAdmissionLocked() error {
	s, admission := i.session, i.readAdmission
	sc := s.coordinator
	if i.refused {
		return errSourceReadDenied
	}
	if i.closed {
		return errSourceReadClosed
	}
	if i.read != nil && i.read.end != nil {
		return i.read.end
	}
	c := sc.ctrl
	if err := c.sourceReadRetirementLocked(s.pluginID, admission); err != nil {
		return err
	}
	if s.closed || sc.sessions[s.key] != s || captureCatalogAdmission(s.ctx, s.pluginGeneration) != admission {
		return errSourceReadTransition
	}
	return c.currentGenerationLocked(s.ctx, s.pluginID, s.pluginGeneration)
}

func (c *controller) sourceReadRetirementLocked(pluginID string, admission catalogAdmission) error {
	g, epoch := admission.generation, admission.epoch
	if g != nil && c.plugins[pluginID] == g && g.provider != nil && g.ctx.Err() == nil && epoch.Epoch == g.sourceEpoch[epoch.Connection] {
		return nil
	}
	sc := c.sources
	sc.readRouteMu.Lock()
	defer sc.readRouteMu.Unlock()
	if witness := sc.readRoutes[admission]; witness != nil && witness.end != nil {
		return witness.end
	}
	return errSourceReadTransition
}

// Keep only live admissions. A route change stamps the exact epoch before
// advancing it, so delayed cleanup cannot replace its retirement reason.
type sourceReadRoute struct {
	interests int
	end       error
}

// Caller holds pluginsMu (read or write).
func (sc *sourceCoordinator) retainReadRoute(admission catalogAdmission) {
	sc.readRouteMu.Lock()
	defer sc.readRouteMu.Unlock()
	if sc.readRoutes == nil {
		sc.readRoutes = make(map[catalogAdmission]*sourceReadRoute)
	}
	witness := sc.readRoutes[admission]
	if witness == nil {
		witness = new(sourceReadRoute)
		sc.readRoutes[admission] = witness
	}
	witness.interests++
}

// Caller holds pluginsMu for writing, before advancing this epoch.
func (sc *sourceCoordinator) retireReadRoute(admission catalogAdmission, err error) {
	sc.readRouteMu.Lock()
	defer sc.readRouteMu.Unlock()
	if witness := sc.readRoutes[admission]; witness != nil && witness.end == nil {
		witness.end = err
	}
}

func (sc *sourceCoordinator) releaseReadRoute(admission catalogAdmission) {
	sc.readRouteMu.Lock()
	defer sc.readRouteMu.Unlock()
	witness := sc.readRoutes[admission]
	witness.interests--
	if witness.interests == 0 {
		delete(sc.readRoutes, admission)
	}
}

// The pin starts in constant time. Writes preserve only the first preimage
// for a key touched after this revision. All pin fields are guarded by s.mu.
type sourceReadSnapshot struct {
	interest        *sourceInterest
	ctx             context.Context
	watermark       sourceReadWatermark
	state           string
	failureCode     string
	fresh           sourceReadFreshness
	continuity      string
	coverageRef     *sourceMemberProvenance
	undo            map[string]sourceReadMember
	undoBytes       int
	rows            int
	dirty           sourceReadDirty
	baseline        sourceReadWatermark
	end             error
	traversalFailed bool
	acknowledge     bool
}

func (i *sourceInterest) view(ctx context.Context, consume func(*sourceReadSnapshot) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	request, admitted := invocation.FromContext(i.ctx)
	if !admitted || !request.OwnedBy(ctx) {
		return errSourceReadDenied
	}
	if expected, ok := ctx.Value(sourceEpochKey{}).(sourceEpochSnapshot); ok && expected != i.readAdmission.epoch {
		return errSourceReadTransition
	}
	if observed, ok := ctx.Value(observationKey{}).(Observation); ok && observed.admission != i.readAdmission {
		return errSourceReadTransition
	}
	x, err := i.beginRead(ctx)
	if err != nil {
		return err
	}
	returned := false
	defer func() {
		if !returned {
			_ = x.finish(false)
		}
	}()
	err = consume(x)
	returned = true
	end := x.finish(err == nil)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	return end
}

func (i *sourceInterest) beginRead(ctx context.Context) (*sourceReadSnapshot, error) {
	s := i.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := i.readAccessLocked(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if i.read == nil {
		return nil, errSourceReadInvalid
	}
	if i.read.active != nil {
		return nil, errSourceReadLimit
	}
	if reads := i.reads(); reads.views.Add(1) > maxSourceReadViews {
		reads.views.Add(-1)
		return nil, sourceAdmissionError{"read_views", apperror.Busy(errSourceReadLimit)}
	}
	x := new(sourceReadSnapshot)
	x.interest, x.ctx, x.watermark = i, ctx, s.readWatermarkLocked()
	x.state, x.continuity, x.failureCode = s.status.State, s.status.Continuity, s.readFailureCode
	x.fresh = sourceReadFreshness{
		mode:          s.mode,
		observedAt:    s.readObservedAt,
		lastRefreshAt: s.readLastRefreshAt,
		synchronized:  s.hasSnapshot && (s.status.State == sourceStateFollowing || s.status.State == sourceStateFinished),
	}
	x.rows, x.dirty, x.baseline = len(s.members)+len(s.stale), i.read.dirty, i.read.baseline
	if s.status.Coverage != nil {
		x.coverageRef = s.provenance.retain()
	}
	if x.state == sourceStateResetRequired {
		x.failureCode = scopeCodeResetRequired
	}
	i.read.dirty = sourceReadDirty{entries: nil, bytes: 0, resetAt: 0}
	i.read.active = x
	return x, nil
}

func (s *sourceSession) readWatermarkLocked() sourceReadWatermark {
	return sourceReadWatermark{epoch: s.readEpoch, revision: s.graphRevision}
}

func (x *sourceReadSnapshot) revision() sourceReadWatermark  { return x.watermark }
func (x *sourceReadSnapshot) freshness() sourceReadFreshness { return x.fresh }

func (x *sourceReadSnapshot) coverage() sourceReadCoverage {
	s := x.interest.session
	s.mu.Lock()
	defer s.mu.Unlock()
	c := sourceReadCoverage{state: resourcev2.EnumerationUnknown, consistency: resourcev2.ConsistencyUnknown, continuity: x.continuity, limitations: nil}
	if x.coverageRef != nil && x.checkLocked() == nil {
		coverage := x.coverageRef.coverage
		switch coverage.Enumeration {
		case resourcev2.EnumerationExhausted:
			c.state = readCoverageComplete
		case resourcev2.EnumerationPartial:
			c.state = readCoveragePartial
		}
		c.consistency = coverage.Consistency
		c.attempt = x.coverageRef.generation
		c.limitations = slices.Clone(coverage.Limitations)
	}
	return c
}

func (x *sourceReadSnapshot) err() error {
	s := x.interest.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := x.checkLocked(); err != nil {
		return err
	}
	if x.failureCode != "" {
		return sourceReadFailure(x.failureCode)
	}
	return nil
}

func (x *sourceReadSnapshot) checkLocked() error {
	if err := x.ctx.Err(); err != nil {
		return err
	}
	if x.end != nil {
		return x.end
	}
	return x.interest.readAccessLocked()
}

func (x *sourceReadSnapshot) getMember(key string) (sourceReadMember, error) {
	s := x.interest.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := x.checkLocked(); err != nil {
		return sourceReadMember{}, err
	}
	row, saved := x.undo[key]
	if !saved {
		row = s.readMemberLocked(key)
	}
	row.member.retain()
	return row, nil
}

func (x *sourceReadSnapshot) get(key string) (sourceReadRow, bool, error) {
	row, err := x.getMember(key)
	if err != nil || row.member.header == nil {
		return sourceReadRow{}, false, err
	}
	defer row.member.release()
	result, err := x.materialize(row)
	return result, err == nil, err
}

func (x *sourceReadSnapshot) materialize(row sourceReadMember) (sourceReadRow, error) {
	m := row.member
	s := x.interest.session
	if !s.viewTransientLedger.reserve(m.transient) {
		return sourceReadRow{}, errSourceReadLimit
	}
	defer s.viewTransientLedger.release(m.transient)
	observation, err := materializeSourceMember(m)
	if err != nil {
		return sourceReadRow{}, err
	}
	p := row.provenance()
	p.sourceRevision = observation.Record.SourceRevision
	s.mu.Lock()
	err = x.checkLocked()
	s.mu.Unlock()
	if err != nil {
		return sourceReadRow{}, err
	}
	return sourceReadRow{addressKey: m.header.key, observation: observation, provenance: p, stale: row.stale}, nil
}

func (x *sourceReadSnapshot) rangeRows(ctx context.Context, visit func(sourceReadRow) error) error {
	return x.visitKeys(ctx, func(key string) error {
		row, _, err := x.get(key)
		if err != nil {
			return err
		}
		return visit(row)
	})
}

// Trusted graph code can retain selected immutable handles under its own
// charge. No visitor runs with a source or coordinator lock held.
func (x *sourceReadSnapshot) rangeMembers(ctx context.Context, visit func(sourceReadMember) error) error {
	return x.visitKeys(ctx, func(key string) error { return x.visitMember(key, visit) })
}

func (x *sourceReadSnapshot) visitKeys(ctx context.Context, visit func(string) error) error {
	completed := false
	defer func() { x.traversed(completed) }()
	if err := ctx.Err(); err != nil {
		return err
	}
	keys, size, err := x.rangeKeys()
	if err != nil {
		return err
	}
	defer x.interest.reads().scratch.release(size)
	for _, key := range keys {
		if cancelErr := ctx.Err(); cancelErr != nil {
			return cancelErr
		}
		if visitErr := visit(key); visitErr != nil {
			return visitErr
		}
	}
	if cancelErr := ctx.Err(); cancelErr != nil {
		return cancelErr
	}
	completed = true
	return nil
}

func (x *sourceReadSnapshot) visitMember(key string, visit func(sourceReadMember) error) error {
	row, err := x.getMember(key)
	if err != nil {
		return err
	}
	defer row.member.release()
	return visit(row)
}

func (x *sourceReadSnapshot) rangeKeys() ([]string, int, error) {
	s := x.interest.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := x.checkLocked(); err != nil {
		return nil, 0, err
	}
	if x.rows == 0 {
		return nil, 0, nil
	}
	// Precharge slice storage, then its borrowed keys before yielding.
	// Even after a pin is retired, a blocked traversal owns this vector.
	size := x.rows * sourceReadKeyBytes
	if !x.interest.reads().scratch.reserveLimit(size, maxSourceReadScratchBytes) {
		return nil, 0, apperror.Busy(errSourceReadLimit)
	}
	keys := make([]string, 0, x.rows)
	backingBytes := 0
	for key := range s.members {
		if _, changed := x.undo[key]; !changed {
			keys = append(keys, key)
			backingBytes += len(key)
		}
	}
	for key := range s.stale {
		if _, changed := x.undo[key]; !changed {
			keys = append(keys, key)
			backingBytes += len(key)
		}
	}
	for key, row := range x.undo {
		if row.member.header != nil {
			keys = append(keys, key)
			backingBytes += len(key)
		}
	}
	if !x.interest.reads().scratch.reserveLimit(backingBytes, maxSourceReadScratchBytes) {
		x.interest.reads().scratch.release(size)
		return nil, 0, apperror.Busy(errSourceReadLimit)
	}
	return keys, size + backingBytes, nil
}

func (x *sourceReadSnapshot) traversed(completed bool) {
	s := x.interest.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if completed {
		x.acknowledge = true
	} else {
		x.traversalFailed = true
	}
}

func (x *sourceReadSnapshot) finish(success bool) error {
	i := x.interest
	s := i.session
	s.mu.Lock()
	defer s.mu.Unlock()
	sc := s.coordinator
	sc.mu.Lock()
	sc.ctrl.pluginsMu.RLock()
	end := x.ctx.Err()
	if end == nil {
		end = x.end
	}
	if end == nil {
		end = i.readAdmissionLocked()
	}
	state := i.read
	ack := success && end == nil && !x.traversalFailed && x.acknowledge
	if ack {
		state.baseline = x.watermark
		if x.watermark == s.readWatermarkLocked() {
			select {
			case <-state.notify:
			default:
			}
		}
	}
	sc.ctrl.pluginsMu.RUnlock()
	sc.mu.Unlock()
	if !ack && state.end == nil {
		if state.baseline.epoch == "" {
			state.dirty.release(&i.reads().metadata)
		} else {
			state.dirty = x.dirty.merge(&state.dirty, &i.reads().metadata, s.graphRevision)
			x.dirty = sourceReadDirty{entries: nil, bytes: 0, resetAt: 0}
		}
	}
	x.dirty.release(&i.reads().metadata)
	x.releasePreimagesLocked()
	x.end = errSourceReadClosed
	state.active = nil
	i.reads().views.Add(-1)
	return end
}

func (s *sourceSession) endReadInterestLocked(i *sourceInterest, err error) {
	state := i.read
	if state == nil || state.end != nil {
		return
	}
	state.end = err
	s.coordinator.releaseReadRoute(i.readAdmission)
	state.dirty.release(&i.reads().metadata)
	if x := state.active; x != nil {
		x.end = err
		x.dirty.release(&i.reads().metadata)
		x.releasePreimagesLocked()
	}
	delete(s.readers, i)
	if len(s.readers) == 0 {
		s.readers = nil
	}
	close(state.notify)
}

func (s *sourceSession) endReadEpochLocked(err error) {
	for interest := range s.readers {
		s.endReadInterestLocked(interest, err)
	}
	s.readEpoch = ""
	s.graphRevision = 0
	s.readCurrentStale = false
	s.readObservedAt, s.readLastRefreshAt = time.Time{}, time.Time{}
}

func (i *sourceInterest) readEnd() error {
	s := i.session
	s.mu.Lock()
	defer s.mu.Unlock()
	return i.readAccessLocked()
}
