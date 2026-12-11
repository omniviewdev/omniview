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
}

type observedSearchRouteRead struct {
	key                                           observedSearchRouteKey
	clock                                         *observedSearchRouteClock
	scope                                         *observedSearchScopeClock
	success, retirement, scopeRetirement, removal uint64
	page                                          bool
}

func (st *observedSearchStore) beginRouteRead(pluginID, connectionID string) observedSearchRouteRead {
	return st.beginTrackedRouteRead(observedSearchRouteKey{pluginID, connectionID}, nil)
}

func (st *observedSearchStore) beginTrackedRouteRead(key observedSearchRouteKey, scope *[sha256.Size]byte) observedSearchRouteRead {
	st.mu.Lock()
	defer st.mu.Unlock()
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
	read.clock.pages++
	read.success, read.retirement, read.removal, read.page = read.clock.success, read.clock.retirement, read.clock.removal, true
	if read.scope != nil {
		read.scopeRetirement = read.scope.retirement
	}
}

func (st *observedSearchStore) endRouteRead(read observedSearchRouteRead) {
	clock := read.clock
	if clock == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if scope := read.scope; scope != nil {
		scope.reads--
		if scope.reads == 0 {
			delete(st.scopeClocks, scope.key)
			clock.scopes--
		}
	}
	if read.page {
		clock.pages--
		if clock.pages == 0 {
			st.clearRemovalVersionsLocked(clock)
		}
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

func (st *observedSearchStore) noteSearchSuccessLocked(key observedSearchScopeKey, owner string) {
	route := key.routeKey()
	clock := st.routeClocks[route]
	if clock == nil {
		return
	}
	clock.success++
	if scope := st.findScopeClockLocked(route, owner, key.resourceKey, key.authority, key.representation, key.queryScope); scope != nil {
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
		read.clock.retirement++
		st.dropRouteLocked(read.key.pluginID, read.key.connectionID)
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

func observedSearchScopeDigest(owner, resourceKey, authority, representation, queryScope string) [sha256.Size]byte {
	digest := sha256.New()
	var length [binary.MaxVarintLen64]byte
	for _, value := range [...]string{owner, resourceKey, authority, representation, queryScope} {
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

func (st *observedSearchStore) findScopeClockLocked(route observedSearchRouteKey, owner, resourceKey, authority, representation, queryScope string) *observedSearchScopeClock {
	if clock := st.routeClocks[route]; clock == nil || clock.scopes == 0 {
		return nil
	}
	key := observedSearchScopeClockKey{route: route, scope: observedSearchScopeDigest(owner, resourceKey, authority, representation, queryScope)}
	return st.scopeClocks[key]
}

func (st *observedSearchStore) retireDeniedScopeLocked(read *observedSearchRouteRead, route observedSearchRouteKey, owner, resourceKey, authority, representation, queryScope string) bool {
	if read != nil && read.scope != nil {
		if read.scope.success > read.success || read.retiredLocked() {
			return false
		}
		read.scope.retirement++
	} else if scope := st.findScopeClockLocked(route, owner, resourceKey, authority, representation, queryScope); scope != nil {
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
	latest   uint64
	wildcard uint64 // A removal with no incarnation applies to any incarnation.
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
	clock := st.routeClocks[key]
	if clock == nil || clock.pages == 0 || len(remove.addressKey) > maxObservedSearchKeyBytes {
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
		clock.removals[exact] = observedSearchRemovalVersion{latest: clock.removal, wildcard: 0}
	}
}

func (st *observedSearchStore) clearRemovalVersionsLocked(clock *observedSearchRouteClock) {
	st.removalVersions -= len(clock.removals)
	clock.removals = nil
}

func (read observedSearchRouteRead) removedLocked(owner, addressKey string, incarnation *string) bool {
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
	return read.clock.removals[key].latest > read.removal
}
