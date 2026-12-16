package resource

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const inventoryMutationTimeout = 500 * time.Millisecond

// Unlike the address journal, a hand-off can cross a gap with no active
// reads for this owner. Remember the last affected run for each owner and
// kind. Overflow only costs extra provider reads, never a missed mutation.
func (st *observedSearchStore) noteInventoryMutationLocked(owner string, route observedSearchRouteKey, kind string) {
	if st.inventorySerial == 0 {
		return
	}
	if len(st.inventoryMutationRuns) >= maxObservedInventoryTotalScopes {
		st.inventoryMutationFloor = st.inventorySerial
		clear(st.inventoryMutationRuns)
		return
	}
	if st.inventoryMutationRuns == nil {
		st.inventoryMutationRuns = make(map[[sha256.Size]byte]uint64)
	}
	key := observedSearchScopeDigest(owner, kind, route.pluginID, route.connectionID)
	st.inventoryMutationRuns[key] = st.inventorySerial
}

func (run *inventorySearchRun) mutatedSince(point estateInventoryReadPoint) bool {
	st := run.store
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.inventoryMutationRuns) == 0 {
		return point.run <= st.inventoryMutationFloor
	}
	key := run.scope.key
	digest := observedSearchScopeDigest(run.actor.principal.Owner(), key.resourceKey, key.pluginID, key.connectionID)
	return point.run <= max(st.inventoryMutationFloor, st.inventoryMutationRuns[digest])
}

// The caller journals and publishes an entire frame under store.mu. Only
// inventory actors with potential receipts create conditional deletions.
type inventoryMemberChanges struct {
	store      *observedSearchStore
	actor      *observedSearchActor
	route      observedSearchRouteKey
	throughRun uint64
	deletions  []namesearch.DiskDeletion
}

type inventoryMutationBatch struct {
	actor      *observedSearchActor
	disk       *namesearch.DiskStore
	deadline   time.Time
	throughRun uint64
	deletions  []namesearch.DiskDeletion
}

type inventoryMemberDeletion struct {
	incarnation *string
	throughRun  uint64
	different   bool
}

func (d inventoryMemberDeletion) rejects(row *namesearch.DiskRow) bool {
	return row.Run <= d.throughRun && (d.incarnation == nil || (row.Incarnation != *d.incarnation) == d.different)
}

type inventoryMemberDeletions map[string][]inventoryMemberDeletion

func (deletions inventoryMemberDeletions) rejects(row *namesearch.DiskRow) bool {
	for _, d := range deletions[row.Identity] {
		if d.rejects(row) {
			return true
		}
	}
	return false
}

type inventoryFiniteCandidate struct {
	id, revision uint64
	blocked      bool
}

type inventoryFiniteProbeKey struct {
	index int
	id    uint64
}

type inventoryFiniteProbe struct {
	disk *namesearch.DiskStore
	rows [MaxEstateInventoryPageSize]inventoryFiniteCandidate
	more map[inventoryFiniteProbeKey]inventoryFiniteCandidate
}

// Point reads are needed only for a finite page that crossed publication.
// Release host locks before touching disk, then fence the decisions when the
// caller is ready to publish. No provider calls occur on this path.
func (st *observedSearchStore) probeFiniteInventory(ctx context.Context, actor *observedSearchActor, read observedSearchRouteRead, page *HostSourcePage) *inventoryFiniteProbe {
	if actor == nil || read.scope == nil {
		return nil
	}
	probe := st.captureFiniteInventoryProbe(actor, read, page)
	if probe == nil {
		return nil
	}
	if err := probe.load(ctx, read.inventoryRevision, page); err != nil {
		for i := range page.Records {
			probe.rows[i].blocked = probe.rows[i].id != 0
		}
		for key, candidate := range probe.more {
			candidate.blocked = true
			probe.more[key] = candidate
		}
		if ctx.Err() == nil && !errors.Is(err, context.DeadlineExceeded) {
			st.mu.Lock()
			if st.inventory == probe.disk {
				st.failInventoryLocked()
			}
			st.mu.Unlock()
		}
	}
	return probe
}

func (st *observedSearchStore) captureFiniteInventoryProbe(actor *observedSearchActor, read observedSearchRouteRead, page *HostSourcePage) *inventoryFiniteProbe {
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.inventoryReadyLocked() || st.actors[actor.principal.Owner()] != actor || len(actor.inventoryTargets) == 0 {
		return nil
	}
	var probe *inventoryFiniteProbe
	for i := range page.Records {
		for scope := range st.inventoryScopesForAddressLocked(actor, read.key, page.Records[i].AddressKey) {
			if !scope.writing && scope.proofRevision <= read.inventoryRevision {
				continue
			}
			if probe == nil {
				probe = new(inventoryFiniteProbe)
				probe.disk = st.inventory
			}
			candidate := inventoryFiniteCandidate{id: scope.id, revision: scope.proofRevision, blocked: false}
			if probe.rows[i].id == 0 {
				probe.rows[i] = candidate
			} else {
				if probe.more == nil {
					probe.more = make(map[inventoryFiniteProbeKey]inventoryFiniteCandidate)
				}
				probe.more[inventoryFiniteProbeKey{i, scope.id}] = candidate
			}
		}
	}
	return probe
}

func (probe *inventoryFiniteProbe) load(ctx context.Context, revision uint64, page *HostSourcePage) error {
	ctx, cancel := context.WithTimeout(ctx, inventoryMutationTimeout)
	defer cancel()
	return probe.disk.View(ctx, func(read *namesearch.DiskRead) error {
		load := func(candidate *inventoryFiniteCandidate, row *viewdata.HostRecord) error {
			proof, found, err := read.Identity(candidate.id, row.AddressKey)
			candidate.blocked = found && proof.Revision > revision && !sameIncarnation(row.Record.Reference.Incarnation, &proof.Incarnation)
			return err
		}
		for i := range page.Records {
			if err := ctx.Err(); err != nil {
				return err
			}
			if candidate := &probe.rows[i]; candidate.id != 0 {
				if err := load(candidate, &page.Records[i]); err != nil {
					return err
				}
			}
		}
		for key, candidate := range probe.more {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := load(&candidate, &page.Records[key.index]); err != nil {
				return err
			}
			probe.more[key] = candidate
		}
		return nil
	})
}

func (changes *inventoryMemberChanges) finiteConflictLocked(read observedSearchRouteRead, probe *inventoryFiniteProbe, index int, address string, incarnation *string) bool {
	if changes.store == nil {
		return false
	}
	checked := false
	for scope := range changes.store.inventoryScopesForAddressLocked(changes.actor, changes.route, address) {
		if !checked && read.inventoryReplacementConflictLocked(changes.actor.principal.Owner(), address, incarnation) {
			return true
		}
		checked = true
		// A write may not have reached the disk snapshot. Fence only the
		// provisional rows that contradict this finite record.
		for i := range scope.provisional {
			row := &scope.provisional[i]
			if row.Identity == address && !sameIncarnation(incarnation, &row.Incarnation) {
				return true
			}
		}
		if probe != nil && probe.disk == changes.store.inventory {
			candidate := probe.rows[index]
			if candidate.id != scope.id {
				candidate = probe.more[inventoryFiniteProbeKey{index, scope.id}]
			}
			if candidate.id == scope.id && candidate.revision == scope.proofRevision {
				if candidate.blocked {
					return true
				}
				continue
			}
		}
		// A receipt acknowledged after the probe may contradict this row.
		if scope.proofRevision > read.inventoryRevision {
			return true
		}
	}
	return false
}

func (st *observedSearchStore) inventoryChangesLocked(actor *observedSearchActor, route observedSearchRouteKey) inventoryMemberChanges {
	var changes inventoryMemberChanges
	if st.inventoryReadyLocked() && actor != nil && len(actor.inventoryScopes) != 0 {
		changes.store, changes.actor, changes.route, changes.throughRun = st, actor, route, st.inventorySerial
	}
	return changes
}

// An unordered finite page cannot contradict live identity.
func (changes *inventoryMemberChanges) replaceFiniteLocked(address string, incarnation *string) {
	if changes.store == nil {
		return
	}
	key := observedSearchAddress{pluginID: changes.route.pluginID, connectionID: changes.route.connectionID, addressKey: address}
	previous := changes.actor.byAddress[key]
	if previous == nil || !previous.isLive() || sameIncarnation(previous.reference.Incarnation, incarnation) {
		changes.replace(address, incarnation)
	}
}

func (changes *inventoryMemberChanges) replace(address string, incarnation *string) {
	if changes.store == nil || incarnation == nil {
		return
	}
	recorded := false
	for scope := range changes.store.inventoryScopesForAddressLocked(changes.actor, changes.route, address) {
		if !recorded {
			changes.store.recordInventoryReplacementLocked(changes.route, changes.actor.principal.Owner(), address, incarnation)
			recorded = true
		}
		changes.append(scope, address, incarnation, true)
	}
}

func (changes *inventoryMemberChanges) remove(remove observedSearchRemoval) {
	if changes.store == nil {
		return
	}
	for scope := range changes.store.inventoryScopesForAddressLocked(changes.actor, changes.route, remove.addressKey) {
		changes.append(scope, remove.addressKey, remove.incarnation, false)
	}
}

func (changes *inventoryMemberChanges) append(scope *inventorySearchScope, address string, incarnation *string, different bool) {
	if scope.firstRun > changes.throughRun || len(address) > maxObservedSearchKeyBytes || scope.retained == 0 && !scope.writing {
		return
	}
	if incarnation != nil && len(*incarnation) > maxObservedSearchKeyBytes {
		if !different {
			return
		}
		// Every on-disk incarnation is shorter.
		incarnation, different = nil, false
	}
	if changes.store.inventoryDeleting+len(changes.deletions) >= maxObservedSearchRows {
		changes.store.retireUnwritableInventoryScopeLocked(changes.actor, scope)
		return
	}
	changes.deletions = append(changes.deletions, namesearch.DiskDeletion{Partition: scope.id, Identity: address, Incarnation: incarnation, Different: different})
}

// Publish fences before releasing the caller's locks. The disk might not
// change until much later, and a newer run must survive the delayed delete.
func (changes *inventoryMemberChanges) stageLocked() *inventoryMutationBatch {
	st := changes.store
	if len(changes.deletions) == 0 || !st.inventoryReadyLocked() {
		return nil
	}
	deletions := changes.deletions[:0]
	for _, d := range changes.deletions {
		if scope := changes.actor.inventoryByID[d.Partition]; scope != nil {
			scope.revision++
			deletions = append(deletions, d)
		}
	}
	clear(changes.deletions[len(deletions):])
	if len(deletions) == 0 {
		return nil
	}
	mutation := &inventoryMutationBatch{
		actor: changes.actor, disk: st.inventory, deadline: time.Now().Add(inventoryMutationTimeout),
		throughRun: changes.throughRun, deletions: deletions,
	}
	if st.inventoryMutations == nil {
		st.inventoryMutations = make(map[*inventoryMutationBatch]struct{})
	}
	st.inventoryMutations[mutation] = struct{}{}
	st.inventoryDeleting += len(deletions)
	st.inventoryReportVersion++
	// The removal is in force now, before the disk catches up: a search no longer returns what it names.
	st.inventoryChangedLocked(changes.actor)
	return mutation
}

// Drain staged changes with one worker. Neither a source frame nor an exact
// Get failure should wait for the writer after publishing its logical fence.
func (changes *inventoryMemberChanges) enqueueLocked() {
	mutation := changes.stageLocked()
	if mutation == nil {
		return
	}
	st := changes.store
	st.inventoryMutationQueue = append(st.inventoryMutationQueue, mutation)
	if !st.inventoryMutationWorker {
		st.inventoryMutationWorker = true
		go st.drainInventoryMutations()
	}
}

func (st *observedSearchStore) drainInventoryMutations() {
	for {
		st.mu.Lock()
		queue := st.inventoryMutationQueue
		if len(queue) == 0 {
			st.inventoryMutationQueue = nil
			st.inventoryMutationWorker = false
			st.mu.Unlock()
			return
		}
		mutation := queue[0]
		queue[0] = nil
		st.inventoryMutationQueue = queue[1:]
		st.mu.Unlock()
		mutation.commit(st)
	}
}

func (st *observedSearchStore) visitInventoryDeletionsLocked(visit func(partition uint64, address string, deletion inventoryMemberDeletion)) {
	for mutation := range st.inventoryMutations {
		if mutation.disk != st.inventory {
			continue
		}
		for _, d := range mutation.deletions {
			visit(d.Partition, d.Identity, inventoryMemberDeletion{
				incarnation: d.Incarnation, throughRun: mutation.throughRun, different: d.Different,
			})
		}
	}
}

func (st *observedSearchStore) inventoryDeletionPendingLocked(partition uint64, row *namesearch.DiskRow) bool {
	for mutation := range st.inventoryMutations {
		if mutation.disk != st.inventory || row.Run > mutation.throughRun {
			continue
		}
		for _, d := range mutation.deletions {
			if d.Partition == partition && d.Identity == row.Identity &&
				(d.Incarnation == nil || (row.Incarnation != *d.Incarnation) == d.Different) {
				return true
			}
		}
	}
	return false
}

func (mutation *inventoryMutationBatch) commit(st *observedSearchStore) {
	ctx, cancel := context.WithDeadline(context.Background(), mutation.deadline)
	changed, err := mutation.disk.DeleteIdentities(ctx, mutation.deletions, mutation.throughRun)
	cancel()
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(st.inventoryMutations, mutation)
	st.inventoryDeleting -= len(mutation.deletions)
	st.inventoryReportVersion++
	if mutation.disk != st.inventory || !st.inventoryReadyLocked() {
		return
	}
	if err != nil {
		mutation.failLocked(st, err)
		return
	}
	for _, id := range changed {
		if scope := mutation.actor.inventoryByID[id]; scope != nil && st.inventoryScopeCurrentLocked(mutation.actor, scope) {
			st.noteInventoryRemovalLocked(mutation.actor, id)
		}
	}
}

func (mutation *inventoryMutationBatch) failLocked(st *observedSearchStore, err error) {
	for _, deletion := range mutation.deletions {
		if scope := mutation.actor.inventoryByID[deletion.Partition]; scope != nil && st.inventoryScopeCurrentLocked(mutation.actor, scope) {
			if !errors.Is(err, namesearch.ErrDiskQuota) && !errors.Is(err, context.DeadlineExceeded) {
				st.failInventoryLocked()
				return
			}
			st.retireUnwritableInventoryScopeLocked(mutation.actor, scope)
		}
	}
}

func (st *observedSearchStore) noteInventoryRemovalLocked(actor *observedSearchActor, id uint64) {
	if scope := actor.inventoryByID[id]; scope != nil {
		scope.revision++
		st.inventoryReportVersion++
		if scope.latest != nil {
			scope.latest.partial = true
		}
	}
}

// A completed native mutation can contradict inventory without creating a
// passive observation. Only the calling window's proof is affected.
func (c *controller) observeInventoryMutation(ctx context.Context, pluginID string, generation *pluginState, request resourcev2.MutationRequest, ref resourcev2.ResourceReference) {
	caller, ok := invocation.FromContext(ctx)
	if !ok || caller.Principal().Kind() != invocation.KindWindow {
		return
	}
	address, err := sourceReferenceKey(ref)
	if err != nil {
		return
	}
	if mutation := c.stageInventoryMutation(ctx, pluginID, generation, request, ref, address, caller.Principal().Owner()); mutation != nil {
		mutation.commit(&c.searchObservations)
	}
}

func (c *controller) stageInventoryMutation(ctx context.Context, pluginID string, generation *pluginState, request resourcev2.MutationRequest, ref resourcev2.ResourceReference, address, owner string) *inventoryMutationBatch {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if c.currentGenerationLocked(ctx, pluginID, generation) != nil || !c.referenceCurrentLocked(pluginID, request.Route, ref) {
		return nil
	}
	st := &c.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	key := observedSearchRouteKey{pluginID, request.Route.Connection}
	st.noteInventoryMutationLocked(owner, key, ref.Address.Type)
	changes := st.inventoryChangesLocked(st.actors[owner], key)
	if changes.store == nil {
		return nil
	}
	if request.Operation == string(resourcev2.OperationDelete) {
		remove := observedSearchRemoval{addressKey: address, incarnation: ref.Incarnation}
		st.recordRemovalLocked(key, owner, remove)
		changes.remove(remove)
	} else {
		changes.replace(address, ref.Incarnation)
	}
	return changes.stageLocked()
}
