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
// Connections take turns, from the one after the last that was read. A read that may succeed later ends its connection's
// reads for the pass, and what failed goes last in the next one, so that no connection starves another.

const (
	// fillReads is how many reads of a pass are under way at once.
	fillReads = 2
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
	// failed are the connections whose types the last read did not answer.
	failed map[resourceRoute]bool
	// failures counts the reads of actions that may succeed later, so that the types they were of are read last.
	failures uint64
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
		b.fill = fillState{hold: 0, routes: nil, versions: nil, failed: nil, failures: 0}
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
	route  resourceRoute
	types  bool // its types are to be read
	tasks  []actionTask
	flying int
	// kept says that an answer of its actions waits for a publication.
	kept bool
}

// actionTask is one read of the actions of a type.
type actionTask struct {
	typ                string
	provider, revision string
}

// fillWork is the reads of one pass, which fillReads goroutines take in turns.
type fillWork struct {
	mu      sync.Mutex
	changed sync.Cond
	turns   []*connectionWork // the next to be read first
	over    bool
}

// next takes a read: of the connection with the fewest under way, the first of them in turn. It waits while a read under
// way may still give more, and says false when the pass has none left.
func (w *fillWork) next() (*connectionWork, *actionTask, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for !w.over {
		pick, flying := -1, false
		for at, work := range w.turns {
			flying = flying || work.flying > 0
			if (work.types || len(work.tasks) > 0) && (pick < 0 || work.flying < w.turns[pick].flying) {
				pick = at
			}
		}
		if pick >= 0 {
			work := w.turns[pick]
			w.turns = append(slices.Delete(w.turns, pick, pick+1), work)
			work.flying++
			if work.types {
				work.types = false
				return work, nil, true
			}
			task := work.tasks[0]
			work.tasks = work.tasks[1:]
			return work, &task, true
		}
		if !flying {
			return nil, nil, false
		}
		w.changed.Wait()
	}
	return nil, nil, false
}

// done takes what a read of work came to, and says whether that was the connection's last with answers to publish.
func (w *fillWork) done(work *connectionWork, got outcome, more []actionTask, actions bool) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	defer w.changed.Broadcast()
	work.flying--
	w.over = w.over || got.over
	work.tasks = append(work.tasks, more...)
	work.kept = work.kept || actions && got.kept
	if got.failed {
		work.tasks = nil
	}
	last := work.kept && work.flying == 0 && len(work.tasks) == 0
	if last {
		work.kept = false
	}
	return last && !w.over
}

// fillPass reads the types of the connections, which gives every operation at once, and the actions of the types that have
// none read, publishing each connection's when its last read ends.
func (b *Builder) fillPass(ctx context.Context, stamp fillStamp, all bool) {
	routes := b.fillRoutes(stamp, all)
	if !all {
		// What was marked leaves the publication before it is read again.
		b.publishFill(ctx, stamp)
	}
	var w fillWork
	w.changed.L = &w.mu
	w.turns = make([]*connectionWork, 0, len(routes))
	for _, route := range routes {
		w.turns = append(w.turns, &connectionWork{route: route, types: true, tasks: nil, flying: 0, kept: false})
	}
	var group sync.WaitGroup
	for range min(fillReads, len(routes)*maxIndexedTypes) {
		group.Go(func() {
			for work, task, ok := w.next(); ok; work, task, ok = w.next() {
				b.mu.Lock()
				b.cursor = work.route
				b.mu.Unlock()
				var got outcome
				var more []actionTask
				if task == nil {
					got = b.readTypes(ctx, stamp, work.route)
					if got.kept {
						more = b.actionTasks(stamp, work.route)
					}
				} else {
					got = b.readType(ctx, stamp, work.route, *task)
				}
				if w.done(work, got, more, task != nil) {
					b.publishFill(ctx, stamp)
				}
			}
		})
	}
	group.Wait()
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
// those that are marked or new.
func (b *Builder) fillRoutes(stamp fillStamp, all bool) []resourceRoute {
	b.publish.Lock()
	defer b.publish.Unlock()
	if b.fill.hold != stamp.hold {
		b.fill = fillState{hold: stamp.hold, routes: map[resourceRoute]*routeState{}, versions: nil, failed: map[resourceRoute]bool{}, failures: 0}
	}
	if b.inventory.Unread {
		return nil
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
	return turnOrder(routes, b.cursor, b.fill.failed)
}

// readTypes reads the types of one connection and publishes their operations.
func (b *Builder) readTypes(ctx context.Context, stamp fillStamp, route resourceRoute) outcome {
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: false}
	}
	readCtx, cancel := b.bound(ctx)
	defer cancel()
	answer, err := b.source.ResourceTypes(readCtx, route.plugin, route.connection)
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: false}
	}
	var next *routeState
	if err == nil {
		next = admitTypes(route.plugin, answer, b.limits)
	}
	b.publish.Lock()
	// Asked again with publish held: no build publishes from here on, so what is kept is of the last one's inventory.
	if read, pass := b.current(ctx, stamp, route); !read {
		b.publish.Unlock()
		return outcome{kept: false, over: !pass, failed: false}
	}
	// What failed keeps its mark, is read again by the next pass, and goes last in it.
	if err != nil {
		b.fill.failed[route] = true
		b.publish.Unlock()
		return outcome{kept: false, over: false, failed: true}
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
	for _, t := range next.types {
		var kept *typeState
		fresh := t.indexed
		if old != nil {
			if at, found := slices.BinarySearchFunc(old.types, t.id, compareTypeID); found {
				kept = old.types[at]
			}
		}
		changed = changed || kept == nil || kept.digest != t.digest || !slices.Equal(kept.ops, t.ops)
		if kept != nil {
			t.failed = kept.failed
		}
		if same && kept != nil && kept.digest == t.digest && kept.within == t.within {
			t.actions, t.left, t.pending = kept.actions, kept.left, kept.pending
			t.setIndexed(kept.indexed)
			continue
		}
		changed = changed || kept != nil && (len(kept.actions) > 0 || kept.indexed != fresh)
	}
	b.fill.routes[route] = next
	if changed {
		b.changed(route.plugin)
	}
	return changed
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
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: false}
	}
	again := err != nil && retryable(err)
	b.publish.Lock()
	defer b.publish.Unlock()
	if read, pass := b.current(ctx, stamp, route); !read {
		return outcome{kept: false, over: !pass, failed: false}
	}
	b.applyActions(route, task.typ, list, err, again)
	return outcome{kept: !again, over: false, failed: again}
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
// failed. publish is held.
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
	t.pending, t.failed = false, 0
	t.setIndexed(err == nil)
	if err == nil {
		t.actions, t.left = admitActions(route.plugin, &t, list, b.limits.perPlugin)
	}
	state.types[at] = &t
	b.trimActions(route.plugin)
	b.changed(route.plugin)
}

// trimActions keeps what the fill holds of one plugin's actions within the plugin's room: the first by id, over its types,
// connections and variants. publish is held.
func (b *Builder) trimActions(plugin string) {
	type key struct{ id, variant string }
	var held []*routeState
	for route, state := range b.fill.routes {
		if route.plugin == plugin {
			held = append(held, state)
		}
	}
	kept := map[key]bool{}
	for _, state := range held {
		for _, t := range state.types {
			for i := range t.actions {
				kept[key{t.actions[i].id, t.actions[i].variant}] = true
			}
		}
	}
	if len(kept) <= b.limits.perPlugin {
		return
	}
	keys := slices.SortedFunc(maps.Keys(kept), func(x, y key) int { return cmpStrings(x.id, x.variant, y.id, y.variant) })
	first := keys[b.limits.perPlugin]
	past := func(a actionFact) bool { return cmpStrings(a.id, a.variant, first.id, first.variant) >= 0 }
	for _, state := range held {
		for at, t := range state.types {
			if slices.ContainsFunc(t.actions, past) {
				state.types[at] = cutActions(t, past)
			}
		}
	}
}

// cutActions is t without the actions that are past the room, which are counted as left out.
func cutActions(t *typeState, past func(actionFact) bool) *typeState {
	next := *t
	next.left = t.left.clone()
	next.actions = nil
	for _, action := range t.actions {
		if past(action) {
			next.left.add("action", t.id, action.name)
			continue
		}
		next.actions = append(next.actions, action)
	}
	return &next
}
