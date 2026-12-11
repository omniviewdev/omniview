package evidence

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
)

type readOutcome struct {
	proof        *readProof
	state        State
	page         *Page
	cursor       *continuation
	resetChain   bool
	retireSource bool
}

func stateOutcome(state State) readOutcome {
	var out readOutcome
	out.state = state
	return out
}

func sourceFailure(state State) readOutcome {
	out := stateOutcome(state)
	out.retireSource = state == StateNotConfigured || state == StateForbidden || state == StateAuthenticationRequired
	return out
}

type readProof struct {
	service  *Service
	call     *readCall
	request  invocation.Request
	window   application.Window
	scope    *invocation.Scope
	target   invocation.Target
	selected *audit.ResourceRef
	owner    OwnerLease
	provider ProviderLease
	stops    [2]func() bool
}

func (p *readProof) watch(life context.Context, i int) {
	s := p.service
	s.mu.Lock()
	p.call.lives[i] = life
	s.mu.Unlock()
	p.stops[i] = context.AfterFunc(life, func() { p.call.cancel(errRevoked) })
}

func (p *readProof) finish() {
	for _, stop := range p.stops {
		if stop != nil {
			stop()
		}
	}
	p.service.finish(p.call)
}

func (p *readProof) current(reauthorize bool) State {
	if state := p.service.stopped(p.call); state != StateOK {
		if state == StateRevoked {
			p.service.retireGrant(p.call.grant)
		}
		return state
	}
	if !p.request.OwnedBy(p.call.ctx) || p.service.options.Realm.ScopeForWindow(p.window) != p.scope ||
		(p.owner.Current != nil && !p.owner.Current()) || (p.provider.Current != nil && !p.provider.Current()) {
		p.service.retireGrant(p.call.grant)
		return StateRevoked
	}
	if reauthorize {
		if _, err := p.service.options.Boundary.Admit(p.call.ctx, ReadOperation, p.target); err != nil {
			if state := p.service.stopped(p.call); state != StateOK {
				return state
			}
			p.service.retireGrant(p.call.grant)
			return StateRevoked
		}
	}
	return p.service.stopped(p.call)
}

func (p *readProof) read(r Request, mode audit.Mode) readOutcome {
	if state := p.current(false); state != StateOK {
		return stateOutcome(state)
	}
	q, digest, state := p.prepareQuery(r)
	if state != StateOK {
		return stateOutcome(state)
	}
	if state = p.capture(&p.call.grant.binding); state != StateOK {
		return stateOutcome(state)
	}
	if state = p.checkApprovalTarget(); state != StateOK {
		return stateOutcome(state)
	}
	if r.Resource != nil {
		if !p.owner.AdmitTarget(p.call.ctx, r.Resource) {
			return stateOutcome(StateForbidden)
		}
		p.selected = r.Resource
	}
	return p.readSource(r, mode, q, digest)
}

func (p *readProof) prepareQuery(r Request) (*audit.QueryRequest, [sha256.Size]byte, State) {
	var empty [sha256.Size]byte
	c := p.call
	q := queryFor(&c.grant.binding, r)
	if proto.Size(q) > maxRequest {
		return nil, empty, StateResourceLimit
	}
	if c.prior == nil {
		return q, empty, StateOK
	}
	digest, ok := queryDigest(q)
	p.service.mu.Lock()
	valid := ok && p.service.cursorCurrentLocked(c.prior) && c.prior.query == digest
	p.service.mu.Unlock()
	if !valid {
		return nil, empty, StateResetRequired
	}
	q.SnapshotId, q.Continuation = c.prior.snapshot, c.prior.native
	if proto.Size(q) > maxRequest {
		return nil, empty, StateResourceLimit
	}
	return q, digest, StateOK
}

func (p *readProof) readSource(r Request, mode audit.Mode, q *audit.QueryRequest, digest [sha256.Size]byte) readOutcome {
	c := p.call
	b := &c.grant.binding
	source := p.source(b)
	if source == nil || !slices.Contains(source.GetModes(), mode) {
		return stateOutcome(StateUnsupported)
	}
	if !withinSource(r, source.GetMaxRangeSeconds(), source.GetMaxRows()) {
		return stateOutcome(StateResourceLimit)
	}

	describe := &audit.DescribeRequest{
		SupportedMajors: []uint32{audit.Major},
		Profile:         &audit.ProfileSelector{SourceId: b.SourceID, ProfileId: b.ProfileID},
	}
	profile, profileState := p.profile(describe, b, mode)
	if profileState != StateOK {
		if profileState == StateRevoked {
			p.service.retireGrant(c.grant)
		}
		return sourceFailure(profileState)
	}
	if !withinSource(r, profile.GetMaxRangeSeconds(), profile.GetMaxRows()) {
		return stateOutcome(StateResourceLimit)
	}
	if state := p.checkApprovalTarget(); state != StateOK {
		return stateOutcome(state)
	}
	if state := p.current(true); state != StateOK {
		return stateOutcome(state)
	}

	page, queryErr := p.provider.Client.Query(c.ctx, q)
	if state := p.current(false); state != StateOK {
		return stateOutcome(state)
	}
	out := p.queryOutcome(q, page, queryErr, min(source.GetResourceMatch(), profile.GetResourceMatch()), digest)
	if state := p.current(false); state != StateOK {
		return stateOutcome(state)
	}
	out.resetChain = c.prior != nil && out.state == StateResetRequired
	// A failure also carries information about the old source. Reconfirm the
	// local scoped receipt before accepting success or a failure from Query.
	latest, latestState := p.profile(describe, b, mode)
	if c.ctx.Err() != nil {
		return stateOutcome(p.service.stopped(c))
	}
	if latestState != StateOK || !proto.Equal(profile, latest) {
		p.service.retireGrant(c.grant)
		return stateOutcome(StateRevoked)
	}
	return out
}

func (p *readProof) queryOutcome(q *audit.QueryRequest, page *audit.Page, err error, match audit.MatchPrecision, digest [sha256.Size]byte) readOutcome {
	if err != nil {
		return sourceFailure(rpcState(err))
	}
	if validationErr := audit.ValidatePage(q, page); validationErr != nil {
		return stateOutcome(rpcState(validationErr))
	}
	if len(page.GetContinuation()) != 0 && p.call.prior == nil {
		checksum, ok := queryDigest(q)
		if !ok {
			return stateOutcome(StateInvalidRequest)
		}
		digest = checksum
	}
	return p.project(q, page, match, digest)
}

func (p *readProof) targetRevoked() State {
	if state := p.service.stopped(p.call); state != StateOK {
		return state
	}
	p.service.retireGrant(p.call.grant)
	return StateRevoked
}

func (p *readProof) checkApprovalTarget() State {
	if guard := p.call.grant.binding.GuardApprovedTarget; guard != nil && !guard(p.call.ctx) {
		return p.targetRevoked()
	}
	return StateOK
}

// Keep target proof work in the bounded worker, just before handoff. Local
// window, grant and lease checks still fence publication on the caller side.
func (p *readProof) checkDelivery(out readOutcome) readOutcome {
	if p.selected == nil && (out.page == nil || len(out.page.Rows) == 0) {
		return out
	}
	if state := p.current(false); state != StateOK {
		return stateOutcome(state)
	}
	if p.selected != nil {
		// Recheck the same requested reference, not a row's claimed UID.
		if !p.owner.AdmitTarget(p.call.ctx, p.selected) {
			return stateOutcome(p.targetRevoked())
		}
		if state := p.checkApprovalTarget(); state != StateOK {
			return stateOutcome(state)
		}
		return out
	}
	for _, row := range out.page.Rows {
		if p.call.ctx.Err() != nil {
			return stateOutcome(p.service.stopped(p.call))
		}
		if !p.owner.AdmitTarget(p.call.ctx, row.GetTarget()) {
			return stateOutcome(StateInvalidEvidence)
		}
	}
	return out
}

func queryDigest(q *audit.QueryRequest) ([sha256.Size]byte, bool) {
	base, err := proto.MarshalOptions{Deterministic: true}.Marshal(q)
	if err != nil {
		return [sha256.Size]byte{}, false
	}
	return sha256.Sum256(base), true
}

func (p *readProof) capture(b *Binding) State {
	var err error
	p.owner, err = p.service.options.ResolveOwner(p.call.ctx, b.Route)
	if err != nil || p.owner.Life == nil || p.owner.Current == nil || p.owner.AdmitTarget == nil {
		return StateUnavailable
	}
	p.watch(p.owner.Life, 0)
	if p.owner.Revision != b.OwnerRevision {
		p.service.retireGrant(p.call.grant)
		return StateRevoked
	}
	if state := p.current(false); state != StateOK {
		return state
	}
	p.provider, err = p.service.options.ResolveProvider(b.ProviderID)
	if err != nil {
		return rpcState(err)
	}
	if p.provider.Client == nil || p.provider.Life == nil || p.provider.Current == nil ||
		p.provider.Description == nil || p.provider.Description.GetMajor() != audit.Major {
		return StateIncompatible
	}
	p.watch(p.provider.Life, 1)
	if p.provider.Generation != b.ProviderGeneration || p.provider.Artifact != b.Artifact || p.provider.Fingerprint != b.Fingerprint {
		p.service.retireGrant(p.call.grant)
		return StateRevoked
	}
	return p.current(false)
}

func (p *readProof) source(b *Binding) *audit.Source {
	for _, source := range p.provider.Description.GetSources() {
		if source != nil && source.GetId() == b.SourceID {
			return source
		}
	}
	return nil
}

func (p *readProof) profile(request *audit.DescribeRequest, b *Binding, mode audit.Mode) (*audit.ProfileReceipt, State) {
	d, err := p.provider.Client.Describe(p.call.ctx, request)
	if err != nil {
		return nil, rpcState(err)
	}
	if validationErr := audit.ValidateDescription(request, d); validationErr != nil {
		return nil, rpcState(validationErr)
	}
	profile := d.GetProfile()
	if profile.GetRevision() != b.ProfileRevision || !scopeCovers(profile.GetScope(), b.Scope) ||
		(b.ActorRealm != "" && profile.GetActorRealm() != b.ActorRealm) {
		return nil, StateRevoked
	}
	if !slices.Contains(profile.GetModes(), mode) {
		return nil, StateUnsupported
	}
	return profile, StateOK
}

func (p *readProof) project(q *audit.QueryRequest, page *audit.Page, match audit.MatchPrecision, digest [sha256.Size]byte) readOutcome {
	b := &p.call.grant.binding
	var last edge
	if p.call.prior != nil {
		last = p.call.prior.last
	}
	for _, row := range page.GetRows() {
		if p.call.ctx.Err() != nil {
			return stateOutcome(p.service.stopped(p.call))
		}
		if !last.precedes(row) || row.GetMatch() > match ||
			(row.GetMatch() == audit.MatchPrecision_ADDRESS && row.GetTarget().GetIncarnation() != "") ||
			!selectorAllows(q, row, b.ActorRealm) {
			return stateOutcome(StateInvalidEvidence)
		}
		last = edge{key: row.GetKey(), seconds: row.GetTime().GetSeconds(), nanos: row.GetTime().GetNanos()}
	}
	continuity := b.Epoch.Continuity()
	coverage := page.GetCoverage()
	// A source's snapshot does not attest coverage across owner eras.
	// Keep valid evidence rows but mark the entire admitted interval unknown.
	if continuity != ContinuityUnverified {
		coverage = &audit.Coverage{
			Requested: coverage.GetRequested(),
			Attested:  nil,
			Gaps:      []*audit.Gap{{Window: coverage.GetRequested(), Reason: audit.GapReason_UNKNOWN}},
			Watermark: nil,
		}
	}
	out := stateOutcome(StateOK)
	out.page = &Page{
		Rows: page.GetRows(), Coverage: coverage, Continuity: continuity, Cursor: "",
		Provenance: Provenance{
			Route: b.Route, ProviderID: b.ProviderID, ProviderGeneration: b.ProviderGeneration,
			SourceID: b.SourceID, ProfileID: b.ProfileID, Major: q.GetMajor(), ReceivedAt: time.Now().UTC(),
		},
	}
	if !completeCoverage(coverage) {
		out.state = StatePartial
	}
	if len(page.GetContinuation()) != 0 {
		out.cursor = &continuation{
			grant: p.call.grant, query: digest,
			last: last, snapshot: page.GetSnapshotId(), native: page.GetContinuation(),
			token: "", expiry: time.Time{}, order: 0, timer: nil, stop: [2]func() bool{},
		}
	}
	return out
}

func (s *Service) disclose(out readOutcome) Result {
	p := out.proof
	if state := p.current(true); state != StateOK {
		return stateResult(state)
	}
	// Commit publication and continuation ownership together against native
	// revocation. Never hold this lock across an owner/provider/realm callback.
	s.mu.Lock()
	var notify func()
	defer func() {
		s.mu.Unlock()
		if notify != nil {
			notify()
		}
	}()
	if state := s.stoppedLocked(p.call); state != StateOK {
		return stateResult(state)
	}
	if out.retireSource {
		notify = s.retireLocked(p.call.grant)
		return stateResult(out.state)
	}
	if out.resetChain {
		s.dropChainLocked(p.call.prior)
	} else if !s.cursorCurrentLocked(p.call.prior) {
		return stateResult(StateResetRequired)
	}
	if out.cursor != nil {
		out.page.Cursor = s.putCursorLocked(out.cursor, p.call.lives[:])
	}
	return Result{State: out.state, Page: out.page}
}

func rpcState(err error) State {
	switch {
	case errors.Is(err, audit.ErrUnsupported):
		return StateUnsupported
	case errors.Is(err, audit.ErrRateLimited):
		return StateRateLimited
	case errors.Is(err, context.Canceled):
		return StateCanceled
	case errors.Is(err, context.DeadlineExceeded):
		return StateTimeout
	}
	switch status.Code(err) {
	case codes.Unimplemented:
		return StateIncompatible
	case codes.NotFound:
		return StateNotConfigured
	case codes.PermissionDenied:
		return StateForbidden
	case codes.FailedPrecondition:
		return StateResetRequired
	case codes.InvalidArgument:
		return StateInvalidRequest
	case codes.ResourceExhausted:
		return StateResourceLimit
	case codes.DataLoss:
		return StateInvalidEvidence
	case codes.Unauthenticated:
		return StateAuthenticationRequired
	case codes.Canceled:
		return StateCanceled
	case codes.DeadlineExceeded:
		return StateTimeout
	case codes.OK, codes.Unknown, codes.AlreadyExists, codes.Aborted, codes.OutOfRange, codes.Internal, codes.Unavailable:
		fallthrough
	default:
		return StateUnavailable
	}
}
