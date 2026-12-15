package signals

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Both Describe and Query consume one of the same four slots. A retired job is no longer joinable
// and cannot publish, but only the goroutine that called the provider can give its slot back.
type job struct {
	key      access.Key
	provider signals.Provider
	catalog  *description
	pairs    []*demand
	needed   int
	ctx      context.Context
	cancel   context.CancelFunc
	deadline time.Time
	retired  bool
}

func (j *job) retire() {
	j.retired = true
	j.cancel()
}

func (h *Hub) sequenceLocked() uint64 {
	h.sequence++
	return h.sequence
}

func earlier(a, b time.Time) time.Time {
	if a.IsZero() || b.Before(a) {
		return b
	}
	return a
}

// One wake for the next actionable event. A full set of slots waits for a return, a deadline or a
// queue expiry, never a polling tick. Idle caches expire lazily and keep no goroutine or timer alive.
func (h *Hub) scheduleLocked() {
	var first, next time.Time
	for _, d := range h.catalogs {
		if d.job == nil && d.expires.IsZero() {
			first = earlier(first, d.queued)
		}
	}
	for _, p := range h.demand {
		if p.job == nil {
			first = earlier(first, p.queued)
		}
	}
	if !first.IsZero() {
		next = first.Add(PendingTTL)
		if len(h.jobs) < MaxJobs {
			start := first.Add(CoalesceDelay)
			if h.nextStart.After(start) {
				start = h.nextStart
			}
			next = earlier(next, start)
		}
	}
	for j := range h.jobs {
		if !j.retired {
			next = earlier(next, j.deadline)
		}
	}
	if next.Equal(h.wakeAt) {
		return
	}
	if h.timer != nil {
		h.timer.Stop()
		h.timer = nil
	}
	h.wakeAt = next
	if !next.IsZero() {
		h.timer = time.AfterFunc(time.Until(next), h.dispatch)
	}
}

func (h *Hub) dispatch() {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	if h.wakeAt.IsZero() || now.Before(h.wakeAt) {
		return // A stopped timer was already entering its callback.
	}
	h.timer = nil
	h.wakeAt = time.Time{}
	h.expireLocked(now)
	if len(h.jobs) < MaxJobs && !now.Before(h.nextStart) {
		if j := h.oldestLocked(now); j != nil {
			limit := MetricDeadline
			if j.catalog == nil && j.pairs[0].key.window.rows.Limit != 0 {
				limit = RowsDeadline
			}
			started := time.Now()
			h.nextStart = started.Add(DispatchInterval)
			j.deadline = started.Add(limit)
			j.ctx, j.cancel = context.WithDeadline(context.Background(), j.deadline)
			h.jobs[j] = true
			go h.run(j)
		}
	}
	h.scheduleLocked()
}

func (h *Hub) dropCanceledLocked() {
	for r := range h.readers {
		if err := r.ctx.Err(); err != nil {
			h.abortLocked(r, err)
		}
	}
}

func (h *Hub) expireLocked(now time.Time) {
	h.dropCanceledLocked()
	for j := range h.jobs {
		if !j.retired && !now.Before(j.deadline) {
			h.timeoutLocked(j)
		}
	}
	for _, d := range h.catalogs {
		if d.job == nil && d.expires.IsZero() && now.Sub(d.queued) >= PendingTTL {
			h.describedLocked(d, signals.Catalog{Descriptors: nil, Epoch: ""}, ClassDeadline)
		}
	}
	for _, p := range h.demand {
		if p.job == nil && now.Sub(p.queued) >= PendingTTL {
			h.settleLocked(p, nil, ClassDeadline)
		}
	}
}

func (h *Hub) timeoutLocked(j *job) {
	j.retire()
	if j.catalog != nil {
		h.describedLocked(j.catalog, signals.Catalog{Descriptors: nil, Epoch: ""}, ClassDeadline)
		return
	}
	for _, p := range j.pairs {
		h.settleLocked(p, nil, ClassDeadline)
	}
}

func (h *Hub) oldestLocked(now time.Time) *job {
	var catalog *description
	var seed *demand
	for _, d := range h.catalogs {
		if d.job == nil && d.expires.IsZero() && now.Sub(d.queued) >= CoalesceDelay && (catalog == nil || d.order < catalog.order) {
			catalog = d
		}
	}
	for _, p := range h.demand {
		if p.job == nil && now.Sub(p.queued) >= CoalesceDelay && (seed == nil || p.order < seed.order) {
			seed = p
		}
	}
	if catalog != nil && (seed == nil || catalog.order < seed.order) {
		j := new(job)
		j.key, j.provider = catalog.key, catalog.provider
		j.catalog, catalog.job = catalog, j
		return j
	}
	if seed == nil {
		return nil
	}
	return h.batchLocked(seed)
}

type bundle struct {
	first   uint64
	signals map[string]*demand
}

// Form a rectangle only from rows whose entire outstanding sets match. If the union exceeds a
// provider cap, the oldest pairs go first and the other pairs retain their original place in line.
func (h *Hub) batchLocked(seed *demand) *job {
	j := new(job)
	j.key, j.provider = seed.key.provider, seed.provider
	if seed.key.window.rows.Limit != 0 {
		j.pairs, j.needed, seed.job = []*demand{seed}, 1, j
		return j
	}
	groups := make(map[subjectKey]*bundle)
	for _, p := range h.demand {
		if p.job != nil || p.key.partition != seed.key.partition {
			continue
		}
		b := groups[p.key.subject]
		if b == nil {
			b = &bundle{first: p.order, signals: make(map[string]*demand)}
			groups[p.key.subject] = b
		}
		b.first = min(b.first, p.order)
		b.signals[p.key.signal] = p
	}
	base := groups[seed.key.subject]
	var rows []*bundle
	for _, b := range groups {
		if b.matches(base) {
			rows = append(rows, b)
		}
	}
	slices.SortFunc(rows, func(a, b *bundle) int { return cmp.Compare(a.first, b.first) })
	ids := base.oldestSignals()
	for _, b := range rows[:min(len(rows), signals.MaxSubjects)] {
		for _, id := range ids {
			p := b.signals[id]
			p.job = j
			j.pairs = append(j.pairs, p)
		}
	}
	j.needed = len(j.pairs)
	return j
}

func (b *bundle) matches(other *bundle) bool {
	if len(b.signals) != len(other.signals) {
		return false
	}
	for id := range other.signals {
		if b.signals[id] == nil {
			return false
		}
	}
	return true
}

func (b *bundle) oldestSignals() []string {
	ids := make([]string, 0, len(b.signals))
	for id := range b.signals {
		ids = append(ids, id)
	}
	if len(ids) > signals.MaxSignals {
		slices.SortFunc(ids, func(a, c string) int { return cmp.Compare(b.signals[a].order, b.signals[c].order) })
		ids = ids[:signals.MaxSignals]
	}
	slices.Sort(ids)
	return ids
}

func (h *Hub) run(j *job) {
	var catalog signals.Catalog
	var results map[pairKey]*pairResult
	var failure Class
	switch {
	case j.ctx.Err() != nil:
		failure = ClassDeadline
	case j.catalog != nil:
		catalog, failure = j.catalog.describe(j.ctx, j.provider)
	default:
		results, failure = j.read()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.jobs, j)
	if j.catalog != nil {
		h.dropCanceledLocked()
	}
	switch {
	case j.retired:
		// A canceled call kept its slot, not its authority to publish.
	case !time.Now().Before(j.deadline):
		h.timeoutLocked(j)
	case j.catalog != nil:
		h.describedLocked(j.catalog, catalog, failure)
	default:
		for _, p := range j.pairs {
			h.settleLocked(p, results[p.key], failure)
		}
	}
	j.retire()
	h.scheduleLocked()
}

// The provider receives its own connection, never the subject's route by accident. The SDK requires
// that route on every query subject too. Admission checks the provider-facing identity; projection
// restores the original route, retaining the exact address, incarnation and part throughout.
func (j *job) ask() Ask {
	base := j.pairs[0].key
	var ask Ask
	ask.Source = base.source
	ask.Descriptors = make(map[string]signals.Descriptor)
	request := &ask.Request
	request.Connection, request.Window = j.key.Connection, base.window.sdk()
	request.Deadline = MetricDeadline
	if request.Window.Rows != nil {
		request.Deadline = RowsDeadline
	}
	var last subjectKey
	for _, p := range j.pairs {
		if p.key.subject != last {
			last = p.key.subject
			subject := p.subject
			subject.Subject.Route.Connection = j.key.Connection
			request.Subjects = append(request.Subjects, subject)
		}
		if _, seen := ask.Descriptors[p.key.signal]; !seen {
			ask.Descriptors[p.key.signal] = *p.desc
			request.Signals = append(request.Signals, p.key.signal)
			if recipe := p.desc.Recipe; recipe != nil {
				request.Recipes = append(request.Recipes, cloneRecipe(*recipe))
			}
		}
	}
	return ask
}

func (j *job) read() (map[pairKey]*pairResult, Class) {
	ask := j.ask()
	if ask.Request.Validate() != nil {
		return nil, ClassInvalid
	}
	// An in-process provider can mutate its arguments. Do not give it the validation oracle or a
	// reference into another reader's demand, even on the same plugin.
	request := ask.Request
	request.Window = j.pairs[0].key.window.sdk()
	request.Signals = slices.Clone(request.Signals)
	request.Subjects = slices.Clone(request.Subjects)
	for i := range request.Subjects {
		request.Subjects[i].Subject = cloneSubject(request.Subjects[i].Subject)
	}
	response, err := j.provider.Query(j.ctx, request)
	ask.Now = time.Now()
	admitted := Admit(&ask, response)
	if len(response.NextCursor) > signals.MaxCursorBytes || overLimit(admitted) {
		return nil, ClassTooLarge
	}
	cursor := signals.QueryResponse{Frames: nil, NextCursor: response.NextCursor}
	if cursor.Validate() != nil || (response.NextCursor != "" && request.Window.Rows == nil) {
		return nil, ClassFailed
	}
	var failure Class
	if err != nil {
		failure = ProviderClassOf(err)
		if failure != ClassDeadline {
			return nil, failure
		}
	}
	return j.split(admitted, failure, response.NextCursor != ""), failure
}

func overLimit(admitted Admitted) bool {
	for _, refusal := range admitted.Refused {
		switch refusal.Message {
		case refusedResponseSize, refusedPoints, refusedResponseRows, refusedResponseLen, refusedSeries:
			return true
		}
	}
	return false
}
