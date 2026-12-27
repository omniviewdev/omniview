package signals

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// ObserveRequest describes the first query and the requested time between reads. Subsequent
// windows move forward with the host clock, preserving the phase of a range's grid.
type ObserveRequest struct {
	QueryRequest
	Interval time.Duration
}

// Sink receives one answer at a time, outside the hub lock. A sink that waits must also listen
// for cancellation: Close and retirement cancel the context without waiting for the sink.
// A tick due while the sink is busy is skipped. The next answer carries signals.CauseBudget.
type Sink func(context.Context, Answer)

// Interest owns a polling read. Its share stays reserved even between deliveries.
type Interest struct {
	hub  *Hub
	r    *reader // Cleared on detach under hub.mu; a closed handle retains no query or sink.
	done <-chan struct{}
	// Guarded by hub.mu.
	err   error
	cause EndCause
}

// Done closes when the interest ends, including on retirement or loss of permission.
func (i *Interest) Done() <-chan struct{} { return i.done }

// Err says why the interest ended, and is nil while it has not: a denial when its caller lost the rule, unavailable when what it read was retired or the hub closed,
// [context.Canceled] after Close, and otherwise the error of the read that could not be made.
func (i *Interest) Err() error {
	i.hub.mu.Lock()
	defer i.hub.mu.Unlock()
	return i.err
}

// Cause says how the interest ended in the words of a live session's end, and is empty while it has not: [EndRestarted] for a plugin that is retired or has no provider,
// [EndReconfigured] for a connection that is retired or whose catalog is another, [EndClosed] after Close of the interest or of the hub, [EndDenied] for a lost rule and
// [EndFailed] for any other read that could not be made.
func (i *Interest) Cause() EndCause {
	i.hub.mu.Lock()
	defer i.hub.mu.Unlock()
	return i.cause
}

// readCause is the cause of an end that a read brought about itself. An unavailable one is a plugin that has no provider.
func readCause(err error) EndCause {
	switch {
	case errors.Is(err, context.Canceled):
		return EndClosed
	case ClassOf(err) == ClassDenied:
		return EndDenied
	case ClassOf(err) == ClassUnavailable:
		return EndRestarted
	}
	return EndFailed
}

// retireReaderLocked ends a reader whose ground is gone, as unavailable, and an observation with the cause.
func (h *Hub) retireReaderLocked(r *reader, cause EndCause) {
	if p := h.pollers[r]; p != nil {
		p.interest.cause = cause
	}
	h.abortLocked(r, NewError(ClassUnavailable))
}

// Close stops the read and releases its share. It may be called from the sink or more than once.
func (i *Interest) Close() {
	h := i.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if i.r != nil {
		h.abortLocked(i.r, context.Canceled)
		h.scheduleLocked()
	}
}

type pollStage uint8

const (
	pollDue pollStage = iota
	pollCatalog
	pollSamples
	pollBusy
	pollDelivering
)

type poll struct {
	interest *Interest
	cancel   context.CancelFunc
	sink     Sink
	request  ObserveRequest
	previous []access.Key
	stage    pollStage
	order    uint64
	skipped  bool
	// restart says that a lender of what the cycle under way reads stopped, and discarded counts the cycles that were
	// put down for that since the last delivery.
	restart   bool
	discarded int
	due       time.Time
	last      time.Time
	elapsed   int64
	query     QueryRequest
	interval  time.Duration
}

// Observe reserves the same reader and pair quota as Query and schedules an immediate first
// read. No port, policy or sink runs under mu. The query scheduler owns the only wake-up;
// idle interests have no goroutine and do not pin catalogs or completed samples.
func (h *Hub) Observe(caller invocation.Principal, request ObserveRequest, sink Sink) (*Interest, error) {
	ctx, cancel := context.WithCancel(context.Background())
	r, err := h.openQuery(ctx, caller, &request.QueryRequest)
	if err != nil {
		cancel()
		return nil, err
	}
	if err = validateObservation(r, request, sink); err != nil {
		h.release(r)
		cancel()
		return nil, err
	}
	request.Subjects = slices.Clone(request.Subjects)
	for i := range request.Subjects {
		request.Subjects[i].Subject = cloneSubject(request.Subjects[i].Subject)
	}
	request.Signals = slices.Clone(request.Signals)
	request.Window = windowOf(request.Window).sdk()
	h.mu.Lock()
	defer h.mu.Unlock()
	if r.err != nil {
		cancel()
		return nil, r.err
	}
	interest := &Interest{hub: h, r: r, done: ctx.Done(), err: nil, cause: ""}
	p := new(poll)
	p.interest, p.cancel, p.sink, p.request = interest, cancel, sink, request
	p.due, p.order = time.Now(), h.sequenceLocked()
	h.pollers[r] = p
	h.scheduleLocked()
	return interest, nil
}

// During a fresh reach, Retire still sees the previous tick's authorized keys. A denied
// connection must not be observable through retirement of an otherwise valid interest.
func (p *poll) matches(matches func(access.Key) bool) bool {
	for _, key := range p.previous {
		if matches(key) {
			return true
		}
	}
	return false
}

func validateObservation(r *reader, request ObserveRequest, sink Sink) error {
	if sink == nil || request.Interval < 0 {
		return NewError(ClassInvalid)
	}
	if err := validateQuery(request.QueryRequest); err != nil {
		return err
	}
	// Unlike a one-shot query, an observation would retain even the denied subjects until close.
	for _, subject := range request.Subjects {
		key := ownerOf(subject)
		if r.routes[key].err != nil && (checkKey(key) != nil || resourcev2.ValidateSubject(subject.Subject) != nil) {
			return NewError(ClassInvalid)
		}
	}
	_, err := identities(request.Subjects, r.routes)
	return err
}

// Poll work has its own principal rotation: preparing a query must not consume a provider
// turn. Workers yield at both I/O boundaries and before delivery. A full pool waits for
// the next return instead of arming a zero-delay timer for work already due.
func (h *Hub) schedulePollsLocked(next time.Time) time.Time {
	if len(h.pollers) == 0 {
		return next
	}
	now := time.Now()
	for {
		var chosen *reader
		for r, p := range h.pollers {
			if p.stage == pollDue && now.Before(p.due) {
				next = earlier(next, p.due)
			} else if h.workers < MaxJobs && p.ready(r) && (chosen == nil || h.pollBefore(r, chosen)) {
				chosen = r
			}
		}
		if chosen == nil {
			return next
		}
		h.lastPoll = h.sequenceLocked()
		chosen.share.pollTurn = h.lastPoll
		p := h.pollers[chosen]
		stage := p.stage
		p.stage = pollBusy
		h.workers++
		reading := chosen
		h.work.Go(func() { h.runPoll(reading, p, stage) })
		if h.workers == MaxJobs {
			return next
		}
	}
}

// As in provider dispatch, a new principal joins behind those waiting but ahead of the
// last served. Within a share, equal due times are resolved by registration order.
func (h *Hub) pollBefore(a, b *reader) bool {
	if a.share != b.share {
		return b.share.pollTurn == h.lastPoll || (a.share.pollTurn != h.lastPoll && a.share.pollTurn < b.share.pollTurn)
	}
	left, right := h.pollers[a], h.pollers[b]
	return left.due.Before(right.due) || (left.due.Equal(right.due) && left.order < right.order)
}

func (p *poll) ready(r *reader) bool {
	switch p.stage {
	case pollDue:
		return true
	case pollCatalog:
		for _, d := range r.catalogs {
			if d.expires.IsZero() {
				return false
			}
		}
		return true
	case pollSamples:
		return r.missing == 0
	case pollBusy, pollDelivering:
		return false
	}
	return false
}

func (h *Hub) runPoll(r *reader, p *poll, stage pollStage) {
	var answer Answer
	var err error
	switch stage {
	case pollDue:
		err = h.beginPoll(r, p)
		stage = pollCatalog
	case pollCatalog:
		stage, err = h.planPoll(r, p)
	case pollSamples:
		answer, err = h.project(r, p.query, ReadFrames)
		stage = pollDelivering
	case pollBusy, pollDelivering:
		panic("signals: poll already running")
	}
	h.mu.Lock()
	h.workers--
	if err != nil {
		h.abortLocked(r, err)
	} else if h.readers[r] {
		if p.restart {
			p.restart, stage = false, pollDue
			p.discarded++
		}
		p.stage = stage
		p.previous = p.previous[:0]
		if stage == pollDue || stage == pollDelivering {
			h.quietPollLocked(r)
		}
	}
	h.scheduleLocked()
	h.mu.Unlock()
	// The existing goroutine now belongs to this one delivery, not the worker pool.
	// Detach cancels r.ctx even if it won the race with projection above.
	if stage == pollDelivering && r.ctx.Err() == nil {
		h.deliverPoll(r, p, answer)
	}
}

// quietPollLocked puts down what a cycle holds: its descriptions, its demands and what it made of them.
func (h *Hub) quietPollLocked(r *reader) {
	h.leaveCatalogsLocked(r)
	for i := range r.pairs {
		for d := range r.pairs[i].demands {
			h.dropLocked(r, d)
		}
	}
	// Keep only the keys for Retire until the next reach. Do not pin an old epoch.
	for key := range r.catalogs {
		r.catalogs[key] = nil
	}
	r.pairs, r.ready, r.missing, r.points, r.bytes = nil, nil, 0, 0, 0
	clear(r.serving)
	for key, route := range r.routes {
		route.chosen = nil
		r.routes[key] = route
	}
}

func (h *Hub) beginPoll(r *reader, p *poll) error {
	h.mu.Lock()
	for key := range r.catalogs {
		// A lender's retirement ends no watch.
		if !r.lent[key] {
			p.previous = append(p.previous, key)
		}
	}
	clear(r.catalogs)
	clear(r.lent)
	// A lender that stops faster than a cycle is made would keep the watch from ever answering.
	r.alone = p.discarded > 1
	h.mu.Unlock()
	clear(r.serving)
	clear(r.routes)
	if err := h.subjects(r, p.request.Subjects); err != nil {
		return err
	}
	// A worker delayed for a whole interval uses only the latest due instant.
	if late := time.Since(p.due); p.interval > 0 && late >= p.interval {
		p.due = p.due.Add(late - late%p.interval)
		p.skipped = true
	}
	p.query = p.window()
	if err := validateQuery(p.query); err != nil {
		return err
	}
	return h.startDiscovery(r)
}

func (p *poll) offset() int64 {
	if p.last.IsZero() {
		return 0
	}
	return p.elapsed + p.due.Sub(p.last).Microseconds()
}

func (p *poll) window() QueryRequest {
	q := p.request.QueryRequest
	w := windowOf(q.Window)
	// Advance by the common cadence, not by each worker's time in discovery or projection.
	// Otherwise two readers of the same instant would diverge by microseconds on tick two.
	elapsed := p.offset()
	switch w.kind {
	case signals.KindNumeric:
		w.current.At += elapsed
	case signals.KindSeries:
		if w.span.Step > 0 {
			elapsed -= elapsed % w.span.Step
		}
		w.span.From += elapsed
		w.span.To += elapsed
	case signals.KindLogs, signals.KindEvents:
		if w.rows.Since != 0 {
			w.rows.Since += elapsed
		}
		if w.rows.Until != 0 {
			w.rows.Until += elapsed
		}
	}
	q.Window = w.sdk()
	return q
}

func (h *Hub) planPoll(r *reader, p *poll) (pollStage, error) {
	if err := r.waitCatalogs(); err != nil {
		return pollDue, err
	}
	if err := h.admitted(r, p.request.Current); err != nil {
		return pollDue, err
	}
	ids, err := identities(p.query.Subjects, r.routes)
	if err != nil {
		return pollDue, err
	}
	plan := h.plan(r, p.query, ids)
	p.interval = max(PollFloor, p.request.Interval)
	for i := range plan.pairs {
		if desc := plan.pairs[i].desc; desc != nil {
			p.interval = max(p.interval, desc.MinInterval)
		}
	}
	// A refresh can raise the minimum before this read. Recheck it before joining any demand.
	if !p.last.IsZero() && time.Since(p.last) < p.interval {
		p.due = p.last.Add(p.interval)
		return pollDue, nil
	}
	return pollSamples, h.enqueue(r, &plan)
}

func (h *Hub) deliverPoll(r *reader, p *poll, answer Answer) {
	if p.skipped {
		for i := range answer.Frames {
			meta := &answer.Frames[i].Meta
			meta.Truncated = signals.Cut(append(meta.Truncated.Causes, signals.CauseBudget)...)
		}
	}
	h.mu.Lock()
	if p.restart {
		// A lender stopped since the answer was made: it is not delivered, and is made again.
		p.restart, p.stage = false, pollDue
		p.discarded++
		h.scheduleLocked()
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	p.elapsed = p.offset()
	p.last = time.Now()
	p.due = p.last.Add(p.interval)
	p.sink(r.ctx, answer)

	// No timer or queued answer for a busy sink. Resume at the first future tick,
	// preserving cadence and reporting any number of missed deliveries just once.
	now := time.Now()
	p.skipped = !now.Before(p.due)
	if p.skipped {
		p.due = now.Add(p.interval - now.Sub(p.due)%p.interval)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.readers[r] {
		p.stage, p.restart, p.discarded = pollDue, false, 0
		h.scheduleLocked()
	}
}
