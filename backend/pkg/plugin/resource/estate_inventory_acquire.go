package resource

import (
	"cmp"
	"context"
	"crypto/sha256"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	estateInventoryScopesPerRoute    = 128
	estateInventoryScopeValuesBudget = 1 << 20
	estateInventoryScopeTimeout      = 2 * time.Second
	estateInventoryScopeTimeDivisor  = 2
	estateInventoryColdDivisor       = 4
)

type estateInventoryRoute struct {
	key       observedSearchRouteKey
	admission catalogAdmission
	rules     []EstateInventoryRule
}

type estateInventoryScope struct {
	resolved ResolvedTarget
	stamp    observedSearchCatalog
	proof    *inventoryCatalogProof
	shape    inventorySearchShape
	kindName string
	key      estateInventoryScopeKey
	whole    bool // Lists every value of an identity dimension at once. If the provider refuses, the type is planned again by those values.
}

type estateInventoryScopeKey struct{ typ, representation, query string }

type estateInventoryPlan struct {
	scopes             []estateInventoryScope
	retired            map[*inventorySearchScope]struct{}
	invalidJobs        []*estateInventoryJob
	cursors            map[string]estateInventoryPartitionCursor
	retiredCursors     []string
	refused            []string // Types that the host does not let the window list whole.
	typeTurn           estateInventoryTypeTurn
	cold               estateInventoryColdCoverage
	partial, denied    int
	catalog            estateInventoryCatalogMark
	unchanged, recheck bool
}

type estateInventoryTypeTurn struct{ next, remaining int }

// Read only the lifecycle's committed start observations and configured IDs.
// Do not query status, use profile contents, or start a configured connection.
func (c *controller) estateInventoryRoutes(policy EstateInventoryPolicy) []estateInventoryRoute {
	c.pluginsMu.RLock()
	c.connsMu.RLock()
	var routes []estateInventoryRoute
	for plugin, generation := range c.plugins {
		for _, conn := range c.connections[plugin] {
			key := observedSearchRouteKey{plugin, conn.ID}
			admission := catalogAdmission{generation: generation, epoch: sourceEpochSnapshot{Connection: conn.ID, Epoch: generation.sourceEpoch[conn.ID]}}
			if c.estateInventoryStartedLocked(key, admission) {
				var candidate estateInventoryRoute
				candidate.key, candidate.admission = key, admission
				routes = append(routes, candidate)
			}
		}
	}
	c.connsMu.RUnlock()
	c.pluginsMu.RUnlock()
	slices.SortFunc(routes, func(a, b estateInventoryRoute) int { return compareEstateInventoryRoutes(a.key, b.key) })
	if policy == nil {
		return routes
	}
	var plugin string
	var rules []EstateInventoryRule
	eligible := routes[:0]
	for _, route := range routes {
		if plugin != route.key.pluginID {
			plugin = route.key.pluginID
			rules = reviewedEstateInventoryRules(plugin, policy(plugin))
		}
		if rules == nil || len(rules) != 0 {
			route.rules = rules
			eligible = append(eligible, route)
		}
	}
	return eligible
}

func compareEstateInventoryRoutes(a, b observedSearchRouteKey) int {
	if order := cmp.Compare(a.pluginID, b.pluginID); order != 0 {
		return order
	}
	return cmp.Compare(a.connectionID, b.connectionID)
}

func sameEstateInventoryRule(a, b EstateInventoryRule) bool {
	return a.PluginID == b.PluginID && a.ResourceType == b.ResourceType && a.Representation == b.Representation &&
		a.PartitionDimension == b.PartitionDimension && slices.EqualFunc(a.Scope, b.Scope, sameEstateInventoryConstraint)
}

func sameEstateInventoryConstraint(a, b resourcev2.ScopeConstraint) bool {
	if a.Dimension != b.Dimension || a.Match != b.Match {
		return false
	}
	if a.Values == nil || b.Values == nil {
		return a.Values == b.Values
	}
	return slices.Equal(*a.Values, *b.Values)
}

// Caller holds pluginsMu. Source epoch zero is valid only with a committed start.
func (c *controller) estateInventoryStartedLocked(key observedSearchRouteKey, admission catalogAdmission) bool {
	g := admission.generation
	if g == nil || c.plugins[key.pluginID] != g || g.provider == nil || g.ctx == nil || g.ctx.Err() != nil || g.sourceTransitioning(key.connectionID) {
		return false
	}
	started, ok := g.borrowableStarts[key.connectionID]
	return key.connectionID != "" && admission.epoch.Connection == key.connectionID && ok && started == admission.epoch.Epoch && g.sourceEpoch[key.connectionID] == started
}

func (c *controller) estateInventoryCurrent(batch *estateInventoryBatch, stamp observedSearchCatalog) bool {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	return batch.ctx.Err() == nil && c.estateInventoryStartedLocked(batch.lane.key, batch.admission) &&
		(stamp.revision == "" || stamp.matches(batch.admission.generation.catalogBindings[batch.lane.key.connectionID]))
}

func reviewedEstateInventoryRules(pluginID string, candidates []EstateInventoryRule) []EstateInventoryRule {
	if candidates == nil {
		return nil
	}
	out := make([]EstateInventoryRule, 0, len(candidates))
	counts := make(map[string]int, len(candidates))
	for _, rule := range candidates {
		if rule.PluginID == pluginID {
			counts[rule.ResourceType]++
		}
	}
	for _, rule := range candidates {
		if rule.PluginID != pluginID || rule.ResourceType == "" || rule.Representation == "" || resourcev2.ValidateScope(rule.Scope) != nil {
			continue
		}
		// Multiple policies for one type could overlap the same object and mask
		// independent permission changes. Reject both rather than guessing precedence.
		if counts[rule.ResourceType] != 1 {
			continue
		}
		out = append(out, rule)
	}
	return out
}

type estateInventoryCatalog struct {
	share       *estateInventoryShare
	route       resourcev2.AccessRoute
	admission   catalogAdmission
	catalog     resourcev2.Catalog
	stamp       observedSearchCatalog
	authorities map[string]AuthorityResolution
	proof       *inventoryCatalogProof
	mark        estateInventoryCatalogMark
	unchanged   bool
}

func (c *controller) openEstateInventoryCatalog(ctx context.Context, batch *estateInventoryBatch) (context.Context, estateInventoryCatalog, error) {
	var bound estateInventoryCatalog
	if !c.searchObservations.inventoryReady() {
		return ctx, bound, errInventoryStorage
	}
	retired := c.sources.delivery.Retired(batch.window.principal.Owner())
	if retired || !c.estateInventoryCurrent(batch, bound.stamp) {
		return ctx, bound, errEstateInventoryReset
	}
	pluginID := batch.lane.key.pluginID
	bound.route.Connection = batch.lane.key.connectionID
	var target invocation.Target
	target.Provider, target.Connection = pluginID, bound.route.Connection
	ctx, err := c.admit(ctx, inventoryAttachOperation, target)
	if err != nil {
		return ctx, bound, err
	}
	ctx, err = c.admit(ctx, "resource.Catalog", target)
	if err != nil {
		return ctx, bound, err
	}
	epochCtx := context.WithValue(ctx, sourceEpochKey{}, batch.admission.epoch)
	expected := c.observedSearchCatalogState(epochCtx, pluginID, batch.admission.generation, bound.route)
	request := resourcev2.CatalogRequest{Route: bound.route, Refresh: c.estateInventory.Load().claimCatalogRefresh(ctx, batch)}
	bound.share = batch.share
	got, catalog, err := c.routeCatalogExpected(ctx, pluginID, request, &batch.admission, bound.share)
	bound.admission, bound.catalog = got.catalogAdmission, catalog
	if err != nil {
		return ctx, bound, err
	}
	digest, fingerprinted := inventoryCatalogFingerprint(bound.catalog)
	bound.mark = estateInventoryCatalogMark{stamp: expected, digest: digest, types: len(bound.catalog.Types), fingerprinted: fingerprinted}
	if batch.catalog.checkOnly && fingerprinted && expected.revision == bound.catalog.Revision &&
		bound.mark == batch.catalog.mark && c.estateInventoryCurrent(batch, expected) {
		bound.unchanged = true
		return ctx, bound, nil
	}
	expectation := catalogBindingExpectation{
		revision: &expected, authorityChanges: nil,
		input: &catalogActionInput{revision: bound.catalog.Revision, digest: digest, fingerprinted: fingerprinted},
	}
	authorities, err := c.resolveCatalogAuthoritySetWithProof(epochCtx, pluginID, bound.route, bound.catalog, got, expectation)
	if err != nil {
		return ctx, bound, err
	}
	bound.stamp = authorities.stamp
	bound.mark.stamp = bound.stamp
	bound.authorities = authorities.byType
	if fingerprinted {
		bound.proof = &inventoryCatalogProof{digest: digest, publication: authorities.publication}
	}
	return ctx, bound, nil
}

type estateInventoryPlanBuilder struct {
	catalog    *estateInventoryCatalog
	batch      *estateInventoryBatch
	discovered map[string]estateInventoryValues
	valueBytes int
	held       map[string]estateInventoryHeldScopes
}

func (c *controller) planEstateInventory(ctx context.Context, batch *estateInventoryBatch) (estateInventoryPlan, error) {
	var empty, plan estateInventoryPlan
	ctx, catalog, err := c.openEstateInventoryCatalog(ctx, batch)
	if err != nil {
		return empty, err
	}
	plan.catalog, plan.unchanged = catalog.mark, catalog.unchanged
	if plan.unchanged {
		return plan, nil
	}
	plan.recheck = batch.catalogCheckRevalidatesJobs(plan.catalog)
	if !plan.recheck && catalog.catalog.Coverage.Kind != readCoverageComplete {
		plan.partial++
	}
	var builder estateInventoryPlanBuilder
	builder.catalog, builder.batch, builder.valueBytes = &catalog, batch, estateInventoryScopeValuesBudget
	c.collectEstateInventoryScopes(&plan, &builder)
	if !plan.recheck {
		plan.prepareColdCoverage(batch)
		for kind := range batch.partitionCursors {
			if _, present := catalog.authorities[kind]; !present {
				plan.retiredCursors = append(plan.retiredCursors, kind)
			}
		}
		if err = c.planEstateInventoryTypes(ctx, &plan, &builder); err != nil {
			return empty, err
		}
	}
	if !catalog.mark.fingerprinted {
		if err = c.requalifyEstateInventoryScopes(ctx, &plan, &builder); err != nil {
			return empty, err
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return empty, ctxErr
	}
	if !c.estateInventoryCurrent(batch, catalog.stamp) {
		return empty, errEstateInventoryReset
	}
	return plan, nil
}

func (c *controller) planEstateInventoryTypes(ctx context.Context, plan *estateInventoryPlan, builder *estateInventoryPlanBuilder) error {
	batch := builder.batch
	tour := plan.typeTour(batch, builder.catalog.catalog.Types)
	if tour.size == 0 {
		var empty estateInventoryColdCoverage
		plan.cold = empty
		return nil
	}
	cold := plan.cold.remaining > 0
	deadline, _ := ctx.Deadline()
	visited := 0
	for ; visited < min(tour.left, estateInventoryScopesPerRoute); visited++ {
		remaining := batch.scopeBudget - len(plan.scopes)
		if cold {
			remaining = min(remaining, plan.cold.remaining)
		}
		if remaining == 0 || ctx.Err() != nil || (visited != 0 && !deadline.IsZero() && time.Until(deadline) < estateInventoryBackoff) {
			break
		}
		descriptor, rule := tour.at(visited)
		// Share slots among types before a large partition set claims the route.
		kindsLeft := tour.left - visited
		limit := (remaining + kindsLeft - 1) / kindsLeft
		if err := c.planEstateInventoryType(ctx, plan, builder, descriptor, rule, limit); err != nil {
			return err
		}
		if descriptor != nil {
			delete(builder.held, descriptor.Type)
		}
	}
	tour.finish(plan, visited, batch.refreshOnly)
	if cold {
		plan.finishColdCoverage()
	}
	return nil
}

type estateInventoryTypeTour struct {
	types             []resourcev2.ResourceType
	rules             []EstateInventoryRule
	coldOrder         []int
	size, start, left int
}

func (plan *estateInventoryPlan) typeTour(batch *estateInventoryBatch, types []resourcev2.ResourceType) estateInventoryTypeTour {
	var tour estateInventoryTypeTour
	tour.types, tour.rules, tour.size = types, batch.rules, len(batch.rules)
	if tour.rules == nil {
		tour.size = len(types)
		compare := func(a, b resourcev2.ResourceType) int { return cmp.Compare(a.Type, b.Type) }
		if !slices.IsSortedFunc(types, compare) {
			tour.types = slices.Clone(types)
			slices.SortFunc(tour.types, compare)
		}
	}
	tour.coldOrder = plan.coldContinuationOrder(batch, tour.types)
	if tour.coldOrder != nil {
		tour.size, tour.left = len(tour.coldOrder), len(tour.coldOrder)
	} else if tour.size != 0 {
		tour.start, tour.left = batch.typeTurn.next%tour.size, batch.typeTurn.remaining
		if batch.catalog.mark != plan.catalog || tour.left == 0 || tour.left > tour.size {
			tour.left = tour.size
		}
	}
	return tour
}

func (tour estateInventoryTypeTour) at(visited int) (*resourcev2.ResourceType, *EstateInventoryRule) {
	index := (tour.start + visited) % tour.size
	if tour.coldOrder != nil {
		index = tour.coldOrder[index]
	}
	if tour.rules == nil {
		return &tour.types[index], nil
	}
	rule := &tour.rules[index]
	if i := slices.IndexFunc(tour.types, func(t resourcev2.ResourceType) bool { return t.Type == rule.ResourceType }); i >= 0 {
		return &tour.types[i], rule
	}
	return nil, rule
}

func (tour estateInventoryTypeTour) finish(plan *estateInventoryPlan, visited int, refreshOnly bool) {
	switch {
	case tour.coldOrder != nil:
		plan.typeTurn.next = tour.coldOrder[visited%tour.size]
	case visited != tour.left && !refreshOnly:
		plan.typeTurn = estateInventoryTypeTurn{next: (tour.start + visited) % tour.size, remaining: tour.left - visited}
	default:
		if visited != tour.left {
			plan.partial++
		}
		// Rotate which kinds get the slack left by smaller sets on the next tour.
		plan.typeTurn.next = (tour.start + visited + 1) % tour.size
	}
}

type estateInventoryType struct {
	descriptor     *resourcev2.ResourceType
	representation string
	kindName       string
	binding        resourcev2.QueryScope
	identity       []resourcev2.Dimension // Indexed by the query scope.
	partition      int                    // Policy can require discovery even on a finite cap.
	whole          bool                   // One read lists every value of a dimension the scope leaves open. No rule asks for less, and the provider has not refused it.
}

func (c *controller) planEstateInventoryType(ctx context.Context, plan *estateInventoryPlan, builder *estateInventoryPlanBuilder, descriptor *resourcev2.ResourceType, rule *EstateInventoryRule, limit int) error {
	if descriptor == nil {
		plan.partial++
		return nil
	}
	name := descriptor.Type
	coldCursor := plan.cold.partitions[name]
	delete(plan.cold.partitions, name)
	prior := builder.held[name].scopes
	typ, ok := inventoryTypeSelection(descriptor, rule)
	if !ok {
		plan.partial++
		plan.retireKind(prior)
		return nil
	}
	if typ.emptyPartition() {
		plan.retireKind(prior)
		return nil
	}
	_, refused := builder.batch.refused[name]
	typ.whole = rule == nil && !refused
	clauses, coverage, err := c.estateInventoryClauses(ctx, builder, typ)
	if err != nil {
		return err
	}
	plan.partial += coverage.partial
	plan.denied += coverage.denied
	plan.requalifyRetainedScopes(prior, typ, clauses)
	if len(clauses) == 0 {
		plan.partial++
		return nil
	}
	if plan.cold.remaining > 0 {
		c.selectEstateInventoryColdScopes(ctx, plan, builder, typ, clauses, limit, coldCursor)
	} else {
		c.selectEstateInventoryScopes(ctx, plan, builder, typ, clauses, limit)
	}
	return nil
}

func inventoryTypeSelection(descriptor *resourcev2.ResourceType, rule *EstateInventoryRule) (estateInventoryType, bool) {
	var typ estateInventoryType
	typ.descriptor, typ.partition = descriptor, -1
	if len(descriptor.Representations) == 0 {
		return typ, false
	}
	if len(descriptor.DisplayName) <= maxObservedSearchNameBytes {
		typ.kindName = descriptor.DisplayName
	}
	// The model role is the only declared projection role. It does not promise
	// metadata-only delivery. All record bodies stay out of the search index.
	typ.representation = descriptor.ModelRepresentation
	if typ.representation == "" {
		typ.representation = descriptor.DefaultRepresentation
	}
	if typ.representation == "" {
		typ.representation = descriptor.Representations[0].ID
	}
	if rule != nil {
		typ.representation = rule.Representation
		if !slices.ContainsFunc(descriptor.Representations, func(r resourcev2.Representation) bool { return r.ID == rule.Representation }) {
			return typ, false
		}
	}
	typ.binding = make(resourcev2.QueryScope, len(descriptor.QueryDimensions))
	typ.identity = make([]resourcev2.Dimension, len(typ.binding))
	identities := 0
	for i, dimension := range descriptor.QueryDimensions {
		typ.binding[i] = resourcev2.ScopeConstraint{Dimension: dimension.Name, Match: resourcev2.ScopeAny, Values: nil}
		if j := slices.IndexFunc(descriptor.IdentityDimensions, func(d resourcev2.Dimension) bool { return d.Name == dimension.Name }); j >= 0 {
			typ.identity[i] = descriptor.IdentityDimensions[j]
			identities++
		}
	}
	if rule != nil && (identities != len(descriptor.IdentityDimensions) || !typ.bindPolicy(rule) ||
		resourcev2.ValidateScope(typ.binding, descriptor.QueryDimensions) != nil) {
		return typ, false
	}
	return typ, true
}

func (typ estateInventoryType) listsWhole(scope resourcev2.QueryScope) bool {
	for i, constraint := range scope {
		if typ.whole && constraint.Match == resourcev2.ScopeAny && typ.identity[i].Name != "" {
			return true
		}
	}
	return false
}

func (typ estateInventoryType) emptyPartition() bool {
	return typ.partition >= 0 && typ.binding[typ.partition].Values != nil && len(*typ.binding[typ.partition].Values) == 0
}

type estateInventoryClause struct {
	scope   resourcev2.QueryScope
	axes    []estateInventoryAxis
	count   uint64
	blocked bool
	denied  bool
}

type estateInventoryAxis struct {
	index   int
	values  []string
	limited bool // Omitted values are not evidence of withdrawal.
}

type estateInventoryClauseCoverage struct{ partial, denied int }

func (c *controller) estateInventoryClauses(ctx context.Context, builder *estateInventoryPlanBuilder, typ estateInventoryType) ([]estateInventoryClause, estateInventoryClauseCoverage, error) {
	var clauses []estateInventoryClause
	var coverage estateInventoryClauseCoverage
	for _, enum := range typ.descriptor.Capabilities {
		if enum.Operation != resourcev2.OperationEnumerate {
			continue
		}
		enumScope, _, err := typ.qualifyScope(ctx, typ.binding, enum.Scope, false)
		if err != nil {
			return nil, coverage, err
		}
		if enumScope == nil {
			continue
		}
		var covered bool
		clauses, covered, err = typ.appendEstateInventoryClauses(ctx, enumScope, clauses)
		if err != nil {
			return nil, coverage, err
		}
		if !covered {
			coverage.partial++
		}
	}
	coverage, err := c.discoverEstateInventoryClauses(ctx, builder, typ, clauses, coverage)
	return clauses, coverage, err
}

func (typ estateInventoryType) appendEstateInventoryClauses(ctx context.Context, enumScope resourcev2.QueryScope, clauses []estateInventoryClause) ([]estateInventoryClause, bool, error) {
	covered := false
	for _, get := range typ.descriptor.Capabilities {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if get.Operation != resourcev2.OperationGet {
			continue
		}
		scope, whole, err := typ.qualifyScope(ctx, enumScope, get.Scope, true)
		if err != nil {
			return nil, false, err
		}
		covered = covered || whole
		if scope == nil || slices.ContainsFunc(clauses, func(v estateInventoryClause) bool {
			return slices.EqualFunc(v.scope, scope, sameEstateInventoryConstraint)
		}) {
			continue
		}
		clauses = append(clauses, estateInventoryClause{scope: scope, count: 1, axes: nil, blocked: false, denied: false})
	}
	return clauses, covered, nil
}

func (c *controller) discoverEstateInventoryClauses(ctx context.Context, builder *estateInventoryPlanBuilder, typ estateInventoryType, clauses []estateInventoryClause, coverage estateInventoryClauseCoverage) (estateInventoryClauseCoverage, error) {
	for i := range clauses {
		clause := &clauses[i]
		if err := c.discoverEstateInventoryAxes(ctx, builder, typ, clause); err != nil {
			return coverage, err
		}
		switch {
		case clause.denied:
			coverage.denied++
		case clause.blocked || slices.ContainsFunc(clause.axes, func(axis estateInventoryAxis) bool { return axis.limited }):
			coverage.partial++
		}
	}
	return coverage, nil
}

// Qualify the policy against an Enumerate grant or the resulting selector
// against a Get grant. An exact Get cannot infer a query-only coordinate.
func (typ estateInventoryType) qualifyScope(ctx context.Context, selected, capability resourcev2.QueryScope, exact bool) (resourcev2.QueryScope, bool, error) {
	scope, whole := selected, true
	for i, want := range selected {
		allowed := estateInventoryConstraint(capability, want.Dimension)
		switch ctxErr := ctx.Err(); {
		case ctxErr != nil:
			return nil, false, ctxErr
		case allowed.Match == resourcev2.ScopeAny:
			continue
		case exact && typ.identity[i].Name == "":
			return nil, false, nil
		case want.Values == allowed.Values, want.Values != nil && len(*want.Values) == 0:
			continue
		case len(*allowed.Values) == 0:
			return nil, false, nil
		}
		if want.Values != nil {
			values, err := intersectEstateInventoryValues(ctx, *want.Values, *allowed.Values, true)
			if err != nil {
				return nil, false, err
			}
			if len(values) == len(*want.Values) {
				continue
			}
			allowed.Values = &values
		}
		if len(*allowed.Values) == 0 {
			return nil, false, nil
		}
		if whole {
			scope, whole = slices.Clone(scope), false
		}
		scope[i] = allowed
	}
	return scope, whole, nil
}

func estateInventoryConstraintContains(allowed, want resourcev2.ScopeConstraint) bool {
	if allowed.Match == resourcev2.ScopeAny {
		return true
	}
	if want.Values == nil {
		return false
	}
	for _, value := range *want.Values {
		if !slices.Contains(*allowed.Values, value) {
			return false
		}
	}
	return true
}

func estateInventoryConstraint(scope resourcev2.QueryScope, dimension string) resourcev2.ScopeConstraint {
	if i := slices.IndexFunc(scope, func(c resourcev2.ScopeConstraint) bool { return c.Dimension == dimension }); i >= 0 {
		return scope[i]
	}
	return resourcev2.ScopeConstraint{Dimension: dimension, Match: resourcev2.ScopeAny, Values: nil}
}

const (
	estateInventorySmallSelection = 8
	estateInventoryValueBatch     = 256
)

type estateInventoryValueMembership struct {
	direct  []string
	matches map[string]bool
}

func (membership estateInventoryValueMembership) contains(value string) bool {
	if membership.matches != nil {
		return membership.matches[value]
	}
	return membership.direct == nil || slices.Contains(membership.direct, value)
}

func newEstateInventoryValueMembership(ctx context.Context, values, selected []string) (estateInventoryValueMembership, error) {
	var membership estateInventoryValueMembership
	if err := ctx.Err(); err != nil {
		return membership, err
	}
	if len(selected) <= estateInventorySmallSelection {
		membership.direct = selected
		return membership, nil
	}
	// Index the smaller list. If it is the input, mark matches while
	// scanning the selection instead of allocating in proportion to it.
	indexed, isSelection := selected, len(selected) <= len(values)
	if !isSelection {
		indexed = values
	}
	membership.matches = make(map[string]bool, len(indexed))
	for chunk := range slices.Chunk(indexed, estateInventoryValueBatch) {
		if err := ctx.Err(); err != nil {
			return membership, err
		}
		for _, value := range chunk {
			membership.matches[value] = isSelection
		}
	}
	if isSelection {
		return membership, nil
	}
	missing := len(membership.matches)
	for chunk := range slices.Chunk(selected, estateInventoryValueBatch) {
		if err := ctx.Err(); err != nil {
			return membership, err
		}
		for _, value := range chunk {
			if found, indexed := membership.matches[value]; indexed && !found {
				membership.matches[value] = true
				missing--
			}
		}
		if missing == 0 {
			break
		}
	}
	return membership, nil
}

func intersectEstateInventoryValues(ctx context.Context, values, selected []string, allowEmpty bool) ([]string, error) {
	switch {
	case len(values) == 0 || selected == nil && allowEmpty:
		return values, ctx.Err()
	case selected != nil && len(selected) == 0:
		return []string{}, ctx.Err()
	}
	membership, err := newEstateInventoryValueMembership(ctx, values, selected)
	if err != nil {
		return nil, err
	}
	// Reuse an untouched prefix. Copy only when a retained value follows
	// a gap, and leave the provider's input order and storage untouched.
	out := []string{}
	prefix := len(values)
	for i, value := range values {
		if i%estateInventoryValueBatch == 0 {
			if scanErr := ctx.Err(); scanErr != nil {
				return nil, scanErr
			}
		}
		switch {
		case !allowEmpty && value == "", !membership.contains(value):
			prefix = min(prefix, i)
		case i > prefix:
			if len(out) == 0 {
				out = append(make([]string, 0, prefix+1), values[:prefix]...)
			}
			out = append(out, value)
		}
	}
	if len(out) == 0 && prefix != 0 {
		out = values[:prefix:prefix]
	}
	return out, ctx.Err()
}

func (c *controller) discoverEstateInventoryAxes(ctx context.Context, builder *estateInventoryPlanBuilder, typ estateInventoryType, clause *estateInventoryClause) error {
	for i, constraint := range clause.scope {
		if typ.identity[i].Name == "" || typ.whole && constraint.Match == resourcev2.ScopeAny {
			continue
		}
		axis, err := c.estateInventoryAxisSelection(ctx, builder, typ, i, constraint)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			code := estateInventoryErrorCode(err)
			_, denied := sourceFailureClass(err)
			switch {
			case code == scopeCodeConnectionNotStarted:
				return err
			case code == scopeCodeUnsupported && !denied && typ.partition < 0 && builder.batch.rules == nil:
				// Discovery is optional. Only the already-declared Any may
				// remain broad; a refusal or a failed discovery never widens.
				continue
			default:
				clause.blocked, clause.denied = true, denied
				return nil
			}
		}
		clause.addAxis(axis)
	}
	return nil
}

func (c *controller) estateInventoryAxisSelection(ctx context.Context, builder *estateInventoryPlanBuilder, typ estateInventoryType, index int, constraint resourcev2.ScopeConstraint) (estateInventoryAxis, error) {
	var axis estateInventoryAxis
	axis.index = index
	dimension := typ.descriptor.QueryDimensions[index]
	allowEmpty := dimension.AllowEmpty && typ.identity[index].AllowEmpty
	if constraint.Match == resourcev2.ScopeOneOf && (index != typ.partition || len(*constraint.Values) == 0) {
		var err error
		axis.values, err = intersectEstateInventoryValues(ctx, *constraint.Values, nil, allowEmpty)
		return axis, err
	}
	values := c.discoverEstateInventoryValues(ctx, builder, constraint.Dimension)
	if values.err != nil {
		return axis, values.err
	}
	var selected []string
	if constraint.Values != nil {
		selected = *constraint.Values
	}
	var err error
	axis.values, err = intersectEstateInventoryValues(ctx, values.list, selected, allowEmpty)
	axis.limited = values.limited
	return axis, err
}

func (clause *estateInventoryClause) addAxis(axis estateInventoryAxis) {
	clause.axes = append(clause.axes, axis)
	size := uint64(len(axis.values))
	if size != 0 && clause.count > math.MaxUint64/size {
		clause.count = math.MaxUint64
	} else {
		clause.count *= size
	}
}

func (clause estateInventoryClause) accepts(scope resourcev2.QueryScope, running bool) bool {
	if clause.denied || (running && clause.blocked) || len(scope) != len(clause.scope) {
		return false
	}
	for _, want := range scope {
		have := estateInventoryConstraint(clause.scope, want.Dimension)
		if !estateInventoryConstraintContains(have, want) {
			return false
		}
	}
	for _, axis := range clause.axes {
		want := estateInventoryConstraint(scope, clause.scope[axis.index].Dimension)
		if want.Values == nil || len(*want.Values) != 1 || (running || !axis.limited) && !slices.Contains(axis.values, (*want.Values)[0]) {
			return false
		}
	}
	return true
}

func estateInventoryAcceptsScope(clauses []estateInventoryClause, scope resourcev2.QueryScope, running bool) bool {
	return slices.ContainsFunc(clauses, func(clause estateInventoryClause) bool {
		return clause.accepts(scope, running)
	})
}

func (c *controller) discoverEstateInventoryValues(ctx context.Context, builder *estateInventoryPlanBuilder, dimension string) estateInventoryValues {
	if known, ok := builder.discovered[dimension]; ok {
		return known
	}
	// A stalled dimension cannot monopolize setup or discard independent kinds.
	timeout := estateInventoryScopeTimeout
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= estateInventoryBackoff {
			// Keep time to apply confirmed withdrawals. An unchecked axis
			// does not contradict a previously admitted scope.
			var unavailable estateInventoryValues
			unavailable.err = context.DeadlineExceeded
			return unavailable
		}
		timeout = min(timeout, remaining/estateInventoryScopeTimeDivisor)
	}
	scopeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var values estateInventoryValues
	values.list, values.err = c.estateInventoryScopeValues(scopeCtx, builder.batch.lane.key.pluginID, dimension, builder.catalog)
	if values.err == nil {
		var charge int
		values, charge = boundEstateInventoryValues(values.list, builder.valueBytes)
		builder.valueBytes -= charge
	}
	if builder.discovered == nil {
		builder.discovered = make(map[string]estateInventoryValues)
	}
	builder.discovered[dimension] = values
	return values
}

func (plan *estateInventoryPlan) retireKind(registered []*inventorySearchScope) {
	for _, prior := range registered {
		plan.retireScope(prior)
	}
}

type estateInventoryValues struct {
	list    []string
	err     error
	limited bool
	digest  [sha256.Size]byte
}

// Charge advertised values before sharing them among types in a route plan.
// An oversized reply is not availability evidence and cannot retire old proofs.
func boundEstateInventoryValues(values []string, budget int) (estateInventoryValues, int) {
	const stringHeaderBytes = 16
	limit := func() (estateInventoryValues, int) {
		var unavailable estateInventoryValues
		unavailable.err = resourcev2.NewError("RESOURCE_LIMIT", "Inventory scope values exceed the route budget.")
		return unavailable, 0
	}
	if len(values) > budget/stringHeaderBytes {
		return limit()
	}
	cost, kept := 0, 0
	sortedUnique := true
	for i, value := range values {
		if i != 0 && values[i-1] >= value {
			sortedUnique = false
		}
		if len(value) > maxObservedSearchKeyBytes || !utf8.ValidString(value) {
			continue
		}
		cost += len(value) + stringHeaderBytes
		if cost > budget {
			return limit()
		}
		kept++
	}
	limited := kept != len(values)
	if limited || !sortedUnique || cap(values)-len(values) > (budget-cost)/stringHeaderBytes {
		compact := make([]string, 0, kept)
		for _, value := range values {
			if len(value) <= maxObservedSearchKeyBytes && utf8.ValidString(value) {
				compact = append(compact, strings.Clone(value))
			}
		}
		slices.Sort(compact)
		values = slices.Compact(compact)
	} else {
		cost += (cap(values) - len(values)) * stringHeaderBytes
	}
	var bounded estateInventoryValues
	bounded.list, bounded.limited = values, limited
	return bounded, cost
}

// Every advertised query dimension must be explicitly bound. A catalog adding
// an identity dimension, or promoting a query dimension to one, fails closed.
func (typ *estateInventoryType) bindPolicy(rule *EstateInventoryRule) bool {
	used := 0
	for i, want := range typ.binding {
		partition := want.Dimension == rule.PartitionDimension
		if index := slices.IndexFunc(rule.Scope, func(c resourcev2.ScopeConstraint) bool { return c.Dimension == want.Dimension }); index >= 0 {
			typ.binding[i] = rule.Scope[index]
			used++
		} else if !partition {
			return false
		}
		identity := typ.identity[i].Name != ""
		constraint := typ.binding[i]
		switch {
		case partition:
			if !identity {
				return false
			}
			typ.partition = i
		case identity:
			if constraint.Match != resourcev2.ScopeOneOf || constraint.Values == nil || len(*constraint.Values) != 1 {
				return false
			}
		default:
			if constraint.Match != resourcev2.ScopeAny {
				return false
			}
		}
	}
	return used == len(rule.Scope) && (typ.partition < 0) == (rule.PartitionDimension == "")
}

func (c *controller) estateInventoryScopeValues(ctx context.Context, pluginID, dimension string, plan *estateInventoryCatalog) ([]string, error) {
	route := plan.route
	ctx, err := c.admit(ctx, "resource.ScopeValues", scopeValuesInvocationTarget(pluginID, route, dimension))
	if err != nil {
		return nil, err
	}
	provider, generation, ctx, cleanup, err := c.operationGenerationExpected(ctx, pluginID, route, &plan.admission)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	browser, ok := provider.(resourcev2.ScopeValuesProvider)
	if !ok {
		return nil, resourcev2.NewError("UNSUPPORTED", "Scope value discovery is not supported.")
	}
	return c.readScopeValues(ctx, pluginID, route, dimension, browser, generation, plan.catalog, plan)
}

type estateInventoryPartitionCursor struct {
	next       []uint64
	turn, pass int
}

// Schedule combinations lazily. An axis can have many values and their
// Cartesian product need not fit in memory. Visit supported clauses in turns.
type estateInventoryWalk struct {
	cursor estateInventoryPartitionCursor
	left   []uint64
	cold   bool
}

func newEstateInventoryWalk(clauses []estateInventoryClause, cursor estateInventoryPartitionCursor) estateInventoryWalk {
	var walk estateInventoryWalk
	walk.cursor, walk.left = cursor, make([]uint64, len(clauses))
	walk.cursor.next = make([]uint64, len(clauses))
	copy(walk.cursor.next, cursor.next)
	for i, clause := range clauses {
		if !clause.blocked {
			walk.left[i] = clause.count
		}
	}
	return walk
}

func (walk *estateInventoryWalk) next(clauses []estateInventoryClause) resourcev2.QueryScope {
	for offset := range clauses {
		i := (walk.cursor.turn + offset) % len(clauses)
		if walk.left[i] == 0 {
			continue
		}
		clause := clauses[i]
		at := walk.cursor.next[i]
		if walk.cold {
			walk.cursor.next[i] = at + 1
		} else {
			at %= clause.count
			walk.cursor.next[i] = (at + 1) % clause.count
		}
		walk.cursor.turn = (i + 1) % len(clauses)
		walk.left[i]--
		scope := clause.scope
		if len(clause.axes) != 0 {
			scope = slices.Clone(scope)
		}
		for _, axis := range clause.axes {
			size := uint64(len(axis.values))
			value := axis.values[at%size]
			at /= size
			scope[axis.index] = resourcev2.ScopeConstraint{Dimension: scope[axis.index].Dimension, Match: resourcev2.ScopeOneOf, Values: new([]string{strings.Clone(value)})}
		}
		return scope
	}
	return nil
}

func (c *controller) selectEstateInventoryScopes(ctx context.Context, plan *estateInventoryPlan, builder *estateInventoryPlanBuilder, typ estateInventoryType, clauses []estateInventoryClause, limit int) {
	batch := builder.batch
	kind := typ.descriptor.Type
	start := len(plan.scopes)
	if len(clauses) == 1 && !clauses[0].blocked && len(clauses[0].axes) == 0 {
		c.addEstateInventoryTarget(ctx, plan, builder, typ, clauses[0].scope, start, nil)
		return
	}
	warm := estateInventoryWarmJobs(batch, typ, clauses)
	cursor := batch.partitionCursors[kind]
	walk := newEstateInventoryWalk(clauses, cursor)
	warmSlots := limit
	if !batch.refreshOnly && (limit != 1 || cursor.pass%estateInventoryColdDivisor == estateInventoryColdDivisor-1) {
		warmSlots -= max(1, limit/estateInventoryColdDivisor)
	}
	warmSlots = min(warmSlots, len(warm))
	for _, job := range warm[:warmSlots] {
		c.addEstateInventoryTarget(ctx, plan, builder, typ, job.scope.resolved.Target.Scope, start, nil)
	}
	seen := make(map[string]struct{}, limit+len(warm))
	for _, job := range warm {
		seen[job.scope.key.query] = struct{}{}
	}
	for attempts := 0; len(plan.scopes)-start < limit && attempts < limit+len(warm)+len(clauses) && ctx.Err() == nil; attempts++ {
		scope := walk.next(clauses)
		if scope == nil {
			break
		}
		c.addEstateInventoryTarget(ctx, plan, builder, typ, scope, start, seen)
	}
	for _, job := range warm[warmSlots:] {
		if len(plan.scopes)-start == limit {
			break
		}
		c.addEstateInventoryTarget(ctx, plan, builder, typ, job.scope.resolved.Target.Scope, start, nil)
	}
	if slices.ContainsFunc(walk.left, func(n uint64) bool { return n != 0 }) && (uint64(len(seen)) < sumEstateInventoryChoices(clauses) || len(warm) > limit) {
		plan.rotateEstateInventoryPartition(kind, walk.cursor)
	}
}

func estateInventoryWarmJobs(batch *estateInventoryBatch, typ estateInventoryType, clauses []estateInventoryClause) []*estateInventoryJob {
	var warm []*estateInventoryJob
	for _, job := range batch.jobs {
		if job.scope.key.typ == typ.descriptor.Type && job.scope.key.representation == typ.representation && job.lastAdmitted != 0 &&
			estateInventoryAcceptsScope(clauses, job.scope.resolved.Target.Scope, true) {
			warm = append(warm, job)
		}
	}
	return warm
}

func (plan *estateInventoryPlan) rotateEstateInventoryPartition(kind string, cursor estateInventoryPartitionCursor) {
	plan.partial++
	if plan.cursors == nil {
		plan.cursors = make(map[string]estateInventoryPartitionCursor)
	}
	cursor.pass++
	plan.cursors[kind] = cursor
}

func sumEstateInventoryChoices(clauses []estateInventoryClause) uint64 {
	var total uint64
	for _, clause := range clauses {
		if !clause.blocked {
			if clause.count >= math.MaxUint64-total {
				return math.MaxUint64
			}
			total += clause.count
		}
	}
	return total
}

func (c *controller) addEstateInventoryTarget(ctx context.Context, plan *estateInventoryPlan, builder *estateInventoryPlanBuilder, typ estateInventoryType, scope resourcev2.QueryScope, start int, seen map[string]struct{}) {
	catalog := builder.catalog
	descriptor := typ.descriptor
	pluginID, name := builder.batch.lane.key.pluginID, descriptor.Type
	authority := catalog.authorities[name]
	if authority.Authority == "" || resourcev2.ValidateScope(scope, descriptor.QueryDimensions) != nil {
		plan.partial++
		return
	}
	target := readTarget(pluginID, resourcev2.ReadTarget{
		Route: catalog.route, Type: name, Provider: catalog.catalog.Provider, Authority: authority.Authority, Scope: scope, Representation: typ.representation,
	})
	query := target.Scope["query-scope"]
	if seen != nil {
		if _, tried := seen[query]; tried {
			return
		}
		seen[query] = struct{}{}
	}
	shape := inventorySearchShape{identities: descriptor.IdentityDimensions}
	key := estateInventoryScopeKey{name, typ.representation, query}
	for _, previous := range plan.scopes[start:] {
		if previous.key == key {
			return
		}
	}
	kindName := typ.kindName
	if len(pluginID)+len(catalog.route.Connection)+len(name)+len(authority.Authority)+len(catalog.catalog.Provider)+
		len(query)+len(kindName)+len(catalog.stamp.revision)+len(typ.representation) > maxObservedSearchKeyBytes {
		plan.partial++
		return
	}
	whole := typ.listsWhole(scope)
	if _, admissionErr := c.admit(ctx, "resource.ResolveTarget", target); admissionErr != nil {
		if whole {
			plan.refused = append(plan.refused, name)
		} else {
			plan.denied++
		}
		plan.retireQuery(builder.held[name].scopes, key)
		return
	}
	request := ResolveTargetRequest{Route: catalog.route, Type: name, Representation: typ.representation, Scope: scope}
	resolved := resolvedReadTarget(request, catalog.catalog, authority, scope, typ.representation)
	plan.scopes = append(plan.scopes, estateInventoryScope{
		resolved: resolved, stamp: catalog.stamp, proof: catalog.proof, shape: shape, kindName: kindName, key: key, whole: whole,
	})
}

var errEstateInventoryReset = resourcev2.NewError(scopeCodeResetRequired, "Inventory route or catalog changed.")
