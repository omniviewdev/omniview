package resource

import (
	"context"
	"maps"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// One writer (the source) owns this index. Readers borrow a single position
// under watching, never the map. A nil index is not an empty listing.
type graphCheckObservation struct {
	// Compare the lease by pointer as well as by value: an off/on pair can
	// re-register the same engine ID without replacing the planner.
	lease     *checks.Connection
	attempt   string
	authority string
	positions map[string]graphCheckPosition
}

// A pass stages only immutable inputs, never the session's pin or a body. It
// may publish only after view has checked admission at the end of the read.
type graphCheckFrame struct {
	graphCheckObservation
	source   *ingestSource
	whole    bool
	invalid  bool
	subjects []checks.Subject
	removed  []string
}

// demandChecks wakes the standing local reader. In particular, this is not a
// history relist, a poll, or a refresh of the upstream source. A new subscriber
// whose target was already being followed gets its replay from the feed.
func (s *ingestSource) demandChecks() {
	if !s.typ.checkable() {
		return
	}
	feed, lease := s.conn.ingest.checks.feed, s.conn.checked.Load()
	s.watching.Lock()
	held := s.checked.lease
	s.watching.Unlock()
	if held == nil {
		if lease == nil || !feed.wants(*lease, s.typ.typ) {
			return
		}
	} else if held == lease && feed.population(*lease, s.typ.typ, false) != nil {
		return
	}
	select {
	case s.revisited <- struct{}{}:
	default:
	}
}

// beginChecks runs once per listing or delta, before visiting any rows. No
// watcher means no row projection, key derivation or retained row index.
func (s *ingestSource) beginChecks(snapshot *sourceReadSnapshot, coverage sourceReadCoverage, listing bool) {
	s.pendingChecks = nil
	g := s.conn.ingest.checks
	if g == nil || !s.typ.checkable() || coverage.state != readCoverageComplete || snapshot.state != sourceStateFollowing ||
		(!listing && !s.listedWhole()) {
		return
	}
	target := snapshot.interest.target
	lease := s.conn.checked.Load()
	if lease == nil || lease.Provider != target.Provider || !g.feed.wants(*lease, s.typ.typ) {
		return
	}
	if current, ok := g.current(s.conn, target.Provider); !ok || current != *lease {
		return
	}
	f := new(graphCheckFrame)
	f.source, f.lease, f.authority, f.attempt = s, lease, target.Authority, coverage.attempt
	f.whole = listing || s.checked.lease != lease || s.checked.attempt != f.attempt ||
		s.checked.authority != f.authority || g.feed.population(*lease, s.typ.typ, false) == nil
	if f.whole {
		f.positions = make(map[string]graphCheckPosition, snapshot.rows)
		f.subjects = make([]checks.Subject, 0, snapshot.rows)
	}
	s.pendingChecks = f
}

// On late demand the graph already has a baseline. Read the same pinned
// membership as its delta, not the subset of rows changed by the delta and
// not what history happened to retain. No second native interest is opened.
func (f *graphCheckFrame) bootstrap(ctx context.Context, snapshot *sourceReadSnapshot) {
	// The graph already traversed its delta. Use the pin's charged keys but
	// not another acknowledging traversal: a failed reservation for checks
	// must not invalidate the graph's watermark and force it to relist.
	keys, size, err := snapshot.rangeKeys()
	if err != nil {
		f.invalid = true
		return
	}
	defer snapshot.interest.session.coordinator.readScratch.release(size)
	for _, key := range keys {
		if ctx.Err() != nil {
			f.invalid = true
			return
		}
		row, readErr := snapshot.getMember(key)
		if readErr != nil {
			f.invalid = true
			return
		}
		f.add(row)
		row.member.release()
		if f.invalid {
			return
		}
	}
}

// publishChecks runs outside the native view. The connection barrier keeps a
// retiring source from resetting or writing its successor's partition. Never
// hold watching or a source-session lock over engine evaluation.
func (s *ingestSource) publishChecks(readErr error) {
	f := s.pendingChecks
	s.pendingChecks = nil
	if f == nil && s.checked.positions == nil {
		return
	}
	c := s.conn
	c.checkPass.RLock()
	defer c.checkPass.RUnlock()
	g, typ := c.ingest.checks, s.typ.typ
	var noMember graphCheckPosition
	if readErr != nil || f == nil || f.invalid || !g.feed.wants(*f.lease, typ) || !s.checkCurrent(f.graphCheckObservation, "", noMember) {
		s.dropChecksLocked()
		return
	}
	if f.whole {
		s.dropChecksLocked()
		s.watching.Lock()
		s.checked = f.graphCheckObservation
		s.watching.Unlock()
		g.feed.snapshot(*f.lease, typ, f.subjects)
		if g.feed.population(*f.lease, typ, false) == nil {
			// The last subscriber stopped while the snapshot was in flight.
			s.dropChecksLocked()
			return
		}
		g.policy.refresh(*f.lease, typ)
		return
	}
	badged := f.hadBadge(g)
	s.watching.Lock()
	removed := f.removed[:0]
	for _, address := range f.removed {
		if pos, ok := s.checked.positions[address]; ok {
			removed = append(removed, pos.key)
			delete(s.checked.positions, address)
		}
	}
	maps.Copy(s.checked.positions, f.positions)
	s.watching.Unlock()
	g.feed.remove(*f.lease, typ, removed)
	g.feed.upsert(*f.lease, typ, f.subjects)
	if badged {
		// A badge read between the move and the verdict finds none, and a finding that holds is confirmed with
		// nothing to tell: no transition would ever say the answer that read gave is old.
		g.policy.wake(c.key)
	}
}

// hadBadge says whether a subject that the frame stages again had an open badge at the version it replaces, which is
// read before the positions move to the new one.
func (f *graphCheckFrame) hadBadge(g *graphChecks) bool {
	for address, pos := range f.positions {
		old, held := f.source.checked.positions[address]
		if !held || old.version == pos.version {
			continue
		}
		subject, found := g.feed.lookup(*f.lease, f.source.typ.typ, old.key)
		if found && subject.Version == old.version && g.engine.OpenBadge(f.lease.ID, old.key, subject.Reference, old.version).Count > 0 {
			return true
		}
	}
	return false
}

func (s *ingestSource) dropChecks() {
	if s.checked.positions == nil {
		return
	}
	s.conn.checkPass.RLock()
	defer s.conn.checkPass.RUnlock()
	s.dropChecksLocked()
}

func (s *ingestSource) dropChecksLocked() {
	if s.checked.positions == nil {
		return
	}
	lease := s.checked.lease
	var none graphCheckObservation
	s.watching.Lock()
	s.checked = none
	s.watching.Unlock()
	if s.conn.checked.Load() == lease {
		g := s.conn.ingest.checks
		g.feed.reset(*lease, s.typ.typ)
		g.policy.refresh(*lease, s.typ.typ)
	}
}

// checkCurrent rechecks the route, the registration and the complete native
// listing. On a badge read also require the exact member receipt. A replacement
// or removal can reach the session before the source processes the next delta.
func (s *ingestSource) checkCurrent(o graphCheckObservation, address string, pos graphCheckPosition) bool {
	c := s.conn
	g := c.ingest
	if s.ctx.Err() != nil || c.checked.Load() != o.lease || !s.typ.checkable() || g.stoppedForRoom() || g.clearing(s.env) {
		return false
	}
	revision, registered := s.checkPlan()
	if !registered {
		return false
	}
	s.watching.Lock()
	action := s.observed.action
	listed := s.observed.following && s.observed.whole && len(s.observed.units) != 0
	if address != "" {
		listed = listed && s.checked.positions[address] == pos
	}
	s.watching.Unlock()
	if !listed || action.interest == nil {
		return false
	}
	target := action.interest.target
	if target.Route.Connection != c.key.connection || target.Type != s.typ.typ || target.Provider != o.lease.Provider ||
		target.Authority != o.authority || !o.currentMember(action.interest, address, pos.receipt) {
		return false
	}
	if current, ok := g.checks.current(c, o.lease.Provider); !ok || current != *o.lease {
		return false
	}
	// The same provider can be reached by several plugins and routes. Check
	// the cached binding and authority of this interest only, without discovery.
	ctrl := g.ctrl
	route := target.Route
	ctrl.pluginsMu.RLock()
	defer ctrl.pluginsMu.RUnlock()
	admission, state, ok := ctrl.graphActionStateLocked(s.ctx, c.key, route, o.lease.Provider)
	return ok && admission == action.interest.readAdmission && state.active == action.binding && state.revision == revision &&
		ctrl.authorityCurrentLocked(c.key.pluginID, route, o.lease.Provider, s.typ.typ, o.authority)
}

// A new plan becomes visible before incompatible sources finish stopping.
// Allow a retained source across a catalog revision only on the same terms
// as the planner, in particular never across a new sensitive declaration.
func (s *ingestSource) checkPlan() (string, bool) {
	c := s.conn
	c.mu.Lock()
	registered := !c.outdated && c.sources[s.typ.typ] == s && c.handles[s.typ.typ] == s.env
	revision, types := c.revision, c.plan.types
	c.mu.Unlock()
	if !registered || revision == s.revision {
		return revision, registered
	}
	for i := range types {
		if types[i].typ == s.typ.typ {
			return revision, s.sameAs(types[i], s.env)
		}
	}
	return revision, false
}

func (o graphCheckObservation) currentMember(interest *sourceInterest, address, receipt string) bool {
	session := interest.session
	session.mu.Lock()
	defer session.mu.Unlock()
	if interest.readAccessLocked() != nil || !session.hasSnapshot || session.status.State != sourceStateFollowing ||
		session.status.Coverage == nil || session.readCurrentStale || len(session.stale) != 0 || session.provenance == nil || session.generation != o.attempt ||
		session.provenance.generation != o.attempt || session.provenance.coverage.Enumeration != resourcev2.EnumerationExhausted {
		return false
	}
	if address == "" {
		return true
	}
	member, present := session.members[address]
	return present && session.admissionContext == session.ctx && member.admission == session.admission && member.header.memberRevision == receipt
}

// badge joins an already admitted graph address to this source's subject, not
// to another route that happens to share the durable key. OpenBadge verifies
// the entire reference (including scope and incarnation) and verdict version.
func (g *graphChecks) badge(res graphquery.Resource) checks.Badge {
	var none checks.Badge
	if g == nil || res.Reference == nil || res.Part != nil || res.Handle != "" || res.AddressKey == "" {
		return none
	}
	c := g.ingest.connection(res.PluginID, res.Route.Connection)
	if c == nil {
		return none
	}
	a := res.Reference.Address
	c.mu.Lock()
	s := c.sources[a.Type]
	c.mu.Unlock()
	if s == nil {
		return none
	}
	s.watching.Lock()
	observation := s.checked
	pos, found := observation.positions[res.AddressKey]
	s.watching.Unlock()
	if !found || observation.authority != a.Authority || observation.lease.Provider != a.Provider ||
		c.checked.Load() != observation.lease || !g.policy.enabled(*observation.lease) {
		return none
	}
	subject, ok := g.feed.lookup(*observation.lease, a.Type, pos.key)
	if !ok || subject.Version != pos.version {
		return none
	}
	badge := g.engine.OpenBadge(observation.lease.ID, pos.key, *res.Reference, pos.version)
	if badge.Count == 0 || !s.checkCurrent(observation, res.AddressKey, pos) {
		return none
	}
	return badge
}
