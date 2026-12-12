package resource

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	maxObservedInventoryScopes      = estateInventoryMaxScopes
	maxObservedInventoryTotalScopes = 2 * estateInventoryMaxScopes
)

// A descriptor is an acquisition grant, not a row cache. Its registry does
// not grow when the provider returns more members of a partition.
type inventorySearchScope struct {
	key                            observedSearchScopeKey
	representation, navigationKind string
	identity                       inventoryIdentityScope
	identityScope                  []resourcev2.ScopeEntry
	id                             uint64
	disk                           *namesearch.DiskStore

	// Protected by observedSearchStore.mu.
	revision, proofRevision uint64
	deadline                time.Time
	retained                int // Last committed count, for releasing empty diagnostics.
	latest                  *inventorySearchRun
	writing                 bool
	// Immutable, bounded state for the page being written. Pending entries
	// fence older incarnations; provisional identities support diagnostics.
	pending     map[string]string
	provisional []namesearch.DiskRow
}

func (scope *inventorySearchScope) pendingReplacementLocked(address, incarnation string) bool {
	pending, ok := scope.pending[address]
	return ok && pending != incarnation
}

func (scope *inventorySearchScope) planKey() estateInventoryScopeKey {
	return estateInventoryScopeKey{typ: scope.key.resourceKey, representation: scope.representation, query: scope.key.queryScope}
}

func (c *controller) estateInventoryRegisteredScopes(batch *estateInventoryBatch) []*inventorySearchScope {
	st := &c.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	actor := st.actors[batch.window.principal.Owner()]
	if actor == nil || actor.inventoryEpoch != batch.window.epoch {
		return nil
	}
	var scopes []*inventorySearchScope
	for key, scope := range actor.inventoryScopes {
		if key.routeKey() == batch.lane.key {
			scopes = append(scopes, scope)
		}
	}
	return scopes
}

type inventoryIdentityScope struct {
	route  observedSearchRouteKey
	prefix string
}

// The canonical address tuple appends the JSON string ID last. Quotes inside
// that ID are always escaped, so the last comma/quote starts the ID field.
func inventoryAddressPrefix(addressKey string) string {
	if i := strings.LastIndex(addressKey, `,"`); i >= 0 {
		return addressKey[:i]
	}
	return ""
}

func inventoryScopeIdentity(key observedSearchScopeKey, query resourcev2.QueryScope) (inventoryIdentityScope, []resourcev2.ScopeEntry, error) {
	var identity []resourcev2.ScopeEntry
	for _, constraint := range query {
		if constraint.Match == resourcev2.ScopeAny {
			continue
		}
		if constraint.Match != resourcev2.ScopeOneOf || constraint.Values == nil || len(*constraint.Values) != 1 {
			return inventoryIdentityScope{}, nil, retiredInventorySearch()
		}
		identity = append(identity, resourcev2.ScopeEntry{Dimension: constraint.Dimension, Value: (*constraint.Values)[0]})
	}
	// Inventory planning permits singleton selections only on identity
	// dimensions and binds all of them. Query-only dimensions are Any.
	address := resourcev2.ResourceAddress{Provider: key.provider, Authority: key.authority, Type: key.resourceKey, Scope: identity, ID: "_"}
	prefix, err := sourceReferenceKey(resourcev2.ResourceReference{Address: address, Incarnation: nil})
	if err != nil {
		return inventoryIdentityScope{}, nil, err
	}
	return inventoryIdentityScope{route: key.routeKey(), prefix: inventoryAddressPrefix(prefix)}, identity, nil
}

func (st *observedSearchStore) inventoryReady() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.inventoryReadyLocked()
}

func (st *observedSearchStore) inventoryReadyLocked() bool {
	return st.inventory != nil && !st.inventoryFailure
}

func (st *observedSearchStore) failInventoryLocked() {
	// An uncommitted revocation or replacement must not leave a usable
	// receipt. The passive store is independent of disk health.
	st.inventoryFailure = true
	st.inventoryReportVersion++
}

func (st *observedSearchStore) inventoryScopeCurrentLocked(actor *observedSearchActor, scope *inventorySearchScope) bool {
	return st.inventoryReadyLocked() && scope.disk == st.inventory && st.actors[actor.principal.Owner()] == actor && actor.inventoryEnabled &&
		actor.inventoryEpoch == scope.key.inventoryEpoch && actor.inventoryScopes[scope.key] == scope && time.Now().Before(scope.deadline)
}

func (st *observedSearchStore) inventoryScopeForAddressLocked(actor *observedSearchActor, route observedSearchRouteKey, address string) *inventorySearchScope {
	if actor == nil || len(actor.inventoryTargets) == 0 {
		return nil
	}
	scope := actor.inventoryTargets[inventoryIdentityScope{route: route, prefix: inventoryAddressPrefix(address)}]
	if scope != nil && scope.disk == st.inventory {
		return scope
	}
	return nil
}

func (st *observedSearchStore) prepareInventoryScopeLocked(actor *observedSearchActor, key observedSearchScopeKey, target resourcev2.ReadTarget, now time.Time) (*inventorySearchScope, error) {
	if scope := actor.inventoryScopes[key]; scope != nil && now.Before(scope.deadline) {
		if scope.disk != st.inventory || scope.writing || scope.representation != target.Representation {
			return nil, retiredInventorySearch()
		}
		return scope, nil
	}
	if len(actor.inventoryScopes)+len(actor.inventoryAllocations) >= maxObservedInventoryScopes ||
		st.inventoryScopeCount+st.inventoryRetiring+st.inventoryAllocating >= maxObservedInventoryTotalScopes || actor.inventoryScopes[key] != nil {
		st.pruneInventoryScopesLocked(now)
	}
	if len(actor.inventoryScopes)+len(actor.inventoryAllocations) >= maxObservedInventoryScopes ||
		st.inventoryScopeCount+st.inventoryRetiring+st.inventoryAllocating >= maxObservedInventoryTotalScopes {
		actor.inventoryLimitedUntil = now.Add(observedSearchTTL)
		return nil, errInventoryScopeLimit
	}
	identity, entries, err := inventoryScopeIdentity(key, target.Scope)
	if err != nil {
		return nil, err
	}
	if actor.inventoryTargets[identity] != nil || actor.inventoryAllocations[identity] != nil {
		return nil, retiredInventorySearch()
	}
	scope := new(inventorySearchScope)
	scope.key, scope.representation, scope.identity = key, target.Representation, identity
	scope.identityScope, scope.navigationKind, scope.disk = entries, observedSearchNavigationKind(key), st.inventory
	if actor.inventoryAllocations == nil {
		actor.inventoryAllocations = make(map[inventoryIdentityScope]*inventorySearchScope)
	}
	actor.inventoryAllocations[identity] = scope
	st.inventoryAllocating++
	return scope, nil
}

func (st *observedSearchStore) releaseInventoryAllocationLocked(actor *observedSearchActor, scope *inventorySearchScope) {
	delete(actor.inventoryAllocations, scope.identity)
	if len(actor.inventoryAllocations) == 0 {
		actor.inventoryAllocations = nil
	}
	st.inventoryAllocating--
}

func (st *observedSearchStore) registerInventoryScopeLocked(actor *observedSearchActor, scope *inventorySearchScope, id uint64) {
	scope.id, scope.deadline = id, time.Now().Add(observedSearchTTL)
	if actor.inventoryScopes == nil {
		actor.inventoryScopes = make(map[observedSearchScopeKey]*inventorySearchScope)
		actor.inventoryByID = make(map[uint64]*inventorySearchScope)
		actor.inventoryTargets = make(map[inventoryIdentityScope]*inventorySearchScope)
	}
	actor.inventoryScopes[scope.key], actor.inventoryByID[id], actor.inventoryTargets[scope.identity] = scope, scope, scope
	st.inventoryScopeCount++
	st.inventoryReportVersion++
}

func (st *observedSearchStore) inventoryAllocationErrorLocked(ctx context.Context, actor *observedSearchActor, err error) error {
	switch {
	case errors.Is(err, namesearch.ErrDiskOwnerQuota):
		actor.inventoryLimitedUntil = time.Now().Add(observedSearchTTL)
		return errInventoryOwnerLimit
	case errors.Is(err, namesearch.ErrDiskQuota):
		actor.inventoryLimitedUntil = time.Now().Add(observedSearchTTL)
		return errInventoryScopeLimit
	default:
		return st.inventoryErrorLocked(ctx, err)
	}
}

func (st *observedSearchStore) inventoryErrorLocked(ctx context.Context, err error) error {
	if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return ctx.Err()
	}
	st.failInventoryLocked()
	return errInventoryStorage
}

func (st *observedSearchStore) retireInventoryScopeLocked(actor *observedSearchActor, scope *inventorySearchScope) {
	delete(actor.inventoryScopes, scope.key)
	delete(actor.inventoryByID, scope.id)
	delete(actor.inventoryTargets, scope.identity)
	st.inventoryScopeCount--
	st.inventoryReportVersion++
	if scope.latest != nil {
		scope.latest.closeLocked()
		scope.latest = nil
	}
	if len(actor.inventoryScopes) == 0 {
		actor.inventoryScopes, actor.inventoryByID, actor.inventoryTargets = nil, nil, nil
	}
	if scope.disk == st.inventory {
		st.queueInventoryRetirementLocked(scope.id)
	}
}

func (st *observedSearchStore) revokeInventoryScopeLocked(actor *observedSearchActor, key observedSearchScopeKey) {
	if scope := actor.inventoryScopes[key]; scope != nil {
		st.retireInventoryScopeLocked(actor, scope)
	}
}

func (st *observedSearchStore) dropInventoryScopesLocked(actor *observedSearchActor, matches func(*inventorySearchScope) bool) {
	for _, scope := range actor.inventoryScopes {
		if matches == nil || matches(scope) {
			st.retireInventoryScopeLocked(actor, scope)
		}
	}
}

func (st *observedSearchStore) queueInventoryRetirementLocked(id uint64) {
	if st.inventoryReadyLocked() {
		st.inventoryRetiring++
		st.inventoryRetired = append(st.inventoryRetired, id)
		signalEstateInventory(st.inventoryMaintenance)
	}
}

func (st *observedSearchStore) pruneInventoryScopesLocked(now time.Time) {
	for _, actor := range st.actors {
		st.dropInventoryScopesLocked(actor, func(scope *inventorySearchScope) bool { return !now.Before(scope.deadline) })
	}
}

// setInventorySearchEpoch fences retained and in-flight inventory without
// changing the window's ordinary finite or live observation grants.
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
	if actor == nil || actor.principal != principal || enabled && !st.inventoryReadyLocked() {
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
	actor.inventoryBatchLimited = false
	st.dropInventoryScopesLocked(actor, nil)
	return !enabled || st.inventoryReadyLocked()
}

func (c *controller) markEstateInventoryLimited(principal invocation.Principal, epoch uint64) {
	st := &c.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	if actor := st.actors[principal.Owner()]; actor != nil && actor.principal == principal && actor.inventoryEnabled && actor.inventoryEpoch == epoch {
		actor.inventoryLimitedUntil = time.Now().Add(observedSearchTTL)
	}
}

// A route skipped by scheduler limits has no partition to carry partial
// coverage. Keep the flag until reconciliation can schedule every route.
func (c *controller) setEstateInventoryBatchLimited(principal invocation.Principal, epoch uint64, limited bool) {
	st := &c.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	if actor := st.actors[principal.Owner()]; actor != nil && actor.principal == principal && actor.inventoryEnabled && actor.inventoryEpoch == epoch {
		actor.inventoryBatchLimited = limited
	}
}
