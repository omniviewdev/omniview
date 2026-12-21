package resource

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// graphCheckPolicy belongs to one ingest and its engine. The engine knows an
// opaque connection ID; only the ingest knows the plugin and route it denotes.
// Keep that association for exactly the lifetime of the observation. In
// particular, two plugins targeting the same provider do not share checks.
type graphCheckPolicy struct {
	ingest *GraphIngest
	mu     sync.RWMutex
	routes map[string]graphCheckRoute
	watch  *graphCheckWatch
}

type graphCheckRoute struct {
	key      ingestConnectionKey
	provider string
	enabled  bool
	// Types with a transition since the last source barrier. No subjects,
	// counts or evidence are retained here.
	pending map[string]struct{}
}

type graphCheckWatch struct {
	ctx     context.Context
	changed func(string)
}

var (
	_ checks.Settings    = (*graphCheckPolicy)(nil)
	_ checks.Redactor    = (*graphCheckPolicy)(nil)
	_ checks.FindingSink = (*graphCheckPolicy)(nil)
)

func newGraphCheckPolicy(g *GraphIngest) *graphCheckPolicy {
	p := new(graphCheckPolicy)
	p.ingest, p.routes = g, make(map[string]graphCheckRoute)
	return p
}

// track precedes Observe, which may ask for settings and start demand inline.
func (p *graphCheckPolicy) track(connection checks.Connection, key ingestConnectionKey) {
	p.mu.Lock()
	defer p.mu.Unlock()
	settings := p.ingest.settings
	p.routes[connection.ID] = graphCheckRoute{
		key: key, provider: connection.Provider, enabled: settings.Active() && settings.Enabled(key.pluginID, key.connection), pending: nil,
	}
}

func (p *graphCheckPolicy) forget(connection checks.Connection) {
	p.mu.Lock()
	route, ok := p.routes[connection.ID]
	if !ok || route.provider != connection.Provider {
		p.mu.Unlock()
		return
	}
	delete(p.routes, connection.ID)
	p.mu.Unlock()
	// The store delivers withdrawals asynchronously, possibly after this route
	// is gone. Invalidate the old picture without waiting for their delivery.
	if route.enabled {
		p.wake(route.key)
	}
}

func (p *graphCheckPolicy) key(connection checks.Connection) (ingestConnectionKey, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	route, ok := p.routes[connection.ID]
	return route.key, ok && route.provider == connection.Provider
}

// enabled is also the publication and badge gate. Neither path reads settings
// per subject or has to wait for the engine's asynchronous reconciliation.
func (p *graphCheckPolicy) enabled(connection checks.Connection) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	route := p.routes[connection.ID]
	return route.enabled && route.provider == connection.Provider
}

func (p *graphCheckPolicy) Check(ctx context.Context, connection string, info checks.CheckInfo) (checks.CheckSettings, error) {
	var settings checks.CheckSettings
	if err := ctx.Err(); err != nil {
		return settings, err
	}
	if info.Maturity == check.MaturityStable {
		// The engine has already validated the ID and the pack's ownership.
		owner, _, _ := strings.Cut(info.ID, "/")
		p.mu.RLock()
		route := p.routes[connection]
		settings.Enabled = route.enabled && owner == route.key.pluginID
		p.mu.RUnlock()
	}
	return settings, nil
}

// Graph recording has no suppression setting. An excluded connection is
// withdrawn, not silently suppressed. Keep the pack's severity and defaults.
func (*graphCheckPolicy) Suppressions(ctx context.Context, _ string) ([]checks.Suppression, error) {
	return nil, ctx.Err()
}

// The engine installs one watch on its first observation and stops it on Close.
func (p *graphCheckPolicy) Watch(ctx context.Context, changed func(string)) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	watch := &graphCheckWatch{ctx: ctx, changed: changed}
	p.mu.Lock()
	p.watch = watch
	p.mu.Unlock()
	return func() {
		p.mu.Lock()
		if p.watch == watch {
			p.watch = nil
		}
		p.mu.Unlock()
	}, nil
}

// settingsChanged runs on the graph's settings notification. Sample the
// switches once and notify only routes whose recording permission changed.
// Settings.Watch permits calling changed under the lock: it queues work only.
func (p *graphCheckPolicy) settingsChanged() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.routes) == 0 {
		return
	}
	settings := p.ingest.settings
	active, recording := settings.Active(), settings.Recording()
	var changed []string
	for id, route := range p.routes {
		enabled := active && recording(route.key.pluginID, route.key.connection)
		if enabled != route.enabled {
			route.enabled = enabled
			p.routes[id] = route
			changed = append(changed, id)
		}
	}
	slices.Sort(changed)
	for _, id := range changed {
		if route := p.routes[id]; !route.enabled {
			p.wake(route.key)
		}
		if watch := p.watch; watch != nil && watch.ctx.Err() == nil {
			watch.changed(id)
		}
	}
}

// The graph needs only the open count and highest severity. No value, even
// one interpolated into the message, may enter storage through this adapter.
func (*graphCheckPolicy) Redact(context.Context, *checks.Subject, string, json.RawMessage) (json.RawMessage, error) {
	return nil, checks.ErrWithheld
}

func (p *graphCheckPolicy) Transition(ctx context.Context, transition checks.Transition) {
	f := transition.Finding
	p.invalidate(ctx, f.Connection, f.Check, f.Type)
}

func (p *graphCheckPolicy) Quarantined(ctx context.Context, quarantine checks.Quarantine) {
	p.invalidate(ctx, quarantine.Connection, quarantine.Check, "")
}

func (p *graphCheckPolicy) Released(ctx context.Context, release checks.Release) {
	p.invalidate(ctx, release.Connection, release.Check, "")
}

func (p *graphCheckPolicy) invalidate(ctx context.Context, id, checkID, typ string) {
	if ctx.Err() != nil {
		return
	}
	owner, _, _ := strings.Cut(checkID, "/")
	p.mu.Lock()
	route := p.routes[id]
	if !route.enabled || owner != route.key.pluginID {
		p.mu.Unlock()
		return
	}
	if typ != "" {
		if route.pending == nil {
			route.pending = make(map[string]struct{})
			p.routes[id] = route
		}
		route.pending[typ] = struct{}{}
	}
	p.mu.Unlock()
	if route.pending != nil {
		p.wake(route.key)
	}
}

// A confirmation can reach the sink while a relist is still in progress,
// when the badge is deliberately hidden. Repeat that wake after the source
// barrier. A transition delivered later already sees the settled population.
func (p *graphCheckPolicy) refresh(connection checks.Connection, typ string) {
	p.mu.Lock()
	route := p.routes[connection.ID]
	_, pending := route.pending[typ]
	if !pending || !route.enabled || route.provider != connection.Provider {
		p.mu.Unlock()
		return
	}
	delete(route.pending, typ)
	p.mu.Unlock()
	p.wake(route.key)
}

func (p *graphCheckPolicy) wake(key ingestConnectionKey) {
	if feed := p.ingest.watchFeed(); feed != nil {
		feed.upkeep.FindingsChanged(key.pluginID, key.connection)
	}
}
