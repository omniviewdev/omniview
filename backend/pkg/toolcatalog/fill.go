package toolcatalog

import (
	"context"
	"maps"
	"slices"
	"sync"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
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
// What is published is one selection over what is held, the marks and the hold (resource_part.go).

const (
	// fillReads is how many reads of a pass are under way at once, each of another plugin.
	fillReads = 2
	// failuresInARow is how many reads of a connection that may succeed later, one after another, end its reads for the pass.
	failuresInARow = 3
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
	hold   uint64
	routes map[resourceRoute]*routeState
	// versions say which change of what was read each plugin is at, so that a part is made again only when it may differ.
	// The builder counts the changes across holds: a version is never given twice.
	versions map[string]uint64
	// failed are the connections whose last read did not answer.
	failed map[resourceRoute]bool
	// failures counts the reads of actions that may succeed later, so that the types they were of are read last.
	failures uint64
	// facts are the operations and actions of each plugin (facts.go).
	facts map[string]*pluginFacts
}

// changed says that what was read of plugin moved. publish is held.
func (b *Builder) changed(plugin string) {
	if b.fill.versions == nil {
		b.fill.versions = map[string]uint64{}
	}
	b.fillVersion++
	b.fill.versions[plugin] = b.fillVersion
}

// fillStamp is what the builder was when a pass of the fill started.
type fillStamp struct{ hold, signals, commits, marks uint64 }

// HoldResources asks for the resource entries: the fill reads them until every hold is released. The release drops them
// and ends the reads under way, and returns without waiting for them. It is safe to call more than once. It takes the
// builder's locks and tells its subscribers, so a caller must hold no lock that a subscriber takes.
func (b *Builder) HoldResources() func() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return func() {}
	}
	if b.holds++; b.holds == 1 {
		b.holdEpoch++
		b.fillCtx, b.fillStop = context.WithCancel(b.ctx)
		b.wakeFillLocked(true)
	}
	return sync.OnceFunc(b.releaseResources)
}

func (b *Builder) releaseResources() {
	b.mu.Lock()
	if b.holds--; b.holds > 0 || b.closed {
		b.mu.Unlock()
		return
	}
	hold := b.holdEpoch
	b.fillStop()
	b.marks = nil
	b.busy++
	b.mu.Unlock()
	defer b.leave()
	b.dropResources(hold)
}

// dropResources drops what was read under hold. A hold that was taken since keeps what its own fill read.
func (b *Builder) dropResources(hold uint64) {
	b.publish.Lock()
	if b.fill.hold == hold {
		b.fill = fillState{hold: 0, routes: nil, versions: nil, failed: nil, failures: 0, facts: nil}
		b.publishResources()
	}
	b.publish.Unlock()
	b.deliver()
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
}

// connectionWork is what a pass has left to read of one connection.
type connectionWork struct {
	route resourceRoute
	types bool // its types are to be read
	tasks []actionTask
	// failed says that the last read of it, in this pass or before, did not answer, and failures how many did not in a row.
	failed   bool
	failures int
	// kept says that an answer of its actions waits for a publication.
	kept bool
}

// actionTask is one read of the actions of a type.
type actionTask struct {
	typ                string
	provider, revision string
}

// readJob is one read that a worker took: of the connection's types, or of a task's actions.
type readJob struct {
	work    *connectionWork
	task    actionTask
	actions bool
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
		if (!c.types && len(c.tasks) == 0) || w.busy[c.route.plugin] {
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
			job := readJob{work: c, task: actionTask{typ: "", provider: "", revision: ""}, actions: !c.types}
			if c.types {
				c.types = false
			} else {
				job.task, c.tasks = c.tasks[0], c.tasks[1:]
			}
			return job, true
		}
		if len(w.busy) == 0 {
			break
		}
		w.changed.Wait()
	}
	return readJob{work: nil, task: actionTask{typ: "", provider: "", revision: ""}, actions: false}, false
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
	switch {
	case got.failed:
		c.failed = true
		if c.failures++; c.failures >= failuresInARow {
			c.tasks, c.types = nil, false
		}
	case got.kept:
		c.failed, c.failures = false, 0
		c.kept = c.kept || job.actions
	}
	last := c.kept && len(c.tasks) == 0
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
	b.publishOutdated(ctx, stamp)
	var w fillWork
	w.changed.L = &w.mu
	w.turns = make([]*connectionWork, 0, len(routes))
	w.busy = map[string]bool{}
	for i, route := range routes {
		w.turns = append(w.turns, &connectionWork{route: route, types: true, tasks: nil, failed: failed[i], failures: 0, kept: false})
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
				if job.actions {
					got = b.readType(ctx, stamp, route, job.task)
				} else if got = b.readTypes(ctx, stamp, route); got.kept {
					more = b.actionTasks(stamp, route)
				}
				if w.done(job, got, more) {
					b.publishFill(ctx, stamp)
				}
			}
		})
	}
	group.Wait()
	b.reopenPass(ctx, stamp)
}

// publishOutdated publishes what the fill holds if what is published was selected from something else.
func (b *Builder) publishOutdated(ctx context.Context, stamp fillStamp) {
	b.publish.Lock()
	if _, pass := b.current(ctx, stamp, resourceRoute{"", ""}); pass && b.outdated() {
		b.publishResources()
	}
	b.publish.Unlock()
	b.deliver()
}

// reopenPass asks for the actions that were cut for room to be read again, when there is room now.
func (b *Builder) reopenPass(ctx context.Context, stamp fillStamp) {
	b.publish.Lock()
	defer b.publish.Unlock()
	if _, pass := b.current(ctx, stamp, resourceRoute{"", ""}); pass && b.reopen() {
		b.mu.Lock()
		b.wakeFillLocked(false)
		b.mu.Unlock()
	}
}

// publishFill publishes what the fill holds, unless the pass is over.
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
			hold: stamp.hold, routes: map[resourceRoute]*routeState{}, versions: nil, failed: map[resourceRoute]bool{}, failures: 0,
			facts: map[string]*pluginFacts{},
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
			if state := b.fill.routes[route]; all || state == nil || state.reopened || b.markOf(route) > state.seen {
				routes = append(routes, route)
			}
		}
	}
	routes = turnOrder(routes, b.cursor, b.fill.failed)
	failed := make([]bool, len(routes))
	for i, route := range routes {
		failed[i] = b.fill.failed[route]
		if state := b.fill.routes[route]; state != nil {
			state.reopened = false
		}
	}
	return routes, failed
}

// readTypes reads the types of one connection and publishes their operations.
func (b *Builder) readTypes(ctx context.Context, stamp fillStamp, route resourceRoute) outcome {
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: false}
	}
	readCtx, cancel := b.bound(ctx)
	defer cancel()
	answer, err := b.source.ResourceTypes(readCtx, route.plugin, route.connection)
	// A connection that did not answer goes last in the next pass, also when this one is over. It keeps its mark.
	if err != nil {
		b.unanswered(stamp, route)
		_, pass := b.current(ctx, stamp, route)
		return outcome{kept: false, over: !pass, failed: true}
	}
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: false}
	}
	next := admitTypes(route.plugin, answer, b.limits)
	b.publish.Lock()
	// Asked again with publish held: no build publishes from here on, so what is kept is of the last one's inventory.
	if read, pass := b.current(ctx, stamp, route); !read {
		b.publish.Unlock()
		return outcome{kept: false, over: !pass, failed: false}
	}
	delete(b.fill.failed, route)
	if b.apply(route, next, stamp) {
		b.publishResources()
	}
	b.publish.Unlock()
	b.deliver()
	return outcome{kept: true, over: false, failed: false}
}

// apply keeps what was read of route, and says whether anything an entry shows changed. The actions of a type that did not
// move are kept: under the catalog's revision and the type's digest, of a connection that was not marked. publish is held.
func (b *Builder) apply(route resourceRoute, next *routeState, stamp fillStamp) bool {
	old := b.fill.routes[route]
	next.seen = stamp.marks
	b.mu.Lock()
	marked := old != nil && b.markOf(route) > old.seen
	b.mu.Unlock()
	same := old != nil && !marked && old.revision == next.revision
	changed := old == nil || marked || !old.omitted.equal(next.omitted) || old.scopeValues != next.scopeValues ||
		len(old.types) != len(next.types)
	facts := b.factsOf(route.plugin)
	// A connection has a place, and so is surveyed, whether or not it declares anything that is shown.
	facts.place(route.connection)
	gone := map[string]*typeState{}
	if old != nil {
		for _, t := range old.types {
			gone[t.id] = t
		}
	}
	for _, t := range next.types {
		kept := gone[t.id]
		delete(gone, t.id)
		// Every type is applied, whatever has changed already.
		changed = b.applyType(route, facts, t, kept, same) || changed
	}
	for id := range gone {
		facts.drop(route.connection, id, true, true)
	}
	b.applyScopeValues(route, facts, next.scopeValues)
	b.fill.routes[route] = next
	if changed {
		b.changed(route.plugin)
	}
	return changed
}

// applyType keeps one type of a read: its operations become facts, and what was read of its actions stays while it may
// hold. It says whether anything of an entry changed. publish is held.
func (b *Builder) applyType(route resourceRoute, facts *pluginFacts, t, kept *typeState, same bool) bool {
	declared := kept != nil && kept.digest == t.digest && kept.opsKey == t.opsKey
	changed := !declared
	if !declared {
		facts.drop(route.connection, t.id, false, true)
	}
	for i := range t.ops {
		facts.put(route.connection, declarationKey{t.ops[i].id, t.ops[i].digest}, heldFact{
			typ: t.id, face: t.face, facet: t.facet, keywords: t.keywords, op: t.ops[i].name, action: nil, on: nil,
		})
	}
	switch {
	case kept == nil:
	case same && kept.digest == t.digest && kept.within == t.within:
		t.failed, t.left, t.pending, t.trimmed, t.indexed = kept.failed, kept.left, kept.pending, kept.trimmed, kept.indexed
	default:
		t.failed = kept.failed
		changed = facts.drop(route.connection, t.id, true, false) || kept.indexed != t.indexed || changed
	}
	// What the type says is in its facts; only the read of its actions needs it again.
	t.ops = nil
	if !t.pending {
		t.facet, t.keywords = nil, nil
	}
	return changed
}

// applyScopeValues keeps the one operation that has no type. publish is held.
func (b *Builder) applyScopeValues(route resourceRoute, facts *pluginFacts, declared bool) {
	if !declared {
		facts.drop(route.connection, "", false, true)
		return
	}
	key := declarationKey{resourceID(route.plugin, LaneOp, "", opScopeValues), contentDigest(opScopeValues)}
	facts.put(route.connection, key, heldFact{
		typ: "", face: "", facet: nil, keywords: nil, op: opScopeValues, action: nil, on: nil,
	})
}

// actionTasks are the reads of actions that route has pending: what failed last goes last.
func (b *Builder) actionTasks(stamp fillStamp, route resourceRoute) []actionTask {
	b.publish.Lock()
	defer b.publish.Unlock()
	state := b.fill.routes[route]
	if b.fill.hold != stamp.hold || state == nil {
		return nil
	}
	var pending []*typeState
	for _, t := range state.types {
		if t.pending {
			pending = append(pending, t)
		}
	}
	slices.SortStableFunc(pending, func(x, y *typeState) int { return compareFailed(x.failed, y.failed) })
	tasks := make([]actionTask, len(pending))
	for i, t := range pending {
		tasks[i] = actionTask{typ: t.id, provider: state.provider, revision: state.revision}
	}
	return tasks
}

// readType reads the actions of one type.
func (b *Builder) readType(ctx context.Context, stamp fillStamp, route resourceRoute, task actionTask) outcome {
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: false}
	}
	var catalog resourcev2.Catalog
	catalog.Provider, catalog.Revision = task.provider, task.revision
	catalog.Types = make([]resourcev2.ResourceType, 1)
	catalog.Types[0].Type = task.typ
	readCtx, cancel := b.bound(ctx)
	defer cancel()
	list, err := b.source.TypeActions(readCtx, route.plugin, route.connection, task.typ, catalog)
	again := err != nil && retryable(err)
	if again {
		b.unanswered(stamp, route)
	}
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: again}
	}
	b.publish.Lock()
	defer b.publish.Unlock()
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: false}
	}
	b.applyActions(route, task.typ, list, err, again)
	if !again {
		delete(b.fill.failed, route)
	}
	return outcome{kept: !again, over: false, failed: again}
}

// unanswered records that the last read of route did not answer.
func (b *Builder) unanswered(stamp fillStamp, route resourceRoute) {
	b.publish.Lock()
	defer b.publish.Unlock()
	if b.fill.hold == stamp.hold {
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

// applyActions keeps the actions of one type, that they cannot be read, or, of a read that may succeed later, only that it
// failed. An answer of either other kind replaces what was held of the type's actions, and what was left out of them.
// publish is held.
func (b *Builder) applyActions(route resourceRoute, typ string, list []sdkaction.Descriptor, err error, again bool) {
	state := b.fill.routes[route]
	if state == nil {
		return
	}
	at, found := slices.BinarySearchFunc(state.types, typ, compareTypeID)
	if !found {
		return
	}
	t := *state.types[at]
	if again {
		b.fill.failures++
		t.failed = b.fill.failures
		state.types[at] = &t
		return
	}
	facts := b.factsOf(route.plugin)
	facts.drop(route.connection, typ, true, false)
	t.pending, t.failed, t.trimmed, t.indexed = false, 0, false, err == nil
	t.left = omissions{keys: nil, more: 0}
	var actions []actionFact
	if err == nil {
		actions, t.left = admitActions(route.plugin, &t, list, b.limits.perPlugin)
	}
	for i := range actions {
		facts.put(route.connection, declarationKey{actions[i].id, actions[i].variant}, heldFact{
			typ: typ, face: t.face, facet: t.facet, keywords: t.keywords, op: "", action: &actions[i], on: nil,
		})
	}
	// What the type says is in its facts from here on.
	t.facet, t.keywords = nil, nil
	state.types[at] = &t
	b.changed(route.plugin)
	// The room is applied when what was added may be past it, and before a publication (trimHeld): not after every read.
	if facts.added > b.limits.perPlugin {
		b.trim(route.plugin, facts, b.inventory)
	}
}
