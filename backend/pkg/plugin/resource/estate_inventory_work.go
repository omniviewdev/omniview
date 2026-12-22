package resource

import (
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const estateInventoryMaxCursorBytes = 8 << 10

const estateInventoryInternalCode = "INTERNAL"
const estateInventoryTimeoutCode = "TIMEOUT"

type estateInventoryResult struct {
	plan      estateInventoryPlan
	page      SourcePageMetadata
	admission inventoryPageAdmission
	run       *inventorySearchRun
	replan    bool
	err       error
}

func (s *EstateInventory) work(batch *estateInventoryBatch, job *estateInventoryJob) {
	ctx, cancel := context.WithTimeout(batch.ctx, estateInventoryTimeout)
	var result estateInventoryResult
	if job == &batch.planner {
		result.plan, result.err = s.ctrl.planEstateInventory(ctx, batch)
	} else {
		result = s.acquirePage(ctx, batch, job)
	}
	cancel()
	s.complete(batch, job, result)
	signalEstateInventory(s.wake)
}

func (s *EstateInventory) acquirePage(ctx context.Context, batch *estateInventoryBatch, job *estateInventoryJob) estateInventoryResult {
	c, pluginID := s.ctrl, batch.lane.key.pluginID
	var result estateInventoryResult
	result.run = job.run
	if !c.estateInventoryCurrent(batch, job.scope.stamp) {
		result.err, result.replan = errEstateInventoryReset, true
		return result
	}
	resolved := job.scope.resolved
	if result.run == nil {
		result.run, result.err = c.beginInventorySearch(ctx, pluginID, resolved.Target, batch.admission, job.scope.stamp, job.scope.kindName, batch.window.epoch, job.scope.proof, job.scope.shape)
		if result.err != nil {
			return result
		}
		result.run.share, result.run.sharedFloor = batch.share, batch.floor
	}
	input := HostEnumerateRequest{TargetID: resolved.TargetID, Request: resourcev2.EnumerateRequest{
		Target: resolved.Target, PageSize: uint32(s.options.PageSize), Cursor: job.cursor, //nolint:gosec // Options are normalized to the SDK page-size bound.
	}}
	result.run.replayed = false
	result.page, result.admission, result.err = c.enumerateInventory(ctx, pluginID, input, result.run)
	if estateInventoryErrorCode(result.err) == scopeCodeResetRequired {
		result.replan = errors.Is(result.err, errInventoryCatalogChanged) || !c.estateInventoryCurrent(batch, job.scope.stamp)
	}
	return result
}

func estateInventoryErrorCode(err error) string {
	code := resourcev2.ErrorCode(err)
	if code == estateInventoryInternalCode {
		if errors.Is(err, context.DeadlineExceeded) {
			return estateInventoryTimeoutCode
		}
		return telemetryutil.ErrorClass(err)
	}
	return code
}

func (s *EstateInventory) complete(batch *estateInventoryBatch, job *estateInventoryJob, result estateInventoryResult) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	lane := batch.lane
	defer s.quietLaneLocked(lane)
	lane.active = nil
	lane.ready = now.Add(s.options.PagePace)
	s.running--
	s.changedLocked()
	if batch.ctx.Err() != nil {
		if result.run != nil {
			result.run.Close()
		}
		s.dropLaneLocked(lane)
		return
	}
	code := estateInventoryErrorCode(result.err)
	if code == scopeCodeConnectionNotStarted {
		if job.start == lane.start {
			job.run = result.run
			s.parkLaneLocked(lane)
			return
		}
		// A newer successful start supersedes a delayed stopped answer.
		result.err, result.replan = errEstateInventoryReset, true
	}
	if job == &batch.planner {
		s.completePlanLocked(batch, result, now)
		return
	}
	job.run = result.run
	// All partitions and windows share one in-flight job per route. Use the
	// next queued read as the probe, without holding a worker while waiting.
	// Catalog checks can succeed even when enumeration cannot.
	if job.start == lane.start && job.run != nil && !job.run.replayed {
		switch {
		case result.err == nil:
			lane.backoff = 0
		case sourceTransientError(code) && !errors.Is(result.err, errInventoryStorage):
			lane.backoff = min(estateInventoryMaxBackoff, max(estateInventoryBackoff, lane.backoff<<1))
			lane.ready = now.Add(max(s.options.PagePace, lane.backoff))
		}
	}
	if result.err != nil {
		s.failScopeLocked(batch, job, result, now)
	} else {
		s.acceptPageLocked(batch, job, result, now)
	}
	s.finishBatchLocked(batch, now)
}

func (s *EstateInventory) parkLaneLocked(lane *estateInventoryLane) {
	lane.stopped = true
	lane.share.reset()
	s.saturatedUntil = time.Time{}
	var turn estateInventoryTypeTurn
	var cold estateInventoryColdCoverage
	var mark estateInventoryCatalogMark
	for _, batch := range lane.batches {
		batch.window.saturatedUntil = time.Time{}
		batch.planner.state = estateInventoryPartial
		batch.refresh = time.Time{}
		batch.typeTurn = turn
		batch.cold = cold
		batch.catalog.mark = mark
		s.revokeBatchLocked(batch)
		s.ctrl.markEstateInventoryLimited(batch.window.principal, batch.window.epoch)
	}
}

// Drop every inventory proof of the parked/denied batch, including an older
// partition omitted by rotation. Passive and watch evidence live independently.
func (s *EstateInventory) revokeBatchLocked(batch *estateInventoryBatch) {
	s.dropBatchScopesLocked(batch, nil)
}

func (s *EstateInventory) dropBatchScopesLocked(batch *estateInventoryBatch, selected func(*inventorySearchScope) bool) {
	w := batch.window
	st := &s.ctrl.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	actor := st.actors[w.principal.Owner()]
	if actor == nil || actor.principal != w.principal || actor.inventoryEpoch != w.epoch || !actor.inventoryEnabled {
		return
	}
	st.dropInventoryScopesLocked(actor, func(scope *inventorySearchScope) bool {
		return scope.key.routeKey() == batch.lane.key && (selected == nil || selected(scope))
	})
}

func (s *EstateInventory) finishBatchLocked(batch *estateInventoryBatch, now time.Time) {
	if batch.refresh.IsZero() && batch.planner.state == estateInventoryIdle && !batch.hasScopeWork() {
		pressured := s.pressureUntilLocked(batch.window).After(now)
		continuing := batch.typeTurn.remaining != 0 || batch.cold.pending()
		batch.timedRefresh = !pressured && !continuing
		if continuing && !pressured {
			batch.refresh = now
		} else {
			batch.refresh = now.Add(estateInventoryRefresh)
		}
	}
}

func (s *EstateInventory) completePlanLocked(batch *estateInventoryBatch, result estateInventoryResult, now time.Time) {
	j := &batch.planner
	if result.err == nil && result.plan.catalog.stamp.changes < batch.catalog.changed {
		result.err = errEstateInventoryReset
	}
	if result.err == nil {
		if result.plan.recheck {
			s.reconcilePlanLocked(batch, &result.plan, now)
		} else if !result.plan.unchanged {
			s.installPlanLocked(batch, &result.plan)
		}
		j.state = estateInventoryIdle
		s.finishBatchLocked(batch, now)
		return
	}
	code := estateInventoryErrorCode(result.err)
	if code == scopeCodeResetRequired && j.resets < estateInventoryRetries {
		j.resets++
		s.counts.Resets++
		s.enqueueLocked(j, now.Add(estateInventoryBackoff<<(j.resets-1)))
		return
	}
	if !errors.Is(result.err, errInventoryStorage) {
		if s.retryLocked(j, now, code) {
			return
		}
		if sourceTransientError(code) && batch.catalogCheckPreservesPlan() {
			// Retry at the next catalog interval without replacing the scan.
			batch.catalog.checkAt = now.Add(estateInventoryCatalogInterval)
			j.state = estateInventoryIdle
			s.finishBatchLocked(batch, now)
			return
		}
	}
	j.state = estateInventoryPartial
	if _, denied := sourceFailureClass(result.err); denied {
		j.state = estateInventoryDenied
		var mark estateInventoryCatalogMark
		batch.catalog.mark = mark
		s.revokeBatchLocked(batch)
	}
	if j.state == estateInventoryPartial {
		s.ctrl.markEstateInventoryLimited(batch.window.principal, batch.window.epoch)
	}
	batch.refresh, batch.timedRefresh = now.Add(estateInventoryRefresh), false
}

func (s *EstateInventory) reconcilePlanLocked(batch *estateInventoryBatch, plan *estateInventoryPlan, now time.Time) {
	s.retirePlanScopesLocked(batch, plan.retired)
	if len(plan.invalidJobs) == 0 {
		return
	}
	batch.jobs = slices.DeleteFunc(batch.jobs, func(job *estateInventoryJob) bool {
		if !slices.Contains(plan.invalidJobs, job) {
			return false
		}
		job.closeRun()
		return true
	})
	s.scopes -= len(plan.invalidJobs)
	batch.window.scopes -= len(plan.invalidJobs)
	batch.denied += plan.denied
	if partial := len(plan.invalidJobs) - plan.denied; partial != 0 {
		batch.partial += partial
		s.ctrl.markEstateInventoryLimited(batch.window.principal, batch.window.epoch)
	}
	if !batch.hasScopeWork() {
		batch.refresh, batch.timedRefresh = now, false
	}
}

func (s *EstateInventory) retirePlanScopesLocked(batch *estateInventoryBatch, retired map[*inventorySearchScope]struct{}) {
	if len(retired) != 0 {
		s.dropBatchScopesLocked(batch, func(scope *inventorySearchScope) bool {
			_, drop := retired[scope]
			return drop
		})
	}
}

func (s *EstateInventory) installPlanLocked(batch *estateInventoryBatch, plan *estateInventoryPlan) {
	previous := batch.catalog.mark
	changed := previous != plan.catalog
	if changed && previous.stamp == plan.catalog.stamp && plan.catalog.fingerprinted {
		// Equal revisions do not attest to this owner's descriptor shape.
		s.revokeBatchLocked(batch)
		plan.retired = nil
	}
	if !changed && (batch.typeTurn.remaining != 0 || batch.cold.pending()) {
		plan.partial += batch.partial
		plan.denied += batch.denied
		for _, prior := range batch.jobs {
			switch prior.state {
			case estateInventoryDenied:
				plan.denied++
			case estateInventoryPartial:
				plan.partial++
			case estateInventoryIdle, estateInventoryPending, estateInventoryRunning, estateInventoryExhausted:
			}
		}
	}
	s.replaceScopesLocked(batch, *plan)
	batch.catalog.mark = plan.catalog
	batch.refresh = time.Time{}
	if changed {
		batch.replans = 0
	}
	batch.typeTurn = plan.typeTurn
	batch.cold = plan.cold
	for _, kind := range plan.refused {
		s.narrowLocked(batch, kind)
	}
	for _, kind := range plan.retiredCursors {
		delete(batch.partitionCursors, kind)
	}
	if batch.partitionCursors == nil {
		batch.partitionCursors = plan.cursors
	} else {
		maps.Copy(batch.partitionCursors, plan.cursors)
	}
}

func (s *EstateInventory) replaceScopesLocked(batch *estateInventoryBatch, plan estateInventoryPlan) {
	s.retirePlanScopesLocked(batch, plan.retired)
	var old map[estateInventoryScopeKey]*estateInventoryJob
	if len(batch.jobs) != 0 {
		old = make(map[estateInventoryScopeKey]*estateInventoryJob, len(batch.jobs))
		for _, j := range batch.jobs {
			j.closeRun()
			old[j.scope.key] = j
		}
	}
	s.scopes -= len(batch.jobs)
	batch.window.scopes -= len(batch.jobs)
	batch.jobs = batch.jobs[:0]
	batch.denied, batch.partial = plan.denied, plan.partial
	for _, scope := range plan.scopes {
		prior := old[scope.key]
		if s.scopes == estateInventoryMaxScopes || batch.window.scopes == estateInventoryMaxOwnerScopes {
			s.counts.Limited++
			batch.partial++
			continue
		}
		job := new(estateInventoryJob)
		job.scope = scope
		if prior != nil && prior.scope.stamp == scope.stamp && slices.Equal(prior.scope.shape.identities, scope.shape.identities) {
			job.refreshLimit = max(prior.lastAdmitted, prior.refreshLimit)
		}
		s.enqueueLocked(job, time.Time{})
		batch.jobs = append(batch.jobs, job)
		s.scopes++
		batch.window.scopes++
	}
	clear(batch.jobs[len(batch.jobs):cap(batch.jobs)])
	if batch.partial != 0 {
		s.ctrl.markEstateInventoryLimited(batch.window.principal, batch.window.epoch)
	}
}

func (s *EstateInventory) failScopeLocked(batch *estateInventoryBatch, job *estateInventoryJob, result estateInventoryResult, now time.Time) {
	code := estateInventoryErrorCode(result.err)
	_, denied := sourceFailureClass(result.err)
	narrow := job.scope.whole && (denied || code == scopeCodeUnsupported || code == scopeCodeInvalidRequest)
	if denied || narrow {
		s.dropBatchScopesLocked(batch, func(scope *inventorySearchScope) bool { return scope.planKey() == job.scope.key })
		job.state = estateInventoryDenied
		if narrow {
			s.narrowLocked(batch, job.scope.key.typ)
			job.state = estateInventoryIdle
		}
		return
	}
	if errors.Is(result.err, errInventoryOwnerLimit) {
		s.noteDiskPressureLocked(batch, job, true, now)
		return
	}
	if errors.Is(result.err, errInventoryCatalogChanged) {
		// The route plan no longer describes this principal's catalog, even
		// though the provider presented the same revision.
		s.revokeBatchLocked(batch)
	}
	if code == scopeCodeResetRequired && s.resetScopeLocked(batch, job, result.replan, now) {
		return
	}
	if errors.Is(result.err, errInventoryScopeLimit) || errors.Is(result.err, errInventoryScanDeadline) {
		s.counts.Limited++
	} else if !errors.Is(result.err, errInventoryStorage) && s.retryLocked(job, now, code) {
		return
	}
	if job.run == nil {
		s.ctrl.markEstateInventoryLimited(batch.window.principal, batch.window.epoch)
	}
	job.finish(estateInventoryPartial)
}

func (s *EstateInventory) resetScopeLocked(batch *estateInventoryBatch, job *estateInventoryJob, replan bool, now time.Time) bool {
	if job.resets >= estateInventoryRetries {
		return false
	}
	job.resets++
	s.counts.Resets++
	// What the provider answered before it reset the cursor is not read again for this window's next scan.
	batch.floor = batch.lane.share.mark()
	job.closeRun()
	if replan {
		if batch.replans >= estateInventoryRetries {
			return false
		}
		batch.replans++
		batch.typeTurn.remaining = 0
		s.enqueuePlanLocked(batch, now.Add(estateInventoryBackoff<<(batch.replans-1)))
		return true
	}
	job.run, job.cursor, job.seen = nil, nil, nil
	job.position = 0
	job.incomplete = false
	s.enqueueLocked(job, now.Add(estateInventoryBackoff<<(job.resets-1)))
	return true
}

func (s *EstateInventory) retryLocked(job *estateInventoryJob, now time.Time, code string) bool {
	if !sourceTransientError(code) || job.retries >= estateInventoryRetries {
		return false
	}
	job.retries++
	s.counts.Retries++
	s.enqueueLocked(job, now.Add(estateInventoryBackoff<<(job.retries-1)))
	return true
}

func (s *EstateInventory) acceptPageLocked(batch *estateInventoryBatch, job *estateInventoryJob, result estateInventoryResult, now time.Time) {
	job.pages++
	job.position++
	if result.admission.Admitted != 0 {
		job.lastAdmitted = max(job.lastAdmitted, job.position)
	}
	if result.admission.Saturated {
		s.noteDiskPressureLocked(batch, job, result.admission.OwnerQuota, now)
		return
	}
	job.incomplete = job.incomplete || result.admission.Omitted != 0 || result.page.Coverage.Kind != readCoverageComplete
	if result.page.NextCursor == nil {
		state := estateInventoryExhausted
		if job.incomplete {
			state = estateInventoryPartial
		}
		job.finish(state)
		return
	}
	next := *result.page.NextCursor
	if job.pages == estateInventoryMaxPages || len(next) > estateInventoryMaxCursorBytes {
		s.counts.Limited++
		job.finish(estateInventoryPartial)
		return
	}
	digest := sha256.Sum256([]byte(next))
	if slices.Contains(job.seen, digest) {
		s.counts.Limited++
		job.finish(estateInventoryPartial)
		return
	}
	job.seen = append(job.seen, digest)
	job.cursor = new(strings.Clone(next))
	s.enqueueLocked(job, now)
}

func (j *estateInventoryJob) closeRun() {
	if j.run != nil {
		j.run.Close()
	}
}

func (j *estateInventoryJob) finish(state estateInventoryState) {
	if state == estateInventoryPartial && j.run != nil {
		j.run.MarkLimited()
	}
	j.closeRun()
	j.state, j.cursor, j.seen = state, nil, nil
}
