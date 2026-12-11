package resource

import (
	"context"
	"errors"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const inventoryMutationTimeout = 500 * time.Millisecond

// Watch publications may carry many records. Batch their conditional deletes
// without journaling row bodies or allocating a transaction-sized slice for
// passive-only actors. The caller keeps store.mu through the whole frame.
type inventoryMemberChanges struct {
	store     *observedSearchStore
	actor     *observedSearchActor
	route     observedSearchRouteKey
	deadline  time.Time
	retire    bool
	deletions []namesearch.DiskDeletion
}

type inventoryFiniteCandidate struct {
	id, revision uint64
	blocked      bool
}

type inventoryFiniteProbe struct {
	disk *namesearch.DiskStore
	rows [MaxEstateInventoryPageSize]inventoryFiniteCandidate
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
		scope := st.inventoryScopeForAddressLocked(actor, read.key, page.Records[i].AddressKey)
		if scope == nil || (!scope.writing && scope.proofRevision <= read.inventoryRevision) {
			continue
		}
		if probe == nil {
			probe = new(inventoryFiniteProbe)
			probe.disk = st.inventory
		}
		probe.rows[i].id, probe.rows[i].revision = scope.id, scope.proofRevision
	}
	return probe
}

func (probe *inventoryFiniteProbe) load(ctx context.Context, revision uint64, page *HostSourcePage) error {
	ctx, cancel := context.WithTimeout(ctx, inventoryMutationTimeout)
	defer cancel()
	return probe.disk.View(ctx, func(read *namesearch.DiskRead) error {
		for i := range page.Records {
			candidate := &probe.rows[i]
			if candidate.id == 0 {
				continue
			}
			row := &page.Records[i]
			proof, found, err := read.Identity(candidate.id, row.AddressKey)
			if err != nil {
				return err
			}
			candidate.blocked = found && proof.Revision > revision && !sameIncarnation(row.Record.Reference.Incarnation, &proof.Incarnation)
		}
		return nil
	})
}

func (changes *inventoryMemberChanges) finiteConflictLocked(read observedSearchRouteRead, probe *inventoryFiniteProbe, index int, address string, incarnation *string) bool {
	if changes.store == nil {
		return false
	}
	scope := changes.store.inventoryScopeForAddressLocked(changes.actor, changes.route, address)
	if scope == nil {
		return false
	}
	if read.inventoryReplacementConflictLocked(changes.actor.principal.Owner(), address, incarnation) {
		return true
	}
	if probe != nil && probe.disk == changes.store.inventory {
		candidate := probe.rows[index]
		if candidate.id == scope.id && candidate.revision == scope.proofRevision {
			return candidate.blocked
		}
	}
	// Another receipt may have been acknowledged after the unlocked probe.
	// Keep the finite page's other rows, but don't contradict this partition.
	return scope.proofRevision > read.inventoryRevision
}

func (st *observedSearchStore) inventoryChangesLocked(actor *observedSearchActor, route observedSearchRouteKey) inventoryMemberChanges {
	var changes inventoryMemberChanges
	if st.inventoryReadyLocked() && actor != nil && len(actor.inventoryScopes) != 0 {
		changes.store, changes.actor, changes.route = st, actor, route
	}
	return changes
}

func (changes *inventoryMemberChanges) replace(address string, incarnation *string) {
	if changes.store == nil || incarnation == nil {
		return
	}
	if scope := changes.store.inventoryScopeForAddressLocked(changes.actor, changes.route, address); scope != nil {
		changes.store.recordInventoryReplacementLocked(changes.route, changes.actor.principal.Owner(), address, incarnation)
		changes.append(scope, address, incarnation, true)
	}
}

func (changes *inventoryMemberChanges) remove(remove observedSearchRemoval) {
	if changes.store == nil {
		return
	}
	if scope := changes.store.inventoryScopeForAddressLocked(changes.actor, changes.route, remove.addressKey); scope != nil {
		changes.append(scope, remove.addressKey, remove.incarnation, false)
	}
}

func (changes *inventoryMemberChanges) append(scope *inventorySearchScope, address string, incarnation *string, different bool) {
	if len(address) > maxObservedSearchKeyBytes {
		return
	}
	if changes.retire {
		changes.store.revokeInventoryScopeLocked(changes.actor, scope.key)
		return
	}
	changes.deletions = append(changes.deletions, namesearch.DiskDeletion{Partition: scope.id, Identity: address, Incarnation: incarnation, Different: different})
	if len(changes.deletions) == DefaultEstateInventoryPageSize {
		changes.flush()
	}
}

func (changes *inventoryMemberChanges) flush() {
	if len(changes.deletions) == 0 || !changes.store.inventoryReadyLocked() {
		return
	}
	if changes.deadline.IsZero() {
		changes.deadline = time.Now().Add(inventoryMutationTimeout)
	}
	ctx, cancel := context.WithDeadline(context.Background(), changes.deadline)
	changed, err := changes.store.inventory.DeleteIdentities(ctx, changes.deletions)
	cancel()
	switch {
	case errors.Is(err, namesearch.ErrDiskQuota), errors.Is(err, context.DeadlineExceeded):
		changes.actor.inventoryLimitedUntil = time.Now().Add(observedSearchTTL)
		changes.retire = true
		for _, deletion := range changes.deletions {
			if scope := changes.actor.inventoryByID[deletion.Partition]; scope != nil {
				changes.store.revokeInventoryScopeLocked(changes.actor, scope.key)
			}
		}
	case err != nil:
		changes.store.failInventoryLocked()
		changes.store = nil
	}
	clear(changes.deletions)
	changes.deletions = changes.deletions[:0]
	if err != nil {
		return
	}
	for _, id := range changed {
		changes.store.noteInventoryRemovalLocked(changes.actor, id)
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
	changes := st.inventoryChangesLocked(st.actors[owner], key)
	if changes.store == nil {
		return
	}
	if request.Operation == string(resourcev2.OperationDelete) {
		remove := observedSearchRemoval{addressKey: address, incarnation: ref.Incarnation}
		st.recordRemovalLocked(key, owner, remove)
		changes.remove(remove)
	} else {
		changes.replace(address, ref.Incarnation)
	}
	changes.flush()
}
