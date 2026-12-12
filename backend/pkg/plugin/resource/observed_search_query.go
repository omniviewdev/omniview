package resource

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
)

type observedSearchAdmission uint8

const (
	observedSearchAllowed observedSearchAdmission = iota + 1
	observedSearchConfirmed
	observedSearchDenied
)

type observedSearchInventoryCandidate struct {
	scope            *inventorySearchScope
	admission        observedSearchAdmission
	revision         uint64
	proofRevision    uint64
	pending          map[string]string
	deletions        inventoryMemberDeletions
	expectedRetained int
	coverageLimited  bool
}

type observedSearchCandidates struct {
	actor           *observedSearchActor
	disk            *namesearch.DiskStore
	passive         map[*observedSearchScope]observedSearchAdmission
	inventory       map[uint64]observedSearchInventoryCandidate
	rejections      map[observedDiskProof]struct{}
	removals        map[observedDiskIdentity]uint64
	coverageRead    bool
	coverageExpired bool
}

type observedSearchPassiveHit struct {
	rank  namesearch.Hit
	scope *observedSearchScope
}

func (st *observedSearchStore) candidateScopes(principal invocation.Principal, filter ObservedResourceScope) observedSearchCandidates {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	st.pruneLocked(now)
	actor := st.actors[principal.Owner()]
	var out observedSearchCandidates
	if actor == nil || actor.principal != principal {
		return out
	}
	out.actor = actor
	actor.pruneScopesLocked(now)
	for key, scope := range actor.scopes {
		if filter.matches(key) {
			if out.passive == nil {
				out.passive = make(map[*observedSearchScope]observedSearchAdmission)
			}
			out.passive[scope] = 0
		}
	}
	if actor.inventoryEnabled && st.inventory != nil {
		out.disk = st.inventory
		for key, scope := range actor.inventoryScopes {
			if filter.matches(key) {
				if out.inventory == nil {
					out.inventory = make(map[uint64]observedSearchInventoryCandidate)
				}
				var entry observedSearchInventoryCandidate
				entry.scope = scope
				out.inventory[scope.id] = entry
			}
		}
	}
	return out
}

func (s *ObservedResourceSearch) searchScopeAdmission(ctx context.Context, key observedSearchScopeKey, allowed observedSearchAdmission) observedSearchAdmission {
	if s.allowSearchScope(ctx, key) {
		return allowed
	}
	return observedSearchDenied
}

func (snap *observedSearchCandidates) authorize(ctx context.Context, s *ObservedResourceSearch) {
	for scope := range snap.passive {
		if ctx.Err() != nil {
			return
		}
		snap.passive[scope] = s.searchScopeAdmission(ctx, scope.key, observedSearchAllowed)
	}
	for id, entry := range snap.inventory {
		if ctx.Err() != nil {
			return
		}
		entry.admission = s.searchScopeAdmission(ctx, entry.scope.key, observedSearchAllowed)
		snap.inventory[id] = entry
	}
}

func (snap *observedSearchCandidates) authorizeDelivery(ctx context.Context, s *ObservedResourceSearch, passive []observedSearchPassiveHit, inventory []namesearch.DiskMatch) {
	for _, hit := range passive {
		if ctx.Err() != nil {
			return
		}
		if snap.passive[hit.scope] == observedSearchAllowed {
			snap.passive[hit.scope] = s.searchScopeAdmission(ctx, hit.scope.key, observedSearchConfirmed)
		}
	}
	for _, hit := range inventory {
		if ctx.Err() != nil {
			return
		}
		entry := snap.inventory[hit.Partition]
		if entry.admission == observedSearchAllowed {
			entry.admission = s.searchScopeAdmission(ctx, entry.scope.key, observedSearchConfirmed)
			snap.inventory[hit.Partition] = entry
		}
	}
}

// Called under pluginsMu and the search store lock. A denial for a retired
// descriptor must not retire a newly acquired descriptor for the same scope.
func (snap *observedSearchCandidates) filterLocked(c *controller, now time.Time) {
	st := &c.searchObservations
	for scope, admission := range snap.passive {
		switch {
		case snap.actor.scopes[scope.key] != scope || !c.observedSearchScopeCurrentLocked(scope.key):
			delete(snap.passive, scope)
		case admission == observedSearchDenied:
			st.dropScopeLocked(snap.actor, scope)
			delete(snap.passive, scope)
		}
	}
	for id, entry := range snap.inventory {
		scope := entry.scope
		expired := !now.Before(scope.deadline)
		if expired && (entry.admission == observedSearchAllowed || entry.admission == observedSearchConfirmed) {
			snap.coverageExpired = true
		}
		switch {
		case expired || snap.disk != st.inventory || !st.inventoryScopeCurrentLocked(snap.actor, scope) || !c.observedSearchScopeCurrentLocked(scope.key):
			delete(snap.inventory, id)
		case entry.admission == observedSearchDenied:
			st.revokeInventoryScopeLocked(snap.actor, scope.key)
			delete(snap.inventory, id)
		}
	}
}

func (s *ObservedResourceSearch) rankPassive(ctx context.Context, snap *observedSearchCandidates, scope ObservedResourceScope, query string, limit int, out *ObservedResourceSearchResult) (namesearch.Query, []observedSearchPassiveHit, bool) {
	c := s.ctrl
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	st := &c.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	actor := snap.actor
	now := time.Now()
	st.pruneLocked(now)
	var q namesearch.Query
	if ctx.Err() != nil || st.actors[actor.principal.Owner()] != actor {
		return q, nil, false
	}
	snap.filterLocked(c, now)
	// A same-handle refresh cannot change rank inputs: the name and scope
	// come from the canonical identity and kind metadata from the descriptor.
	// Only destructive changes require an invalidation fence.
	for id, entry := range snap.inventory {
		entry.revision, entry.proofRevision = entry.scope.revision, entry.scope.proofRevision
		entry.pending = entry.scope.pending
		// Counts read during ranking must use this proof's coverage
		// baseline, not a newer acknowledgement at delivery.
		if latest := entry.scope.latest; latest != nil && latest.complete && !latest.partial {
			entry.expectedRetained = latest.partitionRetained
		} else {
			entry.coverageLimited = true
		}
		snap.inventory[id] = entry
	}
	snap.captureDiskRejectionsLocked(st)
	q = scope.query(query, limit, snap)
	if len(snap.passive) == 0 {
		return q, nil, true
	}
	q.Allow = func(handle string) bool {
		row := actor.byHandle[handle]
		return snap.passive[row.scope] == observedSearchAllowed && (scope.ID == "" || row.reference.Address.ID == scope.ID)
	}
	result := actor.index.SearchContext(ctx, q)
	q.Allow = nil
	out.Incomplete = result.Limited
	out.NameWordCount = result.NameWordCount
	if len(result.Hits) == 0 {
		return q, nil, true
	}
	hits := make([]observedSearchPassiveHit, len(result.Hits))
	for i, hit := range result.Hits {
		hits[i] = observedSearchPassiveHit{rank: hit, scope: actor.byHandle[hit.ID].scope}
	}
	return q, hits, true
}

func (snap *observedSearchCandidates) captureDiskRejectionsLocked(st *observedSearchStore) {
	for proof := range st.inventoryRejections {
		entry, eligible := snap.inventory[proof.partition]
		if !eligible {
			continue
		}
		entry.coverageLimited = true
		snap.inventory[proof.partition] = entry
		if proof.throughRun != 0 {
			if snap.removals == nil {
				snap.removals = make(map[observedDiskIdentity]uint64)
			}
			key := proof.observedDiskIdentity
			snap.removals[key] = max(snap.removals[key], proof.throughRun)
		} else {
			if snap.rejections == nil {
				snap.rejections = make(map[observedDiskProof]struct{})
			}
			snap.rejections[proof] = struct{}{}
		}
	}
	st.visitInventoryDeletionsLocked(func(partition uint64, address string, deletion inventoryMemberDeletion) {
		entry, eligible := snap.inventory[partition]
		if !eligible {
			return
		}
		if entry.deletions == nil {
			entry.deletions = make(inventoryMemberDeletions)
		}
		entry.deletions[address] = append(entry.deletions[address], deletion)
		entry.coverageLimited = true
		snap.inventory[partition] = entry
	})
}

func (snap *observedSearchCandidates) rankInventory(ctx context.Context, q namesearch.Query, exactID string, out *ObservedResourceSearchResult) ([]namesearch.DiskMatch, bool) {
	if len(snap.inventory) == 0 {
		return nil, false
	}
	partitions := make([]namesearch.DiskSearchPartition, 0, len(snap.inventory))
	for id, entry := range snap.inventory {
		key := entry.scope.key
		partitions = append(partitions, namesearch.DiskSearchPartition{
			ID: id, Route: namesearch.HostContext{Plugin: key.pluginID, Connection: key.connectionID, Scope: ""}, NavigationKind: entry.scope.navigationKind,
		})
	}
	slices.SortFunc(partitions, func(a, b namesearch.DiskSearchPartition) int { return cmp.Compare(a.ID, b.ID) })
	var provisional bool
	allow := func(partition uint64, row namesearch.DiskRow) bool {
		entry := snap.inventory[partition]
		incarnation, replacing := entry.pending[row.Identity]
		if row.Revision > entry.proofRevision || replacing && incarnation != row.Incarnation {
			// A page can reach disk before its owner and route fences have
			// acknowledged it. That page is not evidence yet.
			provisional = true
			return false
		}
		if entry.deletions.rejects(&row) {
			return false
		}
		if len(snap.removals) != 0 && row.Run <= snap.removals[observedDiskIdentity{partition: partition, address: row.Identity, incarnation: row.Incarnation}] {
			return false
		}
		_, pending := snap.rejections[diskReceiptProof(partition, row.Document.ID, row.Revision)]
		return !pending
	}
	options := namesearch.DiskSearchOptions{Partitions: partitions, ExactName: exactID, Allow: allow}
	var result namesearch.DiskResult
	err := snap.disk.View(ctx, func(read *namesearch.DiskRead) error {
		var err error
		result, err = read.Search(ctx, q, options)
		if err != nil {
			return err
		}
		return snap.readInventoryCoverage(ctx, read)
	})
	if err != nil {
		out.Incomplete = true
		return nil, false
	}
	out.NameWordCount = result.NameWordCount
	out.Incomplete = out.Incomplete || result.Limited || provisional
	return result.Hits, true
}

func (snap *observedSearchCandidates) readInventoryCoverage(ctx context.Context, read *namesearch.DiskRead) error {
	for id, entry := range snap.inventory {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.coverageLimited || entry.expectedRetained == 0 {
			continue
		}
		retained, err := read.Coverage(id, 0)
		if err != nil {
			return err
		}
		if retained < entry.expectedRetained {
			entry.coverageLimited = true
			snap.inventory[id] = entry
		}
	}
	snap.coverageRead = true
	return nil
}

func inventoryObservedHit(scope *inventorySearchScope, row *namesearch.DiskRow, tier string) ObservedResourceHit {
	key := scope.key
	return ObservedResourceHit{Handle: row.Document.ID, PluginID: key.pluginID, ConnectionID: key.connectionID,
		ResourceKey: key.resourceKey, KindLabel: key.kindName, ID: row.Document.Name,
		ScopeValue: row.Document.Namespace, Name: row.Document.Name, AddressKey: row.Identity, Tier: tier}
}

func inventoryContradictedLocked(actor *observedSearchActor, addr observedSearchAddress, incarnation string) bool {
	row := actor.byAddress[addr]
	return row != nil && row.reference.Incarnation != nil && *row.reference.Incarnation != incarnation
}

func compareObservedSearchRank(a, b namesearch.Hit) int {
	// The last comparator key is a backend-specific opaque handle. A true
	// rank tie at the same canonical address prefers the passive proof.
	a.ID, b.ID = "", ""
	return namesearch.Compare(a, b)
}

func (s *ObservedResourceSearch) deliverSearch(ctx context.Context, snap *observedSearchCandidates, passive []observedSearchPassiveHit, inventory []namesearch.DiskMatch, limit int, out *ObservedResourceSearchResult) {
	c := s.ctrl
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	st := &c.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	actor := snap.actor
	st.pruneLocked(now)
	if ctx.Err() != nil || st.actors[actor.principal.Owner()] != actor {
		return
	}
	snap.filterLocked(c, now)
	out.CoverageLimited = snap.coverageLimitedLocked(st, now)
	out.Incomplete = out.Incomplete || actor.inventoryEnabled && st.inventoryFailure
	snap.mergeLocked(now, passive, inventory, limit, out)
	out.Limited = out.Limited || out.Incomplete || out.CoverageLimited
}

func (snap *observedSearchCandidates) coverageLimitedLocked(st *observedSearchStore, now time.Time) bool {
	actor := snap.actor
	if now.Before(actor.omittedUntil) || actor.inventoryEnabled &&
		(actor.inventoryBatchLimited || now.Before(actor.inventoryLimitedUntil) || st.inventoryFailure || snap.coverageExpired) {
		return true
	}
	for scope := range snap.passive {
		if scope.limited(now) {
			return true
		}
	}
	for proof := range st.inventoryRejections {
		if _, eligible := snap.inventory[proof.partition]; eligible {
			return true
		}
	}
	if snap.coverageRead {
		for _, entry := range snap.inventory {
			if entry.coverageLimited {
				return true
			}
		}
	}
	return false
}

func (snap *observedSearchCandidates) mergeLocked(now time.Time, passive []observedSearchPassiveHit, inventory []namesearch.DiskMatch, limit int, out *ObservedResourceSearchResult) {
	// Each backend supplied its own distinct top limit+1. A hit outside
	// that frontier already has limit+1 distinct addresses ranked ahead of
	// it, so it cannot enter the union's top limit+1.
	var seen map[observedSearchAddress]struct{}
	if len(passive) != 0 && len(inventory) != 0 {
		seen = make(map[observedSearchAddress]struct{}, limit)
	}
	for len(passive) != 0 || len(inventory) != 0 {
		var hit ObservedResourceHit
		var addr observedSearchAddress
		var current bool
		if len(inventory) == 0 || len(passive) != 0 && compareObservedSearchRank(passive[0].rank, inventory[0].Hit) <= 0 {
			hit, addr, current = snap.passiveHitLocked(passive[0])
			passive = passive[1:]
		} else {
			hit, addr, current = snap.inventoryHitLocked(&inventory[0], now)
			inventory = inventory[1:]
		}
		if !current {
			out.Incomplete = true
			continue
		}
		if _, duplicate := seen[addr]; duplicate {
			continue
		}
		if len(out.Hits) == limit {
			out.Limited = true
			break
		}
		if len(out.Hits) == 0 {
			out.Hits = make([]ObservedResourceHit, 0, min(limit, 1+len(passive)+len(inventory)))
		}
		if seen != nil {
			seen[addr] = struct{}{}
		}
		out.Hits = append(out.Hits, hit)
	}
}

func (snap *observedSearchCandidates) passiveHitLocked(candidate observedSearchPassiveHit) (ObservedResourceHit, observedSearchAddress, bool) {
	row := snap.actor.byHandle[candidate.rank.ID]
	if row == nil || row.scope != candidate.scope || snap.passive[candidate.scope] != observedSearchConfirmed {
		var noHit ObservedResourceHit
		var noAddress observedSearchAddress
		return noHit, noAddress, false
	}
	return row.hit(string(candidate.rank.Tier)), row.address, true
}

func (snap *observedSearchCandidates) inventoryHitLocked(candidate *namesearch.DiskMatch, now time.Time) (ObservedResourceHit, observedSearchAddress, bool) {
	var noHit ObservedResourceHit
	var noAddress observedSearchAddress
	entry := snap.inventory[candidate.Partition]
	if entry.admission != observedSearchConfirmed || entry.revision != entry.scope.revision || !now.Before(candidate.Evidence.ExpiresAt) ||
		entry.scope.pendingReplacementLocked(candidate.Evidence.Identity, candidate.Evidence.Incarnation) {
		return noHit, noAddress, false
	}
	key := entry.scope.key
	addr := observedSearchAddress{pluginID: key.pluginID, connectionID: key.connectionID, addressKey: candidate.Evidence.Identity}
	if inventoryContradictedLocked(snap.actor, addr, candidate.Evidence.Incarnation) {
		return noHit, noAddress, false
	}
	return inventoryObservedHit(entry.scope, &candidate.Evidence, string(candidate.Hit.Tier)), addr, true
}
