package keymap

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/action"
)

func TestDefaultsParse(t *testing.T) {
	rows := Defaults()
	require.NotEmpty(t, rows)
	commands := map[string]bool{}
	for _, row := range rows {
		commands[row.Command] = true
	}
	for _, command := range []string{
		"host.tab.close", "host.tab.reopen", "host.tab.next", "host.tab.previous", "host.panel.toggle", "host.panel.maximize", "host.panel.session.close",
		"host.search", "host.settings.open", "host.terminal.new", "host.terminal.clear", "host.extensions.slots", "host.window.close",
	} {
		require.True(t, commands[command], command)
	}
}

func TestParseRefusesWhatIsNotARow(t *testing.T) {
	for name, text := range map[string]string{
		"version":   `{"version":2,"bindings":[]}`,
		"command":   `{"version":1,"bindings":[{"command":"tab.close","context":"tabs","chord":"Mod+W"}]}`,
		"context":   `{"version":1,"bindings":[{"command":"host.a","context":"somewhere","chord":"Mod+W"}]}`,
		"chord":     `{"version":1,"bindings":[{"command":"host.a","context":"tabs","chord":""}]}`,
		"platform":  `{"version":1,"bindings":[{"command":"host.a","context":"tabs","chord":"Mod+W","platform":"linux"}]}`,
		"window":    `{"version":1,"bindings":[{"command":"host.a","context":"tabs","chord":"Mod+W","window":"tab"}]}`,
		"menu":      `{"version":1,"bindings":[{"command":"host.a","context":"tabs","chord":"Mod+W","menu":{"mac":"bold"}}]}`,
		"duplicate": `{"version":1,"commands":{"host.a":"A"},"bindings":[{"command":"host.a","context":"tabs","chord":"Mod+W"},{"command":"host.a","context":"tabs","chord":"Mod+W"}]}`,
		"title":     `{"version":1,"commands":{},"bindings":[{"command":"host.a","context":"tabs","chord":"Mod+W"}]}`,
		"orphan":    `{"version":1,"commands":{"host.a":"A","host.b":"B"},"bindings":[{"command":"host.a","context":"tabs","chord":"Mod+W"}]}`,
	} {
		_, err := Parse([]byte(text))
		require.Error(t, err, name)
	}
}

// minimal is the smallest descriptor the SDK accepts, with a chord as its suggestion.
func minimal(chord string) action.Descriptor {
	return action.Descriptor{ID: "restart", Label: "Restart", Scope: action.ScopeInstance, Effect: action.EffectWrite, Streaming: true, Keybinding: chord}
}

// Every default is a chord in the SDK's notation, and sits inside the list the SDK reserves for the host: a plugin cannot suggest it.
func TestEveryDefaultIsCanonicalAndReservedBySDK(t *testing.T) {
	for _, row := range Defaults() {
		err := action.Validate(minimal(row.Chord))
		require.Error(t, err, "%s %s is not reserved by the SDK", row.Command, row.Chord)
		require.NotContains(t, err.Error(), "canonical", "%s %s is not a canonical chord", row.Command, row.Chord)
		require.ErrorContains(t, err, "reserved by the host", "%s %s", row.Command, row.Chord)
	}
}

func TestAChordOutsideTheSDKListIsAcceptedAsASuggestion(t *testing.T) {
	require.NoError(t, action.Validate(minimal("Mod+Alt+R")), "the control for the test: the Kubernetes suggestion is not reserved")
}

func TestMenuAnswersFromTheDefaultsAndThePersonsChoice(t *testing.T) {
	custom := "Mod+Shift+Y"
	none := (*string)(nil)
	for _, tc := range []struct {
		name    string
		bound   Bound
		command string
		goos    string
		mode    Mode
		chord   string
	}{
		{"a row the page owns on a Mac", nil, "host.tab.close", "darwin", None, ""},
		{"drawn as text on Windows", nil, "host.tab.close", "windows", Text, "Mod+W"},
		{"nothing on Linux", nil, "host.tab.close", "linux", None, ""},
		{"bound on a Mac", nil, "host.tab.reopen", "darwin", Accelerator, "Mod+Shift+T"},
		{"drawn on Windows with the alternate, which the menu can show", nil, "host.tab.reopen", "windows", Text, "Control+Alt+Shift+T"},
		{"New Terminal on a Mac", nil, "host.terminal.new", "darwin", Accelerator, "Control+Shift+`"},
		{"New Terminal elsewhere", nil, "host.terminal.new", "linux", Accelerator, "Control+Shift+T"},
		{"Next Tab on a Mac", nil, "host.tab.next", "darwin", Accelerator, "Mod+Shift+]"},
		{"Next Tab on Windows", nil, "host.tab.next", "windows", Text, "Control+Tab"},
		{"Maximize elsewhere", nil, "host.panel.maximize", "windows", Accelerator, "Control+Alt+Shift+J"},
		{"a chosen chord is bound where the default was", Bound{"host.panel.toggle": &custom}, "host.panel.toggle", "darwin", Accelerator, custom},
		{"a chosen chord is drawn where the default was drawn", Bound{"host.panel.toggle": &custom}, "host.panel.toggle", "windows", Text, custom},
		{"a chosen chord is not bound where the page owns the key", Bound{"host.panel.toggle": &custom}, "host.panel.toggle", "linux", None, ""},
		{"a command left without a chord has none", Bound{"host.panel.toggle": none}, "host.panel.toggle", "darwin", None, ""},
		{"a command that has no row in the menu has none whatever was chosen", Bound{"host.region.next": &custom}, "host.region.next", "darwin", None, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode, chord := New(tc.bound).Menu(tc.command, tc.goos)
			require.Equal(t, tc.mode, mode)
			require.Equal(t, tc.chord, chord)
		})
	}
}

func TestParseBoundReadsHostCommandsAndLeavesTheRest(t *testing.T) {
	bound := ParseBound(`{"version":1,"revision":3,"bindings":[
		{"kind":"command","command":"host.panel.toggle","chord":"Mod+Shift+Y"},
		{"kind":"command","command":"host.search","chord":null},
		{"kind":"action","pluginID":"acme","action":"restart","scope":"plugin","chord":"Mod+Alt+R","revision":"r"},
		{"kind":"command"},
		7
	]}`)
	require.Len(t, bound, 2)
	require.Equal(t, "Mod+Shift+Y", *bound["host.panel.toggle"])
	require.Nil(t, bound["host.search"])
	require.Contains(t, bound, "host.search")
	require.Empty(t, ParseBound("not json"))
}
