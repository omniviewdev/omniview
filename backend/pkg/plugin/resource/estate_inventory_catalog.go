package resource

import (
	"context"
	"crypto/sha256"
	"time"
)

// Catalog checks share ordinary lane pacing and worker limits, but do not wait
// for a scan to exhaust. Providers may throttle the underlying rediscovery.
const estateInventoryCatalogInterval = 15 * time.Second

// Account for paced probe slots during a cursor chain without extending its
// budget for slow provider replies. One initial probe may already be due.
func estateInventoryPacedScan(pages int, pace time.Duration) time.Duration {
	pageTime := time.Duration(pages) * pace
	probes := int64(pageTime/(estateInventoryCatalogInterval-pace)) + 1
	return pageTime + time.Duration(probes*pace.Nanoseconds())
}

type estateInventoryCatalogMark struct {
	stamp         observedSearchCatalog
	digest        [sha256.Size]byte
	types         int
	fingerprinted bool
}

type estateInventoryCatalogLifecycle struct {
	mark            estateInventoryCatalogMark
	checkAt         time.Time
	changed, queued uint64
	checkOnly       bool
}

type estateInventoryCatalogRefresh struct {
	admission catalogAdmission
	after     time.Time
}

// claimCatalogRefresh is called only after both inventory and catalog admission.
// Windows still read their own catalog, but just one asks the provider to
// rediscover per route and source epoch in each interval.
func (s *EstateInventory) claimCatalogRefresh(ctx context.Context, batch *estateInventoryBatch) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lane := batch.lane
	if ctx.Err() != nil || lane.stopped || lane.batches[batch.window.principal.Owner()] != batch {
		return false
	}
	now := time.Now()
	batch.catalog.checkAt = now.Add(estateInventoryCatalogInterval)
	if lane.catalogRefresh.admission != batch.admission {
		// Start already acquired the catalog. Do not compete with first use
		// by triggering another underlying discovery during initial planning.
		lane.catalogRefresh = estateInventoryCatalogRefresh{admission: batch.admission, after: batch.catalog.checkAt}
		return false
	}
	if lane.catalogRefresh.after.After(now) || s.ctrl.calls.busy(lane.key.pluginID) {
		return false
	}
	lane.catalogRefresh = estateInventoryCatalogRefresh{admission: batch.admission, after: now.Add(estateInventoryCatalogInterval)}
	return true
}

// catalogObserved is called under the native route fence. Only route-wide
// revision changes are broadcast; equal-revision catalogs may differ by owner.
func (s *EstateInventory) catalogObserved(pluginID string, admission catalogAdmission, stamp observedSearchCatalog) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lane := s.lanes[observedSearchRouteKey{pluginID, admission.epoch.Connection}]
	if lane == nil || lane.stopped {
		return
	}
	for _, batch := range lane.batches {
		if batch.admission == admission {
			batch.catalog.changed = stamp.changes
		}
	}
	signalEstateInventory(s.wake)
}

func (batch *estateInventoryBatch) catalogCheckPreservesPlan() bool {
	return batch.catalog.checkOnly && batch.planner.resets == 0 && batch.catalog.changed <= batch.catalog.mark.stamp.changes
}

// Called between jobs in the route lane. A changed catalog supersedes a pending
// page or scan timer; an unchanged periodic check leaves the scan alone.
func (s *EstateInventory) considerCatalogLocked(batch *estateInventoryBatch, now time.Time, pick *estateInventoryPick) {
	catalog := &batch.catalog
	switch {
	case catalog.changed > max(catalog.queued, catalog.mark.stamp.changes):
		catalog.queued = catalog.changed
		batch.refresh = time.Time{}
		s.enqueuePlanLocked(batch, time.Time{})
	case !batch.refresh.IsZero() && !batch.refresh.After(now):
		s.startRefreshLocked(batch)
	case batch.planner.state != estateInventoryPending && !catalog.checkAt.IsZero():
		if catalog.checkAt.After(now) {
			pick.next = earlierEstateInventory(pick.next, catalog.checkAt)
		} else {
			checkOnly := batch.planner.state == estateInventoryIdle
			s.enqueuePlanLocked(batch, time.Time{})
			catalog.checkOnly = checkOnly
		}
	}
}
