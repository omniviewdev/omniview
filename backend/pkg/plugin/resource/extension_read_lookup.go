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
// What one read owes: a page holds at most maxRelatedRows rows and one more candidate that proves a cut, so a read owes
// at most that many Gets, and every object of an ordinary read, however many rows cite it, is verified. What every read
// of one plugin generation shares (evidenceBounds): at most evidenceLookupWorkers Gets in flight to one connection, and,
// for evidenceMemoTTL, the citations that were verified for the same person on the same connection. The Gets stop
// shortly before the read's own deadline, so a slow plugin, or a connection busy with other reads, leaves a partial
// page, never a read that failed for want of verification.
const (
	maxEvidenceLookups    = maxRelatedRows + 1
	evidenceLookupWorkers = 8
	// One Get replies with at most this much, and all the Gets of one read with at most maxEvidenceTotalReplyBytes: a Get
	// reserves its ceiling before it is sent and gives back what it did not move.
	maxEvidenceReplyBytes      = 256 << 10
	maxEvidenceTotalReplyBytes = 8 << 20
	evidenceDeadlineMargin     = 500 * time.Millisecond
	// A citation verified for one person on one connection stays verified for this long, and no more than
	// maxEvidenceMemo of them are kept.
	evidenceMemoTTL = 5 * time.Second
	maxEvidenceMemo = 1024
)

// verifiedCitation names one object as one person verified it on one connection. The person is the window's private
// principal, the epoch is the connection's (it changes whenever its configuration or credentials do) and the incarnation
// is the object's own: a name that now belongs to another object is another citation.
type verifiedCitation struct {
	principal   string
	connection  string
	epoch       uint64
	address     string
	incarnation string
}

// evidenceBounds is what every extension read of one plugin generation shares. It lives on the generation, so a replaced
// or retired generation takes it along: the slots that bound the Gets in flight to each connection across all windows
// and reads, and the citations verified a moment ago. Only a verified citation is kept, never a refusal.
type evidenceBounds struct {
	mu       sync.Mutex
	slots    map[string]chan struct{}
	verified map[verifiedCitation]time.Time
	sweepAt  time.Time
}

// slotsOf is the connection's slots: a send takes one, a receive gives it back.
func (b *evidenceBounds) slotsOf(connection string) chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.slots == nil {
		b.slots = make(map[string]chan struct{})
	}
	slots := b.slots[connection]
	if slots == nil {
		slots = make(chan struct{}, evidenceLookupWorkers)
		b.slots[connection] = slots
	}
	return slots
}

// isVerified reports whether this citation was verified and is not yet past its TTL. A citation names a person: one with
// none is never verified.
func (b *evidenceBounds) isVerified(citation verifiedCitation, now time.Time) bool {
	if citation.principal == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	until, known := b.verified[citation]
	return known && now.Before(until)
}

// remember keeps a verification for evidenceMemoTTL from the moment the object was returned. Before it does, it drops
// every verification that has expired, at most once a second: the memo holds what is still verified, not what once was.
// A memo full of live verifications keeps what it has, so it never holds more than maxEvidenceMemo. A citation names a
// person: none is kept for an empty principal.
func (b *evidenceBounds) remember(citation verifiedCitation, at time.Time) {
	if citation.principal == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.verified == nil {
		b.verified = make(map[verifiedCitation]time.Time)
	}
	if !at.Before(b.sweepAt) {
		b.sweepAt = at.Add(time.Second)
		for kept, until := range b.verified {
			if !at.Before(until) {
				delete(b.verified, kept)
			}
		}
	}
	if _, known := b.verified[citation]; !known && len(b.verified) >= maxEvidenceMemo {
		return
	}
	b.verified[citation] = at.Add(evidenceMemoTTL)
}

// What the owner answers when it refuses one object: it may not be read, or it is not there. Any other failure is
// acquisition that did not finish.
const (
	errorCodeDenied    = "PERMISSION_DENIED"
	errorCodeForbidden = "FORBIDDEN"
	errorCodeNotFound  = "NOT_FOUND"
)

// lookupJob is one Get a citation still owes. A worker writes only its own job; lookup applies the results after every
// worker is done.
type lookupJob struct {
	entry   *checkedEvidence
	ctx     context.Context // the object's own admitted invocation, its permission already checked
	get     resourcev2.GetRequest
	family  *evidenceFamily
	memo    verifiedCitation
	allowed bool
	limited bool
	at      time.Time // when the Get returned the object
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

// lookup settles the owed Gets, at most evidenceLookupWorkers at a time and no more than the connection's slots allow
// across every read, and applies what each learned. No lock is held while a worker calls the plugin, and no worker
// outlives the call: the read's lane stays reserved until every Get has returned.
func (e *relatedEvidence) lookup(jobs []*lookupJob) {
	if len(jobs) == 0 {
		return
	}
	deadline, bounded := e.ctx.Deadline()
	deadline = deadline.Add(-evidenceDeadlineMargin)
	slots := e.bounds.slotsOf(e.route.Connection)
	var next atomic.Int32
	work := func() {
		for {
			i := int(next.Add(1)) - 1
			if i >= len(jobs) {
				return
			}
			e.fetch(jobs[i], slots, deadline, bounded)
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
		if job.allowed {
			e.bounds.remember(job.memo, job.at)
		}
	}
}

// fetch is one Get, once a slot of the connection is free. Only a refusal by the owner's own rights leaves coverage
// alone: an inaccessible object cannot change the disclosed coverage. Anything that left acquisition unfinished, a
// deadline, no free slot, a transport failure, a reply over its ceiling or one that is not the object, makes the read
// partial. A Get that failed moved no bytes and gives its whole reservation back.
func (e *relatedEvidence) fetch(job *lookupJob, slots chan struct{}, deadline time.Time, bounded bool) {
	ctx := job.ctx
	if bounded {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		job.limited = true // No slot came free in time: the Get never ran.
		return
	}
	limit := 0
	if ctx.Err() == nil {
		limit = e.replies.reserve()
	}
	if limit == 0 {
		job.limited = true // No time or no reply bytes are left.
		return
	}
	used := 0
	defer func() { e.replies.release(limit - used) }()
	session, _ := resourcev2.SessionFromContext(ctx)
	session.RequesterID = e.principal
	record, err := e.getter.Get(extensionread.WithReplyLimit(resourcev2.WithSession(ctx, session), limit), job.get)
	if err != nil {
		switch resourcev2.ErrorCode(err) {
		case errorCodeDenied, errorCodeForbidden, errorCodeNotFound:
			// An inaccessible object cannot change the disclosed coverage.
		default:
			job.limited = true
		}
		return
	}
	job.at = time.Now()
	used = limit // Until the reply says what it moved, assume all of it.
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
