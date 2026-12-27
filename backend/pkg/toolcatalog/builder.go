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

// Proof says whether the resource entries are all there is, and whether more of them is still to be read.
type Proof struct{ Complete, Reading bool }

// and is the proof of the two parts together.
func (p Proof) and(other Proof) Proof {
	return Proof{Complete: p.Complete && other.Complete, Reading: p.Reading || other.Reading}
}

// ConnectionRef names a connection of a plugin. A Connection of "" is what is of the plugin and of no connection.
type ConnectionRef struct{ Plugin, Connection string }

// Gap names what is missing: of which plugin, on which connection, "" being of no connection, and of which type, "" being
// of no type. Owner is the plugin that lends the connection, where one does.
type Gap struct{ Plugin, Owner, Connection, Type string }

// Missing says what a gap is of.
type Missing uint8

const (
	// MissingEntries are entries that are not in the index, MissingActions actions of the type among them, and
	// MissingConnections a connection that an entry of the index does not list.
	MissingEntries Missing = 1 << iota
	MissingActions
	MissingConnections
)

// Snapshot is one published generation of the index. Its maps, slices and entries are shared with every reader and are not
// changed.
type Snapshot struct {
	Generation uint64
	// Changed says that the entries, the omitted counts or the plugins differ from the generation before.
	Changed bool
	// Entries are the host's, then each plugin's in the order of the plugin ids: its connection and plugin actions, then its
	// resource entries while they are held, each in the order of their entry ids.
	Entries []*Entry
	// Omitted counts, by plugin, the entries that the index limits left out.
	Omitted map[string]int
	// Plugins are the names of the running plugins by id, cleaned.
	Plugins map[string]string
	// ResourcesComplete says that the resource entries are all there is: a hold runs, the inventory was read in full, every
	// connected connection of a running plugin was read since it connected and was marked, and the actions of every type of
	// theirs were read or are none. Actions that could not be read, or that are of a type past the types whose actions are
	// read, leave it false. It does not speak of what the limits left out, which Omitted counts.
	ResourcesComplete bool
	// ResourcesReading says that something is still to be read that a later generation can bring: ask again then. It is
	// false when what keeps the entries from being complete will not change by waiting.
	ResourcesReading bool
	// ResourcesHost is the part of the two above that is of no connection, and ResourcesByConnection the connections of
	// which they are not all read or are still reading. Gaps is all that the index limits and rules left out. A consumer
	// counts only what its caller may see.
	ResourcesHost         Proof
	ResourcesByConnection map[ConnectionRef]Proof
	Gaps                  map[Gap]Missing

	// The fields below are what was read, for a consumer that judges each declaration itself: nothing is left out of them
	// for a limit of the index or a rule of admission.

	// Reads counts the builds that read the source. A generation that a change of a family published has the Reads, the
	// Inventory and the Actions of the generation before.
	Reads uint64
	// HostRead counts the reads of the families that the host entries are made of. A generation that only changed resource
	// entries has both the Reads and the HostRead of the generation before.
	HostRead uint64
	// Inventory is what the source answered, with Connected as the build took it: the last readiness where that was kept.
	Inventory Inventory
	// Actions are the actions that the source answered for each running plugin, one list for each route that was read.
	Actions map[string][][]sdkaction.Descriptor
	// Families are the host's families and their tools.
	Families []Family

	offered map[offering]offer
}

// Offered is the generation from which one family has offered the host tool id with the descriptor of digest without a
// break, as the builder read the families: a tool that was withdrawn and declared again, or passed to another family, has
// a later one. A name that two tools claim is offered by neither. It counts every tool that can run, also one that the
// index has no room for.
func (s Snapshot) Offered(id, digest string) (uint64, bool) {
	o, ok := s.offered[offering{id: id, digest: digest}]
	return o.since, ok
}

// Family is the tools of one host family as they were read.
type Family struct {
	ID, Name string
	Tools    []HostTool
}

// ReadFamilies asks every family for its tools.
func ReadFamilies(families []HostTools) []Family {
	out := make([]Family, 0, len(families))
	for _, family := range families {
		out = append(out, Family{ID: family.ID(), Name: family.Name(), Tools: family.Tools()})
	}
	return out
}

type limits struct {
	connections, perPlugin, total int
	// types is how many types of a connection have entries, and indexed those whose actions are read.
	types, indexed int
}

type subscriber struct {
	changed func(Snapshot)
	// after is the generation that was published when it subscribed: it is told of the later ones.
	after   uint64
	stopped atomic.Bool
}

// Builder keeps the index. Signals coalesce: one that arrives during a build causes exactly one more. It has no clock of its
// own.
//
// Its locks are taken in the order build, publish, mu. None of them is held while a family or a subscriber is called. The
// source is read while build is held, so a read of it changes no family's tools on its own goroutine.
type Builder struct {
	source   Source
	families []HostTools
	timeout  time.Duration
	limits   limits
	ctx      context.Context //nolint:containedctx // The base of the builder's own reads; Close ends it.
	cancel   context.CancelFunc
	// busy counts what may be inside a family, the source or a subscriber: the loop of Request, each [Builder.Build] and each
	// change of a family. Each is counted under mu, before its first call out, and only while the builder is open. idle is
	// told when the last of them ends.
	busy int
	idle sync.Cond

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
	hostApplied uint64   // the read of the families that host is made of
	hostRead    []Family // what that read answered
	reads       uint64
	inventory   Inventory
	actions     map[string][][]sdkaction.Descriptor
	fill        fillState       // what the fill has read under the hold (fill.go)
	selections  uint64          // counts the selections of a plugin's resource entries
	resources   map[string]part // the resource entries of each plugin, selected from it
	// confirmed are the connections that the last build read as connected: the fill reads no other, where the relay's
	// projection keeps the last readiness.
	confirmed map[string][]string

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

	// The fill (fill.go), guarded by mu too.
	holds     int
	holdEpoch uint64             // names the hold that runs: it moves when the first is taken
	fillCtx   context.Context    //nolint:containedctx // The reads of the hold; its release ends it.
	fillStop  context.CancelFunc // ends fillCtx
	marks     map[resourceRoute]uint64
	markSeq   uint64
	commits   uint64 // counts the builds that were published
	readAt    uint64 // the signals that the last published build had seen
	// filling says that the fill's goroutine runs, fillDirty that it is asked for a pass, and fillAll that the pass is over
	// every connected connection.
	filling, fillDirty, fillAll bool
	cursor                      resourceRoute // the connection whose read was taken last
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
		limits: limits{
			connections: maxEntryConnections, perPlugin: maxPluginEntries, total: maxEntries, types: maxTypes, indexed: maxIndexedTypes,
		},
	}
	b.ctx, b.cancel = context.WithCancel(base)
	b.idle.L = &b.mu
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
	b.busy++
	go b.loop()
}

// leave ends the count of one call that may call out.
func (b *Builder) leave() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.busy--; b.busy == 0 {
		b.idle.Broadcast()
	}
}

// Wait returns once no build is under way or asked for and no subscriber is being told. A subscriber must not call it.
func (b *Builder) Wait() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for b.busy > 0 {
		b.idle.Wait()
	}
}

// WaitContext is [Builder.Wait] that ends when ctx does.
func (b *Builder) WaitContext(ctx context.Context) {
	stop := context.AfterFunc(ctx, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.idle.Broadcast()
	})
	defer stop()
	b.mu.Lock()
	defer b.mu.Unlock()
	for b.busy > 0 && ctx.Err() == nil {
		b.idle.Wait()
	}
}

func (b *Builder) loop() {
	defer b.leave()
	for b.wanted() {
		hostRead, families := b.readHost()
		if !b.next(hostRead, families) {
			return
		}
		b.deliver()
	}
}

// wanted says whether signals ask for a build. The loop ends when it says false.
func (b *Builder) wanted() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.active = !b.closed && b.dirty && b.ctx.Err() == nil
	return b.active
}

// next makes the build that the signals asked for, and says false when there is none. It looks again once it is its turn to
// read: a build that was running then has taken the signals that came before it read.
func (b *Builder) next(hostRead uint64, families []Family) bool {
	b.build.Lock()
	defer b.build.Unlock()
	if !b.wanted() {
		return false
	}
	b.catchUp(b.ctx, hostRead, families)
	return true
}

// Build makes a synchronous build, reading as the principal of ctx, and publishes it: a pass that a newer signal overtook is
// dropped and read again. It publishes nothing when ctx ends or the builder closes. The subscribers have been told when it
// returns, unless a delivery was running already: then that one tells them next. On a closed builder it calls nothing and
// says false.
//
// A subscriber may call it. While subscribers are being told, it does not wait for a pass that is under way, which would
// hold back every later generation: it asks for a build as [Builder.Request] does, and says false.
func (b *Builder) Build(ctx context.Context) bool {
	if !b.enter() {
		return false
	}
	defer b.leave()
	built := b.buildNow(ctx)
	b.deliver()
	return built
}

// enter counts a call that may call out, unless the builder is closed.
func (b *Builder) enter() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false
	}
	b.busy++
	return true
}

func (b *Builder) buildNow(ctx context.Context) bool {
	if b.done(ctx) {
		return true
	}
	// The families are asked before the lock is taken: one may say that its tools changed while it answers.
	hostRead, families := b.readHost()
	if !b.build.TryLock() {
		if b.subscriberRunning() {
			b.Request()
			return false
		}
		b.build.Lock()
	}
	defer b.build.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(b.ctx, cancel)
	defer stop()
	b.catchUp(ctx, hostRead, families)
	return true
}

func (b *Builder) subscriberRunning() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.delivering
}

// catchUp passes over the source until a pass that no signal overtook is published. build is held.
func (b *Builder) catchUp(ctx context.Context, hostRead uint64, families []Family) {
	for !b.done(ctx) {
		if b.pass(ctx, hostRead, families) {
			return
		}
	}
}

// pass reads the source once and publishes what it read with the host's tools. It says false when a signal arrived since it
// began, and then it leaves everything as it was, the readiness that it may keep once too. build is held.
func (b *Builder) pass(ctx context.Context, hostRead uint64, families []Family) bool {
	b.mu.Lock()
	seen := b.signals
	b.mu.Unlock()
	read := b.read(ctx, seen)

	b.publish.Lock()
	defer b.publish.Unlock()
	for {
		// A mark or a hold that arrives while a generation is made has it made again, over the same read.
		if over, again := b.commit(ctx, seen, b.construct(read, hostRead, families)); !again {
			return over
		}
	}
}

// generation is one that is made and not yet published.
type generation struct {
	read        reading
	plugins     map[string]part
	resources   map[string]part
	selected    selectionStamp
	host        part
	hostApplied uint64
	families    []Family
	snapshot    Snapshot
}

// construct makes the next generation of what a pass read, and writes nothing. publish is held.
func (b *Builder) construct(read reading, hostRead uint64, families []Family) generation {
	number := b.snapshot.Generation + 1
	host, applied, hosted := b.hostAs(hostRead, families, number)
	plugins := make(map[string]part, len(read.actions))
	for id, actions := range read.actions {
		plugins[id] = pluginPart(id, actions, b.plugins[id].entries, b.limits.connections, number)
	}
	resources, selected := b.resourceParts(confirmedOnly(read.inventory, read.confirmed), read.names, plugins, number)
	snapshot := b.compose(number, read.names, host, plugins, resources)
	snapshot.Reads, snapshot.HostRead, snapshot.Inventory, snapshot.Actions, snapshot.Families = b.reads+1, applied, read.inventory, read.lists, hosted
	selected.proofInto(&snapshot)
	return generation{
		read: read, plugins: plugins, resources: resources, selected: selected, host: host, hostApplied: applied, families: hosted,
		snapshot: snapshot,
	}
}

// commit publishes next, and says that the pass is over. When a signal arrived since seen it publishes nothing and says
// false, and when the builder or ctx ended it publishes nothing. It also publishes nothing, and says to make next again (its
// second answer), when what next was selected under moved. The checks and the publication are one step: Request, Close and
// Invalidate take mu too. build and publish are held.
func (b *Builder) commit(ctx context.Context, seen uint64, next generation) (bool, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.ctx.Err() != nil || ctx.Err() != nil {
		return true, false
	}
	if b.signals != seen {
		return false, false
	}
	if !b.selectionCurrent(next.selected) {
		return false, true
	}
	b.dirty = false
	b.readiness, b.partial = next.read.connected, next.read.partial
	b.plugins, b.names = next.plugins, next.read.names
	b.host, b.hostApplied, b.hostRead = next.host, next.hostApplied, next.families
	b.reads, b.inventory, b.actions = next.snapshot.Reads, next.snapshot.Inventory, next.snapshot.Actions
	b.resources, b.confirmed = next.resources, next.read.confirmed
	b.prune(next.read.inventory, next.read.names)
	b.publishLocked(next.snapshot)
	b.commits, b.readAt = b.commits+1, seen
	b.wakeFillLocked(true)
	return true, false
}

// prune drops what the fill read of a plugin that stopped and of a profile that was removed, and notes the connections that
// were disconnected. A list that was not read removes nothing and says nothing of them. build, publish and mu are held.
func (b *Builder) prune(inventory Inventory, names map[string]string) {
	if names == nil || inventory.Unread {
		return
	}
	gone := func(route resourceRoute) bool {
		_, running := names[route.plugin]
		return !running || inventory.Complete && !slices.Contains(inventory.Configured[route.plugin], route.connection)
	}
	for route, state := range b.fill.routes {
		switch {
		case gone(route):
			delete(b.fill.routes, route)
			delete(b.fill.carried, route)
		case inventory.Complete && !slices.Contains(b.confirmed[route.plugin], route.connection):
			state.lost = true
			delete(b.fill.carried, route)
		}
	}
	// A connection whose first read failed has no state beside this.
	maps.DeleteFunc(b.fill.failed, func(route resourceRoute, _ bool) bool { return gone(route) })
}

// publishLocked makes snapshot the last one, for deliver to tell of. mu is held.
func (b *Builder) publishLocked(snapshot Snapshot) {
	b.snapshot = snapshot
	b.undelivered = append(b.undelivered, snapshot)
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
	confirmed map[string][]string // connected as the source read it
	partial   bool
	// inventory and lists are what the source answered, for the snapshot.
	inventory Inventory
	lists     map[string][][]sdkaction.Descriptor
}

func (b *Builder) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	if b.timeout <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, b.timeout)
}

// superseded says that a signal arrived since seen: the pass that started then will publish nothing.
func (b *Builder) superseded(seen uint64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.signals != seen
}

// read reads the source for a pass that started at the signal seen. A pass that a newer signal overtook stops before it
// sends a plugin a connection: it may be one that the plugin lost.
func (b *Builder) read(ctx context.Context, seen uint64) reading {
	inventoryCtx, cancel := b.bound(ctx)
	defer cancel()
	inventory := b.source.Inventory(inventoryCtx)
	connected, confirmed := inventory.Connected, inventory.Connected
	if !inventory.Complete && inventory.Transient && !b.partial {
		connected = retainedIDs(b.readiness, inventory.Configured)
	}
	inventory.Connected = connected
	out := reading{
		names: nil, actions: nil, connected: connected, confirmed: confirmed, partial: !inventory.Complete, inventory: inventory,
		lists: nil,
	}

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
	out.lists = make(map[string][][]sdkaction.Descriptor, len(plugins))
	// The plugins take the room of a generation in the order it lists them, so that nothing is built that it cannot hold.
	room := b.limits.total
	for _, id := range slices.Sorted(maps.Keys(plugins)) {
		out.names[id] = titleText(plugins[id])
		lists, current := b.actionLists(actionCtx, id, inventory, connected, seen)
		if !current {
			return out
		}
		selected := b.pluginActions(id, lists, inventory, connected, min(b.limits.perPlugin, room))
		room -= len(selected.actions)
		out.actions[id], out.lists[id] = selected, lists
	}
	return out
}

// actionLists reads the actions of one plugin: its plugin actions, and its connection actions on one route, which is
// chosen after the first read so that a loan that ended during it is not used. A read that fails leaves its actions out.
// It says false, and sends no connection, when the pass is superseded.
func (b *Builder) actionLists(ctx context.Context, plugin string, inventory Inventory, connected map[string][]string, seen uint64) ([][]sdkaction.Descriptor, bool) {
	const reads = 2 // of the plugin's own actions, and of one connection's
	lists := make([][]sdkaction.Descriptor, 0, reads)
	if list, err := b.source.Actions(ctx, plugin, ""); err == nil {
		lists = append(lists, list)
	}
	route, ok := b.listingConnection(plugin, inventory, connected)
	if b.superseded(seen) {
		return nil, false
	}
	if ok {
		if list, err := b.source.Actions(ctx, plugin, route); err == nil {
			lists = append(lists, list)
		}
	}
	return lists, true
}

// pluginActions keeps at most limit of the actions of one plugin, each with the connections it runs on.
func (b *Builder) pluginActions(plugin string, lists [][]sdkaction.Descriptor, inventory Inventory, connected map[string][]string, limit int) selection {
	runs := runsOn{plugin: plugin, connected: connected[plugin], configured: inventory.Configured[plugin], loans: inventory.Lent, limit: b.limits.connections, byOwner: map[string]cutIDs{}, left: nil, whole: false}
	return selectActions(lists, limit, &runs)
}

// selectActions is at most limit of the actions of lists that an agent is offered, each connection action with the
// connections it runs on. The connections are resolved for those that are kept only.
func selectActions(lists [][]sdkaction.Descriptor, limit int, runs *runsOn) selection {
	chosen := within(limit, func(yield func(declared)) {
		for _, list := range lists {
			for i := range list {
				if next, ok := offered(&list[i]); ok {
					yield(next)
				}
			}
		}
	}, runs.leave)
	for i := range chosen.actions {
		runs.place(&chosen.actions[i])
	}
	chosen.gaps = runs.gaps()
	return chosen
}

// runsOn is where the actions of one plugin run. The entries of one owner share their connections.
type runsOn struct {
	plugin    string
	connected []string
	// configured are the plugin's connections, connected or not.
	configured []string
	loans      []Loan
	limit      int
	byOwner    map[string]cutIDs // "" for the plugin's own
	// left are the owners of the connection actions that are left out, and whole says that another action is.
	left  map[string]bool
	whole bool
}

// leave takes note of a declaration that is left out. It resolves no connection: omittedOn does that once, for all.
func (r *runsOn) leave(out declared) {
	if out.lane != LaneConnectionAction {
		r.whole = true
		return
	}
	if r.left == nil {
		r.left = map[string]bool{}
	}
	r.left[out.descriptor.ConnectionOwner] = true
}

// gaps is what is missing of the plugin's actions: the connections that what is left out runs on, "" where it runs on none,
// and those that a kept action has no room for.
func (r *runsOn) gaps() gapSet {
	var out gapSet
	gap := Gap{Plugin: r.plugin, Owner: "", Connection: "", Type: ""}
	mark := func(owner, connection string, missing Missing) {
		gap.Owner, gap.Connection = owner, connection
		out.add(gap, missing)
	}
	found := map[string]bool{}
	r.each(func(owner, connection string) {
		if r.left[owner] {
			found[owner] = true
			mark(owner, connection, MissingEntries)
		}
		if runs := r.byOwner[owner]; runs.more > 0 {
			if _, listed := slices.BinarySearch(runs.ids, connection); !listed {
				mark(owner, connection, MissingConnections)
			}
		}
	})
	// The connections of the plugin that are not connected, which its actions are asked about too.
	if own := r.byOwner[""]; r.left[""] || own.offline != nil {
		for _, connection := range r.offline() {
			if r.left[""] {
				found[""] = true
				mark("", connection, MissingEntries)
			}
			if own.offline != nil {
				if _, listed := slices.BinarySearch(own.offline, connection); !listed {
					mark("", connection, MissingConnections)
				}
			}
		}
	}
	if r.whole || len(found) < len(r.left) {
		mark("", "", MissingEntries)
	}
	return out
}

// offline are the plugin's configured connections that are not connected.
func (r *runsOn) offline() []string {
	live := make(map[string]bool, len(r.connected))
	for _, id := range r.connected {
		live[id] = true
	}
	var out []string
	for _, id := range r.configured {
		if !live[id] {
			out = append(out, id)
		}
	}
	return out
}

// each visits the connections that the plugin's actions run on, with their owner.
func (r *runsOn) each(visit func(owner, connection string)) {
	for _, connection := range r.connected {
		visit("", connection)
	}
	for _, loan := range r.loans {
		if loan.Consumer == r.plugin {
			visit(loan.Owner, loan.Connection)
		}
	}
}

// cutIDs are the connections of an entry within its limit, and how many more there are.
type cutIDs struct {
	ids, offline []string
	more         int
}

// offered is an action with its lane, unless it is not one that an agent is offered.
func offered(d *sdkaction.Descriptor) (declared, bool) {
	next := declared{descriptor: d, lane: LanePluginAction, connections: nil, offline: nil, more: 0}
	if !Eligible(d) || !OptedIn(d) {
		return next, false
	}
	switch d.Scope {
	case sdkaction.ScopePlugin:
		return next, true
	case sdkaction.ScopeConnection:
		next.lane = LaneConnectionAction
		return next, true
	case sdkaction.ScopeInstance, sdkaction.ScopeType:
		return next, false
	default:
		return next, false
	}
}

// place gives a connection action its connections.
func (r *runsOn) place(next *declared) {
	if next.lane != LaneConnectionAction {
		return
	}
	owner := next.descriptor.ConnectionOwner
	runs, known := r.byOwner[owner]
	if !known {
		runs = r.connections(owner)
		r.byOwner[owner] = runs
	}
	next.connections, next.offline, next.more = runs.ids, runs.offline, runs.more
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
	var offline []string
	if owner == "" {
		gone := firstIDs{limit: r.limit, kept: nil}
		for _, id := range r.offline() {
			gone.add(id)
		}
		offline = gone.sorted()
	}
	return cutIDs{ids: first.sorted(), offline: offline, more: max(total-r.limit, 0)}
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
func (b *Builder) readHost() (uint64, []Family) {
	b.mu.Lock()
	b.hostReads++
	read := b.hostReads
	b.mu.Unlock()
	return read, ReadFamilies(b.families)
}

// hostAs is the host part as a read of the families makes it, that read and what it answered, unless a later read made the
// part already. publish is held.
func (b *Builder) hostAs(read uint64, families []Family, number uint64) (part, uint64, []Family) {
	if read < b.hostApplied {
		return b.host, b.hostApplied, b.hostRead
	}
	return hostPart(families, b.host, b.limits, number), read, families
}

// hostChanged publishes a generation with the families' tools as they are now before it returns, so that a removed tool is
// not left while a slow read runs, and asks for a whole build.
func (b *Builder) hostChanged() {
	if !b.enter() {
		return
	}
	defer b.leave()
	b.Request()
	b.publishHost()
	b.deliver()
}

func (b *Builder) publishHost() {
	if b.done(b.ctx) {
		return
	}
	read, families := b.readHost()
	b.publish.Lock()
	defer b.publish.Unlock()
	host, applied, hosted := b.hostAs(read, families, b.snapshot.Generation+1)
	b.publishOver(host, applied, hosted)
}

// publishResources publishes the resource entries as they are selected now over the last build, if they differ from those
// published. publish is held.
func (b *Builder) publishResources() {
	for {
		if b.tryPublishOver(b.host, b.hostApplied, b.hostRead, true) {
			return
		}
	}
}

// publishOver publishes a generation of the last build's read of the source, with the host part given and the resource
// entries as they are now. publish is held.
func (b *Builder) publishOver(host part, applied uint64, hosted []Family) {
	for {
		if b.tryPublishOver(host, applied, hosted, false) {
			return
		}
	}
}

// tryPublishOver publishes unless a mark or a hold arrived while the resource entries were selected, and says whether it is
// done. With onlyChanged it publishes nothing when the selection is what is published. publish is held.
func (b *Builder) tryPublishOver(host part, applied uint64, hosted []Family, onlyChanged bool) bool {
	number := b.snapshot.Generation + 1
	resources, selected := b.resourceParts(confirmedOnly(b.inventory, b.confirmed), b.names, b.plugins, number)
	snapshot := b.compose(number, b.names, host, b.plugins, resources)
	snapshot.Reads, snapshot.HostRead, snapshot.Inventory, snapshot.Actions, snapshot.Families = b.reads, applied, b.inventory, b.actions, hosted
	selected.proofInto(&snapshot)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.ctx.Err() != nil {
		// Nobody is told any more. What a release or the shutdown drops is dropped all the same.
		if resources == nil && (b.resources != nil || b.snapshot.ResourcesComplete || b.snapshot.ResourcesReading) {
			b.resources, b.snapshot = nil, snapshot
		}
		return true
	}
	if !b.selectionCurrent(selected) {
		return false
	}
	if onlyChanged && selected.proves(&b.snapshot) && sameResources(resources, b.resources) {
		return true
	}
	b.host, b.hostApplied, b.hostRead = host, applied, hosted
	b.resources = resources
	b.publishLocked(snapshot)
	return true
}

// deliver tells the subscribers of the generations they have not seen, one at a time and in order, with no lock held: a
// subscriber may request, build or change a family. When a delivery runs already, in this call's own stack or beside it, it
// is left to deliver what was published.
func (b *Builder) deliver() {
	b.mu.Lock()
	if b.delivering || b.closed || len(b.undelivered) == 0 {
		b.mu.Unlock()
		return
	}
	b.delivering = true
	for len(b.undelivered) > 0 && !b.closed {
		next := b.undelivered[0]
		b.undelivered = slices.Delete(b.undelivered, 0, 1)
		subscribers := slices.Clone(b.subscribers)
		b.mu.Unlock()
		for _, s := range subscribers {
			if !s.stopped.Load() && next.Generation > s.after {
				s.changed(next)
			}
		}
		b.mu.Lock()
	}
	b.delivering = false
	b.mu.Unlock()
}

// confirmedOnly is inventory with only the connections that were read as connected.
func confirmedOnly(inventory Inventory, confirmed map[string][]string) Inventory {
	inventory.Connected = confirmed
	return inventory
}

// compose makes the snapshot of the parts. publish is held.
func (b *Builder) compose(number uint64, names map[string]string, host part, plugins map[string]part, resources map[string]part) Snapshot {
	next := Snapshot{ //nolint:exhaustruct // The caller sets what was read.
		Generation: number, Plugins: names, offered: host.offered,
	}
	order := slices.AppendSeq(slices.Collect(maps.Keys(plugins)), maps.Keys(resources))
	slices.Sort(order)
	order = slices.Compact(order)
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
		missing := gapSet(next.Gaps)
		for gap, what := range p.gaps {
			missing.add(gap, what)
		}
		for _, entry := range p.entries[len(kept):] {
			missing.leftOut(entry)
		}
		next.Gaps = missing
		same = same && offset+len(kept) <= len(previous) && slices.Equal(previous[offset:offset+len(kept)], kept)
		offset += len(kept)
		return kept
	}
	parts := make([][]*Entry, 0, 2*len(order)+1)
	parts = append(parts, take(ident.HostPlugin, host))
	for _, plugin := range order {
		parts = append(parts, take(plugin, plugins[plugin]), take(plugin, resources[plugin]))
	}
	same = same && offset == len(previous)
	if same {
		next.Entries = previous
	} else {
		next.Entries = slices.Clip(slices.Concat(parts...))
	}
	next.Changed = !same || !maps.Equal(next.Omitted, b.snapshot.Omitted) || !maps.Equal(next.Plugins, b.snapshot.Plugins)
	return next
}

// Subscribe calls changed after every generation that is published: a build that no signal overtook, also one with nothing
// new, and a change of the host's tools. One generation at a time and in order, with no lock of the builder held. The
// function it returns ends the calls; one that runs goes on.
func (b *Builder) Subscribe(changed func(Snapshot)) func() {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := &subscriber{changed: changed, after: b.snapshot.Generation, stopped: atomic.Bool{}}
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

// Close ends the builder: no generation is published after it, no family, source or subscriber is called by what begins
// after it, and it returns once every call that was in one of them ended. It holds no lock while it waits. A subscriber or a
// family must not call it from inside a call of the builder's: it would wait for itself. No resource entry stays published,
// also when a hold was not released.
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
	b.Wait()
	b.publish.Lock()
	defer b.publish.Unlock()
	b.fill = fillState{hold: 0, routes: nil, failed: nil, carried: nil, failures: 0}
	b.publishResources()
}
