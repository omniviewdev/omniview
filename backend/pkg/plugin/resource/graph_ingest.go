package resource

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ingestClock is the time the ingest reads and waits on, so that a test can step it.
type ingestClock interface {
	Now() time.Time
	After(delay time.Duration) <-chan time.Time
}

type ingestSystemClock struct{}

func (ingestSystemClock) Now() time.Time                             { return time.Now() }
func (ingestSystemClock) After(delay time.Duration) <-chan time.Time { return time.After(delay) }

// graphIngestSink is what the ingest asks of the history: the sink it records into, and the cap on how much the history may hold of each environment it
// names to the sink. The cap is the person's size limit, which the history keeps for every environment by itself (see [graphhistory.Maintenance.SetCap]).
type graphIngestSink interface {
	graphhistory.Sink
	Info(ctx context.Context) (graphhistory.Info, error)
	SetCap(ctx context.Context, request graphhistory.CapRequest) error
	// Find is the history's own read, which the host environment reads back through what an earlier run left in it (see [GraphIngest.liveScopes]).
	Find(ctx context.Context, query graphhistory.FindQuery) (graphhistory.FindResult, error)
}

type ingestConnectionKey struct {
	pluginID   string
	connection string
}

// GraphIngest records what the host observes of the connections whose history a person turned on: it holds a standing
// interest in the types of such a connection that take part in a recorded relationship, follows each through the source
// sessions the host already keeps, and hands what it sees to the history's sink. It is the only caller of the sink's
// frames, and each connection writes a unit of the history, a type of an environment in a scope, with one source: the one that
// follows it. Two connections to one cluster or account write the same units (see [GraphIngest.leaveCoverage] and [GraphIngest.takeListingTurn]). What the
// host knows of itself is recorded in an environment of its own by writers of their own (graph_host_writers.go), under the same
// switches, and a unit of that environment has one writer.
//
// It owns its interests. They are not the connection interests of the source coordinator, which belong to a plugin's
// own policy, and they end when the connection stops, recording is turned off for it, the host can no longer read the
// type, or the host shuts down.
//
// A GraphIngest is not a Wails service: nothing a window can call is on it.
type GraphIngest struct {
	ctrl     *controller
	sink     graphIngestSink
	settings GraphHistorySettings
	log      logging.Logger
	clock    ingestClock
	ctx      context.Context
	cancel   context.CancelFunc
	work     sync.WaitGroup
	actions  graphActionRecorder
	// details is the host's record of how the details of each type were recorded, and of what the person decided about older
	// ones. It is nil for an ingest that keeps none.
	details *GraphHistoryDetailsRecord
	// noRoom is set while the history is stopped for want of disk: the service lets it record again once it has freed some.
	noRoom atomic.Bool
	// watches joins the ingest to the hub's registry of watches (graph_watch_feed.go): nil until the hub is built over the ingest.
	watches atomic.Pointer[graphWatchFeed]
	// views hears of a committed connection removal, not the temporary end of its sources.
	views atomic.Pointer[GraphViewArm]
	// promptness is the level the history was last given, so that a level that the person did not change is not told as a change.
	promptness atomic.Pointer[graphhistory.Promptness]
	// capMu orders the caps that the ingest gives the history: the size limit is read and given under it, so that the cap an environment ends with is the limit of the
	// latest call, whichever call the limit changed between. It guards no other field and is held across the call into the sink, which covering is too and no other lock of the
	// ingest is.
	capMu sync.Mutex
	// observers are the sources that observe each population that is recorded, which keep its coverage open (see leaveCoverage), and listingTurns the listings that are being
	// written (see takeListingTurn). covering guards both and nothing else, and is held across the reset that the last observer leaves behind.
	covering     sync.Mutex
	observers    map[graphhistory.Population]map[*ingestSource]bool
	listingTurns map[ingestListingKey]*ingestListingTurn
	// awaiting holds, for each source that has a list to write, what the other sources of its type told the history since it began to list (see awaitListing). covering guards it.
	awaiting map[ingestListingKey]map[*ingestSource]map[ingestResource]ingestTold
	// writing orders what the sources write of what is there, a part of a list or the changes of a pass (see writePart). It is held across those calls into the sink, which
	// return at once, and before covering.
	writing sync.Mutex
	// settingsChanged is called when the person's settings change, once the connections have decided again. The admin service sets it to wake the loop
	// that maintains the history: a history that was off is looked at when it is turned on, and not when the pause of the loop ends.
	settingsChanged atomic.Pointer[func()]
	// host writes the populations of the host environment. It is nil for an ingest that has none, and is set once, before the ingest is used.
	host atomic.Pointer[hostgraph.Host]
	// connectionListsMu guards connectionLists, the plugins whose connections the host knows (see connectionsListed). It is a leaf lock.
	connectionListsMu sync.Mutex
	connectionLists   map[string]struct{}
	// removedPlugins holds the plugins that are gone for good, whose connections the host environment closes (see connectionsRemoved), and installed the plugins that are
	// installed, once the plugin system has said which (see PluginsInstalled): it is nil until then.
	removedPlugins map[string]struct{}
	installed      map[string]struct{}
	// hostCredentials is what the writers of credentials and issuers read (see graph_host_credentials.go).
	hostCredentials hostCredentials
	// keys is what the ingest holds to send the keys of what it follows: what hashes the values of sensitive kinds and the feed of keys of the live index (see graph_ingest_keys.go).
	keys ingestKeyState
	// linkIndex is the host's live key index and what bounds how often a list is asked for to keep it current (see graph_ingest_linkindex.go).
	linkIndex ingestLinks
	// linked tells the windows which connections' linked reads rest on something that changed (see graph_ingest_linked.go).
	linked linkedNotices
	// ruleSet is the key catalog the host admitted: what the catalogs of the connections it follows declare of keys, what the connections it records hold of keys from their plugins' own configuration,
	// and the rules that join them that the history holds (see graph_key_rules.go).
	ruleSet *graphKeyCatalog

	// mu guards the fields below and nothing else: it is a leaf lock, never held across a call into the controller, the
	// sink or a source.
	mu          sync.Mutex
	stopped     bool
	connections map[ingestConnectionKey]*ingestConnection
	// ending holds the connections that were stopped and whose work has not ended: their sources may still be writing, or resetting what they wrote.
	// They are not in connections, so that a connection that comes back has a place of its own, and the clearing of a history waits for them too.
	ending map[*ingestConnection]struct{}
}

// NewGraphIngest returns the ingest of the controller's connections, recording into sink what settings turns on, and
// noting in details, which may be nil, how it records the details of each type. The controller must be the host's own; it
// is told of the ingest so that the lifecycle of a connection reaches it.
func NewGraphIngest(ctrl Controller, sink graphIngestSink, settings GraphHistorySettings, log logging.Logger, details *GraphHistoryDetailsRecord) *GraphIngest {
	implementation, _ := ctrl.(*controller)
	ingest := newGraphIngest(implementation, sink, settings, log, ingestSystemClock{})
	ingest.details = details
	if details != nil {
		details.notify = ingest.stateChanged
	}
	// A set of writers that cannot be written together is a mistake of the host's own, which a test of the ingest holds out: the history goes on without them.
	if err := ingest.attachHost(); err != nil {
		log.Errorw(context.Background(), "graph history could not start the writers of the host environment", "errorClass", telemetryutil.ErrorClass(err))
	}
	if implementation != nil {
		implementation.graphIngest.Store(ingest)
	}
	return ingest
}

func newGraphIngest(ctrl *controller, sink graphIngestSink, settings GraphHistorySettings, log logging.Logger, clock ingestClock) *GraphIngest {
	ingest := new(GraphIngest)
	ingest.ctrl, ingest.sink, ingest.settings = ctrl, sink, settings
	ingest.log, ingest.clock = log, clock
	ingest.ctx, ingest.cancel = context.WithCancel(context.Background())
	ingest.connections = make(map[ingestConnectionKey]*ingestConnection)
	ingest.ending = make(map[*ingestConnection]struct{})
	ingest.connectionLists = make(map[string]struct{})
	ingest.removedPlugins = make(map[string]struct{})
	ingest.ruleSet = newGraphKeyCatalog(sink, log)
	ingest.linkIndex = newIngestLinks()
	sink.SetEventHandler(ingest.onSinkEvent)
	ingest.applyPromptness()
	return ingest
}

// applyPromptness gives the history the level the person chose. A history that is not there has no level to give it, and a level it already
// has is not told as a change: what Info says of every connection changes when the level does.
func (g *GraphIngest) applyPromptness() {
	level := g.settings.Promptness()
	err := g.sink.SetPromptness(level)
	switch {
	case err == nil:
		if previous := g.promptness.Swap(&level); previous == nil || *previous != level {
			g.infoChanged()
		}
	case errors.Is(err, graphhistory.ErrUnavailable), errors.Is(err, graphhistory.ErrClosed):
	default:
		g.log.Warnw(context.Background(), "graph history could not take its promptness", "errorClass", telemetryutil.ErrorClass(err))
	}
}

// capEnvironment gives the history the size the person allows the environment: the cap it keeps for it. The history expires the oldest history of an
// environment that holds more, by itself and in bounded steps, never refuses a write for it and touches no other environment, so that the host
// measures nothing and expires nothing for the size of the history. The limit is read inside the call, so that the cap given is the limit now.
func (g *GraphIngest) capEnvironment(ctx context.Context, environment graphhistory.Environment) error {
	g.capMu.Lock()
	defer g.capMu.Unlock()
	return g.sink.SetCap(ctx, graphhistory.CapRequest{Environment: environment, Bytes: g.settings.MaxSizeBytes()})
}

// applyCaps gives every environment that a connection has named, and the host environment, the size the person now allows it, once each: the cap of an environment that
// is new to the ingest is given when a connection names it ([ingestConnection.ensureEnvironments]) or the host does (hostgraph), before anything is written into it. A
// history that is not there has no environment to cap, and an environment that the history does not hold, because it is being cleared, is capped when it is named again.
func (g *GraphIngest) applyCaps() {
	given := make(map[graphhistory.Environment]struct{})
	for _, environment := range g.capped() {
		if _, done := given[environment]; done {
			continue
		}
		given[environment] = struct{}{}
		err := g.capEnvironment(g.ctx, environment)
		switch {
		case err == nil || errors.Is(err, graphhistory.ErrNotFound) || g.ctx.Err() != nil:
		case errors.Is(err, graphhistory.ErrUnavailable), errors.Is(err, graphhistory.ErrClosed):
			return
		default:
			g.log.Warnw(g.ctx, "graph history could not take the size cap of an environment", "errorClass", telemetryutil.ErrorClass(err))
		}
	}
}

// capped lists the environments the ingest has named to the history, and so has given a cap: the ones its connections named, and the host environment when the host named
// it. An environment may be listed more than once.
func (g *GraphIngest) capped() []graphhistory.Environment {
	var environments []graphhistory.Environment
	if host := g.host.Load(); host != nil {
		if environment := host.Environment(); environment != "" {
			environments = append(environments, environment)
		}
	}
	for _, held := range g.held() {
		environments = append(environments, held.environmentHandles()...)
	}
	return environments
}

// askRefused has the recording of a connection ask again for the types it was refused, and says whether there is any.
func (g *GraphIngest) askRefused(pluginID, connection string) bool {
	if g == nil || g.ctrl == nil {
		return false
	}
	g.mu.Lock()
	held := g.connections[ingestConnectionKey{pluginID: pluginID, connection: connection}]
	g.mu.Unlock()
	if held == nil || !held.askRefused() {
		return false
	}
	held.wake()
	return true
}

// connectionReady says that a connection is connected: what is recorded of it is decided from now on.
func (g *GraphIngest) connectionReady(pluginID, connection string) {
	if g == nil || g.ctrl == nil {
		return
	}
	key := ingestConnectionKey{pluginID: pluginID, connection: connection}
	g.mu.Lock()
	if g.stopped {
		g.mu.Unlock()
		return
	}
	held := g.connections[key]
	known := held != nil
	if !known {
		held = g.newConnection(key)
		g.connections[key] = held
		g.work.Add(1)
		go held.run()
	}
	g.mu.Unlock()
	// A new client is asked for everything, also for what the one before it refused. A connection that is new to the ingest has refused nothing, and its sources
	// are asking already.
	if known {
		held.askRefused()
	}
	held.wake()
	g.stateChangedOf(key)
}

// connectionStopped says that a connection is no longer connected: what the ingest holds of it ends, and the units it
// wrote are reset as stopped, before the sources of the connection are closed. It returns the connection it ended, which a caller that must know that
// no decision of it writes to the record needs (see ingestConnection.noting), and nil when the ingest held none.
func (g *GraphIngest) connectionStopped(pluginID, connection string) *ingestConnection {
	if g == nil {
		return nil
	}
	key := ingestConnectionKey{pluginID: pluginID, connection: connection}
	g.mu.Lock()
	held := g.connections[key]
	delete(g.connections, key)
	g.retireLocked(held)
	g.mu.Unlock()
	if held != nil {
		held.cancel()
	}
	g.stateChangedOf(key)
	// What the connection's plugin declared of what it reaches goes with the connection.
	g.hostChangedFor(pluginID)
	return held
}

// pluginStopped says that a plugin is gone, and with it every connection it had.
func (g *GraphIngest) pluginStopped(pluginID string) {
	if g == nil {
		return
	}
	var gone []*ingestConnection
	g.mu.Lock()
	for key, held := range g.connections {
		if key.pluginID == pluginID {
			gone = append(gone, held)
			delete(g.connections, key)
			g.retireLocked(held)
		}
	}
	g.mu.Unlock()
	for _, held := range gone {
		held.cancel()
	}
	g.stateChanged()
	g.connectionsForgotten(pluginID)
}

// catalogObserved says that a source session read the catalog of a connection. A revision other than the one the
// ingest planned from makes it plan again.
func (g *GraphIngest) catalogObserved(pluginID string, route resourcev2.AccessRoute, revision string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	held := g.connections[ingestConnectionKey{pluginID: pluginID, connection: route.Connection}]
	g.mu.Unlock()
	if held != nil && held.revisionChanged(revision) {
		held.wake()
	}
}

// catalogKept says that the host kept a catalog of another revision of a connection, from a read that no plan was being
// made from. The connection decides again what it follows: until it has, [graphLinkSource.Bearing] says that there is no plan.
func (g *GraphIngest) catalogKept(pluginID, connection string) {
	if g == nil {
		return
	}
	g.mu.Lock()
	held := g.connections[ingestConnectionKey{pluginID: pluginID, connection: connection}]
	g.mu.Unlock()
	if held != nil {
		held.wake()
	}
}

// FindingsChanged tells the windows that follow a connection's graph that its findings changed.
func (g *GraphIngest) FindingsChanged(pluginID, connection string) {
	if feed := g.watchFeed(); feed != nil {
		feed.upkeep.FindingsChanged(pluginID, connection)
	}
}

// SettingsChanged says that the person's settings changed: the sources of a connection that is not recorded any more are ended, the history is given
// the promptness the person chose and the size it may hold of each environment, and every connection decides again what it records.
func (g *GraphIngest) SettingsChanged() {
	if g == nil {
		return
	}
	// First, before anything that can wait: what the person turned off is not recorded from here on.
	g.endUnrecorded()
	if g.keyFeed() != nil {
		g.applyLinkSwitch()
	}
	g.invalidateActionRuns(func(key ingestConnectionKey, _ graphhistory.Environment) bool { return !g.actionRecordingEnabled(key) })
	g.applyPromptness()
	g.applyCaps()
	g.decideAgain()
	g.stateChanged()
	if wake := g.settingsChanged.Load(); wake != nil {
		(*wake)()
	}
}

// endUnrecorded tells every source that records a connection whose recording is off to end, and does not wait for it: a decision of the connection
// may be waiting for its plugin, for as long as the plugin takes, and the sources must not write all that time. The next decision waits for them.
func (g *GraphIngest) endUnrecorded() {
	recording := g.settings.Recording()
	for _, held := range g.held() {
		if recording(held.key.pluginID, held.key.connection) {
			continue
		}
		for _, source := range held.running() {
			if source.typ.recorded() {
				source.end(graphhistory.ResetStopped)
			}
		}
	}
}

// decideAgain makes every connection decide again what it records.
func (g *GraphIngest) decideAgain() {
	if g == nil {
		return
	}
	g.invalidateActionRuns(func(_ ingestConnectionKey, environment graphhistory.Environment) bool { return g.clearing(environment) })
	// What the connections that the person records hold from their plugins' own configuration adds to the rules is made again from the switches before any connection decides: a connection that
	// decides sends every contribution there is, and the writers list nothing while the history is off or being cleared, so what they last listed may be what the switches no longer ask for.
	g.refreshConfiguredKeys()
	for _, held := range g.held() {
		held.wake()
	}
	// The writers of the host environment follow the same switches, and the same clearings.
	g.hostChanged()
}

// clearing reports whether the history is being cleared: a person chose to clear it and the host has not finished. A connection reads
// nothing from such a history, and no source writes into it, until the host has. The record is the one place that says so, so that a
// clearing that a restart cut holds the sources of the history off from the first decision of the connections that record it.
func (g *GraphIngest) clearing(environment graphhistory.Environment) bool {
	return g != nil && g.details.clearingIn(environment)
}

// clearingAny reports whether the history of one of the environments a connection decided on is being cleared: what Info says, so that a window does not
// say a history is starting that is being cleared.
func (g *GraphIngest) clearingAny(handles map[string]graphhistory.Environment) bool {
	for _, environment := range handles {
		if g.clearing(environment) {
			return true
		}
	}
	return false
}

// stopRecordingIn ends every source of every connection that records into the history, and returns when each has reset what it wrote.
// A connection that decides again meanwhile starts none while the history is being cleared.
func (g *GraphIngest) stopRecordingIn(environment graphhistory.Environment) {
	if g == nil {
		return
	}
	// A write already admitted to the sink must end before Clear takes its cutoff.
	writing := g.invalidateActionRuns(func(_ ingestConnectionKey, candidate graphhistory.Environment) bool { return candidate == environment })
	g.mu.Lock()
	all := make([]*ingestConnection, 0, len(g.connections)+len(g.ending))
	for _, held := range g.connections {
		all = append(all, held)
	}
	// A connection that is stopping is waited for too: it resets what its sources wrote as the clearing begins, and that must not come after.
	for held := range g.ending {
		all = append(all, held)
	}
	g.mu.Unlock()
	for _, held := range all {
		held.stopRecordingIn(environment)
	}
	if host := g.host.Load(); host != nil {
		host.Stop(g.ctx, environment)
	}
	if writing != nil {
		<-writing
	}
}

// retireLocked moves a connection that was stopped from the connections to the ones that are ending. The caller holds mu.
func (g *GraphIngest) retireLocked(held *ingestConnection) {
	if held != nil {
		g.ending[held] = struct{}{}
		g.linkIndex.refreshes.Forget(held.key.pluginID, held.key.connection)
	}
}

// ended says that the work of a connection that was stopped has ended: its sources have reset what they wrote.
func (g *GraphIngest) ended(held *ingestConnection) {
	g.mu.Lock()
	delete(g.ending, held)
	g.mu.Unlock()
}

// held returns the connections the ingest tracks.
func (g *GraphIngest) held() []*ingestConnection {
	g.mu.Lock()
	defer g.mu.Unlock()
	all := make([]*ingestConnection, 0, len(g.connections))
	for _, held := range g.connections {
		all = append(all, held)
	}
	return all
}

// listing says that the ingest is about to list the type of a connection, or is listing it for the first time: a session of it is there soon, and nobody else needs to ask the plugin
// what it holds. A source that was refused, or that lost its place, is not waited for, and neither is a type that is listed only now and then.
func (g *GraphIngest) listing(pluginID, connection, typ string) bool {
	if g == nil || !g.settings.Enabled(pluginID, connection) {
		return false
	}
	g.mu.Lock()
	held := g.connections[ingestConnectionKey{pluginID: pluginID, connection: connection}]
	g.mu.Unlock()
	if held == nil {
		return false
	}
	if !held.planned.Load() {
		return true
	}
	held.mu.Lock()
	source := held.sources[typ]
	held.mu.Unlock()
	return source != nil && !source.typ.polled && source.status() == GraphHistoryTypeStarting
}

// Shutdown ends every interest, resets every unit and drains action history, then returns when the work of the
// ingest has ended or ctx is done. The sink is not closed: it belongs to whoever opened it.
func (g *GraphIngest) Shutdown(ctx context.Context) error {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	g.stopped = true
	g.mu.Unlock()
	cancelWrites := g.stopActionRecording()
	g.cancel()
	g.closeWatches()
	g.linked.close()
	done := make(chan struct{})
	go func() {
		g.work.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		if cancelWrites != nil {
			cancelWrites()
		}
		return ctx.Err()
	}
}

// fail ends the ingest for good: the history can no longer be used.
func (g *GraphIngest) fail(err error) {
	g.mu.Lock()
	already := g.stopped
	g.stopped = true
	g.mu.Unlock()
	if !already {
		if reason, _ := graphhistory.ReasonOf(err); reason == graphhistory.ReasonNotInBuild {
			g.log.Infow(context.Background(), "graph history not in this build; current relationships use live reads")
		} else {
			g.log.Errorw(context.Background(), "graph history stopped recording", "errorClass", telemetryutil.ErrorClass(err))
		}
	}
	// What Info says of every connection changes: the history is not available. The windows are told before the work of the ingest ends.
	g.infoChanged()
	g.cancel()
}

// onSinkEvent hears of what the sink acts on, from the sink's own goroutines. It starts nothing and waits for nothing.
func (g *GraphIngest) onSinkEvent(event graphhistory.Event) {
	switch event.Kind {
	case graphhistory.EventRelist:
		if event.Relist == graphhistory.RelistUnknownEnvironment {
			for _, held := range g.held() {
				held.forgetEnvironments()
			}
			if host := g.host.Load(); host != nil {
				host.Forget()
			}
		}
		g.each(func(source *ingestSource) {
			if source.covers(event.Population) {
				source.relistSoon()
			}
		})
		if host := g.host.Load(); host != nil {
			host.Relist(event.Population)
		}
	case graphhistory.EventResumed:
		g.noRoom.Store(false)
		g.each((*ingestSource).relistSoon)
		g.hostRelisted()
		g.stateChanged()
	case graphhistory.EventFailed:
		g.fail(event.Err)
	case graphhistory.EventStopped:
		g.noRoom.Store(true)
		g.log.Warnw(context.Background(), "graph history is stopped for want of disk space", "errorClass", telemetryutil.ErrorClass(event.Err))
		g.stateChanged()
	case graphhistory.EventCommitted:
		if host := g.host.Load(); host != nil {
			host.Committed(event)
		}
		g.watchCommitted(event)
	}
}

// ingestListingKey names the listings that are written one at a time: those of a type of an environment, whichever scopes they are of, for a population of every scope and one
// of a scope hold the same resources.
type ingestListingKey struct {
	environment graphhistory.Environment
	typ         string
}

// ingestListingTurn is a listing of a type that is being written.
type ingestListingTurn struct {
	// ended is closed when the turn is given up.
	ended chan struct{}
	// owed are the resets of the populations that lost their last observer while the listing was written. A reset ends the run of the listing in the history, which would refuse
	// its end: they are sent when the turn is given up, to the populations that nobody observes then.
	owed map[graphhistory.Population]graphhistory.ResetReason
}

// takeListingTurn gives a source the turn to write a listing of the type, which done gives up, or else no done and what is closed when the turn is given up.
//
// The history has one listing run of a population. A listing that begins while another of it is open takes the run over, and the end of the first then records as gone what the
// second has not named yet. Several connections to one cluster write the same populations, so one of them writes at a time and the others wait, outside the read of their
// session. The wait ends by itself: a listing is written from what the session already holds whole, into calls of the history that return at once, so that no plugin, no
// network and no file is waited for while the turn is held, and the turn is given up however the listing ends.
func (g *GraphIngest) takeListingTurn(environment graphhistory.Environment, typ string) (func(), <-chan struct{}) {
	key := ingestListingKey{environment: environment, typ: typ}
	g.covering.Lock()
	defer g.covering.Unlock()
	if turn := g.listingTurns[key]; turn != nil {
		return nil, turn.ended
	}
	if g.listingTurns == nil {
		g.listingTurns = make(map[ingestListingKey]*ingestListingTurn)
	}
	turn := &ingestListingTurn{ended: make(chan struct{}), owed: nil}
	g.listingTurns[key] = turn
	return func() {
		g.covering.Lock()
		delete(g.listingTurns, key)
		for population, reason := range turn.owed {
			if len(g.observers[population]) == 0 {
				g.resetPopulation(population, reason)
			}
		}
		g.covering.Unlock()
		close(turn.ended)
	}, nil
}

// A list is as old as the moment its plugin took it, and it is written when it is whole. What another source of the type told the history since may be newer: written as it was
// listed, the older list would end what was created since, as absent from it, and write again what changed or went. The history takes no instant for a listing, so the ingest
// keeps, for each source that has a list to write, what the others told since it began to list, and the list says of those resources what they said.

// ingestResource names a resource among those of a type.
type ingestResource struct{ scope, name string }

// ingestTold is what another source last told the history of a resource.
type ingestTold struct {
	// upsert is what it wrote of it, which no one changes, and nil when it said the resource went.
	upsert *graphhistory.Upsert
	// incarnation is that of the object that went.
	incarnation string
}

// awaitListing says that a source has a list to write, so that what the others tell from now is kept for it. anew is for a session that lists from the start: what was told
// before is older than its list.
func (g *GraphIngest) awaitListing(source *ingestSource, anew bool) {
	if !source.typ.recorded() {
		return
	}
	key := ingestListingKey{environment: source.env, typ: source.typ.typ}
	g.covering.Lock()
	defer g.covering.Unlock()
	if g.awaiting[key] == nil {
		if g.awaiting == nil {
			g.awaiting = make(map[ingestListingKey]map[*ingestSource]map[ingestResource]ingestTold)
		}
		g.awaiting[key] = make(map[*ingestSource]map[ingestResource]ingestTold)
	}
	if anew || g.awaiting[key][source] == nil {
		g.awaiting[key][source] = make(map[ingestResource]ingestTold)
	}
}

// stopAwaiting forgets what was kept for a source that has no list to write any more.
func (g *GraphIngest) stopAwaiting(source *ingestSource) {
	key := ingestListingKey{environment: source.env, typ: source.typ.typ}
	g.covering.Lock()
	defer g.covering.Unlock()
	delete(g.awaiting[key], source)
	if len(g.awaiting[key]) == 0 {
		delete(g.awaiting, key)
	}
}

// tell keeps what a source is about to tell the history for the sources that have a list to write. The history owns what it is given, so what is kept are copies.
func (g *GraphIngest) tell(from *ingestSource, upserts []graphhistory.Upsert, removes []graphhistory.Remove) {
	g.covering.Lock()
	defer g.covering.Unlock()
	waiting := g.awaiting[ingestListingKey{environment: from.env, typ: from.typ.typ}]
	others := len(waiting)
	if _, own := waiting[from]; own {
		others--
	}
	if others == 0 {
		return
	}
	keep := func(resource ingestResource, told ingestTold) {
		for source, heard := range waiting {
			if source != from {
				heard[resource] = told
			}
		}
	}
	for i := range upserts {
		kept := cloneUpsert(&upserts[i])
		keep(ingestResource{scope: kept.Scope, name: kept.Name}, ingestTold{upsert: &kept, incarnation: ""})
	}
	for _, remove := range removes {
		keep(ingestResource{scope: remove.Scope, name: remove.Name}, ingestTold{upsert: nil, incarnation: remove.Incarnation})
	}
}

// writeUpdate gives the history the changes a source saw, and keeps them for the sources that have a list to write. writing is held over the call, so that what a source tells of
// a resource is either heeded by a part of another's list or written after it.
func (g *GraphIngest) writeUpdate(source *ingestSource, population graphhistory.Population, upserts []graphhistory.Upsert, removes []graphhistory.Remove) error {
	g.writing.Lock()
	defer g.writing.Unlock()
	g.tell(source, upserts, removes)
	return g.sink.Update(population, upserts, removes)
}

// writePart gives the history a part of a source's list, which says of each resource what the others told since the list began (see heed).
func (g *GraphIngest) writePart(source *ingestSource, population graphhistory.Population, part []graphhistory.Upsert) error {
	g.writing.Lock()
	defer g.writing.Unlock()
	if part = g.heed(source, part); len(part) == 0 {
		return nil
	}
	g.tell(source, part, nil)
	return g.sink.SnapshotPart(population, part)
}

// heed makes a part of a source's list say of each resource what the others told since the list began: what they wrote of it in place of what was listed, and nothing of one
// they said went, unless the list names another object of its name.
func (g *GraphIngest) heed(source *ingestSource, part []graphhistory.Upsert) []graphhistory.Upsert {
	g.covering.Lock()
	defer g.covering.Unlock()
	heard := g.awaiting[ingestListingKey{environment: source.env, typ: source.typ.typ}][source]
	if len(heard) == 0 {
		return part
	}
	kept := part[:0]
	for i := range part {
		resource := ingestResource{scope: part[i].Scope, name: part[i].Name}
		told, found := heard[resource]
		switch {
		case !found:
			kept = append(kept, part[i])
		case told.upsert != nil:
			kept = append(kept, cloneUpsert(told.upsert))
			delete(heard, resource)
		case told.incarnation != part[i].Incarnation:
			kept = append(kept, part[i])
		}
	}
	return kept
}

// unlisted are the resources the others wrote since a source's list began that the parts of the list have not named.
func (g *GraphIngest) unlisted(source *ingestSource) []graphhistory.Upsert {
	g.covering.Lock()
	defer g.covering.Unlock()
	var upserts []graphhistory.Upsert
	for _, told := range g.awaiting[ingestListingKey{environment: source.env, typ: source.typ.typ}][source] {
		if told.upsert != nil {
			upserts = append(upserts, cloneUpsert(told.upsert))
		}
	}
	return upserts
}

// cloneUpsert is a copy of an upsert that shares nothing the history may change.
func cloneUpsert(upsert *graphhistory.Upsert) graphhistory.Upsert {
	clone := *upsert
	clone.Keys = slices.Clone(upsert.Keys)
	clone.Labels = maps.Clone(upsert.Labels)
	clone.WithheldLabels = slices.Clone(upsert.WithheldLabels)
	clone.Attributes = slices.Clone(upsert.Attributes)
	clone.Edges = slices.Clone(upsert.Edges)
	for i := range clone.Edges {
		clone.Edges[i].Attributes = slices.Clone(clone.Edges[i].Attributes)
	}
	clone.EdgeOrigins = slices.Clone(upsert.EdgeOrigins)
	return clone
}

// The history holds one coverage of a population however many connections record it, and a reset by any of them ends it for all.
// So the ingest keeps which sources observe each population, those that ended a whole listing of it and have not let go since,
// and resets it for the last of them alone. Nothing is listed again for this: a source whose plugin has stopped answering
// would list what it last knew.

// holdCoverage says that a source observes the population from the whole listing it is about to end.
func (g *GraphIngest) holdCoverage(population graphhistory.Population, source *ingestSource) {
	g.covering.Lock()
	defer g.covering.Unlock()
	if g.observers[population] == nil {
		if g.observers == nil {
			g.observers = make(map[graphhistory.Population]map[*ingestSource]bool)
		}
		g.observers[population] = make(map[*ingestSource]bool)
	}
	g.observers[population][source] = true
}

// dropCoverage says that a source that still follows the population does not observe all of it any more.
func (g *GraphIngest) dropCoverage(population graphhistory.Population, source *ingestSource) {
	g.covering.Lock()
	defer g.covering.Unlock()
	delete(g.observers[population], source)
}

// observedBesides says that a source other than this one observes the population.
func (g *GraphIngest) observedBesides(population graphhistory.Population, source *ingestSource) bool {
	g.covering.Lock()
	defer g.covering.Unlock()
	for other := range g.observers[population] {
		if other != source {
			return true
		}
	}
	return false
}

// leaveCoverage says that a source stops observing the population, and resets it in the history when no other source observes it: at once, or after the listing of its type
// that is being written. The lock is held over the reset, so that a source that begins to observe does so before the history is told, and lets go of nothing, or after.
func (g *GraphIngest) leaveCoverage(population graphhistory.Population, source *ingestSource, reason graphhistory.ResetReason) {
	g.covering.Lock()
	defer g.covering.Unlock()
	delete(g.observers[population], source)
	if len(g.observers[population]) > 0 {
		return
	}
	delete(g.observers, population)
	if turn := g.listingTurns[ingestListingKey{environment: population.Environment, typ: population.Type}]; turn != nil {
		if turn.owed == nil {
			turn.owed = make(map[graphhistory.Population]graphhistory.ResetReason)
		}
		turn.owed[population] = reason
		return
	}
	g.resetPopulation(population, reason)
}

// resetPopulation tells the history that nobody observes the population any more. The caller holds covering.
func (g *GraphIngest) resetPopulation(population graphhistory.Population, reason graphhistory.ResetReason) {
	if err := g.sink.Reset(population, reason); err != nil {
		g.log.Warnw(g.ctx, "graph history could not take a reset", "errorClass", telemetryutil.ErrorClass(err))
	}
}

// each calls visit on every source the ingest holds.
func (g *GraphIngest) each(visit func(*ingestSource)) {
	for _, held := range g.held() {
		for _, source := range held.running() {
			visit(source)
		}
	}
}

// stoppedForRoom reports whether the history is stopped for want of disk space.
func (g *GraphIngest) stoppedForRoom() bool {
	return g != nil && g.noRoom.Load()
}
