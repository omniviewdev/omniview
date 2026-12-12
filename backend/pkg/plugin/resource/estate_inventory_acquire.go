package resource

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// MaxEstateInventoryRulesPerPlugin bounds the host-reviewed native allowlist.
	MaxEstateInventoryRulesPerPlugin = 32
	estateInventoryScopesPerRoute    = 128
	estateInventoryScopeValuesBudget = 1 << 20
	estateInventoryScopeTimeout      = 2 * time.Second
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
	kindName string
	key      estateInventoryScopeKey
}

type estateInventoryScopeKey struct{ typ, representation, query string }

type estateInventoryPlan struct {
	scopes          []estateInventoryScope
	retired         []estateInventoryScopeKey
	cursors         map[string]estateInventoryPartitionCursor
	partial, denied int
}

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
	var plugin string
	var rules []EstateInventoryRule
	eligible := routes[:0]
	for _, route := range routes {
		if plugin != route.key.pluginID {
			plugin = route.key.pluginID
			rules = reviewedEstateInventoryRules(plugin, policy(plugin))
		}
		if len(rules) != 0 {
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
	if g == nil || c.plugins[key.pluginID] != g || g.provider == nil || g.ctx == nil || g.ctx.Err() != nil || g.sourceChanging[key.connectionID] {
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
	if len(candidates) > MaxEstateInventoryRulesPerPlugin {
		return nil
	}
	var out []EstateInventoryRule
	for i, rule := range candidates {
		if rule.PluginID != pluginID || rule.ResourceType == "" || rule.Representation == "" || resourcev2.ValidateScope(rule.Scope) != nil {
			continue
		}
		// Multiple policies for one type could overlap the same object and mask
		// independent permission changes. Reject both rather than guessing precedence.
		duplicate := func(r EstateInventoryRule) bool { return r.PluginID == pluginID && r.ResourceType == rule.ResourceType }
		if slices.ContainsFunc(candidates[:i], duplicate) || slices.ContainsFunc(candidates[i+1:], duplicate) {
			continue
		}
		out = append(out, rule)
	}
	return out
}

type estateInventoryCatalog struct {
	route       resourcev2.AccessRoute
	admission   catalogAdmission
	catalog     resourcev2.Catalog
	stamp       observedSearchCatalog
	authorities map[string]AuthorityResolution
	proof       *inventoryCatalogProof
}

func (c *controller) openEstateInventoryCatalog(ctx context.Context, batch *estateInventoryBatch) (context.Context, estateInventoryCatalog, error) {
	var bound estateInventoryCatalog
	if !c.searchObservations.inventoryReady() {
		return ctx, bound, errInventoryStorage
	}
	c.sources.mu.Lock()
	_, retired := c.sources.retiredOwners[batch.window.principal.Owner()]
	c.sources.mu.Unlock()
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
	bound.admission, bound.catalog, err = c.routeCatalogExpected(ctx, pluginID, bound.route, &batch.admission)
	if err != nil {
		return ctx, bound, err
	}
	epochCtx := context.WithValue(ctx, sourceEpochKey{}, bound.admission.epoch)
	authorities, err := c.resolveCatalogAuthoritySet(epochCtx, pluginID, bound.route, bound.catalog, bound.admission, nil)
	if err != nil {
		return ctx, bound, err
	}
	bound.stamp = c.observedSearchCatalogState(epochCtx, pluginID, bound.admission.generation, bound.route)
	if bound.stamp != authorities.stamp {
		return ctx, bound, errEstateInventoryReset
	}
	bound.authorities = authorities.byType
	if digest, ok := inventoryCatalogFingerprint(bound.catalog); ok {
		bound.proof = &inventoryCatalogProof{digest: digest, publication: authorities.publication}
	}
	return ctx, bound, nil
}

type estateInventoryPlanBuilder struct {
	catalog    *estateInventoryCatalog
	batch      *estateInventoryBatch
	discovered map[string]estateInventoryValues
	valueBytes int
	registered []*inventorySearchScope
}

func (c *controller) planEstateInventory(ctx context.Context, batch *estateInventoryBatch) (estateInventoryPlan, error) {
	var empty, plan estateInventoryPlan
	ctx, catalog, err := c.openEstateInventoryCatalog(ctx, batch)
	if err != nil {
		return empty, err
	}
	if catalog.catalog.Coverage.Kind != readCoverageComplete {
		plan.partial++
	}
	var builder estateInventoryPlanBuilder
	builder.catalog, builder.batch, builder.valueBytes = &catalog, batch, estateInventoryScopeValuesBudget
	builder.registered = c.estateInventoryRegisteredScopes(batch)
	for i := range batch.rules {
		rule := batch.rules[(batch.ruleTurn+i)%len(batch.rules)]
		remaining := batch.scopeBudget - len(plan.scopes)
		if remaining == 0 {
			plan.partial++
			break
		}
		// Share slots among kinds before taking another large partition set.
		rulesLeft := len(batch.rules) - i
		limit := (remaining + rulesLeft - 1) / rulesLeft
		if ruleErr := c.planEstateInventoryRule(ctx, &plan, &builder, rule, limit, rulesLeft); ruleErr != nil {
			return empty, ruleErr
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

func (catalog *estateInventoryCatalog) reviewedType(rule EstateInventoryRule) *resourcev2.ResourceType {
	types := catalog.catalog.Types
	i := slices.IndexFunc(types, func(d resourcev2.ResourceType) bool { return d.Type == rule.ResourceType })
	if i < 0 {
		return nil
	}
	descriptor := &types[i]
	if !slices.ContainsFunc(descriptor.Representations, func(r resourcev2.Representation) bool { return r.ID == rule.Representation }) ||
		!estateInventorySupports(*descriptor, resourcev2.OperationGet) || !estateInventorySupports(*descriptor, resourcev2.OperationEnumerate) {
		return nil
	}
	return descriptor
}

func (c *controller) planEstateInventoryRule(ctx context.Context, plan *estateInventoryPlan, builder *estateInventoryPlanBuilder, rule EstateInventoryRule, limit, rulesLeft int) error {
	catalog := builder.catalog
	descriptor := catalog.reviewedType(rule)
	if descriptor == nil {
		plan.partial++
		plan.retireKind(builder.registered, rule.ResourceType)
		return nil
	}
	fixed, partition, ok := estateInventoryBinding(*descriptor, rule)
	if !ok {
		plan.partial++
		plan.retireKind(builder.registered, rule.ResourceType)
		return nil
	}
	if partition < 0 {
		c.addEstateInventoryTarget(ctx, plan, rule, *descriptor, fixed, catalog)
		return nil
	}
	if selected := fixed[partition].Values; selected != nil && len(*selected) == 0 {
		plan.retireKind(builder.registered, rule.ResourceType)
		return nil
	}
	values := c.discoverEstateInventoryValues(ctx, builder, rule, rulesLeft)
	if values.err != nil {
		if estateInventoryErrorCode(values.err) == scopeCodeConnectionNotStarted {
			return values.err
		}
		plan.unavailablePartitions(builder.registered, rule.ResourceType, values.err)
		return nil
	}
	if values.limited {
		plan.partial++
	} else {
		plan.retireAbsentPartitions(builder.registered, rule, fixed[partition], values.list)
	}
	for _, value := range plan.selectPartitions(ctx, builder.batch, rule, fixed[partition], values.list, limit) {
		fixed[partition] = resourcev2.ScopeConstraint{Dimension: rule.PartitionDimension, Match: resourcev2.ScopeOneOf, Values: new([]string{strings.Clone(value)})}
		c.addEstateInventoryTarget(ctx, plan, rule, *descriptor, fixed, catalog)
	}
	return nil
}

func (c *controller) discoverEstateInventoryValues(ctx context.Context, builder *estateInventoryPlanBuilder, rule EstateInventoryRule, rulesLeft int) estateInventoryValues {
	dimension := rule.PartitionDimension
	if known, ok := builder.discovered[dimension]; ok {
		return known
	}
	// An unavailable dimension cannot monopolize setup or discard independent kinds.
	deadline, _ := ctx.Deadline()
	scopeCtx, cancel := context.WithTimeout(ctx, min(estateInventoryScopeTimeout, time.Until(deadline)/time.Duration(rulesLeft+1)))
	defer cancel()
	catalog := builder.catalog
	var values estateInventoryValues
	values.list, values.err = c.estateInventoryScopeValues(scopeCtx, rule.PluginID, catalog.route, dimension, catalog.admission, catalog.catalog)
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

func (plan *estateInventoryPlan) unavailablePartitions(registered []*inventorySearchScope, kind string, err error) {
	if _, denied := sourceFailureClass(err); !denied {
		plan.partial++
		return
	}
	plan.denied++
	plan.retireKind(registered, kind)
}

func (plan *estateInventoryPlan) retireKind(registered []*inventorySearchScope, kind string) {
	for _, prior := range registered {
		if prior.key.resourceKey == kind {
			plan.retired = append(plan.retired, prior.planKey())
		}
	}
}

func (plan *estateInventoryPlan) retireAbsentPartitions(registered []*inventorySearchScope, rule EstateInventoryRule, selection resourcev2.ScopeConstraint, values []string) {
	var missing map[string]estateInventoryScopeKey
	for _, scope := range registered {
		if scope.key.resourceKey != rule.ResourceType {
			continue
		}
		for _, entry := range scope.identityScope {
			if entry.Dimension == selection.Dimension {
				if missing == nil {
					missing = make(map[string]estateInventoryScopeKey)
				}
				missing[entry.Value] = scope.planKey()
				break
			}
		}
	}
	for _, value := range values {
		if len(missing) == 0 {
			return
		}
		if selection.Values == nil || slices.Contains(*selection.Values, value) {
			delete(missing, value)
		}
	}
	for _, key := range missing {
		plan.retired = append(plan.retired, key)
	}
}

func estateInventorySupports(descriptor resourcev2.ResourceType, operation resourcev2.Operation) bool {
	return slices.ContainsFunc(descriptor.Capabilities, func(c resourcev2.Capability) bool { return c.Operation == operation })
}

type estateInventoryValues struct {
	list    []string
	err     error
	limited bool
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
	for _, value := range values {
		if len(value) > maxObservedSearchKeyBytes {
			continue
		}
		cost += len(value) + stringHeaderBytes
		if cost > budget {
			return limit()
		}
		kept++
	}
	limited := kept != len(values)
	if limited || cap(values)-len(values) > (budget-cost)/stringHeaderBytes {
		compact := make([]string, 0, kept)
		for _, value := range values {
			if len(value) <= maxObservedSearchKeyBytes {
				compact = append(compact, strings.Clone(value))
			}
		}
		values = compact
	} else {
		cost += (cap(values) - len(values)) * stringHeaderBytes
	}
	return estateInventoryValues{list: values, err: nil, limited: limited}, cost
}

// Every advertised query dimension must be explicitly bound. A catalog adding
// an identity dimension, or promoting a query dimension to one, fails closed.
func estateInventoryBinding(descriptor resourcev2.ResourceType, rule EstateInventoryRule) (resourcev2.QueryScope, int, bool) {
	if !estateInventoryIdentityQueryable(descriptor) {
		return nil, -1, false
	}
	scope := make(resourcev2.QueryScope, 0, len(descriptor.QueryDimensions))
	partition := -1
	used := 0
	for _, dimension := range descriptor.QueryDimensions {
		identity := slices.ContainsFunc(descriptor.IdentityDimensions, func(d resourcev2.Dimension) bool { return d.Name == dimension.Name })
		index := slices.IndexFunc(rule.Scope, func(c resourcev2.ScopeConstraint) bool { return c.Dimension == dimension.Name })
		if index >= 0 {
			used++
		}
		if dimension.Name == rule.PartitionDimension {
			if !identity {
				return nil, -1, false
			}
			partition = len(scope)
			constraint := resourcev2.ScopeConstraint{Dimension: dimension.Name, Match: resourcev2.ScopeAny, Values: nil}
			if index >= 0 {
				constraint = rule.Scope[index]
			}
			scope = append(scope, constraint)
			continue
		}
		if index < 0 {
			return nil, -1, false
		}
		constraint := rule.Scope[index]
		if !fixedEstateInventoryConstraint(constraint, identity) {
			return nil, -1, false
		}
		scope = append(scope, constraint)
	}
	if used != len(rule.Scope) || (partition < 0) != (rule.PartitionDimension == "") {
		return nil, -1, false
	}
	return scope, partition, true
}

func estateInventoryIdentityQueryable(descriptor resourcev2.ResourceType) bool {
	for _, identity := range descriptor.IdentityDimensions {
		if !slices.ContainsFunc(descriptor.QueryDimensions, func(d resourcev2.Dimension) bool { return d.Name == identity.Name }) {
			return false
		}
	}
	return true
}

func fixedEstateInventoryConstraint(constraint resourcev2.ScopeConstraint, identity bool) bool {
	if !identity {
		return constraint.Match == resourcev2.ScopeAny
	}
	return constraint.Match == resourcev2.ScopeOneOf && constraint.Values != nil && len(*constraint.Values) == 1
}

func (c *controller) estateInventoryScopeValues(ctx context.Context, pluginID string, route resourcev2.AccessRoute, dimension string, admission catalogAdmission, catalog resourcev2.Catalog) ([]string, error) {
	ctx, err := c.admit(ctx, "resource.ScopeValues", scopeValuesInvocationTarget(pluginID, route, dimension))
	if err != nil {
		return nil, err
	}
	provider, generation, ctx, cleanup, err := c.operationGenerationExpected(ctx, pluginID, route, &admission)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	browser, ok := provider.(resourcev2.ScopeValuesProvider)
	if !ok {
		return nil, resourcev2.NewError("UNSUPPORTED", "Scope value discovery is not supported.")
	}
	return c.readScopeValues(ctx, pluginID, route, dimension, browser, generation, catalog)
}

type estateInventoryPartitionCursor struct{ index, pass int }

type estateInventoryPartitionCandidate struct {
	value string
	next  int
}

// Keep most slots for retained proofs, and rotate the cold slots through the
// advertised values. Omission by this budget is not evidence of withdrawal.
func (plan *estateInventoryPlan) selectPartitions(ctx context.Context, batch *estateInventoryBatch, rule EstateInventoryRule, selection resourcev2.ScopeConstraint, values []string, limit int) []string {
	earlier := previousEstateInventoryPartitions(batch.jobs, rule.ResourceType, selection.Dimension)
	cursor := batch.partitionCursors[rule.ResourceType]
	warm, cold, cut := collectEstateInventoryPartitions(ctx, selection, values, earlier, cursor.index, limit)
	if ctx.Err() != nil {
		return nil
	}
	cut = cut || len(warm)+len(cold) > limit
	if cut {
		plan.partial++
	}
	nWarm, nCold := estateInventoryPartitionSlots(batch.refreshOnly, cursor.pass, limit, len(warm), len(cold))
	selected := make([]string, 0, nWarm+nCold)
	for _, item := range warm[:nWarm] {
		selected = append(selected, item.value)
	}
	for _, item := range cold[:nCold] {
		selected = append(selected, item.value)
	}
	if cut || cursor.pass != 0 {
		plan.advancePartitionCursor(rule.ResourceType, cursor, len(values), cold[:nCold])
	}
	return selected
}

func previousEstateInventoryPartitions(jobs []*estateInventoryJob, kind, dimension string) map[string]*estateInventoryJob {
	var earlier map[string]*estateInventoryJob
	for _, job := range jobs {
		if job.scope.key.typ != kind {
			continue
		}
		scope := job.scope.resolved.Target.Scope
		i := slices.IndexFunc(scope, func(c resourcev2.ScopeConstraint) bool { return c.Dimension == dimension })
		if i < 0 || scope[i].Values == nil || len(*scope[i].Values) != 1 {
			continue
		}
		if earlier == nil {
			earlier = make(map[string]*estateInventoryJob)
		}
		earlier[(*scope[i].Values)[0]] = job
	}
	return earlier
}

func collectEstateInventoryPartitions(ctx context.Context, selection resourcev2.ScopeConstraint, values []string, earlier map[string]*estateInventoryJob, start, limit int) ([]estateInventoryPartitionCandidate, []estateInventoryPartitionCandidate, bool) {
	seen := make(map[string]struct{}, min(len(values), limit))
	var warm, cold []estateInventoryPartitionCandidate
	cut := false
	for offset := range values {
		if ctx.Err() != nil {
			return nil, nil, false
		}
		i := (start + offset) % len(values)
		value := values[i]
		if selection.Values != nil && !slices.Contains(*selection.Values, value) {
			continue
		}
		if _, duplicate := seen[value]; duplicate {
			continue
		}
		job := earlier[value]
		delete(earlier, value)
		bucket := &cold
		if job != nil && job.lastAdmitted > 0 && job.state != estateInventoryDenied {
			bucket = &warm
		}
		if len(*bucket) == limit {
			cut = true
			continue
		}
		seen[value] = struct{}{}
		*bucket = append(*bucket, estateInventoryPartitionCandidate{value: value, next: i + 1})
	}
	return warm, cold, cut
}

func estateInventoryPartitionSlots(refreshOnly bool, pass, limit, warm, cold int) (int, int) {
	warmSlots := limit
	if !refreshOnly && cold != 0 {
		warmSlots -= max(1, limit/estateInventoryColdDivisor)
		if limit == 1 && pass%estateInventoryColdDivisor != estateInventoryColdDivisor-1 {
			warmSlots = 1
		}
	}
	nCold := min(cold, limit-min(warm, warmSlots))
	return min(warm, limit-nCold), nCold
}

func (plan *estateInventoryPlan) advancePartitionCursor(kind string, cursor estateInventoryPartitionCursor, values int, sampledCold []estateInventoryPartitionCandidate) {
	cursor.pass++
	cursor.index++
	if len(sampledCold) != 0 {
		cursor.index = sampledCold[len(sampledCold)-1].next
	}
	if values != 0 {
		cursor.index %= values
	}
	if plan.cursors == nil {
		plan.cursors = make(map[string]estateInventoryPartitionCursor)
	}
	plan.cursors[kind] = cursor
}

func (c *controller) addEstateInventoryTarget(ctx context.Context, plan *estateInventoryPlan, rule EstateInventoryRule, descriptor resourcev2.ResourceType, scope resourcev2.QueryScope, catalog *estateInventoryCatalog) {
	authority := catalog.authorities[rule.ResourceType]
	request := ResolveTargetRequest{Route: catalog.route, Type: rule.ResourceType, Representation: rule.Representation, Scope: scope}
	normalized, representation, err := resolveTargetBinding(descriptor, request)
	if err != nil || !getCoversScope(descriptor, normalized) || authority.Authority == "" {
		plan.partial++
		return
	}
	resolved := resolvedReadTarget(request, catalog.catalog, authority, normalized, representation)
	target := readTarget(rule.PluginID, resolved.Target)
	query := target.Scope["query-scope"]
	kindName := descriptor.DisplayName
	if len(kindName) > maxObservedSearchNameBytes {
		kindName = ""
	}
	if len(rule.PluginID)+len(catalog.route.Connection)+len(rule.ResourceType)+len(authority.Authority)+len(catalog.catalog.Provider)+
		len(query)+len(kindName)+len(catalog.stamp.revision)+len(representation) > maxObservedSearchKeyBytes {
		plan.partial++
		return
	}
	key := estateInventoryScopeKey{resolved.Target.Type, resolved.Target.Representation, query}
	if _, admissionErr := c.admit(ctx, "resource.ResolveTarget", target); admissionErr != nil {
		plan.denied++
		plan.retired = append(plan.retired, key)
		return
	}
	plan.scopes = append(plan.scopes, estateInventoryScope{
		resolved: resolved, stamp: catalog.stamp, proof: catalog.proof, kindName: kindName,
		key: key,
	})
}

var errEstateInventoryReset = resourcev2.NewError(scopeCodeResetRequired, "Inventory route or catalog changed.")
