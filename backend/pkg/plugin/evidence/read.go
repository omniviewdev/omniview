package evidence

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
	"github.com/wailsapp/wails/v3/pkg/application"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type readOutcome struct {
	proof         *readProof
	state         State
	page          *Page
	cursor        *continuation
	resetChain    bool
	retireSource  bool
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

func (p *readProof) watch(i int, life context.Context) {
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
		return readOutcome{state: state}
	}
	c := p.call
	b := &c.grant.binding
	q := queryFor(b, r)
	if proto.Size(q) > maxRequest {
		return readOutcome{state: StateResourceLimit}
	}
	var digest [sha256.Size]byte
	if c.prior != nil {
		var ok bool
		digest, ok = queryDigest(q)
		p.service.mu.Lock()
		valid := ok && p.service.cursorCurrentLocked(c.prior) && c.prior.query == digest
		p.service.mu.Unlock()
		if !valid {
			return readOutcome{state: StateResetRequired}
		}
		q.SnapshotId, q.Continuation = c.prior.snapshot, c.prior.native
		if proto.Size(q) > maxRequest {
			return readOutcome{state: StateResourceLimit}
		}
	}
	if state := p.capture(b); state != StateOK {
		return readOutcome{state: state}
	}
	if state := p.checkApprovalTarget(); state != StateOK {
		return readOutcome{state: state}
	}
	if r.Resource != nil {
		if !p.owner.AdmitTarget(c.ctx, r.Resource) {
			return readOutcome{state: StateForbidden}
		}
		p.selected = r.Resource
	}
	source := p.source(b)
	if source == nil || !slices.Contains(source.Modes, mode) {
		return readOutcome{state: StateUnsupported}
	}
	if !withinSource(r, source.MaxRangeSeconds, source.MaxRows) {
		return readOutcome{state: StateResourceLimit}
	}

	describe := &audit.DescribeRequest{
		SupportedMajors: []uint32{audit.Major},
		Profile: &audit.ProfileSelector{SourceId: b.SourceID, ProfileId: b.ProfileID},
	}
	profile, state := p.profile(describe, b, mode)
	if state != StateOK {
		if state == StateRevoked {
			p.service.retireGrant(c.grant)
		}
		return readOutcome{state: state, retireSource: sourceAuthorityLost(state)}
	}
	if !withinSource(r, profile.MaxRangeSeconds, profile.MaxRows) {
		return readOutcome{state: StateResourceLimit}
	}

	if state := p.checkApprovalTarget(); state != StateOK {
		return readOutcome{state: state}
	}
	if state := p.current(true); state != StateOK {
		return readOutcome{state: state}
	}
	page, queryErr := p.provider.Client.Query(c.ctx, q)
	if state := p.current(false); state != StateOK {
		return readOutcome{state: state}
	}
	var out readOutcome
	if queryErr != nil {
		out.state = rpcState(queryErr)
		out.retireSource = sourceAuthorityLost(out.state)
	} else {
		err := audit.ValidatePage(q, page)
		if err == nil && len(page.Continuation) != 0 && c.prior == nil {
			var ok bool
			digest, ok = queryDigest(q)
			if !ok {
				err = audit.ErrInvalidRequest
			}
		}
		if err != nil {
			out.state = rpcState(err)
		} else {
			out = p.project(q, page, min(source.ResourceMatch, profile.ResourceMatch), digest)
		}
	}
	if state := p.current(false); state != StateOK {
		return readOutcome{state: state}
	}
	out.resetChain = c.prior != nil && out.state == StateResetRequired
	// A failure also carries information about the old source. Reconfirm the
	// local scoped receipt before accepting success or a failure from Query.
	latest, state := p.profile(describe, b, mode)
	if c.ctx.Err() != nil {
		return readOutcome{state: p.service.stopped(c)}
	}
	if state != StateOK || !proto.Equal(profile, latest) {
		p.service.retireGrant(c.grant)
		return readOutcome{state: StateRevoked}
	}
	return out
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
		return readOutcome{state: state}
	}
	if p.selected != nil {
		// Recheck the same requested reference, not a row's claimed UID.
		if !p.owner.AdmitTarget(p.call.ctx, p.selected) {
			return readOutcome{state: p.targetRevoked()}
		}
		if state := p.checkApprovalTarget(); state != StateOK {
			return readOutcome{state: state}
		}
		return out
	}
	for _, row := range out.page.Rows {
		if p.call.ctx.Err() != nil {
			return readOutcome{state: p.service.stopped(p.call)}
		}
		if !p.owner.AdmitTarget(p.call.ctx, row.Target) {
			return readOutcome{state: StateInvalidEvidence}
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
	p.watch(0, p.owner.Life)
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
		p.provider.Description == nil || p.provider.Description.Major != audit.Major {
		return StateIncompatible
	}
	p.watch(1, p.provider.Life)
	if p.provider.Generation != b.ProviderGeneration || p.provider.Artifact != b.Artifact || p.provider.Fingerprint != b.Fingerprint {
		p.service.retireGrant(p.call.grant)
		return StateRevoked
	}
	return p.current(false)
}

func (p *readProof) source(b *Binding) *audit.Source {
	for _, source := range p.provider.Description.Sources {
		if source != nil && source.Id == b.SourceID {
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
	if err := audit.ValidateDescription(request, d); err != nil {
		return nil, rpcState(err)
	}
	profile := d.Profile
	if profile.Revision != b.ProfileRevision || !scopeCovers(profile.Scope, b.Scope) ||
		(b.ActorRealm != "" && profile.ActorRealm != b.ActorRealm) {
		return nil, StateRevoked
	}
	if !slices.Contains(profile.Modes, mode) {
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
	for _, row := range page.Rows {
		if p.call.ctx.Err() != nil {
			return readOutcome{state: p.service.stopped(p.call)}
		}
		if !last.precedes(row) || row.Match > match || (row.Match == audit.MatchPrecision_ADDRESS && row.Target.Incarnation != "") ||
			!selectorAllows(q, row, b.ActorRealm) {
			return readOutcome{state: StateInvalidEvidence}
		}
		last = edge{key: row.Key, seconds: row.Time.Seconds, nanos: row.Time.Nanos}
	}
	continuity := b.Epoch.Continuity()
	coverage := page.Coverage
	// A source's snapshot does not attest coverage across owner eras.
	// Keep valid evidence rows but mark the entire admitted interval unknown.
	if continuity != ContinuityUnverified {
		coverage = &audit.Coverage{
			Requested: coverage.Requested,
			Gaps:      []*audit.Gap{{Window: coverage.Requested, Reason: audit.GapReason_UNKNOWN}},
		}
	}
	out := readOutcome{
		state: StateOK,
		page: &Page{
			Rows: page.Rows, Coverage: coverage, Continuity: continuity,
			Provenance: Provenance{
				Route: b.Route, ProviderID: b.ProviderID, ProviderGeneration: b.ProviderGeneration,
				SourceID: b.SourceID, ProfileID: b.ProfileID, Major: q.Major, ReceivedAt: time.Now().UTC(),
			},
		},
	}
	if !completeCoverage(coverage) {
		out.state = StatePartial
	}
	if len(page.Continuation) != 0 {
		out.cursor = &continuation{
			grant: p.call.grant, query: digest,
			last: last, snapshot: page.SnapshotId, native: page.Continuation,
		}
	}
	return out
}

func (s *Service) disclose(out readOutcome) Result {
	p := out.proof
	if state := p.current(true); state != StateOK {
		return Result{State: state}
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
		return Result{State: state}
	}
	if out.retireSource {
		notify = s.retireLocked(p.call.grant)
		return Result{State: out.state}
	}
	if out.resetChain {
		s.dropChainLocked(p.call.prior)
	} else if !s.cursorCurrentLocked(p.call.prior) {
		return Result{State: StateResetRequired}
	}
	if out.cursor != nil {
		out.page.Cursor = s.putCursorLocked(out.cursor, p.call.lives[:])
	}
	return Result{State: out.state, Page: out.page}
}

func sourceAuthorityLost(state State) bool {
	return state == StateNotConfigured || state == StateForbidden || state == StateAuthenticationRequired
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
	default:
		return StateUnavailable
	}
}
