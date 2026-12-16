package resource

import (
	"container/list"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	observedSearchTTL          = 5 * time.Minute
	maxObservedSearchActors    = 64
	maxObservedSearchActorRows = 8192
	maxObservedSearchRows      = 32768
	maxObservedSearchScopes    = 256
	maxObservedSearchNameBytes = 512
	maxObservedSearchKeyBytes  = 4096
	maxObservedSearchActorCost = 12 << 20
	maxObservedSearchCost      = 48 << 20
	observedSearchWatchCost    = 128
	observedSearchFiniteCost   = 128
	observedSearchWatchGrowth  = 2
	observedSearchRowCost      = 1024
	observedSearchNameByteCost = 32
	// The canonical address key and the retained reference both carry the identity.
	observedSearchAddressCopies = 2
)

// The index is window-local. The controller's generation and source locks may
// enter the store; the store never calls back into the controller or policy.
type observedSearchStore struct {
	mu              sync.Mutex
	actors          map[string]*observedSearchActor
	routeClocks     map[observedSearchRouteKey]*observedSearchRouteClock
	scopeClocks     map[observedSearchScopeClockKey]*observedSearchScopeClock
	removalVersions int
	liveOmissions   int
	cost            int
	rows            int

	inventory                                          *namesearch.DiskStore
	inventoryFailure                                   bool
	inventoryScopeCount, inventoryRetiring             int
	inventoryAllocating                                int
	inventorySerial                                    uint64
	inventoryMutationFloor                             uint64
	inventoryMutationRuns                              map[[sha256.Size]byte]uint64
	inventoryProofRevision                             uint64
	inventoryReportVersion                             uint64
	inventoryPages, inventoryRecords, inventoryOmitted uint64
	inventoryRejections                                map[observedDiskProof]struct{}
	inventoryRetired                                   []uint64
	inventoryMaintenance                               chan struct{}
	inventoryWriteGate                                 chan struct{}
	inventoryMutations                                 map[*inventoryMutationBatch]struct{}
	inventoryDeleting                                  int
	inventoryMutationQueue                             []*inventoryMutationBatch
	inventoryMutationWorker                            bool

	// Only a host with windows schedules expiry notifications. Callbacks are drained outside mu.
	notices  *estateInventoryNotices
	expiring sync.WaitGroup
}

type observedSearchActor struct {
	principal    invocation.Principal
	index        *namesearch.Index
	byHandle     map[string]*observedSearchRecord
	byAddress    map[observedSearchAddress]*observedSearchRecord
	scopes       map[observedSearchScopeKey]*observedSearchScope
	routes       map[observedSearchRouteKey]*observedSearchRoute
	donors       observedSearchDonors
	cost         int
	scopeCount   int // Indexable scopes, excluding live omission markers.
	omittedUntil time.Time

	expiry          list.List // Passive proofs, earliest first.
	inventoryExpiry time.Time // Earliest disk proof across the window's partitions.
	expiryTimer     *time.Timer
	expiryAt        time.Time

	inventoryEpoch        uint64
	inventoryEnabled      bool
	inventoryBatchLimited bool
	inventoryLimitedUntil time.Time
	inventoryScopes       map[observedSearchScopeKey]*inventorySearchScope
	inventoryByID         map[uint64]*inventorySearchScope
	inventoryTargets      map[inventoryTargetKey]*inventorySearchScope
	inventoryAllocations  map[observedSearchScopeKey]struct{}
	inventoryWideTargets  int
}

type observedSearchAddress struct {
	pluginID, connectionID, addressKey string
}

type observedSearchScopeKey struct {
	pluginID, connectionID, resourceKey, authority, provider string
	operation, queryScope, generationID, kindName            string
	catalog                                                  observedSearchCatalog
	epoch                                                    uint64
	inventoryEpoch                                           uint64
}

func (k observedSearchScopeKey) routeKey() observedSearchRouteKey {
	return observedSearchRouteKey{k.pluginID, k.connectionID}
}

func (k observedSearchScopeKey) target() invocation.Target {
	var target invocation.Target
	target.Provider, target.Connection, target.ResourceType = k.pluginID, k.connectionID, k.resourceKey
	target.Scope = map[string]string{"query-scope": k.queryScope, invocationAuthority: k.authority}
	return target
}

type observedSearchScope struct {
	key            observedSearchScopeKey
	navigationKind string
	rows           int
	limitedUntil   time.Time
	liveOmissions  map[string]observedSearchOmittedMembers
	omissionOnly   bool
}

type observedSearchEvidence struct {
	scope          *observedSearchScope
	name           string
	representation string
	source         string // Source generation, not a provider cursor or revision.
}

// A finite page can outlive a retiring watch alias. It retains its own
// acquisition grant and expiry, but only the primary name is indexed.
type observedSearchFiniteProof struct {
	scope          *observedSearchScope
	representation string
	deadline       time.Time
	expiry         *list.Element
}

type observedSearchRecord struct {
	observedSearchEvidence
	address    observedSearchAddress
	actor      *observedSearchActor
	cost       int
	handle     string
	stableKey  string
	scopeValue string
	reference  resourcev2.ResourceReference
	revision   uint64
	// Other live watches attesting the same incarnation, possibly with a
	// different display name from another representation.
	watches  []observedSearchEvidence
	finite   *observedSearchFiniteProof
	deadline time.Time
	expiry   *list.Element

	route        *observedSearchRoute
	older, newer *observedSearchRecord
}

func (r *observedSearchRecord) isLive() bool {
	return r.expiry == nil
}

// attach is called under sources.mu, which also fences actor retirement.
// No source session, row body, or provider-owned handle is retained here.
func (st *observedSearchStore) attach(principal invocation.Principal) *observedSearchActor {
	if principal.Kind() != invocation.KindWindow {
		return nil
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if actor := st.actors[principal.Owner()]; actor != nil {
		if actor.principal == principal {
			return actor
		}
		return nil
	}
	if len(st.actors) >= maxObservedSearchActors {
		return nil
	}
	actor := new(observedSearchActor)
	actor.principal = principal
	actor.index = namesearch.New()
	actor.byHandle = make(map[string]*observedSearchRecord)
	actor.byAddress = make(map[observedSearchAddress]*observedSearchRecord)
	actor.scopes = make(map[observedSearchScopeKey]*observedSearchScope)
	if st.actors == nil {
		st.actors = make(map[string]*observedSearchActor)
	}
	st.actors[principal.Owner()] = actor
	return actor
}

// Both passive observations and inventory receipts feed the same window-local search.
func (st *observedSearchStore) inventoryChangedLocked(actor *observedSearchActor) {
	if st.notices != nil && st.actors[actor.principal.Owner()] == actor {
		st.notices.changed(actor.principal.Owner())
	}
}

func (st *observedSearchStore) dropActor(owner string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if actor := st.actors[owner]; actor != nil {
		delete(st.actors, owner)
		if st.notices != nil {
			st.notices.retire(owner)
		}
		st.stopExpiryLocked(actor)
		st.dropInventoryScopesLocked(actor, nil)
		st.rows -= len(actor.byAddress)
		st.cost -= actor.cost
		actor.expiry.Init()
		for _, scope := range actor.scopes {
			st.clearScopeOmissionsLocked(scope)
		}
		// In-flight calls and sessions may still hold the actor itself.
		actor.index, actor.byHandle, actor.byAddress, actor.scopes, actor.routes, actor.donors = nil, nil, nil, nil, nil, nil
	}
}

func (st *observedSearchStore) dropRoute(pluginID, connectionID string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.dropRouteLocked(pluginID, connectionID)
}

func (st *observedSearchStore) dropRouteLocked(pluginID, connectionID string) {
	st.retireRouteReadsLocked(pluginID, connectionID)
	for _, actor := range st.actors {
		st.dropInventoryScopesLocked(actor, func(scope *inventorySearchScope) bool {
			key := scope.key
			return key.pluginID == pluginID && (connectionID == "" || key.connectionID == connectionID)
		})
		for key, route := range actor.routes {
			if key.pluginID == pluginID && (connectionID == "" || key.connectionID == connectionID) {
				for route.oldest != nil {
					st.removeLocked(route.oldest)
				}
			}
		}
		for key, scope := range actor.scopes {
			if key.pluginID == pluginID && (connectionID == "" || key.connectionID == connectionID) {
				st.clearScopeOmissionsLocked(scope)
				actor.deleteScopeLocked(scope)
			}
		}
	}
}

func (st *observedSearchStore) denyQuery(owner string, target invocation.Target, catalog observedSearchCatalog, read *observedSearchRouteRead) {
	st.mu.Lock()
	defer st.mu.Unlock()
	route := observedSearchRouteKey{target.Provider, target.Connection}
	if !st.retireDeniedScopeLocked(read, route, owner, target.ResourceType, target.Scope[invocationAuthority], target.Scope["query-scope"]) {
		return
	}
	actor := st.actors[owner]
	if actor == nil {
		return
	}
	matches := func(key observedSearchScopeKey) bool {
		return key.catalog == catalog && key.pluginID == target.Provider && key.connectionID == target.Connection && key.resourceKey == target.ResourceType &&
			key.queryScope == target.Scope["query-scope"] && key.authority == target.Scope[invocationAuthority]
	}
	for key, scope := range actor.scopes {
		if matches(key) {
			st.dropScopeLocked(actor, scope)
		}
	}
	st.dropInventoryScopesLocked(actor, func(scope *inventorySearchScope) bool { return matches(scope.key) })
}

// A graceful close keeps the last live observation for its TTL; a reset does
// not. Other synchronized watches retain their own proof in either case.
func (st *observedSearchStore) releaseWatch(actor *observedSearchActor, source string, retain bool) {
	if source == "" {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	var lastSeenAt time.Time
	if retain {
		lastSeenAt = time.Now()
	}
	for _, scope := range actor.scopes {
		st.clearSourceOmissionsLocked(scope, source)
		actor.removeUnusedScopeLocked(scope)
	}
	for _, row := range actor.byAddress {
		st.releaseWatchLocked(row, source, lastSeenAt)
	}
}

func (st *observedSearchStore) releaseWatchLocked(row *observedSearchRecord, source string, lastSeenAt time.Time) {
	if row.source == source {
		if st.promoteWatchLocked(row) {
			return
		}
		if lastSeenAt.IsZero() {
			st.retireNameLocked(row, time.Now())
			return
		}
		row.source = ""
		if row.isLive() {
			st.expireAtLocked(row, lastSeenAt)
		}
		return
	}
	for i, watch := range row.watches {
		if watch.source == source {
			st.discardWatchLocked(row, i)
			return
		}
	}
}

func (st *observedSearchStore) addWatchLocked(row *observedSearchRecord, proof observedSearchEvidence) {
	for i, watch := range row.watches {
		if watch.source == proof.source {
			delta := observedSearchNameCost(proof.name) - observedSearchNameCost(watch.name)
			if !st.fitsLocked(row.actor, delta) {
				st.omitLiveMemberLocked(proof, row.address.addressKey, row.reference.Incarnation)
				st.discardWatchLocked(row, i)
				return
			}
			st.chargeLocked(row, delta)
			row.actor.replaceSearchEvidence(&row.watches[i], proof)
			st.accountLiveMemberLocked(proof.scope, proof.source, row.address.addressKey, nil)
			row.touchRouteLocked()
			return
		}
	}
	capacity := cap(row.watches)
	if len(row.watches) == capacity {
		capacity = max(1, observedSearchWatchGrowth*capacity)
	}
	charge := observedSearchNameCost(proof.name) + observedSearchWatchCost*(capacity-cap(row.watches))
	if !st.fitsLocked(row.actor, charge) {
		st.omitLiveMemberLocked(proof, row.address.addressKey, row.reference.Incarnation)
		return
	}
	if capacity != cap(row.watches) {
		watches := make([]observedSearchEvidence, len(row.watches), capacity)
		copy(watches, row.watches)
		row.watches = watches
	}
	st.chargeLocked(row, charge)
	row.watches = append(row.watches, proof)
	proof.scope.rows++
	st.accountLiveMemberLocked(proof.scope, proof.source, row.address.addressKey, nil)
	row.touchRouteLocked()
}

// Taking a watch moves the proof, but not its scope reference count.
func (st *observedSearchStore) takeWatchLocked(row *observedSearchRecord, index int) observedSearchEvidence {
	watch := row.watches[index]
	row.watches = slices.Delete(row.watches, index, index+1)
	if len(row.watches) == 0 {
		st.chargeLocked(row, -observedSearchWatchCost*cap(row.watches))
		row.watches = nil
	}
	return watch
}

func (st *observedSearchStore) discardWatchLocked(row *observedSearchRecord, index int) {
	proof := st.takeWatchLocked(row, index)
	st.chargeLocked(row, -observedSearchNameCost(proof.name))
	row.actor.releaseScopeLocked(proof.scope)
}

func (st *observedSearchStore) promoteWatchLocked(row *observedSearchRecord) bool {
	for len(row.watches) != 0 {
		proof := st.takeWatchLocked(row, len(row.watches)-1)
		if proof.name == row.name || st.indexNameLocked(row, proof) {
			st.chargeLocked(row, -observedSearchNameCost(row.name))
			row.actor.releaseScopeLocked(row.scope)
			row.observedSearchEvidence = proof
			return true
		}
		st.chargeLocked(row, -observedSearchNameCost(proof.name))
		row.actor.releaseScopeLocked(proof.scope)
	}
	return false
}

func (st *observedSearchStore) detachNoticesLocked() {
	st.notices = nil
	for _, actor := range st.actors {
		st.stopExpiryLocked(actor)
	}
}

func (st *observedSearchStore) stopNotices() {
	st.mu.Lock()
	st.detachNoticesLocked()
	st.mu.Unlock()
	st.expiring.Wait()
}

func (st *observedSearchStore) stopExpiryLocked(actor *observedSearchActor) {
	if actor.expiryTimer != nil && actor.expiryTimer.Stop() {
		actor.expiryTimer = nil
		st.expiring.Done()
	}
}

// One one-shot per window covers both stores. A fired timer owns the next scheduling decision
// until its callback finishes, even while it releases the lock to consult disk.
func (st *observedSearchStore) scheduleExpiryLocked(actor *observedSearchActor) {
	if st.notices == nil || st.actors[actor.principal.Owner()] != actor {
		return
	}
	next := actor.inventoryExpiry
	if first := actor.expiry.Front(); first != nil {
		row, _ := first.Value.(*observedSearchRecord)
		deadline := row.deadline
		if first != row.expiry {
			deadline = row.finite.deadline
		}
		next = earlierEstateInventory(next, deadline)
	}
	if next.IsZero() {
		st.stopExpiryLocked(actor)
		return
	}
	if timer := actor.expiryTimer; timer != nil {
		if !next.Equal(actor.expiryAt) && timer.Stop() {
			actor.expiryAt = next
			timer.Reset(time.Until(next))
		}
		return
	}
	st.expiring.Add(1)
	actor.expiryAt = next
	actor.expiryTimer = time.AfterFunc(time.Until(next), func() { st.expireActor(actor) })
}

func (st *observedSearchStore) expireActor(actor *observedSearchActor) {
	defer st.expiring.Done()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.notices != nil && st.actors[actor.principal.Owner()] == actor {
		now := time.Now()
		st.pruneActorLocked(actor, now)
		if !actor.inventoryExpiry.IsZero() && !now.Before(actor.inventoryExpiry) {
			st.expireInventoryLocked(actor, now)
		}
	}
	actor.expiryTimer = nil
	st.scheduleExpiryLocked(actor)
}

func (st *observedSearchStore) removeExpiryLocked(actor *observedSearchActor, expiry *list.Element) {
	first := expiry == actor.expiry.Front()
	actor.expiry.Remove(expiry)
	if first {
		st.scheduleExpiryLocked(actor)
	}
}

func (st *observedSearchStore) expireAtLocked(row *observedSearchRecord, now time.Time) {
	row.deadline = now.Add(observedSearchTTL)
	expiry := &row.actor.expiry
	first := row.expiry == expiry.Front()
	if row.expiry == nil {
		row.expiry = expiry.PushBack(row)
	} else {
		expiry.MoveToBack(row.expiry)
	}
	if first {
		st.scheduleExpiryLocked(row.actor)
	}
}

func (st *observedSearchStore) clearExpiryLocked(row *observedSearchRecord) {
	if row.expiry != nil {
		st.removeExpiryLocked(row.actor, row.expiry)
		row.expiry = nil
		row.deadline = time.Time{}
	}
}

func (st *observedSearchStore) rememberFiniteLocked(row *observedSearchRecord, proof observedSearchEvidence, now time.Time) {
	finite := row.finite
	first := finite != nil && finite.expiry == row.actor.expiry.Front()
	if finite == nil {
		cost := observedSearchFiniteCost + observedSearchNameCost(row.reference.Address.ID)
		if !st.fitsLocked(row.actor, cost) {
			proof.scope.limitedUntil = now.Add(observedSearchTTL)
			return
		}
		st.chargeLocked(row, cost)
		finite = new(observedSearchFiniteProof)
		finite.scope, finite.expiry = proof.scope, row.actor.expiry.PushBack(row)
		row.finite = finite
		proof.scope.rows++
	} else {
		if finite.scope != proof.scope {
			row.actor.releaseScopeLocked(finite.scope)
			finite.scope = proof.scope
			proof.scope.rows++
		}
		row.actor.expiry.MoveToBack(finite.expiry)
	}
	finite.representation = proof.representation
	finite.deadline = now.Add(observedSearchTTL)
	if first {
		st.scheduleExpiryLocked(row.actor)
	}
	row.touchRouteLocked()
}

func (st *observedSearchStore) discardFiniteLocked(row *observedSearchRecord) {
	st.chargeLocked(row, -observedSearchFiniteCost-observedSearchNameCost(row.reference.Address.ID))
	st.removeExpiryLocked(row.actor, row.finite.expiry)
	row.actor.releaseScopeLocked(row.finite.scope)
	row.finite = nil
}

func (st *observedSearchStore) promoteFiniteLocked(row *observedSearchRecord, now time.Time) bool {
	finite := row.finite
	if finite == nil || !now.Before(finite.deadline) {
		return false
	}
	proof := observedSearchEvidence{scope: finite.scope, name: row.reference.Address.ID, representation: finite.representation, source: ""}
	if !st.indexNameLocked(row, proof) {
		proof.scope.limitedUntil = finite.deadline
		return false
	}
	st.chargeLocked(row, -observedSearchFiniteCost-observedSearchNameCost(row.name))
	row.actor.releaseScopeLocked(row.scope)
	st.clearExpiryLocked(row)
	row.observedSearchEvidence = proof
	row.expiry, row.deadline, row.finite = finite.expiry, finite.deadline, nil
	return true
}

func (st *observedSearchStore) retireNameLocked(row *observedSearchRecord, now time.Time) {
	if !st.promoteFiniteLocked(row, now) {
		st.removeLocked(row)
	}
}

func (st *observedSearchStore) dropScopeLocked(actor *observedSearchActor, scope *observedSearchScope) {
	if scope == nil || actor.scopes[scope.key] != scope {
		return
	}
	st.clearScopeOmissionsLocked(scope)
	if scope.rows == 0 {
		actor.deleteScopeLocked(scope)
		return
	}
	route := actor.routes[scope.key.routeKey()]
	for row := route.oldest; row != nil; {
		next := row.newer
		if row.finite != nil && row.finite.scope == scope {
			st.discardFiniteLocked(row)
		}
		for i := len(row.watches) - 1; i >= 0; i-- {
			if row.watches[i].scope == scope {
				st.discardWatchLocked(row, i)
			}
		}
		if row.scope == scope && !st.promoteWatchLocked(row) {
			st.retireNameLocked(row, time.Now())
		}
		row = next
	}
	actor.deleteScopeLocked(scope)
}

func (st *observedSearchStore) pruneLocked(now time.Time) {
	for _, actor := range st.actors {
		st.pruneActorLocked(actor, now)
	}
}

func (st *observedSearchStore) pruneActorLocked(actor *observedSearchActor, now time.Time) {
	for first := actor.expiry.Front(); first != nil; first = actor.expiry.Front() {
		row, _ := first.Value.(*observedSearchRecord)
		if first != row.expiry {
			if now.Before(row.finite.deadline) {
				break
			}
			st.discardFiniteLocked(row)
			continue
		}
		if now.Before(row.deadline) {
			break
		}
		st.retireNameLocked(row, now)
	}
}

func (st *observedSearchStore) removeLocked(row *observedSearchRecord) {
	actor := row.actor
	actor.index.Remove(row.handle)
	delete(actor.byHandle, row.handle)
	delete(actor.byAddress, row.address)
	st.inventoryChangedLocked(actor)
	st.clearExpiryLocked(row)
	st.rows--
	st.cost -= row.cost
	actor.cost -= row.cost
	actor.unlinkRouteRowLocked(row)
	actor.releaseScopeLocked(row.scope)
	if row.finite != nil {
		st.removeExpiryLocked(row.actor, row.finite.expiry)
		actor.releaseScopeLocked(row.finite.scope)
	}
	for _, proof := range row.watches {
		actor.releaseScopeLocked(proof.scope)
	}
}

func observedSearchNameCost(name string) int {
	return observedSearchNameByteCost * len(name)
}

func (st *observedSearchStore) fitsLocked(actor *observedSearchActor, delta int) bool {
	return actor.cost+delta <= maxObservedSearchActorCost && st.cost+delta <= maxObservedSearchCost
}

func (st *observedSearchStore) chargeLocked(row *observedSearchRecord, delta int) {
	if delta == 0 {
		return
	}
	row.cost += delta
	row.actor.cost += delta
	st.cost += delta
	row.route.cost += delta
	row.actor.rankRouteLocked(row.route)
}

func (a *observedSearchActor) releaseScopeLocked(scope *observedSearchScope) {
	scope.rows--
	a.removeUnusedScopeLocked(scope)
}

func (a *observedSearchActor) removeUnusedScopeLocked(scope *observedSearchScope) {
	if scope.rows == 0 && scope.limitedUntil.IsZero() && len(scope.liveOmissions) == 0 {
		a.deleteScopeLocked(scope)
	}
}

func (a *observedSearchActor) deleteScopeLocked(scope *observedSearchScope) {
	if a.scopes[scope.key] != scope {
		return
	}
	delete(a.scopes, scope.key)
	if !scope.omissionOnly {
		a.scopeCount--
	}
}

func (a *observedSearchActor) replaceSearchEvidence(current *observedSearchEvidence, next observedSearchEvidence) {
	if next.scope != current.scope {
		a.releaseScopeLocked(current.scope)
		next.scope.rows++
	}
	*current = next
}

func (a *observedSearchActor) scopeLocked(now time.Time, key observedSearchScopeKey) *observedSearchScope {
	scope := a.scopes[key]
	if scope != nil && !scope.omissionOnly {
		return scope
	}
	if a.scopeCount >= maxObservedSearchScopes {
		a.pruneScopesLocked(now)
		if a.scopeCount >= maxObservedSearchScopes {
			return nil
		}
	}
	if scope == nil {
		scope = new(observedSearchScope)
		scope.key = key
	}
	scope.navigationKind = observedSearchNavigationKind(key)
	scope.omissionOnly = false
	a.scopes[key] = scope
	a.scopeCount++
	return scope
}

func (a *observedSearchActor) pruneScopesLocked(now time.Time) {
	for _, scope := range a.scopes {
		if scope.rows == 0 && !scope.limited(now) {
			a.deleteScopeLocked(scope)
		}
	}
}

func observedSearchNavigationKind(key observedSearchScopeKey) string {
	// Use the shell's native type visual key, never a label or plugin ID.
	const typeVisualPrefix = "type:"
	if len(typeVisualPrefix)+len(key.provider)+1+len(key.resourceKey) > maxObservedTypeVisualKey {
		return ""
	}
	return typeVisualPrefix + key.provider + "/" + key.resourceKey
}

// A display name is explicit provider presentation metadata, never a body
// field or a label. Finite records lack it, so their opaque ID is the name.
func observedSearchName(ref resourcev2.ResourceReference, displayName *string, sensitive bool) string {
	if !sensitive && displayName != nil && strings.TrimSpace(*displayName) != "" && len(*displayName) <= maxObservedSearchNameBytes && utf8.ValidString(*displayName) {
		return *displayName
	}
	return ref.Address.ID
}

const observedSearchScopeDimension = "namespace"

// The display facet is the previously approved dimension, not arbitrary scope data.
func observedSearchScopeValue(ref resourcev2.ResourceReference) string {
	for _, entry := range ref.Address.Scope {
		if entry.Dimension == observedSearchScopeDimension {
			return entry.Value
		}
	}
	return ""
}

func (st *observedSearchStore) upsertLocked(actor *observedSearchActor, proof observedSearchEvidence, now time.Time, live bool, addressKey string, ref resourcev2.ResourceReference) {
	scope := proof.scope
	if scope.omissionOnly {
		st.omitLiveMemberLocked(proof, addressKey, ref.Incarnation)
		return
	}
	key := scope.key
	address := observedSearchAddress{pluginID: key.pluginID, connectionID: key.connectionID, addressKey: addressKey}
	old := actor.byAddress[address]
	same := old != nil && sameIncarnation(old.reference.Incarnation, ref.Incarnation)
	// Finite pages carry no comparable source revision. They cannot replace
	// a synchronized watch's identity or presentation, even when oversized.
	if !live && old != nil && old.isLive() {
		if same {
			old.revision++
		}
		return
	}
	if len(addressKey) > maxObservedSearchKeyBytes || len(ref.Address.ID) > maxObservedSearchNameBytes ||
		len(proof.name) > maxObservedSearchNameBytes || (ref.Incarnation != nil && len(*ref.Incarnation) > maxObservedSearchKeyBytes) {
		st.omitMemberLocked(proof, now, live, addressKey, ref.Incarnation)
		if old != nil && !same {
			st.removeLocked(old)
		}
		return
	}
	if same && st.refreshLocked(old, proof, now, live) {
		old.revision++
		return
	}
	st.insertLocked(actor, proof, now, live, address, ref, old)
}

// Refresh an existing incarnation when its proof or expiry can change
// without replacing the name receipt.
func (st *observedSearchStore) refreshLocked(row *observedSearchRecord, proof observedSearchEvidence, now time.Time, live bool) bool {
	if row.isLive() {
		st.refreshLiveLocked(row, proof)
		return true
	}
	// A finite page cannot renew a display alias observed under a watch grant.
	if !live && proof.source == "" && row.name != row.reference.Address.ID {
		st.rememberFiniteLocked(row, proof, now)
		return true
	}
	if proof.name != row.name {
		return false
	}
	proof.name = row.name
	row.actor.replaceSearchEvidence(&row.observedSearchEvidence, proof)
	if live {
		st.accountLiveMemberLocked(proof.scope, proof.source, row.address.addressKey, nil)
		st.clearExpiryLocked(row)
	} else {
		st.expireAtLocked(row, now)
	}
	row.touchRouteLocked()
	return true
}

func (st *observedSearchStore) refreshLiveLocked(row *observedSearchRecord, proof observedSearchEvidence) {
	if row.source != proof.source {
		st.addWatchLocked(row, proof)
		return
	}
	if proof.name == row.name {
		proof.name = row.name
	} else {
		delta := observedSearchNameCost(proof.name) - observedSearchNameCost(row.name)
		if !st.fitsLocked(row.actor, delta) || !st.indexNameLocked(row, proof) {
			st.omitLiveMemberLocked(proof, row.address.addressKey, row.reference.Incarnation)
			st.releaseWatchLocked(row, proof.source, time.Time{})
			return
		}
		st.chargeLocked(row, delta)
	}
	row.actor.replaceSearchEvidence(&row.observedSearchEvidence, proof)
	st.accountLiveMemberLocked(proof.scope, proof.source, row.address.addressKey, nil)
	row.touchRouteLocked()
}

func (st *observedSearchStore) insertLocked(actor *observedSearchActor, proof observedSearchEvidence, now time.Time, live bool, address observedSearchAddress, ref resourcev2.ResourceReference, old *observedSearchRecord) {
	cost := observedSearchIdentityCost(address, ref) + observedSearchNameCost(proof.name)
	delta := cost
	if old != nil {
		delta -= old.cost
	}
	var donor *observedSearchRoute
	var victims int
	if old == nil && (len(actor.byHandle) >= maxObservedSearchActorRows || st.rows >= maxObservedSearchRows) ||
		!st.fitsLocked(actor, delta) {
		if old == nil {
			donor, victims = st.planRouteReclaimLocked(actor, address.routeKey(), cost)
		}
		if victims == 0 {
			st.omitMemberLocked(proof, now, live, address.addressKey, ref.Incarnation)
			if old != nil {
				st.removeLocked(old)
			}
			return
		}
	}
	row := st.indexSearchRecordLocked(actor, proof, address, ref, old)
	if row == nil {
		st.omitMemberLocked(proof, now, live, address.addressKey, ref.Incarnation)
		return
	}
	if donor != nil {
		// Do not retire donor observations if the new name was unindexable.
		st.reclaimRouteRowsLocked(donor, victims, now)
	}
	st.linkSearchRecordLocked(row, cost)
	if live {
		st.accountLiveMemberLocked(proof.scope, proof.source, address.addressKey, nil)
	} else {
		st.expireAtLocked(row, now)
	}
	proof.scope.rows++
}

// Index a budgeted row before committing its retention and quota accounting.
func (st *observedSearchStore) indexSearchRecordLocked(actor *observedSearchActor, proof observedSearchEvidence, address observedSearchAddress, ref resourcev2.ResourceReference, old *observedSearchRecord) *observedSearchRecord {
	if old != nil {
		// Hold the scope across a same-scope replacement.
		proof.scope.rows++
		st.removeLocked(old)
		proof.scope.rows--
	}
	ref = cloneSourceReference(ref)
	if proof.name == ref.Address.ID {
		proof.name = ref.Address.ID
	} else {
		proof.name = strings.Clone(proof.name)
	}
	row := new(observedSearchRecord)
	row.observedSearchEvidence, row.address, row.actor, row.reference = proof, address, actor, ref
	row.stableKey, row.scopeValue = observedSearchOrderKey(address, ref.Incarnation), observedSearchScopeValue(ref)
	if !st.indexNameLocked(row, proof) {
		return nil
	}
	return row
}

func (st *observedSearchStore) linkSearchRecordLocked(row *observedSearchRecord, cost int) {
	row.actor.linkRouteRowLocked(row)
	st.chargeLocked(row, cost)
	st.rows++
	row.actor.byAddress[row.address] = row
}

func observedSearchIdentityCost(address observedSearchAddress, ref resourcev2.ResourceReference) int {
	// Charge the retained identity and a weight for the index, not a copy
	// of the resource document or a measurement of process memory.
	cost := observedSearchRowCost + observedSearchAddressCopies*len(address.addressKey)
	if ref.Incarnation != nil {
		cost += len(*ref.Incarnation)
	}
	return cost
}

// A new display name gets a new opaque handle, but the same canonical rank key.
func (st *observedSearchStore) indexNameLocked(row *observedSearchRecord, proof observedSearchEvidence) bool {
	handle := uuid.NewString()
	key, actor := proof.scope.key, row.actor
	var document namesearch.Document
	document.ID, document.StableKey, document.Name = handle, row.stableKey, proof.name
	document.Plugin, document.Connection, document.Kind, document.Namespace = key.pluginID, key.connectionID, key.resourceKey, row.scopeValue
	document.NavigationKind = proof.scope.navigationKind
	document.Aliases.Kind = key.kindName
	if !actor.index.Upsert(document) {
		return false
	}
	if row.handle != "" {
		actor.index.Remove(row.handle)
		delete(actor.byHandle, row.handle)
	}
	row.handle = handle
	actor.byHandle[handle] = row
	st.inventoryChangedLocked(actor)
	return true
}

func observedSearchOrderKey(address observedSearchAddress, incarnation *string) string {
	digest := sha256.New()
	var length [binary.MaxVarintLen64]byte
	for _, value := range [...]string{address.pluginID, address.connectionID, address.addressKey} {
		n := binary.PutUvarint(length[:], uint64(len(value)))
		_, _ = digest.Write(length[:n])
		_, _ = io.WriteString(digest, value)
	}
	if incarnation != nil {
		_, _ = io.WriteString(digest, *incarnation)
	}
	var sum [sha256.Size]byte
	return hex.EncodeToString(digest.Sum(sum[:0]))
}
