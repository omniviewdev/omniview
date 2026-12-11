package resource

import (
	"context"
	"errors"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const maxObservedDiskRejections = 64

// Only in-flight physical deletions are tracked in memory. Revision keeps a
// delayed miss from hiding a new proof at the same address or handle.
type observedDiskProof struct {
	partition, revision uint64
	handle              string
}

type observedDiskRejection struct {
	proof observedDiskProof
	disk  *namesearch.DiskStore
	actor *observedSearchActor
	scope *inventorySearchScope
}

type observedSearchGetClaimKey struct{}

type observedSearchGetCheck struct {
	current    func(context.Context) bool
	addressKey string
	replaced   bool
}

// The SDK rejects changed incarnations before returning a HostRecord. This
// is direct replacement evidence, unlike a provider or catalog reset error.
func (check *observedSearchGetCheck) noteInvalidResult(err error, expected *string, ref resourcev2.ResourceReference) {
	if check == nil || resourcev2.ErrorCode(err) != scopeCodeResetRequired ||
		ref.Incarnation == nil || sameIncarnation(ref.Incarnation, expected) {
		return
	}
	key, keyErr := sourceReferenceKey(ref)
	check.replaced = keyErr == nil && key == check.addressKey
}

// One claim is valid only for its original owner, acquisition scope and
// incarnation. Disk UUIDs are persisted with the proof, not in a RAM handle map.
type observedResourceClaim struct {
	actor          *observedSearchActor
	row            *observedSearchRecord
	passive        *observedSearchScope
	inventory      *inventorySearchScope
	disk           *namesearch.DiskStore
	diskRow        uint64
	revision       uint64
	representation string
	reference      resourcev2.ResourceReference
	hit            ObservedResourceHit
	counterpart    observedClaimCounterpart
}

// A negative Get may contradict both backends, but must not retire a proof
// refreshed after the Get dispatched.
type observedClaimCounterpart struct {
	row      *observedSearchRecord
	disk     *namesearch.DiskStore
	scope    *inventorySearchScope
	handle   string
	revision uint64
}

func (claim *observedResourceClaim) key() observedSearchScopeKey {
	if claim.inventory != nil {
		return claim.inventory.key
	}
	return claim.passive.key
}

func (st *observedSearchStore) claim(ctx context.Context, principal invocation.Principal, handle string) observedResourceClaim {
	st.mu.Lock()
	st.pruneLocked(time.Now())
	actor := st.actors[principal.Owner()]
	var noClaim observedResourceClaim
	if actor == nil || actor.principal != principal {
		st.mu.Unlock()
		return noClaim
	}
	if row := actor.byHandle[handle]; row != nil {
		var claim observedResourceClaim
		claim.actor, claim.row, claim.passive, claim.revision = actor, row, row.scope, row.revision
		claim.reference, claim.representation, claim.hit = row.reference, row.representation, row.hit("")
		st.mu.Unlock()
		return claim
	}
	disk, enabled := st.inventory, actor.inventoryEnabled
	st.mu.Unlock()
	if disk == nil || !enabled {
		return noClaim
	}
	return st.claimInventory(ctx, actor, disk, handle)
}

func (st *observedSearchStore) claimInventory(ctx context.Context, actor *observedSearchActor, disk *namesearch.DiskStore, handle string) observedResourceClaim {
	var noClaim observedResourceClaim
	var partition, id uint64
	var proof namesearch.DiskRow
	var found bool
	if err := disk.View(ctx, func(read *namesearch.DiskRead) error {
		var err error
		partition, id, proof, found, err = read.Handle(handle)
		return err
	}); err != nil || !found {
		return noClaim
	}
	st.mu.Lock()
	scope := actor.inventoryByID[partition]
	current := scope != nil && disk == st.inventory && st.inventoryScopeCurrentLocked(actor, scope) &&
		proof.Revision <= scope.proofRevision && !scope.pendingReplacementLocked(proof.Identity, proof.Incarnation)
	_, pending := st.inventoryRejections[observedDiskProof{partition: partition, revision: proof.Revision, handle: proof.Document.ID}]
	st.mu.Unlock()
	if !current || pending {
		return noClaim
	}
	ref, valid := decodeInventoryReference(scope, proof)
	if !valid {
		return noClaim
	}
	var claim observedResourceClaim
	claim.actor, claim.inventory, claim.disk, claim.diskRow, claim.revision = actor, scope, disk, id, proof.Revision
	claim.reference, claim.representation, claim.hit = ref, scope.representation, inventoryObservedHit(scope, &proof, "")
	return claim
}

func (st *observedSearchStore) claimCurrentLocked(claim *observedResourceClaim, now time.Time) bool {
	actor, row := claim.actor, claim.row
	if st.actors[actor.principal.Owner()] != actor {
		return false
	}
	if scope := claim.inventory; scope != nil {
		if claim.disk != st.inventory || !st.inventoryScopeCurrentLocked(actor, scope) {
			return false
		}
		addr := observedSearchAddress{pluginID: scope.key.pluginID, connectionID: scope.key.connectionID, addressKey: claim.hit.AddressKey}
		return !inventoryContradictedLocked(actor, addr, *claim.reference.Incarnation)
	}
	return actor.byHandle[claim.hit.Handle] == row && row.handle == claim.hit.Handle && row.scope == claim.passive &&
		row.representation == claim.representation && (row.isLive() || now.Before(row.deadline))
}

func (c *controller) observedClaimAdmission(ctx context.Context, claim *observedResourceClaim) (catalogAdmission, bool) {
	var noAdmission catalogAdmission
	st := &c.searchObservations
	scope := claim.inventory
	var scopeRevision, proofRevision uint64
	var expires time.Time
	if scope != nil {
		// The revision covers destructive evidence changes in the gap between
		// the disk snapshot and acquiring generation/ownership locks below.
		st.mu.Lock()
		current := st.claimCurrentLocked(claim, time.Now())
		scopeRevision = scope.revision
		st.mu.Unlock()
		if !current {
			return noAdmission, false
		}
		err := claim.disk.View(ctx, func(read *namesearch.DiskRead) error {
			row, found, err := read.Row(scope.id, claim.diskRow)
			if found && row.Document.ID == claim.hit.Handle && row.Identity == claim.hit.AddressKey &&
				row.Incarnation == *claim.reference.Incarnation {
				expires = row.ExpiresAt
				proofRevision = row.Revision
			}
			return err
		})
		if err != nil || expires.IsZero() {
			return noAdmission, false
		}
	}
	key := claim.key()
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	if ctx.Err() != nil || !c.observedSearchScopeCurrentLocked(key) || !st.claimCurrentLocked(claim, now) {
		return noAdmission, false
	}
	if scope != nil {
		_, pending := st.inventoryRejections[observedDiskProof{partition: scope.id, revision: proofRevision, handle: claim.hit.Handle}]
		if pending || scope.revision != scopeRevision || proofRevision > scope.proofRevision || !now.Before(expires) ||
			scope.pendingReplacementLocked(claim.hit.AddressKey, *claim.reference.Incarnation) {
			return noAdmission, false
		}
	}
	return catalogAdmission{generation: c.plugins[key.pluginID], epoch: sourceEpochSnapshot{Connection: key.connectionID, Epoch: key.epoch}}, true
}

func (st *observedSearchStore) revokeClaimScope(claim *observedResourceClaim) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if scope := claim.inventory; scope != nil {
		if claim.disk == st.inventory && st.inventoryScopeCurrentLocked(claim.actor, scope) {
			st.revokeInventoryScopeLocked(claim.actor, scope.key)
		}
		return
	}
	st.dropScopeLocked(claim.actor, claim.passive)
}

func (st *observedSearchStore) captureClaimCounterpart(ctx context.Context, claim *observedResourceClaim) {
	if claim.reference.Incarnation == nil {
		return
	}
	actor, key := claim.actor, claim.key()
	st.mu.Lock()
	if claim.inventory != nil {
		addr := observedSearchAddress{pluginID: key.pluginID, connectionID: key.connectionID, addressKey: claim.hit.AddressKey}
		if row := actor.byAddress[addr]; row != nil && sameIncarnation(row.reference.Incarnation, claim.reference.Incarnation) {
			claim.counterpart.row, claim.counterpart.revision = row, row.revision
		}
		st.mu.Unlock()
		return
	}
	disk := st.inventory
	scope := st.inventoryScopeForAddressLocked(actor, key.routeKey(), claim.hit.AddressKey)
	current := scope != nil && st.inventoryScopeCurrentLocked(actor, scope)
	var acceptedRevision uint64
	if current {
		acceptedRevision = scope.proofRevision
	}
	st.mu.Unlock()
	if !current {
		return
	}
	// A miss can retire this copy only when its exact revision was observed.
	_ = disk.View(ctx, func(read *namesearch.DiskRead) error {
		row, found, err := read.Identity(scope.id, claim.hit.AddressKey)
		if found && row.Revision <= acceptedRevision && row.Incarnation == *claim.reference.Incarnation {
			claim.counterpart.disk, claim.counterpart.scope = disk, scope
			claim.counterpart.handle, claim.counterpart.revision = row.Document.ID, row.Revision
		}
		return err
	})
}

func (st *observedSearchStore) stageDiskRejectionLocked(actor *observedSearchActor, disk *namesearch.DiskStore, scope *inventorySearchScope, handle string, revision uint64) observedDiskRejection {
	var noRejection observedDiskRejection
	if disk != st.inventory || !st.inventoryScopeCurrentLocked(actor, scope) {
		return noRejection
	}
	proof := observedDiskProof{partition: scope.id, revision: revision, handle: handle}
	if _, exists := st.inventoryRejections[proof]; exists {
		return noRejection
	}
	if len(st.inventoryRejections) >= maxObservedDiskRejections {
		st.retireUnwritableInventoryScopeLocked(actor, scope)
		return noRejection
	}
	if st.inventoryRejections == nil {
		st.inventoryRejections = make(map[observedDiskProof]struct{})
	}
	st.inventoryRejections[proof] = struct{}{}
	st.inventoryReportVersion++
	scope.revision++
	return observedDiskRejection{proof: proof, disk: disk, actor: actor, scope: scope}
}

func (st *observedSearchStore) retireUnwritableInventoryScopeLocked(actor *observedSearchActor, scope *inventorySearchScope) {
	st.revokeInventoryScopeLocked(actor, scope.key)
	actor.inventoryLimitedUntil = time.Now().Add(observedSearchTTL)
}

func (st *observedSearchStore) deleteRejectedDiskProof(ctx context.Context, rejection observedDiskRejection) {
	ctx, cancel := context.WithTimeout(ctx, estateInventoryTimeout)
	defer cancel()
	deleted, err := rejection.disk.DeleteHandle(ctx, rejection.proof.handle, rejection.proof.revision)
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(st.inventoryRejections, rejection.proof)
	if rejection.disk != st.inventory || !st.inventoryScopeCurrentLocked(rejection.actor, rejection.scope) {
		return
	}
	switch {
	case deleted:
		st.noteInventoryRemovalLocked(rejection.actor, rejection.scope.id)
	case errors.Is(err, namesearch.ErrDiskQuota) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		// Keep unrelated partitions usable without exposing an exact proof
		// whose conditional deletion could not commit.
		st.retireUnwritableInventoryScopeLocked(rejection.actor, rejection.scope)
	case err != nil:
		st.failInventoryLocked()
	}
}

func (st *observedSearchStore) rejectClaim(ctx context.Context, claim *observedResourceClaim, missing bool) {
	if ctx.Err() != nil && !missing {
		return
	}
	st.mu.Lock()
	rejection := st.retireClaimLocked(claim, missing)
	st.mu.Unlock()
	if rejection.disk != nil {
		// Retirement outlives the reply, but its disk writer wait is bounded.
		go st.deleteRejectedDiskProof(context.WithoutCancel(ctx), rejection)
	}
}

func (st *observedSearchStore) retireClaimLocked(claim *observedResourceClaim, missing bool) observedDiskRejection {
	var noRejection observedDiskRejection
	if !st.claimCurrentLocked(claim, time.Now()) {
		return noRejection
	}
	if claim.row != nil {
		if claim.row.revision != claim.revision {
			return noRejection
		}
		st.removeLocked(claim.row)
	}
	if missing {
		counterpart := &claim.counterpart
		if row := counterpart.row; row != nil && row.revision == counterpart.revision && claim.actor.byAddress[row.address] == row {
			st.removeLocked(row)
		}
		// Fence older native cursor pages immediately. Conditional deletion
		// below preserves any proof already refreshed during the exact Get.
		st.recordRemovalLocked(claim.key().routeKey(), claim.actor.principal.Owner(), observedSearchRemoval{
			addressKey: claim.hit.AddressKey, incarnation: claim.reference.Incarnation,
		})
	}
	if scope := claim.inventory; scope != nil {
		return st.stageDiskRejectionLocked(claim.actor, claim.disk, scope, claim.hit.Handle, claim.revision)
	}
	if old := &claim.counterpart; missing && old.scope != nil {
		return st.stageDiskRejectionLocked(claim.actor, old.disk, old.scope, old.handle, old.revision)
	}
	return noRejection
}
