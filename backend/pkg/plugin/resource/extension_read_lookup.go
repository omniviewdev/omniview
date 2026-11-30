package resource

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extensionread"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A cited object the window does not already observe costs one exact Get through the owner's provider: the same path
// and the same native rights as opening the object. Never a scan of its family, and never a Get for an object the host's
// policy refused. No resource body leaves the check.
//
// A page holds at most maxRelatedRows rows and one more candidate that proves a cut, so a read may owe that many Gets:
// every object of an ordinary read, however many rows cite it, is verified, and an owner that cites more cannot widen the
// bound. The Gets run a few at a time and stop shortly before the read's own deadline, so a slow plugin leaves a partial
// page, never a failed read.
const (
	maxEvidenceLookups    = maxRelatedRows + 1
	evidenceLookupWorkers = 8
	// One Get replies with at most this much, and all the Gets of one read with at most maxEvidenceTotalReplyBytes: a Get
	// reserves its ceiling before it is sent and gives back what it did not use.
	maxEvidenceReplyBytes      = 256 << 10
	maxEvidenceTotalReplyBytes = 8 << 20
	evidenceDeadlineMargin     = 500 * time.Millisecond
)

// lookupJob is one Get a citation still owes. A worker writes only its own job; lookup applies the results after every
// worker is done.
type lookupJob struct {
	entry   *checkedEvidence
	ctx     context.Context // the object's own admitted invocation, its permission already checked
	get     resourcev2.GetRequest
	family  *evidenceFamily
	allowed bool
	limited bool
}

// evidenceReplies is the reply-byte budget of one read.
type evidenceReplies struct {
	mu        sync.Mutex
	remaining int
}

// reserve takes what one Get may reply with, none when the budget is spent.
func (r *evidenceReplies) reserve() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := max(min(maxEvidenceReplyBytes, r.remaining), 0)
	r.remaining -= n
	return n
}

// release gives back the part of a reservation a Get did not use. A reply larger than its reservation, which a transport
// that enforces the ceiling never delivers, takes the difference from the budget.
func (r *evidenceReplies) release(unused int) {
	r.mu.Lock()
	r.remaining += unused
	r.mu.Unlock()
}

// lookup settles the owed Gets, at most evidenceLookupWorkers at a time, and applies what each learned. No lock is held
// while a worker calls the plugin, and no worker outlives the call: the read's lane stays reserved until every Get has
// returned.
func (e *relatedEvidence) lookup(jobs []*lookupJob) {
	if len(jobs) == 0 {
		return
	}
	deadline, bounded := e.ctx.Deadline()
	deadline = deadline.Add(-evidenceDeadlineMargin)
	var next atomic.Int32
	work := func() {
		for {
			i := int(next.Add(1)) - 1
			if i >= len(jobs) {
				return
			}
			e.fetch(jobs[i], deadline, bounded)
		}
	}
	var workers sync.WaitGroup
	for range min(evidenceLookupWorkers, len(jobs)) - 1 {
		workers.Go(work)
	}
	work()
	workers.Wait()
	for _, job := range jobs {
		job.entry.pending, job.entry.allowed = false, job.allowed
		e.limited = e.limited || job.limited
	}
}

// fetch is one Get. Only a refusal by the owner's own rights leaves coverage alone: an inaccessible object cannot change
// the disclosed coverage. Anything that left acquisition unfinished, a deadline, a transport failure, a reply over its
// ceiling or one that is not the object, makes the read partial.
func (e *relatedEvidence) fetch(job *lookupJob, deadline time.Time, bounded bool) {
	ctx := job.ctx
	if bounded {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	limit := 0
	if ctx.Err() == nil {
		limit = e.replies.reserve()
	}
	if limit == 0 {
		job.limited = true // No time or no reply bytes are left.
		return
	}
	used := limit // Until the reply says what it moved, assume all of it.
	defer func() { e.replies.release(limit - used) }()
	session, _ := resourcev2.SessionFromContext(ctx)
	session.RequesterID = e.principal
	record, err := e.getter.Get(extensionread.WithReplyLimit(resourcev2.WithSession(ctx, session), limit), job.get)
	if err != nil {
		switch resourcev2.ErrorCode(err) {
		case "PERMISSION_DENIED", "UNAUTHENTICATED", "NOT_FOUND":
			used = 0
		default:
			job.limited = true
		}
		return
	}
	size, err := resourcev2.RecordWireSize(record)
	if err == nil {
		used = size
	}
	if !sameIncarnation(record.Reference.Incarnation, job.get.Reference.Incarnation) {
		return
	}
	job.allowed = err == nil && size <= limit && resourcev2.ValidateOperationResult(job.get, record, job.family.descriptor) == nil
	job.limited = !job.allowed
}
