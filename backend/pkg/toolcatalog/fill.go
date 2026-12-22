package toolcatalog

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The fill reads the resource types of the connected connections and the actions of each, and only while resources are
// held. It runs beside the builds, on a goroutine of its own, and holds no lock across a read. It works from the inventory
// of the last build: a signal or a build that arrives ends its pass, and that build starts the next one. A read is dropped
// when the hold, the inventory or the mark of its connection moved while it ran, and nothing more is sent to a connection
// that such a change may have taken away.

const (
	// actionReads is how many reads of the actions of a type are under way at once.
	actionReads = 2
	// maxMarks is the most connections that are marked apart. Past it, everything is marked.
	maxMarks = 1024
	// The codes of a read that may succeed later: it says nothing of the type.
	codeUnavailable   = "UNAVAILABLE"
	codeResetRequired = "RESET_REQUIRED"
)

// resourceRoute is one connection of a plugin. As a mark, no connection stands for the plugin's, and no plugin for all.
type resourceRoute struct{ plugin, connection string }

// fillState is what the fill has read under one hold. publish guards it.
type fillState struct {
	hold   uint64
	routes map[resourceRoute]*routeState
	// versions count the changes of what was read of each plugin, so that a part is made again only when it may differ.
	versions map[string]uint64
}

func (f *fillState) changed(plugin string) {
	if f.versions == nil {
		f.versions = map[string]uint64{}
	}
	f.versions[plugin]++
}

// fillStamp is what the builder was when a pass of the fill started.
type fillStamp struct{ hold, signals, commits, marks uint64 }

// HoldResources asks for the resource entries: the fill reads them until every hold is released. The release drops them
// and ends the reads under way, and returns without waiting for them. It is safe to call more than once.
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

	b.publish.Lock()
	// A hold that was taken since keeps what its own fill read.
	if b.fill.hold == hold {
		b.fill = fillState{hold: 0, routes: nil, versions: nil}
		b.publishResources()
	}
	b.publish.Unlock()
	b.deliver()
}

// Invalidate says that what was read of a connection, of every connection of a plugin (connection ""), or of all of them
// (plugin "") is stale. It marks them and calls nothing: a held fill reads them again.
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

// fillPass reads the types of the connections, which gives every operation at once, and then the actions of the types that
// have none read.
func (b *Builder) fillPass(ctx context.Context, stamp fillStamp, all bool) {
	routes := b.fillRoutes(stamp, all)
	read := routes[:0]
	for _, route := range routes {
		kept, pass := b.readTypes(ctx, stamp, route)
		if !pass {
			return
		}
		if kept {
			read = append(read, route)
		}
	}
	if b.readActions(ctx, stamp, b.actionTasks(stamp, read)) {
		b.publish.Lock()
		if _, pass := b.current(ctx, stamp, resourceRoute{"", ""}); pass {
			b.publishResources()
		}
		b.publish.Unlock()
		b.deliver()
	}
}

// fillRoutes are the connected connections that a pass reads the types of: all of them, or those that are marked or new.
func (b *Builder) fillRoutes(stamp fillStamp, all bool) []resourceRoute {
	b.publish.Lock()
	defer b.publish.Unlock()
	if b.fill.hold != stamp.hold {
		b.fill = fillState{hold: stamp.hold, routes: map[resourceRoute]*routeState{}, versions: nil}
	}
	if b.inventory.Unread {
		return nil
	}
	var routes []resourceRoute
	for _, plugin := range slices.Sorted(maps.Keys(b.names)) {
		for _, connection := range slices.Sorted(slices.Values(b.inventory.Connected[plugin])) {
			route := resourceRoute{plugin, connection}
			state := b.fill.routes[route]
			b.mu.Lock()
			wanted := all || state == nil || b.markOf(route) > state.seen
			b.mu.Unlock()
			if wanted {
				routes = append(routes, route)
			}
		}
	}
	return routes
}

// readTypes reads the types of one connection and publishes their operations. It says whether it kept the answer, and
// then whether the pass goes on.
func (b *Builder) readTypes(ctx context.Context, stamp fillStamp, route resourceRoute) (bool, bool) {
	if read, goOn := b.current(ctx, stamp, route); !read {
		return false, goOn
	}
	readCtx, cancel := b.bound(ctx)
	defer cancel()
	answer, err := b.source.ResourceTypes(readCtx, route.plugin, route.connection)
	if read, goOn := b.current(ctx, stamp, route); !read {
		return false, goOn
	}
	// What failed keeps its mark, and is read again by the next pass.
	if err != nil {
		return false, true
	}
	next := admitTypes(route.plugin, answer, b.limits)
	b.publish.Lock()
	// Asked again with publish held: no build publishes from here on, so what is kept is of the last one's inventory.
	read, goOn := b.current(ctx, stamp, route)
	if !read {
		b.publish.Unlock()
		return false, goOn
	}
	if b.apply(route, next, stamp) {
		b.publishResources()
	}
	b.publish.Unlock()
	b.deliver()
	return true, true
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
	changed := old == nil || old.omitted != next.omitted || old.scopeValues != next.scopeValues || len(old.types) != len(next.types)
	for _, t := range next.types {
		var kept *typeState
		fresh := t.indexed
		if old != nil {
			if at, found := slices.BinarySearchFunc(old.types, t.id, compareTypeID); found {
				kept = old.types[at]
			}
		}
		changed = changed || kept == nil || kept.digest != t.digest || !slices.Equal(kept.ops, t.ops)
		if same && kept != nil && kept.digest == t.digest && kept.within == t.within {
			t.actions, t.left, t.pending = kept.actions, kept.left, kept.pending
			t.setIndexed(kept.indexed)
			continue
		}
		changed = changed || kept != nil && (len(kept.actions) > 0 || kept.indexed != fresh)
	}
	b.fill.routes[route] = next
	if changed {
		b.fill.changed(route.plugin)
	}
	return changed
}

// actionTask is one read of the actions of a type.
type actionTask struct {
	route              resourceRoute
	typ                string
	provider, revision string
}

func (b *Builder) actionTasks(stamp fillStamp, routes []resourceRoute) []actionTask {
	b.publish.Lock()
	defer b.publish.Unlock()
	if b.fill.hold != stamp.hold {
		return nil
	}
	var tasks []actionTask
	for _, route := range routes {
		state := b.fill.routes[route]
		if state == nil {
			continue
		}
		for _, t := range state.types {
			if t.pending {
				tasks = append(tasks, actionTask{route: route, typ: t.id, provider: state.provider, revision: state.revision})
			}
		}
	}
	return tasks
}

// readActions makes the reads of tasks, actionReads at a time, and says whether it kept an answer.
func (b *Builder) readActions(ctx context.Context, stamp fillStamp, tasks []actionTask) bool {
	var next atomic.Int64
	var kept atomic.Bool
	var group sync.WaitGroup
	for range min(actionReads, len(tasks)) {
		group.Go(func() {
			for at := next.Add(1) - 1; at < int64(len(tasks)); at = next.Add(1) - 1 {
				read, pass := b.readType(ctx, stamp, tasks[at])
				if !pass {
					return
				}
				if read {
					kept.Store(true)
				}
			}
		})
	}
	group.Wait()
	return kept.Load()
}

func (b *Builder) readType(ctx context.Context, stamp fillStamp, task actionTask) (bool, bool) {
	if read, goOn := b.current(ctx, stamp, task.route); !read {
		return false, goOn
	}
	var catalog resourcev2.Catalog
	catalog.Provider, catalog.Revision = task.provider, task.revision
	catalog.Types = make([]resourcev2.ResourceType, 1)
	catalog.Types[0].Type = task.typ
	readCtx, cancel := b.bound(ctx)
	defer cancel()
	list, err := b.source.TypeActions(readCtx, task.route.plugin, task.route.connection, task.typ, catalog)
	if read, goOn := b.current(ctx, stamp, task.route); !read {
		return false, goOn
	}
	if err != nil && retryable(err) {
		return false, true
	}
	b.publish.Lock()
	defer b.publish.Unlock()
	if read, goOn := b.current(ctx, stamp, task.route); !read {
		return false, goOn
	}
	b.applyActions(task, list, err)
	return true, true
}

// retryable says that a read may succeed later with nothing moved.
func retryable(err error) bool {
	code := resourcev2.ErrorCode(err)
	return code == codeUnavailable || code == codeResetRequired ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// applyActions keeps the actions of one type, or that they cannot be read. publish is held.
func (b *Builder) applyActions(task actionTask, list []sdkaction.Descriptor, err error) {
	state := b.fill.routes[task.route]
	if state == nil {
		return
	}
	at, found := slices.BinarySearchFunc(state.types, task.typ, compareTypeID)
	if !found {
		return
	}
	t := *state.types[at]
	t.pending = false
	t.setIndexed(err == nil)
	if err == nil {
		t.actions, t.left = admitActions(task.route.plugin, t.facet, list, b.limits.perPlugin)
	}
	state.types[at] = &t
	b.fill.changed(task.route.plugin)
}
