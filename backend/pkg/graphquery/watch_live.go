package graphquery

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Live ticks tell a watch about named populations with no history commits. A tick
// identifies its entry and population, never an object. The watch reads again.
//
// Lock order: registry.mu is a leaf. It guards eligibility, reservations, openings,
// interests and marks. There is no entry lock. Admission, Follow and release run
// with no registry lock held; the host drops its session and coordinator locks
// before changed or ended takes registry.mu. Never join a callback under that
// lock. Independent admitted calls can wait for an opening after unlocking;
// the invocation that initiated it cannot wait on itself.
const (
	// Each unrecorded type costs an interest, even when it joins a list session.
	// Leave room for graph watches alongside a read following 16 types.
	maxLivePerWindow = 64
	maxLivePerHub    = 256
)

// Ticks is what the host gives the hub so that the watches of populations that the history does not record are told when they change in their sources.
type Ticks interface {
	// Follow takes an interest of the principal's audience in the source of the population, which the host shares with every caller of that audience, and calls changed each time the
	// source changes: a member was added, changed or removed, or the source lost its place or recovered it. It returns what lets go of the interest. It fails, and takes none, when the
	// source cannot be opened for the audience or cannot synchronize a stream of updates. A snapshot alone is not an interest.
	//
	// An interest that the host ends by itself (its source was closed under it: the connection stopped, the plugin went) is let go of by the host before it calls ended, once, and then
	// release has nothing to do. The registry does not take another by itself: it asks again when what the connection observes changes, which is when a source can be opened again.
	//
	// ctx bounds the call that takes the interest and no more: the interest outlives it. changed and ended are called by a goroutine of the host, with none of its locks held, and never wait.
	Follow(ctx context.Context, principal invocation.Principal, population LivePopulation, changed, ended func()) (release func(), err error)
}

// LivePopulation is a type of a connection, in the scopes a watch names, as the host's source of it. An empty Scope is every scope of the type.
type LivePopulation struct {
	Plugin     string
	Connection string
	Type       string
	Scope      resourcev2.QueryScope
}

// text writes the population as text that no two populations write alike, as the key of an entry does.
func (p *LivePopulation) text() string {
	var b strings.Builder
	write := func(parts ...string) {
		for _, part := range parts {
			b.WriteString(strconv.Itoa(len(part)))
			b.WriteByte(':')
			b.WriteString(part)
		}
	}
	count := func(n int) {
		b.WriteString(strconv.Itoa(n))
		b.WriteByte(';')
	}
	write(p.Plugin, p.Connection, p.Type)
	writeWatchScope(write, count, p.Scope)
	return b.String()
}

// liveWant is a population that an entry follows in its source, with the text that names it.
type liveWant struct {
	id  string
	pop LivePopulation
}

// Only want is certified demand. A population in renew lost its proof; it can
// prompt a read when eligible again, but cannot open a source. A nil value in
// held is a refusal or terminal end; an absent key has not been attempted.
type liveSources struct {
	want     []liveWant
	renew    map[string]liveRenewal
	held     map[string]*liveInterest
	full     []string // host route refusals, retryable on an admitted call
	progress chan struct{}
	deferred map[string]uint64
}

type liveRenewal struct {
	pop      LivePopulation
	prompted bool // keep the nudge until an admitted read supplies a proof
}

type liveInterest struct {
	window     string
	caller     string             // initiating invocation, only while opening
	cancel     context.CancelFunc // only while Follow is in flight
	release    func()             // nil until Follow returns successfully
	ended      bool               // the host may end the interest before Follow returns
	superseded bool               // keep the slot and identity until cancellation unwinds
}

func (p *LivePopulation) eligible(reach access.Reach) bool {
	key := access.Key{Plugin: p.Plugin, Connection: p.Connection}
	return readsConnection(reach, key) && !recordedScope(reach, key, p.Type, p.Scope)
}

// A different type's listing is not a new opportunity to open this source.
func (p *LivePopulation) reason(reach access.Reach) access.TypeReason {
	for _, c := range reach.Connections() {
		if c.Plugin == p.Plugin && c.Connection == p.Connection {
			for _, missing := range c.Unobserved {
				if missing.Type == p.Type {
					return missing.Reason
				}
			}
		}
	}
	return ""
}

func wantsLive(want []liveWant, id string) bool {
	return slices.ContainsFunc(want, func(w liveWant) bool { return w.id == id })
}

// Only an admitted caller can certify a population. A location selects a single
// value per dimension. For a multi-value selection require the stronger proof
// covering every value of that dimension, never just the first value.
func (h *Hub) provesLive(ctx context.Context, operation string, pop *LivePopulation) bool {
	var ref resourcev2.ResourceReference
	ref.Address.Type = pop.Type
	for _, c := range pop.Scope {
		if c.Match == resourcev2.ScopeOneOf && len(*c.Values) == 1 {
			ref.Address.Scope = append(ref.Address.Scope, resourcev2.ScopeEntry{Dimension: c.Dimension, Value: (*c.Values)[0]})
		}
	}
	return h.wholePopulation(ctx, operation, access.Location{
		PluginID: pop.Plugin, Route: connectionRoute(pop.Connection), Reference: ref,
	})
}

// A watch of a connection that names no type follows only history. The scopes
// below belong to the entry's immutable copy of the request.
func (h *Hub) liveDemandOf(ctx context.Context, operation string, e *entry, reach access.Reach) []liveWant {
	changes := &e.changes
	if changes.Recorded || h.wholePopulation == nil || !permitsRoot(ctx, e.admission, changes.Root) {
		return nil
	}
	var want []liveWant
	add := func(key access.Key, typ string, scope resourcev2.QueryScope) {
		pop := LivePopulation{Plugin: key.Plugin, Connection: key.Connection, Type: typ, Scope: scope}
		if key == access.HostKey() || !pop.eligible(reach) {
			return
		}
		id := pop.text()
		if !wantsLive(want, id) && h.provesLive(ctx, operation, &pop) {
			want = append(want, liveWant{id: id, pop: pop})
		}
	}
	for i := range changes.Connections {
		connection := &changes.Connections[i]
		for _, typ := range connection.Types {
			add(access.Key{Plugin: connection.PluginID, Connection: connection.Connection}, typ, connection.Scope)
		}
	}
	if root := changes.Root; root != nil && root.Target.Reference != nil {
		address := root.Target.Reference.Address
		add(rootKey(root), address.Type, queryScopeOf(address.Scope))
	}
	slices.SortFunc(want, func(a, b liveWant) int { return strings.Compare(a.id, b.id) })
	return want
}

// queryScopeOf is the scope that selects exactly the values of an address.
func queryScopeOf(entries []resourcev2.ScopeEntry) resourcev2.QueryScope {
	if len(entries) == 0 {
		return nil
	}
	scope := make(resourcev2.QueryScope, len(entries))
	for i, entry := range entries {
		values := []string{entry.Value}
		scope[i] = resourcev2.ScopeConstraint{Dimension: entry.Dimension, Match: resourcev2.ScopeOneOf, Values: &values}
	}
	return scope
}

func sameWants(a, b []liveWant) bool {
	return slices.EqualFunc(a, b, func(x, y liveWant) bool { return x.id == y.id })
}

func (s *liveSources) needsProof(w liveWant) {
	if s.renew == nil {
		s.renew = make(map[string]liveRenewal)
	}
	s.renew[w.id] = liveRenewal{pop: w.pop, prompted: false}
}

// The reach worker has no admission. Preserve each still-eligible proof and its
// opening independently. A refused or ended source needs a new proof only when
// its own decision changes, not on an unchanged partial-reach retry.
func (r *registry) applyLiveLocked(e *entry, reach access.Reach) {
	s := e.ticks
	if s == nil {
		return
	}
	var keep []liveWant
	for i, w := range s.want {
		interest, tried := s.held[w.id]
		if !w.pop.eligible(reach) || (tried && interest == nil && w.pop.reason(e.reach) != w.pop.reason(reach)) {
			s.needsProof(w)
			if keep == nil {
				keep = make([]liveWant, i, len(s.want)-1)
				copy(keep, s.want[:i])
			}
		} else if keep != nil {
			keep = append(keep, w)
		}
	}
	prune := false
	for id, renewal := range s.renew {
		eligible := renewal.pop.eligible(reach)
		if eligible == renewal.prompted {
			continue
		}
		renewal.prompted = eligible
		s.renew[id] = renewal
		if eligible {
			// The history signature can stay empty across a reconnect. The
			// prompt belongs to this population, independent of other drops.
			r.tickLocked(e, id, r.seq)
		} else {
			prune = true
		}
	}
	if keep != nil {
		r.wantLocked(e, keep)
	} else if prune {
		r.wantLocked(e, s.want) // even an entry with no interests can have a pending prompt
	}
}

// Detach obsolete interests immediately. A cancelled opening retains only
// its charge and identity until Follow returns, never its right to publish.
func (r *registry) wantLocked(e *entry, want []liveWant) {
	s := e.ticks
	if s == nil {
		return
	}
	s.want = want
	s.notify()
	dropped := false
	for id, interest := range s.held {
		if wantsLive(want, id) {
			continue
		}
		delete(s.deferred, id)
		if interest != nil && interest.cancel != nil {
			interest.superseded = true
			interest.cancel()
			continue
		}
		delete(s.held, id)
		if interest != nil {
			// A slow release must not retain another population's slot.
			dropped = true
			r.workers.Add(1)
			go r.releaseLive(interest)
		}
	}
	if len(want) == 0 {
		delete(r.liveWaiting, e)
	}
	for _, w := range e.watches {
		w.ticks = slices.DeleteFunc(w.ticks, func(id string) bool { return !s.renew[id].prompted && !wantsLive(want, id) })
		if len(w.ticks) == 0 {
			w.nudge &^= flagLive
		}
		if dropped {
			r.wakeLocked(w)
		}
	}
}

// Each admitted read proves its own selections. It may learn about a loss before
// the pump does. The registry keeps neither the caller's context nor its deadline.
func (r *registry) establish(ctx context.Context, w *watch, reach access.Reach, signature uint64, follow bool) []liveWant {
	e := w.entry
	call, _ := invocation.FromContext(ctx)
	want := r.hub.liveDemandOf(ctx, call.Operation(), e, reach)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || !w.live || ctx.Err() != nil {
		return nil
	}
	s, caller := e.ticks, call.ID()
	if follow && slices.ContainsFunc(want, func(required liveWant) bool {
		opening := s.held[required.id]
		return opening != nil && opening.caller == caller
	}) {
		return nil // a reentrant invocation cannot wait on itself
	}
	refresh := e.signature != signature
	if !sameWants(s.want, want) {
		for _, old := range s.want {
			if !old.pop.eligible(reach) {
				s.needsProof(old)
				refresh = true
			}
		}
		for _, current := range want {
			delete(s.renew, current.id)
			refresh = refresh || !current.pop.eligible(e.reach)
		}
		r.wantLocked(e, want)
	}
	if refresh && !e.suspended() && r.dirtyLocked(e) {
		r.signal()
	}
	for _, id := range s.full {
		delete(s.held, id)
	}
	s.full = nil
	r.startLiveLocked(e, caller)
	return want
}

// A waiter takes this signal under the same lock as the coverage check. It
// rechecks just its selections, so a refusal can end the wait even if another
// listing never finishes. No signal is allocated for an ordinary page.
func (s *liveSources) notify() {
	if s.progress != nil {
		close(s.progress)
		s.progress = nil
	}
}

func (e *entry) liveCoverageLocked(want []liveWant) (bool, <-chan struct{}) {
	s := e.ticks
	pending := false
	for _, required := range want {
		interest, tried := s.held[required.id]
		if !tried && e.suspended() && wantsLive(s.want, required.id) {
			pending = true
			continue
		}
		if interest == nil || interest.ended || (interest.superseded && !wantsLive(s.want, required.id)) {
			return false, nil
		}
		pending = pending || interest.release == nil
	}
	if !pending {
		return true, nil
	}
	if s.progress == nil {
		s.progress = make(chan struct{})
	}
	return false, s.progress
}

// FollowCapacityError means that a follow needs more live interests than are
// currently available. No token or reservation is kept for a failed WatchFollow.
type FollowCapacityError struct {
	registry *registry
	window   string
	key      string
	need     int
}

func (*FollowCapacityError) Error() string { return "live source limit reached" }

// Wait reports when the caller can try the whole follow again, or false on
// cancellation or hub shutdown. Check under the same lock as slot returns:
// a return before Wait starts is not lost, and releasing the failed watch's
// own partial set cannot cause a retry loop.
func (e *FollowCapacityError) Wait(ctx context.Context) bool {
	r := e.registry
	r.mu.Lock()
	defer r.mu.Unlock()
	for !r.closed && ctx.Err() == nil {
		need := e.need
		if current := r.entries[e.key]; current != nil {
			// A page watching the same selections can keep or acquire interests
			// after the follow lets go. Joining them takes no further slots.
			for _, held := range current.ticks.held {
				if held != nil && !held.superseded && !held.ended {
					need--
				}
			}
		}
		if r.liveSlots+need <= maxLivePerHub && (e.window == "" || r.liveWindows[e.window]+need <= maxLivePerWindow) {
			return true
		}
		if r.liveReturned == nil {
			r.liveReturned = make(chan struct{})
		}
		returned := r.liveReturned
		r.mu.Unlock()
		select {
		case <-returned:
		case <-ctx.Done():
		case <-r.ctx.Done():
		}
		r.mu.Lock()
	}
	return false
}

func (r *registry) followsLive(ctx context.Context, w *watch, want []liveWant) error {
	if len(want) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for w.live && !r.closed && ctx.Err() == nil {
		covered, progress := w.entry.liveCoverageLocked(want)
		if covered {
			return nil
		}
		if progress == nil {
			if _, full := r.liveWaiting[w.entry]; full {
				var window string
				if w.principal.Kind() == invocation.KindWindow {
					window = w.owner
				}
				return &FollowCapacityError{registry: r, window: window, key: w.entry.key, need: len(want)}
			}
			return ErrFollowNotCovered
		}
		wake := w.wake
		r.mu.Unlock()
		select {
		case <-progress:
		case <-wake:
		case <-ctx.Done():
		case <-r.ctx.Done():
		}
		r.mu.Lock()
	}
	return ErrFollowNotCovered
}

// Reserve before launching each independent open. The window and hub limits
// bound the workers as well as the readers. An unfinished snapshot holds only
// its own slot; it cannot prevent another population from delivering ticks.
func (r *registry) startLiveLocked(e *entry, caller string) bool {
	if !e.live || e.suspended() || r.closed {
		return false
	}
	s := e.ticks
	_, retry := r.liveWaiting[e]
	started := false
	for _, next := range s.want {
		if _, tried := s.held[next.id]; tried || !next.pop.eligible(e.reach) {
			continue
		}
		if r.liveSlots >= maxLivePerHub || (e.principal.Kind() == invocation.KindWindow && r.liveWindows[e.principal.Owner()] >= maxLivePerWindow) {
			if r.liveWaiting == nil {
				r.liveWaiting = make(map[*entry]struct{})
			}
			r.liveWaiting[e] = struct{}{}
			return started
		}
		if s.held == nil {
			s.held = make(map[string]*liveInterest)
		}
		interest := r.reserveLiveLocked(e.principal)
		ctx, cancel := context.WithCancel(r.ctx)
		interest.caller, interest.cancel = caller, cancel
		s.held[next.id] = interest
		r.workers.Add(1)
		go r.take(ctx, e, next, interest, retry)
		started = true
	}
	delete(r.liveWaiting, e)
	return started
}

// Charge before any host call, regardless of whether an existing list could be
// joined. The charge stays with the interest through the end of its release.
func (r *registry) reserveLiveLocked(principal invocation.Principal) *liveInterest {
	var window string
	if principal.Kind() == invocation.KindWindow {
		window = principal.Owner()
		if r.liveWindows == nil {
			r.liveWindows = make(map[string]int)
		}
		r.liveWindows[window]++
	}
	r.liveSlots++
	return &liveInterest{window: window, caller: "", cancel: nil, release: nil, ended: false, superseded: false}
}

func (r *registry) returnLiveLocked(interest *liveInterest) {
	r.liveSlots--
	if window := interest.window; window != "" {
		r.liveWindows[window]--
		if r.liveWindows[window] == 0 {
			delete(r.liveWindows, window)
		}
	}
	if r.closed {
		return
	}
	if r.liveReturned != nil {
		close(r.liveReturned)
		r.liveReturned = nil
	}
	// A hub/window refusal is not a host failure. Retry only on a returned
	// slot; a suspended entry checks for room when its reach is applied.
	for e := range r.liveWaiting {
		if r.startLiveLocked(e, "") {
			break
		}
	}
}

func (r *registry) releaseLive(interest *liveInterest) {
	defer r.workers.Done()
	interest.release()
	r.mu.Lock()
	r.returnLiveLocked(interest)
	r.mu.Unlock()
}

// Recheck the applied reach at dispatch: a read that proved demand before a
// refresh completed cannot reopen a population that the refresh just removed.
func (r *registry) take(ctx context.Context, e *entry, next liveWant, interest *liveInterest, retry bool) {
	defer r.workers.Done()
	r.mu.Lock()
	principal := e.principal
	allowed := e.live && !r.closed && !e.suspended() && !interest.superseded && next.pop.eligible(e.reach)
	r.mu.Unlock()

	id := next.id
	var release func()
	var err error
	if allowed {
		release, err = r.hub.ticks.Follow(ctx, principal, next.pop,
			func() { r.liveNotice(e, id, interest, false) },
			func() { r.liveNotice(e, id, interest, true) })
	}
	full := err != nil && resourcev2.ErrorCode(err) == "RESOURCE_LIMIT"
	r.mu.Lock()
	defer r.mu.Unlock()
	s := e.ticks
	defer s.notify()
	interest.cancel()
	if release != nil && err == nil && !interest.ended && !interest.superseded {
		interest.caller, interest.cancel, interest.release = "", nil, release
		if retry {
			r.markLiveLocked(e, id)
		}
		return
	}
	if release != nil && !interest.ended {
		r.mu.Unlock()
		release()
		r.mu.Lock()
	}
	if !allowed || interest.superseded {
		delete(s.held, id)
	} else {
		s.held[id] = nil
		if full {
			s.full = append(s.full, id)
		}
	}
	r.returnLiveLocked(interest)
	if !allowed || interest.superseded {
		// The refresh may have completed or demand returned while the old
		// identity was unwinding. Reconsider it only after returning the slot.
		r.startLiveLocked(e, "")
	}
}

// A terminal notice is also a coverage change. Wake parked readers even when
// there is no historical signature change and no nudge interval has elapsed.
func (r *registry) liveNotice(e *entry, id string, interest *liveInterest, ended bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := e.ticks
	if ended {
		interest.ended = true
	}
	if s.held[id] != interest || interest.superseded {
		return
	}
	if ended {
		if interest.release != nil {
			s.held[id] = nil
			r.returnLiveLocked(interest)
		} else {
			interest.cancel()
		}
		s.notify()
		for _, w := range e.watches {
			r.wakeLocked(w)
		}
	}
	r.markLiveLocked(e, id)
}

func (r *registry) markLiveLocked(e *entry, id string) {
	s := e.ticks
	if e.suspended() {
		if s.deferred == nil {
			s.deferred = make(map[string]uint64)
		}
		s.deferred[id] = r.seq
		return
	}
	if r.tickLocked(e, id, r.seq) {
		r.signal()
	}
}

func (r *registry) replayTicksLocked(e *entry) {
	if e.ticks == nil {
		return
	}
	for id, order := range e.ticks.deferred {
		if wantsLive(e.ticks.want, id) {
			r.tickLocked(e, id, order)
		}
	}
	e.ticks.deferred = nil
	// The current reach has now been indexed. Resume any acquisitions
	// deferred while the entry was suspended and wake their callers.
	r.startLiveLocked(e, "")
	e.ticks.notify()
}

// Keep live-only nudges distinct from commits until delivery. Coalesce repeated
// marks, but never let a read acknowledge a later tick of the same population.
func (r *registry) tickLocked(e *entry, id string, order uint64) bool {
	wake := false
	for _, w := range e.watches {
		if w.order > order {
			continue
		}
		w.tickSeq++
		if !slices.Contains(w.ticks, id) {
			w.ticks = append(w.ticks, id)
		}
		if w.interested() && w.nudge&flagLive == 0 {
			w.nudge |= flagLive
			r.queueLocked(w)
			wake = true
		}
	}
	return wake
}
