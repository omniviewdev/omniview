package resource

import (
	"container/heap"
	"crypto/sha256"
	"time"
)

type observedSearchRouteKey struct{ pluginID, connectionID string }

func (a observedSearchAddress) routeKey() observedSearchRouteKey {
	return observedSearchRouteKey{a.pluginID, a.connectionID}
}

type observedSearchRoute struct {
	oldest, newest *observedSearchRecord
	rows, cost     int
	heapIndex      int
}

// A route can dominate either cap. Convert its row count into the same units
// as the byte budget so the donor heap protects both caps.
func observedSearchPressure(rows, cost int) int {
	return max(rows*(maxObservedSearchActorCost/maxObservedSearchActorRows), cost)
}

type observedSearchDonors []*observedSearchRoute

func (h observedSearchDonors) Len() int { return len(h) }
func (h observedSearchDonors) Less(i, j int) bool {
	return observedSearchPressure(h[i].rows, h[i].cost) > observedSearchPressure(h[j].rows, h[j].cost)
}
func (h observedSearchDonors) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].heapIndex, h[j].heapIndex = i, j
}
func (h *observedSearchDonors) Push(value any) {
	route, _ := value.(*observedSearchRoute)
	route.heapIndex = len(*h)
	*h = append(*h, route)
}
func (h *observedSearchDonors) Pop() any {
	last := len(*h) - 1
	route := (*h)[last]
	(*h)[last] = nil
	*h = (*h)[:last]
	route.heapIndex = -1
	return route
}

func (a *observedSearchActor) rankRouteLocked(route *observedSearchRoute) {
	switch {
	case route.rows <= 1:
		if route.heapIndex >= 0 {
			heap.Remove(&a.donors, route.heapIndex)
		}
	case route.heapIndex < 0:
		heap.Push(&a.donors, route)
	default:
		heap.Fix(&a.donors, route.heapIndex)
	}
}

func (a *observedSearchActor) linkRouteRowLocked(row *observedSearchRecord) {
	key := row.address.routeKey()
	route := a.routes[key]
	if route == nil {
		route = new(observedSearchRoute)
		route.heapIndex = -1
		if a.routes == nil {
			a.routes = make(map[observedSearchRouteKey]*observedSearchRoute)
		}
		a.routes[key] = route
	}
	row.route = route
	route.appendRow(row)
	route.rows++
}

func (r *observedSearchRecord) touchRouteLocked() {
	if r.newer != nil {
		r.route.unlinkRow(r)
		r.route.appendRow(r)
	}
}

func (route *observedSearchRoute) appendRow(row *observedSearchRecord) {
	row.older = route.newest
	if route.newest != nil {
		route.newest.newer = row
	} else {
		route.oldest = row
	}
	route.newest = row
}

func (route *observedSearchRoute) unlinkRow(row *observedSearchRecord) {
	if row.older != nil {
		row.older.newer = row.newer
	} else {
		route.oldest = row.newer
	}
	if row.newer != nil {
		row.newer.older = row.older
	} else {
		route.newest = row.older
	}
	row.older, row.newer = nil, nil
}

func (a *observedSearchActor) unlinkRouteRowLocked(row *observedSearchRecord) {
	route := row.route
	route.unlinkRow(row)
	route.rows--
	route.cost -= row.cost
	a.rankRouteLocked(route)
	if route.rows == 0 {
		delete(a.routes, row.address.routeKey())
	}
}

// Under contention, an under-share route may reclaim rows from a dominant
// route. Do not churn when the incoming route already has its share, or evict
// a donor's last row. Inspect only as many oldest rows as one new row needs.
func (st *observedSearchStore) planRouteReclaimLocked(actor *observedSearchActor, key observedSearchRouteKey, cost int) (*observedSearchRoute, int) {
	if len(actor.donors) == 0 {
		return nil, 0
	}
	target := actor.routes[key]
	count := len(actor.routes)
	rows, projected := 1, cost
	if target == nil {
		count++
	} else {
		rows += target.rows
		projected += target.cost
	}
	share := maxObservedSearchActorCost / count
	donor := actor.donors[0]
	if donor == target || observedSearchPressure(rows, projected) > share {
		return nil, 0
	}
	freed, victims := 0, 0
	for row := donor.oldest; row != donor.newest && observedSearchPressure(donor.rows-victims, donor.cost-freed) > share; row = row.newer {
		freed += row.cost
		victims++
		if st.fitsLocked(actor, cost-freed) {
			return donor, victims
		}
	}
	return nil, 0
}

func (st *observedSearchStore) reclaimRouteRowsLocked(donor *observedSearchRoute, count int, now time.Time) {
	for range count {
		row := donor.oldest
		st.omitMemberLocked(row.observedSearchEvidence, now, row.isLive(), row.address.addressKey, row.reference.Incarnation)
		if row.finite != nil {
			row.finite.scope.limitedUntil = now.Add(observedSearchTTL)
		}
		if row.inventory != nil {
			if row.inventory.scope.rows == 1 {
				row.actor.inventoryLimitedUntil = now.Add(observedSearchTTL)
			} else if !row.inventoryPrimary() {
				row.inventory.scope.limitedUntil = now.Add(observedSearchTTL)
			}
		}
		for _, proof := range row.watches {
			st.omitLiveMemberLocked(proof, row.address.addressKey, row.reference.Incarnation)
		}
		st.removeLocked(row)
	}
}

// A full indexable-scope budget must not turn a synchronized watch into a
// finite omission. Retain only missing identities until the source accounts
// for them. These scopes require a live view and are bounded by that view cap.
func (a *observedSearchActor) batchWatchScopeLocked(now time.Time, key observedSearchScopeKey, live bool) *observedSearchScope {
	if !live || len(key.queryScope) > maxObservedSearchKeyBytes {
		return a.batchScopeLocked(now, key)
	}
	if scope := a.scopeLocked(now, key); scope != nil {
		return scope
	}
	if scope := a.scopes[key]; scope != nil {
		return scope
	}
	scope := new(observedSearchScope)
	scope.key, scope.omissionOnly = key, true
	a.scopes[key] = scope
	return scope
}

// Index no bodies or references for missing members. If the bounded identity
// budget fills, the affected source stays limited until rebuilt or retired.
type observedSearchOmittedMembers map[[sha256.Size]byte][sha256.Size]byte

func (scope *observedSearchScope) limited(now time.Time) bool {
	return len(scope.liveOmissions) != 0 || now.Before(scope.limitedUntil)
}

func (st *observedSearchStore) omitMemberLocked(proof observedSearchEvidence, now time.Time, live bool, address string, incarnation *string) {
	if live {
		st.omitLiveMemberLocked(proof, address, incarnation)
	} else {
		proof.scope.limitedUntil = now.Add(observedSearchTTL)
	}
}

func (st *observedSearchStore) omitLiveMemberLocked(proof observedSearchEvidence, address string, incarnation *string) {
	scope := proof.scope
	members, known := scope.liveOmissions[proof.source]
	if known && members == nil {
		return // This source already overflowed the precise omission budget.
	}
	key := sha256.Sum256([]byte(address))
	if _, exists := members[key]; exists {
		members[key] = observedSearchIncarnationDigest(incarnation)
		return
	}
	if scope.liveOmissions == nil {
		scope.liveOmissions = make(map[string]observedSearchOmittedMembers)
	}
	if st.liveOmissions >= maxObservedSearchRows {
		st.liveOmissions -= len(members)
		scope.liveOmissions[proof.source] = nil
		return
	}
	if members == nil {
		members = make(observedSearchOmittedMembers)
		scope.liveOmissions[proof.source] = members
	}
	st.liveOmissions++
	members[key] = observedSearchIncarnationDigest(incarnation)
}

func (st *observedSearchStore) accountLiveMemberLocked(scope *observedSearchScope, source, address string, incarnation *string) {
	if scope == nil {
		return
	}
	members := scope.liveOmissions[source]
	if len(members) == 0 {
		return
	}
	key := sha256.Sum256([]byte(address))
	previous, exists := members[key]
	if !exists || incarnation != nil && previous != ([sha256.Size]byte{}) && previous != observedSearchIncarnationDigest(incarnation) {
		return
	}
	delete(members, key)
	st.liveOmissions--
	if len(members) == 0 {
		delete(scope.liveOmissions, source)
	}
}

func (st *observedSearchStore) clearSourceOmissionsLocked(scope *observedSearchScope, source string) {
	if scope != nil {
		st.liveOmissions -= len(scope.liveOmissions[source])
		delete(scope.liveOmissions, source)
	}
}

func (st *observedSearchStore) clearScopeOmissionsLocked(scope *observedSearchScope) {
	for _, members := range scope.liveOmissions {
		st.liveOmissions -= len(members)
	}
	scope.liveOmissions = nil
}
