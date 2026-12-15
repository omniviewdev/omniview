package mcprelay

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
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
	const base = "Clients with the relay credential can use the tools and connections permitted by your policy."
	const (
		off       = base + " Context sharing is off: they are shown nothing of what you have open."
		page      = base + " Context sharing is set to page: they may be shown the page you have open"
		selection = base + " Context sharing is set to selection: they may be shown the page you have open and what you have selected on it"
		noText    = ", without the text you type into search fields."
		withText  = ", with the text you type into search fields."
	)
	cases := []struct {
		name       string
		saved      string
		prepare    []step
		message    string
		sharing    string
		searchText string
	}{
		{"the default of a document", "", nil, page + noText, "page", "off"},
		{"the default of a document that was saved before the keys", olderDocument, nil, page + noText, "page", "off"},
		{"page with search text", "", []step{searchTextSwitch(true)}, page + withText, "page", "on"},
		{"selection", "", []step{sharingLevel(SharingSelection)}, selection + noText, "selection", "off"},
		{"selection with search text", "", []step{sharingLevel(SharingSelection), searchTextSwitch(true)}, selection + withText, "selection", "on"},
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
			require.Equal(t, "Enable MCP relay", asked[0].Title)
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
// what it says. An empty level is no level: it is refused, and is not read as the default, which would show an agent the page that
// the document may have meant to keep from it.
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
		{"a context that is null", `,"context":null`, ContextPolicy{Sharing: SharingPage, SearchText: false}, ""},
		{"a level that is null", `,"context":{"sharing":null,"searchText":true}`, ContextPolicy{Sharing: SharingPage, SearchText: true}, ""},
		{"a level that is off", `,"context":{"sharing":"off","searchText":true}`, ContextPolicy{Sharing: SharingOff, SearchText: true}, ""},
		{"a level that is selection", `,"context":{"sharing":"selection"}`, ContextPolicy{Sharing: SharingSelection, SearchText: false}, ""},
		{"a level that is empty", `,"context":{"sharing":"","searchText":false}`, ContextPolicy{}, "context sharing"},
		{"a level that is empty and no search text", `,"context":{"sharing":""}`, ContextPolicy{}, "context sharing"},
		{"a level that is not one", `,"context":{"sharing":"everything"}`, ContextPolicy{}, "context sharing"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			relay := New(Options{
				Log: logging.NewNop(), Store: &memoryStore{data: []byte(head + c.context + "}")}, Tools: &fakeTools{},
				Connections: &fakeConnections{}, Version: "test",
			})
			t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
			err := relay.loadConfig()
			if c.refused != "" {
				require.ErrorContains(t, err, c.refused)
				require.ErrorContains(t, err, "stored config is invalid")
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
		relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{data: encoded}, Tools: &fakeTools{}, Connections: &fakeConnections{}, Version: "test"})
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
			"Clients may use this plugin's tools and agent content as allowed by your relay policy.", "on"},
		{"the agent content is off", false, "Enable plugin tools for MCP", "Enable plugin tools",
			"Clients may use this plugin's tools as allowed by your relay policy. Its agent content stays off.", "off"},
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
	} {
		apply(ctx, t, service, c.change)
		require.Equal(t, []map[string]any{c.want}, recorded(), c.name)
	}

	// A change that changes nothing is no change: the document is as the person left it, and the line that says so would say nothing.
	apply(ctx, t, service, sharingLevel(SharingOff), searchTextSwitch(false), contentSwitch(fixturePlugin, true), contentSwitch(otherPlugin, true))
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
	require.Empty(t, recorded())
	require.Equal(t, SharingOff, relaySettingsConfig(relay).Context.Sharing)
}
