package signals

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// DrainTimeout bounds what [Hub.Close] waits for the calls that are inside a provider or a sink after it cancelled them.
const DrainTimeout = 5 * time.Second

// drain waits, for at most [DrainTimeout], until no call of the hub is inside a provider or a sink. A closed hub starts
// no other. A provider that ignores its cancellation is left behind, so that it cannot hold the host's shutdown.
func (h *Hub) drain() {
	h.mu.Lock()
	idle := h.idle
	h.mu.Unlock()
	done := make(chan struct{})
	go func() {
		h.work.Wait()
		if idle != nil {
			<-idle
		}
		close(done)
	}()
	bound := time.NewTimer(DrainTimeout)
	defer bound.Stop()
	select {
	case <-done:
	case <-bound.C:
	}
}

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
	received time.Time // Set and read only by run: admission and all cached pairs use the same instant.
	retired  bool
	// asked says that the provider was asked. It is guarded by the hub's lock.
	asked bool
}

// asking marks that the provider of a job of samples is about to be asked, and says false for a job that is retired or whose time has passed, as after the computer
// slept: its provider is not asked, and nothing is known of its source.
func (h *Hub) asking(j *job) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	j.asked = !j.retired && time.Now().Before(j.deadline)
	return j.asked
}

// sourceKey is what [MaxSourceJobs] counts by: a provider's connection and the datasource of it that is read.
type sourceKey struct {
	provider   access.Key
	datasource string
}

func (d *demand) sourceKey() sourceKey {
	return sourceKey{d.key.provider, d.key.source.DatasourceUID}
}

func (d *demand) metric() bool {
	return d.key.window.rows.Limit == 0
}

// fullLocked says that the pair is of a metric whose source holds as many places as it may. A job that was given up holds its place until its provider returns. Descriptions, logs and events are not counted.
func (h *Hub) fullLocked(p *demand) bool {
	if !p.metric() {
		return false
	}
	held := 0
	for j := range h.jobs {
		if j.catalog == nil && j.pairs[0].metric() && j.pairs[0].sourceKey() == p.sourceKey() {
			held++
			// What other plugins define holds at most one place of a source.
			if p.key.by != "" && j.pairs[0].key.by != "" {
				return true
			}
		}
	}
	return held >= MaxSourceJobs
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
	// first is the oldest that waits, ready the oldest that can be started: its source has a place for it.
	var first, ready, next time.Time
	for _, d := range h.catalogs {
		if d.job == nil && d.expires.IsZero() {
			first = earlier(first, d.queued)
			ready = first
		}
	}
	for _, p := range h.demand {
		if p.job == nil {
			first = earlier(first, p.queued)
			if !h.fullLocked(p) {
				ready = earlier(ready, p.queued)
			}
		}
	}
	if !first.IsZero() {
		next = first.Add(PendingTTL)
		if len(h.jobs) < MaxJobs && !ready.IsZero() {
			start := ready.Add(CoalesceDelay)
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
	next = h.schedulePollsLocked(next)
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
			switch {
			case j.catalog != nil:
				limit = DescribeDeadline
			case j.pairs[0].key.window.rows.Limit != 0:
				limit = RowsDeadline
			}
			started := time.Now()
			h.nextStart = started.Add(DispatchInterval)
			j.deadline = started.Add(limit + DeadlineGrace)
			j.ctx, j.cancel = context.WithDeadline(context.Background(), j.deadline)
			h.jobs[j] = true
			h.work.Go(func() { h.run(j) })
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
			h.describedLocked(d, signals.Catalog{Descriptors: nil, Epoch: "", Evaluators: nil, Configure: false}, ClassDeadline)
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
		h.describedLocked(j.catalog, signals.Catalog{Descriptors: nil, Epoch: "", Evaluators: nil, Configure: false}, ClassDeadline)
		return
	}
	if j.asked {
		h.recordSamplesLocked(j, verdict{good: false, failed: ClassDeadline, unanswered: false})
	}
	for _, p := range j.pairs {
		h.settleLocked(p, nil, ClassDeadline)
	}
}

// recordSamplesLocked writes what a job of samples heard of its source. The pairs of one share a source and the
// connection that it is read for.
func (h *Hub) recordSamplesLocked(j *job, heard verdict) {
	read := &j.pairs[0].key
	// An expression of another plugin that fails says nothing of the source's health.
	if read.by != "" && !heard.good {
		return
	}
	id := SourceID{Provider: j.key, ProviderID: "", Datasource: read.source.DatasourceUID}
	// A datasource is one source whoever reads it; the sources of a connection with none are told apart by their provider.
	if id.Datasource == "" {
		id.ProviderID = read.source.ProviderID
	}
	h.recordLocked(id, heard, &read.owner)
}

// A turn is charged to the principal whose oldest eligible demand seeds the call. Other principals
// can share that call for free. A new principal joins behind those already waiting, but ahead of
// the last one served. Both queued descriptions and samples participate in the same rotation.
func (h *Hub) oldestLocked(now time.Time) *job {
	var next dispatchChoice
	for r := range h.readers {
		rank := r.share.turn
		if rank == h.lastTurn {
			rank = ^uint64(0)
		}
		if next.share == nil || rank <= next.rank {
			next.consider(h, r, rank, now)
		}
	}
	if next.share == nil {
		return nil
	}
	h.lastTurn = h.sequenceLocked()
	next.share.turn = h.lastTurn
	if next.catalog != nil {
		j := new(job)
		j.key, j.provider = next.catalog.key, next.catalog.provider
		j.catalog, next.catalog.job = next.catalog, j
		return j
	}
	return h.batchLocked(next.seed)
}

type dispatchChoice struct {
	share       *share
	rank, order uint64
	catalog     *description
	seed        *demand
}

func (c *dispatchChoice) consider(h *Hub, r *reader, rank uint64, now time.Time) {
	earlier := func(order uint64) bool {
		return c.share == nil || rank < c.rank || order < c.order
	}
	for _, d := range r.catalogs {
		if d != nil && d.job == nil && d.expires.IsZero() && now.Sub(d.queued) >= CoalesceDelay && earlier(d.order) {
			*c = dispatchChoice{r.share, rank, d.order, d, nil}
		}
	}
	for i := range r.pairs {
		for p := range r.pairs[i].demands {
			if p.job == nil && now.Sub(p.queued) >= CoalesceDelay && earlier(p.order) && !h.fullLocked(p) {
				*c = dispatchChoice{r.share, rank, p.order, nil, p}
			}
		}
	}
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
		if p.job != nil || p.maxBatch != seed.maxBatch || p.revision != seed.revision || p.key.partition != seed.key.partition {
			continue
		}
		b := groups[p.key.subject]
		if b == nil {
			b = &bundle{first: p.order, signals: make(map[string]*demand)}
			groups[p.key.subject] = b
		}
		b.first = min(b.first, p.order)
		// Two pairs of one signal of a subject differ in their recipe. A query holds one: the seed's, or else the oldest.
		if other := b.signals[p.key.signal]; other == nil || p == seed || (other != seed && p.order < other.order) {
			b.signals[p.key.signal] = p
		}
	}
	base := groups[seed.key.subject]
	base.first = 0 // Another principal's older demand must not displace the seed at a cap.
	rows := make([]*bundle, 0, len(groups))
	for _, b := range groups {
		if b.matches(base) {
			rows = append(rows, b)
		}
	}
	slices.SortFunc(rows, func(a, b *bundle) int { return cmp.Compare(a.first, b.first) })
	j.fill(rows, seed)
	return j
}

// A grid implies a known number of points for each series. Off-grid density, extra labelled series
// and their labels are unknown until admission, so a refusal can still require a smaller batch.
func (j *job) fill(rows []*bundle, seed *demand) {
	points := 1
	if w := seed.key.window.span; w.Step > 0 {
		points = int((w.To-w.From)/w.Step + 1)
	}
	pairs := signals.MaxPoints / points
	if seed.maxBatch != 0 {
		pairs = min(pairs, seed.maxBatch)
	}
	ids := rows[0].oldestSignals(seed, min(pairs, signals.MaxSignals))
	ids = rows[0].recipesThatFit(ids)
	// A batch that is being split asks for one signal: a provider that could not answer several together most often
	// could not tell them apart, which halving the subjects does not change.
	if seed.maxBatch != 0 {
		ids = ids[:1]
	}
	left, headers := signals.MaxResponseBytes, 0
	cost := seed.subjectBytes(points)
	for i, id := range ids {
		header := rows[0].signals[id].headerBytes()
		if i != 0 && cost+header > left {
			ids = ids[:i]
			break
		}
		left -= cost + header
		headers += header
	}
	if seed.key.window.kind == signals.KindNumeric {
		headers = 0 // One frame per signal packs all subjects; only the first row pays for the header.
	}
	slices.Sort(ids)
	rows = rows[:min(len(rows), signals.MaxSubjects, pairs/len(ids))]
	j.pairs = make([]*demand, 0, len(rows)*len(ids))
	for i, row := range rows {
		if i != 0 {
			left -= len(ids)*row.signals[ids[0]].subjectBytes(points) + headers
			if left < 0 {
				break
			}
		}
		for _, id := range ids {
			p := row.signals[id]
			p.job = j
			j.pairs = append(j.pairs, p)
		}
	}
	j.needed = len(j.pairs)
}

func (p *demand) headerBytes() int {
	var frame signals.Frame
	frame.Meta.Source = p.key.source
	size := frame.Size() + len(p.key.signal) + len(p.desc.Display) + len(p.desc.Unit)
	if p.key.window.kind == signals.KindNumeric {
		return size + len("subject") + len("status") + len("observedAt")
	}
	return size + len("time")
}

// Use the SDK's own charge for the subject table. Budget one explicit time, one number and validity
// per point. A numeric sample also has a subject reference and status code.
func (p *demand) subjectBytes(points int) int {
	const (
		timeBytes       = 8
		gridBytes       = 2 * timeBytes
		valueBytes      = 8 + 1
		numericRowBytes = 8 + 8 + 4 + 2 + 2
	)
	entry := signals.SubjectEntry{PluginID: p.subject.PluginID, Subject: p.subject.Subject, AddressKey: p.key.subject.address, N: 0}
	entry.Subject.Route.Connection = p.key.provider.Connection
	var frame signals.Frame
	frame.Meta.Subjects = []signals.SubjectEntry{entry}
	if p.key.window.kind == signals.KindNumeric {
		return frame.Size() + numericRowBytes
	}
	return frame.Size() + points*valueBytes + max(gridBytes, points*timeBytes)
}

// recipesThatFit cuts the signals to those whose recipes one query holds. The others keep their place in line, and a
// single recipe always fits, so that the size never fails a read.
func (b *bundle) recipesThatFit(ids []string) []string {
	count, size := 0, 0
	for i, id := range ids {
		recipe := b.signals[id].desc.Recipe
		if recipe == nil {
			continue
		}
		count, size = count+1, size+recipe.Size()
		if i != 0 && (count > signals.MaxRecipes || size > signals.MaxRecipesBytes) {
			return ids[:i]
		}
	}
	return ids
}

func (b *bundle) matches(other *bundle) bool {
	if len(b.signals) != len(other.signals) {
		return false
	}
	for id, theirs := range other.signals {
		// A batch holds one recipe for a signal: a row that was planned with another waits for its own.
		if b.signals[id] == nil || b.signals[id].key.recipe != theirs.key.recipe {
			return false
		}
	}
	return true
}

func (b *bundle) oldestSignals(seed *demand, limit int) []string {
	ids := make([]string, 0, len(b.signals))
	ids = append(ids, seed.key.signal)
	for id := range b.signals {
		if id != seed.key.signal {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids[1:], func(a, c string) int { return cmp.Compare(b.signals[a].order, b.signals[c].order) })
	return ids[:min(limit, len(ids))]
}

func (h *Hub) run(j *job) {
	var catalog signals.Catalog
	var results jobResults
	var failure Class
	var heard verdict
	switch {
	case j.ctx.Err() != nil:
		failure = ClassDeadline
	case j.catalog != nil:
		catalog, failure = j.catalog.describe(j.ctx, j.provider)
		h.withheld(j.catalog.key.Plugin, &catalog)
	case h.asking(j):
		results, failure, heard = j.read()
	default:
		failure = ClassDeadline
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
	case len(j.pairs) > 1 && (failure == ClassTooLarge || (failure == ClassInvalid && j.pairs[0].key.window.kind == signals.KindSeries)):
		// A union-level refusal says nothing about any single reader. Keep the original age,
		// waiters and cancellation links, but strictly shrink every subsequent attempt. Only a
		// refusal of one pair, or a reader's own assembled limit, can fail that reader.
		const splitFactor = 2
		for _, p := range j.pairs {
			if h.demand[p.key] == p {
				p.job = nil
				p.maxBatch = len(j.pairs) / splitFactor
			}
		}
	default:
		for _, p := range j.pairs {
			h.settleLocked(p, results[p.key.resultKey()], failure)
		}
		h.recordSamplesLocked(j, heard)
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
				// The evaluator is asked with its own datasource: the source of the claim is its.
				request.Datasource = p.desc.Source.DatasourceUID
			}
		}
	}
	return ask
}

// read asks the provider, and says what its answer says of the source besides what it says to the readers.
func (j *job) read() (jobResults, Class, verdict) {
	var nothing verdict
	ask := j.ask()
	if ask.Request.Validate() != nil {
		return nil, ClassInvalid, nothing
	}
	// An in-process provider can mutate its arguments. Do not give it the validation oracle or a
	// reference into another reader's demand, even on the same plugin.
	request := ask.Request
	request.Window = j.pairs[0].key.window.sdk()
	request.Signals = slices.Clone(request.Signals)
	request.Subjects = slices.Clone(request.Subjects)
	var refs, scopes int
	for i := range request.Subjects {
		if ref := request.Subjects[i].Subject.Reference; ref != nil {
			refs++
			scopes += len(ref.Address.Scope)
		}
	}
	var copies subjectCopies
	copies.reserve(refs, scopes)
	for i := range request.Subjects {
		request.Subjects[i].Subject = copies.clone(request.Subjects[i].Subject)
	}
	response, err := j.provider.Query(j.ctx, request)
	j.received = time.Now()
	ask.Now = j.received
	admitted := Admit(&ask, response)
	if len(response.NextCursor) > signals.MaxCursorBytes || overLimit(admitted) {
		return nil, ClassTooLarge, nothing
	}
	cursor := signals.QueryResponse{Frames: nil, NextCursor: response.NextCursor}
	if cursor.Validate() != nil || (response.NextCursor != "" && request.Window.Rows == nil) {
		return nil, ClassFailed, verdict{good: false, failed: ClassFailed, unanswered: false}
	}
	var failure Class
	if err != nil {
		failure = ProviderClassOf(err)
		if failure != ClassDeadline {
			return nil, failure, verdict{good: false, failed: sourceFailure(err, ask.Source.Native), unanswered: false}
		}
	}
	// A refused series cannot be attributed reliably to one member of a union. Isolate it before
	// deciding whether any reader can count a contribution as complete coverage.
	if err == nil && len(j.pairs) > 1 && request.Window.Range != nil && len(admitted.Refused) != 0 {
		return nil, ClassInvalid, nothing
	}
	if failure != "" || len(admitted.Refused) != 0 {
		response.NextCursor = ""
	}
	return j.split(admitted, failure, response.NextCursor), failure, judge(admitted.Frames, sourceFailure(err, ask.Source.Native), ask.Source.Native)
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
