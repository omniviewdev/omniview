package resource

import "crypto/sha256"

// Keep clocks only for routes with a read that can still publish or invalidate
// search evidence. Watch commits do not allocate a route clock on their own.
type observedSearchRouteClock struct {
	reads, pages            int
	success, removal, floor uint64
	removals                map[observedSearchRemovalKey]observedSearchRemovalVersion
}

type observedSearchRouteRead struct {
	key     observedSearchRouteKey
	clock   *observedSearchRouteClock
	success uint64
	removal uint64
	page    bool
}

func (st *observedSearchStore) beginRouteRead(pluginID, connectionID string) observedSearchRouteRead {
	st.mu.Lock()
	defer st.mu.Unlock()
	var read observedSearchRouteRead
	read.key = observedSearchRouteKey{pluginID, connectionID}
	clock := st.routeClocks[read.key]
	if clock == nil {
		if len(st.routeClocks) >= maxObservedSearchRows {
			return read
		}
		if st.routeClocks == nil {
			st.routeClocks = make(map[observedSearchRouteKey]*observedSearchRouteClock)
		}
		clock = new(observedSearchRouteClock)
		st.routeClocks[read.key] = clock
	}
	clock.reads++
	read.clock, read.success = clock, clock.success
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
	read.success, read.removal, read.page = read.clock.success, read.clock.removal, true
}

func (st *observedSearchStore) endRouteRead(read observedSearchRouteRead) {
	clock := read.clock
	if clock == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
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

func (st *observedSearchStore) noteRouteSuccessLocked(key observedSearchRouteKey) {
	if clock := st.routeClocks[key]; clock != nil {
		clock.success++
	}
}

func (st *observedSearchStore) dropRouteIfUnchanged(read observedSearchRouteRead) {
	if read.clock == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if read.clock.success == read.success {
		st.dropRouteLocked(read.key.pluginID, read.key.connectionID)
	}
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
