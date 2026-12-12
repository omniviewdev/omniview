package resource

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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
	query                          resourcev2.QueryScope
	shape                          inventorySearchShape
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
	wide   bool
}

// The canonical address tuple appends the JSON string ID last. Quotes inside
// that ID are always escaped, so the last comma/quote starts the ID field.
func inventoryAddressPrefix(addressKey string) string {
	if i := strings.LastIndex(addressKey, `,"`); i >= 0 {
		return addressKey[:i]
	}
	return ""
}

type inventorySearchShape struct {
	identities []resourcev2.Dimension
}

func (shape inventorySearchShape) fixedIdentity(query resourcev2.QueryScope) []resourcev2.ScopeEntry {
	var identity []resourcev2.ScopeEntry
	for _, dimension := range shape.identities {
		constraint := estateInventoryConstraint(query, dimension.Name)
		if constraint.Match == resourcev2.ScopeOneOf && constraint.Values != nil && len(*constraint.Values) == 1 {
			identity = append(identity, resourcev2.ScopeEntry{Dimension: dimension.Name, Value: (*constraint.Values)[0]})
		}
	}
	return identity
}

// Two scopes bound on different coordinates can still cover the same object.
// Keep a single inventory partition per possible address, not per query filter.
func inventoryIdentityOverlaps(a, b []resourcev2.ScopeEntry) bool {
	for _, entry := range a {
		for _, other := range b {
			if entry.Dimension == other.Dimension && entry.Value != other.Value {
				return false
			}
		}
	}
	return true
}

func inventoryScopeIdentity(key observedSearchScopeKey, query resourcev2.QueryScope, shape inventorySearchShape) (inventoryIdentityScope, []resourcev2.ScopeEntry, error) {
	identity := shape.fixedIdentity(query)
	address := resourcev2.ResourceAddress{Provider: key.provider, Authority: key.authority, Type: key.resourceKey, Scope: identity, ID: "_"}
	prefix, err := sourceReferenceKey(resourcev2.ResourceReference{Address: address, Incarnation: nil})
	if err != nil {
		return inventoryIdentityScope{}, nil, err
	}
	return inventoryIdentityScope{route: key.routeKey(), prefix: inventoryAddressPrefix(prefix), wide: len(identity) != len(shape.identities)}, identity, nil
}

func (scope *inventorySearchScope) acceptsIdentity(address resourcev2.ResourceAddress) bool {
	key := scope.key
	if address.Provider != key.provider || address.Authority != key.authority || address.Type != key.resourceKey ||
		resourcev2.ValidateAddress(address, scope.shape.identities) != nil {
		return false
	}
	for _, entry := range address.Scope {
		constraint := estateInventoryConstraint(scope.query, entry.Dimension)
		if constraint.Values != nil && !slices.Contains(*constraint.Values, entry.Value) {
			return false
		}
	}
	return true
}

// Broad scopes retain the same canonical address tuple as exact scopes. Only
// broad proofs need to recover the coordinates not fixed by their query.
func decodeInventoryAddress(identity string) (resourcev2.ResourceAddress, bool) {
	var address resourcev2.ResourceAddress
	var version string
	var pairs [][2]string
	tuple := [6]any{&version, &address.Provider, &address.Authority, &address.Type, &pairs, &address.ID}
	if err := json.Unmarshal([]byte(identity), &tuple); err != nil || version != "omniview.address.v1" {
		var empty resourcev2.ResourceAddress
		return empty, false
	}
	address.Scope = make([]resourcev2.ScopeEntry, len(pairs))
	for i, pair := range pairs {
		address.Scope[i] = resourcev2.ScopeEntry{Dimension: pair[0], Value: pair[1]}
	}
	return address, true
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
	if actor.inventoryWideTargets != 0 {
		identity, ok := decodeInventoryAddress(address)
		if ok {
			for _, candidate := range actor.inventoryTargets {
				if candidate.identity.wide && candidate.identity.route == route && candidate.disk == st.inventory && candidate.acceptsIdentity(identity) {
					return candidate
				}
			}
		}
	}
	return nil
}

func (st *observedSearchStore) prepareInventoryScopeLocked(actor *observedSearchActor, key observedSearchScopeKey, target resourcev2.ReadTarget, shape inventorySearchShape, now time.Time) (*inventorySearchScope, error) {
	if scope := actor.inventoryScopes[key]; scope != nil && now.Before(scope.deadline) {
		if scope.disk != st.inventory || scope.writing || scope.representation != target.Representation || !slices.Equal(scope.shape.identities, shape.identities) {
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
	identity, entries, err := inventoryScopeIdentity(key, target.Scope, shape)
	if err != nil {
		return nil, err
	}
	scope := new(inventorySearchScope)
	scope.key, scope.representation, scope.identity = key, target.Representation, identity
	scope.identityScope, scope.navigationKind, scope.disk = entries, observedSearchNavigationKind(key), st.inventory
	scope.query, scope.shape = target.Scope, shape
	if actor.inventoryScopeConflicts(scope) {
		return nil, retiredInventorySearch()
	}
	if actor.inventoryAllocations == nil {
		actor.inventoryAllocations = make(map[inventoryIdentityScope]*inventorySearchScope)
	}
	actor.inventoryAllocations[identity] = scope
	if identity.wide {
		actor.inventoryWideAllocations++
	}
	st.inventoryAllocating++
	return scope, nil
}

func (actor *observedSearchActor) inventoryScopeConflicts(scope *inventorySearchScope) bool {
	if actor.inventoryTargets[scope.identity] != nil || actor.inventoryAllocations[scope.identity] != nil {
		return true
	}
	if !scope.identity.wide && actor.inventoryWideTargets+actor.inventoryWideAllocations == 0 {
		return false
	}
	overlaps := func(others map[inventoryIdentityScope]*inventorySearchScope) bool {
		for _, prior := range others {
			if (scope.identity.wide || prior.identity.wide) && scope.identity.route == prior.identity.route &&
				scope.key.provider == prior.key.provider && scope.key.authority == prior.key.authority && scope.key.resourceKey == prior.key.resourceKey &&
				inventoryIdentityOverlaps(scope.identityScope, prior.identityScope) {
				return true
			}
		}
		return false
	}
	return overlaps(actor.inventoryTargets) || overlaps(actor.inventoryAllocations)
}

func (st *observedSearchStore) releaseInventoryAllocationLocked(actor *observedSearchActor, scope *inventorySearchScope) {
	delete(actor.inventoryAllocations, scope.identity)
	if scope.identity.wide {
		actor.inventoryWideAllocations--
	}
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
	if scope.identity.wide {
		actor.inventoryWideTargets++
	}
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
	if scope.identity.wide {
		actor.inventoryWideTargets--
	}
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
