package resource

import (
	"context"
	"math"
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// countsQuestion is one type of a counts binding, resolved in the catalog of the route.
type countsQuestion struct {
	admission catalogAdmission
	catalog   resourcev2.Catalog
	target    resourcev2.ReadTarget
}

func uncounted(typ string, reason viewdata.CountReason) viewdata.TypeCount {
	return viewdata.TypeCount{Type: typ, Count: nil, Approximate: false, Reason: reason}
}

// question resolves a type to its target. It takes the constraints of the binding on the dimensions that the type has, and every value of the others. It answers false for a type that the
// connection does not serve.
func (r *countsViewReader) question(catalog resourcev2.Catalog, admission catalogAdmission, authorities map[string]AuthorityResolution, typ string) (countsQuestion, bool) {
	var none countsQuestion
	only := validatedTypeCatalog(catalog, typ)
	authority, bound := authorities[typ]
	if len(only.Types) == 0 || !bound {
		return none, false
	}
	descriptor := &only.Types[0]
	target := resourcev2.ReadTarget{
		Route: resourcev2.AccessRoute{Connection: r.binding.Connection}, Provider: catalog.Provider, Authority: authority.Authority, Type: typ,
		Representation: descriptor.DefaultRepresentation, Scope: make(resourcev2.QueryScope, 0, len(descriptor.QueryDimensions)),
	}
	for _, dimension := range descriptor.QueryDimensions {
		constraint := resourcev2.ScopeConstraint{Dimension: dimension.Name, Match: resourcev2.ScopeAny, Values: nil}
		if asked := scopeConstraintOf(r.binding.Scope, dimension.Name); asked != nil {
			constraint = *asked
		}
		target.Scope = append(target.Scope, constraint)
	}
	return countsQuestion{admission: admission, catalog: only, target: target}, true
}

// count answers from what the host holds, and false when it holds nothing of the type and is not about to.
func (r *countsViewReader) count(ctx context.Context, q countsQuestion) (viewdata.TypeCount, bool) {
	c, typ := r.owner.c, q.target.Type
	if _, err := c.boundary.Admit(ctx, viewdata.OperationOpen, readTarget(r.binding.Plugin, q.target)); err != nil {
		return uncounted(typ, viewdata.CountNoAccess), true
	}
	loading := false
	var held *viewdata.TypeCount
	for _, s := range c.sources.countSessions(r, q) {
		switch row, holds := s.count(q); holds {
		case holdsLive:
			return row, true
		case holdsOld:
			if held == nil {
				held = &row
			}
		case holdsNoneYet:
			loading = true
		case holdsNothing:
		}
	}
	if held != nil {
		// No list is newer, and a page shows this one too.
		return *held, true
	}
	if loading || c.graphIngest.Load().listing(r.binding.Plugin, r.binding.Connection, typ) {
		return uncounted(typ, viewdata.CountLoading), true
	}
	return uncounted(typ, ""), false
}

// countSessions are the sessions of the type that a page of the reader could join or be served from, one that reads the very scope first.
func (sc *sourceCoordinator) countSessions(r *countsViewReader, q countsQuestion) []*sourceSession {
	var want sourceCover
	want.pluginID, want.audience, want.generation = r.binding.Plugin, r.audience, q.admission.generation
	want.binding.Descriptor, want.target, want.names = q.catalog.Types[0], q.target, true
	sc.mu.Lock()
	defer sc.mu.Unlock()
	var found []*sourceSession
	for _, s := range sc.sessions {
		if s.object != nil || s.pluginID != want.pluginID || s.audience.String() != want.audience.String() || s.pluginGeneration != want.generation {
			continue
		}
		binding, ok := s.ctx.Value(sourceBindingKey{}).(sourceBinding)
		if !ok || binding.Epoch != q.admission.epoch || !want.fits(s.target) {
			continue
		}
		found = append(found, s)
	}
	slices.SortFunc(found, want.compare)
	return found
}

// sessionHold says what a session has of a type for a count.
type sessionHold int

const (
	// holdsNothing: the session is of no use.
	holdsNothing sessionHold = iota
	// holdsNoneYet: the session reads its first snapshot.
	holdsNoneYet
	// holdsOld: the session read the list once, or lost its stream.
	holdsOld
	// holdsLive: the session follows the list, or was refused it.
	holdsLive
)

// count says how many resources of the question the session holds.
func (s *sourceSession) count(q countsQuestion) (viewdata.TypeCount, sessionHold) {
	s.mu.Lock()
	defer s.mu.Unlock()
	typ := s.target.Type
	switch {
	case s.closed || s.readBindingRetired:
		return uncounted(typ, ""), holdsNothing
	case isDenialCode(s.readFailureCode):
		return uncounted(typ, viewdata.CountNoAccess), holdsLive
	case !s.hasSnapshot && s.readFailureCode != "":
		return uncounted(typ, ""), holdsNothing
	case !s.hasSnapshot:
		return uncounted(typ, viewdata.CountLoading), holdsNoneYet
	}
	n := int64(len(s.members))
	if !scopeSame(s.target.Scope, q.target.Scope) {
		n = 0
		for _, member := range s.members {
			if addressWithinScope(member.header.reference.Address, q.target.Scope) {
				n++
			}
		}
	}
	whole := s.provenance != nil && s.provenance.coverage.Enumeration == resourcev2.EnumerationExhausted
	row := viewdata.TypeCount{Type: typ, Count: &n, Approximate: !whole, Reason: ""}
	if s.status.State == sourceStateFollowing {
		return row, holdsLive
	}
	return row, holdsOld
}

// countOfPlugin asks the plugin how many resources the question selects: one record, and the count of the selection. A selection of a few values of one dimension is the sum of a read of
// each, because a plugin counts one namespace without reading it and several only by reading them.
func (c *controller) countOfPlugin(ctx context.Context, pluginID string, q countsQuestion) (viewdata.TypeCount, error) {
	typ := q.target.Type
	var total int64
	approximate := false
	for _, target := range countTargets(q.target) {
		count, err := c.enumerateCount(ctx, pluginID, q.admission, q.catalog, target)
		switch {
		case refusedByPlugin(err):
			return uncounted(typ, viewdata.CountNoAccess), nil
		case resourcev2.ErrorCode(err) == scopeCodeResourceLimit && !apperror.IsBusy(err):
			// Over a limit of what one request or answer holds (a host that is only busy says so, and is asked again). The same question gets the same
			// answer, so this one stands until the connection is another, a session holds the type, or a person asks again.
			return uncounted(typ, viewdata.CountUnavailable), nil
		case err != nil:
			return uncounted(typ, viewdata.CountUnavailable), err
		}
		if count.Value == nil {
			return uncounted(typ, viewdata.CountUnavailable), nil
		}
		n, err := strconv.ParseInt(*count.Value, 10, 64)
		if err != nil {
			return uncounted(typ, viewdata.CountUnavailable), err
		}
		if n < 0 || n > math.MaxInt64-total {
			return uncounted(typ, viewdata.CountUnavailable), nil
		}
		total += n
		approximate = approximate || count.Kind != sourceCountExact
	}
	return viewdata.TypeCount{Type: typ, Count: &total, Approximate: approximate, Reason: ""}, nil
}

// enumerateCount asks the plugin for one record of the target, and answers what the page says of the count of the whole selection. It follows no cursor. The count is unknown when the
// plugin lists nothing by pages.
func (c *controller) enumerateCount(ctx context.Context, pluginID string, admission catalogAdmission, catalog resourcev2.Catalog, target resourcev2.ReadTarget) (resourcev2.Count, error) {
	unknown := resourcev2.Count{Kind: sourceCountUnknown, Value: nil}
	request := resourcev2.EnumerateRequest{Target: target, PageSize: 1, Cursor: nil}
	if err := resourcev2.ValidateEnumerateRequest(request); err != nil {
		return unknown, err
	}
	descriptor, err := resourcev2.AdmitCatalogOperation(catalog, request)
	if err != nil {
		return unknown, err
	}
	provider, _, opctx, cleanup, err := c.operationGenerationExpected(ctx, pluginID, target.Route, &admission)
	if err != nil {
		return unknown, err
	}
	defer cleanup()
	reader, ok := provider.(resourcev2.Enumerator)
	if !ok {
		return unknown, nil
	}
	page, err := reader.Enumerate(resourcev2.WithCatalogRevision(opctx, catalog.Revision), request)
	if err != nil {
		return unknown, err
	}
	if err = resourcev2.ValidateOperationResult(request, page, descriptor); err != nil {
		return unknown, err
	}
	return page.Count, nil
}

// countTargets splits a target that selects a few values of one dimension into one target for each.
func countTargets(target resourcev2.ReadTarget) []resourcev2.ReadTarget {
	split := -1
	for i, constraint := range target.Scope {
		if constraint.Match == resourcev2.ScopeAny || constraint.Values == nil || len(*constraint.Values) < 2 {
			continue
		}
		if split >= 0 || len(*constraint.Values) > maxCountScopes {
			return []resourcev2.ReadTarget{target}
		}
		split = i
	}
	if split < 0 {
		return []resourcev2.ReadTarget{target}
	}
	values := *target.Scope[split].Values
	targets := make([]resourcev2.ReadTarget, len(values))
	for i, value := range values {
		targets[i] = target
		targets[i].Scope = slices.Clone(target.Scope)
		targets[i].Scope[split].Values = &[]string{value}
	}
	return targets
}
