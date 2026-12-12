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

type observedDiskIdentity struct {
	partition            uint64
	address, incarnation string
}

// A generic failure retires a receipt revision. An exact contradiction
// retires an incarnation through the last inventory run started at dispatch.
type observedDiskProof struct {
	observedDiskIdentity
	handle               string
	revision, throughRun uint64
}

func diskReceiptProof(partition uint64, handle string, revision uint64) observedDiskProof {
	var proof observedDiskProof
	proof.partition, proof.handle, proof.revision = partition, handle, revision
	return proof
}

type observedDiskRejection struct {
	proof observedDiskProof
	disk  *namesearch.DiskStore
	actor *observedSearchActor
	scope *inventorySearchScope
}

type observedSearchGetClaimKey struct{}

type observedSearchGetCheck struct {
	current      func(context.Context) bool
	addressKey   string
	contradicted bool
}

// The SDK rejects changed incarnations before returning a HostRecord. This
// is direct replacement evidence, unlike a provider or catalog reset error.
func (check *observedSearchGetCheck) noteInvalidResult(err error, expected *string, ref resourcev2.ResourceReference) {
	if check == nil || resourcev2.ErrorCode(err) != scopeCodeResetRequired ||
		ref.Incarnation == nil || sameIncarnation(ref.Incarnation, expected) {
		return
	}
	key, keyErr := sourceReferenceKey(ref)
	check.contradicted = keyErr == nil && key == check.addressKey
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
	dispatch       observedClaimDispatch
}

type observedClaimDispatch struct {
	read            observedSearchRouteRead
	passive         *observedSearchRecord
	passiveRevision uint64
	disk            *namesearch.DiskStore
	inventory       *inventorySearchScope
	inventoryRun    uint64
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
	pending := st.diskProofRejectedLocked(partition, &proof)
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

func (c *controller) observedClaimAdmission(ctx context.Context, claim *observedResourceClaim, dispatch bool) (catalogAdmission, bool) {
	var noAdmission catalogAdmission
	st := &c.searchObservations
	scope := claim.inventory
	var scopeRevision uint64
	var proof namesearch.DiskRow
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
				proof = row
			}
			return err
		})
		if err != nil || proof.ExpiresAt.IsZero() {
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
	if scope != nil && (scope.revision != scopeRevision || proof.Revision > scope.proofRevision || !now.Before(proof.ExpiresAt) ||
		st.diskProofRejectedLocked(scope.id, &proof) || scope.pendingReplacementLocked(claim.hit.AddressKey, *claim.reference.Incarnation)) {
		return noAdmission, false
	}
	if dispatch {
		st.captureClaimDispatchLocked(claim)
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

func (st *observedSearchStore) captureClaimDispatchLocked(claim *observedResourceClaim) {
	actor, key, dispatch := claim.actor, claim.key(), &claim.dispatch
	dispatch.inventoryRun = st.inventorySerial
	addr := observedSearchAddress{pluginID: key.pluginID, connectionID: key.connectionID, addressKey: claim.hit.AddressKey}
	if row := actor.byAddress[addr]; row != nil && sameIncarnation(row.reference.Incarnation, claim.reference.Incarnation) {
		dispatch.passive, dispatch.passiveRevision = row, row.revision
	}
	if scope := st.inventoryScopeForAddressLocked(actor, key.routeKey(), claim.hit.AddressKey); scope != nil {
		dispatch.disk, dispatch.inventory = st.inventory, scope
	}
}

func (st *observedSearchStore) diskProofRejectedLocked(partition uint64, row *namesearch.DiskRow) bool {
	if st.inventoryDeletionPendingLocked(partition, row) {
		return true
	}
	if len(st.inventoryRejections) == 0 {
		return false
	}
	if _, pending := st.inventoryRejections[diskReceiptProof(partition, row.Document.ID, row.Revision)]; pending {
		return true
	}
	identity := observedDiskIdentity{partition: partition, address: row.Identity, incarnation: row.Incarnation}
	for proof := range st.inventoryRejections {
		if proof.throughRun >= row.Run && proof.observedDiskIdentity == identity {
			return true
		}
	}
	return false
}

func (st *observedSearchStore) stageDiskRejectionLocked(actor *observedSearchActor, disk *namesearch.DiskStore, scope *inventorySearchScope, proof observedDiskProof) observedDiskRejection {
	var noRejection observedDiskRejection
	if disk != st.inventory || !st.inventoryScopeCurrentLocked(actor, scope) {
		return noRejection
	}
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
	proof := rejection.proof
	var deleted bool
	var err error
	if proof.throughRun != 0 {
		deleted, err = rejection.disk.DeleteIdentityThroughRun(ctx, proof.partition, proof.address, proof.incarnation, proof.throughRun)
	} else {
		deleted, err = rejection.disk.DeleteHandle(ctx, proof.handle, proof.revision)
	}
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

func (c *controller) rejectObservedClaim(ctx context.Context, claim *observedResourceClaim, contradicted bool) {
	if ctx.Err() != nil && !contradicted {
		return
	}
	key := claim.key()
	st := &c.searchObservations
	c.pluginsMu.RLock()
	var rejection observedDiskRejection
	if c.observedSearchScopeCurrentLocked(key) {
		st.mu.Lock()
		if contradicted {
			rejection = st.retireContradictedClaimLocked(claim, key)
		} else {
			rejection = st.retireClaimReceiptLocked(claim)
		}
		st.mu.Unlock()
	}
	c.pluginsMu.RUnlock()
	if rejection.disk != nil {
		// Retirement outlives the reply, but its disk writer wait is bounded.
		go st.deleteRejectedDiskProof(context.WithoutCancel(ctx), rejection)
	}
}

func (st *observedSearchStore) retireClaimReceiptLocked(claim *observedResourceClaim) observedDiskRejection {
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
	if scope := claim.inventory; scope != nil {
		proof := diskReceiptProof(scope.id, claim.hit.Handle, claim.revision)
		return st.stageDiskRejectionLocked(claim.actor, claim.disk, scope, proof)
	}
	return noRejection
}

func (st *observedSearchStore) retireContradictedClaimLocked(claim *observedResourceClaim, key observedSearchScopeKey) observedDiskRejection {
	var noRejection observedDiskRejection
	dispatch, actor := &claim.dispatch, claim.actor
	owner := actor.principal.Owner()
	if dispatch.read.retiredLocked() || st.actors[owner] != actor {
		return noRejection
	}
	if row := dispatch.passive; row != nil && row.revision == dispatch.passiveRevision && actor.byAddress[row.address] == row {
		st.removeLocked(row)
	}
	if scope := claim.inventory; scope != nil && (claim.disk != st.inventory || !st.inventoryScopeCurrentLocked(actor, scope)) {
		return noRejection
	}
	// A cursor page can refresh its receipt without reacquiring the identity.
	// Fence older runs even when independent foreground evidence was renewed.
	remove := observedSearchRemoval{addressKey: claim.hit.AddressKey, incarnation: claim.reference.Incarnation}
	st.recordRemovalThroughRunLocked(key.routeKey(), owner, remove, dispatch.inventoryRun)
	scope := dispatch.inventory
	if scope == nil {
		return noRejection
	}
	var proof observedDiskProof
	proof.partition, proof.address, proof.incarnation = scope.id, remove.addressKey, *remove.incarnation
	proof.throughRun = dispatch.inventoryRun
	return st.stageDiskRejectionLocked(actor, dispatch.disk, scope, proof)
}
