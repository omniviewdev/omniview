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

	// publish orders the generations, and guards the parts they are made of. No source or family is read under it, so that a
	// change of the host's tools never waits for a slow read.
	publish     sync.Mutex
	plugins     map[string]part
	names       map[string]string
	host        part
	hostApplied uint64 // the read of the families that host is made of

	deliveries sync.WaitGroup // the delivery that runs

	// mu guards the fields below. It is never held across a call out.
	mu            sync.Mutex
	snapshot      Snapshot
	subscribers   []*subscriber
	unsubscribe   []func()
	hostReads     uint64
	signals       uint64     // counts Request, so that a pass knows that a newer signal overtook it
	undelivered   []Snapshot // the generations that the subscribers have not been told of, in order
	delivering    bool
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
	b.signals++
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
	for b.next() {
		b.deliver()
	}
}

// next makes the build that the signals asked for, and says false when there is none. It looks only once it is its turn to
// read: a build that was running then has taken the signals that came before it read.
func (b *Builder) next() bool {
	b.build.Lock()
	defer b.build.Unlock()
	b.mu.Lock()
	wanted := !b.closed && b.dirty && b.ctx.Err() == nil
	b.active = wanted
	b.mu.Unlock()
	if wanted {
		b.catchUp(b.ctx)
	}
	return wanted
}

// Build makes a synchronous build, reading as the principal of ctx, and publishes it: a pass that a newer signal overtook is
// dropped and read again. It publishes nothing when ctx ends or the builder closes. The subscribers have been told when it
// returns, unless a delivery was running already: then that one tells them next.
func (b *Builder) Build(ctx context.Context) {
	b.buildNow(ctx)
	b.deliver()
}

func (b *Builder) buildNow(ctx context.Context) {
	b.build.Lock()
	defer b.build.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(b.ctx, cancel)
	defer stop()
	b.catchUp(ctx)
}

// catchUp passes over the source until a pass that no signal overtook is published. build is held.
func (b *Builder) catchUp(ctx context.Context) {
	for !b.done(ctx) {
		if b.pass(ctx) {
			return
		}
	}
}

// pass reads once and publishes what it read. It says false when a signal arrived since it began, and then it leaves
// everything as it was, the readiness that it may keep once too. build is held.
func (b *Builder) pass(ctx context.Context) bool {
	b.mu.Lock()
	seen := b.signals
	b.mu.Unlock()
	read := b.read(ctx)
	hostRead, tools := b.readHost()

	b.publish.Lock()
	defer b.publish.Unlock()
	if b.done(ctx) {
		return true
	}
	b.mu.Lock()
	overtaken := b.signals != seen
	if !overtaken {
		b.dirty = false
	}
	b.mu.Unlock()
	if overtaken {
		return false
	}
	b.readiness, b.partial = read.connected, read.partial
	generation := b.snapshot.Generation + 1
	b.applyHost(hostRead, tools, generation)
	plugins := make(map[string]part, len(read.actions))
	for id, actions := range read.actions {
		plugins[id] = pluginPart(id, actions, b.plugins[id].entries, b.limits.connections, generation)
	}
	b.plugins, b.names = plugins, read.names
	b.emit(generation)
	return true
}

func (b *Builder) done(ctx context.Context) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed || b.ctx.Err() != nil || ctx.Err() != nil
}

// reading is what one pass read of the source.
type reading struct {
	names     map[string]string
	actions   map[string]selection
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
	out.actions = make(map[string]selection, len(plugins))
	// The plugins take the room of a generation in the order it lists them, so that nothing is built that it cannot hold.
	room := b.limits.total
	for _, id := range slices.Sorted(maps.Keys(plugins)) {
		out.names[id] = titleText(plugins[id])
		selected := b.pluginActions(actionCtx, id, inventory, connected, min(b.limits.perPlugin, room))
		room -= len(selected.actions)
		out.actions[id] = selected
	}
	return out
}

// pluginActions reads the actions of one plugin, its plugin actions and its connection actions on one route, and keeps at
// most limit of them. A read that fails leaves its actions out.
func (b *Builder) pluginActions(ctx context.Context, plugin string, inventory Inventory, connected map[string][]string, limit int) selection {
	routes := []string{""}
	if route, ok := b.listingConnection(plugin, inventory, connected); ok {
		routes = append(routes, route)
	}
	lists := make([][]sdkaction.Descriptor, 0, len(routes))
	for _, route := range routes {
		if list, err := b.source.Actions(ctx, plugin, route); err == nil {
			lists = append(lists, list)
		}
	}
	runs := runsOn{plugin: plugin, connected: connected[plugin], loans: inventory.Lent, limit: b.limits.connections, byOwner: map[string]cutIDs{}}
	return within(limit, func(yield func(declared)) {
		for _, list := range lists {
			for i := range list {
				if next, ok := runs.declare(&list[i]); ok {
					yield(next)
				}
			}
		}
	})
}

// runsOn is where the actions of one plugin run. The entries of one owner share their connections.
type runsOn struct {
	plugin    string
	connected []string
	loans     []Loan
	limit     int
	byOwner   map[string]cutIDs // "" for the plugin's own
}

// cutIDs are the connections of an entry within its limit, and how many more there are.
type cutIDs struct {
	ids  []string
	more int
}

// declare gives an action its lane and connections, unless it is not one that an agent is offered.
func (r *runsOn) declare(d *sdkaction.Descriptor) (declared, bool) {
	next := declared{descriptor: d, lane: LanePluginAction, connections: nil, more: 0}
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
	runs, known := r.byOwner[d.ConnectionOwner]
	if !known {
		runs = r.connections(d.ConnectionOwner)
		r.byOwner[d.ConnectionOwner] = runs
	}
	next.connections, next.more = runs.ids, runs.more
	return next, true
}

// connections are the plugin's connected ones, or for a delegated action those that owner lends it: the first of them by id
// within the limit, in a slice of their own size.
func (r *runsOn) connections(owner string) cutIDs {
	first := firstIDs{limit: r.limit, kept: nil}
	total := 0
	add := func(id string) {
		total++
		first.add(id)
	}
	if owner == "" {
		for _, id := range r.connected {
			add(id)
		}
	} else {
		for _, loan := range r.loans {
			if loan.Consumer == r.plugin && loan.Owner == owner {
				add(loan.Connection)
			}
		}
	}
	return cutIDs{ids: first.sorted(), more: max(total-r.limit, 0)}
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
// not left while a slow read runs, and asks for a whole build.
func (b *Builder) hostChanged() {
	b.Request()
	b.publishHost()
	b.deliver()
}

func (b *Builder) publishHost() {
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

// deliver tells the subscribers of the generations they have not seen, one at a time and in order, with no lock held: a
// subscriber may build or change a family. When a delivery runs already, in this call's own stack or beside it, it is left to
// deliver what was published.
func (b *Builder) deliver() {
	b.mu.Lock()
	if b.delivering || b.closed || len(b.undelivered) == 0 {
		b.mu.Unlock()
		return
	}
	b.delivering = true
	b.deliveries.Add(1)
	defer b.deliveries.Done()
	for len(b.undelivered) > 0 && !b.closed {
		next := b.undelivered[0]
		b.undelivered = slices.Delete(b.undelivered, 0, 1)
		subscribers := slices.Clone(b.subscribers)
		b.mu.Unlock()
		for _, s := range subscribers {
			if !s.stopped.Load() {
				s.changed(next)
			}
		}
		b.mu.Lock()
	}
	b.delivering = false
	b.mu.Unlock()
}

// emit publishes the generation of the parts, for deliver to tell of. publish is held, and mu is not.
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
	defer b.mu.Unlock()
	b.snapshot = next
	b.undelivered = append(b.undelivered, next)
}

// Subscribe calls changed after every generation that is published: a build that no signal overtook, also one with nothing
// new, and a change of the host's tools. One generation at a time and in order, with no lock of the builder held. The
// function it returns ends the calls; one that runs goes on.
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
	// A pass or a change that began before holds one of these until it ends, and finds the builder closed after. No delivery
	// begins once the builder is closed.
	b.build.Lock()
	defer b.build.Unlock()
	b.publish.Lock()
	defer b.publish.Unlock()
	b.deliveries.Wait()
}
