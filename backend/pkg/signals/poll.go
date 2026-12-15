package signals

import (
	"context"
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
type Sink func(context.Context, Answer)

// Interest owns a polling read. Its share stays reserved even between deliveries.
type Interest struct {
	hub  *Hub
	r    *reader // Cleared on detach under hub.mu; a closed handle retains no query or sink.
	done <-chan struct{}
}

// Done closes when the interest ends, including on retirement or loss of permission.
func (i *Interest) Done() <-chan struct{} { return i.done }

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
)

type poll struct {
	interest *Interest
	cancel   context.CancelFunc
	sink     Sink
	request  ObserveRequest
	previous []access.Key
	stage    pollStage
	due      time.Time
	last     time.Time
	elapsed  int64
	query    QueryRequest
	interval time.Duration
}

// Observe reserves the same reader and pair quota as Query and schedules an immediate first
// read. No port, policy or sink runs under mu. The query scheduler owns the only wake-up;
// idle interests have no goroutine and do not pin catalogs or completed samples.
func (h *Hub) Observe(caller invocation.Principal, request ObserveRequest, sink Sink) (*Interest, error) {
	ctx, cancel := context.WithCancel(context.Background())
	r, err := h.openQuery(ctx, caller, request.QueryRequest)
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
	interest := &Interest{hub: h, r: r, done: ctx.Done()}
	p := new(poll)
	p.interest, p.cancel, p.sink, p.request = interest, cancel, sink, request
	p.due = time.Now()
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

// A poll yields at both I/O boundaries. Workers never wait on a catalog or job and cannot
// multiply with the number of interests. A blocked sink occupies one worker, not a provider
// slot. When all workers are busy the next return schedules due work, not a zero-delay timer.
func (h *Hub) schedulePollsLocked(next time.Time) time.Time {
	if len(h.pollers) == 0 {
		return next
	}
	now := time.Now()
	for r, p := range h.pollers {
		if p.stage == pollDue && now.Before(p.due) {
			next = earlier(next, p.due)
			continue
		}
		if h.workers == MaxJobs || !p.ready(r) {
			continue
		}
		stage := p.stage
		p.stage = pollBusy
		h.workers++
		go h.runPoll(r, p, stage)
	}
	return next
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
	case pollBusy:
		return false
	}
	return false
}

func (h *Hub) runPoll(r *reader, p *poll, stage pollStage) {
	var err error
	switch stage {
	case pollDue:
		err = h.beginPoll(r, p)
		stage = pollCatalog
	case pollCatalog:
		stage, err = h.planPoll(r, p)
	case pollSamples:
		err = h.deliverPoll(r, p)
		stage = pollDue
	case pollBusy:
		panic("signals: poll already running")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.workers--
	if err != nil {
		h.abortLocked(r, err)
	} else if h.readers[r] {
		p.stage = stage
		p.previous = p.previous[:0]
		if stage == pollDue {
			h.leaveCatalogsLocked(r)
			// Keep only the keys for Retire until the next reach. Do not pin an old epoch.
			for key := range r.catalogs {
				r.catalogs[key] = nil
			}
			r.pairs, r.ready, r.points, r.bytes = nil, nil, 0, 0
			clear(r.serving)
		}
	}
	h.scheduleLocked()
}

func (h *Hub) beginPoll(r *reader, p *poll) error {
	h.mu.Lock()
	for key := range r.catalogs {
		p.previous = append(p.previous, key)
	}
	clear(r.catalogs)
	h.mu.Unlock()
	clear(r.serving)
	clear(r.routes)
	if err := h.subjects(r, p.request.Subjects); err != nil {
		return err
	}
	// Skip missed intervals if a sink kept this interest busy. Do not issue catch-up
	// queries for old instants when it finally returns.
	if late := time.Since(p.due); p.interval > 0 && late >= p.interval {
		p.due = p.due.Add(late - late%p.interval)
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
	ids, err := identities(p.query.Subjects, r.routes)
	if err != nil {
		return pollDue, err
	}
	pairs := h.plan(r, p.query, ids)
	p.interval = max(PollFloor, p.request.Interval)
	for i := range pairs {
		if pending := pairs[i].pending; pending != nil {
			p.interval = max(p.interval, pending.desc.MinInterval)
		}
	}
	// A refresh can raise the minimum before this read. Recheck it before joining any demand.
	if !p.last.IsZero() && time.Since(p.last) < p.interval {
		p.due = p.last.Add(p.interval)
		return pollDue, nil
	}
	return pollSamples, h.enqueue(r, pairs)
}

func (h *Hub) deliverPoll(r *reader, p *poll) error {
	answer, err := h.project(r, p.query, ReadFrames)
	if err != nil {
		return err
	}
	if err = h.current(r); err != nil {
		return err
	}
	p.elapsed = p.offset()
	p.last = time.Now()
	p.due = p.last.Add(p.interval)
	p.sink(r.ctx, answer)
	return nil
}
