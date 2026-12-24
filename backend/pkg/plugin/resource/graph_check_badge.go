package resource

import (
	"context"
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// badge joins an admitted graph address to the subject published for it, not to
// another route that happens to share the durable key. OpenBadge verifies the
// entire reference (including scope and incarnation) and verdict version.
func (h *CheckHost) badge(res graphquery.Resource) checks.Badge {
	var none checks.Badge
	if h == nil || res.Reference == nil || res.Part != nil || res.Handle != "" || res.AddressKey == "" {
		return none
	}
	key := ingestConnectionKey{pluginID: res.PluginID, connection: res.Route.Connection}
	if !h.enabled(key) {
		return none
	}
	a := res.Reference.Address
	f, observed := h.follower(key, a.Type)
	if f == nil || observed.Provider != a.Provider {
		return none
	}
	// A publication that ends while the badge is read has woken nobody for what is withheld here: it is read again, and
	// no more often than this, since the mark that the last read leaves has the next publication wake.
	for range badgeReads {
		f.mu.Lock()
		row, found := f.rows[res.AddressKey]
		attempt, interest, published := f.attempt, f.interest, f.published
		f.mu.Unlock()
		if !found || interest == nil || interest.target.Authority != a.Authority {
			return none
		}
		subject, ok := h.feed.lookup(observed, a.Type, row.subject.Key)
		if !ok || subject.Version != row.subject.Version {
			return none
		}
		badge := h.engine.OpenBadge(observed.ID, row.subject.Key, *res.Reference, row.subject.Version)
		if badge.Count == 0 {
			return none
		}
		// A replacement or removal can reach the session before the follower reads it, and what narrowed the connection
		// ends the follower before anything else.
		if currentCheckMember(interest, attempt, res.AddressKey, row.receipt) && f.stands() {
			return badge
		}
		if !f.stands() || !f.hide(published) {
			return none
		}
	}
	// A publication ended during every read: the one that follows wakes.
	f.mu.Lock()
	f.hidden = true
	f.mu.Unlock()
	return none
}

const badgeReads = 3

// hide marks that a badge was withheld, for the publication that follows to wake for. It reports true, without the mark,
// when one has ended since published was read.
func (f *checkFollower) hide(published uint64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.published != published {
		return true
	}
	f.hidden = true
	return false
}

// follower returns the follower that the table of a connection holds for a type, and the connection it reads for.
func (h *CheckHost) follower(key ingestConnectionKey, typ string) (*checkFollower, checks.Connection) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.liveLocked(key)
	if c == nil || c.table[typ] == nil || c.table[typ].follower == nil {
		return nil, checks.Connection{ID: "", Provider: ""}
	}
	f := c.table[typ].follower
	return f, f.connection
}

// currentCheckMember says the session still lists the member as it was published, from the listing it was published of.
// Of a listing that was partial, the members that it names are listed, and the ones it left from an earlier one are not.
func currentCheckMember(interest *sourceInterest, attempt, address, receipt string) bool {
	session := interest.session
	session.mu.Lock()
	defer session.mu.Unlock()
	if interest.readAccessLocked() != nil || !session.hasSnapshot || session.status.State != sourceStateFollowing ||
		session.status.Coverage == nil || session.readCurrentStale || session.provenance == nil || session.generation != attempt ||
		session.provenance.generation != attempt {
		return false
	}
	switch session.provenance.coverage.Enumeration {
	case resourcev2.EnumerationExhausted:
		if len(session.stale) != 0 {
			return false
		}
	case resourcev2.EnumerationPartial:
	default:
		return false
	}
	member, present := session.members[address]
	return present && session.admissionContext == session.ctx && member.admission == session.admission && member.header.memberRevision == receipt
}

// A view retains only the subjects it actually badged, not the graph or the
// findings. The references belong to the immutable answer that passed admission.
type graphBadgeGrant struct {
	resource graphquery.Resource
	badge    checks.Badge
}

// The engine subscribes only when a check has a target. With no demand there
// is no reason to visit even the first node of an answer.
func (f *checkFeed) hasDemand() bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return len(f.connections) != 0
}

// Only a live walk around a root follows findings, and only for the person's own
// window: a neighbourhood that shows badges, and the feed of the changes around a
// root that the Graph page follows its own neighbourhood with. The watch is
// always trimmed, so a feed can never carry full action runs.
func (u *graphUpstream) followsFindings(ctx context.Context) bool {
	q := u.arm.queries
	if u.fixed || u.detail != graphquery.DetailFull || q.checks == nil || !q.ownWindow(ctx) {
		return false
	}
	switch read := u.read.(type) {
	case neighbourhoodRead:
		return true
	case changesRead:
		return read.request.Target.Reference != nil
	}
	return false
}

// projectFindings runs after the hub admitted the live answer, never while it
// builds a graph for a plugin or tool. Recheck the window after the read. A gap
// can hide which population was missing, so it cannot certify a current state.
func (s *GraphQueryService) projectFindings(ctx context.Context, result *graphquery.Neighbourhood, grants *[]graphBadgeGrant) {
	coverage := &result.Coverage
	if coverage.Partial || coverage.BeforeHistoryStart || coverage.UnobservedTotal != 0 || len(coverage.Unobserved) != 0 || len(coverage.Skipped) != 0 {
		return
	}
	if s.checks == nil || !s.checks.feed.hasDemand() || !s.ownWindow(ctx) {
		return
	}
	for i := range result.Nodes {
		node := &result.Nodes[i]
		if node.State != graphquery.NodeLive || node.Unresolved || node.Stub != nil {
			continue
		}
		badge := s.checks.badge(node.Resource)
		if badge.Count == 0 {
			continue
		}
		node.Findings = &graphquery.FindingBadge{Count: badge.Count, Severity: string(badge.Severity)}
		if grants != nil {
			*grants = append(*grants, graphBadgeGrant{resource: node.Resource, badge: badge})
		}
	}
}

func (g *graphAdmission) admitsBadges(v *graphView) bool {
	q := g.up.arm.queries
	// admits has already checked every far connection.
	root := &g.up.targets[0]
	principal := v.opener.Principal()
	if !q.ownsWindow(v.ctx, principal) || !q.policy.Permits(principal, access.Key{Plugin: root.PluginID, Connection: root.Route.Connection}) {
		return false
	}
	for i := range g.badges {
		r := &g.badges[i].resource
		if _, err := q.boundary.Admit(v.ctx, graphquery.OperationNeighbourhood, referenceTarget(r.PluginID, r.Route, *r.Reference)); err != nil {
			return false
		}
	}
	return true
}

// A queued answer can outlive its observations. Check the exact grants pinned
// to the event, outside all delivery and view locks. A change in a finding is
// not an access denial: keep the reader and resync it without another hub read.
func (g *graphAdmission) badgesCurrent() bool {
	current := g.up.arm.queries.checks
	for i := range g.badges {
		grant := &g.badges[i]
		if current.badge(grant.resource) != grant.badge {
			g.up.resyncBadges(g)
			return false
		}
	}
	return true
}

func (u *graphUpstream) resyncBadges(old *graphAdmission) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed || u.pic.answer == nil {
		return
	}
	if u.pic.admission == old {
		u.clearBadgesLocked()
		u.setStateLocked(true)
	}
	// Even if a newer answer won the race, dropping a queued event left a
	// hole in its generation. Rebuild from the current picture in that case.
	u.revokeLocked()
	for _, v := range u.views {
		v.signal()
	}
}

// Decode only on loss of freshness or a lost race at hand-off. Keeping a second
// copy of every neighbourhood for this case would retain all its nodes and edges.
func (u *graphUpstream) clearBadgesLocked() {
	var result graphquery.Neighbourhood
	if err := json.Unmarshal(u.pic.answer, &result); err != nil {
		u.withdrawLocked()
		return
	}
	for i := range result.Nodes {
		result.Nodes[i].Findings = nil
	}
	clean, err := encodeGraphAnswer(neighbourhoodAnswer(result))
	if err != nil {
		u.withdrawLocked()
		return
	}
	u.pic.answer, u.pic.identity = clean.raw, clean.identity
	u.pic.answerVersion++
	u.pic.admission = &graphAdmission{up: u, far: u.pic.admission.far, notice: u.pic.admission.notice, badges: nil}
}
