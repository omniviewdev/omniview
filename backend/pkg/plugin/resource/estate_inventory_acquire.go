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
	estateInventoryScopesPerRoute = 128
	estateInventoryScopeValuesBudget = 1 << 20
)

type estateInventoryRoute struct {
	key observedSearchRouteKey
	admission catalogAdmission
	rules []EstateInventoryRule
}

type estateInventoryScope struct {
	resolved ResolvedTarget
	stamp observedSearchCatalog
	kindName string
	key estateInventoryScopeKey
}

type estateInventoryScopeKey struct{ typ, representation, query string }

type estateInventoryPlan struct {
	scopes []estateInventoryScope
	retired []estateInventoryScopeKey
	cursors map[string]estateInventoryPartitionCursor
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
				routes = append(routes, estateInventoryRoute{key: key, admission: admission})
			}
		}
	}
	c.connsMu.RUnlock()
	c.pluginsMu.RUnlock()
	slices.SortFunc(routes, func(a, b estateInventoryRoute) int {
		if order := cmp.Compare(a.key.pluginID, b.key.pluginID); order != 0 {
			return order
		}
		return cmp.Compare(a.key.connectionID, b.key.connectionID)
	})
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

func (c *controller) planEstateInventory(ctx context.Context, batch *estateInventoryBatch) (estateInventoryPlan, error) {
	var plan estateInventoryPlan
	c.sources.mu.Lock()
	_, retired := c.sources.retiredOwners[batch.window.principal.Owner()]
	c.sources.mu.Unlock()
	if retired {
		return plan, errEstateInventoryReset
	}
	if !c.estateInventoryCurrent(batch, observedSearchCatalog{}) {
		return plan, errEstateInventoryReset
	}
	pluginID := batch.lane.key.pluginID
	route := resourcev2.AccessRoute{Connection: batch.lane.key.connectionID}
	target := invocation.Target{Provider: pluginID, Connection: route.Connection}
	ctx, err := c.admit(ctx, inventoryAttachOperation, target)
	if err != nil {
		return plan, err
	}
	ctx, err = c.admit(ctx, "resource.Catalog", target)
	if err != nil {
		return plan, err
	}
	admission, catalog, err := c.routeCatalogExpected(ctx, pluginID, route, &batch.admission)
	if err != nil {
		return plan, err
	}
	epochCtx := context.WithValue(ctx, sourceEpochKey{}, admission.epoch)
	authorities, err := c.resolveCatalogAuthorities(epochCtx, pluginID, route, catalog, admission)
	if err != nil {
		return plan, err
	}
	stamp := c.observedSearchCatalogState(epochCtx, pluginID, admission.generation, route)
	if stamp.revision != catalog.Revision {
		return plan, errEstateInventoryReset
	}
	if catalog.Coverage.Kind != "complete" {
		plan.partial++
	}
	var discovered map[string]estateInventoryValues
	valueBytes := estateInventoryScopeValuesBudget
	for i := range batch.rules {
		rule := batch.rules[(batch.ruleTurn+i)%len(batch.rules)]
		remaining := batch.scopeBudget - len(plan.scopes)
		if remaining == 0 {
			plan.partial++
			break
		}
		// Share the remaining slots among kinds before taking another large
		// partition set. Later small kinds can leave slack for their successors.
		rulesLeft := len(batch.rules) - i
		limit := (remaining + rulesLeft - 1) / rulesLeft
		index := slices.IndexFunc(catalog.Types, func(d resourcev2.ResourceType) bool { return d.Type == rule.ResourceType })
		if index < 0 {
			plan.partial++
			continue
		}
		descriptor := catalog.Types[index]
		fixed, partition, ok := estateInventoryBinding(descriptor, rule)
		if !ok || !slices.ContainsFunc(descriptor.Representations, func(r resourcev2.Representation) bool { return r.ID == rule.Representation }) ||
			!estateInventorySupports(descriptor, resourcev2.OperationGet) || !estateInventorySupports(descriptor, resourcev2.OperationEnumerate) {
			plan.partial++
			continue
		}
		if partition < 0 {
			c.addEstateInventoryTarget(ctx, &plan, rule, descriptor, fixed, catalog, authorities[rule.ResourceType], route, stamp)
			continue
		}
		if selected := fixed[partition].Values; selected != nil && len(*selected) == 0 {
			continue
		}
		values, seen := discovered[rule.PartitionDimension]
		if !seen {
			// An unavailable dimension cannot monopolize the route setup or
			// discard already planned, independent kinds.
			deadline, _ := ctx.Deadline()
			scopeCtx, cancel := context.WithTimeout(ctx, min(2*time.Second, time.Until(deadline)/time.Duration(len(batch.rules)-i+1)))
			values.list, values.err = c.estateInventoryScopeValues(scopeCtx, pluginID, route, rule.PartitionDimension, admission, catalog)
			cancel()
			if values.err == nil {
				var charge int
				values, charge = boundEstateInventoryValues(values.list, valueBytes)
				valueBytes -= charge
			}
			if discovered == nil {
				discovered = make(map[string]estateInventoryValues)
			}
			discovered[rule.PartitionDimension] = values
		}
		if values.err != nil {
			if _, denied := sourceFailureClass(values.err); denied {
				plan.denied++
				for _, prior := range batch.jobs {
					if prior.scope.key.typ == rule.ResourceType {
						plan.retired = append(plan.retired, prior.scope.key)
					}
				}
			} else if estateInventoryErrorCode(values.err) == scopeCodeConnectionNotStarted {
				return estateInventoryPlan{}, values.err
			} else {
				plan.partial++
			}
			continue
		}
		if values.limited {
			plan.partial++
		}
		selected := plan.selectPartitions(ctx, batch, rule, fixed[partition], values.list, limit)
		for _, value := range selected {
			fixed[partition] = resourcev2.ScopeConstraint{Dimension: rule.PartitionDimension, Match: resourcev2.ScopeOneOf, Values: new([]string{strings.Clone(value)})}
			c.addEstateInventoryTarget(ctx, &plan, rule, descriptor, fixed, catalog, authorities[rule.ResourceType], route, stamp)
		}
	}
	if ctx.Err() != nil {
		return estateInventoryPlan{}, ctx.Err()
	}
	if !c.estateInventoryCurrent(batch, stamp) {
		return estateInventoryPlan{}, errEstateInventoryReset
	}
	return plan, nil
}

func estateInventorySupports(descriptor resourcev2.ResourceType, operation resourcev2.Operation) bool {
	return slices.ContainsFunc(descriptor.Capabilities, func(c resourcev2.Capability) bool { return c.Operation == operation })
}

type estateInventoryValues struct {
	list []string
	err error
	limited bool
}

// Charge advertised values before sharing them among types in a route plan.
// An oversized reply is not availability evidence and cannot retire old proofs.
func boundEstateInventoryValues(values []string, budget int) (estateInventoryValues, int) {
	const stringHeaderBytes = 16
	limit := func() (estateInventoryValues, int) {
		return estateInventoryValues{err: resourcev2.NewError("RESOURCE_LIMIT", "Inventory scope values exceed the route budget.")}, 0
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
	return estateInventoryValues{list: values, limited: limited}, cost
}

// Every advertised query dimension must be explicitly bound. A catalog adding
// an identity dimension, or promoting a query dimension to one, fails closed.
func estateInventoryBinding(descriptor resourcev2.ResourceType, rule EstateInventoryRule) (resourcev2.QueryScope, int, bool) {
	for _, identity := range descriptor.IdentityDimensions {
		if !slices.ContainsFunc(descriptor.QueryDimensions, func(d resourcev2.Dimension) bool { return d.Name == identity.Name }) {
			return nil, -1, false
		}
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
			constraint := resourcev2.ScopeConstraint{Dimension: dimension.Name, Match: resourcev2.ScopeAny}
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
		if identity {
			if constraint.Match != resourcev2.ScopeOneOf || constraint.Values == nil || len(*constraint.Values) != 1 {
				return nil, -1, false
			}
		} else if constraint.Match != resourcev2.ScopeAny {
			return nil, -1, false
		}
		scope = append(scope, constraint)
	}
	if used != len(rule.Scope) || (partition < 0) != (rule.PartitionDimension == "") {
		return nil, -1, false
	}
	return scope, partition, true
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
	var earlier map[string]*estateInventoryJob
	for _, job := range batch.jobs {
		if job.scope.key.typ != rule.ResourceType {
			continue
		}
		scope := job.scope.resolved.Target.Scope
		i := slices.IndexFunc(scope, func(c resourcev2.ScopeConstraint) bool { return c.Dimension == selection.Dimension })
		if i >= 0 && scope[i].Values != nil && len(*scope[i].Values) == 1 {
			if earlier == nil {
				earlier = make(map[string]*estateInventoryJob)
			}
			earlier[(*scope[i].Values)[0]] = job
		}
	}
	cursor := batch.partitionCursors[rule.ResourceType]
	seen := make(map[string]struct{}, min(len(values), limit*2))
	var warm, cold []estateInventoryPartitionCandidate
	cut := false
	for offset := range values {
		if ctx.Err() != nil {
			return nil
		}
		i := (cursor.index + offset) % len(values)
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
	for _, job := range earlier {
		plan.retired = append(plan.retired, job.scope.key)
	}
	if cut || len(warm)+len(cold) > limit {
		plan.partial++
	}
	warmSlots := limit
	if !batch.refreshOnly && len(cold) != 0 {
		warmSlots -= max(1, limit/4)
		if limit == 1 && cursor.pass%4 != 3 {
			warmSlots = 1
		}
	}
	nWarm := min(len(warm), warmSlots)
	nCold := min(len(cold), limit-nWarm)
	nWarm = min(len(warm), limit-nCold)
	selected := make([]string, 0, nWarm+nCold)
	for _, item := range warm[:nWarm] {
		selected = append(selected, item.value)
	}
	for _, item := range cold[:nCold] {
		selected = append(selected, item.value)
	}
	if cut || len(warm)+len(cold) > limit || cursor.pass != 0 {
		cursor.pass++
		if nCold != 0 {
			cursor.index = cold[nCold-1].next
		} else {
			cursor.index++
		}
		if len(values) != 0 {
			cursor.index %= len(values)
		}
		if plan.cursors == nil {
			plan.cursors = make(map[string]estateInventoryPartitionCursor)
		}
		plan.cursors[rule.ResourceType] = cursor
	}
	return selected
}

func (c *controller) addEstateInventoryTarget(ctx context.Context, plan *estateInventoryPlan, rule EstateInventoryRule, descriptor resourcev2.ResourceType, scope resourcev2.QueryScope, catalog resourcev2.Catalog, authority AuthorityResolution, route resourcev2.AccessRoute, stamp observedSearchCatalog) {
	request := ResolveTargetRequest{Route: route, Type: rule.ResourceType, Representation: rule.Representation, Scope: scope}
	normalized, representation, err := resolveTargetBinding(descriptor, request)
	if err != nil || !getCoversScope(descriptor, normalized) || authority.Authority == "" {
		plan.partial++
		return
	}
	resolved := resolvedReadTarget(request, catalog, authority, normalized, representation)
	target := readTarget(rule.PluginID, resolved.Target)
	query := target.Scope["query-scope"]
	kindName := descriptor.DisplayName
	if len(kindName) > maxObservedSearchNameBytes {
		kindName = ""
	}
	if len(rule.PluginID)+len(route.Connection)+len(rule.ResourceType)+len(authority.Authority)+len(catalog.Provider)+
		len(query)+len(kindName)+len(stamp.revision)+len(representation) > maxObservedSearchKeyBytes {
		plan.partial++
		return
	}
	key := estateInventoryScopeKey{resolved.Target.Type, resolved.Target.Representation, query}
	if _, err := c.admit(ctx, "resource.ResolveTarget", target); err != nil {
		plan.denied++
		plan.retired = append(plan.retired, key)
		return
	}
	plan.scopes = append(plan.scopes, estateInventoryScope{
		resolved: resolved, stamp: stamp, kindName: kindName,
		key: key,
	})
}

var errEstateInventoryReset = resourcev2.NewError(scopeCodeResetRequired, "Inventory route or catalog changed.")
