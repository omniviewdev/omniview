package toolcatalog

import (
	"context"
	"crypto/sha256"
	"maps"
	"reflect"
	"slices"
	"sync"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The fill reads the resource types of the connected connections and the actions of each, and only while resources are
// held. It runs beside the builds, on goroutines of its own, and holds no lock across a read. It works from the inventory
// of the last build: a signal or a build that arrives ends its pass, and that build starts the next one. A read is dropped
// when the hold, the inventory or the mark of its connection moved while it ran, and nothing more is sent to a connection
// that such a change may have taken away.
//
// Connections take turns, from the one after the last that was read. What did not answer is read when nothing else is left,
// in this pass and in the next, so that no connection starves another.
//
// What is published is computed, at every publication, from what the connections declared, the marks and the hold
// (resource_part.go).

const (
	// fillReads is how many reads of a pass are under way at once, each of another plugin.
	fillReads = 2
	// confirmEvery is how many lists of actions of a connection wait for one read of the catalog to confirm them.
	confirmEvery = 32
	// failuresInARow is how many reads of a connection that may succeed later, one after another, end its reads for the pass.
	failuresInARow = 3
	// coverageComplete is what a catalog says of itself when it is a whole one.
	coverageComplete = "complete"
	// maxMarks is the most connections that are marked apart. Past it, everything is marked.
	maxMarks = 1024
	// The codes of a read that may succeed later: it says nothing of the type.
	codeUnavailable   = "UNAVAILABLE"
	codeResetRequired = "RESET_REQUIRED"
	codeTimeout       = "TIMEOUT"
	codeCancelled     = "CANCELLED"
)

// resourceRoute is one connection of a plugin. As a mark, no connection stands for the plugin's, and no plugin for all.
type resourceRoute struct{ plugin, connection string }

func compareRoutes(a, b resourceRoute) int {
	return cmpStrings(a.plugin, a.connection, b.plugin, b.connection)
}

// fillState is what the fill has read under one hold. publish guards it.
type fillState struct {
	hold uint64
	// routes is what each connection declared. A connection that goes away takes its own with it.
	routes map[resourceRoute]*routeState
	// failed are the connections whose last read did not answer.
	failed map[resourceRoute]bool
	// carried are the lists that a pass ended before it could confirm (fill.go).
	carried map[resourceRoute]carriedLists
	// failures counts the reads of actions that may succeed later, so that the types they were of are read last.
	failures uint64
}

// fillStamp is what the builder was when a pass of the fill started.
type fillStamp struct{ hold, signals, commits, marks uint64 }

// HoldResources asks for the resource entries: the fill reads them until every hold is released. The release drops them
// from the published snapshot and ends the reads under way, and returns without waiting for those reads or for the
// subscribers, which are told on a goroutine of the builder's. It is safe to call more than once. It takes the builder's
// locks.
func (b *Builder) HoldResources() func() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return func() {}
	}
	if b.holds++; b.holds == 1 {
		b.holdEpoch++
		// The published snapshot stands until the fill commits, which a build under way delays.
		b.snapshot.ResourcesReading, b.snapshot.ResourcesHost.Reading = true, true
		b.fillCtx, b.fillStop = context.WithCancel(b.ctx)
		b.wakeFillLocked(true)
	}
	return sync.OnceFunc(b.releaseResources)
}

func (b *Builder) releaseResources() {
	b.mu.Lock()
	// A closed builder drops them too: nobody is told, but nothing stays published.
	if b.holds--; b.holds > 0 {
		b.mu.Unlock()
		return
	}
	hold := b.holdEpoch
	b.fillStop()
	b.marks = nil
	b.busy++
	b.mu.Unlock()
	b.dropResources(hold)
	// The caller may hold a lock that a subscriber takes.
	go func() {
		defer b.leave()
		b.deliver()
	}()
}

// dropResources drops what was read under hold and publishes what is left, for deliver to tell of. A hold that was taken
// since keeps what its own fill read; the publication is made all the same, for that fill may not have published yet.
func (b *Builder) dropResources(hold uint64) {
	b.publish.Lock()
	defer b.publish.Unlock()
	if b.fill.hold == hold {
		b.fill = fillState{hold: 0, routes: nil, failed: nil, carried: nil, failures: 0}
	}
	b.publishResources()
}

// Invalidate says that what was read of a connection, of every connection of a plugin (connection ""), or of all of them
// (plugin "") is stale. It marks them and calls nothing: a held fill leaves their actions out and reads them again.
func (b *Builder) Invalidate(plugin, connection string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.holds == 0 {
		return
	}
	b.markSeq++
	if b.marks == nil {
		b.marks = map[resourceRoute]uint64{}
	}
	if plugin == "" || len(b.marks) >= maxMarks {
		clear(b.marks)
		plugin, connection = "", ""
	}
	b.marks[resourceRoute{plugin, connection}] = b.markSeq
	b.wakeFillLocked(false)
}

// markOf is the last mark that covers route. mu is held.
func (b *Builder) markOf(route resourceRoute) uint64 {
	return max(b.marks[route], b.marks[resourceRoute{route.plugin, ""}], b.marks[resourceRoute{"", ""}])
}

// wakeFillLocked asks for a pass: over every connected connection, or over the marked ones alone. mu is held.
func (b *Builder) wakeFillLocked(all bool) {
	if b.closed || b.holds == 0 {
		return
	}
	b.fillDirty = true
	b.fillAll = b.fillAll || all
	if b.filling {
		return
	}
	b.filling = true
	b.busy++
	go b.fillLoop()
}

func (b *Builder) fillLoop() {
	defer b.leave()
	for {
		b.mu.Lock()
		if !b.fillDirty || b.closed || b.holds == 0 {
			b.filling = false
			b.mu.Unlock()
			return
		}
		all := b.fillAll
		b.fillDirty, b.fillAll = false, false
		ctx := b.fillCtx
		stamp := fillStamp{hold: b.holdEpoch, signals: b.signals, commits: b.commits, marks: b.markSeq}
		// A build is under way or asked for: the inventory may be old, and that build starts the fill again.
		stale := b.signals != b.readAt
		b.mu.Unlock()
		if !stale {
			b.fillPass(ctx, stamp, all)
		}
	}
}

// current says whether a read of route may be sent, or what one answered may be kept, and then whether the pass goes on.
func (b *Builder) current(ctx context.Context, stamp fillStamp, route resourceRoute) (bool, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	pass := ctx.Err() == nil && !b.closed && b.holds > 0 && b.holdEpoch == stamp.hold &&
		b.signals == stamp.signals && b.commits == stamp.commits
	return pass && b.markOf(route) <= stamp.marks, pass
}

// outcome is what one read of a pass came to.
type outcome struct {
	// kept says that the answer was kept, over that the pass ended, and failed that the read may succeed later.
	kept, over, failed bool
	// listed is a list of actions that waits for its confirm.
	listed *listing
}

// connectionWork is what a pass has left to read of one connection.
type connectionWork struct {
	route resourceRoute
	types bool // its types are to be read
	tasks []actionTask
	// held are the lists of actions that wait for the catalog to confirm them, under the header of from.
	held []listing
	from actionTask
	// unconfirmed is how many confirms did not answer in a row.
	unconfirmed int
	// failed says that the last read of it, in this pass or before, did not answer, and failures how many did not in a row.
	failed   bool
	failures int
	// kept says that an answer of its actions waits for a publication.
	kept bool
}

// actionTask is one read of the actions of a type.
type actionTask struct {
	typ, face string
	// digest and opsKey are the type's as it was listed, which a carried list is held to.
	digest             [sha256.Size]byte
	opsKey             string
	provider, revision string
}

// listing is what one read of a type's actions answered, admitted and not yet confirmed.
type listing struct {
	typ, face string
	digest    [sha256.Size]byte
	opsKey    string
	listed    any // what the list was read under
	actions   []actionFact
	left      omissions
	cut       bool
}

// readJob is one read that a worker took: of the connection's types, of a task's actions, or of the catalog that confirms
// the lists held.
type readJob struct {
	work    *connectionWork
	task    actionTask
	actions bool
	confirm []listing // the lists a confirm is for
}

// fillWork is the reads of one pass, which fillReads goroutines take in turns, one at a time of each plugin.
//
// A plugin's transport keeps the last catalog it sent, and every read of a type's actions reads the catalog. Reads that
// cross, or that move between a plugin's connections, make it send one for each. So a plugin has one read under way, and
// its connections are read one after another. A read that hangs holds up its plugin until its bound ends it.
type fillWork struct {
	mu      sync.Mutex
	changed sync.Cond
	turns   []*connectionWork // in the order that they are read in
	busy    map[string]bool   // the plugins that have a read under way
	over    bool
}

// The order in which a worker takes reads: the lowest rank first.
const (
	rankTypes   = iota // the types of a connection, which give its operations
	rankActions        // the actions of a type
	rankFailed         // of a connection that did not answer the last read
)

func (c *connectionWork) rank() int {
	switch {
	case c.failed:
		return rankFailed
	case c.types:
		return rankTypes
	}
	return rankActions
}

// pick is the position of the connection to read next: the lowest rank, then the first in turn, of the plugins that have no
// read under way. -1 when there is none. mu is held.
func (w *fillWork) pick() int {
	pick := -1
	for at, c := range w.turns {
		if (!c.types && len(c.tasks) == 0 && len(c.held) == 0) || w.busy[c.route.plugin] {
			continue
		}
		if pick < 0 || c.rank() < w.turns[pick].rank() {
			pick = at
		}
	}
	return pick
}

// next takes a read. It waits while a read under way may still give more, and says false when the pass has none left.
func (w *fillWork) next() (readJob, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for !w.over {
		if at := w.pick(); at >= 0 {
			c := w.turns[at]
			w.busy[c.route.plugin] = true
			job := readJob{work: c, task: actionTask{typ: "", face: "", digest: [sha256.Size]byte{}, opsKey: "", provider: "", revision: ""}, actions: false, confirm: nil}
			switch {
			case c.types:
				c.types = false
			case len(c.held) >= confirmEvery || len(c.tasks) == 0:
				job.task, job.confirm, c.held = c.from, c.held, nil
			default:
				job.task, job.actions, c.tasks = c.tasks[0], true, c.tasks[1:]
				c.from = job.task
			}
			return job, true
		}
		if len(w.busy) == 0 {
			break
		}
		w.changed.Wait()
	}
	return readJob{work: nil, task: actionTask{typ: "", face: "", digest: [sha256.Size]byte{}, opsKey: "", provider: "", revision: ""}, actions: false, confirm: nil}, false
}

// done takes what a read came to, and says whether that was the connection's last with answers to publish.
func (w *fillWork) done(job readJob, got outcome, more []actionTask) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	defer w.changed.Broadcast()
	c := job.work
	delete(w.busy, c.route.plugin)
	w.over = w.over || got.over
	c.tasks = append(c.tasks, more...)
	// A confirm that the end of the pass kept from being applied leaves its lists to the next one.
	if got.over && !got.failed {
		c.held = append(c.held, job.confirm...)
	}
	switch {
	case got.failed:
		c.failed = true
		// A list that is answered does not excuse a catalog that keeps failing to confirm: they are counted apart.
		if job.confirm != nil {
			c.unconfirmed++
		} else {
			c.failures++
		}
		// Listing stops after either, and what was listed before is still confirmed, unless the confirms are what fail.
		if c.failures >= failuresInARow {
			c.tasks, c.types = nil, false
		}
		if c.unconfirmed >= failuresInARow {
			c.tasks, c.held, c.types = nil, nil, false
		}
	case got.listed != nil:
		c.held = append(c.held, *got.listed)
		c.failed, c.failures = false, 0
	case got.kept:
		c.failed, c.failures = false, 0
		if job.confirm != nil {
			c.unconfirmed = 0
		}
		c.kept = c.kept || job.actions || job.confirm != nil
	}
	last := c.kept && len(c.tasks) == 0 && len(c.held) == 0
	if last {
		c.kept = false
	}
	return last && !w.over
}

// fillPass reads the types of the connections, which gives every operation at once, and the actions of the types that have
// none read, publishing each connection's when its last read ends.
func (b *Builder) fillPass(ctx context.Context, stamp fillStamp, all bool) {
	routes, failed := b.fillRoutes(stamp, all)
	// What was marked, or read under a hold that is over, leaves the publication before anything is read, whatever the
	// pass: a mark may have joined a pass over everything.
	b.publishFill(ctx, stamp)
	var w fillWork
	w.changed.L = &w.mu
	w.turns = make([]*connectionWork, 0, len(routes))
	w.busy = map[string]bool{}
	for i, route := range routes {
		w.turns = append(w.turns, &connectionWork{
			route: route, types: true, tasks: nil, held: nil, from: actionTask{typ: "", face: "", digest: [sha256.Size]byte{}, opsKey: "", provider: "", revision: ""},
			unconfirmed: 0, failed: failed[i], failures: 0, kept: false,
		})
	}
	var group sync.WaitGroup
	for range min(fillReads, len(routes)*maxIndexedTypes) {
		group.Go(func() {
			for job, ok := w.next(); ok; job, ok = w.next() {
				route := job.work.route
				b.mu.Lock()
				b.cursor = route
				b.mu.Unlock()
				var got outcome
				var more []actionTask
				switch {
				case job.confirm != nil:
					got = b.confirm(ctx, stamp, route, job.task, job.confirm)
				case job.actions:
					got = b.readType(ctx, stamp, route, job.task)
				default:
					if got = b.readTypes(ctx, stamp, route); got.kept {
						var carried carriedLists
						more, carried = b.actionTasks(stamp, route)
						w.resume(job.work, carried)
					}
				}
				if w.done(job, got, more) {
					b.publishFill(ctx, stamp)
				}
			}
		})
	}
	group.Wait()
	b.carry(stamp, w.turns)
}

// carriedLists are the lists of one connection that a pass ended before it could confirm: the header they were listed
// under, and the last mark that was seen when they were.
type carriedLists struct {
	lists []listing
	under actionTask
	marks uint64
}

// resume gives a connection the lists that an earlier pass left to be confirmed.
func (w *fillWork) resume(c *connectionWork, carried carriedLists) {
	w.mu.Lock()
	defer w.mu.Unlock()
	c.held, c.from = carried.lists, carried.under
}

// carry keeps what a pass leaves unconfirmed for the next one of its hold, but not of a connection that was lost.
func (b *Builder) carry(stamp fillStamp, turns []*connectionWork) {
	b.publish.Lock()
	defer b.publish.Unlock()
	if b.fill.hold != stamp.hold {
		return
	}
	for _, c := range turns {
		if state := b.fill.routes[c.route]; len(c.held) > 0 && state != nil && !state.lost {
			b.fill.carried[c.route] = carriedLists{lists: c.held, under: c.from, marks: stamp.marks}
		}
	}
}

// publishFill publishes what the fill holds, if that differs from what is published and the pass is not over.
func (b *Builder) publishFill(ctx context.Context, stamp fillStamp) {
	b.publish.Lock()
	if _, pass := b.current(ctx, stamp, resourceRoute{"", ""}); pass {
		b.publishResources()
	}
	b.publish.Unlock()
	b.deliver()
}

// turnOrder is routes, which are sorted, from the one after last, with those that failed at the end.
func turnOrder(routes []resourceRoute, last resourceRoute, failed map[resourceRoute]bool) []resourceRoute {
	at, found := slices.BinarySearchFunc(routes, last, compareRoutes)
	if found {
		at++
	}
	out := make([]resourceRoute, 0, len(routes))
	var later []resourceRoute
	for i := range routes {
		route := routes[(at+i)%len(routes)]
		if failed[route] {
			later = append(later, route)
			continue
		}
		out = append(out, route)
	}
	return append(out, later...)
}

// fillRoutes are the connected connections that a pass reads the types of, in the order of their turns: all of them, or
// those that are marked, new or to be read again. It says of each whether its last read did not answer.
func (b *Builder) fillRoutes(stamp fillStamp, all bool) ([]resourceRoute, []bool) {
	b.publish.Lock()
	defer b.publish.Unlock()
	if b.fill.hold != stamp.hold {
		b.fill = fillState{
			hold: stamp.hold, routes: map[resourceRoute]*routeState{}, failed: map[resourceRoute]bool{}, carried: map[resourceRoute]carriedLists{}, failures: 0,
		}
	}
	if b.inventory.Unread {
		return nil, nil
	}
	var routes []resourceRoute
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, plugin := range slices.Sorted(maps.Keys(b.names)) {
		for _, connection := range slices.Sorted(slices.Values(b.confirmed[plugin])) {
			route := resourceRoute{plugin, connection}
			if state := b.fill.routes[route]; all || state == nil || b.markOf(route) > state.seen {
				routes = append(routes, route)
			}
		}
	}
	routes = turnOrder(routes, b.cursor, b.fill.failed)
	failed := make([]bool, len(routes))
	for i, route := range routes {
		failed[i] = b.fill.failed[route]
	}
	return routes, failed
}

// readTypes reads the types of one connection and publishes their operations.
func (b *Builder) readTypes(ctx context.Context, stamp fillStamp, route resourceRoute) outcome {
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: false, listed: nil}
	}
	readCtx, cancel := b.bound(ctx)
	defer cancel()
	answer, err := b.source.ResourceTypes(readCtx, route.plugin, route.connection)
	// A connection that did not answer goes last in the next pass, also when this one is over. It keeps its mark, and
	// what was read of it.
	if err != nil && !denied(err) {
		b.unanswered(stamp, route)
		// What is published may no longer be all there is.
		b.publishFill(ctx, stamp)
		_, pass := b.current(ctx, stamp, route)
		return outcome{kept: false, over: !pass, failed: true, listed: nil}
	}
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: false, listed: nil}
	}
	// A denial is an answer: the connection has nothing, and that is all of it.
	if err != nil {
		var nothing ResourceTypes
		nothing.Catalog.Coverage.Kind = coverageComplete
		answer = nothing
	}
	next := admitTypes(route.plugin, answer, b.limits)
	b.publish.Lock()
	// Asked again with publish held: no build publishes from here on, so what is kept is of the last one's inventory.
	if read, pass := b.current(ctx, stamp, route); !read {
		b.publish.Unlock()
		return outcome{kept: false, over: !pass, failed: false, listed: nil}
	}
	delete(b.fill.failed, route)
	if b.apply(route, next, stamp) || b.completenessMoved() {
		b.publishResources()
	}
	b.publish.Unlock()
	b.deliver()
	return outcome{kept: true, over: false, failed: false, listed: nil}
}

// apply keeps what was read of route, and says whether it differs from what was held. The actions of a type that did not
// move are kept: under the catalog's revision and the type's digest, of a connection that was not marked. publish is held.
func (b *Builder) apply(route resourceRoute, next *routeState, stamp fillStamp) bool {
	old := b.fill.routes[route]
	next.seen = stamp.marks
	if old == nil {
		connectionRoom(route.plugin, next, b.limits.perPlugin)
		b.fill.routes[route] = next
		return true
	}
	b.mu.Lock()
	marked := b.markOf(route) > old.seen
	b.mu.Unlock()
	same := !marked && old.revision == next.revision && (!cutActions(old) || !moved(old, next))
	for _, t := range next.types {
		at, found := slices.BinarySearchFunc(old.types, t.id, compareTypeID)
		if !found {
			continue
		}
		kept := old.types[at]
		t.failed = kept.failed
		if same && !differs(kept, t) {
			// The omissions are copied: the room of the connection adds to them.
			t.actions, t.left, t.cut, t.pending, t.indexed = kept.actions, kept.left.clone(), kept.cut, kept.pending, kept.indexed
		}
	}
	connectionRoom(route.plugin, next, b.limits.perPlugin)
	b.fill.routes[route] = next
	was := *old
	was.seen = next.seen
	return marked || !reflect.DeepEqual(&was, next)
}

// differs says that what a type declares, or whether its actions can be run, moved.
func differs(old, next *typeState) bool {
	return old.digest != next.digest || old.opsKey != next.opsKey || old.within != next.within || old.actionable != next.actionable
}

// moved says that a type of old is gone or differs in next, or that next has one more.
func moved(old, next *routeState) bool {
	return !slices.EqualFunc(old.types, next.types, func(x, y *typeState) bool { return x.id == y.id && !differs(x, y) })
}

// cutActions says that the connection's room left actions out. Their room is its own to give: when any of its types moves,
// all are read again.
func cutActions(state *routeState) bool {
	return slices.ContainsFunc(state.types, func(t *typeState) bool { return t.cut })
}

// actionTasks are the reads of actions that route has pending, what failed last going last, and the lists carried from an
// earlier pass, whose types are not read again. A carried list is dropped when the connection was marked or lost since, its
// catalog moved, or its type is described otherwise; the confirm decides about the rest.
func (b *Builder) actionTasks(stamp fillStamp, route resourceRoute) ([]actionTask, carriedLists) {
	b.publish.Lock()
	defer b.publish.Unlock()
	state := b.fill.routes[route]
	var none carriedLists
	if b.fill.hold != stamp.hold || state == nil {
		return nil, none
	}
	carried := b.stillCarried(route, state)
	listed := make(map[string]bool, len(carried.lists))
	for i := range carried.lists {
		listed[carried.lists[i].typ] = true
	}
	var pending []*typeState
	for _, t := range state.types {
		if t.pending && !listed[t.id] {
			pending = append(pending, t)
		}
	}
	slices.SortStableFunc(pending, func(x, y *typeState) int { return compareFailed(x.failed, y.failed) })
	tasks := make([]actionTask, len(pending))
	for i, t := range pending {
		tasks[i] = actionTask{
			typ: t.id, face: t.face, digest: t.digest, opsKey: t.opsKey, provider: state.provider, revision: state.revision,
		}
	}
	return tasks, carried
}

// stillCarried takes the lists carried for route that are still of what state says. publish is held.
func (b *Builder) stillCarried(route resourceRoute, state *routeState) carriedLists {
	var none carriedLists
	carried, ok := b.fill.carried[route]
	if !ok {
		return none
	}
	delete(b.fill.carried, route)
	b.mu.Lock()
	marked := b.markOf(route) > carried.marks
	b.mu.Unlock()
	if marked || carried.under.provider != state.provider || carried.under.revision != state.revision {
		return none
	}
	carried.lists = slices.DeleteFunc(carried.lists, func(l listing) bool {
		at, found := slices.BinarySearchFunc(state.types, l.typ, compareTypeID)
		if !found || !state.types[at].pending {
			return true
		}
		t := state.types[at]
		return t.face != l.face || t.digest != l.digest || t.opsKey != l.opsKey
	})
	return carried
}

// header is the catalog that a task's reads are under.
func (t actionTask) header() resourcev2.Catalog {
	var catalog resourcev2.Catalog
	catalog.Provider, catalog.Revision = t.provider, t.revision
	return catalog
}

// readType reads the actions of one type. A list is admitted and held for its confirm; a read that answers no list says
// so of the type at once.
func (b *Builder) readType(ctx context.Context, stamp fillStamp, route resourceRoute, task actionTask) outcome {
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: false, listed: nil}
	}
	catalog := task.header()
	catalog.Types = make([]resourcev2.ResourceType, 1)
	catalog.Types[0].Type = task.typ
	readCtx, cancel := b.bound(ctx)
	defer cancel()
	list, listed, err := b.source.TypeActions(readCtx, route.plugin, route.connection, task.typ, catalog)
	again := err != nil && retryable(err)
	if again {
		b.unanswered(stamp, route)
	}
	read, pass := b.current(ctx, stamp, route)
	// A list answered as the pass ended is held like the others: the confirm decides.
	if !read && (pass || err != nil) {
		return outcome{kept: false, over: !pass, failed: again, listed: nil}
	}
	if err == nil {
		out := &listing{
			typ: task.typ, face: task.face, digest: task.digest, opsKey: task.opsKey, listed: listed,
			actions: nil, left: omissions{keys: nil, more: 0}, cut: false,
		}
		var of typeState
		of.id, of.face = task.typ, task.face
		out.actions, out.left, out.cut = admitActions(route.plugin, &of, list, b.limits.perPlugin)
		return outcome{kept: false, over: !pass, failed: false, listed: out}
	}
	b.publish.Lock()
	defer b.publish.Unlock()
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: false, listed: nil}
	}
	if again {
		b.readLast(route, task.typ)
	} else if state := b.fill.routes[route]; state != nil {
		b.applyActions(state, task.typ, nil)
		delete(b.fill.failed, route)
	}
	return outcome{kept: !again, over: false, failed: again, listed: nil}
}

// confirm reads the catalog once for the lists held, and keeps them if they are of it. One that fails or differs keeps
// none: their types stay pending, and it counts as a read of the connection that did not answer.
func (b *Builder) confirm(ctx context.Context, stamp fillStamp, route resourceRoute, under actionTask, held []listing) outcome {
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: false, listed: nil}
	}
	readCtx, cancel := b.bound(ctx)
	defer cancel()
	var err error
	if slices.ContainsFunc(held, func(l listing) bool { return l.listed != held[0].listed }) {
		err = resourcev2.NewError(codeResetRequired, "The route moved between the lists.")
	} else {
		err = b.source.ConfirmTypes(readCtx, route.plugin, route.connection, under.header(), held[0].listed)
	}
	if err != nil {
		b.unanswered(stamp, route)
	}
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: err != nil, listed: nil}
	}
	b.publish.Lock()
	defer b.publish.Unlock()
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: err != nil, listed: nil}
	}
	state := b.fill.routes[route]
	if state == nil {
		return outcome{kept: false, over: false, failed: false, listed: nil}
	}
	for i := range held {
		if err != nil {
			b.readLast(route, held[i].typ)
			continue
		}
		b.applyActions(state, held[i].typ, &held[i])
	}
	if err != nil {
		return outcome{kept: false, over: false, failed: true, listed: nil}
	}
	// The room is applied once for the lists confirmed together.
	connectionRoom(route.plugin, state, b.limits.perPlugin)
	delete(b.fill.failed, route)
	return outcome{kept: true, over: false, failed: false, listed: nil}
}

// denied says that a catalog is refused for good, so that nothing read of its connection before holds.
func denied(err error) bool {
	switch resourcev2.ErrorCode(err) {
	case "FORBIDDEN", "PERMISSION_DENIED", "UNAUTHORIZED", "GRANT_DENIED", "UNSUPPORTED":
		return true
	}
	return false
}

// unanswered records that the last read of route did not answer. A read that ends after its connection went says nothing.
func (b *Builder) unanswered(stamp fillStamp, route resourceRoute) {
	b.publish.Lock()
	defer b.publish.Unlock()
	if b.fill.hold == stamp.hold && slices.Contains(b.confirmed[route.plugin], route.connection) {
		b.fill.failed[route] = true
	}
}

// retryable says that a read may succeed later with nothing moved. A read that its context ended has the code of that too.
func retryable(err error) bool {
	switch resourcev2.ErrorCode(err) {
	case codeUnavailable, codeResetRequired, codeTimeout, codeCancelled:
		return true
	}
	return false
}

// readLast keeps what is held of a type whose actions are still to be read, and has it read after the others. publish is
// held.
func (b *Builder) readLast(route resourceRoute, typ string) {
	state := b.fill.routes[route]
	if state == nil {
		return
	}
	at, found := slices.BinarySearchFunc(state.types, typ, compareTypeID)
	if !found {
		return
	}
	t := *state.types[at]
	b.fill.failures++
	t.failed = b.fill.failures
	state.types[at] = &t
}

// applyActions keeps the actions of one type as listed, or, with no list, that they cannot be read. publish is held.
func (b *Builder) applyActions(state *routeState, typ string, got *listing) {
	at, found := slices.BinarySearchFunc(state.types, typ, compareTypeID)
	if !found {
		return
	}
	t := *state.types[at]
	t.pending, t.failed, t.cut, t.indexed = false, 0, false, false
	t.actions, t.left = nil, omissions{keys: nil, more: 0}
	if got != nil {
		t.actions, t.left, t.cut, t.indexed = got.actions, got.left, got.cut, !got.cut
	}
	state.types[at] = &t
}

// scopeKey is the key of the one operation of a plugin that has no type.
func scopeKey(plugin string) declarationKey {
	return declarationKey{resourceID(plugin, LaneOp, "", opScopeValues), contentDigest(opScopeValues)}
}

// connectionRoom keeps of what one connection declared the first room by id and content, and counts the rest. It depends
// on that connection's declarations alone. A type that loses actions says that it lacks some.
func connectionRoom(plugin string, state *routeState, room int) {
	count := 0
	for _, t := range state.types {
		count += len(t.ops) + len(t.actions)
	}
	if state.scopeValues {
		count++
	}
	if count <= room {
		return
	}
	keys := make([]declarationKey, 0, count)
	for _, t := range state.types {
		for i := range t.ops {
			keys = append(keys, declarationKey{t.ops[i].id, t.ops[i].digest})
		}
		for i := range t.actions {
			keys = append(keys, declarationKey{t.actions[i].id, t.actions[i].variant})
		}
	}
	if state.scopeValues {
		keys = append(keys, scopeKey(plugin))
	}
	slices.SortFunc(keys, compareDeclarations)
	first := keys[max(room, 0)]
	past := func(k declarationKey) bool { return compareDeclarations(k, first) >= 0 }
	for i, t := range state.types {
		state.types[i] = typeRoom(t, past, &state.omitted)
	}
	if scope := scopeKey(plugin); state.scopeValues && past(scope) {
		state.scopeValues = false
		state.omitted.addKey(scope.digest())
	}
}

// typeRoom is t without what is past its connection's room: the operations are counted in left, which the next read of the
// types starts over, and the actions with the type, which keeps them until they are read again.
func typeRoom(t *typeState, past func(declarationKey) bool, left *omissions) *typeState {
	op := func(o opFact) bool { return past(declarationKey{o.id, o.digest}) }
	action := func(a actionFact) bool { return past(declarationKey{a.id, a.variant}) }
	if !slices.ContainsFunc(t.ops, op) && !slices.ContainsFunc(t.actions, action) {
		return t
	}
	next := *t
	next.ops, next.actions = nil, nil
	for _, o := range t.ops {
		if op(o) {
			left.addKey(declarationKey{o.id, o.digest}.digest())
			continue
		}
		next.ops = append(next.ops, o)
	}
	for _, a := range t.actions {
		if !action(a) {
			next.actions = append(next.actions, a)
			continue
		}
		next.left.addKey(declarationKey{a.id, a.variant}.digest())
		next.cut, next.indexed = true, false
	}
	return &next
}
