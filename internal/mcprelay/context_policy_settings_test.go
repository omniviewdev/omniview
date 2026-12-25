package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
)

// olderDocument is a document that a relay saved before the three keys: it has none of them. The relay is off in it.
const olderDocument = `{"enabled":false,"port":9590,"token":"older-token","blockConnectionsByDefault":false,` +
	`"global":{"preset":"read-only","toolOverrides":{}},"pluginEnabled":{},"userPresets":{},"connections":{}}`

// detailsOf is what a question says of the change, as the person is shown it.
func detailsOf(t *testing.T, asked access.Confirmation) map[string]string {
	t.Helper()
	var details map[string]string
	require.NoError(t, json.Unmarshal([]byte(asked.ArgumentsJSON), &details))
	return details
}

func enableRelay(ctx context.Context, s *ServiceWrapper) error { return s.SetEnabled(ctx, true) }

// TestContextPolicyEnablingTheRelayStatesWhatAgentsMayBeShownOfWhatIsOpen: the default level shares the page, so the question that the
// person is asked when they switch the relay on says what the two global keys let a client be shown of what they have open, in its
// message and in its details. Enabling the relay is an approval of that, made knowing it.
func TestContextPolicyEnablingTheRelayStatesWhatAgentsMayBeShownOfWhatIsOpen(t *testing.T) {
	const base = "Clients with the agent server credential can use the tools and connections permitted by your policy."
	const (
		off       = base + "\nContext sharing is off: they are shown nothing of what you have open."
		page      = base + "\nContext sharing is set to page: they may be shown the page you have open"
		selection = base + "\nContext sharing is set to selection: they may be shown the page you have open and what you have selected on it"
		noText    = ", without the text you type into search fields."
		withText  = ", with the text you type into search fields."
		// A page says what is found and reported of the resource on it, which the question says too.
		facts = " This includes check results, current values and recent events of the resource on that page."
	)
	cases := []struct {
		name       string
		saved      string
		prepare    []step
		message    string
		sharing    string
		searchText string
	}{
		{"the default of a document", "", nil, page + noText + facts, "page", "off"},
		{"the default of a document that was saved before the keys", olderDocument, nil, page + noText + facts, "page", "off"},
		{"page with search text", "", []step{searchTextSwitch(true)}, page + withText + facts, "page", "on"},
		{"selection", "", []step{sharingLevel(SharingSelection)}, selection + noText + facts, "selection", "off"},
		{"selection with search text", "", []step{sharingLevel(SharingSelection), searchTextSwitch(true)}, selection + withText + facts, "selection", "on"},
		{"sharing off", "", []step{sharingLevel(SharingOff)}, off, "off", "off"},
		{"sharing off with search text on", "", []step{searchTextSwitch(true), sharingLevel(SharingOff)}, off, "off", "on"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			relay, service, ctx := keysRelayOver(t, c.saved, nil)
			apply(ctx, t, service, c.prepare...)
			require.False(t, relaySettingsConfig(relay).Enabled)
			person := &askedBroker{answer: true}
			relay.broker = person.broker()

			apply(ctx, t, service, enableRelay)
			asked := person.questions()
			require.Len(t, asked, 1)
			require.Equal(t, settingsConfirmationPrefix+"enable", asked[0].MCPName)
			require.Equal(t, "Enable agent server", asked[0].Title)
			require.Equal(t, c.message, asked[0].Message)
			require.Equal(t, map[string]string{
				"port": "9590", "global preset": "read-only", "connection default": "allowed",
				"context sharing": c.sharing, "search text": c.searchText,
			}, detailsOf(t, asked[0]))
			require.True(t, relaySettingsConfig(relay).Enabled)
		})
	}
}

// TestContextPolicyOnlyAnAbsentKeyTakesItsDefault: a document that does not have a key takes the key's default, and one that has it says
// what it says. An empty level is no level, and neither is a null for any key that has a default: each is refused, and none is read as
// the default, which would show an agent what the document may have meant to keep from it.
func TestContextPolicyOnlyAnAbsentKeyTakesItsDefault(t *testing.T) {
	const head = `{"enabled":false,"port":9590,"token":"saved-token","global":{"preset":"read-only","toolOverrides":{}},` +
		`"pluginEnabled":{},"userPresets":{},"connections":{}`
	cases := []struct {
		name    string
		context string
		want    ContextPolicy
		refused string
	}{
		{"there is no context", ``, ContextPolicy{Sharing: SharingPage, SearchText: false}, ""},
		{"a context has no level", `,"context":{"searchText":true}`, ContextPolicy{Sharing: SharingPage, SearchText: true}, ""},
		{"a context has no keys", `,"context":{}`, ContextPolicy{Sharing: SharingPage, SearchText: false}, ""},
		{"a level that is off", `,"context":{"sharing":"off","searchText":true}`, ContextPolicy{Sharing: SharingOff, SearchText: true}, ""},
		{"a level that is selection", `,"context":{"sharing":"selection"}`, ContextPolicy{Sharing: SharingSelection, SearchText: false}, ""},
		{"agent content that is empty", `,"agentContent":{}`, ContextPolicy{Sharing: SharingPage, SearchText: false}, ""},
		{"a context that is null", `,"context":null`, ContextPolicy{}, "context is null"},
		{"a level that is null", `,"context":{"sharing":null,"searchText":true}`, ContextPolicy{}, "context.sharing is null"},
		{"search text that is null", `,"context":{"sharing":"off","searchText":null}`, ContextPolicy{}, "context.searchText is null"},
		{"agent content that is null", `,"agentContent":null`, ContextPolicy{}, "agentContent is null"},
		{"a level that is empty", `,"context":{"sharing":"","searchText":false}`, ContextPolicy{}, "stored config is invalid: context sharing"},
		{"a level that is empty and no search text", `,"context":{"sharing":""}`, ContextPolicy{}, "stored config is invalid: context sharing"},
		{"a level that is not one", `,"context":{"sharing":"everything"}`, ContextPolicy{}, "stored config is invalid: context sharing"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			relay := New(Options{
				Log: logging.NewNop(), Store: &memoryStore{data: []byte(head + c.context + "}")},
				Connections: &fakeConnections{}, Version: "test",
			})
			t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
			err := relay.loadConfig()
			if c.refused != "" {
				require.ErrorContains(t, err, c.refused)
				require.False(t, relay.loaded, "a document that is refused is not loaded")
				return
			}
			require.NoError(t, err)
			require.Equal(t, c.want, relaySettingsConfig(relay).Context)
		})
	}

	t.Run("a document that this version saved", func(t *testing.T) {
		saved := DefaultConfig("saved-token")
		saved.Context = ContextPolicy{Sharing: SharingOff, SearchText: true}
		encoded, err := json.Marshal(saved)
		require.NoError(t, err)
		relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{data: encoded}, Connections: &fakeConnections{}, Version: "test"})
		t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
		require.NoError(t, relay.loadConfig())
		require.Equal(t, saved.Context, relaySettingsConfig(relay).Context)
	})

	t.Run("normalizing makes no level", func(t *testing.T) {
		cfg := DefaultConfig("tok")
		cfg.Context.Sharing = ""
		cfg.normalize()
		require.Empty(t, cfg.Context.Sharing)
		require.ErrorContains(t, cfg.Validate(), "context sharing")
	})
}

// TestContextPolicySwitchingAPluginOnSaysWhetherItsAgentContentComesWithIt: one approval switches on a plugin's tools, and its agent
// content too when that switch is on. The question says which, and says it from the switch as it is stored.
func TestContextPolicySwitchingAPluginOnSaysWhetherItsAgentContentComesWithIt(t *testing.T) {
	cases := []struct {
		name      string
		contentOn bool
		title     string
		label     string
		message   string
		content   string
	}{
		{"the agent content is on", true, "Enable plugin tools and agent content for MCP", "Enable tools and content",
			"Clients may use this plugin's tools and agent content as allowed by your policy.", "on"},
		{"the agent content is off", false, "Enable plugin tools for MCP", "Enable plugin tools",
			"Clients may use this plugin's tools as allowed by your policy.\n\nIts agent content stays off.", "off"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			relay, service, ctx := keysRelay(t)
			apply(ctx, t, service, contentSwitch(fixturePlugin, c.contentOn), pluginSwitch(fixturePlugin, false))
			person := &askedBroker{answer: true}
			relay.broker = person.broker()

			apply(ctx, t, service, pluginSwitch(fixturePlugin, true))
			asked := person.questions()
			require.Len(t, asked, 1)
			require.Equal(t, settingsConfirmationPrefix+"plugin", asked[0].MCPName)
			require.Equal(t, c.title, asked[0].Title)
			require.Equal(t, c.label, asked[0].Label)
			require.Equal(t, c.message, asked[0].Message)
			require.Equal(t, map[string]string{"plugin": fixturePlugin, "agent content": c.content}, detailsOf(t, asked[0]))
			cfg := relaySettingsConfig(relay)
			require.True(t, cfg.PluginOn(fixturePlugin))
			require.Equal(t, c.contentOn, cfg.contentOn(fixturePlugin), "what the question said comes with the plugin is what does")
		})
	}
}

// TestContextPolicyEveryChangeOfAKeyIsAdmittedFromTheWindowOfThePerson: a change of one of the three keys is admitted as a question to
// the person is, from the native window that the person uses, whether it asks (a raise) or not (a lowering, and a change that
// changes nothing). A caller that is no such window changes nothing and is asked of nothing.
func TestContextPolicyEveryChangeOfAKeyIsAdmittedFromTheWindowOfThePerson(t *testing.T) {
	changes := []struct {
		name    string
		prepare []step
		change  step
	}{
		{"lower sharing", nil, sharingLevel(SharingOff)},
		{"keep sharing", nil, sharingLevel(SharingPage)},
		{"raise sharing", nil, sharingLevel(SharingSelection)},
		{"leave search text out", []step{searchTextSwitch(true)}, searchTextSwitch(false)},
		{"leave out search text that is left out", nil, searchTextSwitch(false)},
		{"include search text", nil, searchTextSwitch(true)},
		{"lower the size of a reply", nil, responseBytes(agentout.MinPersonBytes)},
		{"keep the size of a reply", nil, responseBytes(agentout.DefaultResponseBytes)},
		{"raise the size of a reply", nil, responseBytes(agentout.MaxResponseBytes)},
		{"turn off the content of a plugin", nil, contentSwitch(fixturePlugin, false)},
		{"turn on content that is on", nil, contentSwitch(fixturePlugin, true)},
		{"turn on the content of a plugin", []step{contentSwitch(fixturePlugin, false)}, contentSwitch(fixturePlugin, true)},
	}
	for _, c := range changes {
		t.Run(c.name, func(t *testing.T) {
			relay, service, ctx := keysRelay(t)
			apply(ctx, t, service, c.prepare...)
			_, scope, err := service.Windows.AdmitCaller(ctx)
			require.NoError(t, err)
			callers := []struct {
				name string
				ctx  context.Context
			}{
				{"no caller", t.Context()},
				{"a scope that has no window", scope.Context(t.Context())},
				{"a window that is not the caller's", invocation.WithNativeWindowID(ctx, 2)},
				{"a browser page", invocation.WithPage(ctx, "browser-document")},
			}
			for _, caller := range callers {
				before := keyStateOf(relay)
				revision := configRevisionOf(relay)
				person := &askedBroker{answer: true}
				relay.broker = person.broker()
				require.ErrorIs(t, c.change(caller.ctx, service), errSettingsWindow, caller.name)
				require.Equal(t, before, keyStateOf(relay), caller.name)
				require.Equal(t, revision, configRevisionOf(relay), "%s: the document was not saved", caller.name)
				require.Empty(t, person.questions(), "%s: the person is asked of nothing", caller.name)
			}

			person := &askedBroker{answer: true}
			relay.broker = person.broker()
			require.NoError(t, c.change(ctx, service), "the window of the person makes it")
		})
	}
}

// TestContextPolicyAChangeThatIsNoChangeAtAllIsToldOnlyToTheWindowOfThePerson: what is wrong with a change is told to the window that
// the person uses, and to no other caller, which is told that it is not one.
func TestContextPolicyAChangeThatIsNoChangeAtAllIsToldOnlyToTheWindowOfThePerson(t *testing.T) {
	_, service, ctx := keysRelay(t)
	require.ErrorIs(t, service.SetAgentContent(t.Context(), "", false), errSettingsWindow)
	require.ErrorIs(t, service.SetContextSharing(t.Context(), "everything"), errSettingsWindow)
	require.ErrorContains(t, service.SetAgentContent(ctx, "", false), "pluginID is required")
	require.ErrorContains(t, service.SetContextSharing(ctx, "everything"), "context sharing")
}

func configRevisionOf(r *Relay) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.configRevision
}

// TestContextPolicyAChangeOfAKeyIsRecorded: the relay has no record of its settings but its log, so each change that applies is one
// Info line there, with the operation, the kind of the principal that made it, whether the person was asked, and the value before and
// after. Nothing that was refused, and nothing that changed nothing, is recorded; and no line holds more than that.
func TestContextPolicyAChangeOfAKeyIsRecorded(t *testing.T) {
	logs := &logtest.RecordingSink{}
	relay, service, ctx := keysRelayOver(t, "", logs)
	recorded := func() []map[string]any {
		var lines []map[string]any
		for _, record := range logs.Records() {
			if record.Message != keyChangedMessage {
				continue
			}
			require.Equal(t, logging.LevelInfo, record.Level)
			fields := map[string]any{}
			for _, field := range record.Fields {
				fields[field.Key] = field.Value
			}
			lines = append(lines, fields)
		}
		logs.Reset()
		return lines
	}
	line := func(operation, plugin string, asked bool, before, after string) map[string]any {
		fields := map[string]any{"operation": operation, "principalKind": "window", "asked": asked, "before": before, "after": after}
		if plugin != "" {
			fields["plugin"] = plugin
		}
		return fields
	}
	require.Empty(t, recorded())

	for _, c := range []struct {
		name   string
		change step
		want   map[string]any
	}{
		{"raise sharing", sharingLevel(SharingSelection), line("context-sharing", "", true, "page", "selection")},
		{"lower sharing", sharingLevel(SharingOff), line("context-sharing", "", false, "selection", "off")},
		{"include search text", searchTextSwitch(true), line("context-search-text", "", true, "off", "on")},
		{"leave search text out", searchTextSwitch(false), line("context-search-text", "", false, "on", "off")},
		{"turn off the content of a plugin", contentSwitch(fixturePlugin, false), line("agent-content", fixturePlugin, false, "on", "off")},
		{"turn it on", contentSwitch(fixturePlugin, true), line("agent-content", fixturePlugin, true, "off", "on")},
		{"raise the size of a reply", responseBytes(65536), line("response-bytes", "", true, "32768", "65536")},
		{"lower the size of a reply", responseBytes(agentout.DefaultResponseBytes), line("response-bytes", "", false, "65536", "32768")},
	} {
		apply(ctx, t, service, c.change)
		require.Equal(t, []map[string]any{c.want}, recorded(), c.name)
	}

	// A change that changes nothing is no change: the document is as the person left it, and the line that says so would say nothing.
	apply(ctx, t, service, sharingLevel(SharingOff), searchTextSwitch(false), contentSwitch(fixturePlugin, true), contentSwitch(otherPlugin, true),
		responseBytes(agentout.DefaultResponseBytes))
	require.Empty(t, recorded())

	// What was refused is not recorded: no one to ask, a person who says no, a caller that is no window of the person.
	relay.broker = nil
	require.ErrorContains(t, sharingLevel(SharingPage)(ctx, service), "approval unavailable")
	person := &askedBroker{answer: false}
	relay.broker = person.broker()
	require.ErrorContains(t, sharingLevel(SharingPage)(ctx, service), "approval denied")
	require.ErrorIs(t, sharingLevel(SharingPage)(t.Context(), service), errSettingsWindow)
	require.ErrorIs(t, sharingLevel(SharingOff)(t.Context(), service), errSettingsWindow)
	require.Error(t, sharingLevel("everything")(ctx, service))
	require.ErrorIs(t, responseBytes(agentout.MinPersonBytes)(t.Context(), service), errSettingsWindow)
	require.Error(t, responseBytes(agentout.MaxResponseBytes+1)(ctx, service))
	require.Empty(t, recorded())
	require.Equal(t, SharingOff, relaySettingsConfig(relay).Context.Sharing)
}

// TestContextPolicyAPluginThatIsOffKeepsTheDenialOfItsContentUntilThePersonApproves: the switch of a plugin's content is a denial that
// the person stored, and it comes off only with their approval, whatever the plugin's own switch says: a plugin that is off shows
// nothing, but the person may switch it on, and what they denied would come with it.
func TestContextPolicyAPluginThatIsOffKeepsTheDenialOfItsContentUntilThePersonApproves(t *testing.T) {
	relay, service, ctx := keysRelay(t)
	apply(ctx, t, service, contentSwitch(fixturePlugin, false), pluginSwitch(fixturePlugin, false))

	relay.broker = nil
	require.ErrorContains(t, contentSwitch(fixturePlugin, true)(ctx, service), "approval unavailable")
	require.Equal(t, []string{fixturePlugin}, service.configView().AgentContentOff, "the denial is still there")

	refusing := &askedBroker{answer: false}
	relay.broker = refusing.broker()
	require.ErrorContains(t, contentSwitch(fixturePlugin, true)(ctx, service), "approval denied")
	require.Equal(t, []string{fixturePlugin}, service.configView().AgentContentOff)
	require.Len(t, refusing.questions(), 1)

	approving := &askedBroker{answer: true}
	relay.broker = approving.broker()
	apply(ctx, t, service, contentSwitch(fixturePlugin, true))
	asked := approving.questions()
	require.Len(t, asked, 1)
	require.Equal(t, settingsConfirmationPrefix+"agent-content", asked[0].MCPName)
	require.Equal(t, "Clients may be shown what this plugin offers agents, as allowed by your policy.\n\nNothing is shown while the plugin is switched off.",
		asked[0].Message, "the question says that the plugin's own switch is off")
	require.Empty(t, service.configView().AgentContentOff)
	cfg := relaySettingsConfig(relay)
	require.False(t, cfg.contentOn(fixturePlugin), "and the plugin is still off")

	on, onService, onCtx := keysRelay(t)
	apply(onCtx, t, onService, contentSwitch(fixturePlugin, false))
	person := &askedBroker{answer: true}
	on.broker = person.broker()
	apply(onCtx, t, onService, contentSwitch(fixturePlugin, true))
	require.Len(t, person.questions(), 1)
	require.Equal(t, "Clients may be shown what this plugin offers agents, as allowed by your policy.", person.questions()[0].Message)
}

// pluginContent is what the relay holds of a plugin that the two switches decide: the plugin's own, and the one of its content for agents.
type pluginContent struct{ plugin, content bool }

func (p pluginContent) String() string {
	return fmt.Sprintf("plugin %s content %s", onOff(p.plugin), onOff(p.content))
}

func pluginContentOf(r *Relay) pluginContent {
	cfg := relaySettingsConfig(r)
	return pluginContent{plugin: cfg.PluginOn(fixturePlugin), content: cfg.agentContentOn(fixturePlugin)}
}

// contentMove turns one of the two switches of the plugin from what it is in one state to what it is in another.
type contentMove struct {
	name      string
	run       step
	raises    bool
	operation string
	turn      func(pluginContent) pluginContent
}

// contentMoves are the two switches turned from before to after, in each of the two orders.
func contentMoves(before, after pluginContent) [][]contentMove {
	content := contentMove{"the content", contentSwitch(fixturePlugin, after.content), !before.content && after.content, "agent-content",
		func(s pluginContent) pluginContent { s.content = after.content; return s }}
	plugin := contentMove{"the plugin", pluginSwitch(fixturePlugin, after.plugin), !before.plugin && after.plugin, "plugin",
		func(s pluginContent) pluginContent { s.plugin = after.plugin; return s }}
	return [][]contentMove{{content, plugin}, {plugin, content}}
}

// relayInState is a relay whose plugin and its content are in the state, as a person who switched them off would leave it.
func relayInState(t *testing.T, state pluginContent) (*Relay, *ServiceWrapper, context.Context) {
	t.Helper()
	relay, service, ctx := keysRelay(t)
	if !state.content {
		apply(ctx, t, service, contentSwitch(fixturePlugin, false))
	}
	if !state.plugin {
		apply(ctx, t, service, pluginSwitch(fixturePlugin, false))
	}
	require.Equal(t, state, pluginContentOf(relay), "the state the changes start from")
	return relay, service, ctx
}

// TestContextPolicyEveryChangeOfAPluginAndItsContentAsksForWhatItRaises: the switch of a plugin and the switch of its content make four
// states, and a change from each to each is sixteen, the ones that change nothing included. The two switches are turned in either
// order. One that is turned on asks, whatever the other is, and one that is turned off does not. With no one to ask, what would be
// raised is not, and a denial of the content that was stored never comes off.
func TestContextPolicyEveryChangeOfAPluginAndItsContentAsksForWhatItRaises(t *testing.T) {
	states := []pluginContent{{false, false}, {false, true}, {true, false}, {true, true}}
	require.Len(t, states, 4)
	runs := 0
	for _, before := range states {
		for _, after := range states {
			for _, order := range contentMoves(before, after) {
				name := fmt.Sprintf("%s to %s, %s first", before, after, order[0].name)
				runs++
				t.Run(name+"/the person approves", func(t *testing.T) { checkMovesWhenThePersonApproves(t, before, after, order) })
				t.Run(name+"/there is no one to ask", func(t *testing.T) { checkMovesWithNoOneToAsk(t, before, order) })
			}
		}
	}
	require.Equal(t, 32, runs, "sixteen changes, each in both orders")
}

func checkMovesWhenThePersonApproves(t *testing.T, before, after pluginContent, order []contentMove) {
	t.Helper()
	relay, service, ctx := relayInState(t, before)
	person := &askedBroker{answer: true}
	relay.broker = person.broker()
	var want []string
	for _, m := range order {
		apply(ctx, t, service, m.run)
		if m.raises {
			want = append(want, settingsConfirmationPrefix+m.operation)
		}
	}
	var asked []string
	for _, question := range person.questions() {
		asked = append(asked, question.MCPName)
	}
	require.Equal(t, want, asked, "what is turned on is asked, and nothing else")
	require.Equal(t, after, pluginContentOf(relay))
}

func checkMovesWithNoOneToAsk(t *testing.T, before pluginContent, order []contentMove) {
	t.Helper()
	relay, service, ctx := relayInState(t, before)
	relay.broker = nil
	now := before
	for _, m := range order {
		err := m.run(ctx, service)
		if m.raises {
			require.ErrorContains(t, err, "approval unavailable", m.name)
		} else {
			require.NoError(t, err, m.name)
			now = m.turn(now)
		}
		require.Equal(t, now, pluginContentOf(relay), m.name)
	}
	if !before.content {
		require.False(t, pluginContentOf(relay).content, "a denial of the content that was stored does not come off without the person's approval")
	}
}

// TestContextPolicyAWindowThatTheRealmDidNotSeeTheHostCreateIsNoWindowOfThePerson: a realm that is not attached to the window manager
// (the server build's) admits a window by the number that it is given, and says of none that the host created it. What only the
// person's own window may do is not inferred from a caller being a window: every change of a key, and the question that switches the
// relay on, refuse such a window, and the realm of the host admits the window that it saw the host create.
func TestContextPolicyAWindowThatTheRealmDidNotSeeTheHostCreateIsNoWindowOfThePerson(t *testing.T) {
	relay, person, personCtx := keysRelay(t)
	window := &settingsTestWindow{Window: nil, onClose: nil}
	unmarkedCtx := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())
	unmarked := &ServiceWrapper{Relay: relay, Windows: invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))}

	_, scope, err := unmarked.Windows.AdmitCaller(unmarkedCtx)
	require.NoError(t, err, "the realm admits the window by its number")
	require.False(t, unmarked.Windows.HostWindow(scope.Principal()), "and does not say that the host created it")
	_, own, err := person.Windows.AdmitCaller(personCtx)
	require.NoError(t, err)
	require.True(t, person.Windows.HostWindow(own.Principal()), "the realm of the host says that it did, of the window it saw created")

	asked := &askedBroker{answer: true}
	relay.broker = asked.broker()
	for _, c := range []struct {
		name   string
		change step
	}{
		{"lower sharing", sharingLevel(SharingOff)},
		{"keep sharing", sharingLevel(SharingPage)},
		{"raise sharing", sharingLevel(SharingSelection)},
		{"include search text", searchTextSwitch(true)},
		{"leave out search text that is left out", searchTextSwitch(false)},
		{"turn off the content of a plugin", contentSwitch(fixturePlugin, false)},
		{"turn on content that is on", contentSwitch(fixturePlugin, true)},
	} {
		before, revision := keyStateOf(relay), configRevisionOf(relay)
		require.ErrorIs(t, c.change(unmarkedCtx, unmarked), errSettingsWindow, c.name)
		require.Equal(t, before, keyStateOf(relay), c.name)
		require.Equal(t, revision, configRevisionOf(relay), "%s: nothing was saved", c.name)
	}
	require.ErrorIs(t, unmarked.SetEnabled(unmarkedCtx, true), errSettingsWindow)
	require.ErrorIs(t, unmarked.CopyClientSetup(unmarkedCtx, ClientSetupToken), errSettingsWindow)
	require.False(t, relaySettingsConfig(relay).Enabled)
	require.Empty(t, asked.questions(), "the person is asked of nothing that a window of theirs did not ask")

	apply(personCtx, t, person, sharingLevel(SharingOff))
	require.Equal(t, SharingOff, relaySettingsConfig(relay).Context.Sharing, "their own window can")
}

// TestContextPolicyAnUnchangedKeyWritesNothingAndRevokesNothing: a change that leaves the document as it is saves nothing, moves no
// revision and withdraws no question that the person is being asked, while a lowering of the key that the question is for does
// withdraw it: the question was asked of a document that is no longer there.
func TestContextPolicyAnUnchangedKeyWritesNothingAndRevokesNothing(t *testing.T) {
	store := &countingStore{memoryStore: &memoryStore{}}
	relay, service, ctx := keysRelayWith(t, store, nil)
	presenter := newControlledConsent()
	relay.broker = actions.NewBroker(presenter)

	raised := make(chan error, 1)
	go func() { raised <- sharingLevel(SharingSelection)(ctx, service) }()
	pending := presenter.next(t)
	require.Equal(t, settingsConfirmationPrefix+"context-sharing", pending.request.MCPName)

	saves, revision := store.saves.Load(), configRevisionOf(relay)
	apply(ctx, t, service, searchTextSwitch(false), sharingLevel(SharingPage), contentSwitch(fixturePlugin, true), contentSwitch(otherPlugin, true))
	require.Equal(t, saves, store.saves.Load(), "nothing was saved")
	require.Equal(t, revision, configRevisionOf(relay), "the document is the revision that the question was asked of")
	require.NoError(t, pending.ctx.Err(), "and the question is still asked")

	pending.decide <- true
	require.NoError(t, awaitSettingsEvent(t, raised))
	require.Equal(t, SharingSelection, relaySettingsConfig(relay).Context.Sharing, "so the answer to it applies")
	require.Greater(t, store.saves.Load(), saves)

	apply(ctx, t, service, sharingLevel(SharingPage))
	go func() { raised <- sharingLevel(SharingSelection)(ctx, service) }()
	pending = presenter.next(t)
	apply(ctx, t, service, sharingLevel(SharingOff))
	require.ErrorIs(t, awaitSettingsEvent(t, raised), errSettingsStale, "the lowering of the same key withdraws the raise that was asked")
	require.Error(t, pending.ctx.Err(), "and the question")
	require.Equal(t, SharingOff, relaySettingsConfig(relay).Context.Sharing)
}

// TestContextPolicyADocumentHoldsOnlyTheSwitchesThatAreOff: a plugin's content is on unless a switch says it is off, so the document
// holds a switch for a plugin that is off and for no other. A saved document that holds one that is on (written by hand, or by
// another build) is read without it, and the next save does not keep it.
func TestContextPolicyADocumentHoldsOnlyTheSwitchesThatAreOff(t *testing.T) {
	const saved = `{"enabled":false,"port":9590,"token":"saved-token","global":{"preset":"read-only","toolOverrides":{}},` +
		`"pluginEnabled":{},"userPresets":{},"connections":{},"agentContent":{"on-plugin":true,"off-plugin":false}}`
	store := &memoryStore{data: []byte(saved)}
	relay, service, ctx := keysRelayWith(t, store, nil)
	loaded := relaySettingsConfig(relay)
	require.Equal(t, map[string]bool{"off-plugin": false}, loaded.AgentContent)
	require.Equal(t, []string{"off-plugin"}, service.configView().AgentContentOff)
	require.True(t, loaded.contentOn("on-plugin"))
	require.False(t, loaded.contentOn("off-plugin"))

	apply(ctx, t, service, sharingLevel(SharingOff)) // Any change saves the whole document.
	var written map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(store.data, &written))
	require.JSONEq(t, `{"off-plugin":false}`, string(written["agentContent"]))

	cfg := DefaultConfig("tok")
	cfg.AgentContent = map[string]bool{"a": true, "b": false}
	require.Equal(t, map[string]bool{"b": false}, cfg.clone().AgentContent, "a copy holds none that is on")
	require.Equal(t, map[string]bool{"a": true, "b": false}, cfg.AgentContent, "and the document that was copied is as it was")
}
