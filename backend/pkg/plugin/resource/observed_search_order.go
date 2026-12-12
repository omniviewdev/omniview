package resource

import (
	"crypto/sha256"
	"encoding/binary"
	"io"
)

// Keep clocks only for routes with a read that can still publish or invalidate
// search evidence. Watch commits do not allocate a route clock on their own.
type observedSearchRouteClock struct {
	reads, pages, scopes                int
	success, retirement, removal, floor uint64
	removals                            map[observedSearchRemovalKey]observedSearchRemovalVersion
	inventoryOwners                     map[string]int
	replacements                        map[observedSearchRemovalKey]observedSearchReplacementVersion
	replacementFloor                    uint64
}

type observedSearchRouteRead struct {
	key                                           observedSearchRouteKey
	clock                                         *observedSearchRouteClock
	scope                                         *observedSearchScopeClock
	success, retirement, scopeRetirement, removal uint64
	page                                          bool
	inventoryOwner                                string
	inventoryRevision                             uint64
}

func (st *observedSearchStore) beginRouteRead(pluginID, connectionID string) observedSearchRouteRead {
	return st.beginTrackedRouteRead(observedSearchRouteKey{pluginID, connectionID}, nil)
}

func (st *observedSearchStore) beginTrackedRouteRead(key observedSearchRouteKey, scope *[sha256.Size]byte) observedSearchRouteRead {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.beginTrackedRouteReadLocked(key, scope)
}

func (st *observedSearchStore) beginTrackedRouteReadLocked(key observedSearchRouteKey, scope *[sha256.Size]byte) observedSearchRouteRead {
	var read observedSearchRouteRead
	read.key = key
	clock := st.routeClocks[key]
	if clock == nil {
		if len(st.routeClocks) >= maxObservedSearchRows {
			return read
		}
		if st.routeClocks == nil {
			st.routeClocks = make(map[observedSearchRouteKey]*observedSearchRouteClock)
		}
		clock = new(observedSearchRouteClock)
		st.routeClocks[key] = clock
	}
	clock.reads++
	read.clock, read.success, read.retirement = clock, clock.success, clock.retirement
	if scope != nil {
		read.scope = st.beginScopeReadLocked(clock, observedSearchScopeClockKey{route: key, scope: *scope})
		if read.scope != nil {
			read.scopeRetirement = read.scope.retirement
		}
	}
	return read
}

// Capture again after catalog admission, immediately before the page read.
// A removal that committed during catalog IO need not fence this new read.
func (st *observedSearchStore) beginRoutePage(read *observedSearchRouteRead) {
	if read.clock == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.beginRoutePageLocked(read)
}

func (st *observedSearchStore) beginRoutePageLocked(read *observedSearchRouteRead) {
	read.success, read.retirement, read.removal = read.clock.success, read.clock.retirement, read.clock.removal
	if owner := read.inventoryOwner; owner != "" {
		if read.clock.inventoryOwners == nil {
			read.clock.inventoryOwners = make(map[string]int)
		}
		read.clock.inventoryOwners[owner]++
	} else {
		read.clock.pages++
		read.page = true
		read.inventoryRevision = st.inventoryProofRevision
	}
	if read.scope != nil {
		read.scopeRetirement = read.scope.retirement
	}
}

func (st *observedSearchStore) endRouteRead(read observedSearchRouteRead) {
	if read.clock == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.endRouteReadLocked(read)
}

func (st *observedSearchStore) endRouteReadLocked(read observedSearchRouteRead) {
	clock := read.clock
	if clock == nil {
		return
	}
	if owner := read.inventoryOwner; owner != "" {
		clock.inventoryOwners[owner]--
		if clock.inventoryOwners[owner] == 0 {
			delete(clock.inventoryOwners, owner)
		}
		if len(clock.inventoryOwners) == 0 {
			clock.inventoryOwners = nil
		}
	}
	if scope := read.scope; scope != nil {
		scope.reads--
		if scope.reads == 0 {
			delete(st.scopeClocks, scope.key)
			clock.scopes--
		}
	}
	if read.page {
		clock.pages--
	}
	if clock.pages == 0 && len(clock.inventoryOwners) == 0 {
		st.clearRemovalVersionsLocked(clock)
		st.clearReplacementVersionsLocked(clock)
	}
	clock.reads--
	if clock.reads == 0 {
		delete(st.routeClocks, read.key)
	}
}

func (read observedSearchRouteRead) retiredLocked() bool {
	return read.clock != nil && read.clock.retirement != read.retirement ||
		read.scope != nil && read.scope.retirement != read.scopeRetirement
}

func (st *observedSearchStore) noteConnectionStarted(route observedSearchRouteKey) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if clock := st.routeClocks[route]; clock != nil {
		clock.success++
	}
}

func (st *observedSearchStore) noteSearchSuccessLocked(key observedSearchScopeKey, owner string) {
	route := key.routeKey()
	clock := st.routeClocks[route]
	if clock == nil {
		return
	}
	clock.success++
	if scope := st.findScopeClockLocked(route, owner, key.resourceKey, key.authority, key.queryScope); scope != nil {
		scope.success = clock.success
	}
}

func (st *observedSearchStore) dropRouteIfUnchanged(read observedSearchRouteRead) {
	if read.clock == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if read.clock.success == read.success && read.clock.retirement == read.retirement {
		st.dropRouteLocked(read.key.pluginID, read.key.connectionID)
	}
}

func (st *observedSearchStore) retireRouteReadsLocked(pluginID, connectionID string) {
	if connectionID != "" {
		if clock := st.routeClocks[observedSearchRouteKey{pluginID, connectionID}]; clock != nil {
			clock.retirement++
		}
		return
	}
	for key, clock := range st.routeClocks {
		if key.pluginID == pluginID {
			clock.retirement++
		}
	}
}

// Scope clocks are subscribed only while native finite reads can still report
// a denial. They match the query grant irrespective of which read published it.
type observedSearchScopeClockKey struct {
	route observedSearchRouteKey
	scope [sha256.Size]byte
}

type observedSearchScopeClock struct {
	key                 observedSearchScopeClockKey
	reads               int
	success, retirement uint64
}

func observedSearchScopeDigest(owner, resourceKey, authority, queryScope string) [sha256.Size]byte {
	digest := sha256.New()
	var length [binary.MaxVarintLen64]byte
	for _, value := range [...]string{owner, resourceKey, authority, queryScope} {
		n := binary.PutUvarint(length[:], uint64(len(value)))
		_, _ = digest.Write(length[:n])
		_, _ = io.WriteString(digest, value)
	}
	var sum [sha256.Size]byte
	_ = digest.Sum(sum[:0])
	return sum
}

func (st *observedSearchStore) beginScopeReadLocked(clock *observedSearchRouteClock, key observedSearchScopeClockKey) *observedSearchScopeClock {
	scope := st.scopeClocks[key]
	if scope == nil {
		if len(st.scopeClocks) >= maxObservedSearchActors*maxObservedSearchScopes {
			return nil
		}
		if st.scopeClocks == nil {
			st.scopeClocks = make(map[observedSearchScopeClockKey]*observedSearchScopeClock)
		}
		scope = new(observedSearchScopeClock)
		scope.key = key
		st.scopeClocks[key] = scope
		clock.scopes++
	}
	scope.reads++
	return scope
}

func (st *observedSearchStore) findScopeClockLocked(route observedSearchRouteKey, owner, resourceKey, authority, queryScope string) *observedSearchScopeClock {
	if clock := st.routeClocks[route]; clock == nil || clock.scopes == 0 {
		return nil
	}
	key := observedSearchScopeClockKey{route: route, scope: observedSearchScopeDigest(owner, resourceKey, authority, queryScope)}
	return st.scopeClocks[key]
}

func (st *observedSearchStore) retireDeniedScopeLocked(read *observedSearchRouteRead, route observedSearchRouteKey, owner, resourceKey, authority, queryScope string) bool {
	if read != nil && read.scope != nil {
		if read.scope.success > read.success || read.retiredLocked() {
			return false
		}
		read.scope.retirement++
	} else if scope := st.findScopeClockLocked(route, owner, resourceKey, authority, queryScope); scope != nil {
		// Without captured ordering evidence, honor a native denial.
		scope.retirement++
	}
	return true
}

// A canonical address carries the provider, authority, type and identity scope.
// Keep only fixed-size identities, and fence observations in the same window.
type observedSearchRemovalKey struct {
	owner                string
	address, incarnation [sha256.Size]byte
}

type observedSearchRemovalVersion struct {
	latest     uint64
	wildcard   uint64 // A removal with no incarnation applies to any incarnation.
	throughRun uint64 // The highest inventory run an exact removal contradicts.
}

type observedSearchReplacementVersion struct {
	sequence    uint64
	incarnation [sha256.Size]byte
}

func observedSearchIncarnationDigest(incarnation *string) [sha256.Size]byte {
	if incarnation == nil {
		return [sha256.Size]byte{}
	}
	return sha256.Sum256([]byte(*incarnation))
}

func observedSearchRemovalAddress(owner, address string) observedSearchRemovalKey {
	var key observedSearchRemovalKey
	key.owner, key.address = owner, sha256.Sum256([]byte(address))
	return key
}

func (st *observedSearchStore) recordRemovalLocked(key observedSearchRouteKey, owner string, remove observedSearchRemoval) {
	st.recordRemovalThroughRunLocked(key, owner, remove, st.inventorySerial)
}

func (st *observedSearchStore) recordRemovalThroughRunLocked(key observedSearchRouteKey, owner string, remove observedSearchRemoval, throughRun uint64) {
	clock := st.routeClocks[key]
	if clock == nil || (clock.pages == 0 && clock.inventoryOwners[owner] == 0) || len(remove.addressKey) > maxObservedSearchKeyBytes {
		return
	}
	clock.removal++
	address := observedSearchRemovalAddress(owner, remove.addressKey)
	version, seen := clock.removals[address]
	version.latest = clock.removal
	entries := 0
	if !seen {
		entries++
	}
	exact := address
	if remove.incarnation == nil {
		version.wildcard = clock.removal
	} else if len(*remove.incarnation) <= maxObservedSearchKeyBytes {
		exact.incarnation = observedSearchIncarnationDigest(remove.incarnation)
		if _, exists := clock.removals[exact]; !exists {
			entries++
		}
	}
	if st.removalVersions+entries > maxObservedSearchRows {
		// Older overlapping pages may have lost a conflict marker. Leave
		// retained rows alone; only suppress those pages' index publication.
		st.clearRemovalVersionsLocked(clock)
		clock.floor = clock.removal
		return
	}
	if clock.removals == nil {
		clock.removals = make(map[observedSearchRemovalKey]observedSearchRemovalVersion)
	}
	st.removalVersions += entries
	clock.removals[address] = version
	if exact != address {
		exactVersion := clock.removals[exact]
		exactVersion.latest, exactVersion.throughRun = clock.removal, max(exactVersion.throughRun, throughRun)
		clock.removals[exact] = exactVersion
	}
}

func (st *observedSearchStore) clearRemovalVersionsLocked(clock *observedSearchRouteClock) {
	st.removalVersions -= len(clock.removals)
	clock.removals = nil
}

// A confirmed positive can disprove an older incarnation, including when a
// watch observed the replacement without ever observing the deleted one.
func (st *observedSearchStore) recordInventoryReplacementLocked(route observedSearchRouteKey, owner, address string, incarnation *string) {
	clock := st.routeClocks[route]
	if clock == nil || clock.pages == 0 && clock.inventoryOwners[owner] == 0 || len(address) > maxObservedSearchKeyBytes || incarnation == nil {
		return
	}
	clock.removal++
	key := observedSearchRemovalAddress(owner, address)
	if _, exists := clock.replacements[key]; !exists {
		if st.removalVersions >= maxObservedSearchRows {
			st.clearReplacementVersionsLocked(clock)
			clock.replacementFloor = clock.removal
			return
		}
		if clock.replacements == nil {
			clock.replacements = make(map[observedSearchRemovalKey]observedSearchReplacementVersion)
		}
		st.removalVersions++
	}
	var version observedSearchReplacementVersion
	version.sequence = clock.removal
	if len(*incarnation) <= maxObservedSearchKeyBytes {
		version.incarnation = observedSearchIncarnationDigest(incarnation)
	}
	clock.replacements[key] = version
}

func (st *observedSearchStore) clearReplacementVersionsLocked(clock *observedSearchRouteClock) {
	st.removalVersions -= len(clock.replacements)
	clock.replacements = nil
}

func (read observedSearchRouteRead) inventoryConflictLocked(run uint64, addressKey string, incarnation *string) bool {
	return read.clock.floor > read.removal || read.removedLocked(read.inventoryOwner, addressKey, incarnation, run) ||
		read.inventoryReplacementConflictLocked(read.inventoryOwner, addressKey, incarnation)
}

func (read observedSearchRouteRead) inventoryReplacementConflictLocked(owner, addressKey string, incarnation *string) bool {
	if read.clock.replacementFloor > read.removal {
		return true
	}
	if len(read.clock.replacements) == 0 || read.clock.removal == read.removal {
		return false
	}
	key := observedSearchRemovalAddress(owner, addressKey)
	replacement := read.clock.replacements[key]
	return replacement.sequence > read.removal && replacement.incarnation != observedSearchIncarnationDigest(incarnation)
}

func (read observedSearchRouteRead) removedLocked(owner, addressKey string, incarnation *string, run uint64) bool {
	if read.clock.removal == read.removal || len(read.clock.removals) == 0 || len(addressKey) > maxObservedSearchKeyBytes {
		return false
	}
	key := observedSearchRemovalAddress(owner, addressKey)
	version := read.clock.removals[key]
	if incarnation == nil {
		return version.latest > read.removal
	}
	if version.wildcard > read.removal {
		return true
	}
	if len(*incarnation) > maxObservedSearchKeyBytes {
		return false
	}
	key.incarnation = observedSearchIncarnationDigest(incarnation)
	version = read.clock.removals[key]
	return version.latest > read.removal && run <= version.throughRun
}
