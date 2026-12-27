package resource

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The connections of a plugin end with its process, though nobody disconnected them. When it dies, or is reloaded or updated, the host
// notes which were on (PluginGone), and starts each once when the plugin is up. From before the plugin can be asked until then they read
// PENDING (ExpectStart), so a page waits and starts none itself, and whoever starts one first has made that start.
//
// The host starts none that a person disconnected, whose login was refused or that points elsewhere now, and repeats no start that failed.
// The start itself can be what kills the plugin: from death to death the host waits longer, and after comebackPauses it holds the
// connections as a disconnect does. Only a person's Connect starts them then.

const (
	// comebackForget is how long a plugin runs until its earlier deaths no longer count.
	comebackForget = 5 * time.Minute
	// comebacksAtOnce is how many of a plugin's connections are started at a time.
	comebacksAtOnce = 4
	// comebackTurn is how long a start keeps the next one waiting: a login can wait for a person for minutes.
	comebackTurn = 15 * time.Second
	// pluginKeepsStopping is what a connection says that the host no longer starts.
	pluginKeepsStopping = "Plugin keeps stopping"
)

// comebackPauses is how long the host waits after each death in a row, from the plugin's start.
func comebackPauses() []time.Duration { return []time.Duration{0, 5 * time.Second, 30 * time.Second} }

// comeback is what is noted of one plugin.
type comeback struct {
	deaths int
	died   time.Time
	// afterDeath says that the last end was a death, and not one that a load follows.
	afterDeath bool
	// on are the connections that are still to be started, and whether a window read them.
	on map[string]bool
}

type comebacks struct {
	mu      sync.Mutex
	plugins map[string]*comeback
}

// PluginGone notes which connections of the plugin are on, just before they end with it: died says that its process did, else a load of
// the plugin follows. It is told again of one end without harm, except of a death.
func (c *controller) PluginGone(pluginID string, died bool) {
	c.keepRefusedLogins(pluginID)
	on := make(map[string]bool)
	for _, connection := range c.getConnections(pluginID) {
		id := connection.ID
		if c.connectionStarted(pluginID, id) && c.LoginRefused(pluginID, id) == nil && c.mayStart(pluginID, id) == nil {
			on[id] = c.sources.followedByWindow(pluginID, id)
		}
	}
	now := c.health.clock()
	c.comebacks.mu.Lock()
	defer c.comebacks.mu.Unlock()
	noted := c.comebacks.plugins[pluginID]
	if noted == nil {
		if c.comebacks.plugins == nil {
			c.comebacks.plugins = make(map[string]*comeback)
		}
		noted = &comeback{deaths: 0, died: time.Time{}, afterDeath: false, on: make(map[string]bool)}
		c.comebacks.plugins[pluginID] = noted
	}
	maps.Copy(noted.on, on)
	if !died {
		return
	}
	if now.Sub(noted.died) >= comebackForget {
		noted.deaths = 0
	}
	noted.deaths++
	noted.died, noted.afterDeath = now, true
}

// returning is a connection that the host is to start.
type returning struct {
	id       string
	expected *expectedStart
}

// comingBack are the connections that the host starts once the plugin has listed them, those that a window shows first, and how long it
// waits before. They read PENDING from now on. The names are of those that it starts no more, which are held from now on.
func (c *controller) comingBack(pluginID string) ([]returning, []string, time.Duration) {
	c.comebacks.mu.Lock()
	defer c.comebacks.mu.Unlock()
	noted := c.comebacks.plugins[pluginID]
	if noted == nil || len(noted.on) == 0 {
		return nil, nil, 0
	}
	ids := slices.SortedFunc(maps.Keys(noted.on), func(a, b string) int {
		if noted.on[a] != noted.on[b] {
			if noted.on[a] {
				return -1
			}
			return 1
		}
		return cmp.Compare(a, b)
	})
	pause := time.Duration(0)
	if noted.afterDeath {
		pauses := comebackPauses()
		if noted.deaths > len(pauses) {
			clear(noted.on)
			return nil, slices.DeleteFunc(ids, func(id string) bool {
				_, before := c.held.LoadOrStore(heldConnection{pluginID, id}, struct{}{})
				return before // A person disconnected it while the host waited.
			}), 0
		}
		pause = pauses[noted.deaths-1]
	}
	back := make([]returning, 0, len(ids))
	for _, id := range ids {
		back = append(back, returning{id: id, expected: c.expectStart(pluginID, id)})
	}
	return back, nil, pause
}

// cameBack ends what is owed to a connection.
func (c *controller) cameBack(pluginID, connectionID string) {
	c.comebacks.mu.Lock()
	defer c.comebacks.mu.Unlock()
	noted := c.comebacks.plugins[pluginID]
	if noted != nil {
		delete(noted.on, connectionID)
	}
}

// bringBack starts the connections of the plugin that is up again, a few at a time.
func (c *controller) bringBack(pluginID string, generation *pluginState, back []returning, pause time.Duration) {
	c.comebacks.mu.Lock()
	if noted := c.comebacks.plugins[pluginID]; noted != nil {
		noted.afterDeath = false // The plugin is up: its next end can be another.
	}
	c.comebacks.mu.Unlock()
	listed := c.getConnections(pluginID)
	back = slices.DeleteFunc(back, func(one returning) bool {
		gone := !slices.ContainsFunc(listed, hasID(one.id))
		if gone {
			one.expected.end()
			c.cameBack(pluginID, one.id)
		}
		return gone
	})
	if len(back) == 0 {
		return
	}
	queue := make(chan returning, len(back))
	for _, one := range back {
		queue <- one
	}
	close(queue)
	var turns func(quit context.Context)
	turns = func(quit context.Context) {
		for one := range queue {
			next := c.health.schedule(comebackTurn, func() { c.background.start(turns) })
			c.bringOneBack(quit, pluginID, generation, one)
			next()
		}
	}
	begin := func() {
		for range min(comebacksAtOnce, len(back)) {
			c.background.start(turns)
		}
	}
	if pause == 0 {
		begin()
		return
	}
	c.health.schedule(pause, begin)
}

func (c *controller) bringOneBack(quit context.Context, pluginID string, generation *pluginState, one returning) {
	defer one.expected.end()
	if generation.ctx.Err() != nil {
		return // The plugin ended meanwhile: the connection is owed its start still.
	}
	if one.expected.stands() {
		if _, err := c.StartConnection(invocation.HostContext(quit), pluginID, one.id); err != nil {
			telemetryutil.LogError(quit, c.logger, logging.LevelWarn, "a connection did not come back with its plugin", err, "pluginID", pluginID, "connection_id", one.id)
			if generation.ctx.Err() != nil || (generation.backend != nil && generation.backend.Exited()) {
				return // Its plugin died of it, or beside it.
			}
		}
	}
	c.cameBack(pluginID, one.id)
}

// holdStopped says of connections that are held since their plugin started that it keeps stopping.
func (c *controller) holdStopped(pluginID string, connectionIDs []string) {
	// Of the class of a plugin that failed: a server that does not answer is another thing, and is told as such.
	failure := apperror.ForResource(resource.NewError(providerErrorCode, ""), "")
	failure.Detail, failure.Err = pluginKeepsStopping, nil
	for _, id := range connectionIDs {
		if !slices.ContainsFunc(c.getConnections(pluginID), hasID(id)) {
			c.ReleaseConnection(pluginID, id)
			continue
		}
		c.pluginsMu.RLock()
		name := c.keepStartFailure(pluginID, id, failure)
		c.pluginsMu.RUnlock()
		c.emitHeld(heldConnection{pluginID, id}, true)
		c.emitConnectionStatus(ConnectionStatusPayload{
			PluginID: pluginID, ConnectionID: id, Status: string(types.ConnectionStatusFailed), Name: name, Error: failure, Since: nil,
		})
	}
}

// keepRefusedLogins keeps what only a person ends, through a stop of the plugin: that a login is refused, and why the host holds a
// connection. Pages start by themselves what they find stopped, and a refused login is run by nobody but a person.
func (c *controller) keepRefusedLogins(pluginID string) {
	listed := c.getConnections(pluginID)
	kept := make(map[string]*apperror.AppError)
	for i := range listed {
		id := listed[i].ID
		refusal := c.LoginRefused(pluginID, id)
		if refusal == nil && c.connectionHeld(pluginID, id) {
			c.connsMu.RLock()
			refusal = c.startFailures[pluginID][id]
			c.connsMu.RUnlock()
		}
		if refusal != nil {
			kept[id] = refusal
		}
	}
	if len(listed) == 0 {
		return // Told again after the list was dropped, or the list could not be read.
	}
	c.connsMu.Lock()
	defer c.connsMu.Unlock()
	if len(kept) == 0 {
		delete(c.refusedLogins, pluginID)
		return
	}
	if c.refusedLogins == nil {
		c.refusedLogins = make(map[string]map[string]*apperror.AppError)
	}
	c.refusedLogins[pluginID] = kept
}

// giveRefusedLoginsLocked makes what was kept the failure of each connection that the plugin lists again. The caller holds connsMu, has
// just written c.connections[pluginID], and prunes the failures afterwards.
func (c *controller) giveRefusedLoginsLocked(pluginID string) {
	for id, refusal := range c.refusedLogins[pluginID] {
		if c.startFailures == nil {
			c.startFailures = make(map[string]map[string]*apperror.AppError)
		}
		if c.startFailures[pluginID] == nil {
			c.startFailures[pluginID] = make(map[string]*apperror.AppError)
		}
		if c.startFailures[pluginID][id] == nil {
			c.startFailures[pluginID][id] = refusal
		}
	}
	delete(c.refusedLogins, pluginID)
}

// forgetPlugin drops what is kept through the stops of a plugin that is removed.
func (c *controller) forgetPlugin(pluginID string) {
	c.comebacks.mu.Lock()
	delete(c.comebacks.plugins, pluginID)
	c.comebacks.mu.Unlock()
	c.connsMu.Lock()
	delete(c.refusedLogins, pluginID)
	c.connsMu.Unlock()
}
