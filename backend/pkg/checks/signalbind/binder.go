package signalbind

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

// Hub is what the binder reads signals from: signals.Hub.
type Hub interface {
	Catalog(ctx context.Context, caller invocation.Principal, request hubsignals.CatalogRequest) (hubsignals.Catalog, error)
	Query(ctx context.Context, caller invocation.Principal, request hubsignals.QueryRequest) (hubsignals.Answer, error)
	Read(ctx context.Context, caller invocation.Principal, request hubsignals.ReadRequest) (hubsignals.ReadAnswer, error)
	Open(
		ctx context.Context, caller invocation.Principal, request hubsignals.LiveRequest, sink hubsignals.LiveSink,
	) (*hubsignals.Live, error)
}

// Route is the connection of the host behind a connection of the engine.
type Route struct {
	Connection checks.Connection
	// Key is the plugin and the connection that the hub reads.
	Key access.Key
}

// Host is what the binder asks the host about its connections. Each answers from memory.
type Host interface {
	// Route gives the route of a connection of the engine, and false for one that is not connected.
	Route(connection string) (Route, bool)
	// Connected says whether a plugin's connection is connected.
	Connected(key access.Key) bool
	// Serves says whether a plugin serves signals.
	Serves(pluginID string) bool
	// Population returns a function that fails once the objects of a type of a connection are no longer those it holds
	// now.
	Population(connection, typ string) func() error
}

// Saved are the sources that a person saved for connections: signals.Saved.
type Saved interface {
	Bindings(subject access.Key) []hubsignals.Binding
}

// Engine is what the binder asks of the engine that asks it: checks.Engine.
type Engine interface {
	Reads(connection string) []checks.Read
	Rejudge(connection string, checkIDs []string)
}

// Config are the ports of a binder. Saved may be nil.
type Config struct {
	Hub    Hub
	Inputs checks.Inputs
	Clock  checks.Clock
	Host   Host
	Saved  Saved
	// Worded is told that the reasons of the sources of a connection of the engine changed, with no lock held. It may be
	// nil, and does not block.
	Worded func(connection string)
}

// groupKey names what one read serves: the checks of a type that read one signal over one window share its values.
type groupKey struct {
	typ, signal string
	// window is zero for the current value.
	window time.Duration
}

func compareGroups(a, b groupKey) int {
	return cmp.Or(cmp.Compare(a.typ, b.typ), cmp.Compare(a.signal, b.signal), cmp.Compare(a.window, b.window))
}

// use is one binding of one check that reads a group.
type use struct{ check, binding string }

// tally is what keeps values from a group.
type tally struct {
	subjects int
	since    time.Time
}

// refused is what keeps a whole type from being read: it is held once, and not for each of its objects.
type refused struct {
	reason check.Reason
	source Reason
	at     time.Time
}

// group is what is held of one group. The binder's lock guards it.
type group struct {
	uses []use
	// values are the readings by subject key.
	values  map[string]reading
	reports map[Reason]tally
	refused refused
	// source is the connection that serves the signal, once a catalog has named it.
	source access.Key
	// subjects is how many objects the type had when it was last listed, and since when the group is held.
	subjects int
	since    time.Time
	// landed is when an answer of the group last came: until one has, the group waits.
	landed time.Time
}

// forget drops what was read of a group.
func (g *group) forget() {
	clear(g.values)
	g.refused = refused{reason: "", source: "", at: time.Time{}}
	g.landed = time.Time{}
}

// connection is what is held of one connection that a check reads a signal of. The binder's lock guards it.
type connection struct {
	route  Route
	groups map[groupKey]*group
	// events is nil when no check reads events of the connection.
	events *watch
	// ctx ends the calls made for the connection. generation moves when what was asked under it may not be kept.
	ctx        context.Context //nolint:containedctx // The life of the calls of a connection.
	cancel     context.CancelFunc
	generation uint64
	// unreached are the saved sources of the connection that are not connected, and since when.
	unreached map[access.Key]time.Time
	// slow says that a catalog of the connection was not answered in time, which puts it last in a round.
	slow bool
	// words are the reasons of the sources that the host was last told of.
	words string
}

// Binder is a checks.Bindings for metric and events bindings.
type Binder struct {
	config Config
	caller invocation.Principal
	ctx    context.Context //nolint:containedctx // The life of the binder.
	cancel context.CancelFunc
	// poke wakes the loop, and done brings it the calls that ended.
	poke chan struct{}
	done chan result
	work sync.WaitGroup

	mu          sync.Mutex
	engine      Engine
	connections map[string]*connection
	// changed are the connections of the engine whose reads are to be asked again.
	changed map[string]bool
	// stopped are the connections of the engine that were stopped since the loop last took them as changed.
	stopped map[string]bool
	// quiet says of each saved source whose catalog was seen whether it had no live events signal: one that had none
	// reports none while it is away, and one that was never seen may.
	quiet map[savedSource]bool
	// hurry brings the next round forward for readings that were let go of.
	hurry           bool
	running, closed bool
	// lastRound and lastRead are the loop's alone, and are kept from one goroutine of it to the next.
	lastRound, lastRead time.Time
}

var (
	_ checks.Bindings = (*Binder)(nil)
	_ checks.Rounds   = (*Binder)(nil)
)

// New returns a binder over the ports of config, which reads as the host until ctx ends or it is closed. It reads
// nothing before Start gives it the engine.
func New(ctx context.Context, config Config) *Binder {
	b := new(Binder)
	b.config = config
	b.ctx, b.cancel = context.WithCancel(invocation.HostContext(ctx))
	b.caller, _ = invocation.PrincipalOf(b.ctx)
	b.poke = make(chan struct{}, 1)
	b.done = make(chan result, maxInFlight)
	b.connections = make(map[string]*connection)
	b.changed = make(map[string]bool)
	b.stopped = make(map[string]bool)
	b.quiet = make(map[savedSource]bool)
	return b
}

// Start gives the binder the engine that was built with it.
func (b *Binder) Start(engine Engine) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.engine = engine
	if len(b.changed) > 0 {
		b.wakeLocked()
	}
}

// Kinds implements checks.Bindings.
func (*Binder) Kinds() []check.Kind { return []check.Kind{check.KindMetric, check.KindEvents} }

// Changed implements checks.Bindings.
func (b *Binder) Changed(connection string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.changed[connection] = true
	b.wakeLocked()
}

// wakeLocked starts the loop, or tells the one that runs. b.mu is held.
func (b *Binder) wakeLocked() {
	if b.engine == nil || b.closed {
		return
	}
	if !b.running {
		b.running = true
		b.work.Go(b.run)
		return
	}
	b.pokeLocked()
}

// pokeLocked wakes a loop that waits.
func (b *Binder) pokeLocked() {
	select {
	case b.poke <- struct{}{}:
	default:
	}
}

// Binding implements checks.Bindings, from memory.
func (b *Binder) Binding(_ context.Context, subject *checks.Subject, request eval.BindingRequest) (eval.BindingValue, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var unread eval.BindingValue
	unread.Reason = check.ReasonUnavailable
	c := b.connections[subject.Connection]
	if c == nil {
		return unread, nil
	}
	if declared := request.Binding.Events; declared != nil {
		if c.events == nil {
			return unread, nil
		}
		return c.events.answer(subject, declared, request.Window, request.Now), nil
	}
	metric := request.Binding.Metric
	g := c.groups[groupKey{typ: subject.Type, signal: metric.Signal, window: request.Window}]
	if g == nil {
		return unread, nil
	}
	held, ok := g.values[subject.Key]
	if !ok {
		if g.refused.reason != "" && request.Now.Round(0).Sub(g.refused.at) <= staleAfter*minCadence {
			unread.Reason = g.refused.reason
		}
		return unread, nil
	}
	if !sameIncarnation(held.incarnation, subject.Reference.Incarnation) {
		return unread, nil
	}
	return held.answer(metric.Aggregate, request.Now), nil
}

// Retired drops what was read from a connection, or from a source that it served, and has the checks judge without it
// until it is read again. It takes the words of the hub: no connection is every one of the plugin, and no plugin is every
// plugin.
func (b *Binder) Retired(pluginID, connection string) {
	engine, judge := b.retire(func(key access.Key) bool {
		return (pluginID == "" || key.Plugin == pluginID) && (connection == "" || key.Connection == connection)
	})
	for id, checkIDs := range judge {
		engine.Rejudge(id, checkIDs)
	}
}

func (b *Binder) retire(retired func(access.Key) bool) (Engine, map[string][]string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	judge := make(map[string][]string)
	for id, c := range b.connections {
		// A source that was away and is named may be back: what it holds is read without waiting for the next round.
		for source := range c.unreached {
			b.hurry = b.hurry || retired(source)
		}
		own := retired(c.route.Key)
		var checkIDs []string
		for _, g := range c.groups {
			if !own && !retired(g.source) {
				continue
			}
			g.forget()
			checkIDs = appendChecks(checkIDs, g.uses)
		}
		if w := c.events; w != nil && w.retire(own, retired) {
			checkIDs = appendChecks(checkIDs, w.uses)
		}
		if len(checkIDs) == 0 {
			continue
		}
		c.cancel()
		c.ctx, c.cancel = context.WithCancel(b.ctx)
		c.generation++
		judge[id] = checkIDs
		b.changed[id] = true
	}
	b.hurry = b.hurry || len(judge) > 0
	if b.hurry {
		b.wakeLocked()
	}
	return b.engine, judge
}

// retire ends the sessions that a retirement names, all of them where it names the connection itself, and reports
// whether there is one. Each is held as an ended one, so that the list is not whole until it is open again. The binder's
// lock is held.
func (w *watch) retire(own bool, retired func(access.Key) bool) bool {
	ended := false
	for _, s := range w.sessions {
		if own || retired(s.source) {
			s.endLocked("")
			ended = true
		}
	}
	return ended
}

func appendChecks(ids []string, uses []use) []string {
	for _, u := range uses {
		if !slices.Contains(ids, u.check) {
			ids = append(ids, u.check)
		}
	}
	return ids
}

// Sources says what keeps the checks of a connection of the engine from their sources, ordered by check, binding and
// reason. The sources that are not connected come first.
func (b *Binder) Sources(connection string) []Source {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.connections[connection]
	if c == nil {
		return nil
	}
	return b.sourcesLocked(c)
}

func (b *Binder) sourcesLocked(c *connection) []Source {
	var out []Source
	// A saved source says nothing of the signals that it serves: it is of the kind that the connection's checks read.
	kind := check.KindMetric
	if len(c.groups) == 0 {
		kind = check.KindEvents
	}
	for key, since := range c.unreached {
		out = append(out, Source{Check: "", Binding: "", Kind: kind, Reason: ReasonNotConnected, Subjects: 0, Since: since, Source: key})
	}
	if w := c.events; w != nil {
		out = w.sources(out, b.config.Clock.Now())
	}
	for _, key := range slices.SortedFunc(maps.Keys(c.groups), compareGroups) {
		g := c.groups[key]
		reports := g.reports
		if len(reports) == 0 && g.landed.IsZero() {
			reports = make(map[Reason]tally, 1)
			reports[ReasonWaiting] = tally{subjects: g.subjects, since: g.since}
		}
		for reason, t := range reports {
			for _, u := range g.uses {
				out = append(out, Source{
					Check: u.check, Binding: u.binding, Kind: check.KindMetric, Reason: reason, Subjects: t.subjects, Since: t.since,
					Source: access.Key{Plugin: "", Connection: ""},
				})
			}
		}
	}
	slices.SortStableFunc(out, compareSources)
	return out
}

func compareSources(a, b Source) int {
	return cmp.Or(
		cmp.Compare(a.Check, b.Check), cmp.Compare(a.Binding, b.Binding), cmp.Compare(a.Reason, b.Reason),
		cmp.Compare(a.Source.Plugin, b.Source.Plugin), cmp.Compare(a.Source.Connection, b.Source.Connection),
	)
}

// reword tells the host of each connection whose reasons of the sources are not the ones it was told of.
func (b *Binder) reword() {
	if b.config.Worded == nil {
		return
	}
	for _, id := range b.reworded() {
		b.config.Worded(id)
	}
}

// reworded are the connections whose reasons changed since it last answered.
func (b *Binder) reworded() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var changed []string
	for id, c := range b.connections {
		var words strings.Builder
		for _, s := range b.sourcesLocked(c) {
			// A count that moves is no other reason.
			for _, word := range [...]string{s.Check, s.Binding, string(s.Reason), s.Source.Plugin, s.Source.Connection} {
				words.WriteString(word)
				words.WriteByte(0)
			}
		}
		if said := words.String(); said != c.words {
			c.words, changed = said, append(changed, id)
		}
	}
	return changed
}

// Stopped drops what is held of a connection of the engine, and ends the calls made for it, before it returns: nothing
// read from it answers for a connection that takes its place. It is for a host that is about to let go of one.
func (b *Binder) Stopped(connection string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stopped[connection] = true
	if c := b.connections[connection]; c != nil {
		if c.events != nil {
			c.events.forget()
		}
		c.cancel()
		delete(b.connections, connection)
		b.pokeLocked()
	}
}

// earliest is the sooner of two times, of which a zero one is none.
func earliest(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}

// reads says that a check is among those of the uses.
func reads(uses []use, checkID string) bool {
	return slices.ContainsFunc(uses, func(u use) bool { return u.check == checkID })
}

// LastRound is the time that the oldest data held for a check of a connection of the engine goes to, so that what is
// read of the check is of that time or later: the end of the grid of a window, and the start of the read of a current
// value. It is zero while a group of the check has had nothing read.
func (b *Binder) LastRound(connection, checkID string) time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	var oldest time.Time
	c := b.connections[connection]
	if c == nil {
		return oldest
	}
	for _, g := range c.groups {
		if !reads(g.uses, checkID) {
			continue
		}
		var read time.Time
		for _, held := range g.values {
			read = earliest(read, held.read.reaches())
		}
		// A type with no objects has nothing that is still to be read.
		if g.subjects == 0 {
			read = g.landed
		}
		if read.IsZero() {
			return read
		}
		oldest = earliest(oldest, read)
	}
	if w := c.events; w != nil && reads(w.uses, checkID) {
		// The events count from the start of the last round that found them whole, and as long as they are.
		confirmed := w.confirmed[checkID]
		if confirmed.IsZero() || !w.whole(b.config.Clock.Now().Add(-w.windows[checkID]).UnixMicro()) {
			return time.Time{}
		}
		oldest = earliest(oldest, confirmed)
	}
	return oldest
}

// Close ends the calls of the binder, drops what it holds, and returns when its goroutines have ended.
func (b *Binder) Close() {
	b.shut()
	b.work.Wait()
}

func (b *Binder) shut() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.cancel()
	for _, c := range b.connections {
		if c.events != nil {
			c.events.forget()
		}
	}
	clear(b.connections)
	clear(b.changed)
	b.pokeLocked()
}
