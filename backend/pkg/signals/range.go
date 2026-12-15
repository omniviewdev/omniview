package signals

import (
	"cmp"
	"slices"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Only the window can vary. In particular a provider's own connection, the subject's route and
// incarnation, the complete source and the catalog epoch must all agree, even for an in-flight hit.
func (key pairKey) withoutWindow() pairKey {
	var none readWindow
	key.window = none
	return key
}

func (p *demand) reusable() bool { return p.desc.RangeReuse && p.key.window.span.Step > 0 }

func (r *pairResult) completeSeries() bool {
	if r.refused || r.frames[0].Meta.Status != signals.StatusOK {
		return false
	}
	for i := range r.frames {
		if r.frames[i].Meta.Truncated.Truncated {
			return false
		}
	}
	return true
}

// Recheck a derived answer against the reader's own bounds and grid, not the provider's subquery.
// The split restored the subject's route. This runs outside mu and after the delivery policy check.
func checkReuse(q QueryRequest, subject, signal int, desc *signals.Descriptor, frames []signals.Frame) []signals.Frame {
	if desc == nil || frames[0].Meta.Status != signals.StatusOK {
		return frames
	}
	var ask Ask
	ask.Request.Connection = q.Subjects[subject].Subject.Route.Connection
	ask.Request.Subjects = q.Subjects[subject : subject+1]
	ask.Request.Signals = q.Signals[signal : signal+1]
	ask.Request.Window = q.Window
	ask.Source, ask.Now = desc.Source, time.Now()
	ask.Descriptors = map[string]signals.Descriptor{desc.ID: *desc}
	return Admit(&ask, signals.QueryResponse{Frames: frames, NextCursor: ""}).Frames
}

// A span includes both endpoints. It describes evaluated grid positions, not returned rows: a gap
// is a row with a null, and an omitted point in a complete answer is absent, not an open hole.
type span struct{ from, to int64 }

func grid(w signals.Window) span {
	return span{w.From, w.To - (w.To-w.From)%w.Step}
}

// Completeness settles only positions that could already have been evaluated at receipt.
// A later cache hit cannot turn the rest of a future-ending window into evidence of absence.
func reachedWindow(w signals.Window, at int64) (signals.Window, bool) {
	w.To = min(w.To, at)
	if w.To < w.From {
		return w, false
	}
	if w.Step > 0 {
		w.To = grid(w).to
	}
	return w, true
}

func overlap(a, b signals.Window) (span, bool) {
	if a.Step != b.Step || (a.From-b.From)%a.Step != 0 {
		return span{0, 0}, false
	}
	x := span{max(a.From, b.From), min(grid(a).to, grid(b).to)}
	return x, x.from <= x.to
}

// Coverage is sorted and joins adjacent grid positions. Work in flight contributes only to a
// temporary copy for planning holes; it is never evidence that a position has been evaluated.
type coverage []span

func (c coverage) add(x span, step int64) coverage {
	first := 0
	for first < len(c) && c[first].to+step < x.from {
		first++
	}
	last := first
	for last < len(c) && c[last].from <= x.to+step {
		x.from, x.to = min(x.from, c[last].from), max(x.to, c[last].to)
		last++
	}
	return slices.Replace(c, first, last, x)
}

func (c coverage) gaps(domain span, step int64) []span {
	var gaps []span
	cursor := domain.from
	for _, x := range c {
		if x.from > domain.to {
			break
		}
		if cursor < x.from {
			gaps = append(gaps, span{cursor, x.from - step})
		}
		cursor = max(cursor, x.to+step)
	}
	if cursor <= domain.to {
		gaps = append(gaps, span{cursor, domain.to})
	}
	return gaps
}

// The whole query retains even a fractional final step: a status answers only those wire bounds.
// A fragment repeats just its touching grid boundaries. A fresh evaluation of a seam replaces the
// older one, including when the new contribution omits the point altogether.
func (c coverage) holes(w signals.Window) []signals.Window {
	if len(c) == 0 {
		return []signals.Window{w}
	}
	domain := grid(w)
	var holes []signals.Window
	for _, gap := range c.gaps(domain, w.Step) {
		holes = append(holes, signals.Window{
			From: max(domain.from, gap.from-w.Step), To: min(domain.to, gap.to+w.Step), Step: w.Step,
		})
	}
	return holes
}

type rangePlan struct {
	ask     *demand
	covered coverage
	waiting []*demand
}

// All changes to a plan, its demand links, the span index and the reader's share are one operation
// under Hub.mu. Joining here (not at dispatch) closes the race with the original reader canceling.
func (h *Hub) reuseLocked(r *reader, index int, p *demand, now time.Time) (bool, error) {
	slot := &r.pairs[index]
	w := p.key.window.span
	covered, hit, err := h.cache.collectRange(p, now, signals.MaxPoints-r.points)
	if err != nil {
		return false, err
	}
	if hit != nil {
		slot.check = p.desc
		if err = r.accept(index, hit); err != nil || len(covered) == 0 || covered[0] == grid(w) {
			return true, err // Exact status or complete coverage.
		}
	}
	flights := h.spans[p.key.withoutWindow()]
	if hit == nil && (len(flights) == 0 || h.demand[p.key] != nil) {
		return false, nil // The ordinary exact path is enough.
	}
	plan := &rangePlan{ask: p, covered: covered, waiting: nil}
	slot.pending, slot.parts, slot.check = nil, plan, p.desc
	reserved := slices.Clone(covered)
	for _, other := range flights {
		x, ok := overlap(w, other.key.window.span)
		if !ok || p.desc.Unit != other.desc.Unit || len(reserved.gaps(x, w.Step)) == 0 {
			continue
		}
		if err = h.attachLocked(r, index, other, now); err != nil {
			return false, err
		}
		reserved = reserved.add(x, w.Step)
	}
	r.missing++
	return true, h.fetchLocked(r, index, reserved.holes(w), now)
}

type rangeMatch struct {
	entry cachedPair
	span  span
	exact bool
}

func (c *pairCache) rangeMatches(p *demand, now time.Time) []rangeMatch {
	w, base := p.key.window.span, p.key.withoutWindow()
	var matches []rangeMatch
	for key, entry := range c.pairs {
		if key.window.kind != signals.KindSeries || key.withoutWindow() != base || !entry.valid(p, now) {
			continue
		}
		reached, ok := reachedWindow(key.window.span, entry.received)
		if !ok {
			continue
		}
		// Even identical wire bounds need a tail fetch if the cached read ended in the future.
		exact := key == p.key && reached.To == grid(w).to
		if x, overlaps := overlap(w, reached); overlaps && (entry.reusable || exact) {
			matches = append(matches, rangeMatch{entry, x, exact})
		}
	}
	slices.SortFunc(matches, func(a, b rangeMatch) int { return cmp.Compare(b.entry.order, a.entry.order) })
	return matches
}

// Visit cache entries newest first and take only the still-unsettled parts of each. In particular
// an older exact negative or truncated answer cannot overwrite newer pointwise evidence.
func (c *pairCache) collectRange(p *demand, now time.Time, room int) (coverage, *pairResult, error) {
	w := p.key.window.span
	var covered coverage
	var pieces []piece
	for _, m := range c.rangeMatches(p, now) {
		if m.exact && len(covered) == 0 {
			return nil, m.entry.result, nil
		}
		if !m.entry.reusable || !m.entry.result.completeSeries() {
			continue
		}
		for _, gap := range covered.gaps(m.span, w.Step) {
			pieces = append(pieces, piece{gap, m.entry.result})
		}
		covered = covered.add(m.span, w.Step)
		if covered[0] == grid(w) {
			break
		}
	}
	if len(pieces) == 0 {
		return nil, nil, nil
	}
	slices.SortFunc(pieces, func(a, b piece) int { return cmp.Compare(a.from, b.from) })
	result, err := assemble(w, pieces, room)
	return covered, result, err
}

func (h *Hub) unqueueLocked(p *demand) {
	delete(h.demand, p.key)
	if !p.reusable() {
		return
	}
	base := p.key.withoutWindow()
	list := h.spans[base]
	if len(list) == 1 {
		delete(h.spans, base)
	} else {
		i := slices.Index(list, p)
		h.spans[base] = slices.Delete(list, i, i+1)
	}
}

// The reader already paid for one outstanding pair. Each extra simultaneous fetch or join counts
// against that same principal until settlement. Detach releases the entire remaining count at once.
func (h *Hub) chargeLocked(r *reader, delta int) {
	h.requested += delta
	r.count += delta
	r.share.pairs += delta
	if r.share.key.background() {
		h.background.pairs += delta
	}
}

func (h *Hub) attachLocked(r *reader, index int, p *demand, now time.Time) error {
	plan := r.pairs[index].parts
	if len(plan.waiting) != 0 {
		s := r.share
		if h.requested == MaxRequestedPairs || s.pairs == MaxPrincipalPairs ||
			(s.key.background() && (s.pairs == MaxBackgroundPairs || h.background.pairs == MaxPrincipalPairs)) {
			return NewError(ClassTooLarge)
		}
		h.chargeLocked(r, 1)
	}
	plan.waiting = append(plan.waiting, h.joinLocked(r, index, p, now))
	return nil
}

func (h *Hub) fetchLocked(r *reader, index int, holes []signals.Window, now time.Time) error {
	seed := r.pairs[index].parts.ask
	for _, w := range holes {
		p := new(demand)
		p.key, p.provider, p.subject, p.desc = seed.key, seed.provider, seed.subject, seed.desc
		p.key.window.span = w
		if err := h.attachLocked(r, index, p, now); err != nil {
			return err
		}
	}
	return nil
}

func (a *rangePlan) outstanding() []signals.Window {
	w := a.ask.key.window.span
	reserved := slices.Clone(a.covered)
	for _, p := range a.waiting {
		x, _ := overlap(w, p.key.window.span)
		reserved = reserved.add(x, w.Step)
	}
	return reserved.holes(w)
}

// A status or a truncated response describes only the bounds that were actually sent. A borrower
// asks for its own holes instead; the owner never retries its own failure. A contract refusal or a
// hub deadline is final, not a suggestion to repeat a bad or expired call.
func (h *Hub) receiveLocked(r *reader, index int, p *demand, result *pairResult, failure Class) (bool, error) {
	slot := &r.pairs[index]
	a := slot.parts
	if a == nil {
		if failure == ClassTooLarge {
			return false, NewError(ClassTooLarge)
		}
		return true, r.accept(index, result)
	}
	i := slices.Index(a.waiting, p)
	a.waiting = slices.Delete(a.waiting, i, i+1)
	if len(a.waiting) != 0 {
		h.chargeLocked(r, -1)
	}
	complete := result.completeSeries()
	if !complete {
		holes := a.outstanding()
		borrowed := p.key != a.ask.key && !slices.Contains(holes, p.key.window.span)
		if borrowed && !result.refused && failure != ClassDeadline && failure != ClassInvalid && failure != ClassDenied {
			return false, h.fetchLocked(r, index, holes, time.Now())
		}
		if failure == ClassTooLarge {
			return false, NewError(ClassTooLarge)
		}
	}
	if err := r.merge(index, p, result, complete); err != nil {
		return false, err
	}
	if complete && len(a.waiting) != 0 && a.covered[0] != grid(a.ask.key.window.span) {
		return false, nil
	}
	for _, other := range a.waiting {
		h.dropLocked(r, other)
	}
	slot.parts = nil
	h.chargeLocked(r, -max(0, len(a.waiting)-1))
	return true, nil
}

func (r *reader) merge(index int, p *demand, incoming *pairResult, complete bool) error {
	slot := &r.pairs[index]
	a, previous := slot.parts, slot.result
	w := a.ask.key.window.span
	if status := incoming.frames[0].Meta.Status; status != signals.StatusOK {
		if status == signals.StatusMissing && p.key != a.ask.key {
			// A fragment status does not establish absence anywhere else in the domain.
			if previous != nil {
				incoming = previous
			}
			return r.accept(index, partial(incoming, nil))
		}
		return r.accept(index, incoming)
	}
	if incoming.refused {
		return r.accept(index, failureResult(signals.KindSeries, ClassFailed))
	}
	x, _ := overlap(w, p.key.window.span)
	room := signals.MaxPoints - r.points
	if previous != nil {
		room += previous.points
	}
	pieces := a.overlay(x, previous, incoming, complete)
	result, err := assemble(w, pieces, room)
	if err != nil {
		return err
	}
	if complete {
		a.covered = a.covered.add(x, w.Step)
	} else {
		result = partial(result, incoming)
	}
	return r.accept(index, result)
}

func (a *rangePlan) overlay(x span, previous, incoming *pairResult, complete bool) []piece {
	if previous == nil {
		return []piece{{x, incoming}}
	}
	w := a.ask.key.window.span
	fresh := []span{x}
	if !complete {
		// A truncated fragment cannot settle an already known seam by omission.
		fresh = a.covered.gaps(x, w.Step)
	}
	var pieces []piece
	cursor := w.From
	for _, part := range fresh {
		if cursor < part.from {
			pieces = append(pieces, piece{span{cursor, part.from - w.Step}, previous})
		}
		pieces = append(pieces, piece{part, incoming})
		cursor = part.to + w.Step
	}
	if last := grid(w).to; cursor <= last {
		pieces = append(pieces, piece{span{cursor, last}, previous})
	}
	return pieces
}

func partial(result, incoming *pairResult) *pairResult {
	causes := []signals.Cause{signals.CauseRows}
	if incoming != nil {
		for i := range incoming.frames {
			causes = append(causes, incoming.frames[i].Meta.Truncated.Causes...)
		}
	}
	out := *result
	out.frames = slices.Clone(result.frames)
	truncation := signals.Cut(causes...)
	for i := range out.frames {
		out.frames[i].Meta.Truncated = truncation
	}
	return &out
}
