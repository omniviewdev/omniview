package resource

import (
	"context"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The plugin is asked once, for the wider read, and not again for a narrower one. A finite query reads the rows of a list that its own window holds open (attachCover). A view of a list that
// its reader narrows, and the page of one object, read any list of their audience that the host may show the reader whole (joinWider).
//
// A session covers a reader when it is of the same plugin, audience and plugin generation, reads the same representation under the same binding epoch, and reads a target that
// contains the reader's: the same route, provider, authority and type, and a scope that holds every row of the reader's. Only identity dimensions are compared by what they hold,
// because the host can tell which rows of a wider read are in a narrower scope from the identity of a row. A dimension that no identity names (a selector that the plugin
// applies itself) must be the very constraint the reader names: a list that the plugin filtered never serves a reader that asks for more, or for other rows than the list holds,
// and a session of another audience serves nobody.

// sourceCover is what a session must read to serve a reader.
type sourceCover struct {
	pluginID string
	// window is the window whose own list serves the reader, and empty for a list of any reader.
	window     string
	audience   access.Audience
	generation *pluginState
	// binding is the binding that the host admitted for the reader's own target.
	binding sourceBinding
	// target is the reader's own target.
	target resourcev2.ReadTarget
	// exact asks for a snapshot that a finite query may evaluate: complete, taken at one point in time, and small enough to scan. It may be of a session that read its source once. Any
	// other reader is fed with the changes of its cover, and needs a session that follows its source.
	exact bool
	// names asks only for what identifies a row, which is the same in every representation.
	names bool
}

// fits says that the target of a session contains the target of the reader.
func (w sourceCover) fits(have resourcev2.ReadTarget) bool {
	want := w.target
	return have.Route == want.Route && have.Provider == want.Provider && have.Authority == want.Authority && have.Type == want.Type &&
		(w.names || have.Representation == want.Representation) && scopeCovers(have.Scope, want.Scope, w.binding.Descriptor.IdentityDimensions)
}

// coverCandidates are the sessions that might cover the reader, the one whose scope is the reader's own first. It takes the coordinator's lock, and the sessions it returns are
// checked again under their own (coverUsableLocked), since a candidate may have gone by then.
func (sc *sourceCoordinator) coverCandidates(want sourceCover) []*sourceSession {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	var found []*sourceSession
	for _, s := range sc.sessions {
		if s.object != nil || s.pluginID != want.pluginID || s.audience.String() != want.audience.String() ||
			s.pluginGeneration != want.generation || want.window != "" && !s.canCoverWindowLocked(want.window) || !want.fits(s.target) {
			continue
		}
		found = append(found, s)
	}
	slices.SortFunc(found, want.compare)
	return found
}

// compare orders the sessions that cover the reader: the one whose scope is the reader's own first, and then by their keys.
func (w sourceCover) compare(a, b *sourceSession) int {
	exactA, exactB := scopeSame(a.target.Scope, w.target.Scope), scopeSame(b.target.Scope, w.target.Scope)
	switch {
	case exactA && !exactB:
		return -1
	case exactB && !exactA:
		return 1
	default:
		return strings.Compare(a.key, b.key)
	}
}

// A live snapshot includes all the changes since its boundary. A missing
// change would invalidate even a complete point-in-time enumeration.
func exactSourceState(state, continuity string) bool {
	return state == sourceStateFinished || state == sourceStateFollowing && continuity == resourcev2.ContinuityGapFree
}

// An interest alone (including a query) does not authorize disclosure of
// another window's snapshot or provenance. The coordinator lock guards
// both the view count and the action refresh claim.
func (s *sourceSession) canCoverWindowLocked(window string) bool {
	held := s.ownerSet()[window]
	return held.window && held.views > 0 && !s.runQueued && s.runOwedFrom.IsZero() && len(s.runBatches) == 0
}

// coverUsableLocked says that the session can serve the reader now: it holds a snapshot, has not failed, reads under the reader's binding, and follows its source or has read it
// once, as the reader asks. The caller holds the session's lock and the coordinator's.
func (sc *sourceCoordinator) coverUsableLocked(s *sourceSession, want sourceCover) bool {
	// A finite query must be able to scan a cover of its own scope. Cardinality
	// reads use its length directly and charge wider listings to their own budget.
	if want.exact && len(s.members)+len(s.stale) > maxFiniteScanRows && scopeSame(s.target.Scope, want.target.Scope) {
		return false
	}
	return sc.coverCurrentLocked(s, want)
}

// coverCurrentLocked checks ownership, continuity and the admitted binding under
// the session and coordinator locks. The reader is responsible for its scan limit.
func (sc *sourceCoordinator) coverCurrentLocked(s *sourceSession, want sourceCover) bool {
	if want.window != "" && (s.idle.Load() != 0 || !s.canCoverWindowLocked(want.window)) {
		return false
	}
	if s.closed || s.object != nil || !s.hasSnapshot || s.readFailureCode != "" || s.readBindingRetired || s.pluginGeneration != want.generation {
		return false
	}
	binding, ok := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
	if !ok || !want.names && binding.Representation != want.binding.Representation || binding.Epoch != want.binding.Epoch {
		return false
	}
	state := s.status.State
	if !want.exact && (state != sourceStateFollowing || s.mode != resourcev2.SourceModeSnapshotAndUpdates) {
		return false
	}
	if want.exact {
		coverage := s.provenance
		if !exactSourceState(state, s.status.Continuity) || coverage == nil ||
			coverage.coverage.Enumeration != resourcev2.EnumerationExhausted || coverage.coverage.Consistency != resourcev2.ConsistencyPointInTime {
			return false
		}
	}
	return sc.ctrl.currentGeneration(s.ctx, s.pluginID, s.pluginGeneration) == nil
}

// attachCover makes the interest read a session that covers it, and reports whether one did. The interest reads the session as it joins a session of its own key: the session's
// lock is taken before the coordinator's, the cover is checked again under both, and nothing is asked of the plugin.
func (sc *sourceCoordinator) attachCover(opctx context.Context, interest *sourceInterest, want sourceCover) bool {
	for _, s := range sc.coverCandidates(want) {
		s.mu.Lock()
		sc.mu.Lock()
		attached := sc.sessions[s.key] == s && sc.checkOpeningLocked(opctx, interest, s.pluginID, want.generation) == nil && sc.coverUsableLocked(s, want)
		if attached {
			sc.attachInterestLocked(interest, s)
			interest.readAdmission = captureCatalogAdmission(opctx, s.pluginGeneration)
		}
		sc.mu.Unlock()
		s.mu.Unlock()
		if attached {
			return true
		}
	}
	return false
}

// joinWider makes the interest read a session that follows more than the reader asks for, and reports whether one did: nothing is asked of the plugin, and the reader's view tells it the
// rows it asked for. The host is asked first whether it may show the reader all that the session reads, as it asks at every frame. A reader that it may not, reads a session of its own.
// An object is read so only while the session holds it. Whether an object that a list lacks exists is a question for the plugin.
// The same holds for the rows that a list names by their IDs (namedRowKeys): each is held, or the reader has a session of its own.
func (sc *sourceCoordinator) joinWider(opctx context.Context, interest *sourceInterest, want sourceCover, object *sourceObject, named map[string]struct{}) (bool, error) {
	for _, s := range sc.coverCandidates(want) {
		s.mu.Lock()
		sc.mu.Lock()
		whole := s.holdsWholeLocked()
		if object != nil {
			whole = whole && s.members[object.key].header != nil
		}
		whole = whole && s.holdsRowsLocked(named)
		key, target, usable := s.key, s.target, whole && sc.coverUsableLocked(s, want)
		sc.mu.Unlock()
		s.mu.Unlock()
		if !usable || object == nil && named == nil && scopeSame(target.Scope, want.target.Scope) || s.admitReader(context.WithoutCancel(interest.ctx), observedWatchOperation, target) != nil {
			continue
		}
		// The interest is the session's from the join on, and what reads the interests of a session finds the part there.
		interest.part = &sourcePart{scope: want.target.Scope, named: named, object: object}
		if joined, err := sc.joinSession(opctx, s, key, interest, want.binding); joined || err != nil {
			return joined, err
		}
		interest.part = nil
	}
	return false, nil
}

// holdsWholeLocked says that the session is the one that readers of its key join, and that its source told every row it has: a list that says that rows are missing may miss those that a
// reader asks for. The caller holds the session's lock and the coordinator's.
func (s *sourceSession) holdsWholeLocked() bool {
	return !s.superseded && s.provenance != nil && s.provenance.coverage.Enumeration == resourcev2.EnumerationExhausted
}

// holdsRowsLocked says that the session holds every one of the rows. The caller holds the session's lock.
func (s *sourceSession) holdsRowsLocked(keys map[string]struct{}) bool {
	for key := range keys {
		if s.members[key].header == nil {
			return false
		}
	}
	return true
}

// namedIDs are the IDs that the scope names on the dimension that selects the ID of a row (Dimension.SelectsID), and nil where it names none. The plugin is to read those rows and no other, and
// the host tells no other, whatever the plugin or a wider list answers.
func namedIDs(scope resourcev2.QueryScope, descriptor *resourcev2.ResourceType) []string {
	at := slices.IndexFunc(descriptor.QueryDimensions, func(d resourcev2.Dimension) bool { return d.SelectsID })
	if at < 0 {
		return nil
	}
	if ids := scopeConstraintOf(scope, descriptor.QueryDimensions[at].Name); ids != nil && ids.Match == resourcev2.ScopeOneOf && ids.Values != nil {
		return *ids.Values
	}
	return nil
}

// namedRowKeys are the keys of the rows that the target names by their IDs within one value of every identity dimension, and nil for a target that names no such rows. A key holds the
// provider and the authority of the target.
func namedRowKeys(target resourcev2.ReadTarget, descriptor *resourcev2.ResourceType) map[string]struct{} {
	ids := namedIDs(target.Scope, descriptor)
	if len(ids) == 0 {
		return nil
	}
	// Every other dimension is of the same words for each name, so the target of the first says whether the scope names rows.
	first := target
	first.Scope = slices.Clone(target.Scope)
	for _, dimension := range descriptor.QueryDimensions {
		if dimension.SelectsID {
			scopeConstraintOf(first.Scope, dimension.Name).Values = &[]string{ids[0]}
		}
	}
	address, ok := resourcev2.PointReadAddress(first, *descriptor)
	if !ok {
		return nil
	}
	keys := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		address.ID = id
		key, err := resourcev2.AddressKey(address)
		if err != nil {
			return nil
		}
		keys[key] = struct{}{}
	}
	return keys
}

// withoutID is the scope with every value of the dimension that selects the id of an object: the rows of a list, of which the host picks those that are asked for by their addresses (sourcePart.object, sourcePart.named).
func withoutID(scope resourcev2.QueryScope, descriptor resourcev2.ResourceType) resourcev2.QueryScope {
	scope = slices.Clone(scope)
	for _, dimension := range descriptor.QueryDimensions {
		if constraint := scopeConstraintOf(scope, dimension.Name); constraint != nil && dimension.SelectsID {
			*constraint = resourcev2.ScopeConstraint{Dimension: dimension.Name, Match: resourcev2.ScopeAny, Values: nil}
		}
	}
	return scope
}

func scopeConstraintOf(scope resourcev2.QueryScope, dimension string) *resourcev2.ScopeConstraint {
	for i := range scope {
		if scope[i].Dimension == dimension {
			return &scope[i]
		}
	}
	return nil
}

// scopeCovers says that the outer scope holds every row of the inner one, in a way the host can check: an identity dimension holds the values that the inner scope names, and any
// other dimension is the very constraint the inner scope names. Both scopes name every dimension of the type once.
func scopeCovers(outer, inner resourcev2.QueryScope, identity []resourcev2.Dimension) bool {
	if len(outer) != len(inner) {
		return false
	}
	for _, want := range inner {
		have := scopeConstraintOf(outer, want.Dimension)
		if have == nil {
			return false
		}
		if slices.ContainsFunc(identity, func(d resourcev2.Dimension) bool { return d.Name == want.Dimension }) {
			if !constraintCovers(*have, want) {
				return false
			}
		} else if !constraintSame(*have, want) {
			return false
		}
	}
	return true
}

func constraintCovers(have, want resourcev2.ScopeConstraint) bool {
	if have.Match == resourcev2.ScopeAny {
		return true
	}
	if want.Match != resourcev2.ScopeOneOf || want.Values == nil || have.Values == nil {
		return false
	}
	for _, value := range *want.Values {
		if !slices.Contains(*have.Values, value) {
			return false
		}
	}
	return true
}

func constraintSame(a, b resourcev2.ScopeConstraint) bool {
	if a.Match != b.Match {
		return false
	}
	if a.Match == resourcev2.ScopeAny {
		return true
	}
	if a.Values == nil || b.Values == nil {
		return a.Values == nil && b.Values == nil
	}
	return constraintCovers(a, b) && constraintCovers(b, a)
}

// scopeSame says that two scopes are one constraint for each dimension, in any order.
func scopeSame(a, b resourcev2.QueryScope) bool {
	if len(a) != len(b) {
		return false
	}
	for _, have := range a {
		other := scopeConstraintOf(b, have.Dimension)
		if other == nil || !constraintSame(have, *other) {
			return false
		}
	}
	return true
}

// addressWithinScope says that a row is one the scope selects, by the dimensions its identity names.
func addressWithinScope(address resourcev2.ResourceAddress, scope resourcev2.QueryScope) bool {
	for _, entry := range address.Scope {
		constraint := scopeConstraintOf(scope, entry.Dimension)
		if constraint == nil || constraint.Match == resourcev2.ScopeAny {
			continue
		}
		if constraint.Values == nil || !slices.Contains(*constraint.Values, entry.Value) {
			return false
		}
	}
	return true
}
