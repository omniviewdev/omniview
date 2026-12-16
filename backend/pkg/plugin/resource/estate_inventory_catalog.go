package resource

import (
	"context"
	"crypto/sha256"
	"slices"
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Catalog checks share ordinary lane pacing and worker limits, but do not wait
// for a scan to exhaust. Providers may throttle the underlying rediscovery.
const estateInventoryCatalogInterval = 15 * time.Second

// Account for paced probe slots during a cursor chain without extending its
// budget for slow provider replies. One initial probe may already be due.
func estateInventoryPacedScan(pages int, pace time.Duration) time.Duration {
	pageTime := time.Duration(pages) * pace
	probes := int64(pageTime/(estateInventoryCatalogInterval-pace)) + 1
	return pageTime + time.Duration(probes*pace.Nanoseconds())
}

type estateInventoryCatalogMark struct {
	stamp         observedSearchCatalog
	digest        [sha256.Size]byte
	types         int
	fingerprinted bool
}

type estateInventoryCatalogLifecycle struct {
	mark            estateInventoryCatalogMark
	checkAt         time.Time
	changed, queued uint64
	checkOnly       bool
}

type estateInventoryCatalogRefresh struct {
	admission catalogAdmission
	after     time.Time
}

// claimCatalogRefresh is called only after both inventory and catalog admission.
// Windows still read their own catalog, but just one asks the provider to
// rediscover per route and source epoch in each interval.
func (s *EstateInventory) claimCatalogRefresh(ctx context.Context, batch *estateInventoryBatch) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lane := batch.lane
	if ctx.Err() != nil || lane.stopped || lane.batches[batch.window.principal.Owner()] != batch {
		return false
	}
	now := time.Now()
	batch.catalog.checkAt = now.Add(estateInventoryCatalogInterval)
	if lane.catalogRefresh.admission != batch.admission {
		// Start already acquired the catalog. Do not compete with first use
		// by triggering another underlying discovery during initial planning.
		lane.catalogRefresh = estateInventoryCatalogRefresh{admission: batch.admission, after: batch.catalog.checkAt}
		return false
	}
	if lane.catalogRefresh.after.After(now) || s.ctrl.calls.busy(lane.key.pluginID) {
		return false
	}
	lane.catalogRefresh = estateInventoryCatalogRefresh{admission: batch.admission, after: now.Add(estateInventoryCatalogInterval)}
	return true
}

// catalogObserved is called under the native route fence. Only route-wide
// revision changes are broadcast; equal-revision catalogs may differ by owner.
func (s *EstateInventory) catalogObserved(pluginID string, admission catalogAdmission, stamp observedSearchCatalog) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lane := s.lanes[observedSearchRouteKey{pluginID, admission.epoch.Connection}]
	if lane == nil || lane.stopped {
		return
	}
	lane.share.catalogObserved(stamp.revision)
	for _, batch := range lane.batches {
		if batch.admission == admission {
			batch.catalog.changed = stamp.changes
		}
	}
	signalEstateInventory(s.wake)
}

func (batch *estateInventoryBatch) catalogCheckPreservesPlan() bool {
	return batch.catalog.checkOnly && batch.planner.resets == 0 && batch.catalog.changed <= batch.catalog.mark.stamp.changes
}

// An equal oversized mark is not proof of equality. Requalify the pending
// targets before resuming their scans, without taking another turn of the tour.
func (batch *estateInventoryBatch) catalogCheckRevalidatesJobs(mark estateInventoryCatalogMark) bool {
	return batch.catalog.checkOnly && !mark.fingerprinted && batch.catalog.mark == mark && batch.hasScopeWork()
}

func (batch *estateInventoryBatch) hasScopeWork() bool {
	return slices.ContainsFunc(batch.jobs, func(job *estateInventoryJob) bool {
		return job.state == estateInventoryPending || job.state == estateInventoryRunning
	})
}

type estateInventoryHeldScopes struct {
	scopes []*inventorySearchScope
	jobs   []*estateInventoryJob
}

func (c *controller) collectEstateInventoryScopes(plan *estateInventoryPlan, builder *estateInventoryPlanBuilder) {
	batch, catalog := builder.batch, builder.catalog
	scopes := c.estateInventoryRegisteredScopes(batch)
	if len(scopes) == 0 && !plan.recheck {
		return
	}
	builder.held = make(map[string]estateInventoryHeldScopes)
	for _, scope := range scopes {
		key := scope.key
		if !catalog.bindsScope(key.resourceKey, key.provider, key.authority, key.catalog) {
			plan.retireScope(scope)
			continue
		}
		held := builder.held[key.resourceKey]
		held.scopes = append(held.scopes, scope)
		builder.held[key.resourceKey] = held
	}
	if !plan.recheck {
		return
	}
	for _, job := range batch.jobs {
		target := job.scope.resolved.Target
		if !catalog.bindsScope(target.Type, target.Provider, target.Authority, job.scope.stamp) {
			plan.invalidJobs = append(plan.invalidJobs, job)
			continue
		}
		held := builder.held[target.Type]
		held.jobs = append(held.jobs, job)
		builder.held[target.Type] = held
	}
}

func (catalog *estateInventoryCatalog) bindsScope(kind, provider, authority string, stamp observedSearchCatalog) bool {
	return stamp == catalog.stamp && provider == catalog.catalog.Provider && authority == catalog.authorities[kind].Authority
}

// Requalify every scope the tour did not visit against current grants and
// discovered domains. Share the tour's bounded discovery; do not walk new tuples.
func (c *controller) requalifyEstateInventoryScopes(ctx context.Context, plan *estateInventoryPlan, builder *estateInventoryPlanBuilder) error {
	if len(builder.held) == 0 {
		return nil
	}
	rules, types := builder.batch.rules, builder.catalog.catalog.Types
	for i := range types {
		descriptor := &types[i]
		held, found := builder.held[descriptor.Type]
		if !found {
			continue
		}
		var rule *EstateInventoryRule
		if index := slices.IndexFunc(rules, func(rule EstateInventoryRule) bool { return rule.ResourceType == descriptor.Type }); index >= 0 {
			rule = &rules[index]
		}
		typ, ok := inventoryTypeSelection(descriptor, rule)
		var clauses []estateInventoryClause
		if ok && (rules == nil || rule != nil) && !typ.emptyPartition() {
			var err error
			clauses, _, err = c.estateInventoryClauses(ctx, builder, typ)
			if err != nil {
				return err
			}
		}
		plan.requalifyRetainedScopes(held.scopes, typ, clauses)
		c.requalifyEstateInventoryJobs(ctx, plan, builder.batch.lane.key.pluginID, held, typ, clauses)
	}
	return nil
}

func (plan *estateInventoryPlan) requalifyRetainedScopes(scopes []*inventorySearchScope, typ estateInventoryType, clauses []estateInventoryClause) {
	for _, scope := range scopes {
		if !typ.supportsScope(scope.representation, scope.key.kindName, scope.shape, scope.query, clauses) {
			plan.retireScope(scope)
		}
	}
}

func (c *controller) requalifyEstateInventoryJobs(ctx context.Context, plan *estateInventoryPlan, pluginID string, held estateInventoryHeldScopes, typ estateInventoryType, clauses []estateInventoryClause) {
	for _, job := range held.jobs {
		scope, target := job.scope, job.scope.resolved.Target
		if !typ.supportsScope(target.Representation, scope.kindName, scope.shape, target.Scope, clauses) {
			plan.invalidJobs = append(plan.invalidJobs, job)
			continue
		}
		if job.state == estateInventoryPending {
			var grant observedSearchScopeKey
			grant.pluginID, grant.connectionID, grant.resourceKey = pluginID, target.Route.Connection, target.Type
			grant.queryScope, grant.authority = scope.key.query, target.Authority
			if _, err := c.boundary.Admit(ctx, "resource.ResolveTarget", grant.target()); err != nil {
				plan.denied++
				plan.retireQuery(held.scopes, scope.key)
				plan.invalidJobs = append(plan.invalidJobs, job)
			}
		}
	}
}

// A failed or limited discovery cannot withdraw a previously admitted scope.
// New work still needs an available selector, and each page rechecks admission.
func (typ estateInventoryType) supportsScope(representation, kindName string, shape inventorySearchShape, scope resourcev2.QueryScope, clauses []estateInventoryClause) bool {
	return len(clauses) != 0 && representation == typ.representation && kindName == typ.kindName &&
		slices.Equal(shape.identities, typ.descriptor.IdentityDimensions) && resourcev2.ValidateScope(scope, typ.descriptor.QueryDimensions) == nil &&
		estateInventoryAcceptsScope(clauses, scope, false)
}

func (plan *estateInventoryPlan) retireScope(scope *inventorySearchScope) {
	if plan.retired == nil {
		plan.retired = make(map[*inventorySearchScope]struct{})
	}
	plan.retired[scope] = struct{}{}
}

func (plan *estateInventoryPlan) retireQuery(scopes []*inventorySearchScope, key estateInventoryScopeKey) {
	for _, scope := range scopes {
		if scope.planKey() == key {
			plan.retireScope(scope)
		}
	}
}

// Called between jobs in the route lane. A changed catalog supersedes a pending
// page or scan timer; an unchanged periodic check leaves the scan alone.
func (s *EstateInventory) considerCatalogLocked(batch *estateInventoryBatch, now time.Time, pick *estateInventoryPick) {
	catalog := &batch.catalog
	switch {
	case catalog.changed > max(catalog.queued, catalog.mark.stamp.changes):
		catalog.queued = catalog.changed
		batch.refresh = time.Time{}
		s.enqueuePlanLocked(batch, time.Time{})
	case !batch.refresh.IsZero() && !batch.refresh.After(now):
		s.startRefreshLocked(batch)
	case batch.planner.state != estateInventoryPending && !catalog.checkAt.IsZero():
		if catalog.checkAt.After(now) {
			pick.next = earlierEstateInventory(pick.next, catalog.checkAt)
		} else {
			checkOnly := batch.planner.state == estateInventoryIdle
			s.enqueuePlanLocked(batch, time.Time{})
			catalog.checkOnly = checkOnly
		}
	}
}
