package resource

import (
	"container/list"
	"context"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	inventoryAttachOperation         = "resource.AttachEstateInventory"
	observedSearchInventoryProofCost = 128

	// Inventory uses at most three quarters of the existing search limits.
	// Its quota charges each proof as a standalone row even when sharing a
	// document with passive evidence. Neither charge is an RSS ceiling.
	maxObservedInventoryActorRows = maxObservedSearchActorRows * 3 / 4
	maxObservedInventoryRows      = maxObservedSearchRows * 3 / 4
	maxObservedInventoryActorCost = maxObservedSearchActorCost * 3 / 4
	maxObservedInventoryCost      = maxObservedSearchCost * 3 / 4
	maxObservedInventoryScopes    = maxObservedSearchScopes * 3 / 4
)

type inventorySaturation uint8

const (
	inventorySaturatedActor inventorySaturation = 1 << iota
	inventorySaturatedGlobal
)

type inventoryPageAdmission struct {
	Admitted, Omitted uint64
	// Saturated means capacity alone prevented every row on a nonempty page.
	Saturated inventorySaturation
	// ScopeLimited means this partition could not reserve an acquisition
	// scope. Existing scopes can still refresh, so pause only this chain.
	ScopeLimited bool
}

type inventoryRetainedCoverage struct {
	Retained int
	Partial  bool
}

type observedSearchInventoryProof struct {
	scope          *observedSearchScope
	coverage       *inventoryRetainedCoverage
	representation string
	deadline       time.Time
	expiry         *list.Element
	charge         int // Standalone inventory quota charge, not shared store charge.
}

type inventorySearchRun struct {
	store               *observedSearchStore
	actor               *observedSearchActor
	key                 observedSearchScopeKey
	representation      string
	read                observedSearchRouteRead
	inventoryRetirement uint64
	coverage            *inventoryRetainedCoverage
	closed              bool // Protected by store.mu.
}

// setInventorySearchEpoch fences both retained and in-flight inventory work.
// It does not change the window's ordinary finite or live observation grants.
func (c *controller) setInventorySearchEpoch(principal invocation.Principal, epoch uint64, enabled bool) bool {
	if principal.Origin() != invocation.TrustedUI || epoch == 0 {
		return false
	}
	st := &c.searchObservations
	if enabled {
		c.sources.mu.Lock()
		defer c.sources.mu.Unlock()
		if _, retired := c.sources.retiredOwners[principal.Owner()]; retired || st.attach(principal) == nil {
			return false
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	actor := st.actors[principal.Owner()]
	if actor == nil || actor.principal != principal {
		return false
	}
	if enabled {
		if epoch <= actor.inventoryEpoch {
			return epoch == actor.inventoryEpoch && actor.inventoryEnabled
		}
	} else if epoch != actor.inventoryEpoch {
		return false
	}
	actor.inventoryEpoch, actor.inventoryEnabled = epoch, enabled
	actor.inventoryLimitedUntil = time.Time{}
	for _, row := range actor.byAddress {
		if row.inventory != nil {
			st.retireInventoryLocked(row)
		}
	}
	for key, scope := range actor.scopes {
		if key.inventoryEpoch != 0 {
			actor.deleteScopeLocked(scope)
		}
	}
	return true
}

func (c *controller) beginInventorySearch(ctx context.Context, pluginID string, target resourcev2.ReadTarget, admission catalogAdmission, catalog observedSearchCatalog, kindName string, policyEpoch uint64) (*inventorySearchRun, error) {
	if admission.generation == nil || admission.epoch.Connection != target.Route.Connection || policyEpoch == 0 || catalog.revision == "" {
		return nil, retiredInventorySearch()
	}
	key := observedSearchKey(pluginID, target, "resource.Enumerate", admission, catalog, kindName)
	key.inventoryEpoch = policyEpoch
	if len(key.pluginID)+len(key.connectionID)+len(key.resourceKey)+len(key.authority)+len(key.provider)+len(key.queryScope)+len(key.kindName)+len(key.catalog.revision)+len(target.Representation) > maxObservedSearchKeyBytes {
		return nil, resourcev2.NewError("RESOURCE_LIMIT", "Inventory acquisition scope exceeds search limits.")
	}
	ctx, err := c.boundary.Admit(ctx, inventoryAttachOperation, key.target())
	if err != nil {
		return nil, err
	}
	request, _ := invocation.FromContext(ctx)
	principal := request.Principal()
	if principal.Origin() != invocation.TrustedUI {
		return nil, resourcev2.NewError("FORBIDDEN", "Inventory requires an authenticated host window.")
	}
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if ctx.Err() != nil || c.plugins[pluginID] != admission.generation || !c.observedSearchScopeCurrentLocked(key) {
		return nil, retiredInventorySearch()
	}
	st := &c.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	owner := principal.Owner()
	actor := st.actors[owner]
	if actor == nil || actor.principal != principal || !actor.inventoryEnabled || actor.inventoryEpoch != policyEpoch {
		return nil, retiredInventorySearch()
	}
	digest := observedSearchScopeDigest(owner, key.resourceKey, key.authority, key.queryScope)
	read := st.beginTrackedRouteReadLocked(key.routeKey(), &digest)
	if read.scope == nil {
		st.endRouteReadLocked(read)
		return nil, resourcev2.NewError("RESOURCE_LIMIT", "Inventory ordering budget exhausted.")
	}
	// One mutation watermark for the entire native cursor chain. A page's
	// dispatch time cannot establish freshness for a retained native cursor.
	read.inventoryOwner = owner
	st.beginRoutePageLocked(&read)
	return &inventorySearchRun{
		store: st, actor: actor, key: key, representation: target.Representation,
		read: read, inventoryRetirement: read.scope.inventoryRetirement, coverage: new(inventoryRetainedCoverage),
		closed: false,
	}, nil
}

func retiredInventorySearch() error {
	return resourcev2.NewError("RESET_REQUIRED", "Inventory acquisition retired.")
}

func (run *inventorySearchRun) Close() {
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	run.closeLocked()
}

func (run *inventorySearchRun) closeLocked() {
	if !run.closed {
		run.closed = true
		run.store.endRouteReadLocked(run.read)
	}
}

func (run *inventorySearchRun) Revoke() {
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	if run.actorCurrentLocked() {
		if st.routeClocks[run.key.routeKey()] == run.read.clock && run.read.clock.retirement == run.read.retirement {
			st.revokeInventoryScopeLocked(run.actor, run.key)
		} else {
			st.dropScopeLocked(run.actor, run.actor.scopes[run.key])
		}
	}
	run.coverage.Partial = true
	run.closeLocked()
}

func (run *inventorySearchRun) Coverage() inventoryRetainedCoverage {
	return run.retainedCoverage(false)
}

// ScopeCoverage includes positive evidence left by any still-retained scan
// of this exact partition. Partial describes this chain, not past scans.
func (run *inventorySearchRun) ScopeCoverage() inventoryRetainedCoverage {
	return run.retainedCoverage(true)
}

func (run *inventorySearchRun) retainedCoverage(allScans bool) inventoryRetainedCoverage {
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	st.pruneLocked(time.Now())
	coverage := *run.coverage
	coverage.Partial = coverage.Partial || !run.actorCurrentLocked() || run.read.retiredLocked() ||
		run.read.scope.inventoryRetirement != run.inventoryRetirement
	if allScans {
		coverage.Retained = 0
		if scope := run.actor.scopes[run.key]; scope != nil {
			coverage.Retained = scope.rows
		}
	}
	return coverage
}

func (run *inventorySearchRun) MarkLimited() {
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	run.coverage.Partial = true
	if !run.actorCurrentLocked() || run.read.retiredLocked() || run.read.scope.inventoryRetirement != run.inventoryRetirement {
		return
	}
	run.markLimitedLocked(time.Now())
}

func (run *inventorySearchRun) markLimitedLocked(now time.Time) {
	run.coverage.Partial = true
	if scope := run.actor.scopes[run.key]; scope != nil && scope.rows != 0 {
		scope.limitedUntil = now.Add(observedSearchTTL)
	} else {
		run.actor.inventoryLimitedUntil = now.Add(observedSearchTTL)
	}
}

func (c *controller) markEstateInventoryLimited(principal invocation.Principal, epoch uint64) {
	st := &c.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	actor := st.actors[principal.Owner()]
	if actor != nil && actor.principal == principal && actor.inventoryEnabled && actor.inventoryEpoch == epoch {
		actor.inventoryLimitedUntil = time.Now().Add(observedSearchTTL)
	}
}

func (run *inventorySearchRun) actorCurrentLocked() bool {
	return run.store.actors[run.actor.principal.Owner()] == run.actor && run.actor.inventoryEnabled && run.actor.inventoryEpoch == run.key.inventoryEpoch
}

func (run *inventorySearchRun) currentLocked() bool {
	return !run.closed && run.actorCurrentLocked() && !run.read.retiredLocked() &&
		run.read.scope.inventoryRetirement == run.inventoryRetirement
}

func (run *inventorySearchRun) matches(principal invocation.Principal, pluginID string, target resourcev2.ReadTarget, queryScope string) bool {
	key := run.key
	return principal == run.actor.principal && pluginID == key.pluginID && target.Route.Connection == key.connectionID &&
		target.Provider == key.provider && target.Authority == key.authority && target.Type == key.resourceKey &&
		target.Representation == run.representation && queryScope == key.queryScope
}

func (st *observedSearchStore) revokeInventoryScopeLocked(actor *observedSearchActor, key observedSearchScopeKey) {
	if clock := st.findScopeClockLocked(key.routeKey(), actor.principal.Owner(), key.resourceKey, key.authority, key.queryScope); clock != nil {
		clock.inventoryRetirement++
	}
	st.dropScopeLocked(actor, actor.scopes[key])
}

// Only the stop/denial success fence is sampled for each dispatch. The
// deletion/replacement watermark and all retirement fences stay fixed.
func (c *controller) inventorySearchDispatch(ctx context.Context, run *inventorySearchRun, afterCatalog bool) (observedSearchRouteRead, catalogAdmission, error) {
	var emptyRead observedSearchRouteRead
	var emptyAdmission catalogAdmission
	if err := c.authorizeInventorySearch(ctx, run, afterCatalog); err != nil {
		return emptyRead, emptyAdmission, err
	}
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if !c.observedSearchScopeCurrentLocked(run.key) {
		return emptyRead, emptyAdmission, retiredInventorySearch()
	}
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	if ctx.Err() != nil || !run.currentLocked() {
		return emptyRead, emptyAdmission, retiredInventorySearch()
	}
	read := run.read
	read.success = read.clock.success
	admission := catalogAdmission{generation: c.plugins[run.key.pluginID], epoch: sourceEpochSnapshot{Connection: run.key.connectionID, Epoch: run.key.epoch}}
	return read, admission, nil
}

func (c *controller) authorizeInventorySearch(ctx context.Context, run *inventorySearchRun, checkEnumerate bool) error {
	target := run.key.target()
	_, err := c.boundary.Admit(ctx, inventoryAttachOperation, target)
	if err == nil && checkEnumerate {
		_, err = c.boundary.Admit(ctx, run.key.operation, target)
	}
	if err != nil && ctx.Err() == nil {
		run.Revoke()
	}
	return err
}

func (c *controller) inventorySearchFailure(ctx context.Context, run *inventorySearchRun, read observedSearchRouteRead, err error) {
	stopped := resourcev2.ErrorCode(err) == scopeCodeConnectionNotStarted
	if _, denied := sourceFailureClass(err); !stopped && !denied {
		return
	}
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if !c.observedSearchScopeCurrentLocked(run.key) {
		return
	}
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	if ctx.Err() != nil || !run.currentLocked() {
		return
	}
	if stopped {
		if read.clock.success == read.success {
			st.dropRouteLocked(read.key.pluginID, read.key.connectionID)
		}
	} else if read.scope.success <= read.success {
		st.revokeInventoryScopeLocked(run.actor, run.key)
	}
}

// The bounded page projection keeps headers, never copies a body, and
// computes canonical addresses before entering the shared store lock.
type inventorySearchRow struct {
	addressKey string
	reference  *resourcev2.ResourceReference
}

func projectInventoryRows(ctx context.Context, records []resourcev2.Record) ([]inventorySearchRow, error) {
	rows := make([]inventorySearchRow, 0, len(records))
	for i := range records {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ref := &records[i].Reference
		if ref.Incarnation == nil || len(*ref.Incarnation) > maxObservedSearchKeyBytes || len(ref.Address.ID) > maxObservedSearchNameBytes {
			continue
		}
		key, err := sourceReferenceKey(*ref)
		if err != nil {
			return nil, err
		}
		if len(key) > maxObservedSearchKeyBytes {
			continue
		}
		rows = append(rows, inventorySearchRow{addressKey: key, reference: ref})
	}
	return rows, nil
}

func (c *controller) observeInventoryPage(ctx context.Context, run *inventorySearchRun, page resourcev2.SourcePage) (inventoryPageAdmission, error) {
	var empty inventoryPageAdmission
	rows, err := projectInventoryRows(ctx, page.Records)
	if err != nil {
		return empty, err
	}
	if err = c.authorizeInventorySearch(ctx, run, true); err != nil {
		return empty, err
	}
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if !c.observedSearchScopeCurrentLocked(run.key) {
		return empty, retiredInventorySearch()
	}
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	if ctx.Err() != nil || !run.currentLocked() {
		return empty, retiredInventorySearch()
	}
	st.noteSearchSuccessLocked(run.key, run.read.inventoryOwner)
	return st.commitInventoryRowsLocked(run, rows, uint64(len(page.Records)), page.Coverage.Kind != readCoverageComplete), nil
}

func (st *observedSearchStore) commitInventoryRowsLocked(run *inventorySearchRun, rows []inventorySearchRow, total uint64, restricted bool) inventoryPageAdmission {
	var report inventoryPageAdmission
	projected := uint64(len(rows))
	report.Omitted = total - projected
	now := time.Now()
	st.pruneLocked(now)
	if len(rows) == 0 {
		if restricted || report.Omitted != 0 {
			run.markLimitedLocked(now)
		}
		return report
	}
	scope := run.actor.scopeLocked(now, run.key)
	if scope == nil {
		run.markLimitedLocked(now)
		report.Omitted = total
		report.ScopeLimited = true
		return report
	}
	// Keep the scope registered while this page replaces its last proof.
	scope.rows++
	var pressure inventorySaturation
	onlyCapacity := report.Omitted == 0
	for _, row := range rows {
		admitted, saturated := st.admitInventoryRowLocked(run, scope, now, row)
		if admitted {
			report.Admitted++
			continue
		}
		report.Omitted++
		pressure |= saturated
		onlyCapacity = onlyCapacity && saturated != 0
	}
	if onlyCapacity && report.Admitted == 0 {
		report.Saturated = pressure
	}
	scope.rows--
	if restricted || report.Omitted != 0 {
		run.markLimitedLocked(now)
	}
	run.actor.removeUnusedScopeLocked(scope)
	return report
}

func (st *observedSearchStore) admitInventoryRowLocked(run *inventorySearchRun, scope *observedSearchScope, now time.Time, item inventorySearchRow) (bool, inventorySaturation) {
	if run.read.inventoryConflictLocked(item.addressKey, item.reference.Incarnation) {
		return false, 0
	}
	actor := run.actor
	address := observedSearchAddress{pluginID: run.key.pluginID, connectionID: run.key.connectionID, addressKey: item.addressKey}
	row := actor.byAddress[address]
	ref := *item.reference
	if row != nil && row.inventory != nil && row.inventory.scope != scope {
		return false, 0 // Reviewed partitions must not compete for the same proof.
	}
	if row != nil && sameIncarnation(row.reference.Incarnation, ref.Incarnation) && row.inventory != nil {
		st.refreshInventoryProofLocked(row, run.coverage, now)
		return true, 0
	}

	var replace *observedSearchRecord
	if row != nil && !sameIncarnation(row.reference.Incarnation, ref.Incarnation) {
		// A cursor is not ordered against an independent observation, nor
		// may it contradict its own earlier page. A new scan may supersede
		// an inventory-only incarnation left by a prior scan.
		if !row.inventoryPrimary() || row.inventory.coverage == run.coverage {
			return false, 0
		}
		replace = row
		row = nil
	}
	if row != nil && row.name != ref.Address.ID && !namesearch.CanIndexName(ref.Address.ID) {
		return false, 0
	}
	sharedCharge := observedSearchInventoryProofCost + observedSearchNameCost(ref.Address.ID)
	charge := observedSearchIdentityCost(address, ref) + sharedCharge
	if saturated := st.inventoryPressureLocked(actor, row, replace, sharedCharge, charge); saturated != 0 {
		if replace != nil {
			// A known new incarnation retires the previous inventory receipt
			// even when the new one cannot fit.
			st.removeLocked(replace)
		}
		if row == nil && replace == nil && !namesearch.CanIndexName(ref.Address.ID) {
			return false, 0
		}
		return false, saturated
	}
	return st.linkInventoryProofLocked(run, scope, now, address, ref, row, replace, sharedCharge, charge), 0
}

func (st *observedSearchStore) refreshInventoryProofLocked(row *observedSearchRecord, coverage *inventoryRetainedCoverage, now time.Time) {
	proof := row.inventory
	if proof.coverage != coverage {
		proof.coverage.Retained--
		proof.coverage.Partial = true
		coverage.Retained++
		proof.coverage = coverage
	}
	proof.deadline = now.Add(observedSearchTTL)
	st.expiry.MoveToBack(proof.expiry)
	row.revision++
	row.touchRouteLocked()
}

func (st *observedSearchStore) inventoryPressureLocked(actor *observedSearchActor, row, replace *observedSearchRecord, sharedCharge, charge int) inventorySaturation {
	inventoryDelta, newProof := charge, 1
	storeDelta, newRow := sharedCharge, 0
	if row == nil {
		storeDelta, newRow = charge, 1
	}
	if replace != nil {
		inventoryDelta, newProof = inventoryDelta-replace.inventory.charge, 0
		storeDelta, newRow = storeDelta-replace.cost, 0
	}
	var saturated inventorySaturation
	if actor.inventoryRows+newProof > maxObservedInventoryActorRows || actor.inventoryCost+inventoryDelta > maxObservedInventoryActorCost ||
		len(actor.byAddress)+newRow > maxObservedSearchActorRows || actor.cost+storeDelta > maxObservedSearchActorCost {
		saturated |= inventorySaturatedActor
	}
	if st.inventoryRows+newProof > maxObservedInventoryRows || st.inventoryCost+inventoryDelta > maxObservedInventoryCost ||
		st.rows+newRow > maxObservedSearchRows || st.cost+storeDelta > maxObservedSearchCost {
		saturated |= inventorySaturatedGlobal
	}
	return saturated
}

func (st *observedSearchStore) linkInventoryProofLocked(run *inventorySearchRun, scope *observedSearchScope, now time.Time, address observedSearchAddress, ref resourcev2.ResourceReference, row, replace *observedSearchRecord, sharedCharge, charge int) bool {
	actor := run.actor
	if row == nil {
		proof := observedSearchEvidence{scope: scope, name: ref.Address.ID, representation: run.representation, source: ""}
		row = st.indexSearchRecordLocked(actor, proof, address, ref, replace)
		if row == nil {
			return false
		}
		st.linkSearchRecordLocked(row, charge)
	} else {
		st.chargeLocked(row, sharedCharge)
	}
	row.inventory = &observedSearchInventoryProof{
		scope: scope, coverage: run.coverage, representation: run.representation,
		deadline: now.Add(observedSearchTTL), expiry: st.expiry.PushBack(row), charge: charge,
	}
	row.revision++
	scope.rows++
	actor.inventoryRows++
	actor.inventoryCost += charge
	st.inventoryRows++
	st.inventoryCost += charge
	run.coverage.Retained++
	return true
}

func (st *observedSearchStore) detachInventoryLocked(row *observedSearchRecord) {
	proof := row.inventory
	st.expiry.Remove(proof.expiry)
	row.actor.releaseScopeLocked(proof.scope)
	row.actor.inventoryRows--
	row.actor.inventoryCost -= proof.charge
	st.inventoryRows--
	st.inventoryCost -= proof.charge
	proof.coverage.Retained--
	proof.coverage.Partial = true
	row.inventory = nil
}

func (st *observedSearchStore) retireInventoryLocked(row *observedSearchRecord) {
	if row.inventoryPrimary() {
		st.removeLocked(row)
		return
	}
	st.chargeLocked(row, -observedSearchInventoryProofCost-observedSearchNameCost(row.reference.Address.ID))
	st.detachInventoryLocked(row)
}

func (st *observedSearchStore) promoteInventoryLocked(row *observedSearchRecord, now time.Time) bool {
	inventory := row.inventory
	if inventory == nil || !now.Before(inventory.deadline) {
		return false
	}
	proof := observedSearchEvidence{scope: inventory.scope, name: row.reference.Address.ID, representation: inventory.representation, source: ""}
	if proof.name != row.name && !st.indexNameLocked(row, proof) {
		proof.scope.limitedUntil = inventory.deadline
		return false
	}
	st.chargeLocked(row, -observedSearchNameCost(row.name))
	row.actor.releaseScopeLocked(row.scope)
	st.clearExpiryLocked(row)
	row.observedSearchEvidence = proof
	return true
}

func (st *observedSearchStore) tracksInventoryLocked(actor *observedSearchActor, route observedSearchRouteKey) bool {
	if actor == nil || !actor.inventoryEnabled {
		return false
	}
	clock := st.routeClocks[route]
	return actor.inventoryRows != 0 || clock != nil && clock.inventoryOwners[actor.principal.Owner()] != 0
}

func (st *observedSearchStore) removeInventoryMemberLocked(actor *observedSearchActor, route observedSearchRouteKey, remove observedSearchRemoval) {
	if actor == nil || actor.inventoryRows == 0 {
		return
	}
	row := actor.byAddress[observedSearchAddress{pluginID: route.pluginID, connectionID: route.connectionID, addressKey: remove.addressKey}]
	if row != nil && row.inventory != nil && (remove.incarnation == nil || sameIncarnation(row.reference.Incarnation, remove.incarnation)) {
		st.retireInventoryLocked(row)
	}
}

func (st *observedSearchStore) observeInventoryReplacementLocked(actor *observedSearchActor, route observedSearchRouteKey, owner, address string, incarnation *string) {
	if incarnation == nil {
		return
	}
	st.recordInventoryReplacementLocked(route, owner, address, incarnation)
	if actor == nil || actor.inventoryRows == 0 {
		return
	}
	row := actor.byAddress[observedSearchAddress{pluginID: route.pluginID, connectionID: route.connectionID, addressKey: address}]
	if row != nil && row.inventory != nil && !sameIncarnation(row.reference.Incarnation, incarnation) {
		st.retireInventoryLocked(row)
	}
}

// A completed native mutation can contradict inventory without creating a
// new observation in the search index.
func (c *controller) observeInventoryMutation(ctx context.Context, pluginID string, generation *pluginState, request resourcev2.MutationRequest, ref resourcev2.ResourceReference) {
	caller, ok := invocation.FromContext(ctx)
	if !ok || caller.Principal().Origin() != invocation.TrustedUI {
		return
	}
	address, err := sourceReferenceKey(ref)
	if err != nil {
		return
	}
	owner := caller.Principal().Owner()
	key := observedSearchRouteKey{pluginID, request.Route.Connection}
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if c.currentGenerationLocked(ctx, pluginID, generation) != nil || !c.referenceCurrentLocked(pluginID, request.Route, ref) {
		return
	}
	st := &c.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	actor := st.actors[owner]
	if !st.tracksInventoryLocked(actor, key) {
		return
	}
	if request.Operation == string(resourcev2.OperationDelete) {
		remove := observedSearchRemoval{addressKey: address, incarnation: ref.Incarnation}
		st.recordRemovalLocked(key, owner, remove)
		st.removeInventoryMemberLocked(actor, key, remove)
	} else {
		st.observeInventoryReplacementLocked(actor, key, owner, address, ref.Incarnation)
	}
}
