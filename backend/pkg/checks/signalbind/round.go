package signalbind

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

const (
	// roundEvery is how long after the start of a round the next one starts, and soonest how soon a change can bring it.
	roundEvery = time.Minute
	soonest    = 10 * time.Second
	// roundLimit is how long a round may take: what it has not read by then is given up.
	roundLimit = time.Minute
	// maxReads is how many reads of values a round makes, over all connections, and maxMembers the most subjects of a
	// type that they can hold.
	maxReads   = 48
	maxMembers = maxReads * signals.MaxSubjects
	// maxInFlight is how many calls are in the hub at once, of which one of a connection.
	maxInFlight = 2
	// readSpacing is the least time between the starts of two reads.
	readSpacing = time.Second
	// minCadence is how often a signal is read that does not ask to be read less often.
	minCadence = time.Minute
	// windowSteps is the most steps of the grid of a window, which keeps a batch of the largest within the points an
	// answer holds.
	windowSteps = 31
	// staleAfter is how many cadences old a read or a sample of a window may be and still say something, and
	// currentStaleAfter how many old a current value may be.
	staleAfter        = 2
	currentStaleAfter = 3
	// halves is what a batch that is too large is cut into.
	halves = 2
)

// member is one subject of a type in a round. It is a copy: the round keeps nothing that the adapter lent.
type member struct {
	key       string
	reference resourcev2.ResourceReference
}

// population is one type of one connection as a round found it.
type population struct {
	// members are the subjects that the round could read, the first by key, and total how many the type has.
	members []member
	total   int
	current func() error
}

// catalog is one catalog of a type of one connection: for its current values, or for its windows.
type catalog struct {
	population *population
	window     bool
	answer     hubsignals.Catalog
	err        error
	// answered says that the catalog came back.
	answered bool
}

// planned is one connection in a round.
type planned struct {
	id         string
	held       *connection
	generation uint64
	route      Route
	ctx        context.Context //nolint:containedctx // The calls of one round for one connection.
	cancel     context.CancelFunc
	// serves says that the plugin of the connection serves signals.
	serves bool
	groups []*plannedGroup
	// watch is what is held of the events of the connection, and nil when no check reads any.
	watch *watch
	// asking counts the catalogs of types that have not come, and left the calls that have not ended. judge says that the
	// checks are to judge their objects again.
	asking, left    int
	judge, finished bool
}

// noPlace is the place of a batch that the budget does not reach.
const noPlace = -1

// plannedGroup is one group in a round.
type plannedGroup struct {
	key        groupKey
	group      *group
	population *population
	catalog    *catalog
	batches    [][]member
	// places are those of the batches in the order the round takes them, and placeless says that none is given before
	// a catalog names a source.
	places    []int
	placeless bool
	// beyond counts the subjects past those that a round can hold, and unread are the batches that this one does not
	// read.
	beyond int
	unread [][]member
	// cadence is how often the signal is read at least, and interval the least time its source asks between reads.
	cadence, interval time.Duration
	unit              unit.ID
}

// job is one call of a round: the catalog of a type or of the events of a connection, or the read of a batch of a group.
type job struct {
	conn    *planned
	catalog *catalog
	group   *plannedGroup
	watch   *watch
	members []member
	at      time.Time
	grid    *signals.Window
	// stamp is when the batch was last read, and place its place in the round.
	stamp time.Time
	place int
}

// result is a call that ended.
type result struct {
	job     *job
	catalog hubsignals.Catalog
	current hubsignals.Answer
	window  hubsignals.ReadAnswer
	err     error
}

// round is one pass over what the checks read.
type round struct {
	started time.Time
	conns   []*planned
	queue   []*job
	// expired says that the round is past its limit and starts nothing more.
	expired  bool
	inFlight int
	busy     map[*planned]bool
	// taken counts the reads of the budget that are given out.
	taken int
}

// alarm is the one timer of the loop.
type alarm struct {
	fires <-chan time.Time
	at    time.Time
}

// set arms the timer for wake, and disarms it for a zero one. One that is armed for wake already is kept.
func (a *alarm) set(clock checks.Clock, now, wake time.Time) {
	switch {
	case wake.IsZero():
		a.fires, a.at = nil, wake
	case !wake.Equal(a.at):
		a.fires, a.at = clock.After(wake.Sub(now)), wake
	}
}

// run is the loop: it runs while a check reads a signal of some connection, and runs the rounds.
func (b *Binder) run() {
	var r *round
	var early bool
	var timer alarm
	stop := b.ctx.Done()
	for {
		// What no check reads any more is dropped before anything else is done.
		early = b.reconcile() || early
		now := b.config.Clock.Now()
		due := b.tend(now)
		var wake time.Time
		if r != nil {
			wake = b.advance(r, now)
		}
		switch {
		case r != nil && r.over():
			b.end(r)
			r = nil
			continue
		case r == nil:
			exit, empty := b.idle()
			if exit {
				return
			}
			if empty {
				continue
			}
			if wake = b.nextRound(early); !now.Before(wake) {
				early, b.lastRound = false, now
				r = b.plan(now)
				continue
			}
		}
		b.reword()
		timer.set(b.config.Clock, now, earliest(wake, due))
		select {
		case <-b.poke:
		case ended := <-b.done:
			b.apply(r, &ended)
		case <-timer.fires:
			timer.at = time.Time{}
		case <-stop:
			stop = nil
			b.shut()
		}
	}
}

// nextRound is when the next round starts, which a change brings forward.
func (b *Binder) nextRound(early bool) time.Time {
	if early {
		return b.lastRound.Add(soonest)
	}
	return b.lastRound.Add(roundEvery)
}

func (r *round) over() bool { return len(r.queue) == 0 && r.inFlight == 0 }

// idle ends the loop when there is nothing to read. empty says that nothing is held yet, but a connection changed since
// the loop last looked.
func (b *Binder) idle() (bool, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	empty := len(b.connections) == 0
	exit := b.closed || empty && len(b.changed) == 0
	if exit {
		b.running = false
	}
	return exit, empty
}

// reconcile asks the engine what it reads of the connections that changed, and drops what no check reads any more
// before anything else is done. It reports whether the next round is to be brought forward.
func (b *Binder) reconcile() bool {
	b.mu.Lock()
	ids := slices.Sorted(maps.Keys(b.changed))
	clear(b.changed)
	for _, id := range ids {
		delete(b.stopped, id)
	}
	hurry := b.hurry
	b.hurry = false
	b.mu.Unlock()
	for _, id := range ids {
		route, connected := b.config.Host.Route(id)
		var reads []checks.Read
		if connected {
			reads = b.engine.Reads(id)
		}
		hurry = b.hold(id, route, reads) || hurry
	}
	return hurry
}

// hold makes what is held of a connection match what is read of it, and reports whether its groups changed.
func (b *Binder) hold(id string, route Route, reads []checks.Read) bool {
	wanted := make(map[groupKey][]use)
	var events []checks.Read
	for _, read := range reads {
		switch declared := read.Binding; {
		case declared.Metric != nil:
			key := groupKey{typ: read.Type, signal: declared.Metric.Signal, window: read.Window}
			wanted[key] = append(wanted[key], use{check: read.Check, binding: read.Name})
		case declared.Events != nil:
			events = append(events, read)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	// It was stopped after the loop took it: what was asked of it since may be of what it was.
	if b.stopped[id] {
		return false
	}
	c := b.connections[id]
	changed := false
	// What was read through another route is of another connection.
	if c != nil && (c.route != route || len(wanted) == 0 && len(events) == 0 || b.closed) {
		if c.events != nil {
			c.events.forget()
		}
		c.cancel()
		delete(b.connections, id)
		c, changed = nil, true
	}
	if len(wanted) == 0 && len(events) == 0 || b.closed {
		return changed
	}
	if c == nil {
		c = &connection{
			route: route, groups: make(map[groupKey]*group), events: nil, ctx: nil, cancel: nil, generation: 0, unreached: nil,
			slow: false, words: "",
		}
		c.ctx, c.cancel = context.WithCancel(b.ctx)
		b.connections[id] = c
	}
	listening := c.events != nil
	b.holdEvents(id, c, events)
	held := len(c.groups)
	maps.DeleteFunc(c.groups, func(key groupKey, _ *group) bool { return wanted[key] == nil })
	changed = changed || len(c.groups) != held || listening != (c.events != nil)
	for key, uses := range wanted {
		if g := c.groups[key]; g != nil {
			g.uses = uses
			continue
		}
		c.groups[key] = &group{
			uses: uses, values: make(map[string]reading), reports: nil, refused: refused{reason: "", source: "", at: time.Time{}},
			source: access.Key{Plugin: "", Connection: ""}, subjects: 0, since: b.config.Clock.Now(), landed: time.Time{},
		}
		changed = true
	}
	return changed
}

// plan takes what a round reads from the engine's reads and the adapter as they are, gives its batches their places in
// the budget, and queues the catalogs.
func (b *Binder) plan(now time.Time) *round {
	r := &round{started: now, conns: b.snapshot(), queue: nil, expired: false, inFlight: 0, busy: make(map[*planned]bool), taken: 0}
	for _, c := range r.conns {
		b.populate(c, now)
		b.unreached(c, now)
	}
	b.grant(r)
	for _, c := range r.conns {
		if c.watch != nil && b.survey(c) {
			r.queue = append(r.queue, &job{
				conn: c, catalog: nil, group: nil, watch: c.watch, members: nil, at: now, grid: nil, stamp: time.Time{}, place: 0,
			})
			c.left++
		}
		b.catalogs(r, c, now)
	}
	for _, c := range r.conns {
		if c.asking == 0 {
			b.queueReads(r, c, now)
		}
	}
	return r
}

// snapshot lists the connections that are held, by id, with their groups in order.
func (b *Binder) snapshot() []*planned {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]*planned, 0, len(b.connections))
	// By id, and after them those whose catalog did not come in time, which would hold the others up.
	ids := slices.Sorted(maps.Keys(b.connections))
	slices.SortStableFunc(ids, func(a, z string) int {
		switch slow := b.connections[a].slow; {
		case slow == b.connections[z].slow:
			return 0
		case slow:
			return 1
		}
		return -1
	})
	for _, id := range ids {
		c := b.connections[id]
		p := &planned{
			id: id, held: c, generation: c.generation, route: c.route, ctx: nil, cancel: nil, serves: false, groups: nil,
			watch: c.events, asking: 0, left: 0, judge: false, finished: false,
		}
		p.ctx, p.cancel = context.WithCancel(c.ctx)
		for _, key := range slices.SortedFunc(maps.Keys(c.groups), compareGroups) {
			g := c.groups[key]
			p.groups = append(p.groups, &plannedGroup{
				key: key, group: g, population: nil, catalog: nil, batches: nil, places: nil, beyond: 0, unread: nil,
				// What had no source to read it last takes no place until a catalog names one.
				placeless: g.refused.source == ReasonUnsupported || g.refused.source == ReasonDenied ||
					g.refused.source == ReasonNoProvider,
				cadence: minCadence, interval: 0, unit: unit.None,
			})
		}
		out = append(out, p)
	}
	return out
}

// populate lists the subjects of each type of a connection, copying of each what a read needs. A type that the adapter
// cannot list is read nothing of this round. What is held of subjects that are gone is dropped.
func (b *Binder) populate(c *planned, now time.Time) {
	c.serves = b.config.Host.Serves(c.route.Key.Plugin)
	listed := make(map[string]*population)
	groups := c.groups[:0]
	for _, g := range c.groups {
		p, seen := listed[g.key.typ]
		if !seen {
			p = b.list(c, g.key.typ)
			listed[g.key.typ] = p
			if p == nil {
				// What was read of it grows old, which the checks are to hear of.
				c.judge = true
			}
		}
		if p == nil {
			continue
		}
		g.population = p
		g.batches = slices.Collect(slices.Chunk(p.members, signals.MaxSubjects))
		g.beyond = p.total - len(p.members)
		groups = append(groups, g)
		b.prune(g, p, now)
	}
	c.groups = groups
}

// list lists a type, and keeps of it the subjects that a round could read: the first by key, and how many there are.
func (b *Binder) list(c *planned, typ string) *population {
	// Taken before the listing, so that a population that is replaced while it is listed fails.
	p := &population{members: nil, total: 0, current: b.config.Host.Population(c.id, typ)}
	byKey := func(a, b member) int { return strings.Compare(a.key, b.key) }
	err := b.config.Inputs.Subjects(c.ctx, c.route.Connection, typ, func(batch []checks.Subject) bool {
		for i := range batch {
			p.members = append(p.members, memberOf(&batch[i]))
		}
		p.total += len(batch)
		if len(p.members) >= halves*maxMembers {
			slices.SortFunc(p.members, byKey)
			p.members = p.members[:maxMembers]
		}
		return true
	})
	if err != nil {
		return nil
	}
	slices.SortFunc(p.members, byKey)
	p.members = p.members[:min(len(p.members), maxMembers)]
	return p
}

func memberOf(s *checks.Subject) member {
	reference := s.Reference
	reference.Address.Scope = slices.Clone(reference.Address.Scope)
	if reference.Incarnation != nil {
		reference.Incarnation = new(*reference.Incarnation)
	}
	return member{key: s.Key, reference: reference}
}

// prune drops the readings of subjects that are gone.
func (b *Binder) prune(g *plannedGroup, p *population, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	held := g.group
	maps.DeleteFunc(held.values, func(key string, _ reading) bool {
		_, found := slices.BinarySearchFunc(p.members, key, func(m member, key string) int { return strings.Compare(m.key, key) })
		return !found
	})
	held.subjects = p.total
	// A type with no objects has all of them read, and nothing that keeps a value from one.
	if p.total == 0 {
		held.refused, held.landed = refused{reason: "", source: "", at: time.Time{}}, now
	}
}

// unreached records the saved sources of a connection that are not connected.
func (b *Binder) unreached(c *planned, now time.Time) {
	_, away := b.saved(c.route.Key)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.liveLocked(c, nil) {
		b.awayLocked(c.held, away, now)
	}
}

// saved is where the saved sources of a connection stand now: the ones that are connected and serve signals, and then
// the ones that are not connected. The host is called with no lock held.
func (b *Binder) saved(subject access.Key) ([]access.Key, []access.Key) {
	if b.config.Saved == nil {
		return nil, nil
	}
	var present, away []access.Key
	for _, binding := range b.config.Saved.Bindings(subject) {
		switch source := binding.Provider; {
		case !b.config.Host.Connected(source):
			away = append(away, source)
		case b.config.Host.Serves(source.Plugin):
			present = append(present, source)
		}
	}
	return present, away
}

// awayLocked records the saved sources of a connection that are not connected, and since when. b.mu is held.
func (b *Binder) awayLocked(c *connection, away []access.Key, now time.Time) {
	was := c.unreached
	c.unreached = make(map[access.Key]time.Time, len(away))
	for _, source := range away {
		since, ok := was[source]
		if !ok {
			since = now
		}
		c.unreached[source] = since
	}
	b.waitsLocked(c)
}

// waitsLocked says whether the list of the events of a connection waits for a saved source: one that is away, unless its
// catalog was seen in this run with no live events signal. One that was never seen may report events. b.mu is held.
func (b *Binder) waitsLocked(c *connection) {
	w := c.events
	if w == nil {
		return
	}
	waits := false
	for source := range c.unreached {
		waits = waits || !b.quiet[savedSource{subject: c.route.Key, source: source}]
	}
	if waits != w.away {
		w.away = waits
		b.noticeLocked(w)
	}
}

// grant gives the batches of a round their places in the budget: one of each connection in turn, and of a connection
// one of each group in turn. The batches past the budget are the same every round.
func (b *Binder) grant(r *round) {
	turns := make([][]*plannedGroup, len(r.conns))
	for i, c := range r.conns {
		for batch, more := 0, true; more; batch++ {
			more = false
			for _, g := range c.groups {
				if !g.placeless && batch < len(g.batches) {
					turns[i], more = append(turns[i], g), true
				}
			}
		}
	}
	for turn, more := 0, true; more; turn++ {
		more = false
		for i, c := range r.conns {
			if turn < len(turns[i]) {
				more = true
				b.place(r, c, turns[i][turn])
			}
		}
	}
}

// place gives the next batch of a group a place, or says that the round does not read it.
func (b *Binder) place(r *round, c *planned, g *plannedGroup) {
	if r.taken >= maxReads {
		b.cut(c, g, g.batches[len(g.places)])
		g.places = append(g.places, noPlace)
		return
	}
	g.places = append(g.places, r.taken)
	r.taken++
}

// cut drops what was held of the subjects of a batch that the budget does not reach.
func (b *Binder) cut(c *planned, g *plannedGroup, members []member) {
	g.unread = append(g.unread, members)
	b.drop(c, g, members)
}

// catalogs queues the catalog of each type of a connection, one for the current values that its checks read and one
// for its windows: the claim that answers one may not answer the other.
func (b *Binder) catalogs(r *round, c *planned, now time.Time) {
	if !c.serves {
		return
	}
	type shape struct {
		typ    string
		window bool
	}
	asked := make(map[shape]*catalog)
	for _, g := range c.groups {
		if len(g.batches) == 0 {
			continue
		}
		of := shape{typ: g.key.typ, window: g.key.window > 0}
		if asked[of] == nil {
			asked[of] = &catalog{
				population: g.population, window: of.window, answer: hubsignals.Catalog{Descriptors: nil, Failures: nil}, err: nil,
				answered: false,
			}
			r.queue = append(r.queue, &job{
				conn: c, catalog: asked[of], group: nil, watch: nil, members: g.population.members[:1], at: now, grid: nil, stamp: time.Time{},
				place: 0,
			})
			c.asking++
			c.left++
		}
		g.catalog = asked[of]
	}
}

// live says that what a call was made for is still held: its connection, and its group for a read.
func (b *Binder) live(c *planned, g *plannedGroup) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.liveLocked(c, g)
}

// liveJob is live for the call of a job, which may be for the events of its connection.
func (b *Binder) liveJob(j *job) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.liveLocked(j.conn, j.group) && (j.watch == nil || j.conn.held.events == j.watch)
}

func (b *Binder) liveLocked(c *planned, g *plannedGroup) bool {
	held := b.connections[c.id]
	if held != c.held || held.generation != c.generation {
		return false
	}
	return g == nil || held.groups[g.key] == g.group
}

// advance moves a round on as far as it can without waiting, and returns when it is to be moved on though no call ended:
// when a read may start, or the limit of the round. It is zero for a round that only waits for its calls.
func (b *Binder) advance(r *round, now time.Time) time.Time {
	limit := r.started.Add(roundLimit)
	if !now.Before(limit) {
		b.expire(r)
		limit = time.Time{}
	}
	if wait := b.dispatch(r, now); wait > 0 && now.Add(wait).Before(limit) {
		return now.Add(wait)
	}
	return limit
}

// expire gives up what a round has not read: the calls in the hub are ended, and no other is made. What is left is
// said to be over the limit, and is read first in the next round.
func (b *Binder) expire(r *round) {
	if r.expired {
		return
	}
	r.expired = true
	for _, j := range r.queue {
		j.conn.left--
		if j.group != nil {
			j.group.unread = append(j.group.unread, j.members)
		}
	}
	r.queue = nil
	for _, c := range r.conns {
		c.cancel()
		c.judge = true
		// The batches of a connection whose catalogs have not all come were never queued.
		if c.asking > 0 {
			missUnqueued(c)
		}
	}
}

func missUnqueued(c *planned) {
	for _, g := range c.groups {
		for batch, place := range g.places {
			if place != noPlace {
				g.unread = append(g.unread, g.batches[batch])
			}
		}
	}
}

// dispatch starts the calls of the queue that may start: one of a connection, two in all, and reads a second apart.
func (b *Binder) dispatch(r *round, now time.Time) time.Duration {
	for i := 0; i < len(r.queue); {
		j := r.queue[i]
		if !b.liveJob(j) {
			r.queue = slices.Delete(r.queue, i, i+1)
			j.conn.left--
			continue
		}
		if r.inFlight >= maxInFlight || r.busy[j.conn] {
			i++
			continue
		}
		if j.group != nil {
			if wait := b.lastRead.Add(readSpacing).Sub(now); wait > 0 {
				return wait
			}
			b.lastRead = now
			j.at = now
			if window := j.group.key.window; window > 0 {
				j.grid = grid(now, window, j.group.interval)
			}
		}
		r.queue = slices.Delete(r.queue, i, i+1)
		r.inFlight++
		r.busy[j.conn] = true
		b.work.Go(func() { b.done <- b.call(j) })
	}
	return 0
}

// grid is the points a window is read at: whole steps of whole seconds, at most windowSteps of them unless the source
// asks for longer ones, never shorter than the source's least interval, and ending at the newest step that is over, as a
// source may date a period at its start.
func grid(now time.Time, window, interval time.Duration) *signals.Window {
	step := atLeast(atLeast(window, windowSteps*time.Second)/windowSteps, time.Second)
	if interval > 0 {
		step = atLeast(step, atLeast(interval, time.Second))
	}
	steps := int64(atLeast(window, step) / step)
	to := now.UnixMicro()
	to -= to%step.Microseconds() + step.Microseconds()
	return &signals.Window{From: to - steps*step.Microseconds(), To: to, Step: step.Microseconds()}
}

// atLeast is the shortest multiple of unit that is not shorter than d.
func atLeast(d, unit time.Duration) time.Duration {
	if over := d % unit; over != 0 {
		d += unit - over
	}
	return d
}

// call asks the hub. It runs on a goroutine of its own.
func (b *Binder) call(j *job) result {
	out := result{
		job: j, catalog: hubsignals.Catalog{Descriptors: nil, Failures: nil},
		current: hubsignals.Answer{Frames: nil, NoData: nil},
		window: hubsignals.ReadAnswer{
			Answer: hubsignals.Answer{Frames: nil, NoData: nil}, Summaries: nil, NextCursor: "",
			Truncated: signals.Truncation{Truncated: false, Causes: nil},
		},
		err: nil,
	}
	subjects := make([]signals.QuerySubject, len(j.members))
	for i := range j.members {
		subjects[i] = signals.QuerySubject{PluginID: j.conn.route.Key.Plugin, Subject: resourcev2.Subject{
			Route: resourcev2.AccessRoute{Connection: j.conn.route.Key.Connection}, Reference: &j.members[i].reference, Part: nil,
		}}
	}
	ctx := j.conn.ctx
	if j.watch != nil {
		out.catalog, out.err = b.config.Hub.Catalog(ctx, b.caller, hubsignals.CatalogRequest{Subject: wholeOf(j.conn.route), Current: nil, Window: nil, Live: true})
		return out
	}
	if j.group == nil {
		out.catalog, out.err = b.config.Hub.Catalog(ctx, b.caller, hubsignals.CatalogRequest{
			Subject: subjects[0], Current: j.catalog.population.current, Window: shapeOf(j.catalog.window), Live: false,
		})
		return out
	}
	query := hubsignals.QueryRequest{
		Subjects: subjects, Signals: []string{j.group.key.signal},
		Window:  signals.ReadWindow{Current: nil, Range: j.grid, Rows: nil},
		Current: j.group.population.current, Background: true,
	}
	if j.grid == nil {
		age := min(currentStaleAfter*j.group.cadence, signals.MaxInterval)
		query.Window.Current = &signals.CurrentRead{At: j.at.UnixMicro(), MaxSampleAge: age}
		out.current, out.err = b.config.Hub.Query(ctx, b.caller, query)
		return out
	}
	out.window, out.err = b.config.Hub.Read(ctx, b.caller, hubsignals.ReadRequest{
		QueryRequest: query, MaxBytes: 0, MaxRows: 0, Cursor: "", Mode: hubsignals.ReadSummary,
	})
	return out
}

// shapeOf is a window of the shape of a read, which says which claim answers it.
func shapeOf(window bool) *signals.ReadWindow {
	if window {
		return &signals.ReadWindow{Current: nil, Range: &signals.Window{From: 0, To: 0, Step: 0}, Rows: nil}
	}
	return &signals.ReadWindow{Current: &signals.CurrentRead{At: 0, MaxSampleAge: 0}, Range: nil, Rows: nil}
}

// apply takes what a call brought.
func (b *Binder) apply(r *round, ended *result) {
	j := ended.job
	r.inFlight--
	delete(r.busy, j.conn)
	j.conn.left--
	live := b.liveJob(j)
	switch {
	case !live:
	case j.watch != nil:
		if !r.expired {
			b.followed(j, ended)
		}
	case j.group == nil:
		if !r.expired {
			b.answered(r, j, ended)
		}
	case j.conn.ctx.Err() != nil:
		j.group.unread = append(j.group.unread, j.members)
	case ended.err != nil && hubsignals.ClassOf(ended.err) == hubsignals.ClassTooLarge && len(j.members) > 1:
		b.halve(r, j)
	case j.group.population.current() != nil:
		b.drop(j.conn, j.group, j.members)
	default:
		b.store(j, ended, r.started)
	}
	if live && j.conn.left == 0 {
		b.finish(j.conn, r.started)
	}
}

// answered takes a catalog of a connection, and queues the reads of the connection once all of them have come. After
// one that a source did not answer in time, no other of the connection is asked for in the round: each is answered as
// that one was.
func (b *Binder) answered(r *round, j *job, ended *result) {
	c := j.conn
	j.catalog.answer, j.catalog.err, j.catalog.answered = ended.catalog, ended.err, true
	c.asking--
	b.giveUp(r, c, ended)
	if c.asking == 0 {
		b.queueReads(r, c, b.config.Clock.Now())
	}
}

// followed takes the catalog of the events of a connection. It does not name what applies to objects alone, so it
// stands in for the catalog of no type: each is asked for itself.
func (b *Binder) followed(j *job, ended *result) {
	// What is away is read again: it may have left while the catalog was asked.
	present, away := b.saved(j.conn.route.Key)
	b.follow(j, ended.catalog, ended.err, present, away)
	b.mark(j.conn, timedOut(&ended.catalog, ended.err))
}

// timedOut says that a source did not describe itself in time: the call failed so, or the catalog says so of one of
// its sources.
func timedOut(of *hubsignals.Catalog, err error) bool {
	if err != nil {
		return hubsignals.ClassOf(err) == hubsignals.ClassDeadline
	}
	return slices.ContainsFunc(of.Failures, func(f hubsignals.CatalogFailure) bool { return f.Class == hubsignals.ClassDeadline })
}

func (b *Binder) mark(c *planned, slow bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.liveLocked(c, nil) {
		c.held.slow = slow
	}
}

// giveUp asks for no other catalog of a connection in the round once its source has not answered one in time: each is
// answered as that one was.
func (b *Binder) giveUp(r *round, c *planned, ended *result) {
	slow := timedOut(&ended.catalog, ended.err)
	b.mark(c, slow)
	if !slow {
		return
	}
	// The catalog of the events is the first call of its connection, so it is never among those that are left, and what
	// the catalog of a type says is matched to no session.
	r.queue = slices.DeleteFunc(r.queue, func(other *job) bool {
		if other.conn != c || other.catalog == nil {
			return false
		}
		other.catalog.answer, other.catalog.err, other.catalog.answered = ended.catalog, ended.err, true
		c.asking--
		c.left--
		return true
	})
}

// halve queues the two halves of a batch that was too large in its place, within the budget, which cuts from the end
// of the queue.
func (b *Binder) halve(r *round, j *job) {
	half := len(j.members) / halves
	parts := make([]*job, 0, halves)
	for _, members := range [][]member{j.members[:half], j.members[half:]} {
		parts = append(parts, &job{
			conn: j.conn, catalog: nil, group: j.group, watch: nil, members: members, at: time.Time{}, grid: nil, stamp: j.stamp,
			place: j.place,
		})
		j.conn.left++
	}
	// Ahead of what was read as long ago and has the same place, so that a batch is read to its end.
	r.queue = slices.Insert(r.queue, 0, parts...)
	r.order()
	r.taken += halves
	for ; r.taken > maxReads; r.taken-- {
		dropped := r.queue[len(r.queue)-1]
		r.queue = r.queue[:len(r.queue)-1]
		// What was read of them still answers until it grows old.
		dropped.group.unread = append(dropped.group.unread, dropped.members)
		dropped.conn.left--
		if dropped.conn.left == 0 && dropped.conn != j.conn {
			b.finish(dropped.conn, r.started)
		}
	}
}

// order puts the catalogs of the queue first, and then the reads: those of the batches that were read longest ago, and
// among those read as long ago in the order of their places.
func (r *round) order() {
	read := func(j *job) int {
		if j.group == nil {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(r.queue, func(a, b *job) int {
		return cmp.Or(cmp.Compare(read(a), read(b)), a.stamp.Compare(b.stamp), cmp.Compare(a.place, b.place))
	})
}

func (b *Binder) drop(c *planned, g *plannedGroup, members []member) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.liveLocked(c, g) {
		return
	}
	for i := range members {
		delete(g.group.values, members[i].key)
	}
	c.judge = true
}

// store replaces the readings of a batch with what its read brought.
func (b *Binder) store(j *job, ended *result, started time.Time) {
	read := &batchRead{at: j.at, cadence: j.group.cadence, unit: j.group.unit, from: 0, to: 0, points: 0, round: started}
	if j.grid != nil {
		read.from, read.to, read.points = j.grid.From, j.grid.To, int((j.grid.To-j.grid.From)/j.grid.Step)+1
	}
	out := newResults(read, j.members)
	j.conn.judge = true
	if ended.err != nil {
		reason, source := refusal(ended.err)
		for i := range out.readings {
			out.readings[i].reason, out.readings[i].source = reason, source
		}
	} else {
		byAddress := make(map[string]int, len(j.members))
		for i := range j.members {
			key, err := resourcev2.AddressKey(j.members[i].reference.Address)
			if err == nil {
				byAddress[key] = i
			}
		}
		if j.grid == nil {
			out.current(&ended.current, byAddress)
		} else {
			out.window(&ended.window, byAddress)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.liveLocked(j.conn, j.group) {
		return
	}
	for i := range j.members {
		j.group.group.values[j.members[i].key] = out.readings[i]
	}
	j.group.group.landed = b.config.Clock.Now()
}

// claimOf is the claim that a catalog selected for a signal.
func claimOf(of *hubsignals.Catalog, signal string) (*hubsignals.Claim, bool) {
	for i := range of.Descriptors {
		if claim := &of.Descriptors[i].Selected; claim.Descriptor.ID == signal {
			return claim, true
		}
	}
	return nil, false
}

// resolve reads of its catalog how a group is read, and reports false for a group that cannot be: why is then held
// for the whole type.
func (b *Binder) resolve(c *planned, g *plannedGroup, now time.Time) bool {
	if !c.serves {
		b.refuse(c, g, refused{reason: check.ReasonUnavailable, source: ReasonNoProvider, at: now})
		return false
	}
	claim, claims := claimOf(&g.catalog.answer, g.key.signal)
	out := refused{reason: check.ReasonMissing, source: ReasonUnsupported, at: now}
	switch {
	case g.catalog.err != nil:
		out.reason, out.source = refusal(g.catalog.err)
	case claims && claim.Status != signals.StatusOK:
		out.reason, out.source = claimed(claim.Status)
	case claims && g.takes(&claim.Descriptor):
		g.interval, g.unit = claim.Descriptor.MinInterval, claim.Descriptor.Unit
		g.cadence = max(minCadence, g.interval)
		b.rebind(c, g, claim.Provider)
		return true
	case claims:
	case len(g.catalog.answer.Failures) > 0:
		out.reason, out.source = check.ReasonUnavailable, ReasonUnavailable
	}
	b.refuse(c, g, out)
	return false
}

// takes says that a claim answers the group's read. A window shorter than the source's least step has no grid.
func (g *plannedGroup) takes(descriptor *signals.Descriptor) bool {
	_, answers := descriptor.FrameKind(*shapeOf(g.key.window > 0))
	return answers && (g.key.window == 0 || descriptor.MinInterval <= g.key.window)
}

// rebind records the source of a group, and drops what another one said.
func (b *Binder) rebind(c *planned, g *plannedGroup, source access.Key) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.liveLocked(c, g) {
		return
	}
	held := g.group
	if held.source != source && held.source != (access.Key{Plugin: "", Connection: ""}) {
		held.forget()
		c.judge = true
	}
	held.source, held.refused = source, refused{reason: "", source: "", at: time.Time{}}
}

func (b *Binder) refuse(c *planned, g *plannedGroup, why refused) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.liveLocked(c, g) {
		return
	}
	clear(g.group.values)
	g.group.refused, g.group.landed = why, why.at
	c.judge = true
}

// queueReads queues the reads of a connection: of each group that has a source, the batches that have a place and are
// due.
func (b *Binder) queueReads(r *round, c *planned, now time.Time) {
	for _, g := range c.groups {
		if len(g.batches) == 0 || c.serves && !g.catalog.answered || !b.live(c, g) || !b.resolve(c, g, now) {
			continue
		}
		// A group that had no source when the round was planned takes what is left of the budget.
		for len(g.places) < len(g.batches) {
			b.place(r, c, g)
		}
		b.queueDue(r, c, g)
	}
	r.order()
	if c.left == 0 {
		b.finish(c, r.started)
	}
}

func (b *Binder) queueDue(r *round, c *planned, g *plannedGroup) {
	for batch, members := range g.batches {
		if g.places[batch] == noPlace {
			continue
		}
		stamp := b.stamp(c, g, members)
		// One that was read too lately keeps its place and its values.
		if !stamp.IsZero() && r.started.Sub(stamp) < g.interval {
			continue
		}
		r.queue = append(r.queue, &job{
			conn: c, catalog: nil, group: g, watch: nil, members: members, at: time.Time{}, grid: nil, stamp: stamp, place: g.places[batch],
		})
		c.left++
	}
}

// stamp is the start of the round that last read a batch, and zero for one of which nothing is held.
func (b *Binder) stamp(c *planned, g *plannedGroup, members []member) time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	var latest time.Time
	if !b.liveLocked(c, g) {
		return latest
	}
	for i := range members {
		if held, ok := g.group.values[members[i].key]; ok && held.read.round.After(latest) {
			latest = held.read.round
		}
	}
	return latest
}

// finish records what the round found of a connection and has the checks judge their objects again.
func (b *Binder) finish(c *planned, started time.Time) {
	if c.finished {
		return
	}
	c.finished = true
	if c.watch != nil {
		b.recheck(c, started)
	}
	checkIDs := b.report(c, started)
	if len(checkIDs) > 0 {
		b.engine.Rejudge(c.id, checkIDs)
	}
}

// report says of each group what keeps values from it, as it is now held, and returns the checks that are to judge.
func (b *Binder) report(c *planned, started time.Time) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.connections[c.id] != c.held || c.held.generation != c.generation {
		return nil
	}
	var checkIDs []string
	if c.judge {
		for _, g := range c.held.groups {
			checkIDs = appendChecks(checkIDs, g.uses)
		}
	}
	for _, g := range c.groups {
		if c.held.groups[g.key] == g.group {
			g.group.tally(g, b.config.Clock.Now(), started)
		}
	}
	slices.Sort(checkIDs)
	return checkIDs
}

// unanswered counts the subjects that the round did not read and that no reading answers for any more.
func (g *group) unanswered(planned *plannedGroup, now time.Time) int {
	n := planned.beyond
	for _, members := range planned.unread {
		for i := range members {
			if held, ok := g.values[members[i].key]; !ok || now.Sub(held.read.at) > staleAfter*held.read.cadence {
				n++
			}
		}
	}
	return n
}

// tally counts, from what the group holds, why its objects have no value after a round that planned it.
func (g *group) tally(planned *plannedGroup, now, started time.Time) {
	found := make(map[Reason]int)
	if why := g.refused.source; why != "" {
		found[why] = g.subjects
	} else {
		for _, held := range g.values {
			if held.source != "" {
				found[held.source]++
			}
		}
		if n := g.unanswered(planned, now); n > 0 {
			found[ReasonOverLimit] = n
		}
	}
	reports := make(map[Reason]tally, len(found))
	for reason, subjects := range found {
		since := started
		if was, ok := g.reports[reason]; ok {
			since = was.since
		}
		reports[reason] = tally{subjects: subjects, since: since}
	}
	g.reports = reports
}

// end finishes the connections of a round that have not been.
func (b *Binder) end(r *round) {
	for _, c := range r.conns {
		b.finish(c, r.started)
		c.cancel()
	}
}
