package resource

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

// graphChecks lends the checks engine only the live populations already held by
// the ingest. A reconnect may start a new planner while the old one is ending.
// Owners and engine registration change together under lifecycle. Neither a
// source, a lookup nor an engine callback takes it, even on initial replay.
type graphChecks struct {
	ingest   *GraphIngest
	engine   *checks.Engine
	feed     *graphCheckFeed
	policy   *graphCheckPolicy
	versions atomic.Uint64

	lifecycle sync.Mutex
	owners    map[ingestConnectionKey]*ingestConnection
}

// EnableChecks wires the native pack loader to the ingest before plugins start.
// The ingest owns the engine through shutdown; it is not a window service. The
// graph only counts what is open, so the engine keeps nothing that resolved:
// a plugin cannot fill the host's memory with the findings of objects it made
// and deleted.
func (g *GraphIngest) EnableChecks(ctx context.Context) *checks.Engine {
	if g.checks != nil {
		return g.checks.engine
	}
	gc := new(graphChecks)
	gc.ingest = g
	gc.owners = make(map[ingestConnectionKey]*ingestConnection)
	gc.policy = newGraphCheckPolicy(g)
	gc.feed = newGraphCheckFeed()
	gc.feed.onDemand = gc.demand
	gc.engine = checks.New(invocation.HostContext(ctx), checks.Ports{
		Inputs: gc.feed, Settings: gc.policy, Redactor: gc.policy, Clock: g.clock, Sink: gc.policy,
	}, checks.Options{Workers: 0, Turn: 0, PluginFindings: 0, DropResolved: true})
	g.checks = gc
	return gc.engine
}

// The engine partitions by ID alone. Length prefixes keep the namespaces
// separate even when a route contains the separators or the provider name.
func graphCheckConnection(key ingestConnectionKey, provider string) checks.Connection {
	id := fmt.Sprintf("%d:%s%d:%s%s", len(key.pluginID), key.pluginID, len(key.connection), key.connection, provider)
	return checks.Connection{ID: id, Provider: provider}
}

func (t *ingestType) checkable() bool {
	return t.recorded() && !t.polled && t.details != GraphHistoryDetailsSensitive && (t.history == nil || !t.history.Sensitive)
}

func (c *ingestConnection) checkConnection() checks.Connection {
	if connection := c.checked.Load(); connection != nil {
		return *connection
	}
	return checks.Connection{ID: "", Provider: ""}
}

// live rejects a planner as soon as its route is retired, even before its
// cancellation or the last reset reaches a source.
func (g *graphChecks) live(c *ingestConnection) bool {
	g.ingest.mu.Lock()
	defer g.ingest.mu.Unlock()
	return !g.ingest.stopped && g.ingest.connections[c.key] == c && c.ctx.Err() == nil
}

func (g *graphChecks) current(c *ingestConnection, provider string) (checks.Connection, bool) {
	connection := c.checkConnection()
	if connection.ID == "" || connection.Provider != provider || c.removing.Load() || !g.live(c) || !g.policy.enabled(connection) {
		return checks.Connection{ID: "", Provider: ""}, false
	}
	return connection, true
}

// All the types in one plan come from the same admitted route catalog. No
// provider is inferred from a plugin or a connection name. With no streaming
// type to lend, even a loaded pack cannot ask the ingest for an interest.
func (g *graphChecks) observe(c *ingestConnection, types []ingestType, declared map[string]*eval.Facts) {
	var provider string
	for i := range types {
		if types[i].checkable() {
			provider = types[i].target.Provider
			break
		}
	}
	g.lifecycle.Lock()
	defer g.lifecycle.Unlock()
	if !g.live(c) {
		return
	}
	if old := g.owners[c.key]; old != nil {
		if old == c && old.checkConnection().Provider == provider {
			// A new catalog can declare other facts of a type the engine knows.
			connection := old.checkConnection()
			for _, typ := range g.feed.describe(connection, types, declared) {
				g.feed.redescribed(connection, typ)
			}
			return
		}
		g.forgetLocked(old)
	}
	if provider == "" {
		return
	}
	connection := graphCheckConnection(c.key, provider)
	g.policy.track(connection, c.key)
	if !g.policy.enabled(connection) {
		g.policy.forget(connection)
		return
	}
	g.feed.describe(connection, types, declared)
	if err := g.engine.Observe(connection); err != nil {
		g.feed.undescribe(connection)
		g.policy.forget(connection)
		g.ingest.log.Warnw(c.ctx, "graph checks could not observe a connection", "errorClass", telemetryutil.ErrorClass(err))
		return
	}
	// sync starts new sources and nudges retained ones after registration.
	// The engine can call onDemand during Observe, before this publication.
	g.owners[c.key] = c
	c.checked.Store(&connection)
}

// demand is a callback from inside engine reconciliation. Only wake the
// existing local readers: no planner wake, provider read or history reset.
func (g *graphChecks) demand(connection checks.Connection) {
	key, ok := g.policy.key(connection)
	if !ok {
		return
	}
	c := g.ingest.connection(key.pluginID, key.connection)
	if c == nil || c.checkConnection() != connection {
		return
	}
	for _, source := range c.running() {
		if source.typ.checkable() {
			source.demandChecks()
		}
	}
}

func (g *graphChecks) settingsChanged() {
	g.lifecycle.Lock()
	defer g.lifecycle.Unlock()
	g.policy.settingsChanged()
	// An off/on pair can coalesce into a single planner wake. Retire now,
	// so the next observation cannot replay the revoked population.
	for _, c := range g.owners {
		if !g.policy.enabled(c.checkConnection()) {
			g.forgetLocked(c)
		}
	}
}

func (g *graphChecks) forget(c *ingestConnection) {
	g.lifecycle.Lock()
	defer g.lifecycle.Unlock()
	if g.owners[c.key] == c {
		g.forgetLocked(c)
	}
}

// Drain publications from the old owner before releasing its partition. No
// source or ingest lock is held while the engine waits for its own work.
func (g *graphChecks) forgetLocked(c *ingestConnection) {
	c.checkPass.Lock()
	connection := c.checked.Swap(nil)
	c.checkPass.Unlock()
	delete(g.owners, c.key)
	g.engine.Forget(connection.ID)
	g.feed.undescribe(*connection)
	g.policy.forget(*connection)
}

func (g *graphChecks) close() error {
	g.lifecycle.Lock()
	defer g.lifecycle.Unlock()
	return g.engine.Close()
}
