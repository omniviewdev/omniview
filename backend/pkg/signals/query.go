package signals

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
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
	// Current, when not nil, says whether what admitted the subjects is still there. A caller that admitted them before the call sets it: the hub asks it after it has the
	// providers of the call and before it sends them anything about a subject, and on each read of an observation. An error ends the call as unavailable, which the caller may
	// try again: it admits the subjects anew. It is a port, asked under no lock.
	Current func() error
	// Rules, when not nil, decide in place of the hub's policy which connections this call reads, and a connection that
	// they refuse is as one that the policy refuses. Only the host sets them, for a call that it has gated itself: the
	// signals of the object that an agent is shown of a page are read under the agent's telemetry permission, and walk no
	// graph. It is a port, asked under no lock.
	Rules func(access.Key) bool
	// Background says that no one waits for the answer: the host reads on a schedule of its own. No other caller may say so;
	// the reads of agents and automations are background ones whatever they ask. What only such reads asked for is cached in
	// the share of the cache that theirs is, at most half of it, and takes no ordinary entry for room in the pair cache. It
	// changes nothing of when the read is made.
	Background bool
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

// openQuery admits the reader of a request, and gives a current read that names no instant the instant of now.
func (h *Hub) openQuery(ctx context.Context, caller invocation.Principal, request *QueryRequest) (*reader, error) {
	request.Window = atInstant(request.Window)
	if len(request.Subjects) > signals.MaxSubjects || len(request.Signals) > signals.MaxSignals {
		return nil, NewError(ClassTooLarge)
	}
	if len(request.Subjects) == 0 || len(request.Signals) == 0 {
		return nil, NewError(ClassInvalid)
	}
	if request.Background && caller.Kind() != invocation.KindHost {
		return nil, NewError(ClassDenied)
	}
	r, err := h.authorize(ctx, caller, request.Subjects, len(request.Subjects)*len(request.Signals), request.Rules)
	if err != nil {
		return nil, err
	}
	r.ids = slices.Clone(request.Signals)
	// No pair of the reader is asked for yet, so nothing else reads this.
	r.background = request.Background
	return r, nil
}

func (h *Hub) query(ctx context.Context, caller invocation.Principal, request QueryRequest) (Answer, error) {
	r, err := h.openQuery(ctx, caller, &request)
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
	if err = h.admitted(r, request.Current); err != nil {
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

// atInstant is window with an instant for a current read that names none: now, brought down to [CurrentStep]. A source
// is asked as of that instant, and one that is given none would answer for the first instant there is. The window of the
// caller is not changed.
func atInstant(window signals.ReadWindow) signals.ReadWindow {
	if current := window.Current; current != nil && current.At == 0 {
		window.Current = &signals.CurrentRead{At: time.Now().Truncate(CurrentStep).UnixMicro(), MaxSampleAge: current.MaxSampleAge}
	}
	return window
}

// admitted asks a caller that admitted the subjects before the call whether what admitted them is still there. The reader
// holds the providers of the call by now and is registered, so a plugin that is replaced after this is retired from under
// the reader, and one that was replaced before it is told nothing of the subjects. It is a port: no lock is held.
func (h *Hub) admitted(r *reader, current func() error) error {
	if current == nil || current() == nil {
		return nil
	}
	if err := r.ctx.Err(); err != nil {
		return err
	}
	return NewError(ClassUnavailable)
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
		Window: q.Window, Recipes: nil, Deadline: MetricDeadline, Datasource: "",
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
	rows    signals.RowsRead // Without its selection, which is a pointer.
	// selection is the selection of rows as text, and empty for none.
	selection string
	keep      int // Reader retention, independent of the provider's page limit.
}

func windowOf(w signals.ReadWindow) readWindow {
	var out readWindow
	switch {
	case w.Current != nil:
		out.kind, out.current = signals.KindNumeric, *w.Current
	case w.Range != nil:
		out.kind, out.span = signals.KindSeries, *w.Range
	case w.Rows != nil:
		out.kind, out.rows, out.selection = signals.KindLogs, *w.Rows, selectionText(w.Rows.Selection)
		out.rows.Selection = nil
	}
	return out
}

// selectionText is a selection by its content, which [readWindow.sdk] reads back, and empty for none.
func selectionText(selection *signals.Selection) string {
	if selection == nil {
		return ""
	}
	text, _ := json.Marshal(selection) // It holds texts, flags and a number, none of which fails.
	return string(text)
}

func (w readWindow) sdk() signals.ReadWindow {
	var out signals.ReadWindow
	switch w.kind {
	case signals.KindNumeric:
		out.Current = &w.current
	case signals.KindSeries:
		out.Range = &w.span
	case signals.KindLogs, signals.KindEvents:
		if w.selection != "" {
			w.rows.Selection = new(signals.Selection)
			_ = json.Unmarshal([]byte(w.selection), w.rows.Selection) // It is what selectionText wrote.
		}
		out.Rows = &w.rows
	}
	return out
}

type partition struct {
	owner, provider access.Key
	source          signals.Source
	epoch           string
	window          readWindow
	// by is the plugin whose definition is read, so that another plugin's recipes are read apart from the rest.
	by string
}

type pairKey struct {
	partition
	subject subjectKey
	signal  string
	// recipe says which recipe the pair is read with (recipeDigest), and is zero for a read with none. It is not of the
	// partition: the signals of one batch have each their own.
	recipe [sha256.Size]byte
}

// A slot belongs to one reader. It waits for either one exact demand or the outstanding spans of
// one range. Every demand (including a hole) has an exact key and its own cancellation links.
type pairSlot struct {
	// by is the plugin that lends the definition read.
	by       string
	provider access.Key
	desc     *signals.Descriptor
	kind     signals.Kind
	pending  *demand
	parts    *rangePlan
	recheck  bool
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
	revision uint64 // Unique to a validated catalog snapshot, even across refreshes of the same epoch.
	queued   time.Time
	order    uint64
	maxBatch int
	job      *job
	// Most pairs have one reader. Allocate an index only when another reader joins.
	first  *reader
	index  int
	others map[*reader]int
}

func (p *demand) waiters(yield func(*reader, int) bool) {
	if p.first != nil && !yield(p.first, p.index) {
		return
	}
	for r, index := range p.others {
		if !yield(r, index) {
			return
		}
	}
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

// Keep the subjects and normalized window once, not in a heap-allocated demand for every
// cache hit. Only actual work outlives enqueue; it gets its own key and subject before dispatch.
type queryPlan struct {
	pairs    []pairSlot
	subjects []signals.QuerySubject
	ids      []subjectKey
	width    int
	window   readWindow
}

func (h *Hub) plan(r *reader, q QueryRequest, ids []subjectKey) queryPlan {
	plan := queryPlan{make([]pairSlot, 0, r.count), q.Subjects, ids, len(q.Signals), windowOf(q.Window)}
	for _, subject := range q.Subjects {
		route := r.routes[ownerOf(subject)]
		for _, signal := range q.Signals {
			var slot pairSlot
			if route.err != nil {
				slot.result = failureResult(plan.window.kind, ClassOf(route.err))
			} else {
				slot = h.selectPair(r, subject, signal, q.Window)
			}
			plan.pairs = append(plan.pairs, slot)
		}
	}
	return plan
}

func (plan *queryPlan) demand(r *reader, index int) demand {
	slot := &plan.pairs[index]
	i := index / plan.width
	subject := plan.subjects[i]
	catalog := r.catalogs[slot.provider]
	var p demand
	var recipe [sha256.Size]byte
	if slot.desc.Recipe != nil {
		recipe = recipeDigest(slot.desc.Recipe)
	}
	p.key = pairKey{partition{ownerOf(subject), slot.provider, slot.desc.Source, catalog.catalog.Epoch, plan.window, slot.by}, plan.ids[i], slot.desc.ID, recipe}
	p.key.window.kind = slot.kind
	p.desc, p.subject, p.provider = slot.desc, subject, r.serving[slot.provider]
	p.revision = catalog.order
	return p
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

// claimFor chooses the claim that serves a signal of a subject among the sources of its route. Without one it says false, and the class of the subject's own provider
// when that could not describe. The claims that can do what is asked (takes) are the candidates, when one can; preferences choose among all of them, and of
// those that they cannot tell apart the first is taken. A read asks the same of every subject of a derivation.
func (h *Hub) claimFor(r *reader, subject signals.QuerySubject, signal string, takes func(*signals.Descriptor) bool) (candidate, bool, Class) {
	owner := ownerOf(subject)
	// Only what recipes can serve costs enough to keep: every evaluator of the route may be a claim of it.
	recipes := len(r.definitionsOf(owner, subject, signal).recipes) != 0
	var asked derivation
	if recipes {
		asked = derivationOf(subject, signal)
		if s, made := r.routes[owner].chosen[asked]; made {
			return s.chosen, s.found, s.failure
		}
	}
	var first [1]candidate
	options := first[:0]
	var failure Class
	route := r.routes[owner]
	for _, key := range route.sources {
		d := r.catalogs[key]
		if key == owner {
			failure = d.failure
		}
		for _, desc := range d.bySignal[signal] {
			if desc.Applies.Covers(subject.Subject) && route.serves(key, desc.Source.DatasourceUID) {
				options = append(options, route.direct(d, desc, subject))
			}
		}
	}
	options = append(options, r.recipeClaims(owner, subject, signal)...)
	options = taking(options, takes)
	// A claim that cannot be read under the grant is chosen only when no other can be.
	if slices.ContainsFunc(options, candidate.readable) {
		options = slices.DeleteFunc(options, func(option candidate) bool { return !option.readable() })
	}
	made := selection{
		chosen: candidate{provider: nil, desc: nil, failed: "", foreign: false, inputs: nil, why: "", by: ""},
		found:  len(options) != 0, failure: failure,
	}
	if made.found {
		made.chosen = options[choose(r.preferences, owner, signal, options)]
	}
	if recipes {
		if route.chosen == nil {
			route.chosen = make(map[derivation]selection)
			r.routes[owner] = route
		}
		route.chosen[asked] = made
	}
	return made.chosen, made.found, made.failure
}

// frameKind is the kind of frame that answers a read of the window for the signal, and false for a signal that takes no
// such read: one that does not say that it selects rows takes no selection of them.
func frameKind(desc *signals.Descriptor, window signals.ReadWindow) (signals.Kind, bool) {
	if rows := window.Rows; rows != nil && rows.Selection != nil && !desc.SelectsRows {
		return "", false
	}
	return desc.FrameKind(window)
}

func (h *Hub) selectPair(r *reader, subject signals.QuerySubject, signal string, window signals.ReadWindow) pairSlot {
	var slot pairSlot
	chosen, found, failure := h.claimFor(r, subject, signal, func(desc *signals.Descriptor) bool {
		_, ok := frameKind(desc, window)
		return ok
	})
	if !found {
		if failure == "" && r.needsSource(ownerOf(subject), subject, signal) {
			slot.result = noDataResult(windowOf(window).kind, ClassUnsupported.Status(), sentenceNeedsSource)
			return slot
		}
		if failure == "" {
			failure = ClassUnsupported
		}
		slot.result = failureResult(windowOf(window).kind, failure)
		return slot
	}
	slot.provider = chosen.provider.key
	kind, supported := frameKind(chosen.desc, window)
	if !supported {
		slot.result = failureResult(windowOf(window).kind, ClassUnsupported)
		return slot
	}
	if !chosen.readable() {
		slot.result = noDataResult(kind, chosen.failed.Status(), chosen.why)
		return slot
	}
	if chosen.failed != "" {
		slot.result = failureResult(kind, chosen.failed)
		return slot
	}
	slot.desc, slot.kind, slot.by = chosen.desc, kind, chosen.by
	return slot
}

func (h *Hub) collect(r *reader, plan queryPlan) error {
	if err := h.enqueue(r, &plan); err != nil || r.ready == nil {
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
func (h *Hub) enqueue(r *reader, plan *queryPlan) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	if err := r.ctx.Err(); err != nil {
		return err
	}
	r.pairs = plan.pairs
	var hits cacheRead
	hits.pairCache, hits.forBackground = &h.cache, r.cachesAsBackground()
	defer hits.finish()
	now := time.Now()
	for i := range r.pairs {
		if r.pairs[i].desc == nil {
			continue
		}
		ask := plan.demand(r, i)
		if err := h.collectPairLocked(r, i, &ask, now, &hits); err != nil {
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

func (h *Hub) collectPairLocked(r *reader, index int, ask *demand, now time.Time, hits *cacheRead) error {
	slot := &r.pairs[index]
	if !ask.reusable() {
		if hit, recheck := hits.lookup(ask, now); hit != nil {
			slot.recheck = recheck
			return r.accept(index, hit)
		}
	}
	p := new(*ask)
	if p.reusable() {
		if used, err := h.reuseLocked(r, index, p, now, hits); used || err != nil {
			return err
		}
	}
	slot.pending = h.joinLocked(r, index, p, now)
	r.missing++
	return nil
}

func (h *Hub) joinLocked(r *reader, index int, p *demand, now time.Time) *demand {
	if shared := h.demand[p.key]; shared != nil {
		if p.revision != shared.revision {
			r.pairs[index].recheck = true
		}
		p = shared
	} else {
		p.queued, p.order = now, h.sequenceLocked()
		p.subject.Subject = cloneSubject(p.subject.Subject)
		h.demand[p.key] = p
		if p.reusable() {
			base := p.key.withoutWindow()
			h.spans[base] = append(h.spans[base], p)
		}
	}
	if p.first == nil {
		p.first, p.index = r, index
	} else {
		if p.others == nil {
			p.others = make(map[*reader]int)
		}
		p.others[r] = index
	}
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
	if result.sample == nil && result.frames[0].Meta.Kind != signals.KindNumeric {
		r.bytes += result.bytes
	}
	if r.points > signals.MaxPoints || r.bytes > signals.MaxResponseBytes {
		return NewError(ClassTooLarge)
	}
	return nil
}

func (h *Hub) dropLocked(r *reader, p *demand) {
	if r == p.first {
		p.first = nil
	} else {
		delete(p.others, r)
	}
	if p.first != nil || len(p.others) != 0 || h.demand[p.key] != p {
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
		background = background && r.cachesAsBackground()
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
	p.first, p.others = nil, nil
	if keep && failure == "" {
		h.cache.store(p, result, p.job.received, background)
	}
}

// deniedPair says whether the rules keep a pair from the caller: its subject's connection, or that of the provider that
// was chosen for it.
func deniedPair(allowed map[access.Key]bool, owner, provider access.Key) bool {
	return !allowed[owner] || (provider.Plugin != "" && provider != owner && !allowed[provider])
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
		if deniedPair(allowed, owner, slot.provider) {
			if !errors.Is(r.routes[owner].err, NewError(ClassUnavailable)) {
				result = failureResult(windowOf(q.Window).kind, ClassDenied)
			}
		} else {
			permitted = true
		}
		frames, err := packed.collect(result, &slot, q, subject, signal)
		if err != nil {
			return Answer{}, err
		}
		for j := range frames {
			frame := &frames[j]
			switch {
			case frame.Meta.Status != signals.StatusOK:
				out.NoData = append(out.NoData, NoData{Frame: len(out.Frames), Subject: subject, Signal: signal})
				out.Frames = append(out.Frames, cloneFrame(frame))
			case frame.Meta.Kind == signals.KindNumeric:
				// A promotion or a re-admission from another catalog snapshot.
				packed.add(sampleAt(frame, 0, numericHeaderOf(frame)), signal)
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
