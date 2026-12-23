package signalbind

import (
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
	// maxReads is how many reads of values a round makes, over all connections.
	maxReads = 48
	// maxInFlight is how many calls are in the hub at once, of which one of a connection.
	maxInFlight = 2
	// readSpacing is the least time between the starts of two reads.
	readSpacing = time.Second
	// minCadence is how often a signal is read that does not ask to be read less often.
	minCadence = time.Minute
	// windowSteps is the most steps of the grid of a window, which keeps a batch of the largest within the points an
	// answer holds.
	windowSteps = 31
	// staleAfter is how many cadences old a read or a sample may be and still say something.
	staleAfter = 2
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
	members []member
	current func() error
	catalog hubsignals.Catalog
	err     error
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
	types  []*population
	groups []*plannedGroup
	// left counts the calls that have not ended, and judge says that the checks are to judge their objects again.
	left            int
	judge, finished bool
}

// plannedGroup is one group in a round.
type plannedGroup struct {
	key        groupKey
	group      *group
	population *population
	// cadence is how often the signal is read at least, and interval the least time its source asks between reads.
	cadence, interval time.Duration
	unit              unit.ID
	// found is what keeps values from the group this round. judged says that it replaces what was found before.
	found  map[Reason]int
	judged bool
}

// job is one call of a round: the catalog of a type, or the read of a batch of a group.
type job struct {
	conn       *planned
	population *population
	group      *plannedGroup
	members    []member
	at         time.Time
	grid       *signals.Window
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
	// reading says that the catalogs are done with and the queue holds reads.
	reading  bool
	inFlight int
	busy     map[*planned]bool
	// reads counts the reads of values that have started.
	reads int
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
		timer.set(b.config.Clock, now, wake)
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

func (r *round) over() bool { return r.reading && len(r.queue) == 0 && r.inFlight == 0 }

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
// before anything else is done. It reports whether there were any.
func (b *Binder) reconcile() bool {
	b.mu.Lock()
	ids := slices.Sorted(maps.Keys(b.changed))
	clear(b.changed)
	b.mu.Unlock()
	for _, id := range ids {
		route, connected := b.config.Host.Route(id)
		var reads []checks.Read
		if connected {
			reads = b.engine.Reads(id)
		}
		b.hold(id, route, reads)
	}
	return len(ids) > 0
}

// hold makes what is held of a connection match what is read of it.
func (b *Binder) hold(id string, route Route, reads []checks.Read) {
	wanted := make(map[groupKey][]use)
	for _, read := range reads {
		if metric := read.Binding.Metric; metric != nil {
			key := groupKey{typ: read.Type, signal: metric.Signal, window: read.Window}
			wanted[key] = append(wanted[key], use{check: read.Check, binding: read.Name})
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.connections[id]
	if len(wanted) == 0 || b.closed {
		if c != nil {
			c.cancel()
			delete(b.connections, id)
		}
		return
	}
	if c == nil {
		c = &connection{route: route, groups: make(map[groupKey]*group), ctx: nil, cancel: nil, generation: 0, unreached: nil}
		c.ctx, c.cancel = context.WithCancel(b.ctx)
		b.connections[id] = c
	}
	c.route = route
	maps.DeleteFunc(c.groups, func(key groupKey, _ *group) bool { return wanted[key] == nil })
	for key, uses := range wanted {
		if g := c.groups[key]; g != nil {
			g.uses = uses
		} else {
			c.groups[key] = &group{uses: uses, values: make(map[string]reading), reports: nil, last: time.Time{}, provider: ""}
		}
	}
}

// plan takes what a round reads from the engine's reads and the adapter as they are, and queues the catalog of each
// type of each connection.
func (b *Binder) plan(now time.Time) *round {
	r := &round{started: now, conns: b.snapshot(), queue: nil, reading: false, inFlight: 0, busy: make(map[*planned]bool), reads: 0}
	for _, c := range r.conns {
		b.populate(c, now)
		b.unreached(c, now)
		for _, p := range c.types {
			if c.serves && len(p.members) > 0 {
				r.queue = append(r.queue, &job{conn: c, population: p, group: nil, members: p.members[:1], at: now, grid: nil})
				c.left++
			}
		}
	}
	return r
}

// snapshot lists the connections that are held, by id, with their groups in order.
func (b *Binder) snapshot() []*planned {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]*planned, 0, len(b.connections))
	for _, id := range slices.Sorted(maps.Keys(b.connections)) {
		c := b.connections[id]
		p := &planned{
			id: id, held: c, generation: c.generation, route: c.route, ctx: nil, cancel: nil, serves: false, types: nil,
			groups: nil, left: 0, judge: false, finished: false,
		}
		p.ctx, p.cancel = context.WithCancel(c.ctx)
		for _, key := range slices.SortedFunc(maps.Keys(c.groups), compareGroups) {
			p.groups = append(p.groups, &plannedGroup{
				key: key, group: c.groups[key], population: nil, cadence: minCadence, interval: 0, unit: unit.None,
				found: make(map[Reason]int), judged: false,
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
			if p != nil {
				c.types = append(c.types, p)
			} else {
				// What was read of it grows old, which the checks are to hear of.
				c.judge = true
			}
		}
		if p == nil {
			continue
		}
		g.population = p
		groups = append(groups, g)
		b.prune(g, p, now)
	}
	c.groups = groups
}

func (b *Binder) list(c *planned, typ string) *population {
	// Taken before the listing, so that a population that is replaced while it is listed fails.
	p := &population{members: nil, current: b.config.Host.Population(c.id, typ), catalog: hubsignals.Catalog{Descriptors: nil, Failures: nil}, err: nil, answered: false}
	err := b.config.Inputs.Subjects(c.ctx, c.route.Connection, typ, func(batch []checks.Subject) bool {
		for i := range batch {
			p.members = append(p.members, memberOf(&batch[i]))
		}
		return true
	})
	if err != nil {
		return nil
	}
	slices.SortFunc(p.members, func(a, b member) int { return strings.Compare(a.key, b.key) })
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

// prune drops the readings of subjects that are gone, and says of a group that was never read that it waits.
func (b *Binder) prune(g *plannedGroup, p *population, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	held := g.group
	maps.DeleteFunc(held.values, func(key string, _ reading) bool {
		_, found := slices.BinarySearchFunc(p.members, key, func(m member, key string) int { return strings.Compare(m.key, key) })
		return !found
	})
	if held.reports == nil && len(p.members) > 0 {
		held.reports = make(map[Reason]tally, 1)
		held.reports[ReasonWaiting] = tally{subjects: len(p.members), since: now}
	}
}

// unreached records the saved sources of a connection that are not connected.
func (b *Binder) unreached(c *planned, now time.Time) {
	if b.config.Saved == nil {
		return
	}
	var keys []access.Key
	for _, binding := range b.config.Saved.Bindings(c.route.Key) {
		if !b.config.Host.Connected(binding.Provider) {
			keys = append(keys, binding.Provider)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	was := c.held.unreached
	c.held.unreached = make(map[access.Key]time.Time, len(keys))
	for _, key := range keys {
		since, ok := was[key]
		if !ok {
			since = now
		}
		c.held.unreached[key] = since
	}
}

// live says that what a call was made for is still held: its connection, and its group for a read.
func (b *Binder) live(c *planned, g *plannedGroup) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.liveLocked(c, g)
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
	wait := b.dispatch(r, now)
	if !r.reading && len(r.queue) == 0 && r.inFlight == 0 {
		b.queueReads(r)
		wait = b.dispatch(r, now)
	}
	if wait > 0 && now.Add(wait).Before(limit) {
		return now.Add(wait)
	}
	return limit
}

// expire gives up what a round has not read: the calls in the hub are ended, and no other is made.
func (b *Binder) expire(r *round) {
	for _, c := range r.conns {
		c.cancel()
		c.judge = true
	}
	r.queue, r.reading = nil, true
}

// dispatch starts the calls of the queue that may start: one of a connection, two in all, and reads a second apart.
func (b *Binder) dispatch(r *round, now time.Time) time.Duration {
	for i := 0; i < len(r.queue); {
		j := r.queue[i]
		if !b.live(j.conn, j.group) {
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
			r.reads++
			j.at = now
			if window := j.group.key.window; window > 0 {
				j.grid = grid(now, window)
			}
		}
		r.queue = slices.Delete(r.queue, i, i+1)
		r.inFlight++
		r.busy[j.conn] = true
		b.work.Go(func() { b.done <- b.call(j) })
	}
	return 0
}

// grid is the points a window is read at: whole seconds apart, at most windowSteps steps of them, up to now.
func grid(now time.Time, window time.Duration) *signals.Window {
	perSecond := windowSteps * time.Second
	step := time.Duration(int64((window+perSecond-1)/perSecond)) * time.Second
	steps := int64((window + step - 1) / step)
	to := now.UnixMicro()
	return &signals.Window{From: to - steps*step.Microseconds(), To: to, Step: step.Microseconds()}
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
	if j.group == nil {
		out.catalog, out.err = b.config.Hub.Catalog(ctx, b.caller, hubsignals.CatalogRequest{Subject: subjects[0], Current: j.population.current})
		return out
	}
	query := hubsignals.QueryRequest{
		Subjects: subjects, Signals: []string{j.group.key.signal},
		Window:  signals.ReadWindow{Current: nil, Range: j.grid, Rows: nil},
		Current: j.group.population.current, Background: true,
	}
	if j.grid == nil {
		query.Window.Current = &signals.CurrentRead{At: j.at.UnixMicro(), MaxSampleAge: min(staleAfter*j.group.cadence, signals.MaxInterval)}
		out.current, out.err = b.config.Hub.Query(ctx, b.caller, query)
		return out
	}
	out.window, out.err = b.config.Hub.Read(ctx, b.caller, hubsignals.ReadRequest{
		QueryRequest: query, MaxBytes: 0, MaxRows: 0, Cursor: "", Mode: hubsignals.ReadSummary,
	})
	return out
}

// apply takes what a call brought.
func (b *Binder) apply(r *round, ended *result) {
	j := ended.job
	r.inFlight--
	delete(r.busy, j.conn)
	j.conn.left--
	if j.conn.ctx.Err() != nil || !b.live(j.conn, j.group) {
		return
	}
	switch {
	case j.group == nil:
		j.population.catalog, j.population.err, j.population.answered = ended.catalog, ended.err, true
		return
	case ended.err != nil && hubsignals.ClassOf(ended.err) == hubsignals.ClassTooLarge && len(j.members) > 1:
		b.halve(r, j)
	case j.group.population.current() != nil:
		b.drop(j.conn, j.group, j.members)
	default:
		b.store(j, ended)
	}
	if j.conn.left == 0 {
		b.finish(j.conn, r.started)
	}
}

// halve queues the two halves of a batch that was too large ahead of the rest, which the budget cuts from the end.
func (b *Binder) halve(r *round, j *job) {
	half := len(j.members) / halves
	parts := make([]*job, 0, halves)
	for _, members := range [][]member{j.members[:half], j.members[half:]} {
		parts = append(parts, &job{conn: j.conn, population: nil, group: j.group, members: members, at: time.Time{}, grid: nil})
		j.conn.left++
	}
	r.queue = slices.Insert(r.queue, 0, parts...)
	if over := r.reads + len(r.queue) - maxReads; over > 0 {
		cut := r.queue[len(r.queue)-over:]
		r.queue = r.queue[:len(r.queue)-over]
		for _, dropped := range cut {
			b.overLimit(dropped)
			dropped.conn.left--
			if dropped.conn.left == 0 && dropped.conn != j.conn {
				b.finish(dropped.conn, r.started)
			}
		}
	}
}

// overLimit drops what was held of the subjects of a batch that the round does not read.
func (b *Binder) overLimit(j *job) {
	j.group.found[ReasonOverLimit] += len(j.members)
	j.group.judged = true
	b.drop(j.conn, j.group, j.members)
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
func (b *Binder) store(j *job, ended *result) {
	read := &batchRead{at: j.at, cadence: j.group.cadence, unit: j.group.unit, from: 0, to: 0, points: 0}
	if j.grid != nil {
		read.from, read.to, read.points = j.grid.From, j.grid.To, int((j.grid.To-j.grid.From)/j.grid.Step)+1
	}
	out := newResults(read, j.members)
	j.group.judged, j.conn.judge = true, true
	if ended.err != nil {
		reason, source := refusal(ended.err)
		j.group.found[source] += len(j.members)
		for i := range out.readings {
			out.readings[i].reason = reason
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
	b.put(j.conn, j.group, j.members, out.readings)
}

func (b *Binder) put(c *planned, g *plannedGroup, members []member, readings []reading) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.liveLocked(c, g) {
		return
	}
	for i := range members {
		g.group.values[members[i].key] = readings[i]
	}
}

// claimOf is the claim that a catalog selected for a signal.
func claimOf(catalog *hubsignals.Catalog, signal string) (*hubsignals.Claim, bool) {
	for i := range catalog.Descriptors {
		if claim := &catalog.Descriptors[i].Selected; claim.Descriptor.ID == signal {
			return claim, true
		}
	}
	return nil, false
}

// resolve reads of its catalog how a group is read, and reports false for a group that cannot be.
func (b *Binder) resolve(c *planned, g *plannedGroup, now time.Time) bool {
	p, members := g.population, g.population.members
	if !c.serves {
		g.judged, g.found[ReasonNoProvider] = true, len(members)
		b.drop(c, g, members)
		return false
	}
	claim, claims := claimOf(&p.catalog, g.key.signal)
	var reason check.Reason
	var source Reason
	switch {
	case p.err != nil:
		reason, source = refusal(p.err)
	case claims && claim.Status != signals.StatusOK:
		reason, source = claimed(claim.Status)
	case claims:
		g.interval, g.unit = claim.Descriptor.MinInterval, claim.Descriptor.Unit
		g.cadence = max(minCadence, g.interval)
		b.mu.Lock()
		g.group.provider = claim.Provider.Plugin
		b.mu.Unlock()
		return true
	case len(p.catalog.Failures) > 0:
		reason, source = check.ReasonUnavailable, ReasonUnavailable
	default:
		reason, source = check.ReasonMissing, ReasonUnsupported
	}
	g.judged, g.found[source] = true, len(members)
	read := &batchRead{at: now, cadence: minCadence, unit: unit.None, from: 0, to: 0, points: 0}
	out := newResults(read, members)
	for i := range out.readings {
		out.readings[i].reason = reason
	}
	b.put(c, g, members, out.readings)
	c.judge = true
	return false
}

// slot is one batch of a connection, in the order the round takes them.
type slot struct {
	job *job
	// due says that the group is read this round: one that was read too lately keeps its place and its values.
	due bool
}

// queueReads queues the reads of a round once its catalogs are done with: the batches of the connections in turn, up to
// the budget. The batches past it are the same every round.
func (b *Binder) queueReads(r *round) {
	r.reading = true
	perConn := make([][]slot, len(r.conns))
	for i, c := range r.conns {
		perConn[i] = b.batches(r, c)
	}
	taken := 0
	for turn, more := 0, true; more; turn++ {
		more = false
		for _, slots := range perConn {
			if turn >= len(slots) {
				continue
			}
			more = true
			s := slots[turn]
			switch {
			case taken >= maxReads:
				b.overLimit(s.job)
			case s.due:
				r.queue = append(r.queue, s.job)
				s.job.conn.left++
				b.stamp(s.job.conn, s.job.group, r.started)
			}
			taken++
		}
	}
	for _, c := range r.conns {
		if c.left == 0 {
			b.finish(c, r.started)
		}
	}
}

// stamp records the round that reads a group.
func (b *Binder) stamp(c *planned, g *plannedGroup, started time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.liveLocked(c, g) {
		g.group.last = started
	}
}

// batches are the batches of the groups of a connection, in the order of its groups and then of the keys.
func (b *Binder) batches(r *round, c *planned) []slot {
	var out []slot
	for _, g := range c.groups {
		// A type with no objects has nothing to keep a value from.
		if len(g.population.members) == 0 {
			g.judged = true
			continue
		}
		if c.serves && !g.population.answered || !b.live(c, g) || !b.resolve(c, g, r.started) {
			continue
		}
		b.mu.Lock()
		last := g.group.last
		b.mu.Unlock()
		due := last.IsZero() || r.started.Sub(last) >= g.interval
		for members := range slices.Chunk(g.population.members, signals.MaxSubjects) {
			out = append(out, slot{job: &job{conn: c, population: nil, group: g, members: members, at: time.Time{}, grid: nil}, due: due})
		}
	}
	return out
}

// finish records what the round found of a connection and has the checks judge their objects again.
func (b *Binder) finish(c *planned, started time.Time) {
	if c.finished {
		return
	}
	c.finished = true
	checkIDs := b.report(c, started)
	if len(checkIDs) > 0 {
		b.engine.Rejudge(c.id, checkIDs)
	}
}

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
		if c.held.groups[g.key] != g.group || !g.judged {
			continue
		}
		reports := make(map[Reason]tally, len(g.found))
		for reason, subjects := range g.found {
			since := started
			if was, ok := g.group.reports[reason]; ok {
				since = was.since
			}
			reports[reason] = tally{subjects: subjects, since: since}
		}
		g.group.reports = reports
	}
	slices.Sort(checkIDs)
	return checkIDs
}

// end finishes the connections of a round that have not been.
func (b *Binder) end(r *round) {
	for _, c := range r.conns {
		b.finish(c, r.started)
		c.cancel()
	}
}
