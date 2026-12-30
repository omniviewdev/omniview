package resource

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	"github.com/omniviewdev/omniview/backend/pkg/checks/signalbind"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// CheckHost runs the checks of the plugins on the connections that are connected, over followers of its own: it depends
// on neither the graph history nor any window.
//
// The one rule. What the checks read of a connection is one table, from each type a check wants of it to the follower
// that reads the type or the reason none does. The connection's goroutine computes it from what holds now: the settings,
// what the loaded packs want, the catalogue last read, and the connection itself, with the plugin generation that
// connected it. Followers, what they publish, badges and coverage are read from that table, and Connected from the
// connections that have one.
//
// An event changes nothing of what is read by itself: it marks what changed and wakes the goroutine. What narrows is the
// exception and acts at once, in memory, before the event returns: a stop, a removal, a plugin that stops, checks turned
// off and a catalogue that is refused or cannot be read end the followers, and nothing they read is served from then
// on. The rest follows on the goroutine.
//
// Neither an event nor the goroutine waits for a plugin. A catalogue read and the open of a follower run on their own,
// and what they answer counts only if nothing narrowed since it was asked: a follower that was ended holds nothing and
// publishes nothing. Whatever waited asks, at the moment it acts, whether what it was asked under still stands
// (checkConnection.stands). No lock is held across a plugin call, a sink or a write of the settings.
//
// What a type was read under is kept until what was found on it is withdrawn: a type that leaves the catalogue, or is
// declared to be read otherwise, has its findings withdrawn, never resolved.
type CheckHost struct {
	ctrl   *controller
	engine *checks.Engine
	feed   *checkFeed
	// binder reads the signals that the checks bind, and is nil where there are none to read.
	binder      *signalbind.Binder
	store       *settings.Store
	background  func() bool
	development bool
	log         logging.Logger
	clock       checks.Clock
	wake        func(pluginID, connection string)
	fixes       CheckFixes
	// covered is told that what some connection covers changed. It may be nil.
	covered func()
	// removed is told of a removed connection. It may be nil.
	removed func(pluginID, connection string)
	// lending is what two plugins' manifests give one of the other, and nil where nothing is lent.
	lending func(contributor, owner string) PluginLending

	ctx       context.Context
	cancel    context.CancelFunc
	stopWatch func()
	// work counts the goroutines of the connections, and holds the followers that hold an interest.
	work, holds sync.WaitGroup
	versions    atomic.Uint64
	// shut is closed once the first Close is done, with what it returned in shutErr.
	shut    chan struct{}
	shutErr error

	// mu guards what follows, and the state and table of every connection. No plugin, sink or store is called under it.
	mu          sync.Mutex
	connections map[ingestConnectionKey]*checkConnection
	// ending holds the last retired connection of each key, which its successor waits for.
	ending map[ingestConnectionKey]*checkConnection
	// ids names the connection behind an engine id.
	ids map[string]ingestConnectionKey
	// unserved holds the ids of the checks of each plugin that warnUnserved has warned of.
	unserved map[string]map[string]bool
	changed  func(connection string)
	// subscribers hear of every change of what a connection serves. They are called with no lock held.
	subscribers []*func(pluginID, connection string)
	closed      bool
}

// CheckHostOptions is what a CheckHost is built from.
type CheckHostOptions struct {
	// Settings holds what a person set for the checks of each connection.
	Settings *settings.Store
	// Background reports whether a person lets checks run in the background.
	Background func() bool
	// Development says this is a development profile, where sandbox checks are on.
	Development bool
	Clock       checks.Clock
	Log         logging.Logger
	// Wake is told that the findings of a connection changed. It may be nil.
	Wake func(pluginID, connection string)
	// Covered is told that what some connection covers changed: a type's reason, or what of it is unread. It may be
	// nil, and does not block.
	Covered func()
	// Removed is told that a connection was removed, with nothing of the controller held, and with no connection that a
	// plugin was uninstalled. It may be nil.
	Removed func(pluginID, connection string)
	// Sinks hear every transition of a finding, after the host has. A finding that is withdrawn is told with the sentence
	// it had, also when what its type may keep changed: a sink drops that text and stores none of it.
	Sinks []checks.FindingSink
	// Signals is what the checks that bind a signal read.
	Signals CheckSignals
	// Lending is what the manifests of two plugins give the one of the other. With it the checks of a plugin run on the
	// types of another's connections that are lent to it; without it on its own alone. It is asked with no lock of the
	// host held.
	Lending func(contributor, owner string) PluginLending
}

// CheckFixes hears what bears on the runs of fixes, by the plugin and connection that they are of. Every method only
// records what it is told and returns, and calls nothing back: the host may hold its own lock.
type CheckFixes interface {
	// Changed says a finding changed.
	Changed(pluginID, connection, findingID string)
	// Retired says nothing of a connection is judged any more, before its engine withdraws what it found.
	Retired(pluginID, connection string)
	// Quarantined says a check is quarantined on a connection.
	Quarantined(pluginID, connection, check string)
	// Removed says a connection was removed, or with an empty connection that a plugin was uninstalled.
	Removed(pluginID, connection string)
}

type noCheckFixes struct{}

func (noCheckFixes) Changed(string, string, string)     {}
func (noCheckFixes) Retired(string, string)             {}
func (noCheckFixes) Quarantined(string, string, string) {}
func (noCheckFixes) Removed(string, string)             {}

// checkMinClockStep is the shortest time between two judgments of the objects by a clock check: a shorter step would
// never let a large connection rest.
const checkMinClockStep = time.Minute

// NewCheckHost builds the checks over the connections of ctrl and has ctrl tell it of them.
func NewCheckHost(ctrl Controller, options CheckHostOptions) (*CheckHost, error) {
	implementation, ok := ctrl.(*controller)
	if !ok {
		return nil, errors.New("checks need the host's resource controller")
	}
	h := newCheckHost(implementation, options)
	implementation.checkHost.Store(h)
	return h, nil
}

func newCheckHost(ctrl *controller, options CheckHostOptions) *CheckHost {
	h := new(CheckHost)
	h.ctrl, h.store, h.background, h.development = ctrl, options.Settings, options.Background, options.Development
	h.log, h.clock, h.wake, h.covered, h.removed = options.Log, options.Clock, options.Wake, options.Covered, options.Removed
	h.lending = options.Lending
	h.fixes = noCheckFixes{}
	h.ctx, h.cancel = context.WithCancel(context.Background())
	h.shut = make(chan struct{})
	h.connections = make(map[ingestConnectionKey]*checkConnection)
	h.ending = make(map[ingestConnectionKey]*checkConnection)
	h.ids = make(map[string]ingestConnectionKey)
	h.unserved = make(map[string]map[string]bool)
	h.feed = newCheckFeed()
	h.feed.onDemand = h.demand
	policy := &checkPolicy{host: h}
	var bindings checks.Bindings
	if signals := options.Signals; signals.Hub != nil {
		h.binder = signalbind.New(h.ctx, signalbind.Config{
			Hub: signals.Hub, Inputs: h.feed, Clock: options.Clock, Host: signalHost{CheckHost: h, signals: signals},
			Saved: signals.Saved, Worded: h.sourcesReworded,
		})
		signals.OnRetired(h.binder.Retired)
		bindings = h.binder
	}
	h.engine = checks.New(invocation.HostContext(h.ctx), checks.Ports{
		Inputs: h.feed, Settings: policy, Redactor: policy, Clock: options.Clock,
		Sink: &checkSinks{host: h, others: slices.Clone(options.Sinks)}, Bindings: bindings,
	}, checks.Options{Workers: 0, Turn: 0, PluginFindings: 0, MinClockStep: checkMinClockStep})
	if h.binder != nil {
		h.binder.Start(h.engine)
	}
	// The host watches the settings itself, from the start: the engine only once it watches a connection, which one that
	// is off is not.
	h.stopWatch = h.store.Watch(h.settingsOf)
	return h
}

// Engine is the engine the plugin loader gives the check packs to.
func (h *CheckHost) Engine() *checks.Engine { return h.engine }

// SetFixes has fixes told what bears on the runs of fixes. It is called once, before any connection is connected: what
// runs fixes judges with the host, so the host is made first.
func (h *CheckHost) SetFixes(fixes CheckFixes) { h.fixes = fixes }

// Actions is the hub that lists, previews and runs the actions of the connections that are checked.
func (h *CheckHost) Actions() *actions.Hub { return h.ctrl.Hub }

// Connected reports whether a connection is connected, whether or not checks read it. It is false once a stop begins.
func (h *CheckHost) Connected(pluginID, connection string) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.liveLocked(ingestConnectionKey{pluginID: pluginID, connection: connection}) != nil
}

// liveLocked is the connection that is connected and whose plugin generation is not stopping. h.mu is held.
func (h *CheckHost) liveLocked(key ingestConnectionKey) *checkConnection {
	if c := h.connections[key]; c != nil && c.stands(c.ctx) {
		return c
	}
	return nil
}

// enabled reports whether checks read a connection: a person lets them run, and did not turn the connection off.
func (h *CheckHost) enabled(key ingestConnectionKey) bool {
	return h.background() && !h.store.Off(key.pluginID, key.connection)
}

func (h *CheckHost) findingsChanged(key ingestConnectionKey) {
	if h.wake != nil {
		h.wake(key.pluginID, key.connection)
	}
	h.notify(key)
}

// sourcesReworded says that why the signals of a connection of the engine are not read changed.
func (h *CheckHost) sourcesReworded(id string) {
	h.mu.Lock()
	key, known := h.ids[id]
	h.mu.Unlock()
	if known {
		h.announceCoverage(key)
	}
}

// OnChange tells subscriber of every change of the findings of a connection, of what of it is read and why the rest is
// not, of its settings and of its plugin's packs, until what it returns is called. The subscriber is called with no
// lock held, from any goroutine, the one that made the change among them: it reads what it needs and does not block.
// It must not call the controller, which tells of a stop of a plugin under its lifecycle lock and of a removed
// connection under its profiles lock. It is called once for each finding of a burst, which it groups itself, and one
// call that was under way may arrive after it has left.
func (h *CheckHost) OnChange(subscriber func(pluginID, connection string)) func() {
	held := &subscriber
	h.mu.Lock()
	defer h.mu.Unlock()
	h.subscribers = append(h.subscribers, held)
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.subscribers = slices.DeleteFunc(h.subscribers, func(one *func(string, string)) bool { return one == held })
	}
}

// notify calls the subscribers. No lock is held by the caller.
func (h *CheckHost) notify(key ingestConnectionKey) {
	h.mu.Lock()
	var subscribers []*func(string, string)
	if !h.closed {
		subscribers = slices.Clone(h.subscribers)
	}
	h.mu.Unlock()
	for _, subscriber := range subscribers {
		(*subscriber)(key.pluginID, key.connection)
	}
}

// PacksChanged says that the checks of a plugin were loaded or unloaded. It is told of each connection of the plugin,
// and with no connection when none is held. Which connections the checks of a plugin run on may be another thing now:
// each is looked at again.
func (h *CheckHost) PacksChanged(pluginID string) {
	h.LendingChanged()
	var keys []ingestConnectionKey
	h.mu.Lock()
	for key := range h.connections {
		if key.pluginID == pluginID {
			keys = append(keys, key)
		}
	}
	h.mu.Unlock()
	if len(keys) == 0 {
		keys = []ingestConnectionKey{{pluginID: pluginID, connection: ""}}
	}
	for _, key := range keys {
		h.announceCoverage(key)
	}
}

// connectionReady says that a connection is connected, by the plugin generation that connected it. A generation that is
// stopping or has stopped connects nothing, however late its start says so.
func (h *CheckHost) connectionReady(pluginID, connection string, generation *pluginState) {
	if h == nil || generation == nil {
		return
	}
	// A plugin's stop retires the generation under this lock before it tells the checks (controller.OnPluginStop).
	h.ctrl.pluginsMu.RLock()
	defer h.ctrl.pluginsMu.RUnlock()
	if h.ctrl.plugins[pluginID] != generation || generation.provider == nil || generation.ctx.Err() != nil {
		return
	}
	key := ingestConnectionKey{pluginID: pluginID, connection: connection}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	held := h.connections[key]
	if held != nil && held.generation != generation {
		h.retireLocked(held)
		held = nil
	}
	if held != nil {
		// Connected again: the catalog is read again.
		held.stale = true
	} else {
		held = newCheckConnection(h, key, generation, h.ending[key])
		delete(h.ending, key)
		h.connections[key] = held
		h.work.Add(1)
		go held.run()
	}
	held.wake()
}

// askRefused has the checks of a connection ask again what was refused to them: the types whose sources were refused, its
// catalog and its signal sources. It says whether anything was. What is said of each stays until the answer says another.
func (h *CheckHost) askRefused(pluginID, connection string) bool {
	if h == nil {
		return false
	}
	key := ingestConnectionKey{pluginID: pluginID, connection: connection}
	h.mu.Lock()
	held := h.liveLocked(key)
	if held == nil {
		h.mu.Unlock()
		return false
	}
	refused := held.state.denied
	if refused {
		// The catalog itself was refused. One that was read stays as it is: another would have every type decided again,
		// those that are left out as unsupported or for a limit too.
		held.stale = true
	}
	for _, entry := range held.table {
		follower := entry.follower
		if follower == nil || !follower.parked() {
			continue
		}
		follower.mu.Lock()
		denied := follower.reason == CheckCoverageDenied
		follower.mu.Unlock()
		if denied {
			// The next table gives the type another follower (retableLocked). This one says what it says until then.
			follower.reask = true
			refused = true
		}
	}
	observed := held.observed
	h.mu.Unlock()
	if observed != nil && slices.ContainsFunc(h.sourcesOf(observed.ID), func(source CheckSourceCoverage) bool { return source.Reason == CheckCoverageDenied }) {
		refused = true
	}
	if !refused {
		return false
	}
	// The table is made again of the catalog that is held, and the signal sources are asked with it.
	held.wake()
	return true
}

// retireLocked takes a connection out: nothing is read or served of it from here on. h.mu is held.
func (h *CheckHost) retireLocked(c *checkConnection) {
	delete(h.connections, c.key)
	h.fixes.Retired(c.key.pluginID, c.key.connection)
	h.dropSignalsLocked(c)
	c.narrowLocked()
	c.cancel()
	h.ending[c.key] = c
}

// connectionStopped says that a connection is no longer connected.
func (h *CheckHost) connectionStopped(pluginID, connection string) {
	if h == nil {
		return
	}
	key := ingestConnectionKey{pluginID: pluginID, connection: connection}
	h.mu.Lock()
	c := h.connections[key]
	if c != nil {
		h.retireLocked(c)
	}
	h.mu.Unlock()
	if c != nil {
		h.notify(key)
	}
}

// pluginStopped says that a plugin is gone, and with it every connection it had.
func (h *CheckHost) pluginStopped(pluginID string) {
	if h == nil {
		return
	}
	var retired []ingestConnectionKey
	h.mu.Lock()
	delete(h.unserved, pluginID)
	for key, c := range h.connections {
		if key.pluginID == pluginID {
			h.retireLocked(c)
			retired = append(retired, key)
		}
	}
	h.mu.Unlock()
	for _, key := range retired {
		h.notify(key)
	}
}

// warnUnserved tells a plugin's author, once of each check, that it does not run: no watched connection of the plugin
// serves the provider it targets.
func (h *CheckHost) warnUnserved(pluginID string) {
	targets := h.engine.Targets(pluginID)
	h.mu.Lock()
	var providers []string
	for key, c := range h.connections {
		if key.pluginID == pluginID && c.observed != nil {
			providers = append(providers, c.observed.Provider)
		}
	}
	warned := h.unserved[pluginID]
	if warned == nil {
		warned = make(map[string]bool)
		h.unserved[pluginID] = warned
	}
	targets = slices.DeleteFunc(targets, func(target checks.Target) bool {
		if len(providers) == 0 || slices.Contains(providers, target.Provider) || warned[target.Check.ID] {
			return true
		}
		warned[target.Check.ID] = true
		return false
	})
	h.mu.Unlock()
	for _, target := range targets {
		h.log.Warnw(h.ctx, "no connected connection of this plugin serves "+target.Provider, "pluginID", pluginID, "check", target.Check.ID)
	}
}

// catalogObserved says that a source session read the catalog of a connection.
func (h *CheckHost) catalogObserved(pluginID, connection, revision string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.connections[ingestConnectionKey{pluginID: pluginID, connection: connection}]
	if c == nil || c.seen == revision {
		return
	}
	// A read under way is compared with this when it answers.
	c.seen = revision
	if c.reading != c.epoch && (c.state.catalog == nil || c.state.catalog.Revision != revision) {
		c.stale = true
		c.wake()
	}
}

// connectionRemoved says that a connection is removed: none of that id is left. It does no I/O, and answers what erases
// what was set for its checks, to be run with nothing of the controller held.
func (h *CheckHost) connectionRemoved(pluginID, connection string) func() {
	if h == nil {
		return func() {}
	}
	h.connectionStopped(pluginID, connection)
	h.fixes.Removed(pluginID, connection)
	// The erasure takes its place now, before the id can be used again: only its write is left.
	write := h.store.EraseLater(pluginID, connection)
	return func() {
		if err := write(); err != nil {
			h.log.Warnw(h.ctx, "checks could not erase the settings of a removed connection", "pluginID", pluginID, "connection_id", connection, "errorClass", telemetryutil.ErrorClass(err))
		}
		if h.removed != nil {
			h.removed(pluginID, connection)
		}
	}
}

// pluginUninstalled erases what was set for the checks of the plugin's connections.
func (h *CheckHost) pluginUninstalled(pluginID string) error {
	if h == nil {
		return nil
	}
	h.pluginStopped(pluginID)
	h.fixes.Removed(pluginID, "")
	if h.removed != nil {
		h.removed(pluginID, "")
	}
	return h.store.ErasePlugin(pluginID)
}

// SettingsChanged says that whether checks run in the background changed.
func (h *CheckHost) SettingsChanged() {
	if h == nil {
		return
	}
	h.settingsOf("", "")
}

// settingsOf makes the engine and the connections read the settings again: of one connection of a plugin, or of all.
// A connection that they turn off is no longer read once it returns.
func (h *CheckHost) settingsOf(pluginID, connection string) {
	var ids []string
	var held []*checkConnection
	of := ingestConnectionKey{pluginID: pluginID, connection: connection}
	h.mu.Lock()
	changed := h.changed
	for id, key := range h.ids {
		if pluginID == "" || key == of {
			ids = append(ids, id)
		}
	}
	for key, c := range h.connections {
		if pluginID == "" || key == of {
			held = append(held, c)
		}
	}
	h.mu.Unlock()
	for _, c := range held {
		if !h.enabled(c.key) {
			h.mu.Lock()
			c.offLocked()
			h.mu.Unlock()
		}
		h.mu.Lock()
		c.settings++
		h.mu.Unlock()
		c.wake()
	}
	if changed != nil {
		slices.Sort(ids)
		for _, id := range ids {
			changed(id)
		}
	}
	for _, c := range held {
		h.notify(c.key)
	}
	// Whether background checks run is said also where no connection is held.
	if pluginID == "" {
		h.notify(ingestConnectionKey{pluginID: "", connection: ""})
	}
}

// demand is called from inside the engine when what it wants of a connection changes. It only wakes the connection.
func (h *CheckHost) demand(connection checks.Connection) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.connections[h.ids[connection.ID]]; c != nil {
		c.wake()
	}
}

// hold admits a follower that opened an interest, and reports false when it was ended meanwhile. Close waits for what
// it admits.
func (h *CheckHost) hold(f *checkFollower) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || f.ctx.Err() != nil {
		return false
	}
	h.holds.Add(1)
	return true
}

// Close ends the followers, then the engine once what it withdrew has reached the sinks. It waits for no plugin, and is
// called before the source coordinator closes.
func (h *CheckHost) Close() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		<-h.shut
		return h.shutErr
	}
	h.closed = true
	for _, c := range h.connections {
		h.retireLocked(c)
	}
	h.mu.Unlock()
	defer close(h.shut)
	h.stopWatch()
	h.work.Wait()
	h.holds.Wait()
	if h.binder != nil {
		h.binder.Close()
	}
	h.shutErr = h.engine.Close()
	// Only now: what the sinks are told is told under this context.
	h.cancel()
	return h.shutErr
}
