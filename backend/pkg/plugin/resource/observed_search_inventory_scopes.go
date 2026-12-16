package resource

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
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
	exactPrefix                    string // Empty when the selector leaves identity coordinates open.
	identityScope                  []resourcev2.ScopeEntry
	id, firstRun                   uint64
	disk                           *namesearch.DiskStore

	// Protected by observedSearchStore.mu.
	nextTarget              *inventorySearchScope
	revision, proofRevision uint64
	deadline                time.Time
	nextExpiry              time.Time // First retained row deadline, which can precede the scope's.
	retained                int       // Last committed count, for releasing empty diagnostics.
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
	now := time.Now()
	var scopes []*inventorySearchScope
	for key, scope := range actor.inventoryScopes {
		if key.routeKey() == batch.lane.key && scope.disk == st.inventory && now.Before(scope.deadline) {
			scopes = append(scopes, scope)
		}
	}
	return scopes
}

// An exact address can match several independently authorized selectors.
// Index exact partitions by their canonical prefix and broad ones by route.
type inventoryTargetKey struct {
	route  observedSearchRouteKey
	prefix string
}

func (scope *inventorySearchScope) targetKey() inventoryTargetKey {
	return inventoryTargetKey{scope.key.routeKey(), scope.exactPrefix}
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

func (scope *inventorySearchScope) bindIdentity() error {
	identity := scope.shape.fixedIdentity(scope.query)
	if len(identity) != len(scope.shape.identities) {
		return nil
	}
	key := scope.key
	address := resourcev2.ResourceAddress{Provider: key.provider, Authority: key.authority, Type: key.resourceKey, Scope: identity, ID: "_"}
	canonical, err := sourceReferenceKey(resourcev2.ResourceReference{Address: address, Incarnation: nil})
	if err != nil {
		return err
	}
	scope.exactPrefix, scope.identityScope = inventoryAddressPrefix(canonical), identity
	return nil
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
	if err := json.Unmarshal([]byte(identity), &tuple); err != nil || version != resourcev2.AddressKeyVersion {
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
	if !st.inventoryFailure {
		st.inventoryFailure = true
		st.clearInventoryExpiriesLocked()
		st.inventoryReportVersion++
	}
}

func (st *observedSearchStore) inventoryScopeCurrentLocked(actor *observedSearchActor, scope *inventorySearchScope) bool {
	return st.inventoryReadyLocked() && scope.disk == st.inventory && st.actors[actor.principal.Owner()] == actor && actor.inventoryEnabled &&
		actor.inventoryEpoch == scope.key.inventoryEpoch && actor.inventoryScopes[scope.key] == scope && time.Now().Before(scope.deadline)
}

// The address comes from an admitted canonical native reference.
func (st *observedSearchStore) inventoryScopesForAddressLocked(actor *observedSearchActor, route observedSearchRouteKey, address string) iter.Seq[*inventorySearchScope] {
	exact := actor.inventoryTargets[inventoryTargetKey{route, inventoryAddressPrefix(address)}]
	var wide *inventorySearchScope
	if actor.inventoryWideTargets != 0 {
		wide = actor.inventoryTargets[inventoryTargetKey{route: route, prefix: ""}]
	}
	return func(yield func(*inventorySearchScope) bool) {
		if exact == nil && wide == nil {
			return
		}
		now := time.Now()
		for scope := exact; scope != nil; {
			next := scope.nextTarget // The visitor can retire the current scope.
			if scope.disk == st.inventory && now.Before(scope.deadline) && !yield(scope) {
				return
			}
			scope = next
		}
		if wide == nil {
			return
		}
		identity, ok := decodeInventoryAddress(address)
		if !ok {
			return
		}
		for scope := wide; scope != nil; {
			next := scope.nextTarget
			if scope.disk == st.inventory && now.Before(scope.deadline) && scope.acceptsIdentity(identity) && !yield(scope) {
				return
			}
			scope = next
		}
	}
}

func (st *observedSearchStore) prepareInventoryScopeLocked(actor *observedSearchActor, key observedSearchScopeKey, target resourcev2.ReadTarget, shape inventorySearchShape, now time.Time) (*inventorySearchScope, error) {
	if scope := actor.inventoryScopes[key]; scope != nil && now.Before(scope.deadline) {
		if scope.disk != st.inventory || scope.writing || scope.representation != target.Representation || !slices.Equal(scope.shape.identities, shape.identities) {
			return nil, retiredInventorySearch()
		}
		return scope, nil
	}
	if _, allocating := actor.inventoryAllocations[key]; allocating {
		return nil, retiredInventorySearch()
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
	scope := new(inventorySearchScope)
	scope.key, scope.representation, scope.navigationKind = key, target.Representation, observedSearchNavigationKind(key)
	scope.query, scope.shape, scope.disk = target.Scope, shape, st.inventory
	if err := scope.bindIdentity(); err != nil {
		return nil, err
	}
	if actor.inventoryAllocations == nil {
		actor.inventoryAllocations = make(map[observedSearchScopeKey]struct{})
	}
	actor.inventoryAllocations[key] = struct{}{}
	st.inventoryAllocating++
	return scope, nil
}

func (st *observedSearchStore) releaseInventoryAllocationLocked(actor *observedSearchActor, scope *inventorySearchScope) {
	delete(actor.inventoryAllocations, scope.key)
	if len(actor.inventoryAllocations) == 0 {
		actor.inventoryAllocations = nil
	}
	st.inventoryAllocating--
}

func (st *observedSearchStore) registerInventoryScopeLocked(actor *observedSearchActor, scope *inventorySearchScope, id uint64) {
	scope.id, scope.firstRun, scope.deadline = id, st.inventorySerial+1, time.Now().Add(observedSearchTTL)
	if actor.inventoryScopes == nil {
		actor.inventoryScopes = make(map[observedSearchScopeKey]*inventorySearchScope)
		actor.inventoryByID = make(map[uint64]*inventorySearchScope)
		actor.inventoryTargets = make(map[inventoryTargetKey]*inventorySearchScope)
	}
	target := scope.targetKey()
	scope.nextTarget = actor.inventoryTargets[target]
	actor.inventoryScopes[scope.key], actor.inventoryByID[id], actor.inventoryTargets[target] = scope, scope, scope
	if scope.exactPrefix == "" {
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
	target := scope.targetKey()
	if head := actor.inventoryTargets[target]; head == scope {
		if scope.nextTarget == nil {
			delete(actor.inventoryTargets, target)
		} else {
			actor.inventoryTargets[target] = scope.nextTarget
		}
	} else {
		for prior := head; ; prior = prior.nextTarget {
			if prior.nextTarget == scope {
				prior.nextTarget = scope.nextTarget
				break
			}
		}
	}
	scope.nextTarget = nil
	if scope.exactPrefix == "" {
		actor.inventoryWideTargets--
	}
	st.inventoryScopeCount--
	st.inventoryReportVersion++
	if !scope.nextExpiry.IsZero() {
		st.inventoryChangedLocked(actor)
		if actor.inventoryExpiry.Equal(scope.nextExpiry) {
			st.scheduleInventoryExpiryLocked(actor)
		}
	}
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

func (st *observedSearchStore) clearInventoryExpiriesLocked() {
	for _, actor := range st.actors {
		if !actor.inventoryExpiry.IsZero() {
			actor.inventoryExpiry = time.Time{}
			st.scheduleExpiryLocked(actor)
			st.inventoryChangedLocked(actor)
		}
	}
}

func (st *observedSearchStore) scheduleInventoryExpiryLocked(actor *observedSearchActor) {
	actor.inventoryExpiry = time.Time{}
	if st.inventoryReadyLocked() && st.actors[actor.principal.Owner()] == actor {
		for _, scope := range actor.inventoryScopes {
			if scope.disk == st.inventory && !scope.nextExpiry.IsZero() {
				actor.inventoryExpiry = earlierEstateInventory(actor.inventoryExpiry, scope.nextExpiry)
			}
		}
	}
	st.scheduleExpiryLocked(actor)
}

type inventoryExpiry struct {
	scope    *inventorySearchScope
	revision uint64
	due      time.Time
	next     time.Time
	expired  bool
}

// Page refreshes and deletions can remove the last row at a deadline. Consult only due partitions'
// aggregate buckets, outside the host lock, to distinguish that case and find the next actual expiry.
func (st *observedSearchStore) expireInventoryLocked(actor *observedSearchActor, now time.Time) {
	disk := st.inventory
	var due []inventoryExpiry
	for _, scope := range actor.inventoryScopes {
		if scope.disk == disk && !scope.nextExpiry.IsZero() && !now.Before(scope.nextExpiry) {
			due = append(due, inventoryExpiry{scope: scope, revision: scope.proofRevision, due: scope.nextExpiry, next: time.Time{}, expired: false})
		}
	}
	st.mu.Unlock()
	err := disk.View(context.Background(), func(read *namesearch.DiskRead) error {
		for i := range due {
			entry := &due[i]
			entry.next = read.NextExpiry(entry.scope.id, entry.due)
			if !entry.next.IsZero() && !now.Before(entry.next) {
				entry.expired = true
				entry.next = read.NextExpiry(entry.scope.id, now.Add(time.Nanosecond))
			}
		}
		return nil
	})
	st.mu.Lock()
	if disk != st.inventory || st.actors[actor.principal.Owner()] != actor {
		return
	}
	if err != nil {
		st.failInventoryLocked()
		return
	}
	for _, entry := range due {
		scope := entry.scope
		if actor.inventoryByID[scope.id] != scope || scope.proofRevision != entry.revision {
			// An intervening publication schedules its own notice. Recheck its deadlines on the new snapshot.
			continue
		}
		scope.nextExpiry = entry.next
		if entry.expired {
			st.inventoryChangedLocked(actor)
		}
	}
	st.scheduleInventoryExpiryLocked(actor)
}

func (st *observedSearchStore) pruneInventoryScopesLocked(now time.Time) {
	for _, actor := range st.actors {
		for _, scope := range actor.inventoryScopes {
			if !now.Before(scope.deadline) {
				st.retireInventoryScopeLocked(actor, scope)
			} else if !scope.nextExpiry.IsZero() && !now.Before(scope.nextExpiry) {
				// Maintenance may reclaim a due bucket before the window's timer reads it.
				st.inventoryChangedLocked(actor)
			}
		}
	}
}

// setInventorySearchEpoch fences retained and in-flight inventory without
// changing the window's ordinary finite or live observation grants.
func (c *controller) setInventorySearchEpoch(principal invocation.Principal, epoch uint64, enabled bool) bool {
	if principal.Kind() != invocation.KindWindow || epoch == 0 {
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
