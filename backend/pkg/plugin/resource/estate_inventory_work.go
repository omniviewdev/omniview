package resource

import (
	"context"
	"crypto/sha256"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const estateInventoryMaxCursorBytes = 8 << 10

const estateInventoryInternalCode = "INTERNAL"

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
		result.run, result.err = c.beginInventorySearch(ctx, pluginID, resolved.Target, batch.admission, job.scope.stamp, job.scope.kindName, batch.window.epoch)
		if result.err != nil {
			return result
		}
	}
	input := HostEnumerateRequest{TargetID: resolved.TargetID, Request: resourcev2.EnumerateRequest{
		Target: resolved.Target, PageSize: estateInventoryPageSize, Cursor: job.cursor,
	}}
	result.page, result.admission, result.err = c.enumerateInventory(ctx, pluginID, input, result.run)
	if estateInventoryErrorCode(result.err) == scopeCodeResetRequired {
		result.replan = !c.estateInventoryCurrent(batch, job.scope.stamp)
	}
	return result
}

func estateInventoryErrorCode(err error) string {
	code := resourcev2.ErrorCode(err)
	if code == estateInventoryInternalCode {
		return telemetryutil.ErrorClass(err)
	}
	return code
}

func (s *EstateInventory) complete(batch *estateInventoryBatch, job *estateInventoryJob, result estateInventoryResult) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	lane := batch.lane
	lane.active = nil
	lane.ready = now.Add(estateInventoryPace)
	s.running--
	s.changedLocked()
	if batch.ctx.Err() != nil {
		if result.run != nil {
			result.run.Close()
		}
		s.dropLaneLocked(lane)
		return
	}
	if estateInventoryErrorCode(result.err) == scopeCodeConnectionNotStarted {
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
	if result.err != nil {
		s.failScopeLocked(batch, job, result, now)
	} else {
		s.acceptPageLocked(batch, job, result, now)
	}
	s.finishBatchLocked(batch, now)
}

func (s *EstateInventory) parkLaneLocked(lane *estateInventoryLane) {
	lane.stopped = true
	s.saturatedUntil = time.Time{}
	for _, batch := range lane.batches {
		batch.planner.state = estateInventoryPartial
		batch.refresh = time.Time{}
		batch.window.saturatedUntil = time.Time{}
		s.revokeBatchLocked(batch)
		s.ctrl.markEstateInventoryLimited(batch.window.principal, batch.window.epoch)
	}
}

// Drop every inventory proof of the parked/denied batch, including an older
// partition omitted by rotation. Passive and watch evidence live independently.
func (s *EstateInventory) revokeBatchLocked(batch *estateInventoryBatch) {
	for _, job := range batch.jobs {
		job.closeRun()
	}
	w := batch.window
	st := &s.ctrl.searchObservations
	st.mu.Lock()
	defer st.mu.Unlock()
	actor := st.actors[w.principal.Owner()]
	if actor == nil || actor.principal != w.principal || actor.inventoryEpoch != w.epoch || !actor.inventoryEnabled {
		return
	}
	if route := actor.routes[batch.lane.key]; route != nil {
		for row := route.oldest; row != nil; {
			next := row.newer
			if row.inventory != nil {
				st.retireInventoryLocked(row)
			}
			row = next
		}
	}
}

func (s *EstateInventory) finishBatchLocked(batch *estateInventoryBatch, now time.Time) {
	if batch.refresh.IsZero() && batch.planner.state == estateInventoryIdle && !slices.ContainsFunc(batch.jobs, func(j *estateInventoryJob) bool {
		return j.state == estateInventoryPending || j.state == estateInventoryRunning
	}) {
		batch.refresh = now.Add(estateInventoryRefresh)
	}
}

func (s *EstateInventory) completePlanLocked(batch *estateInventoryBatch, result estateInventoryResult, now time.Time) {
	j := &batch.planner
	if result.err == nil {
		s.replaceScopesLocked(batch, result.plan)
		if batch.partitionCursors == nil {
			batch.partitionCursors = result.plan.cursors
		} else {
			maps.Copy(batch.partitionCursors, result.plan.cursors)
		}
		j.state = estateInventoryIdle
		if len(batch.jobs) == 0 {
			batch.refresh = now.Add(estateInventoryRefresh)
		}
		return
	}
	code := estateInventoryErrorCode(result.err)
	if code == scopeCodeResetRequired && j.resets < estateInventoryRetries {
		j.resets++
		s.counts.Resets++
		s.enqueueLocked(j, now.Add(estateInventoryBackoff<<(j.resets-1)))
		return
	}
	if s.retryLocked(j, now, code) {
		return
	}
	j.state = estateInventoryPartial
	if _, denied := sourceFailureClass(result.err); denied {
		j.state = estateInventoryDenied
		s.revokeBatchLocked(batch)
	}
	if j.state == estateInventoryPartial {
		s.ctrl.markEstateInventoryLimited(batch.window.principal, batch.window.epoch)
	}
	batch.refresh = now.Add(estateInventoryRefresh)
}

func (s *EstateInventory) replaceScopesLocked(batch *estateInventoryBatch, plan estateInventoryPlan) {
	var old map[estateInventoryScopeKey]*estateInventoryJob
	if len(batch.jobs) != 0 {
		old = make(map[estateInventoryScopeKey]*estateInventoryJob, len(batch.jobs))
		for _, j := range batch.jobs {
			j.closeRun()
			old[j.scope.key] = j
		}
	}
	s.scopes -= len(batch.jobs)
	batch.jobs = batch.jobs[:0]
	batch.denied, batch.partial = plan.denied, plan.partial
	for _, scope := range plan.scopes {
		prior := old[scope.key]
		delete(old, scope.key)
		if s.scopes == estateInventoryMaxScopes {
			s.counts.Limited++
			batch.partial++
			continue
		}
		job := new(estateInventoryJob)
		job.scope = scope
		if prior != nil && prior.scope.stamp == scope.stamp {
			job.previous = prior.run
			if job.previous == nil {
				job.previous = prior.previous
			}
			if job.previous != nil && job.previous.ScopeCoverage().Retained != 0 {
				job.refreshLimit = max(prior.lastAdmitted, prior.refreshLimit)
			}
		}
		s.enqueueLocked(job, time.Time{})
		batch.jobs = append(batch.jobs, job)
		s.scopes++
	}
	clear(batch.jobs[len(batch.jobs):cap(batch.jobs)])
	for _, key := range plan.retired {
		if removed := old[key]; removed != nil {
			removed.revoke()
		}
	}
	if batch.partial != 0 {
		s.ctrl.markEstateInventoryLimited(batch.window.principal, batch.window.epoch)
	}
}

func (s *EstateInventory) failScopeLocked(batch *estateInventoryBatch, job *estateInventoryJob, result estateInventoryResult, now time.Time) {
	if _, denied := sourceFailureClass(result.err); denied {
		job.revoke()
		job.state = estateInventoryDenied
		return
	}
	code := estateInventoryErrorCode(result.err)
	if code == scopeCodeResetRequired && s.resetScopeLocked(batch, job, result.replan, now) {
		return
	}
	if s.retryLocked(job, now, code) {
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
	job.closeRun()
	if replan {
		if batch.replans >= estateInventoryRetries {
			return false
		}
		batch.replans++
		s.enqueuePlanLocked(batch, now.Add(estateInventoryBackoff<<(batch.replans-1)))
		return true
	}
	if job.run != nil {
		job.previous = job.run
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
	s.counts.Pages++
	s.counts.Records += result.admission.Admitted + result.admission.Omitted
	s.counts.Omitted += result.admission.Omitted
	job.pages++
	job.position++
	if result.admission.Admitted != 0 {
		job.lastAdmitted = max(job.lastAdmitted, job.position)
	}
	if saturation := result.admission.Saturated; saturation != 0 {
		s.counts.Saturations++
		until := now.Add(estateInventoryRefresh)
		if saturation&inventorySaturatedGlobal != 0 {
			s.saturatedUntil = until
		}
		if saturation&inventorySaturatedActor != 0 {
			batch.window.saturatedUntil = until
		}
		s.limitForPressureLocked(batch, job)
		return
	}
	if result.admission.ScopeLimited {
		s.counts.Limited++
		job.finish(estateInventoryPartial)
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

func (j *estateInventoryJob) revoke() {
	if j.run != nil {
		j.run.Revoke()
	} else if j.previous != nil {
		j.previous.Revoke()
	}
}

func (j *estateInventoryJob) finish(state estateInventoryState) {
	if state == estateInventoryPartial && j.run != nil {
		j.run.MarkLimited()
	}
	j.closeRun()
	j.state, j.cursor, j.seen = state, nil, nil
}
