package resource

import (
	"context"
	"errors"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const inventoryAttachOperation = "resource.AttachEstateInventory"

var (
	errInventoryStorage      = resourcev2.NewError("UNAVAILABLE", "Inventory search storage is unavailable.")
	errInventoryScopeLimit   = resourcev2.NewError("RESOURCE_LIMIT", "Inventory acquisition scope budget exhausted.")
	errInventoryOwnerLimit   = resourcev2.NewError("RESOURCE_LIMIT", "Inventory owner budget exhausted.")
	errInventoryScanDeadline = resourcev2.NewError("RESOURCE_LIMIT", "Inventory acquisition exceeded its lifetime.")
)

type inventoryPageAdmission struct {
	Admitted, Omitted uint64
	Saturated         bool // Capacity alone prevented every record on a nonempty page.
	OwnerQuota        bool // Saturation was specific to this owner.
}

type inventoryRetainedCoverage struct {
	Retained int
	Partial  bool
}

// One ordered read and run ID span the entire native cursor chain. Page
// dispatch times cannot establish freshness for a retained provider cursor.
type inventorySearchRun struct {
	store     *observedSearchStore
	actor     *observedSearchActor
	scope     *inventorySearchScope
	id        uint64
	deadline  time.Time
	ttl       time.Duration
	writeGate chan struct{}
	proof     *inventoryCatalogProof

	// Protected by store.mu.
	read                        observedSearchRouteRead
	retained, partitionRetained int
	complete, partial, closed   bool
}

func (c *controller) beginInventorySearch(ctx context.Context, pluginID string, target resourcev2.ReadTarget, admission catalogAdmission, catalog observedSearchCatalog, kindName string, policyEpoch uint64, proof *inventoryCatalogProof) (*inventorySearchRun, error) {
	if admission.generation == nil || admission.epoch.Connection != target.Route.Connection || policyEpoch == 0 || catalog.revision == "" {
		return nil, retiredInventorySearch()
	}
	key := observedSearchKey(pluginID, target, "resource.Enumerate", admission, catalog, kindName)
	key.inventoryEpoch = policyEpoch
	if len(key.pluginID)+len(key.connectionID)+len(key.resourceKey)+len(key.authority)+len(key.provider)+len(key.queryScope)+len(key.kindName)+len(key.catalog.revision)+len(target.Representation) > maxObservedSearchKeyBytes {
		return nil, errInventoryScopeLimit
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
	return c.startInventoryRunLocked(ctx, principal, key, target, proof)
}

func (c *controller) startInventoryRunLocked(ctx context.Context, principal invocation.Principal, key observedSearchScopeKey, target resourcev2.ReadTarget, proof *inventoryCatalogProof) (*inventorySearchRun, error) {
	st := &c.searchObservations
	owner := principal.Owner()
	actor := st.actors[owner]
	if actor == nil || actor.principal != principal || !actor.inventoryEnabled || actor.inventoryEpoch != key.inventoryEpoch {
		return nil, retiredInventorySearch()
	}
	if !st.inventoryReadyLocked() {
		return nil, errInventoryStorage
	}
	now := time.Now()
	digest := observedSearchScopeDigest(owner, key.resourceKey, key.authority, key.queryScope)
	read := st.beginTrackedRouteReadLocked(key.routeKey(), &digest)
	if read.scope == nil {
		st.endRouteReadLocked(read)
		return nil, errInventoryScopeLimit
	}
	scope, err := st.inventoryScopeLocked(ctx, actor, key, target, now)
	if err != nil {
		st.endRouteReadLocked(read)
		return nil, err
	}
	if scope.latest != nil {
		scope.latest.closeLocked()
	}
	read.inventoryOwner = owner
	st.beginRoutePageLocked(&read)
	st.inventorySerial++
	run := new(inventorySearchRun)
	run.store, run.actor, run.scope, run.id, run.read = st, actor, scope, st.inventorySerial, read
	run.proof = proof
	if st.inventoryWriteGate == nil {
		st.inventoryWriteGate = make(chan struct{}, 1)
	}
	run.writeGate = st.inventoryWriteGate
	lifetime := estateInventoryMinScanDuration
	if scheduler := c.estateInventory.Load(); scheduler != nil {
		lifetime = scheduler.scanDuration
	}
	run.deadline, run.ttl = now.Add(lifetime), max(observedSearchTTL, lifetime+estateInventoryRefresh+estateInventoryTimeout)
	run.partitionRetained = scope.retained
	scope.latest = run
	return run, nil
}

func retiredInventorySearch() error {
	return resourcev2.NewError("RESET_REQUIRED", "Inventory acquisition retired.")
}

func (run *inventorySearchRun) Close() {
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	run.closeLocked()
	if scope := run.scope; scope.latest == run && scope.retained == 0 && run.partial {
		run.actor.inventoryLimitedUntil = time.Now().Add(observedSearchTTL)
		st.revokeInventoryScopeLocked(run.actor, scope.key)
	}
}

func (run *inventorySearchRun) closeLocked() {
	if !run.closed {
		run.closed = true
		run.partial = run.partial || !run.complete
		run.store.endRouteReadLocked(run.read)
		var empty observedSearchRouteRead
		run.read = empty
	}
}

func (run *inventorySearchRun) Revoke() {
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	if run.actor.inventoryScopes[run.scope.key] == run.scope && run.scope.latest == run {
		st.revokeInventoryScopeLocked(run.actor, run.scope.key)
	}
	run.partial = true
	run.closeLocked()
}

func (run *inventorySearchRun) readCoverageLocked(read *namesearch.DiskRead, allScans bool) (inventoryRetainedCoverage, error) {
	id := run.id
	if allScans {
		id = 0
	}
	retained, err := read.Coverage(run.scope.id, id)
	if err != nil {
		return inventoryRetainedCoverage{}, err
	}
	// Previous positives may mask loss from this run in the scope total.
	current := retained
	if allScans && run.retained != 0 {
		current, err = read.Coverage(run.scope.id, run.id)
	}
	partial := run.partial || run.read.retiredLocked() || current < run.retained
	return inventoryRetainedCoverage{Retained: retained, Partial: partial}, err
}

func (st *observedSearchStore) inventoryScopeLimitedLocked(scope *inventorySearchScope, count int, now time.Time) bool {
	latest := scope.latest
	return latest == nil || !latest.complete || latest.partial || count < latest.partitionRetained || !now.Before(scope.deadline)
}

func (run *inventorySearchRun) MarkLimited() {
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	run.partial = true
}

func (run *inventorySearchRun) currentLocked(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := run.publicationFenceLocked(); err != nil {
		return err
	}
	if !time.Now().Before(run.deadline) {
		return errInventoryScanDeadline
	}
	return nil
}

func (run *inventorySearchRun) publicationFenceLocked() error {
	if !run.store.inventoryReadyLocked() {
		return errInventoryStorage
	}
	if run.closed || run.read.retiredLocked() || run.scope.latest != run || !run.store.inventoryScopeCurrentLocked(run.actor, run.scope) {
		return retiredInventorySearch()
	}
	return nil
}

func (run *inventorySearchRun) matches(principal invocation.Principal, pluginID string, target resourcev2.ReadTarget, queryScope string) bool {
	key := run.scope.key
	return principal == run.actor.principal && pluginID == key.pluginID && target.Route.Connection == key.connectionID &&
		target.Provider == key.provider && target.Authority == key.authority && target.Type == key.resourceKey &&
		target.Representation == run.scope.representation && queryScope == key.queryScope
}

// Resample only the success fence used to order stopped/denied responses.
// The retirement and mutation watermarks stay fixed across all pages.
func (c *controller) inventorySearchDispatch(ctx context.Context, run *inventorySearchRun, afterCatalog bool) (observedSearchRouteRead, catalogAdmission, error) {
	var emptyRead observedSearchRouteRead
	var emptyAdmission catalogAdmission
	if err := c.authorizeInventorySearch(ctx, run, afterCatalog); err != nil {
		return emptyRead, emptyAdmission, err
	}
	key := run.scope.key
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if !c.observedSearchScopeCurrentLocked(key) {
		return emptyRead, emptyAdmission, retiredInventorySearch()
	}
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := run.currentLocked(ctx); err != nil {
		return emptyRead, emptyAdmission, err
	}
	read := run.read
	read.success = read.clock.success
	admission := catalogAdmission{generation: c.plugins[key.pluginID], epoch: sourceEpochSnapshot{Connection: key.connectionID, Epoch: key.epoch}}
	return read, admission, nil
}

func (c *controller) authorizeInventorySearch(ctx context.Context, run *inventorySearchRun, checkEnumerate bool) error {
	key := run.scope.key
	target := key.target()
	_, err := c.boundary.Admit(ctx, inventoryAttachOperation, target)
	if err == nil && checkEnumerate {
		_, err = c.boundary.Admit(ctx, key.operation, target)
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
	key := run.scope.key
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if !c.observedSearchScopeCurrentLocked(key) {
		return
	}
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	if run.currentLocked(ctx) != nil {
		return
	}
	if stopped {
		if read.clock.success == read.success {
			st.dropRouteLocked(read.key.pluginID, read.key.connectionID)
		}
	} else if read.scope.success <= read.success {
		st.revokeInventoryScopeLocked(run.actor, key)
	}
}

// Project only bounded identity headers before entering the ordering fence.
// The row's native provider, authority, type and identity dimensions come
// from its registered partition; the opaque ID and incarnation come from it.
func (run *inventorySearchRun) projectRows(ctx context.Context, records []resourcev2.Record) ([]namesearch.DiskRow, error) {
	rows := make([]namesearch.DiskRow, 0, len(records))
	scope, expires := run.scope, time.Now().Add(run.ttl)
	for i := range records {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ref := &records[i].Reference
		if ref.Incarnation == nil || len(*ref.Incarnation) > maxObservedSearchKeyBytes || len(ref.Address.ID) > maxObservedSearchNameBytes {
			continue
		}
		address, err := sourceReferenceKey(*ref)
		if err != nil || len(address) > maxObservedSearchKeyBytes || inventoryAddressPrefix(address) != scope.identity.prefix {
			continue
		}
		identity := observedSearchAddress{pluginID: scope.key.pluginID, connectionID: scope.key.connectionID, addressKey: address}
		var row namesearch.DiskRow
		row.Identity, row.Incarnation, row.Run, row.ExpiresAt = address, *ref.Incarnation, run.id, expires
		row.Document.Name, row.Document.StableKey = ref.Address.ID, observedSearchOrderKey(identity, ref.Incarnation)
		row.Document.Plugin, row.Document.Connection, row.Document.Kind = identity.pluginID, identity.connectionID, scope.key.resourceKey
		row.Document.Namespace, row.Document.NavigationKind, row.Document.Aliases.Kind = observedSearchScopeValue(*ref), scope.navigationKind, scope.key.kindName
		rows = append(rows, row)
	}
	return rows, nil
}

func decodeInventoryReference(scope *inventorySearchScope, row namesearch.DiskRow) (resourcev2.ResourceReference, bool) {
	var empty resourcev2.ResourceReference
	key, doc := scope.key, row.Document
	if doc.Plugin != key.pluginID || doc.Connection != key.connectionID || doc.Kind != key.resourceKey || doc.NavigationKind != scope.navigationKind ||
		len(doc.Name) > maxObservedSearchNameBytes || row.Incarnation == "" || len(row.Incarnation) > maxObservedSearchKeyBytes || len(row.Identity) > maxObservedSearchKeyBytes {
		return empty, false
	}
	address := resourcev2.ResourceAddress{Provider: key.provider, Authority: key.authority, Type: key.resourceKey, Scope: scope.identityScope, ID: doc.Name}
	ref := resourcev2.ResourceReference{Address: address, Incarnation: &row.Incarnation}
	canonical, err := sourceReferenceKey(ref)
	if err != nil || canonical != row.Identity || observedSearchScopeValue(ref) != doc.Namespace {
		return empty, false
	}
	return ref, true
}

func (c *controller) observeInventoryPage(ctx context.Context, run *inventorySearchRun, page resourcev2.SourcePage) (inventoryPageAdmission, error) {
	var empty inventoryPageAdmission
	rows, err := run.projectRows(ctx, page.Records)
	if err != nil {
		return empty, err
	}
	if err = c.authorizeInventorySearch(ctx, run, true); err != nil {
		return empty, err
	}
	// Keep revision acknowledgement in write order without making searches
	// or lifecycle invalidations wait for a disk transaction.
	select {
	case run.writeGate <- struct{}{}:
		defer func() { <-run.writeGate }()
	case <-ctx.Done():
		return empty, ctx.Err()
	}
	disk, rows, err := c.prepareInventoryWrite(ctx, run, rows)
	if err != nil {
		return empty, err
	}
	var admission namesearch.DiskAdmission
	if len(rows) != 0 {
		admission, err = disk.WritePage(ctx, run.scope.id, rows)
	}
	// A policy denial after the transaction retires even committed rows.
	// A page timeout, by contrast, does not undo an acknowledged batch.
	policyErr := c.authorizeInventorySearch(context.WithoutCancel(ctx), run, true)
	return c.acknowledgeInventoryWrite(ctx, run, rows, page, admission, err, policyErr)
}

func (c *controller) prepareInventoryWrite(ctx context.Context, run *inventorySearchRun, rows []namesearch.DiskRow) (*namesearch.DiskStore, []namesearch.DiskRow, error) {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if !c.observedSearchScopeCurrentLocked(run.scope.key) {
		return nil, nil, retiredInventorySearch()
	}
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := run.currentLocked(ctx); err != nil {
		return nil, nil, err
	}
	st.pruneLocked(time.Now())
	kept := rows[:0]
	for i := range rows {
		if !run.contradictedLocked(&rows[i]) {
			kept = append(kept, rows[i])
		}
	}
	run.scope.writing, run.scope.provisional = true, kept
	st.inventoryReportVersion++
	if len(kept) != 0 && run.partitionRetained > run.retained {
		// Rows from this run cannot replace their own incarnation. On
		// refresh, fence only the older proofs this write could withdraw.
		pending := make(map[string]string, len(kept))
		for i := range kept {
			pending[kept[i].Identity] = kept[i].Incarnation
		}
		run.scope.pending = pending
	}
	return st.inventory, kept, nil
}

func (c *controller) acknowledgeInventoryWrite(ctx context.Context, run *inventorySearchRun, rows []namesearch.DiskRow, page resourcev2.SourcePage, admission namesearch.DiskAdmission, writeErr, policyErr error) (inventoryPageAdmission, error) {
	var empty inventoryPageAdmission
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	st, scope := run.store, run.scope
	st.mu.Lock()
	defer st.mu.Unlock()
	scope.writing, scope.pending, scope.provisional = false, nil, nil
	st.inventoryReportVersion++
	if admission.Replaced {
		scope.revision++
	}
	if policyErr != nil {
		st.abortInventoryWriteLocked(run, admission.Revision)
		return empty, policyErr
	}
	if !c.observedSearchScopeCurrentLocked(scope.key) {
		st.abortInventoryWriteLocked(run, admission.Revision)
		return empty, retiredInventorySearch()
	}
	if err := run.publicationFenceLocked(); err != nil {
		st.abortInventoryWriteLocked(run, admission.Revision)
		return empty, err
	}
	if err := st.withdrawContradictedPageRowsLocked(run, rows, &admission); err != nil {
		return empty, err
	}
	if admission.Revision != 0 {
		st.inventoryProofRevision, scope.proofRevision = admission.Revision, admission.Revision
	}
	return st.accountInventoryPageLocked(ctx, run, page, admission, writeErr)
}

func (st *observedSearchStore) abortInventoryWriteLocked(run *inventorySearchRun, revision uint64) {
	scope := run.scope
	// A later acknowledged revision cannot be allowed to expose rows left
	// by an aborted write to this same partition.
	if revision != 0 && run.actor.inventoryScopes[scope.key] == scope {
		run.actor.inventoryLimitedUntil = time.Now().Add(observedSearchTTL)
		st.revokeInventoryScopeLocked(run.actor, scope.key)
	}
}

// Live changes run while disk writes are in flight. They journal their
// mutation before retiring receipts, so even a deletion that found no row
// fences a stale write. No unacknowledged revision can leave the partition.
func (st *observedSearchStore) withdrawContradictedPageRowsLocked(run *inventorySearchRun, rows []namesearch.DiskRow, admission *namesearch.DiskAdmission) error {
	var deletions []namesearch.DiskDeletion
	for i := range rows {
		row := &rows[i]
		if admission.Includes(i) && run.contradictedLocked(row) {
			deletions = append(deletions, namesearch.DiskDeletion{Partition: run.scope.id, Identity: row.Identity, Incarnation: &row.Incarnation, Different: false})
		}
	}
	if len(deletions) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), inventoryMutationTimeout)
	changed, err := st.inventory.DeleteIdentities(ctx, deletions)
	cancel()
	if errors.Is(err, namesearch.ErrDiskQuota) || errors.Is(err, context.DeadlineExceeded) {
		run.actor.inventoryLimitedUntil = time.Now().Add(observedSearchTTL)
		st.revokeInventoryScopeLocked(run.actor, run.scope.key)
		return errInventoryScopeLimit
	}
	if err != nil {
		st.failInventoryLocked()
		return errInventoryStorage
	}
	run.partial = true
	admission.Admitted -= len(deletions)
	admission.Retained = max(0, admission.Retained-len(changed))
	admission.RunRetained = max(0, admission.RunRetained-len(changed))
	return nil
}

func (st *observedSearchStore) accountInventoryPageLocked(ctx context.Context, run *inventorySearchRun, page resourcev2.SourcePage, admission namesearch.DiskAdmission, writeErr error) (inventoryPageAdmission, error) {
	if admission.Revision != 0 || writeErr == nil {
		st.noteSearchSuccessLocked(run.scope.key, run.read.inventoryOwner)
		run.scope.deadline = time.Now().Add(run.ttl)
	}
	if admission.Revision != 0 || admission.Quota {
		run.partial = run.partial || admission.RunRetained < run.retained
		run.partitionRetained, run.retained = admission.Retained, admission.RunRetained
		run.scope.retained = admission.Retained
	}
	if writeErr != nil {
		run.partial = true
		return inventoryPageAdmission{}, st.inventoryErrorLocked(ctx, writeErr)
	}
	saturated := admission.Quota && admission.Omitted == len(page.Records)
	report := inventoryPageAdmission{
		Admitted:   uint64(admission.Admitted),                     //nolint:gosec // Committed input count is bounded by the page size.
		Omitted:    uint64(len(page.Records) - admission.Admitted), //nolint:gosec // A write cannot admit more than the page input count.
		Saturated:  saturated,
		OwnerQuota: saturated && admission.OwnerQuota,
	}
	run.complete = page.NextCursor == nil
	run.partial = run.partial || page.Coverage.Kind != readCoverageComplete || report.Omitted != 0
	st.inventoryPages++
	st.inventoryRecords += uint64(len(page.Records))
	st.inventoryOmitted += report.Omitted
	return report, nil
}

func (run *inventorySearchRun) contradictedLocked(row *namesearch.DiskRow) bool {
	if run.read.inventoryConflictLocked(run.id, row.Identity, &row.Incarnation) {
		return true
	}
	address := observedSearchAddress{pluginID: row.Document.Plugin, connectionID: row.Document.Connection, addressKey: row.Identity}
	passive := run.actor.byAddress[address]
	return passive != nil && !sameIncarnation(passive.reference.Incarnation, &row.Incarnation)
}
