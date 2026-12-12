package resource

import (
	"context"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
)

const (
	estateInventoryReportTimeout  = 250 * time.Millisecond
	estateInventoryReportAttempts = 2
)

type estateInventoryReportScope struct {
	id, revision uint64
	provisional  []namesearch.DiskRow
	rejected     estateInventoryReportRejections
}

type estateInventoryReportRejections struct {
	proofs    []observedDiskProof
	deletions inventoryMemberDeletions
}

type estateInventoryReportRun struct {
	partition, run uint64
	expected       int
}

type estateInventoryReportSnapshot struct {
	report     EstateInventoryReport
	disk       *namesearch.DiskStore
	version    uint64
	partitions []estateInventoryReportScope
	completed  []estateInventoryReportRun
	rejections map[uint64]estateInventoryReportRejections
}

// Report reads scan coverage and counts retained inventory across the active
// windows. It does not acquire or re-authorize a provider route.
func (s *EstateInventory) Report() EstateInventoryReport {
	snapshot := s.captureReport()
	if snapshot.disk == nil {
		return snapshot.report
	}
	ctx, cancel := context.WithTimeout(context.Background(), estateInventoryReportTimeout)
	defer cancel()
	for attempt := range estateInventoryReportAttempts {
		if attempt != 0 {
			snapshot = s.captureReport()
			if snapshot.disk == nil {
				return snapshot.report
			}
		}
		r, err := snapshot.read(ctx)
		if err != nil {
			break
		}
		if s.reportCurrent(&snapshot) {
			return r
		}
	}
	// An unavailable or superseded snapshot cannot certify retention.
	r := snapshot.report
	r.Partial += r.Exhausted
	r.Exhausted = 0
	return r
}

func (s *EstateInventory) captureReport() estateInventoryReportSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := &s.ctrl.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	var snapshot estateInventoryReportSnapshot
	r := &snapshot.report
	*r = s.counts
	r.Enabled = s.policy != nil && !s.closed && st.inventoryReadyLocked()
	r.Pages, r.Records, r.Omitted = st.inventoryPages, st.inventoryRecords, st.inventoryOmitted
	r.Windows, r.Running = len(s.windows), s.running
	if r.Enabled && r.Windows != 0 {
		snapshot.disk, snapshot.version = st.inventory, st.inventoryReportVersion
		for _, w := range s.windows {
			r.Partial += w.omittedBatches
		}
		snapshot.captureRejectionsLocked(st)
		snapshot.partitions = s.reportPartitionsLocked(st, time.Now(), snapshot.rejections)
	}
	for _, lane := range s.lanes {
		if len(lane.batches) != 0 {
			r.Routes++
		}
		for _, batch := range lane.batches {
			snapshot.addBatchLocked(st, batch)
		}
	}
	return snapshot
}

func (snapshot *estateInventoryReportSnapshot) captureRejectionsLocked(st *observedSearchStore) {
	if len(st.inventoryRejections) != 0 {
		snapshot.rejections = make(map[uint64]estateInventoryReportRejections)
	}
	for proof := range st.inventoryRejections {
		rejected := snapshot.rejections[proof.partition]
		rejected.proofs = append(rejected.proofs, proof)
		snapshot.rejections[proof.partition] = rejected
	}
	st.visitInventoryDeletionsLocked(func(partition uint64, address string, deletion inventoryMemberDeletion) {
		if snapshot.rejections == nil {
			snapshot.rejections = make(map[uint64]estateInventoryReportRejections)
		}
		rejected := snapshot.rejections[partition]
		if rejected.deletions == nil {
			rejected.deletions = make(inventoryMemberDeletions)
		}
		rejected.deletions[address] = append(rejected.deletions[address], deletion)
		snapshot.rejections[partition] = rejected
	})
}

func (s *EstateInventory) reportPartitionsLocked(st *observedSearchStore, now time.Time, rejections map[uint64]estateInventoryReportRejections) []estateInventoryReportScope {
	var partitions []estateInventoryReportScope
	for owner, window := range s.windows {
		actor := st.actors[owner]
		if actor == nil || actor.principal != window.principal || actor.inventoryEpoch != window.epoch || !actor.inventoryEnabled {
			continue
		}
		for _, scope := range actor.inventoryScopes {
			if scope.disk == st.inventory && now.Before(scope.deadline) {
				partitions = append(partitions, estateInventoryReportScope{
					id: scope.id, revision: scope.proofRevision, provisional: scope.provisional, rejected: rejections[scope.id],
				})
			}
		}
	}
	return partitions
}

func (snapshot *estateInventoryReportSnapshot) addBatchLocked(st *observedSearchStore, batch *estateInventoryBatch) {
	r := &snapshot.report
	if batch.planner.state != estateInventoryIdle {
		r.add(batch.planner.state, false)
		return
	}
	r.Partial += batch.partial
	r.Denied += batch.denied
	for _, job := range batch.jobs {
		if job.state != estateInventoryExhausted {
			r.add(job.state, false)
			continue
		}
		run := job.run
		partial := snapshot.disk == nil || run == nil || run.partial || !st.inventoryScopeCurrentLocked(run.actor, run.scope)
		if !partial {
			_, partial = snapshot.rejections[run.scope.id]
		}
		r.add(job.state, partial)
		if !partial && run.retained != 0 {
			snapshot.completed = append(snapshot.completed, estateInventoryReportRun{partition: run.scope.id, run: run.id, expected: run.retained})
		}
	}
}

func (s *EstateInventory) reportCurrent(snapshot *estateInventoryReportSnapshot) bool {
	st := &s.ctrl.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.inventoryReadyLocked() && st.inventory == snapshot.disk && st.inventoryReportVersion == snapshot.version
}

func (snapshot *estateInventoryReportSnapshot) read(ctx context.Context) (EstateInventoryReport, error) {
	r := snapshot.report
	err := snapshot.disk.View(ctx, func(read *namesearch.DiskRead) error {
		for i := range snapshot.partitions {
			count, err := snapshot.partitions[i].count(read)
			if err != nil {
				return err
			}
			r.Retained += count
		}
		for _, completed := range snapshot.completed {
			count, err := read.Coverage(completed.partition, completed.run)
			if err != nil {
				return err
			}
			if count < completed.expected {
				r.Exhausted--
				r.Partial++
			}
		}
		return nil
	})
	return r, err
}

func (scope *estateInventoryReportScope) count(read *namesearch.DiskRead) (int, error) {
	count, coverageErr := read.Coverage(scope.id, 0)
	if coverageErr != nil {
		return 0, coverageErr
	}
	// The snapshot can cross a write that has not yet been acknowledged.
	// Subtract its rows in the same transaction as the coverage count.
	for i := range scope.provisional {
		proof, found, err := read.Identity(scope.id, scope.provisional[i].Identity)
		if err != nil {
			return 0, err
		}
		if found && proof.Revision > scope.revision {
			count--
		}
	}
	return scope.subtractRejected(read, count)
}

func (scope *estateInventoryReportScope) subtractRejected(read *namesearch.DiskRead, count int) (int, error) {
	var excluded map[string]struct{}
	if len(scope.rejected.proofs)+len(scope.rejected.deletions) > 1 {
		excluded = make(map[string]struct{})
	}
	exclude := func(proof *namesearch.DiskRow) {
		// Provisional proofs were already subtracted. Several rejections
		// can match the same acknowledged receipt.
		if _, duplicate := excluded[proof.Document.ID]; duplicate || proof.Revision > scope.revision {
			return
		}
		if excluded != nil {
			excluded[proof.Document.ID] = struct{}{}
		}
		count--
	}
	for _, rejected := range scope.rejected.proofs {
		proof, found, err := readReportRejectedProof(read, rejected)
		if err != nil {
			return 0, err
		}
		if found {
			exclude(&proof)
		}
	}
	for address := range scope.rejected.deletions {
		proof, found, err := read.Identity(scope.id, address)
		if err != nil {
			return 0, err
		}
		if found && scope.rejected.deletions.rejects(&proof) {
			exclude(&proof)
		}
	}
	return count, nil
}

func readReportRejectedProof(read *namesearch.DiskRead, rejected observedDiskProof) (namesearch.DiskRow, bool, error) {
	if rejected.throughRun == 0 {
		partition, _, proof, found, err := read.Handle(rejected.handle)
		return proof, found && partition == rejected.partition && proof.Revision == rejected.revision, err
	}
	proof, found, err := read.Identity(rejected.partition, rejected.address)
	return proof, found && proof.Incarnation == rejected.incarnation && proof.Run <= rejected.throughRun, err
}
