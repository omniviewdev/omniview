package mcprelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The tool list of the relay follows the changes that its inputs tell, and nothing else (discovery.go). These tests send each signal that an input has and count what the relay then reads of the host: a
// discovery reads the states of the connections once, so the number of those reads is the number of discoveries.

// watchedConnections is the connections of the host as the relay watches them. It tells the subscribers when its inventory changed, as the resource controller does after it committed a change, and counts the reads of
// the states, which are the discoveries.
type watchedConnections struct {
	resource.Service
	mu             sync.Mutex
	listed         map[string][]sdktypes.Connection
	readiness      map[string]sdktypes.ConnectionStatusCode // by "plugin/connection"; a connection that is not in it is connected
	failure        error
	profileFailure error
	listeners      map[int]func()
	next           int
	reads          atomic.Int32
	// hook runs in each read of the states, before it answers.
	hook func()
	// actions are the connection and plugin actions that the plugins declare, and run.
	actions *hubFake
}

// Catalog says that the world declares no resource types. A relay that listens asks for them.
func (w *watchedConnections) Catalog(ctx context.Context, plugin string, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	return w.declared().Catalog(ctx, plugin, request)
}

// The actions of the plugins are the hub fake's. A world with none declares none.
func (w *watchedConnections) declared() *hubFake {
	if w.actions == nil {
		return &hubFake{}
	}
	return w.actions
}

func (w *watchedConnections) ObserveAgentActions(ctx context.Context, plugin string, route resourcev2.AccessRoute) ([]sdkaction.Descriptor, actions.ActionObservation, error) {
	return w.declared().ObserveAgentActions(ctx, plugin, route)
}

func (w *watchedConnections) ObserveActions(ctx context.Context, plugin string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, actions.ActionObservation, error) {
	return w.declared().ObserveActions(ctx, plugin, route, typ)
}

func (w *watchedConnections) ListTypeActions(ctx context.Context, plugin string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	return w.declared().ListTypeActions(ctx, plugin, route, typ)
}

func (w *watchedConnections) ObserveCatalog(ctx context.Context, plugin string, route resourcev2.AccessRoute) (resourcev2.Catalog, resource.Observation, error) {
	return w.declared().ObserveCatalog(ctx, plugin, route)
}

func (w *watchedConnections) Action(ctx context.Context, plugin string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	return w.declared().Action(ctx, plugin, request)
}

func (w *watchedConnections) ListConnectionIdentities(ctx context.Context) (map[string][]resource.ConnectionIdentity, error) {
	listed, err := w.ListAllConnections(ctx)
	if err != nil {
		return nil, err
	}
	return new(fakeConnections).identities(listed), nil
}

func (w *watchedConnections) ListAllConnections(context.Context) (map[string][]sdktypes.Connection, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.profileFailure != nil {
		return nil, w.profileFailure
	}
	all := make(map[string][]sdktypes.Connection, len(w.listed))
	for pluginID, connections := range w.listed {
		all[pluginID] = slices.Clone(connections)
	}
	return all, nil
}

// ListPlugins is the plugins that have connections and the plugins that declare actions.
func (w *watchedConnections) ListPlugins(ctx context.Context) ([]string, error) {
	declaring, err := w.declared().ListPlugins(ctx)
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	known := map[string]bool{}
	for id := range w.listed {
		known[id] = true
	}
	for _, id := range declaring {
		known[id] = true
	}
	return slices.Sorted(maps.Keys(known)), nil
}

func (w *watchedConnections) ListConnections(_ context.Context, pluginID string) ([]sdktypes.Connection, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.listed[pluginID]), nil
}

func (w *watchedConnections) GetConnection(_ context.Context, pluginID, id string) (sdktypes.Connection, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, connection := range w.listed[pluginID] {
		if connection.ID == id {
			return connection, nil
		}
	}
	return sdktypes.Connection{}, errors.New("connection not found")
}

func (w *watchedConnections) GetAllConnectionStates(context.Context) (map[string][]resource.ConnectionState, error) {
	w.reads.Add(1)
	if w.hook != nil {
		w.hook()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failure != nil {
		return nil, w.failure
	}
	states := make(map[string][]resource.ConnectionState, len(w.listed))
	for pluginID, connections := range w.listed {
		for _, connection := range connections {
			readiness, set := w.readiness[pluginID+"/"+connection.ID]
			if !set {
				readiness = sdktypes.ConnectionStatusConnected
			}
			states[pluginID] = append(states[pluginID], resource.ConnectionState{Connection: connection, Readiness: readiness})
		}
	}
	return states, nil
}

func (w *watchedConnections) OnInventoryChange(callback func()) func() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.next++
	id := w.next
	if w.listeners == nil {
		w.listeners = map[int]func(){}
	}
	w.listeners[id] = callback
	return func() {
		w.mu.Lock()
		delete(w.listeners, id)
		w.mu.Unlock()
	}
}

// tell is what the controller does after a change of its inventory is committed.
func (w *watchedConnections) tell() {
	w.mu.Lock()
	told := slices.Collect(maps.Values(w.listeners))
	w.mu.Unlock()
	for _, callback := range told {
		callback()
	}
}

// change edits the inventory and tells the subscribers.
func (w *watchedConnections) change(edit func(listed map[string][]sdktypes.Connection, readiness map[string]sdktypes.ConnectionStatusCode)) {
	w.mu.Lock()
	edit(w.listed, w.readiness)
	w.mu.Unlock()
	w.tell()
}

// fail makes the reads of the states fail, or end failing (nil). It tells nobody.
func (w *watchedConnections) fail(err error) {
	w.mu.Lock()
	w.failure = err
	w.mu.Unlock()
}

// borrowedGrant is the plugin manager as the relay sees it: the plugin flux may borrow the connection prod of kubernetes while the grant stands, and the relay is told when that changes.
type borrowedGrant struct {
	mu        sync.Mutex
	granted   bool
	listeners map[int]func()
	next      int
}

func (g *borrowedGrant) read(_ context.Context, consumer, owner string, _ bool) ([]sdktypes.Connection, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if consumer != "flux" || owner != "kubernetes" || !g.granted {
		return nil, errors.New("the grant is not held")
	}
	return []sdktypes.Connection{{ID: "prod", Name: "Production"}}, nil
}

func (g *borrowedGrant) subscribe(changed func()) func() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.next++
	id := g.next
	if g.listeners == nil {
		g.listeners = map[int]func(){}
	}
	g.listeners[id] = changed
	return func() {
		g.mu.Lock()
		delete(g.listeners, id)
		g.mu.Unlock()
	}
}

// set grants or withdraws the grant and tells the relay.
func (g *borrowedGrant) set(granted bool) {
	g.mu.Lock()
	g.granted = granted
	told := slices.Collect(maps.Values(g.listeners))
	g.mu.Unlock()
	for _, changed := range told {
		changed()
	}
}

// spyListing records what the relay adds to the list that sessions are given and what it removes, which is what the server tells the sessions of.
type spyListing struct {
	inner toolListing
	mu    sync.Mutex
	added []string
	gone  []string
}

func (s *spyListing) AddTool(tool *mcp.Tool, handler mcp.ToolHandler) {
	s.mu.Lock()
	s.added = append(s.added, tool.Name)
	s.mu.Unlock()
	s.inner.AddTool(tool, handler)
}

func (s *spyListing) RemoveTools(names ...string) {
	s.mu.Lock()
	s.gone = append(s.gone, names...)
	s.mu.Unlock()
	s.inner.RemoveTools(names...)
}

// told is the names of the tools added and removed since the spy was set, sorted.
func (s *spyListing) told() ([]string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	added, gone := slices.Clone(s.added), slices.Clone(s.gone)
	slices.Sort(added)
	slices.Sort(gone)
	return added, gone
}

// settle waits until no build of the catalog runs or is asked for, and the relay has published what the builds made.
func settle(r *Relay) {
	r.builder.Wait()
}

// discoveryFixture is a relay on a clock that moves when the test says so, over a world that the test changes and that tells the relay of each change.
//
// Policy: kubernetes has two connected connections, prod and test, and the action list_namespaces on connections. gamma has the action list and no connection. delta has the action list and one connection that is not
// connected. flux has the action peek on the connection prod that kubernetes lends it, which it may not borrow yet. The family offers nothing. Every tool is switched on.
type discoveryFixture struct {
	*harness
	clock       *fakeClock
	connections *watchedConnections
	grant       *borrowedGrant
	family      *fakeFamily
	actions     *hubFake
	// held runs when the relay asks the application for the ids it refuses, which it does after it read the host families and before it publishes what it read.
	held atomic.Pointer[func()]
}

func newDiscoveryFixture(t *testing.T) *discoveryFixture {
	t.Helper()
	declaring := &hubFake{declared: fixtureActions(), reply: fixtureReply}
	for _, id := range []string{"gamma", "delta"} {
		declaring.declared[id] = []sdkaction.Descriptor{pluginAction("list", sdkaction.ScopeConnection, "")}
	}
	declaring.declared["flux"] = []sdkaction.Descriptor{pluginAction("peek", sdkaction.ScopeConnection, "kubernetes")}
	f := &discoveryFixture{
		clock: newFakeClock(), grant: new(borrowedGrant), family: new(fakeFamily), actions: declaring,
		connections: &watchedConnections{
			actions: declaring,
			listed: map[string][]sdktypes.Connection{
				"kubernetes": {{ID: "prod", Name: "Production"}, {ID: "test", Name: "Test cluster"}},
				"delta":      {{ID: "d1", Name: "One"}},
			},
			readiness: map[string]sdktypes.ConnectionStatusCode{"delta/d1": sdktypes.ConnectionStatusDisconnected},
		},
	}
	f.harness = newHarnessWith(t, func(o *Options) {
		o.RefusedPluginIDs = func() ([]string, error) {
			if held := f.held.Load(); held != nil {
				(*held)()
			}
			return nil, nil
		}
		o.Clock = f.clock
		o.Connections = f.connections
		o.HostTools = []toolcatalog.HostTools{f.family}
		o.BorrowedConnections = f.grant.read
		o.BorrowedChanged = f.grant.subscribe
	})
	f.hub = f.actions
	for _, name := range []string{"beta_ping", "gamma_list", "delta_list", "flux_peek"} {
		require.NoError(t, f.service.SetToolOverride(f.settingsCtx, Scope{}, name, ToolOverride{Enabled: new(true)}))
	}
	// The person allowed flux's loan of kubernetes' prod under its owner, before the grant that lends it is held.
	allowBorrowedDirectly(t, f.relay, Scope{PluginID: "flux", OwnerID: "kubernetes", ConnectionID: "prod"})
	settle(f.relay)
	return f
}

// spy makes the relay add its tools to a spy, which then sees every addition and removal.
func (f *discoveryFixture) spy() *spyListing {
	f.relay.mu.Lock()
	defer f.relay.mu.Unlock()
	spy := &spyListing{inner: f.relay.listing}
	f.relay.listing = spy
	return spy
}

// pluginsChanged is what the host does after a plugin loaded, unloaded or declared other actions: it tells the relay that the inventory changed.
func (f *discoveryFixture) pluginsChanged() { f.connections.tell() }

// declare changes the actions of a plugin (none removes it) and tells the relay.
func (f *discoveryFixture) declare(pluginID string, list []sdkaction.Descriptor) {
	f.actions.mu.Lock()
	if list == nil {
		delete(f.actions.declared, pluginID)
	} else {
		f.actions.declared[pluginID] = list
	}
	f.actions.mu.Unlock()
	f.pluginsChanged()
}

// edit changes the actions of a plugin and tells the relay.
func (f *discoveryFixture) edit(pluginID string, edit func(list []sdkaction.Descriptor)) {
	f.actions.mu.Lock()
	list := slices.Clone(f.actions.declared[pluginID])
	edit(list)
	f.actions.declared[pluginID] = list
	f.actions.mu.Unlock()
	f.pluginsChanged()
}

// An idle relay with no client has only its HTTP listener. Check creators,
// not just the fake clock: time.NewTicker would bypass that clock entirely.
func relayWorkers(t require.TestingT) map[string]string {
	var dump bytes.Buffer
	require.NoError(t, pprof.Lookup("goroutine").WriteTo(&dump, 2))
	createdBy := "\ncreated by " + reflect.TypeFor[Relay]().PkgPath() + ".(*Relay)."
	workers := make(map[string]string)
	for stack := range strings.SplitSeq(dump.String(), "\n\n") {
		_, caller, ok := strings.Cut(stack, createdBy)
		if !ok || strings.HasPrefix(caller, "startListenerLocked ") {
			continue
		}
		id, _, _ := strings.Cut(stack, " [")
		workers[id] = caller
	}
	return workers
}

func TestAnIdleRelayDiscoversNothingInAnHour(t *testing.T) {
	before := relayWorkers(t)
	f := newDiscoveryFixture(t)
	require.NoError(t, f.relay.Start(t.Context()))
	t.Cleanup(func() { require.NoError(t, f.relay.ServiceShutdown()) })
	settle(f.relay)
	reads, lists := f.connections.reads.Load(), len(f.actions.observedRoutes())
	require.NotZero(t, reads, "the service reads the host once when it starts")

	for range 120 {
		f.clock.Advance(30 * time.Second)
	}
	settle(f.relay)

	require.Equal(t, reads, f.connections.reads.Load(), "no discovery ran while nothing changed")
	require.Len(t, f.actions.observedRoutes(), lists, "and no action of a plugin was read again")
	require.Zero(t, f.clock.Started(), "the relay armed no timer on its clock")
	require.Zero(t, f.clock.Armed())
	require.EventuallyWithT(t, func(check *assert.CollectT) {
		workers := relayWorkers(check)
		for id := range before {
			delete(workers, id)
		}
		require.Empty(check, workers, "the idle relay kept a background worker")
	}, time.Second, 10*time.Millisecond)
}

func TestEachInputOfDiscoveryWakesItOnceAndUpdatesTheList(t *testing.T) {
	describe := func() []sdkaction.Descriptor {
		return []sdkaction.Descriptor{pluginAction("ping", sdkaction.ScopePlugin, "")}
	}
	cases := []struct {
		name    string
		prepare func(f *discoveryFixture)
		change  func(f *discoveryFixture)
		tool    string
		listed  bool // whether the tool is listed after the change
	}{
		{name: "a plugin loads", tool: "beta_ping", listed: true, change: func(f *discoveryFixture) { f.declare("beta", describe()) }},
		{name: "a plugin unloads", tool: "alpha_ping", listed: false, change: func(f *discoveryFixture) { f.declare("alpha", nil) }},
		{name: "a host family offers its tools", tool: fakeEchoName, listed: true, change: func(f *discoveryFixture) { f.family.offer(true) }},
		{
			name: "a host family withdraws its tools", tool: fakeEchoName, listed: false,
			prepare: func(f *discoveryFixture) { f.family.offer(true) },
			change:  func(f *discoveryFixture) { f.family.offer(false) },
		},
		{name: "a connection is added", tool: "gamma_list", listed: true, change: func(f *discoveryFixture) {
			f.connections.change(func(listed map[string][]sdktypes.Connection, _ map[string]sdktypes.ConnectionStatusCode) {
				listed["gamma"] = []sdktypes.Connection{{ID: "c1", Name: "One"}}
			})
		}},
		{name: "a connection is removed", tool: "kubernetes_list_namespaces", listed: false, change: func(f *discoveryFixture) {
			f.connections.change(func(listed map[string][]sdktypes.Connection, _ map[string]sdktypes.ConnectionStatusCode) {
				delete(listed, "kubernetes")
			})
		}},
		{name: "a connection is stopped", tool: "kubernetes_list_namespaces", listed: false, change: func(f *discoveryFixture) {
			f.connections.change(func(_ map[string][]sdktypes.Connection, readiness map[string]sdktypes.ConnectionStatusCode) {
				readiness["kubernetes/prod"] = sdktypes.ConnectionStatusDisconnected
				readiness["kubernetes/test"] = sdktypes.ConnectionStatusDisconnected
			})
		}},
		{name: "a connection is lost to a failed health check", tool: "kubernetes_list_namespaces", listed: false, change: func(f *discoveryFixture) {
			f.connections.change(func(_ map[string][]sdktypes.Connection, readiness map[string]sdktypes.ConnectionStatusCode) {
				readiness["kubernetes/prod"] = sdktypes.ConnectionStatusFailed
				readiness["kubernetes/test"] = sdktypes.ConnectionStatusFailed
			})
		}},
		{name: "a connection is started", tool: "delta_list", listed: true, change: func(f *discoveryFixture) {
			f.connections.change(func(_ map[string][]sdktypes.Connection, readiness map[string]sdktypes.ConnectionStatusCode) {
				delete(readiness, "delta/d1")
			})
		}},
		{name: "a borrowed connection is granted", tool: "flux_peek", listed: true, change: func(f *discoveryFixture) { f.grant.set(true) }},
		{
			name: "a borrowed connection is withdrawn", tool: "flux_peek", listed: false,
			prepare: func(f *discoveryFixture) { f.grant.set(true) },
			change:  func(f *discoveryFixture) { f.grant.set(false) },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newDiscoveryFixture(t)
			session := f.connect(t, nil)
			if tc.prepare != nil {
				tc.prepare(f)
				settle(f.relay)
			}
			require.Equal(t, !tc.listed, slices.Contains(toolNames(t, session), tc.tool), "before the change the tool is the other way")
			reads := f.connections.reads.Load()

			tc.change(f)
			settle(f.relay)

			require.Equal(t, reads+1, f.connections.reads.Load(), "the change asked for one discovery")
			require.Equal(t, tc.listed, slices.Contains(toolNames(t, session), tc.tool), "and the list follows it")
			f.clock.Advance(time.Hour)
			settle(f.relay)
			require.Equal(t, reads+1, f.connections.reads.Load(), "and nothing asks for another")
		})
	}
}

func TestSettingsChangeTheListAtOnceAndReadNothing(t *testing.T) {
	f := newDiscoveryFixture(t)
	session := f.connect(t, nil)
	reads := f.connections.reads.Load()
	require.Contains(t, toolNames(t, session), "alpha_ping")

	require.NoError(t, f.service.SetToolOverride(f.settingsCtx, Scope{}, "alpha_ping", ToolOverride{Enabled: new(false)}))
	require.NotContains(t, toolNames(t, session), "alpha_ping", "a switch that is turned off takes the tool out of the list in the call that turns it off")
	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, "kubernetes", false))
	require.NotContains(t, toolNames(t, session), "kubernetes_list_namespaces")
	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, "kubernetes", true))
	require.Contains(t, toolNames(t, session), "kubernetes_list_namespaces")

	settle(f.relay)
	require.Equal(t, reads, f.connections.reads.Load(), "a change of the policy projects over the inventory and reads none of it")
}

func TestABurstOfEveryKindOfSignalCostsOneMoreDiscovery(t *testing.T) {
	f := newDiscoveryFixture(t)
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.connections.hook = func() {
		once.Do(func() {
			close(started)
			<-release
		})
	}
	reads := f.connections.reads.Load()

	f.connections.tell()
	<-started // the discovery that the first signal asked for is running, and holds the read of the states
	for range 20 {
		f.connections.tell()
		f.pluginsChanged()
		f.grant.set(false)
		f.family.offer(false)
	}
	close(release)
	settle(f.relay)

	require.Equal(t, reads+2, f.connections.reads.Load(), "the discovery that ran and one more, whatever the number of signals that came while it ran")
}

func TestAHiddenConnectionsChangeTellsNoSession(t *testing.T) {
	f := newDiscoveryFixture(t)
	require.NoError(t, f.service.SetConnectionAccess(f.settingsCtx, "kubernetes", "", "prod", actions.AccessBlocked))
	// test has a decision of its own, so that the rule of prod does not stand for it while prod is not listed.
	require.NoError(t, f.service.SetConnectionAccess(f.settingsCtx, "kubernetes", "", "test", actions.AccessAllowed))
	rediscover(f.relay)
	told := make(chan string, 16)
	session := f.connect(t, &mcp.ClientOptions{ToolListChangedHandler: func(_ context.Context, req *mcp.ToolListChangedRequest) {
		wire, err := json.Marshal(req.Params)
		if err != nil {
			wire = []byte(err.Error())
		}
		told <- string(wire)
	}})
	require.Contains(t, toolNames(t, session), "kubernetes_list_namespaces", "test, which the session may see, is connected")
	spy := f.spy()

	for _, change := range []func(listed map[string][]sdktypes.Connection, readiness map[string]sdktypes.ConnectionStatusCode){
		func(_ map[string][]sdktypes.Connection, readiness map[string]sdktypes.ConnectionStatusCode) {
			readiness["kubernetes/prod"] = sdktypes.ConnectionStatusDisconnected
		},
		func(_ map[string][]sdktypes.Connection, readiness map[string]sdktypes.ConnectionStatusCode) {
			delete(readiness, "kubernetes/prod")
		},
		func(listed map[string][]sdktypes.Connection, _ map[string]sdktypes.ConnectionStatusCode) {
			listed["kubernetes"] = slices.DeleteFunc(slices.Clone(listed["kubernetes"]), func(c sdktypes.Connection) bool { return c.ID == "prod" })
		},
		func(listed map[string][]sdktypes.Connection, _ map[string]sdktypes.ConnectionStatusCode) {
			listed["kubernetes"] = append(listed["kubernetes"], sdktypes.Connection{ID: "prod", Name: "Production"})
		},
	} {
		reads := f.connections.reads.Load()
		f.connections.change(change)
		settle(f.relay)
		require.Equal(t, reads+1, f.connections.reads.Load(), "the relay looked at the change")
	}
	added, gone := spy.told()
	require.Empty(t, added, "a connection that no session may see adds nothing to the list")
	require.Empty(t, gone, "and takes nothing from it")
	// The SDK debounces list notifications for 10 ms on the wall clock.
	// Keep the visible change below outside that window so it cannot mask one.
	select {
	case wire := <-told:
		t.Fatalf("hidden changes notified the session: %s", wire)
	case <-time.After(100 * time.Millisecond):
	}

	// The connection that the session may see changes the list, and is told.
	f.connections.change(func(_ map[string][]sdktypes.Connection, readiness map[string]sdktypes.ConnectionStatusCode) {
		readiness["kubernetes/test"] = sdktypes.ConnectionStatusDisconnected
	})
	settle(f.relay)
	_, gone = spy.told()
	require.Contains(t, gone, "kubernetes_list_namespaces")
	select {
	case wire := <-told:
		require.JSONEq(t, `{}`, wire, "the notification says that the list changed and carries nothing else")
	case <-time.After(eventTimeout):
		t.Fatal("the session was not told that the list changed")
	}
	require.NotContains(t, toolNames(t, session), "kubernetes_list_namespaces")
}

func TestAPluginThatReloadsWithTheSameToolsTellsNoSession(t *testing.T) {
	f := newDiscoveryFixture(t)
	session := f.connect(t, nil)
	spy := f.spy()

	f.pluginsChanged()
	settle(f.relay)
	added, gone := spy.told()
	require.Empty(t, added, "a plugin that started again with the same tools lists nothing new")
	require.Empty(t, gone)
	result, err := f.presenter.call(t.Context(), t, session, &mcp.CallToolParams{Name: "alpha_ping"}, true)
	require.NoError(t, err)
	require.False(t, result.IsError)
	require.Equal(t, encodedValue(t, pongValue()), result.StructuredContent, "the tool answers, bound to the plugin as it runs now")

	f.edit("alpha", func(list []sdkaction.Descriptor) { list[0].Description = "a new description" })
	settle(f.relay)
	added, gone = spy.told()
	require.Equal(t, []string{"alpha_ping"}, added, "a tool whose description changed is listed again")
	require.Empty(t, gone)
}

// What only the host uses of a tool changes, and what a client lists of it does not: no session is told, and the next call is asked with the new text.
func TestAChangeOfWhatOnlyTheHostUsesTellsNoSessionAndTheNextCallUsesIt(t *testing.T) {
	f := newDiscoveryFixture(t)
	require.NoError(t, f.service.SetToolOverride(f.settingsCtx, Scope{}, "kubernetes_delete_resource", ToolOverride{Enabled: new(true)}))
	require.NoError(t, f.service.ApplyPreset(f.settingsCtx, Scope{PluginID: "kubernetes", ConnectionID: "prod"}, actions.PresetAll))
	settle(f.relay)
	session := f.connect(t, nil)
	require.Contains(t, toolNames(t, session), "kubernetes_delete_resource")
	spy := f.spy()

	const replaced = "This deletes the selected resource and everything that depends on it."
	f.edit("kubernetes", func(list []sdkaction.Descriptor) {
		for i := range list {
			if list[i].ID == "delete_resource" {
				confirmation := *list[i].Confirmation
				confirmation.Message = replaced
				list[i].Confirmation = &confirmation
			}
		}
	})
	settle(f.relay)
	added, gone := spy.told()
	require.Empty(t, added, "the listing of the tool is what it was: no session is told")
	require.Empty(t, gone)

	done := asyncRelayTool(t.Context(), session, &mcp.CallToolParams{
		Name: "kubernetes_delete_resource", Arguments: map[string]any{"connection_id": "prod", "name": "cm"},
	})
	question := f.presenter.next(t)
	require.Equal(t, replaced, question.request.Message, "the person is asked with the confirmation the plugin declares now")
	question.decide <- false
	reply := receiveRelay(t, done)
	_, failed := toolText(t, reply.result, reply.err)
	require.True(t, failed)
	require.Zero(t, f.actions.callCount())
}

func TestARequestAfterTheTrustEndedReadsTheHostAgainOnce(t *testing.T) {
	f := newDiscoveryFixture(t)
	session := f.connect(t, nil)
	require.Contains(t, toolNames(t, session), "kubernetes_list_namespaces")
	reads := f.connections.reads.Load()

	// The host changes and tells the relay nothing: no signal reaches it.
	f.connections.mu.Lock()
	delete(f.connections.listed, "kubernetes")
	f.connections.mu.Unlock()

	// While the discovery is trusted no request asks for another, whatever the kind.
	f.clock.Advance(trustComplete - time.Nanosecond)
	require.Contains(t, toolNames(t, session), "kubernetes_list_namespaces", "the list is as the last discovery made it")
	result, err := f.presenter.call(t.Context(), t, session, &mcp.CallToolParams{Name: "alpha_ping"}, true)
	require.NoError(t, err)
	require.False(t, result.IsError)
	settle(f.relay)
	require.Equal(t, reads, f.connections.reads.Load())

	// The first request after that asks once, and the signal that was never sent is repaired; the next asks for nothing.
	f.clock.Advance(time.Nanosecond)
	_ = toolNames(t, session)
	_ = toolNames(t, session)
	settle(f.relay)
	require.Equal(t, reads+1, f.connections.reads.Load())
	require.NotContains(t, toolNames(t, session), "kubernetes_list_namespaces")
	settle(f.relay)
	require.Equal(t, reads+1, f.connections.reads.Load())
}

func TestDiscoveryNeverRetainsRemovedOrDeniedConnections(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failure  error
		profiles error
		remove   bool
	}{
		{name: "last profile removed", failure: context.DeadlineExceeded, remove: true},
		{name: "access revoked", failure: apperror.ForResource(resourcev2.NewError("FORBIDDEN", ""), "test")},
		{name: "authentication lost", failure: resourcev2.NewError("UNAUTHORIZED", "")},
		{name: "profiles denied", profiles: apperror.ForResource(resourcev2.NewError("FORBIDDEN", ""), "test")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDiscoveryFixture(t)
			session := f.connect(t, nil)
			require.Contains(t, toolNames(t, session), "kubernetes_list_namespaces")
			f.connections.mu.Lock()
			f.connections.failure = tc.failure
			f.connections.profileFailure = tc.profiles
			if tc.remove {
				delete(f.connections.listed, "kubernetes")
			}
			f.connections.mu.Unlock()
			f.connections.tell()
			settle(f.relay)
			names := toolNames(t, session)
			require.NotContains(t, names, "kubernetes_list_namespaces")
			if tc.remove || tc.profiles != nil {
				require.NotContains(t, names, "kubernetes_resource_discover")
			}
		})
	}
}

func TestDiscoveryRetainsOnlyStillConfiguredIDs(t *testing.T) {
	// One discovery whose read of the states times out, while the prod profile is deleted: the ids it keeps are the last read's.
	timeOutDeletingProd := func(f *discoveryFixture) {
		f.connections.fail(context.DeadlineExceeded)
		f.connections.change(func(listed map[string][]sdktypes.Connection, _ map[string]sdktypes.ConnectionStatusCode) {
			listed["kubernetes"] = listed["kubernetes"][1:]
		})
		settle(f.relay)
	}
	t.Run("a connection still configured keeps the tool listed", func(t *testing.T) {
		f := newDiscoveryFixture(t)
		session := f.connect(t, nil)
		timeOutDeletingProd(f)
		require.Contains(t, toolNames(t, session), "kubernetes_list_namespaces", "test is still configured")
	})
	t.Run("a deleted connection does not", func(t *testing.T) {
		f := newDiscoveryFixture(t)
		require.NoError(t, f.service.SetConnectionAccess(f.settingsCtx, "kubernetes", "", "test", actions.AccessBlocked))
		rediscover(f.relay)
		session := f.connect(t, nil)
		require.Contains(t, toolNames(t, session), "kubernetes_list_namespaces", "prod alone keeps the tool listed")
		timeOutDeletingProd(f)
		require.NotContains(t, toolNames(t, session), "kubernetes_list_namespaces", "the deleted prod profile cannot keep the tool listed")
	})
}

func TestDiscoveryCallRequiresTheRequestedReadyConnection(t *testing.T) {
	f := newDiscoveryFixture(t)
	session := f.connect(t, nil)
	require.Contains(t, toolNames(t, session), "kubernetes_list_namespaces")
	for _, state := range []sdktypes.ConnectionStatusCode{sdktypes.ConnectionStatusDisconnected, sdktypes.ConnectionStatusFailed} {
		// Miss the signal. The list still offers the tool, and its sibling is ready.
		f.connections.mu.Lock()
		f.connections.readiness["kubernetes/prod"] = state
		f.connections.mu.Unlock()
		text, failed := callText(t, session, "kubernetes_list_namespaces", map[string]any{"connection_id": "prod"})
		require.True(t, failed)
		require.Equal(t, `unknown connection "prod" for plugin kubernetes`, text)
	}
	require.Zero(t, f.actions.callCount())
	require.Empty(t, f.presenter.shown)
}

func TestDiscoveryRechecksConnectionAfterConsent(t *testing.T) {
	for _, change := range []string{"stopped", "removed"} {
		t.Run(change, func(t *testing.T) {
			f := newDiscoveryFixture(t)
			require.NoError(t, f.service.ApplyPreset(f.settingsCtx, Scope{PluginID: "kubernetes", ConnectionID: "prod"}, actions.PresetAll))
			session := f.connect(t, nil)
			done := asyncRelayTool(t.Context(), session, &mcp.CallToolParams{
				Name: "kubernetes_delete_resource", Arguments: map[string]any{"connection_id": "prod", "name": "cm"},
			})
			question := f.presenter.next(t)
			require.Equal(t, "prod", question.request.ConnectionID)
			f.connections.change(func(listed map[string][]sdktypes.Connection, readiness map[string]sdktypes.ConnectionStatusCode) {
				if change == "removed" {
					listed["kubernetes"] = listed["kubernetes"][1:]
				} else {
					readiness["kubernetes/prod"] = sdktypes.ConnectionStatusDisconnected
				}
			})
			settle(f.relay)
			question.decide <- true
			reply := receiveRelay(t, done)
			text, failed := toolText(t, reply.result, reply.err)
			require.True(t, failed)
			require.Equal(t, `unknown connection "prod" for plugin kubernetes`, text)
			require.Zero(t, f.actions.callCount())
		})
	}
}

func TestDiscoverySupersededHostSnapshotCannotRepublishHandlers(t *testing.T) {
	f := newDiscoveryFixture(t)
	f.family.offer(true)
	settle(f.relay)
	session := f.connect(t, nil)
	require.Contains(t, toolNames(t, session), fakeEchoName)

	// Hold discovery so that a subsequent pass cannot repair a stale callback.
	scanning, finish := make(chan struct{}), make(chan struct{})
	defer close(finish)
	var first sync.Once
	f.connections.hook = func() {
		first.Do(func() {
			close(scanning)
			<-finish
		})
	}
	f.connections.tell()
	<-scanning
	snapshot, release, applied := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var paused atomic.Bool
	hold := func() {
		if paused.CompareAndSwap(false, true) {
			close(snapshot)
			<-release
		}
	}
	f.held.Store(&hold)
	go func() {
		f.family.offer(true)
		close(applied)
	}()
	<-snapshot // the old callback already read the host family
	f.family.offer(false)
	close(release)
	<-applied
	require.NotContains(t, toolNames(t, session), fakeEchoName)
	f.relay.mu.Lock()
	_, callable := f.relay.hostCalls[fakeEchoName]
	f.relay.mu.Unlock()
	require.False(t, callable)
}

func TestAFailedReadKeepsTheListAndIsTrustedForLess(t *testing.T) {
	f := newDiscoveryFixture(t)
	session := f.connect(t, nil)
	require.Contains(t, toolNames(t, session), "kubernetes_list_namespaces")
	spy := f.spy()

	// A read that fails says nothing of the connections: the list is not emptied, and no session is told twice.
	f.connections.fail(errors.New("a plugin is stopping"))
	f.connections.tell()
	settle(f.relay)
	added, gone := spy.told()
	require.Empty(t, added)
	require.Empty(t, gone)
	reads := f.connections.reads.Load()

	// The discovery that failed is trusted for less: requests of either kind before trustPartial ask for nothing, and are answered from the list as published.
	require.Contains(t, toolNames(t, session), "kubernetes_list_namespaces", "the connections that the last discovery read still count")
	result, err := f.presenter.call(t.Context(), t, session, &mcp.CallToolParams{Name: "alpha_ping"}, true)
	require.NoError(t, err)
	require.False(t, result.IsError)
	settle(f.relay)
	require.Equal(t, reads, f.connections.reads.Load())
	// The first request after it asks, and the read fails again; the next asks for nothing.
	f.clock.Advance(trustPartial)
	_ = toolNames(t, session)
	settle(f.relay)
	require.Equal(t, reads+1, f.connections.reads.Load(), "the first request after the trust ended asked for a discovery")
	require.NotContains(t, toolNames(t, session), "kubernetes_list_namespaces", "a second failure must withdraw unverified readiness")
	settle(f.relay)
	require.Equal(t, reads+1, f.connections.reads.Load(), "and one discovery is asked for at most once in trustPartial")

	// The next request after trustPartial repairs the list once the host recovers.
	f.connections.fail(nil)
	f.clock.Advance(trustPartial)
	_ = toolNames(t, session)
	settle(f.relay)
	require.Equal(t, reads+2, f.connections.reads.Load())
	require.Contains(t, toolNames(t, session), "kubernetes_list_namespaces", "a successful read restores the tool")

	// The discovery read everything, so it is trusted for trustComplete: no request asks for a discovery before that.
	f.clock.Advance(trustComplete - time.Nanosecond)
	_ = toolNames(t, session)
	settle(f.relay)
	require.Equal(t, reads+2, f.connections.reads.Load())
}
