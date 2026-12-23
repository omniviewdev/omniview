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
	Saturated         bool // Capacity rejected every writable row.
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
	// share is the pass that the windows of the route read together; it is nil for a scan that no scheduler drives. sharedFloor is the number of the last answer of
	// that pass that the scan has taken or has put behind it: a retry, or a scan that starts again, reads the provider again for what is that old.
	share       *estateInventoryShare
	sharedFloor uint64
	replayed    bool // A shared answer is not a fresh probe of the route.
	point       estateInventoryReadPoint
	// held says that the scan reads lists that the host follows, and that its cursor is a row of theirs (heldInventoryPage).
	held bool

	// Protected by store.mu.
	read                        observedSearchRouteRead
	retained, partitionRetained int
	complete, partial, closed   bool
}

type inventoryScopeAllocation struct {
	actor *observedSearchActor
	scope *inventorySearchScope
	read  observedSearchRouteRead
}

type inventoryPageWrite struct {
	disk          *namesearch.DiskStore
	rows          []namesearch.DiskRow
	admission     namesearch.DiskAdmission
	err           error
	scopeRevision uint64
	deadline      time.Time
	withdrawn     [MaxEstateInventoryPageSize]bool
	counted       bool
}

func (c *controller) beginInventorySearch(ctx context.Context, pluginID string, target resourcev2.ReadTarget, admission catalogAdmission, catalog observedSearchCatalog, kindName string, policyEpoch uint64, proof *inventoryCatalogProof, shape inventorySearchShape) (*inventorySearchRun, error) {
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
	if principal.Kind() != invocation.KindWindow {
		return nil, resourcev2.NewError("FORBIDDEN", "Inventory requires an authenticated host window.")
	}
	run, allocation, err := c.prepareInventoryRun(ctx, principal, key, target, admission.generation, proof, shape)
	if allocation.scope == nil {
		return run, err
	}
	id, err := allocation.scope.disk.NewPartition(ctx, principal.Owner())
	if err != nil {
		return c.finishInventoryAllocation(ctx, allocation, proof, 0, err, nil)
	}
	_, policyErr := c.boundary.Admit(ctx, inventoryAttachOperation, key.target())
	return c.finishInventoryAllocation(ctx, allocation, proof, id, nil, policyErr)
}

func (c *controller) prepareInventoryRun(ctx context.Context, principal invocation.Principal, key observedSearchScopeKey, target resourcev2.ReadTarget, generation *pluginState, proof *inventoryCatalogProof, shape inventorySearchShape) (*inventorySearchRun, inventoryScopeAllocation, error) {
	var empty inventoryScopeAllocation
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if ctx.Err() != nil || c.plugins[key.pluginID] != generation || !c.observedSearchScopeCurrentLocked(key) {
		return nil, empty, retiredInventorySearch()
	}
	st := &c.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	owner := principal.Owner()
	actor := st.actors[owner]
	if actor == nil || actor.principal != principal || !actor.inventoryEnabled || actor.inventoryEpoch != key.inventoryEpoch {
		return nil, empty, retiredInventorySearch()
	}
	if !st.inventoryReadyLocked() {
		return nil, empty, errInventoryStorage
	}
	digest := observedSearchScopeDigest(owner, key.resourceKey, key.authority, key.queryScope)
	read := st.beginTrackedRouteReadLocked(key.routeKey(), &digest)
	if read.scope == nil {
		st.endRouteReadLocked(read)
		return nil, empty, errInventoryScopeLimit
	}
	scope, err := st.prepareInventoryScopeLocked(actor, key, target, shape, time.Now())
	if err != nil {
		st.endRouteReadLocked(read)
		return nil, empty, err
	}
	if scope.id != 0 {
		return c.startInventoryRunLocked(actor, scope, read, proof), empty, nil
	}
	return nil, inventoryScopeAllocation{actor: actor, scope: scope, read: read}, nil
}

func (c *controller) finishInventoryAllocation(ctx context.Context, allocation inventoryScopeAllocation, proof *inventoryCatalogProof, id uint64, allocationErr, policyErr error) (*inventorySearchRun, error) {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	st := &c.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	actor, scope, read := allocation.actor, allocation.scope, allocation.read
	st.releaseInventoryAllocationLocked(actor, scope)
	run, err := c.registerInventoryAllocationLocked(ctx, allocation, proof, id, allocationErr, policyErr)
	if err != nil {
		st.endRouteReadLocked(read)
		if id != 0 && scope.disk == st.inventory {
			st.queueInventoryRetirementLocked(id)
		}
	}
	return run, err
}

func (c *controller) registerInventoryAllocationLocked(ctx context.Context, allocation inventoryScopeAllocation, proof *inventoryCatalogProof, id uint64, allocationErr, policyErr error) (*inventorySearchRun, error) {
	st := &c.searchObservations
	actor, scope, read := allocation.actor, allocation.scope, allocation.read
	key := scope.key
	switch {
	case policyErr != nil:
		return nil, policyErr
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case read.retiredLocked(), !c.observedSearchScopeCurrentLocked(key),
		st.actors[actor.principal.Owner()] != actor, !actor.inventoryEnabled, actor.inventoryEpoch != key.inventoryEpoch,
		actor.inventoryScopes[key] != nil:
		return nil, retiredInventorySearch()
	case !st.inventoryReadyLocked(), scope.disk != st.inventory:
		return nil, errInventoryStorage
	case allocationErr != nil:
		return nil, st.inventoryAllocationErrorLocked(ctx, actor, allocationErr)
	}
	st.registerInventoryScopeLocked(actor, scope, id)
	return c.startInventoryRunLocked(actor, scope, read, proof), nil
}

func (c *controller) startInventoryRunLocked(actor *observedSearchActor, scope *inventorySearchScope, read observedSearchRouteRead, proof *inventoryCatalogProof) *inventorySearchRun {
	st := &c.searchObservations
	if scope.latest != nil {
		scope.latest.closeLocked()
	}
	read.inventoryOwner = actor.principal.Owner()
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
	run.point = estateInventoryReadPoint{run: run.id, at: time.Now()}
	run.deadline, run.ttl = run.point.at.Add(lifetime), max(observedSearchTTL, lifetime+estateInventoryRefresh+estateInventoryTimeout)
	run.partitionRetained = scope.retained
	scope.latest = run
	return run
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
// Exact scopes establish all coordinates from the partition. Broad scopes
// retain the coordinates from the validated native reference, never its body.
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
		if err != nil || len(address) > maxObservedSearchKeyBytes {
			continue
		}
		if scope.exactPrefix != "" {
			if inventoryAddressPrefix(address) != scope.exactPrefix {
				continue
			}
		} else if !scope.acceptsIdentity(ref.Address) {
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
	if scope.exactPrefix == "" {
		var valid bool
		address, valid = decodeInventoryAddress(row.Identity)
		if !valid || address.ID != doc.Name || !scope.acceptsIdentity(address) {
			return empty, false
		}
	}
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
	write, err := c.prepareInventoryWrite(ctx, run, rows)
	if err != nil {
		return empty, err
	}
	if len(write.rows) != 0 {
		write.admission, write.err = write.disk.WritePage(ctx, run.scope.id, write.rows)
	}
	return c.acknowledgeInventoryWrite(ctx, run, page, &write)
}

func (c *controller) prepareInventoryWrite(ctx context.Context, run *inventorySearchRun, rows []namesearch.DiskRow) (inventoryPageWrite, error) {
	var write inventoryPageWrite
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if !c.observedSearchScopeCurrentLocked(run.scope.key) {
		return write, retiredInventorySearch()
	}
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	st.pruneLocked(time.Now())
	if err := run.currentLocked(ctx); err != nil {
		return write, err
	}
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
	write.disk, write.rows, write.scopeRevision = st.inventory, kept, run.scope.revision
	return write, nil
}

func (c *controller) acknowledgeInventoryWrite(ctx context.Context, run *inventorySearchRun, page resourcev2.SourcePage, write *inventoryPageWrite) (inventoryPageAdmission, error) {
	// A denial after the transaction retires even committed rows. A page
	// timeout, by contrast, does not undo an acknowledged batch.
	policyCtx := context.WithoutCancel(ctx)
	for {
		policyErr := c.authorizeInventorySearch(policyCtx, run, true)
		out, deletions, reconcile, err := c.tryAcknowledgeInventoryWrite(ctx, run, page, write, policyErr)
		if !reconcile {
			return out, err
		}
		if reconcileErr := write.reconcile(run, deletions); reconcileErr != nil {
			return inventoryPageAdmission{}, run.failInventoryWrite(write.disk, reconcileErr)
		}
	}
}

func (c *controller) tryAcknowledgeInventoryWrite(ctx context.Context, run *inventorySearchRun, page resourcev2.SourcePage, write *inventoryPageWrite, policyErr error) (inventoryPageAdmission, []namesearch.DiskDeletion, bool, error) {
	var empty inventoryPageAdmission
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	st, scope := run.store, run.scope
	st.mu.Lock()
	defer st.mu.Unlock()
	err := policyErr
	if err == nil {
		if c.observedSearchScopeCurrentLocked(scope.key) {
			err = run.publicationFenceLocked()
		} else {
			err = retiredInventorySearch()
		}
	}
	if err != nil {
		st.finishInventoryWriteLocked(scope)
		st.abortInventoryWriteLocked(run, write.admission.Revision)
		return empty, nil, false, err
	}
	deletions := write.contradictedRowsLocked(run)
	if len(deletions) != 0 || write.scopeRevision != scope.revision {
		write.scopeRevision = scope.revision
		return empty, deletions, true, nil
	}
	st.finishInventoryWriteLocked(scope)
	if write.admission.Replaced {
		scope.revision++
	}
	if revision := write.admission.Revision; revision != 0 {
		st.inventoryProofRevision, scope.proofRevision = revision, revision
		// All rows projected from a page share one deadline.
		expires := write.rows[0].ExpiresAt
		scope.nextExpiry = earlierEstateInventory(scope.nextExpiry, expires)
		run.actor.inventoryExpiry = earlierEstateInventory(run.actor.inventoryExpiry, expires)
		st.scheduleExpiryLocked(run.actor)
		st.inventoryChangedLocked(run.actor)
	}
	out, err := st.accountInventoryPageLocked(ctx, run, page, write)
	return out, nil, false, err
}

func (st *observedSearchStore) finishInventoryWriteLocked(scope *inventorySearchScope) {
	scope.writing, scope.pending, scope.provisional = false, nil, nil
	st.inventoryReportVersion++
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

// Journaling makes a removal visible even if no row existed when it ran.
// Keep the revision provisional while deleting any contradicted inputs.
func (write *inventoryPageWrite) contradictedRowsLocked(run *inventorySearchRun) []namesearch.DiskDeletion {
	var deletions []namesearch.DiskDeletion
	for i := range write.rows {
		row := &write.rows[i]
		if write.admission.Includes(i) && !write.withdrawn[i] && run.contradictedLocked(row) {
			write.withdrawn[i] = true
			deletions = append(deletions, namesearch.DiskDeletion{Partition: run.scope.id, Identity: row.Identity, Incarnation: &row.Incarnation, Different: false})
		}
	}
	if len(deletions) != 0 {
		run.partial = true
		write.admission.Admitted -= len(deletions)
	}
	return deletions
}

func (write *inventoryPageWrite) reconcile(run *inventorySearchRun, deletions []namesearch.DiskDeletion) error {
	if write.deadline.IsZero() {
		write.deadline = time.Now().Add(inventoryMutationTimeout)
	}
	ctx, cancel := context.WithDeadline(context.Background(), write.deadline)
	defer cancel()
	if len(deletions) != 0 {
		if _, err := write.disk.DeleteIdentities(ctx, deletions, run.id); err != nil {
			return err
		}
	}
	// A separate mutation may already have deleted some inputs before our
	// cleanup. Its removal cannot be inferred from our delete result.
	err := write.disk.View(ctx, func(read *namesearch.DiskRead) error {
		var err error
		write.admission.Retained, err = read.Coverage(run.scope.id, 0)
		if err != nil {
			return err
		}
		write.admission.RunRetained, err = read.Coverage(run.scope.id, run.id)
		return err
	})
	write.counted = err == nil
	return err
}

func (run *inventorySearchRun) failInventoryWrite(disk *namesearch.DiskStore, err error) error {
	st, scope := run.store, run.scope
	st.mu.Lock()
	defer st.mu.Unlock()
	st.finishInventoryWriteLocked(scope)
	if disk != st.inventory || !st.inventoryScopeCurrentLocked(run.actor, scope) {
		return retiredInventorySearch()
	}
	st.retireUnwritableInventoryScopeLocked(run.actor, scope)
	if errors.Is(err, namesearch.ErrDiskQuota) || errors.Is(err, context.DeadlineExceeded) {
		return errInventoryScopeLimit
	}
	st.failInventoryLocked()
	return errInventoryStorage
}

func (st *observedSearchStore) accountInventoryPageLocked(ctx context.Context, run *inventorySearchRun, page resourcev2.SourcePage, write *inventoryPageWrite) (inventoryPageAdmission, error) {
	admission, writeErr := write.admission, write.err
	if admission.Revision != 0 || writeErr == nil {
		st.noteSearchSuccessLocked(run.scope.key, run.read.inventoryOwner)
		run.scope.deadline = time.Now().Add(run.ttl)
	}
	if admission.Revision != 0 || admission.Quota || write.counted {
		run.partial = run.partial || admission.RunRetained < run.retained
		run.partitionRetained, run.retained = admission.Retained, admission.RunRetained
		run.scope.retained = admission.Retained
	}
	if writeErr != nil {
		run.partial = true
		return inventoryPageAdmission{}, st.inventoryErrorLocked(ctx, writeErr)
	}
	saturated := admission.Quota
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
	if run.read.inventoryConflictLocked(run.point.run, row.Identity, &row.Incarnation) {
		return true
	}
	address := observedSearchAddress{pluginID: row.Document.Plugin, connectionID: row.Document.Connection, addressKey: row.Identity}
	passive := run.actor.byAddress[address]
	return passive != nil && !sameIncarnation(passive.reference.Incarnation, &row.Incarnation)
}
