package toolcatalog

import (
	"context"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// The index limits. None of them makes the host refuse a plugin or a tool that works: an entry over a limit is left out of
// the index and counted.
const (
	maxEntryConnections = 1024
	maxPluginEntries    = 16384
	maxEntries          = 32768
)

// Options make a [Builder].
type Options struct {
	// Context is the base of the reads that the builder starts itself. It carries their principal, and its end stops them.
	Context context.Context
	// Source is required.
	Source Source
	// Families are the host's families.
	Families []HostTools
	// Timeout bounds the reads of a build: the inventory, the plugins, and the actions of all of them. Zero bounds none.
	Timeout time.Duration
}

// Snapshot is one published generation of the index. Its maps, slices and entries are shared with every reader and are not
// changed.
type Snapshot struct {
	Generation uint64
	// Changed says that the entries, the omitted counts or the plugins differ from the generation before.
	Changed bool
	// Entries are the host's, then each plugin's in the order of the plugin ids, each part in the order of its entry ids.
	Entries []*Entry
	// Omitted counts, by plugin, the entries that the index limits left out.
	Omitted map[string]int
	// Plugins are the names of the running plugins by id, cleaned.
	Plugins map[string]string
}

type limits struct {
	connections, perPlugin, total int
}

// familyTool is one tool of a host family as the family declares it now.
type familyTool struct {
	family string
	tool   HostTool
}

type subscriber struct {
	changed func(Snapshot)
	stopped atomic.Bool
}

// Builder keeps the index. Signals coalesce: one that arrives during a build causes exactly one more. It has no clock of its
// own.
type Builder struct {
	source   Source
	families []HostTools
	timeout  time.Duration
	limits   limits
	ctx      context.Context //nolint:containedctx // The base of the builder's own reads; Close ends it.
	cancel   context.CancelFunc
	wg       sync.WaitGroup // the loop of Request

	// build keeps one pass over the source at a time, and guards the readiness of the last one.
	build     sync.Mutex
	readiness map[string][]string
	partial   bool

	// publish orders the generations and the callbacks of each, and guards the parts they are made of. No source or family is
	// read under it, so that a change of the host's tools never waits for a slow read.
	publish     sync.Mutex
	plugins     map[string]part
	names       map[string]string
	host        part
	hostApplied uint64 // the read of the families that host is made of

	// mu guards the fields below. It is never held across a call out.
	mu            sync.Mutex
	snapshot      Snapshot
	subscribers   []*subscriber
	unsubscribe   []func()
	hostReads     uint64
	dirty, active bool
	closed        bool
}

// New makes a builder and subscribes to the families. It reads nothing until [Builder.Request], [Builder.Build] or a change
// of a family.
func New(o Options) *Builder {
	base := o.Context
	if base == nil {
		base = context.Background()
	}
	b := &Builder{ //nolint:exhaustruct // The locks and the state start at their zero values.
		source: o.Source, families: o.Families, timeout: o.Timeout,
		limits: limits{connections: maxEntryConnections, perPlugin: maxPluginEntries, total: maxEntries},
	}
	b.ctx, b.cancel = context.WithCancel(base)
	for _, family := range b.families {
		stop := family.Subscribe(b.hostChanged)
		b.mu.Lock()
		b.unsubscribe = append(b.unsubscribe, stop)
		b.mu.Unlock()
	}
	return b
}

// Request asks for a build and returns at once.
func (b *Builder) Request() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.dirty = true
	if b.active {
		return
	}
	b.active = true
	b.wg.Add(1)
	go b.loop()
}

func (b *Builder) loop() {
	defer b.wg.Done()
	for {
		b.mu.Lock()
		if b.closed || !b.dirty || b.ctx.Err() != nil {
			b.active = false
			b.mu.Unlock()
			return
		}
		b.dirty = false
		b.mu.Unlock()
		b.Build(b.ctx)
	}
}

// Build makes one synchronous pass, reading as the principal of ctx, and returns after the subscribers did. It publishes
// nothing when ctx ends or the builder closes. A subscriber must not call it, and a caller holds no lock that one takes.
func (b *Builder) Build(ctx context.Context) {
	b.build.Lock()
	defer b.build.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(b.ctx, cancel)
	defer stop()
	if b.done(ctx) {
		return
	}
	read := b.read(ctx)
	hostRead, tools := b.readHost()

	b.publish.Lock()
	defer b.publish.Unlock()
	if b.done(ctx) {
		return
	}
	b.readiness, b.partial = read.connected, read.partial
	generation := b.snapshot.Generation + 1
	b.applyHost(hostRead, tools, generation)
	plugins := make(map[string]part, len(read.actions))
	for id, actions := range read.actions {
		plugins[id] = pluginPart(id, actions, b.plugins[id].entries, b.limits, generation)
	}
	b.plugins, b.names = plugins, read.names
	b.emit(generation)
}

func (b *Builder) done(ctx context.Context) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed || b.ctx.Err() != nil || ctx.Err() != nil
}

// reading is what one pass read of the source.
type reading struct {
	names     map[string]string
	actions   map[string][]declared
	connected map[string][]string
	partial   bool
}

func (b *Builder) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	if b.timeout <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, b.timeout)
}

func (b *Builder) read(ctx context.Context) reading {
	inventoryCtx, cancel := b.bound(ctx)
	defer cancel()
	inventory := b.source.Inventory(inventoryCtx)
	connected := inventory.Connected
	if !inventory.Complete && inventory.Transient && !b.partial {
		connected = retainedIDs(b.readiness, inventory.Configured)
	}
	out := reading{names: nil, actions: nil, connected: connected, partial: !inventory.Complete}

	// The actions are read under a bound of their own: a read of the connections that used the whole of its time must not
	// leave the lists to fail on a context that ended.
	actionCtx, actionCancel := b.bound(ctx)
	defer actionCancel()
	plugins, err := b.source.Plugins(actionCtx)
	if err != nil {
		return out
	}
	out.names = make(map[string]string, len(plugins))
	out.actions = make(map[string][]declared, len(plugins))
	for _, id := range slices.Sorted(maps.Keys(plugins)) {
		out.names[id] = titleText(plugins[id])
		out.actions[id] = b.pluginActions(actionCtx, id, inventory, connected)
	}
	return out
}

// pluginActions reads the actions of one plugin: its plugin actions, and its connection actions on one route. A read that
// fails leaves its actions out.
func (b *Builder) pluginActions(ctx context.Context, plugin string, inventory Inventory, connected map[string][]string) []declared {
	routes := []string{""}
	if route, ok := b.listingConnection(plugin, inventory, connected); ok {
		routes = append(routes, route)
	}
	runs := runsOn{plugin: plugin, connected: connected[plugin], loans: inventory.Lent, byOwner: map[string][]string{}}
	var out []declared
	for _, route := range routes {
		list, err := b.source.Actions(ctx, plugin, route)
		if err != nil {
			continue
		}
		out = slices.Grow(out, len(list))
		for i := range list {
			if next, ok := runs.declare(&list[i]); ok {
				out = append(out, next)
			}
		}
	}
	return out
}

// runsOn is where the actions of one plugin run. The entries of one owner share their connections.
type runsOn struct {
	plugin    string
	connected []string
	loans     []Loan
	byOwner   map[string][]string // "" for the plugin's own
}

// declare gives an action its lane and connections, unless it is not one that an agent is offered.
func (r *runsOn) declare(d *sdkaction.Descriptor) (declared, bool) {
	next := declared{descriptor: d, lane: LanePluginAction, connections: nil}
	if !Eligible(d) || !OptedIn(d) {
		return next, false
	}
	switch d.Scope {
	case sdkaction.ScopePlugin:
		return next, true
	case sdkaction.ScopeConnection:
		next.lane = LaneConnectionAction
	case sdkaction.ScopeInstance, sdkaction.ScopeType:
		return next, false
	default:
		return next, false
	}
	ids, known := r.byOwner[d.ConnectionOwner]
	if !known {
		if d.ConnectionOwner == "" {
			ids = sortedIDs(r.connected)
		} else {
			ids = lentIDs(r.loans, r.plugin, d.ConnectionOwner)
		}
		r.byOwner[d.ConnectionOwner] = ids
	}
	next.connections = ids
	return next, true
}

// listingConnection names a connection to read the connection actions of plugin under. The descriptors do not depend on the
// connection, so any connection that the plugin may run on serves: its own, else a started one that it may borrow and that
// the host allows it to be sent. A plugin with no such connection offers no connection action: no other id reaches it.
func (b *Builder) listingConnection(plugin string, inventory Inventory, connected map[string][]string) (string, bool) {
	for _, ids := range [][]string{connected[plugin], inventory.Configured[plugin]} {
		if len(ids) > 0 {
			return slices.Min(ids), true
		}
	}
	var usable []string
	for _, loan := range inventory.Lent {
		if loan.Consumer == plugin && loan.Started && b.source.BorrowAllowed(plugin, loan.Owner, loan.Connection) {
			usable = append(usable, loan.Connection)
		}
	}
	if len(usable) == 0 {
		return "", false
	}
	return slices.Min(usable), true
}

// sortedIDs is a sorted copy of ids, each once.
func sortedIDs(ids []string) []string {
	out := slices.Clone(ids)
	slices.Sort(out)
	return slices.Compact(out)
}

// lentIDs are the connections that owner lends consumer.
func lentIDs(loans []Loan, consumer, owner string) []string {
	var ids []string
	for _, loan := range loans {
		if loan.Consumer == consumer && loan.Owner == owner {
			ids = append(ids, loan.Connection)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// retainedIDs intersects the last readiness with the profiles that still exist. Neither input is edited.
func retainedIDs(previous, configured map[string][]string) map[string][]string {
	ids := make(map[string][]string)
	for plugin, ready := range previous {
		current := configured[plugin]
		if len(current) == 0 {
			continue
		}
		present := make(map[string]bool, len(current))
		for _, id := range current {
			present[id] = true
		}
		for _, id := range ready {
			if present[id] {
				ids[plugin] = append(ids[plugin], id)
			}
		}
	}
	return ids
}

// readHost asks every family for its tools, with no lock held: a family may hold its own lock while it says that they
// changed. The number says which read saw the newer tools.
func (b *Builder) readHost() (uint64, []familyTool) {
	b.mu.Lock()
	b.hostReads++
	read := b.hostReads
	b.mu.Unlock()
	var out []familyTool
	for _, family := range b.families {
		id, tools := family.ID(), family.Tools()
		out = slices.Grow(out, len(tools))
		for _, tool := range tools {
			out = append(out, familyTool{family: id, tool: tool})
		}
	}
	return read, out
}

// applyHost makes the host part of a read, unless a later read made it already. publish is held.
func (b *Builder) applyHost(read uint64, tools []familyTool, generation uint64) {
	if read < b.hostApplied {
		return
	}
	b.hostApplied = read
	b.host = hostPart(tools, b.host.entries, b.limits, generation)
}

// hostChanged publishes a generation with the families' tools as they are now before it returns, so that a removed tool is
// not left while a slow read runs, and then asks for a whole build.
func (b *Builder) hostChanged() {
	defer b.Request()
	if b.done(b.ctx) {
		return
	}
	read, tools := b.readHost()
	b.publish.Lock()
	defer b.publish.Unlock()
	if b.done(b.ctx) {
		return
	}
	generation := b.snapshot.Generation + 1
	b.applyHost(read, tools, generation)
	b.emit(generation)
}

// emit publishes the generation of the parts and tells the subscribers. publish is held, and mu is not.
func (b *Builder) emit(generation uint64) {
	next := Snapshot{Generation: generation, Changed: false, Entries: nil, Omitted: nil, Plugins: b.names}
	order := slices.Sorted(maps.Keys(b.plugins))
	room := b.limits.total
	same, offset := true, 0
	previous := b.snapshot.Entries
	// take is the part of a plugin's entries that the generation has room for; what it has none for is counted.
	take := func(plugin string, p part) []*Entry {
		kept := p.entries[:min(room, len(p.entries))]
		room -= len(kept)
		if omitted := p.omitted + len(p.entries) - len(kept); omitted > 0 {
			if next.Omitted == nil {
				next.Omitted = map[string]int{}
			}
			next.Omitted[plugin] += omitted
		}
		same = same && offset+len(kept) <= len(previous) && slices.Equal(previous[offset:offset+len(kept)], kept)
		offset += len(kept)
		return kept
	}
	parts := make([][]*Entry, 0, len(order)+1)
	parts = append(parts, take(ident.HostPlugin, b.host))
	for _, plugin := range order {
		parts = append(parts, take(plugin, b.plugins[plugin]))
	}
	same = same && offset == len(previous)
	if same {
		next.Entries = previous
	} else {
		next.Entries = slices.Clip(slices.Concat(parts...))
	}
	next.Changed = !same || !maps.Equal(next.Omitted, b.snapshot.Omitted) || !maps.Equal(next.Plugins, b.snapshot.Plugins)

	b.mu.Lock()
	b.snapshot = next
	subscribers := slices.Clone(b.subscribers)
	b.mu.Unlock()
	for _, s := range subscribers {
		if !s.stopped.Load() {
			s.changed(next)
		}
	}
}

// Subscribe calls changed after every generation, also one with nothing new, one generation at a time and in order, with no
// lock that [Builder.Snapshot] or [Builder.Request] takes. The function it returns ends the calls; one that runs goes on.
func (b *Builder) Subscribe(changed func(Snapshot)) func() {
	s := &subscriber{changed: changed, stopped: atomic.Bool{}}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subscribers = append(b.subscribers, s)
	return func() {
		s.stopped.Store(true)
		b.mu.Lock()
		defer b.mu.Unlock()
		b.subscribers = slices.DeleteFunc(b.subscribers, func(other *subscriber) bool { return other == s })
	}
}

// Snapshot is the last published generation.
func (b *Builder) Snapshot() Snapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.snapshot
}

// Close ends the builder: no generation is published after it, and it returns once the build and the callbacks that were
// running ended. A subscriber must not call it.
func (b *Builder) Close() {
	b.mu.Lock()
	b.closed = true
	unsubscribe := b.unsubscribe
	b.unsubscribe = nil
	b.mu.Unlock()
	for _, stop := range unsubscribe {
		stop()
	}
	b.cancel()
	b.wg.Wait()
	// A pass or a change that began before holds one of these until it ends, and finds the builder closed after.
	b.build.Lock()
	defer b.build.Unlock()
	b.publish.Lock()
	defer b.publish.Unlock()
}
