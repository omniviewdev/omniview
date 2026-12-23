package resource

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// CheckHost runs the checks of the plugins on the connections that are connected, over followers of its own: it depends
// on neither the graph history nor any window. What it reads is computed from the settings, the packs and the
// connections each time a connection decides (check_connection.go), so nothing is remembered that a change could leave
// behind. A connection that is stopping is retired in memory first: no badge or coverage is read of it from then on,
// however long its followers and the engine take to end. No lock is held across a plugin call, a sink or a write of the
// settings.
type CheckHost struct {
	ctrl        *controller
	engine      *checks.Engine
	feed        *checkFeed
	store       *settings.Store
	background  func() bool
	development bool
	log         logging.Logger
	clock       checks.Clock
	wake        func(pluginID, connection string)

	ctx      context.Context
	cancel   context.CancelFunc
	work     sync.WaitGroup
	versions atomic.Uint64

	// mu guards the maps and changed. Nothing is called under it.
	mu          sync.Mutex
	connections map[ingestConnectionKey]*checkConnection
	// ending holds the last retired follower of a connection, which its successor waits for.
	ending map[ingestConnectionKey]*checkConnection
	// ids names the connection behind an engine id.
	ids     map[string]ingestConnectionKey
	changed func(connection string)
	closed  bool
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
	// Sinks hear every transition of a finding, after the host has.
	Sinks []checks.FindingSink
}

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
	h.log, h.clock, h.wake = options.Log, options.Clock, options.Wake
	h.ctx, h.cancel = context.WithCancel(context.Background())
	h.connections = make(map[ingestConnectionKey]*checkConnection)
	h.ending = make(map[ingestConnectionKey]*checkConnection)
	h.ids = make(map[string]ingestConnectionKey)
	h.feed = newCheckFeed()
	h.feed.onDemand = h.demand
	policy := &checkPolicy{host: h}
	h.engine = checks.New(invocation.HostContext(h.ctx), checks.Ports{
		Inputs: h.feed, Settings: policy, Redactor: policy, Clock: options.Clock,
		Sink: &checkSinks{host: h, others: slices.Clone(options.Sinks)},
	}, checks.Options{Workers: 0, Turn: 0, PluginFindings: 0, MinClockStep: 0})
	return h
}

// Engine is the engine the plugin loader gives the check packs to.
func (h *CheckHost) Engine() *checks.Engine { return h.engine }

// Connected reports whether a connection is connected, whether or not checks read it. It is false once a stop begins.
func (h *CheckHost) Connected(pluginID, connection string) bool {
	if h == nil {
		return false
	}
	c := h.connection(ingestConnectionKey{pluginID: pluginID, connection: connection})
	return c != nil && !c.retired.Load()
}

func (h *CheckHost) connection(key ingestConnectionKey) *checkConnection {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.connections[key]
}

// enabled reports whether checks read a connection: a person lets them run, and did not turn the connection off.
func (h *CheckHost) enabled(key ingestConnectionKey) bool {
	return h.background() && !h.store.For(key.pluginID, key.connection).Off
}

func (h *CheckHost) findingsChanged(key ingestConnectionKey) {
	if h.wake != nil {
		h.wake(key.pluginID, key.connection)
	}
}

// connectionReady says that a connection is connected.
func (h *CheckHost) connectionReady(pluginID, connection string) {
	if h == nil {
		return
	}
	key := ingestConnectionKey{pluginID: pluginID, connection: connection}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	held := h.connections[key]
	if held == nil {
		held = newCheckConnection(h, key, h.ending[key])
		delete(h.ending, key)
		h.connections[key] = held
		h.work.Add(1)
		go held.run()
	}
	h.mu.Unlock()
	held.wake()
}

// retireLocked takes a connection out in memory: nothing is read of it from here on. h.mu is held.
func (h *CheckHost) retireLocked(key ingestConnectionKey, c *checkConnection) {
	delete(h.connections, key)
	c.retired.Store(true)
	h.ending[key] = c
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
		h.retireLocked(key, c)
	}
	h.mu.Unlock()
	if c != nil {
		c.cancel()
		h.findingsChanged(key)
	}
}

// pluginStopped says that a plugin is gone, and with it every connection it had.
func (h *CheckHost) pluginStopped(pluginID string) {
	if h == nil {
		return
	}
	var gone []*checkConnection
	h.mu.Lock()
	for key, c := range h.connections {
		if key.pluginID == pluginID {
			h.retireLocked(key, c)
			gone = append(gone, c)
		}
	}
	h.mu.Unlock()
	for _, c := range gone {
		c.cancel()
		h.findingsChanged(c.key)
	}
}

// catalogObserved says that a source session read the catalog of a connection.
func (h *CheckHost) catalogObserved(pluginID, connection, revision string) {
	if h == nil {
		return
	}
	if c := h.connection(ingestConnectionKey{pluginID: pluginID, connection: connection}); c != nil {
		if seen := c.revision.Load(); seen == nil || *seen != revision {
			c.wake()
		}
	}
}

// connectionRemoved says that a person removed a connection: what was set for its checks goes with it.
func (h *CheckHost) connectionRemoved(pluginID, connection string) {
	if h == nil {
		return
	}
	h.connectionStopped(pluginID, connection)
	if err := h.store.Erase(pluginID, connection); err != nil {
		h.log.Warnw(h.ctx, "checks could not erase the settings of a removed connection", "pluginID", pluginID, "connection_id", connection, "errorClass", telemetryutil.ErrorClass(err))
	}
}

// pluginUninstalled erases what was set for the checks of the plugin's connections.
func (h *CheckHost) pluginUninstalled(pluginID string) {
	if h == nil {
		return
	}
	h.pluginStopped(pluginID)
	if err := h.store.ErasePlugin(pluginID); err != nil {
		h.log.Warnw(h.ctx, "checks could not erase the settings of an uninstalled plugin", "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
}

// SettingsChanged says that whether checks run in the background changed.
func (h *CheckHost) SettingsChanged() {
	if h == nil {
		return
	}
	h.settingsOf("", "")
}

// settingsOf makes the engine and the connections read the settings again: of one connection of a plugin, or of all.
func (h *CheckHost) settingsOf(pluginID, connection string) {
	var ids []string
	var held []*checkConnection
	h.mu.Lock()
	changed := h.changed
	for id, key := range h.ids {
		if pluginID == "" || key == (ingestConnectionKey{pluginID: pluginID, connection: connection}) {
			ids = append(ids, id)
		}
	}
	for key, c := range h.connections {
		if pluginID == "" || key == (ingestConnectionKey{pluginID: pluginID, connection: connection}) {
			held = append(held, c)
		}
	}
	h.mu.Unlock()
	for _, c := range held {
		c.wake()
		h.findingsChanged(c.key)
	}
	if changed != nil {
		slices.Sort(ids)
		for _, id := range ids {
			changed(id)
		}
	}
}

// demand is called from inside the engine when the types it wants of a connection change. It only wakes the connection.
func (h *CheckHost) demand(connection checks.Connection) {
	h.mu.Lock()
	c := h.connections[h.ids[connection.ID]]
	h.mu.Unlock()
	if c != nil {
		c.wake()
	}
}

// Close stops the followers, then the engine. It is called before the source coordinator closes.
func (h *CheckHost) Close() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	h.closed = true
	var gone []*checkConnection
	for key, c := range h.connections {
		h.retireLocked(key, c)
		gone = append(gone, c)
	}
	h.mu.Unlock()
	for _, c := range gone {
		c.cancel()
	}
	h.work.Wait()
	h.cancel()
	return h.engine.Close()
}
