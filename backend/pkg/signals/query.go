package signals

import (
	"context"
	"errors"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// QueryRequest asks for each signal of each subject. There is deliberately no independent connection,
// provider, recipe or deadline here. Only authorized routes and validated descriptors supply them.
type QueryRequest struct {
	Subjects []signals.QuerySubject
	Signals  []string
	Window   signals.ReadWindow
}

// Answer holds only the requested pairs. Values and numeric row statuses identify their own subjects
// and signals. A frame of no data has no fields, so NoData identifies the pair it answers by index.
type Answer struct {
	Frames []signals.Frame
	NoData []NoData
}

// NoData indexes a frame in Answer.Frames and the subject and signal in the original QueryRequest.
type NoData struct {
	Frame   int
	Subject int
	Signal  int
}

// Query reads current values or a range. A first page of rows is for one subject and signal: a logs or
// events frame has no signal column and its limit is shared across the page. Provider cursors are not
// caller input. Shared work is independent of a reader's context and stops with its last reader.
func (h *Hub) Query(ctx context.Context, caller invocation.Principal, request QueryRequest) (Answer, error) {
	ctx, end := startOp(ctx, "signals.query", attribute.Int("signals.subjects", len(request.Subjects)), attribute.Int("signals.signals", len(request.Signals)))
	answer, err := h.query(ctx, caller, request)
	end(&err)
	return answer, err
}

func (h *Hub) openQuery(ctx context.Context, caller invocation.Principal, request QueryRequest) (*reader, error) {
	if len(request.Subjects) > signals.MaxSubjects || len(request.Signals) > signals.MaxSignals {
		return nil, NewError(ClassTooLarge)
	}
	if len(request.Subjects) == 0 || len(request.Signals) == 0 {
		return nil, NewError(ClassInvalid)
	}
	return h.authorize(ctx, caller, request.Subjects, len(request.Subjects)*len(request.Signals))
}

func (h *Hub) query(ctx context.Context, caller invocation.Principal, request QueryRequest) (Answer, error) {
	r, err := h.openQuery(ctx, caller, request)
	if err != nil {
		return Answer{}, err
	}
	defer h.release(r)
	if err = validateQuery(request); err != nil {
		return Answer{}, err
	}
	subjects, err := identities(request.Subjects, r.routes)
	if err != nil {
		return Answer{}, err
	}
	if err = h.discover(r); err != nil {
		return Answer{}, err
	}
	if err = h.collect(r, h.plan(r, request, subjects)); err != nil {
		return Answer{}, err
	}
	answer, err := h.project(r, request, ReadFrames)
	if err != nil {
		return Answer{}, err
	}
	if err = h.current(r); err != nil {
		return Answer{}, err
	}
	return answer, nil
}

func validateQuery(q QueryRequest) error {
	for _, id := range q.Signals {
		if len(id) > signals.MaxNameBytes {
			return NewError(ClassTooLarge)
		}
	}
	if w := q.Window.Range; w != nil && w.Step > 0 && (w.To-w.From)/w.Step >= signals.MaxPoints {
		return NewError(ClassTooLarge)
	}
	if rows := q.Window.Rows; rows != nil {
		if rows.Limit > signals.MaxRows || len(rows.Cursor) > signals.MaxCursorBytes {
			return NewError(ClassTooLarge)
		}
		if len(q.Subjects) != 1 || len(q.Signals) != 1 || rows.Cursor != "" {
			return NewError(ClassInvalid)
		}
	}
	// Let the SDK check the signal vocabulary, duplicates and window grammar before any I/O. Subject
	// shape and identity are checked per route, since a host request may span several connections.
	first := q.Subjects[0]
	if err := checkKey(ownerOf(first)); err != nil {
		return err
	}
	check := signals.QueryRequest{
		Connection: first.Subject.Route.Connection, Subjects: q.Subjects[:1], Signals: q.Signals,
		Window: q.Window, Recipes: nil, Deadline: MetricDeadline,
	}
	if check.Validate() != nil {
		return NewError(ClassInvalid)
	}
	return nil
}

// Comparable, by value: neither a pointer into a caller's window nor a provider-controlled text digest
// can alias a different read. Range reuse can relax exact bounds only for descriptors promising it.
type readWindow struct {
	kind    signals.Kind
	current signals.CurrentRead
	span    signals.Window
	rows    signals.RowsRead
	keep    int // Reader retention, independent of the provider's page limit.
}

func windowOf(w signals.ReadWindow) readWindow {
	var out readWindow
	switch {
	case w.Current != nil:
		out.kind, out.current = signals.KindNumeric, *w.Current
	case w.Range != nil:
		out.kind, out.span = signals.KindSeries, *w.Range
	case w.Rows != nil:
		out.kind, out.rows = signals.KindLogs, *w.Rows
	}
	return out
}

func (w readWindow) sdk() signals.ReadWindow {
	var out signals.ReadWindow
	switch w.kind {
	case signals.KindNumeric:
		out.Current = &w.current
	case signals.KindSeries:
		out.Range = &w.span
	case signals.KindLogs, signals.KindEvents:
		out.Rows = &w.rows
	}
	return out
}

type partition struct {
	owner, provider access.Key
	source          signals.Source
	epoch           string
	window          readWindow
}

type pairKey struct {
	partition
	subject subjectKey
	signal  string
}

// A slot belongs to one reader. It waits for either one exact demand or the outstanding spans of
// one range. Every demand (including a hole) has an exact key and its own cancellation links.
type pairSlot struct {
	provider access.Key
	pending  *demand
	parts    *rangePlan
	check    *signals.Descriptor
	result   *pairResult
}

func (s *pairSlot) demands(yield func(*demand) bool) {
	if s.pending != nil {
		yield(s.pending)
	} else if s.parts != nil {
		for _, p := range s.parts.waiting {
			if !yield(p) {
				return
			}
		}
	}
}

type demand struct {
	key      pairKey
	provider signals.Provider
	subject  signals.QuerySubject
	desc     *signals.Descriptor
	queued   time.Time
	order    uint64
	maxBatch int
	job      *job
	waiters  map[*reader]int
}

func identities(subjects []signals.QuerySubject, authorized map[access.Key]routes) ([]subjectKey, error) {
	ids := make([]subjectKey, len(subjects))
	seen := make(map[subjectKey]bool, len(subjects))
	for i, subject := range subjects {
		if authorized[ownerOf(subject)].err != nil {
			continue
		}
		id, err := identify(subject)
		if err != nil {
			return nil, err
		}
		if seen[id] {
			return nil, NewError(ClassInvalid)
		}
		ids[i], seen[id] = id, true
	}
	return ids, nil
}

func (h *Hub) plan(r *reader, q QueryRequest, ids []subjectKey) []pairSlot {
	pairs := make([]pairSlot, 0, r.count)
	window := windowOf(q.Window)
	for i, subject := range q.Subjects {
		route := r.routes[ownerOf(subject)]
		for _, signal := range q.Signals {
			var slot pairSlot
			if route.err != nil {
				slot.result = failureResult(window.kind, ClassOf(route.err))
			} else {
				slot = h.selectPair(r, subject, ids[i], signal, window)
			}
			pairs = append(pairs, slot)
		}
	}
	return pairs
}

func identify(subject signals.QuerySubject) (subjectKey, error) {
	var address string
	if ref := subject.Subject.Reference; ref != nil {
		key, err := resourcev2.AddressKey(ref.Address)
		if err != nil {
			return subjectKey{}, NewError(ClassInvalid)
		}
		address = key
	}
	return subjectID(subject.PluginID, address, &subject.Subject), nil
}

func (h *Hub) selectPair(r *reader, subject signals.QuerySubject, id subjectKey, signal string, window readWindow) pairSlot {
	owner := ownerOf(subject)
	var options []candidate
	var failure Class
	for _, key := range r.routes[owner].sources {
		d := r.catalogs[key]
		if key == owner {
			failure = d.failure
		}
		for _, desc := range d.bySignal[signal] {
			if desc.Applies.Covers(subject.Subject) {
				options = append(options, candidate{d, desc})
			}
		}
	}
	var slot pairSlot
	if len(options) == 0 {
		if failure == "" {
			failure = ClassUnsupported
		}
		slot.result = failureResult(window.kind, failure)
		return slot
	}
	chosen := options[h.choose(owner, signal, options)]
	slot.provider = chosen.provider.key
	kind, supported := chosen.desc.FrameKind(window.sdk())
	if !supported {
		slot.result = failureResult(window.kind, ClassUnsupported)
		return slot
	}
	if chosen.provider.failure != "" {
		slot.result = failureResult(kind, chosen.provider.failure)
		return slot
	}
	window.kind = kind
	p := new(demand)
	p.key = pairKey{partition{owner, slot.provider, chosen.desc.Source, chosen.provider.catalog.Epoch, window}, id, signal}
	p.desc, p.subject, p.provider = chosen.desc, subject, r.serving[slot.provider]
	slot.pending = p
	return slot
}

func (h *Hub) collect(r *reader, pairs []pairSlot) error {
	if err := h.enqueue(r, pairs); err != nil || r.ready == nil {
		return err
	}
	select {
	case <-r.ctx.Done():
		return r.ctx.Err()
	case <-r.aborted:
		return r.err
	case <-r.ready:
		return h.current(r)
	}
}

// A poller yields its worker while the same query queue that serves one-shot reads does the I/O.
func (h *Hub) enqueue(r *reader, pairs []pairSlot) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	if err := r.ctx.Err(); err != nil {
		return err
	}
	r.pairs = pairs
	now := time.Now()
	for i := range r.pairs {
		if err := h.collectPairLocked(r, i, now); err != nil {
			h.abortLocked(r, err)
			h.scheduleLocked()
			return err
		}
	}
	if r.missing != 0 {
		r.ready = make(chan struct{})
		h.scheduleLocked()
	}
	return nil
}

func (h *Hub) collectPairLocked(r *reader, index int, now time.Time) error {
	slot := &r.pairs[index]
	p := slot.pending
	if p == nil {
		return nil
	}
	if p.reusable() {
		if used, err := h.reuseLocked(r, index, p, now); used || err != nil {
			return err
		}
	} else if hit := h.cache.lookup(p, now); hit != nil {
		slot.check = p.desc
		return r.accept(index, hit)
	}
	slot.pending = h.joinLocked(r, index, p, now)
	r.missing++
	return nil
}

func (h *Hub) joinLocked(r *reader, index int, p *demand, now time.Time) *demand {
	if shared := h.demand[p.key]; shared != nil {
		p = shared
	} else {
		p.queued, p.order = now, h.sequenceLocked()
		p.subject.Subject = cloneSubject(p.subject.Subject)
		p.waiters = make(map[*reader]int)
		h.demand[p.key] = p
		if p.reusable() {
			base := p.key.withoutWindow()
			h.spans[base] = append(h.spans[base], p)
		}
	}
	p.waiters[r] = index
	return p
}

// Check the aggregate before waiting on another provider. Byte accounting for packed current rows is
// done only after projection: charging each as a stand-alone frame would reject a valid combined frame.
func (r *reader) accept(index int, result *pairResult) error {
	slot := &r.pairs[index]
	if previous := slot.result; previous != nil {
		// A newly landed fragment replaces the assembly we already charged.
		r.points -= previous.points
		r.bytes -= previous.bytes
	}
	slot.pending, slot.result = nil, result
	r.points += result.points
	if result.frames[0].Meta.Kind != signals.KindNumeric {
		r.bytes += result.bytes
	}
	if r.points > signals.MaxPoints || r.bytes > signals.MaxResponseBytes {
		return NewError(ClassTooLarge)
	}
	return nil
}

func (h *Hub) dropLocked(r *reader, p *demand) {
	delete(p.waiters, r)
	if len(p.waiters) != 0 || h.demand[p.key] != p {
		return
	}
	h.unqueueLocked(p)
	if p.job != nil {
		p.job.needed--
		if p.job.needed == 0 {
			p.job.retire()
		}
	}
}

func (h *Hub) settleLocked(p *demand, result *pairResult, failure Class) {
	if h.demand[p.key] != p {
		return
	}
	h.unqueueLocked(p)
	if result == nil {
		result = failureResult(p.key.window.kind, failure)
	}
	// A shared pair belongs to the ordinary class if any live ordinary reader needs it.
	// Neither the principal that seeded the job nor the order of the waiters decides this.
	keep, background := false, true
	for r, index := range p.waiters {
		if err := r.ctx.Err(); err != nil {
			h.abortLocked(r, err)
			continue
		}
		keep = true
		background = background && r.share.key.background()
		done, err := h.receiveLocked(r, index, p, result, failure)
		if err != nil {
			h.abortLocked(r, err)
		} else if done {
			r.missing--
			if r.missing == 0 {
				close(r.ready)
			}
		}
	}
	clear(p.waiters)
	if keep && failure == "" {
		h.cache.store(p, result, p.job.received, background)
	}
}

func (h *Hub) project(r *reader, q QueryRequest, mode ReadMode) (Answer, error) {
	allowed := h.permissions(r)
	var out Answer
	var packed numericGroups
	permitted := false
	for i, slot := range r.pairs {
		subject, signal := i/len(q.Signals), i%len(q.Signals)
		owner := ownerOf(q.Subjects[subject])
		result := slot.result
		if !allowed[owner] || (slot.provider.Plugin != "" && !allowed[slot.provider]) {
			if !errors.Is(r.routes[owner].err, NewError(ClassUnavailable)) {
				result = failureResult(windowOf(q.Window).kind, ClassDenied)
			}
		} else {
			permitted = true
		}
		frames := checkReuse(q, subject, signal, slot.check, result.frames)
		for j := range frames {
			frame := &frames[j]
			switch {
			case frame.Meta.Status != signals.StatusOK:
				out.NoData = append(out.NoData, NoData{Frame: len(out.Frames), Subject: subject, Signal: signal})
				out.Frames = append(out.Frames, cloneFrame(frame))
			case frame.Meta.Kind == signals.KindNumeric:
				packed.add(frame)
			case mode == ReadSummary:
				// summaryOf borrows the columns and copies only metadata that leaves the hub.
				out.Frames = append(out.Frames, *frame)
			default:
				out.Frames = append(out.Frames, cloneFrame(frame))
			}
		}
	}
	if !permitted {
		return Answer{}, denied()
	}
	if err := packed.appendTo(&out); err != nil {
		return Answer{}, err
	}
	bytes := 0
	for i := range out.Frames {
		bytes += out.Frames[i].Size()
		if bytes > signals.MaxResponseBytes {
			return Answer{}, NewError(ClassTooLarge)
		}
	}
	return out, nil
}
