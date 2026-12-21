package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/tools"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

const (
	fixtureSkill      = "omniview://skills/fixture-plugin/crashloop"
	fixtureTemplate   = "omniview://skills/fixture-plugin/{name}"
	fixtureTool       = fixturePlugin + "_ping"
	neverInstructions = "omniview://plugins/never-existed/instructions"
	neverSkill        = "omniview://skills/never-existed/crashloop"
)

// agentView is everything that an agent holding the bearer can do while the relay's document is in one state: with the entries of
// fixture-plugin and with its tool, with the entries that no switch of fixture-plugin governs, and what the provider of the host's own
// entry is told of fixture-plugin, and of the keys, by the bound read that it gets.
type agentView struct {
	listsResource, listsTemplate, listsPrompt bool
	readsResource, readsTemplate              bool
	getsPrompt, completesPrompt, subscribes   bool
	listsTool, callsTool                      bool

	readsHost, getsHostPrompt, getsOtherPluginPrompt bool

	providerSees, providerPluginContent bool
	providerSharing                     ContextSharing
	providerSearchText                  bool
	// providerBoundaryAdmits says that the authority of the agent reached the boundary from inside the provider's read.
	providerBoundaryAdmits bool
}

// probe holds what the provider of the host's own entry was given by the last read of it.
type probe struct {
	mu          sync.Mutex
	call        BoundRead
	boundaryErr error
}

func (p *probe) record(ctx context.Context, f *subscriptionsFixture, call BoundRead) {
	_, err := invocation.NewBoundary(f.relay.authority).Admit(ctx, "resource.Get", invocation.Target{Provider: fixturePlugin, Connection: "c1"})
	p.mu.Lock()
	defer p.mu.Unlock()
	p.call, p.boundaryErr = call, err
}

// addFixturePluginTool gives fixture-plugin a tool of its own, which the switch of its content does not govern.
func addFixturePluginTool(t *testing.T, f *subscriptionsFixture) {
	t.Helper()
	f.tools.mu.Lock()
	f.tools.plugins[fixturePlugin] = tools.PluginTools{
		Meta:  config.PluginMeta{ID: fixturePlugin, Name: "Fixture"},
		Tools: []sdkaction.Descriptor{{ID: "ping", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)}},
	}
	f.tools.mu.Unlock()
	f.relay.toolsChanged()
	require.NoError(t, f.service.SetToolOverride(f.settingsCtx, Scope{}, fixtureTool, ToolOverride{Enabled: new(true)}))
}

// readsAsFound says whether a read of uri is served; a read that is not is told as the read of a URI that never existed.
func readsAsFound(t *testing.T, c *watchingClient, uri, never string) bool {
	t.Helper()
	_, err := c.ReadResource(t.Context(), readParams(uri))
	if err == nil {
		return true
	}
	_, neverErr := c.ReadResource(t.Context(), readParams(never))
	code, message, data := toldOf(t, err, uri)
	neverCode, neverMessage, neverData := toldOf(t, neverErr, never)
	require.Equal(t, []any{neverCode, neverMessage, neverData}, []any{code, message, data}, "content that is kept from an agent is told as content that does not exist: %s", uri)
	return false
}

func getsAsFound(t *testing.T, c *watchingClient, name string) bool {
	t.Helper()
	_, err := c.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: name, Arguments: map[string]string{"connection": "c1"}})
	if err == nil {
		return true
	}
	_, neverErr := c.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "never-existed_x"})
	require.EqualError(t, err, strings.ReplaceAll(neverErr.Error(), "never-existed_x", name))
	return false
}

func completesAsFound(t *testing.T, c *watchingClient, name string) bool {
	t.Helper()
	_, err := c.Complete(t.Context(), completePrompt(name, "connection", "c"))
	if err == nil {
		return true
	}
	_, neverErr := c.Complete(t.Context(), completePrompt("never-existed_x", "connection", "c"))
	require.EqualError(t, err, strings.ReplaceAll(neverErr.Error(), "never-existed_x", name))
	return false
}

func subscribesAsFound(t *testing.T, f *subscriptionsFixture, c *watchingClient, uri, never string) bool {
	t.Helper()
	err := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: uri})
	if err == nil {
		require.NoError(t, c.Unsubscribe(t.Context(), &mcp.UnsubscribeParams{URI: uri}))
		waitIdle(t, f.relay.subs)
		return true
	}
	neverErr := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: never})
	code, message, data := toldOf(t, err, uri)
	neverCode, neverMessage, neverData := toldOf(t, neverErr, never)
	require.Equal(t, []any{neverCode, neverMessage, neverData}, []any{code, message, data}, "a subscription that is kept from an agent is told as one of a URI that does not exist: %s", uri)
	return false
}

// observeAgent does with the relay everything that agentView names, as the agent, and reports what it could.
func observeAgent(t *testing.T, f *subscriptionsFixture, c *watchingClient, p *probe) agentView {
	t.Helper()
	var v agentView
	resources, err := c.ListResources(t.Context(), nil)
	require.NoError(t, err)
	v.listsResource = slices.Contains(uris(resources.Resources), fixtureInstructions)
	templates, err := c.ListResourceTemplates(t.Context(), nil)
	require.NoError(t, err)
	for _, template := range templates.ResourceTemplates {
		v.listsTemplate = v.listsTemplate || template.URITemplate == fixtureTemplate
	}
	prompts, err := c.ListPrompts(t.Context(), nil)
	require.NoError(t, err)
	v.listsPrompt = slices.Contains(promptNames(prompts.Prompts), fixturePrompt)

	v.readsResource = readsAsFound(t, c, fixtureInstructions, neverInstructions)
	v.readsTemplate = readsAsFound(t, c, fixtureSkill, neverSkill)
	v.getsPrompt = getsAsFound(t, c, fixturePrompt)
	v.completesPrompt = completesAsFound(t, c, fixturePrompt)
	v.subscribes = subscribesAsFound(t, f, c, fixtureInstructions, neverInstructions)

	v.listsTool = slices.Contains(toolNames(t, c.ClientSession), fixtureTool)
	if v.listsTool {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		result, callErr := f.presenter.call(ctx, t, c.ClientSession, &mcp.CallToolParams{Name: fixtureTool, Arguments: map[string]any{}}, true)
		v.callsTool = callErr == nil && !result.IsError
	}

	_, hostErr := c.ReadResource(t.Context(), readParams(fixtureContext))
	v.readsHost = hostErr == nil
	_, hostPromptErr := c.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "omniview_triage"})
	v.getsHostPrompt = hostPromptErr == nil
	_, otherErr := c.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "other-plugin_check"})
	v.getsOtherPluginPrompt = otherErr == nil

	p.mu.Lock()
	defer p.mu.Unlock()
	v.providerSees = p.call.Sees(fixturePlugin, "c1")
	v.providerPluginContent = p.call.PluginContent(fixturePlugin)
	v.providerSharing, v.providerSearchText = p.call.Sharing(), p.call.SearchText()
	v.providerBoundaryAdmits = p.boundaryErr == nil
	return v
}

// unauthenticatedReadStatus asks for a resource with no bearer at all.
func unauthenticatedReadStatus(t *testing.T, f *subscriptionsFixture, uri string) int {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"` + uri + `"}}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.url, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode
}

// step is a change that a person makes to the relay's settings, and how the relay answers it.
type step func(ctx context.Context, s *ServiceWrapper) error

func pluginSwitch(plugin string, on bool) step {
	return func(ctx context.Context, s *ServiceWrapper) error { return s.SetPluginEnabled(ctx, plugin, on) }
}

func contentSwitch(plugin string, on bool) step {
	return func(ctx context.Context, s *ServiceWrapper) error { return s.SetAgentContent(ctx, plugin, on) }
}

func sharingLevel(level ContextSharing) step {
	return func(ctx context.Context, s *ServiceWrapper) error { return s.SetContextSharing(ctx, level) }
}

func searchTextSwitch(include bool) step {
	return func(ctx context.Context, s *ServiceWrapper) error { return s.SetContextSearchText(ctx, include) }
}

// apply makes the changes, each of which the relay must accept.
func apply(ctx context.Context, t *testing.T, s *ServiceWrapper, changes ...step) {
	t.Helper()
	for _, change := range changes {
		require.NoError(t, change(ctx, s))
	}
}

// TestContextPolicyWhoMayReadWhat is the table of who may read what, one row for each state of the switches that a person has: the
// agent that holds the bearer, a request with none, and a session that was retired. The cells of the two rows that existed before the
// keys (a plugin that is on, a plugin that is off) were written from the relay as it was before them and have not changed: the other
// rows, and the two global keys, are held to them. Each row is run in every state of the two global keys, which the relay does not
// apply: the provider of what the person has open does, from the bound read that it is given.
func TestContextPolicyWhoMayReadWhat(t *testing.T) {
	pluginOn := agentView{
		listsResource: true, listsTemplate: true, listsPrompt: true, readsResource: true, readsTemplate: true,
		getsPrompt: true, completesPrompt: true, subscribes: true, listsTool: true, callsTool: true,
		readsHost: true, getsHostPrompt: true, getsOtherPluginPrompt: true,
		providerSees: true, providerPluginContent: true, providerBoundaryAdmits: false,
	}
	contentOff := agentView{
		listsResource: false, listsTemplate: false, listsPrompt: false, readsResource: false, readsTemplate: false,
		getsPrompt: false, completesPrompt: false, subscribes: false, listsTool: true, callsTool: true,
		readsHost: true, getsHostPrompt: true, getsOtherPluginPrompt: true,
		providerSees: true, providerPluginContent: false, providerBoundaryAdmits: false,
	}
	pluginOff := agentView{
		listsResource: false, listsTemplate: false, listsPrompt: false, readsResource: false, readsTemplate: false,
		getsPrompt: false, completesPrompt: false, subscribes: false, listsTool: false, callsTool: false,
		readsHost: true, getsHostPrompt: true, getsOtherPluginPrompt: true,
		providerSees: false, providerPluginContent: false, providerBoundaryAdmits: false,
	}
	otherContentOff := pluginOn
	otherContentOff.getsOtherPluginPrompt = false
	rows := []struct {
		name  string
		steps []step
		want  agentView
	}{
		{"the plugin is on, as it is by default", nil, pluginOn},
		{"the plugin is switched off", []step{pluginSwitch(fixturePlugin, false)}, pluginOff},
		{"the content is switched on", []step{contentSwitch(fixturePlugin, true)}, pluginOn},
		{"the content is switched off", []step{contentSwitch(fixturePlugin, false)}, contentOff},
		{"the plugin is off and its content is switched on", []step{pluginSwitch(fixturePlugin, false), contentSwitch(fixturePlugin, true)}, pluginOff},
		{"the plugin is off and its content is switched off", []step{pluginSwitch(fixturePlugin, false), contentSwitch(fixturePlugin, false)}, pluginOff},
		{"the content is off and the plugin goes off and on again", []step{
			contentSwitch(fixturePlugin, false), pluginSwitch(fixturePlugin, false), pluginSwitch(fixturePlugin, true),
		}, contentOff},
		{"the content is turned on while the plugin is off, and the plugin goes on", []step{
			contentSwitch(fixturePlugin, false), pluginSwitch(fixturePlugin, false), contentSwitch(fixturePlugin, true), pluginSwitch(fixturePlugin, true),
		}, pluginOn},
		{"the content of another plugin is switched off", []step{contentSwitch(otherPlugin, false)}, otherContentOff},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			f := newSubscriptionsFixture(t)
			addFixturePluginTool(t, f)
			p := new(probe)
			f.watched.read = func(ctx context.Context, call BoundRead, uri string) (agentout.Result, error) {
				if uri == fixtureContext {
					p.record(ctx, f, call)
				}
				return agentout.Result{Text: "content of " + uri, Structured: nil}, nil
			}
			c := f.connectWatching(t, "")
			apply(f.settingsCtx, t, f.service, row.steps...)
			for _, sharing := range sharingOrder() {
				for _, searchText := range []bool{false, true} {
					apply(f.settingsCtx, t, f.service, sharingLevel(sharing), searchTextSwitch(searchText))
					want := row.want
					want.providerSharing, want.providerSearchText = sharing, searchText
					require.Equal(t, want, observeAgent(t, f, c, p), "the agent that holds the bearer, with sharing %s and search text %t", sharing, searchText)
				}
			}

			// Presets name tools. They do not govern what an agent reads of resources and prompts.
			require.NoError(t, f.service.ApplyPreset(f.settingsCtx, Scope{}, PresetNone))
			want := row.want
			want.listsTool, want.callsTool = false, false
			want.providerSharing, want.providerSearchText = SharingSelection, true
			require.Equal(t, want, observeAgent(t, f, c, p), "with no tool enabled by a preset")

			reads, gets := f.watched.reads.Load(), f.prompts.gets.Load()
			for _, uri := range []string{fixtureContext, fixtureInstructions} {
				require.Equal(t, http.StatusUnauthorized, unauthenticatedReadStatus(t, f, uri), "a request with no bearer: %s", uri)
			}
			require.Equal(t, reads, f.watched.reads.Load())
			require.Equal(t, gets, f.prompts.gets.Load())

			f.relay.authority.Retire()
			_, err := c.ReadResource(t.Context(), readParams(fixtureContext))
			require.ErrorContains(t, err, readExpiredSentence, "a session that was retired reads nothing")
			_, err = c.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "omniview_triage"})
			require.ErrorContains(t, err, readExpiredSentence)
			_, err = c.Complete(t.Context(), completePrompt(fixturePrompt, "connection", "c"))
			require.Error(t, err)
			require.Error(t, c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fixtureContext}))
			require.Equal(t, reads, f.watched.reads.Load())
		})
	}
}

func TestContextPolicyDefaults(t *testing.T) {
	cfg := DefaultConfig("tok")
	require.Equal(t, ContextPolicy{Sharing: SharingPage, SearchText: false}, cfg.Context, "the page is shared and search text is not")
	require.NotNil(t, cfg.AgentContent)
	require.Empty(t, cfg.AgentContent)
	require.NoError(t, cfg.Validate())
	require.True(t, cfg.contentOn(fixturePlugin), "the content of a plugin is on until a person switches it off")
	require.True(t, cfg.agentContentOn(fixturePlugin))
	require.Empty(t, cfg.agentContentOff())

	_, service, _ := keysRelay(t)
	view := service.GetConfig()
	require.Equal(t, SharingPage, view.ContextSharing)
	require.False(t, view.ContextSearchText)
	require.Empty(t, view.AgentContentOff)
	wire, err := json.Marshal(view)
	require.NoError(t, err)
	require.Contains(t, string(wire), `"agentContentOff":[]`, "a page reads an empty list, not null")
}

// TestContextPolicyADocumentFromBeforeTheKeysTakesTheirDefaults loads a saved document with neither key, as an older relay saved it. The
// defaults are the ones of a new document, and the next save carries the keys in the plain shape that the document holds them in.
func TestContextPolicyADocumentFromBeforeTheKeysTakesTheirDefaults(t *testing.T) {
	const older = `{"enabled":true,"port":9590,"token":"older-token","blockConnectionsByDefault":false,` +
		`"global":{"preset":"read-only","toolOverrides":{}},"pluginEnabled":{"off-plugin":false},"userPresets":{},"connections":{}}`
	store := &memoryStore{data: []byte(older)}
	relay := New(Options{Log: logging.NewNop(), Store: store, Tools: &fakeTools{}, Connections: &fakeConnections{}, Version: "test"})
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
	require.NoError(t, relay.loadConfig())
	cfg := relaySettingsConfig(relay)
	require.Equal(t, ContextPolicy{Sharing: SharingPage, SearchText: false}, cfg.Context)
	require.NotNil(t, cfg.AgentContent)
	require.True(t, cfg.contentOn(fixturePlugin))
	require.False(t, cfg.contentOn("off-plugin"), "a plugin that was switched off before the keys still shows nothing")

	service, ctx := testSettingsService(t, relay)
	view := service.GetConfig()
	require.Equal(t, SharingPage, view.ContextSharing)
	require.False(t, view.ContextSearchText)
	require.Empty(t, view.AgentContentOff)

	apply(ctx, t, service, sharingLevel(SharingOff), contentSwitch(fixturePlugin, false))
	var saved map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(store.data, &saved))
	require.JSONEq(t, `{"sharing":"off","searchText":false}`, string(saved["context"]))
	require.JSONEq(t, `{"fixture-plugin":false}`, string(saved["agentContent"]))
	require.JSONEq(t, `{"off-plugin":false}`, string(saved["pluginEnabled"]), "what was saved before the keys is kept")
}

func TestContextPolicyValidateRefusesWhatIsNotALevel(t *testing.T) {
	for _, level := range sharingOrder() {
		cfg := DefaultConfig("tok")
		cfg.Context.Sharing = level
		require.NoError(t, cfg.Validate(), string(level))
	}
	for _, level := range []ContextSharing{"", "Page", "all", "selection ", "none"} {
		cfg := DefaultConfig("tok")
		cfg.Context.Sharing = level
		require.ErrorContains(t, cfg.Validate(), "context sharing", string(level))
	}
}

func TestContextPolicyCloneKeepsWhatAFailedChangeMustNotTouch(t *testing.T) {
	cfg := DefaultConfig("tok")
	cfg.AgentContent["kept"] = false
	next := cfg.clone()
	next.AgentContent["added"] = false
	delete(next.AgentContent, "kept")
	next.Context.Sharing, next.Context.SearchText = SharingOff, true
	require.Equal(t, map[string]bool{"kept": false}, cfg.AgentContent)
	require.Equal(t, ContextPolicy{Sharing: SharingPage, SearchText: false}, cfg.Context)

	var empty Config
	require.Empty(t, empty.clone().Context.Sharing, "a copy makes no level: only a document that does not have the key takes the default")
}

func TestContextPolicyWhatWidens(t *testing.T) {
	levels := map[[2]ContextSharing]bool{
		{SharingOff, SharingOff}: false, {SharingOff, SharingPage}: true, {SharingOff, SharingSelection}: true,
		{SharingPage, SharingOff}: false, {SharingPage, SharingPage}: false, {SharingPage, SharingSelection}: true,
		{SharingSelection, SharingOff}: false, {SharingSelection, SharingPage}: false, {SharingSelection, SharingSelection}: false,
	}
	for change, widens := range levels {
		require.Equal(t, widens, sharingWidens(change[0], change[1]), "%s to %s", change[0], change[1])
	}

	// The switch of a plugin and the switch of its content make four states, and a change from each to each is sixteen, the ones that change
	// nothing included. A change widens what the person said when it takes a denial of the content off: the stored switch goes from off
	// to on, whatever the plugin's own switch says, because the person may switch the plugin on later and the content that they
	// denied would come with it. (A plugin that goes from off to on is the question of switching it on.) The rows are written out,
	// and not worked out from the rule.
	type state [2]bool // the plugin's switch, the content's switch
	off, on := false, true
	rows := []struct {
		before, after state
		widens        bool
	}{
		{state{off, off}, state{off, off}, false},
		{state{off, off}, state{off, on}, true}, // The denial comes off while the plugin is off.
		{state{off, off}, state{on, off}, false},
		{state{off, off}, state{on, on}, true}, // Both come on.
		{state{off, on}, state{off, off}, false},
		{state{off, on}, state{off, on}, false},
		{state{off, on}, state{on, off}, false}, // The plugin comes on and the content goes off.
		{state{off, on}, state{on, on}, false},  // The plugin comes on: its question, not the content's.
		{state{on, off}, state{off, off}, false},
		{state{on, off}, state{off, on}, true}, // The plugin goes off and the denial comes off.
		{state{on, off}, state{on, off}, false},
		{state{on, off}, state{on, on}, true},
		{state{on, on}, state{off, off}, false},
		{state{on, on}, state{off, on}, false},
		{state{on, on}, state{on, off}, false},
		{state{on, on}, state{on, on}, false},
	}
	require.Len(t, rows, 16)
	seen := map[[2]state]bool{}
	config := func(s state) *Config {
		cfg := DefaultConfig("tok")
		cfg.PluginEnabled[fixturePlugin] = s[0]
		cfg.setAgentContent(fixturePlugin, s[1])
		return &cfg
	}
	for _, c := range rows {
		seen[[2]state{c.before, c.after}] = true
		name := fmt.Sprintf("plugin %t content %t to plugin %t content %t", c.before[0], c.before[1], c.after[0], c.after[1])
		require.Equal(t, c.widens, contentWidens(config(c.before), config(c.after), fixturePlugin), name)
		require.False(t, contentWidens(config(c.before), config(c.after), otherPlugin), "the content of another plugin does not change: %s", name)
	}
	require.Len(t, seen, 16, "every change from a state to a state is there once")
}

// keyState is what the three keys, and the switch of the plugin they are tried on, say.
type keyState struct {
	sharing    ContextSharing
	searchText bool
	contentOff []string
	pluginOn   bool
	// responseBytes is the size of a reply that the document holds.
	responseBytes int
}

func keyStateOf(r *Relay) keyState {
	cfg := relaySettingsConfig(r)
	return keyState{sharing: cfg.Context.Sharing, searchText: cfg.Context.SearchText, contentOff: cfg.agentContentOff(), pluginOn: cfg.PluginOn(fixturePlugin),
		responseBytes: cfg.Response.Bytes}
}

// keysRelay is a relay with its settings window and no listener. The person who is asked approves.
func keysRelay(t *testing.T) (*Relay, *ServiceWrapper, context.Context) {
	t.Helper()
	return keysRelayOver(t, "", nil)
}

// keysRelayOver is keysRelay over a saved document ("": none), logging to logs (nil: nowhere). If it is enabled it listens on a port that
// the system chooses.
func keysRelayOver(t *testing.T, saved string, logs *logtest.RecordingSink) (*Relay, *ServiceWrapper, context.Context) {
	t.Helper()
	store := &memoryStore{}
	if saved != "" {
		store.data = []byte(saved)
	}
	return keysRelayWith(t, store, logs)
}

// countingStore is a store that counts what is written to it.
type countingStore struct {
	*memoryStore
	saves atomic.Int32
}

func (s *countingStore) SaveMCPRelayConfig(cfg any) error {
	s.saves.Add(1)
	return s.memoryStore.SaveMCPRelayConfig(cfg)
}

// keysRelayWith is keysRelayOver with the store that the relay keeps its document in.
func keysRelayWith(t *testing.T, store ConfigStore, logs *logtest.RecordingSink) (*Relay, *ServiceWrapper, context.Context) {
	t.Helper()
	log := logging.NewNop()
	if logs != nil {
		log = logging.New(logging.Config{Backend: logging.NewSinkBackend(logs), Level: logging.NewLevelController(logging.LevelDebug)})
	}
	relay := New(Options{
		Log: log, Store: store, Tools: &fakeTools{}, Connections: &fakeConnections{}, Version: "test",
		Broker: actions.NewBroker(withSettingsApproval(nil)),
	})
	relay.listenAddr = "127.0.0.1:0"
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
	require.NoError(t, relay.loadConfig())
	service, ctx := testSettingsService(t, relay)
	return relay, service, ctx
}

// askedBroker is a broker whose person answers, and that keeps every question it was asked.
type askedBroker struct {
	mu     sync.Mutex
	asked  []access.Confirmation
	answer bool
}

func (b *askedBroker) broker() *actions.Broker {
	return actions.NewBroker(settingsApproverFunc(func(_ context.Context, req access.Confirmation) (bool, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.asked = append(b.asked, req)
		return b.answer, nil
	}))
}

func (b *askedBroker) questions() []access.Confirmation {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.asked)
}

// question is what the person is asked for a raise: the operation that names the question, and what it says of the key and both values.
type question struct {
	operation string
	details   map[string]string
}

func sharingQuestion(before, after ContextSharing) *question {
	return &question{"context-sharing", map[string]string{"scope": "Context sharing level", "before": string(before), "after": string(after)}}
}

// TestContextPolicyRaisingAKeyAsksAndLoweringAppliesAtOnce is the matrix of the three keys: each, in each direction, and for the
// content of a plugin that is on and one that is off. A raise asks the person in the native window, with the key and both values in the
// question; with no one to ask it is refused and the document is as it was; a lowering, and a change that shows an agent nothing more,
// apply at once and ask no one.
func TestContextPolicyRaisingAKeyAsksAndLoweringAppliesAtOnce(t *testing.T) {
	standard := keyState{sharing: SharingPage, searchText: false, contentOff: []string{}, pluginOn: true, responseBytes: agentout.DefaultResponseBytes}
	with := func(change func(*keyState)) keyState {
		next := standard
		next.contentOff = slices.Clone(standard.contentOff)
		change(&next)
		return next
	}
	sharingOf := func(level ContextSharing) keyState { return with(func(s *keyState) { s.sharing = level }) }
	searched := with(func(s *keyState) { s.searchText = true })
	sizeOf := func(n int) keyState { return with(func(s *keyState) { s.responseBytes = n }) }
	sizeQuestion := func(before, after int) *question {
		return &question{"response-bytes", map[string]string{"scope": "Reply size in bytes", "before": strconv.Itoa(before), "after": strconv.Itoa(after)}}
	}
	contentOffState := with(func(s *keyState) { s.contentOff = []string{fixturePlugin} })
	pluginOffState := with(func(s *keyState) { s.pluginOn = false })
	pluginOffContentOff := with(func(s *keyState) { s.pluginOn, s.contentOff = false, []string{fixturePlugin} })
	searchQuestion := &question{"context-search-text", map[string]string{"scope": "Include search text", "before": "off", "after": "on"}}
	contentQuestion := &question{"agent-content", map[string]string{"scope": "Agent content of the plugin", "before": "off", "after": "on", "plugin": fixturePlugin}}
	pluginQuestion := &question{"plugin", map[string]string{"plugin": fixturePlugin, "agent content": "on"}}
	cases := []struct {
		name    string
		prepare []step
		change  step
		asks    *question // nil: applies at once
		before  keyState
		after   keyState
	}{
		{"raise sharing from page to selection", nil, sharingLevel(SharingSelection), sharingQuestion(SharingPage, SharingSelection), standard, sharingOf(SharingSelection)},
		{"raise sharing from off to page", []step{sharingLevel(SharingOff)}, sharingLevel(SharingPage), sharingQuestion(SharingOff, SharingPage), sharingOf(SharingOff), standard},
		{"raise sharing from off to selection", []step{sharingLevel(SharingOff)}, sharingLevel(SharingSelection), sharingQuestion(SharingOff, SharingSelection), sharingOf(SharingOff), sharingOf(SharingSelection)},
		{"lower sharing from selection to page", []step{sharingLevel(SharingSelection)}, sharingLevel(SharingPage), nil, sharingOf(SharingSelection), standard},
		{"lower sharing from page to off", nil, sharingLevel(SharingOff), nil, standard, sharingOf(SharingOff)},
		{"lower sharing from selection to off", []step{sharingLevel(SharingSelection)}, sharingLevel(SharingOff), nil, sharingOf(SharingSelection), sharingOf(SharingOff)},
		{"keep sharing as it is", nil, sharingLevel(SharingPage), nil, standard, standard},
		{"raise the size of a reply to the most", nil, responseBytes(agentout.MaxResponseBytes), sizeQuestion(agentout.DefaultResponseBytes, agentout.MaxResponseBytes),
			standard, sizeOf(agentout.MaxResponseBytes)},
		{"raise the size of a reply after a lowering", []step{responseBytes(agentout.MinPersonBytes)}, responseBytes(agentout.DefaultResponseBytes),
			sizeQuestion(agentout.MinPersonBytes, agentout.DefaultResponseBytes), sizeOf(agentout.MinPersonBytes), standard},
		{"lower the size of a reply", nil, responseBytes(agentout.MinPersonBytes), nil, standard, sizeOf(agentout.MinPersonBytes)},
		{"keep the size of a reply", nil, responseBytes(agentout.DefaultResponseBytes), nil, standard, standard},
		{"include search text", nil, searchTextSwitch(true), searchQuestion, standard, searched},
		{"leave search text out", []step{searchTextSwitch(true)}, searchTextSwitch(false), nil, searched, standard},
		{"include search text that is included", []step{searchTextSwitch(true)}, searchTextSwitch(true), nil, searched, searched},
		{"leave out search text that is left out", nil, searchTextSwitch(false), nil, standard, standard},
		{"turn on the content of a plugin that is on", []step{contentSwitch(fixturePlugin, false)}, contentSwitch(fixturePlugin, true), contentQuestion, contentOffState, standard},
		{"turn off the content of a plugin that is on", nil, contentSwitch(fixturePlugin, false), nil, standard, contentOffState},
		{"turn on content that is on", nil, contentSwitch(fixturePlugin, true), nil, standard, standard},
		{"turn off content that is off", []step{contentSwitch(fixturePlugin, false)}, contentSwitch(fixturePlugin, false), nil, contentOffState, contentOffState},
		{"turn on the content of a plugin that is off", []step{contentSwitch(fixturePlugin, false), pluginSwitch(fixturePlugin, false)}, contentSwitch(fixturePlugin, true), contentQuestion,
			pluginOffContentOff, pluginOffState},
		{"turn off the content of a plugin that is off", []step{pluginSwitch(fixturePlugin, false)}, contentSwitch(fixturePlugin, false), nil, pluginOffState, pluginOffContentOff},
		{"switch on a plugin, which lets its content through", []step{pluginSwitch(fixturePlugin, false)}, pluginSwitch(fixturePlugin, true), pluginQuestion, pluginOffState, standard},
	}
	for _, c := range cases {
		prepared := func(t *testing.T) (*Relay, *ServiceWrapper, context.Context) {
			t.Helper()
			relay, service, ctx := keysRelay(t)
			apply(ctx, t, service, c.prepare...)
			require.Equal(t, c.before, keyStateOf(relay), "the state the change starts from")
			return relay, service, ctx
		}
		t.Run(c.name+"/the person approves", func(t *testing.T) {
			relay, service, ctx := prepared(t)
			person := &askedBroker{answer: true}
			relay.broker = person.broker()
			apply(ctx, t, service, c.change)
			require.Equal(t, c.after, keyStateOf(relay))
			asked := person.questions()
			if c.asks == nil {
				require.Empty(t, asked, "a change that shows an agent nothing more asks no one")
				return
			}
			require.Len(t, asked, 1)
			require.Equal(t, "settings", asked[0].Stage)
			require.Equal(t, settingsConfirmationPrefix+c.asks.operation, asked[0].MCPName)
			require.Equal(t, string(invocation.KindWindow), asked[0].Kind, "the question is put to the window of the person who changes the key")
			encoded, err := json.Marshal(c.asks.details)
			require.NoError(t, err)
			require.JSONEq(t, string(encoded), asked[0].ArgumentsJSON)
			if c.asks.operation == "plugin" {
				require.Contains(t, asked[0].Message, "agent content", "switching a plugin on lets its content through, and says so")
			}
		})
		t.Run(c.name+"/there is no one to ask", func(t *testing.T) {
			relay, service, ctx := prepared(t)
			relay.broker = nil
			err := c.change(ctx, service)
			if c.asks == nil {
				require.NoError(t, err)
				require.Equal(t, c.after, keyStateOf(relay))
				return
			}
			require.ErrorContains(t, err, "approval unavailable")
			require.Equal(t, c.before, keyStateOf(relay), "a raise that cannot be approved changes nothing")
		})
		if c.asks == nil {
			continue
		}
		t.Run(c.name+"/the person refuses", func(t *testing.T) {
			relay, service, ctx := prepared(t)
			person := &askedBroker{answer: false}
			relay.broker = person.broker()
			require.ErrorContains(t, c.change(ctx, service), "approval denied")
			require.Equal(t, c.before, keyStateOf(relay))
		})
	}
}

// TestContextPolicyARaiseThatIsStaleWhenItIsAnsweredIsRefused is the existing pattern of the settings approval for each raise: the
// document moved while the person was asked, so the answer is for a document that is gone.
func TestContextPolicyARaiseThatIsStaleWhenItIsAnsweredIsRefused(t *testing.T) {
	for _, c := range []struct {
		name      string
		operation string
		prepare   []step
		raise     step
		// between is the change that the document moves on with while the person is asked: nil is a change of another key.
		between step
		// bytes is the size of a reply that the document holds in the end, when between changed it.
		bytes int
	}{
		{"sharing", "context-sharing", []step{sharingLevel(SharingOff)}, sharingLevel(SharingSelection), nil, 0},
		{"search text", "context-search-text", nil, searchTextSwitch(true), nil, 0},
		{"response size", "response-bytes", nil, responseBytes(65536), nil, 0},
		{"response size, lowered meanwhile", "response-bytes", nil, responseBytes(65536), responseBytes(agentout.MinPersonBytes), agentout.MinPersonBytes},
		{"agent content", "agent-content", []step{contentSwitch(fixturePlugin, false)}, contentSwitch(fixturePlugin, true), nil, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			relay, service, ctx := keysRelay(t)
			apply(ctx, t, service, c.prepare...)
			before := keyStateOf(relay)
			started, revoked := blockSettingsApproval(relay)
			result := make(chan error, 1)
			go func() { result <- c.raise(ctx, service) }()
			require.Equal(t, settingsConfirmationPrefix+c.operation, awaitSettingsEvent(t, started).MCPName)

			if c.between == nil {
				require.NoError(t, service.SetBlockConnectionsByDefault(ctx, true)) // The document moves on while the person is asked.
			} else {
				require.NoError(t, c.between(ctx, service))
			}
			require.ErrorIs(t, awaitSettingsEvent(t, result), errSettingsStale)
			awaitSettingsEvent(t, revoked)
			want := before
			if c.bytes != 0 {
				want.responseBytes = c.bytes
			}
			require.Equal(t, want, keyStateOf(relay), "the raise was not applied")
		})
	}
}

func TestContextPolicyConfigViewReportsTheKeys(t *testing.T) {
	_, service, ctx := keysRelay(t)
	apply(ctx, t, service, contentSwitch("zeta-plugin", false), contentSwitch("alpha-plugin", false), contentSwitch("mid-plugin", false),
		pluginSwitch("mid-plugin", false), sharingLevel(SharingSelection), searchTextSwitch(true))
	view := service.GetConfig()
	require.Equal(t, SharingSelection, view.ContextSharing)
	require.True(t, view.ContextSearchText)
	require.Equal(t, []string{"alpha-plugin", "mid-plugin", "zeta-plugin"}, view.AgentContentOff, "sorted, and the key as stored whatever the plugin's own switch says")

	apply(ctx, t, service, pluginSwitch("mid-plugin", true), contentSwitch("mid-plugin", true), contentSwitch("never-switched", true), sharingLevel(SharingOff))
	view = service.GetConfig()
	require.Equal(t, SharingOff, view.ContextSharing)
	require.Equal(t, []string{"alpha-plugin", "zeta-plugin"}, view.AgentContentOff)
	require.Error(t, service.SetAgentContent(ctx, "", false), "a switch of no plugin is refused")
	require.Error(t, service.SetContextSharing(ctx, "everything"), "a level that is not one is refused")
	require.Equal(t, SharingOff, service.GetConfig().ContextSharing)
}

func TestContextPolicyABoundReadHoldsTheKeysItWasAdmittedUnder(t *testing.T) {
	a, cfg, _, ctx := authorityFixture(t)
	bound, call, err := a.BindRead(ctx, ResourcesRead, string(AreaContext), "", nil)
	require.NoError(t, err)
	require.Equal(t, SharingPage, call.Sharing())
	require.False(t, call.SearchText())
	require.True(t, call.PluginContent("plugin"))

	cfg.Context = ContextPolicy{Sharing: SharingSelection, SearchText: true}
	cfg.setAgentContent("plugin", false)
	a.UpdatePolicy(cfg)
	require.Equal(t, SharingPage, call.Sharing(), "a read answers as it was admitted; the update cancels it instead")
	require.False(t, call.SearchText())
	require.True(t, call.PluginContent("plugin"))
	require.Error(t, bound.Err())
	require.ErrorIs(t, a.EndRead(bound, nil), errResultRetired)

	_, later, err := a.BindRead(ctx, ResourcesRead, string(AreaContext), "", nil)
	require.NoError(t, err)
	require.Equal(t, SharingSelection, later.Sharing())
	require.True(t, later.SearchText())
	require.False(t, later.PluginContent("plugin"), "the content of the plugin is switched off")
	require.True(t, later.Sees("plugin", "c1"), "the switch of the content is no rule for naming a connection")
	require.True(t, later.PluginContent("other"), "and the content of another plugin is on")
	require.True(t, later.PluginContent(""), "and the host's own has no plugin to switch off")
	_, _, err = a.BindRead(ctx, ResourcesRead, string(AreaPlugins), "plugin", nil)
	require.ErrorIs(t, err, ErrNotFound)
	_, _, err = a.BindRead(ctx, ResourcesRead, string(AreaPlugins), "", nil, "plugin")
	require.ErrorIs(t, err, ErrNotFound, "a read that can touch the content of that plugin is not admitted either")

	var zero BoundRead
	require.Equal(t, SharingOff, zero.Sharing(), "a read that the relay did not bind shows nothing of what is open")
	require.False(t, zero.SearchText())
}

func TestContextPolicyAReadAfterTheContentWasSwitchedOffBeforeTheListsCatchUpIsNotFound(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)
	cfg := f.relay.authority.cfg.clone()
	cfg.AgentContent[fixturePlugin] = false
	// The authority has the new document and the server still holds the resource: the window a read can fall in.
	f.relay.authority.UpdatePolicy(cfg)
	f.audited()
	reads := f.resources.reads.Load()
	_, err := session.ReadResource(t.Context(), readParams(fixtureInstructions))
	code, message, _ := toldOf(t, err, fixtureInstructions)
	require.EqualValues(t, jsonrpc.CodeInvalidParams, code)
	require.Equal(t, "Resource not found", message)
	require.Equal(t, reads, f.resources.reads.Load())
	events := f.audited()
	require.Equal(t, []string{auditRefused}, outcomesOf(events))
	require.Equal(t, fixturePlugin, events[0].PluginID)
}

// TestContextPolicyALoweredKeyCancelsAReadAnsweredUnderIt: a person who lowers a key does not wait for the replies that are in flight to
// be made under the old one. The provider's context is cancelled and its answer is dropped, and what its bound read says is still what
// it said when the read was admitted.
func TestContextPolicyALoweredKeyCancelsAReadAnsweredUnderIt(t *testing.T) {
	type keys struct {
		sharing    ContextSharing
		searchText bool
	}
	for _, c := range []struct {
		name    string
		uri     string
		prepare []step
		lower   step
	}{
		{"sharing", fixtureContext, nil, sharingLevel(SharingOff)},
		{"search text", fixtureContext, []step{searchTextSwitch(true)}, searchTextSwitch(false)},
		{"agent content", fixtureInstructions, nil, contentSwitch(fixturePlugin, false)},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newProvidersFixture(t)
			session := f.connect(t, nil)
			apply(f.settingsCtx, t, f.service, c.prepare...)
			entered := make(chan struct{})
			seen := make(chan [2]keys, 1)
			f.resources.read = func(ctx context.Context, call BoundRead, _ string) (agentout.Result, error) {
				admitted := keys{call.Sharing(), call.SearchText()}
				close(entered)
				<-ctx.Done()
				seen <- [2]keys{admitted, {call.Sharing(), call.SearchText()}}
				return agentout.Result{Text: "an answer made under the old keys", Structured: nil}, nil
			}
			done := make(chan error, 1)
			go func() {
				_, err := session.ReadResource(t.Context(), readParams(c.uri))
				done <- err
			}()
			<-entered
			require.Equal(t, []string{auditAdmitted}, outcomesOf(f.audited()))
			apply(f.settingsCtx, t, f.service, c.lower)
			pair := <-seen
			require.Equal(t, pair[0], pair[1], "a bound read answers as it was admitted: the change cancels the read instead")
			err := <-done
			require.ErrorContains(t, err, readExpiredSentence)
			require.NotContains(t, err.Error(), "an answer made under the old keys")
			require.Equal(t, []string{auditCancelled}, outcomesOf(f.audited()))
		})
	}
}

// TestContextPolicyAKeyThatChangesTellsEverySubscriptionOnce: every key is part of the policy, so a change of one is a change of the
// policy: each subscription is admitted again, its provider is given the keys of now, and the client is told once to read again, within
// the interval of the notifications. A subscription that the policy no longer admits ends, and its client is told nothing.
func TestContextPolicyAKeyThatChangesTellsEverySubscriptionOnce(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureContext)
	c.subscribe(t, fixtureInstructions)
	first := map[string]*fakeWatch{}
	for range 2 {
		watch := f.watched.next(t)
		first[watch.uri] = watch
	}
	f.quiet(t, c)

	readmitted := func(count int) map[string]*fakeWatch {
		t.Helper()
		watches := map[string]*fakeWatch{}
		for range count {
			watch := f.watched.next(t)
			watches[watch.uri] = watch
		}
		f.relay.subs.attempts.Wait()
		return watches
	}
	told := func(uris ...string) {
		t.Helper()
		got := map[string]int{}
		for range uris {
			select {
			case params := <-c.updated:
				got[params.URI]++
			case <-time.After(eventTimeout):
				t.Fatal("the client was not told")
			}
		}
		want := map[string]int{}
		for _, uri := range uris {
			want[uri]++
		}
		require.Equal(t, want, got)
		f.quiet(t, c)
	}

	// The first notification of a subscription is told at once.
	apply(f.settingsCtx, t, f.service, sharingLevel(SharingSelection))
	second := readmitted(2)
	first[fixtureContext].wait(t)
	first[fixtureInstructions].wait(t)
	require.Equal(t, SharingSelection, second[fixtureContext].call.Sharing(), "the provider is given the keys of now")
	require.Equal(t, SharingSelection, second[fixtureInstructions].call.Sharing())
	told(fixtureContext, fixtureInstructions)

	// The next waits for the interval that the last started: one timer for each subscription, and nothing else.
	apply(f.settingsCtx, t, f.service, searchTextSwitch(true))
	third := readmitted(2)
	second[fixtureContext].wait(t)
	second[fixtureInstructions].wait(t)
	require.True(t, third[fixtureContext].call.SearchText())
	f.quiet(t, c)
	require.Equal(t, 2, f.clock.Armed())
	f.clock.Advance(resourceUpdateInterval)
	told(fixtureContext, fixtureInstructions)

	apply(f.settingsCtx, t, f.service, contentSwitch(otherPlugin, false))
	fourth := readmitted(2)
	third[fixtureContext].wait(t)
	third[fixtureInstructions].wait(t)
	require.True(t, fourth[fixtureInstructions].call.PluginContent(fixturePlugin))
	require.False(t, fourth[fixtureInstructions].call.PluginContent(otherPlugin))
	f.quiet(t, c)
	require.Equal(t, 2, f.clock.Armed())
	f.clock.Advance(resourceUpdateInterval)
	told(fixtureContext, fixtureInstructions)

	// A change of a key that changes nothing is no change of the policy: nothing is admitted again or told.
	apply(f.settingsCtx, t, f.service, searchTextSwitch(true))
	f.watched.none(t)
	f.quiet(t, c)
	require.Zero(t, f.clock.Armed())

	// The content of the plugin of one of them is switched off: that subscription ends, and only the other is told.
	apply(f.settingsCtx, t, f.service, contentSwitch(fixturePlugin, false))
	fifth := readmitted(1)
	fourth[fixtureContext].wait(t)
	fourth[fixtureInstructions].wait(t)
	f.quiet(t, c)
	require.Equal(t, 1, f.clock.Armed())
	f.clock.Advance(resourceUpdateInterval)
	told(fixtureContext)
	fourth[fixtureInstructions].updated() // A provider that kept the function: the subscription is over.
	f.quiet(t, c)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{1, 1, 1}, [3]int{total, keys, sessions})

	// Switching the content on again does not bring that subscription back; the other is told once more.
	apply(f.settingsCtx, t, f.service, contentSwitch(fixturePlugin, true))
	sixth := readmitted(1)
	fifth[fixtureContext].wait(t)
	f.quiet(t, c)
	f.clock.Advance(resourceUpdateInterval)
	told(fixtureContext)
	require.NotContains(t, sixth, fixtureInstructions)
	f.watched.none(t)
	require.Equal(t, 1, f.stopped(t), "one watch is live: the one that the last admission started")
}
