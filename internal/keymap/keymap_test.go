package keymap

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/action"
)

func TestDefaultsParse(t *testing.T) {
	rows, err := Rows(RootScheme)
	require.NoError(t, err)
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

func TestParseSchemeRefusesWhatIsNotARow(t *testing.T) {
	for name, text := range map[string]string{
		"version":   `{"id":"x","title":"X","version":2,"bindings":[]}`,
		"command":   `{"id":"x","title":"X","version":1,"bindings":[{"command":"tab.close","context":"tabs","chord":"Mod+W"}]}`,
		"context":   `{"id":"x","title":"X","version":1,"bindings":[{"command":"host.a","context":"somewhere","chord":"Mod+W"}]}`,
		"chord":     `{"id":"x","title":"X","version":1,"bindings":[{"command":"host.a","context":"tabs","chord":""}]}`,
		"platform":  `{"id":"x","title":"X","version":1,"bindings":[{"command":"host.a","context":"tabs","chord":"Mod+W","platform":"linux"}]}`,
		"window":    `{"id":"x","title":"X","version":1,"bindings":[{"command":"host.a","context":"tabs","chord":"Mod+W","window":"tab"}]}`,
		"menu":      `{"id":"x","title":"X","version":1,"bindings":[{"command":"host.a","context":"tabs","chord":"Mod+W","menu":{"mac":"bold"}}]}`,
		"duplicate": `{"id":"x","title":"X","version":1,"commands":{"host.a":"A"},"bindings":[{"command":"host.a","context":"tabs","chord":"Mod+W"},{"command":"host.a","context":"tabs","chord":"Mod+W"}]}`,
		"title":     `{"id":"x","title":"X","version":1,"commands":{},"bindings":[{"command":"host.a","context":"tabs","chord":"Mod+W"}]}`,
		"orphan":    `{"id":"x","title":"X","version":1,"commands":{"host.a":"A","host.b":"B"},"bindings":[{"command":"host.a","context":"tabs","chord":"Mod+W"}]}`,
	} {
		_, err := ParseScheme([]byte(text))
		require.Error(t, err, name)
	}
}

// minimal is the smallest descriptor the SDK accepts, with a chord as its suggestion.
func minimal(chord string) action.Descriptor {
	return action.Descriptor{ID: "restart", Label: "Restart", Scope: action.ScopeInstance, Effect: action.EffectWrite, Streaming: true, Keybinding: chord}
}

// Every default is a chord in the SDK's notation, and sits inside the list the SDK reserves for the host: a plugin cannot suggest it.
func TestEveryDefaultIsCanonicalAndReservedBySDK(t *testing.T) {
	rows, err := Rows(RootScheme)
	require.NoError(t, err)
	for _, row := range rows {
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

func chordsOf(rows []Row, command string) []string {
	var chords []string
	for _, row := range rows {
		if row.Command == command {
			chords = append(chords, row.Chord)
		}
	}
	return chords
}

// Every scheme resolves, and every chord of every scheme is canonical in the SDK's notation (only the root's are held to the SDK's reserved list, which is the host's own).
func TestEveryBuiltInSchemeResolvesToCanonicalChords(t *testing.T) {
	require.Equal(t, []string{"omniview", "macos", "vscode", "jetbrains"}, SchemeIDs())
	for _, id := range SchemeIDs() {
		rows, err := Rows(id)
		require.NoError(t, err, id)
		titles, err := Titles(id)
		require.NoError(t, err, id)
		for _, row := range rows {
			require.NotEmpty(t, titles[row.Command], "%s: %s has no title", id, row.Command)
			if err := action.Validate(minimal(row.Chord)); err != nil { //nolint:govet // the test reuses err for each step
				require.NotContains(t, err.Error(), "canonical", "%s: %s %s", id, row.Command, row.Chord)
			}
		}
	}
}

func TestEveryRootCommandIsInAFolderOrOther(t *testing.T) {
	folders, err := Folders(RootScheme)
	require.NoError(t, err)
	titles, err := Titles(RootScheme)
	require.NoError(t, err)
	for command := range titles {
		inFolder := false
		for prefix := range folders {
			if command == prefix || strings.HasPrefix(command, prefix+".") {
				inFolder = true
			}
		}
		require.True(t, inFolder, "%s is in no folder", command)
	}
}

func TestAChildReplacesTheRowsOfACommandItBindsAndInheritsTheRest(t *testing.T) {
	root, err := Rows(RootScheme)
	require.NoError(t, err)
	vscode, err := Rows("vscode")
	require.NoError(t, err)
	// Bound by the child: all of the parent's rows for it are gone, the child's are there.
	require.Contains(t, chordsOf(root, "host.search"), "Mod+K")
	require.Equal(t, []string{"Mod+Shift+P", "Mod+Shift+P"}, chordsOf(vscode, "host.search"))
	// Not mentioned by the child: as the parent has it.
	require.Equal(t, chordsOf(root, "host.tab.close"), chordsOf(vscode, "host.tab.close"))
	require.Equal(t, chordsOf(root, "host.panel.toggle"), chordsOf(vscode, "host.panel.toggle"))
}

func TestAChildCanLeaveACommandUnbound(t *testing.T) {
	root, _ := Rows(RootScheme)
	vscode, _ := Rows("vscode")
	require.NotEmpty(t, chordsOf(root, "host.terminal.clear"))
	require.Empty(t, chordsOf(vscode, "host.terminal.clear"))
	titles, _ := Titles("vscode")
	require.NotEmpty(t, titles["host.terminal.clear"], "an unbound command keeps its title: the page still lists it")
}

func TestASchemeThatIsNotBuiltInDoesNotResolve(t *testing.T) {
	_, err := Rows("user-1")
	require.Error(t, err)
	require.False(t, IsBuiltin("user-1"))
	// What the menu is built from then is the root scheme.
	mode, chord := NewSelection(Selection{Scheme: "user-1"}).Menu("host.panel.toggle", "darwin")
	require.Equal(t, Accelerator, mode)
	require.Equal(t, "Mod+J", chord)
}

func TestChecksOfTheSetCatchBrokenFamilies(t *testing.T) {
	root := Scheme{ID: RootScheme, Commands: map[string]string{"host.a": "A"}, Bindings: []Row{{Command: "host.a", Context: "global", Chord: "Mod+A"}}}
	child := func(parent string, rows []Row, unbound ...string) Scheme {
		return Scheme{ID: "child", Parent: parent, Bindings: rows, Unbound: unbound}
	}
	for name, set := range map[string]builtins{
		"a command without a title": {order: []string{RootScheme, "child"}, byID: map[string]Scheme{RootScheme: root, "child": child(RootScheme, []Row{{Command: "host.b", Context: "global", Chord: "Mod+B"}})}},
		"an unbind of nothing":      {order: []string{RootScheme, "child"}, byID: map[string]Scheme{RootScheme: root, "child": child(RootScheme, nil, "host.zzz")}},
		"a parent that is missing":  {order: []string{RootScheme, "child"}, byID: map[string]Scheme{RootScheme: root, "child": child("nobody", nil)}},
		"a second root":             {order: []string{RootScheme, "child"}, byID: map[string]Scheme{RootScheme: root, "child": child("", nil)}},
	} {
		require.Error(t, set.check(), name)
	}
	require.NoError(t, builtins{order: []string{RootScheme, "child"}, byID: map[string]Scheme{RootScheme: root, "child": child(RootScheme, []Row{{Command: "host.a", Context: "global", Chord: "Mod+Shift+A"}})}}.check())
}

func TestMenuFollowsTheActiveScheme(t *testing.T) {
	for _, tc := range []struct {
		scheme, command, goos string
		mode                  Mode
		chord                 string
	}{
		{"macos", "host.tab.next", "darwin", Accelerator, "Mod+Shift+]"},
		{"omniview", "host.tab.next", "darwin", Accelerator, "Mod+Shift+]"},
		{"jetbrains", "host.panel.toggle", "darwin", Accelerator, "Mod+Shift+F12"},
		{"jetbrains", "host.settings.open", "linux", Accelerator, "Control+Alt+S"},
		{"vscode", "host.terminal.new", "linux", Accelerator, "Control+Shift+`"},
	} {
		mode, chord := NewSelection(Selection{Scheme: tc.scheme}).Menu(tc.command, tc.goos)
		require.Equal(t, tc.mode, mode, tc.scheme+" "+tc.command)
		require.Equal(t, tc.chord, chord, tc.scheme+" "+tc.command)
	}
}

func TestParseSelectionResolvesTheUserSchemeChain(t *testing.T) {
	selection := ParseSelection(`{"version":2,"revision":5,"active":"b","schemes":[
		{"id":"a","title":"A","parent":"macos","bindings":[
			{"command":"host.panel.toggle","chords":["Mod+Shift+Y"]},
			{"command":"host.search","chords":["Mod+Shift+Y"]},
			{"command":"host.tab.close","chords":[]},
			{"command":"","chords":["Mod+Q"]},7]},
		{"id":"b","title":"B","parent":"a","bindings":[{"command":"host.search","chords":["Mod+Alt+K","Mod+Alt+L"]}],
		 "actions":[{"kind":"action","pluginID":"acme","action":"restart","scope":"plugin","chord":"Mod+Alt+R","revision":"r"}]}]}`)
	require.Equal(t, "macos", selection.Scheme)
	require.Len(t, selection.Bound, 3)
	require.Equal(t, "Mod+Shift+Y", *selection.Bound["host.panel.toggle"])
	require.Equal(t, "Mod+Alt+K", *selection.Bound["host.search"], "the nearest scheme has the last word, and the menu takes the first chord")
	require.Contains(t, selection.Bound, "host.tab.close")
	require.Nil(t, selection.Bound["host.tab.close"], "an entry with no chords is an explicit unbind")

	// A built-in scheme made active has no choices of its own.
	selection = ParseSelection(`{"version":2,"revision":1,"active":"jetbrains","schemes":[]}`)
	require.Equal(t, "jetbrains", selection.Scheme)
	require.Empty(t, selection.Bound)
}

func TestParseSelectionReadsAVersion1DocumentAsTheRootScheme(t *testing.T) {
	selection := ParseSelection(`{"version":1,"revision":3,"bindings":[
		{"kind":"command","command":"host.panel.toggle","chord":"Mod+Shift+Y"},
		{"kind":"command","command":"host.search","chord":null},
		{"kind":"action","pluginID":"acme","action":"restart","scope":"plugin","chord":"Mod+Alt+R","revision":"r"},
		{"kind":"command"},
		7
	]}`)
	require.Equal(t, RootScheme, selection.Scheme)
	require.Len(t, selection.Bound, 2)
	require.Equal(t, "Mod+Shift+Y", *selection.Bound["host.panel.toggle"])
	require.Nil(t, selection.Bound["host.search"])
	require.Contains(t, selection.Bound, "host.search")
}

func TestParseSelectionFallsBackToTheRootScheme(t *testing.T) {
	for name, text := range map[string]string{
		"not json":       "not json",
		"unknown":        `{"version":3,"revision":1,"active":"x","schemes":[]}`,
		"missing active": `{"version":2,"revision":1,"active":"x","schemes":[]}`,
		"a cycle":        `{"version":2,"revision":1,"active":"a","schemes":[{"id":"a","title":"A","parent":"b","bindings":[]},{"id":"b","title":"B","parent":"a","bindings":[]}]}`,
	} {
		require.Equal(t, Selection{Scheme: RootScheme}, ParseSelection(text), name)
	}
}

func TestParseDocumentRefusesAStructureThatIsNotUsable(t *testing.T) {
	scheme := func(fields string) string {
		return `{"version":2,"revision":1,"active":"omniview","schemes":[{` + fields + `}]}`
	}
	valid := `"id":"u","title":"U","parent":"omniview","bindings":[]`
	_, err := ParseDocument(scheme(valid))
	require.NoError(t, err)
	for name, text := range map[string]string{
		"no id":                  scheme(`"title":"U","parent":"omniview","bindings":[]`),
		"a built-in id":          scheme(`"id":"macos","title":"U","parent":"omniview","bindings":[]`),
		"no title":               scheme(`"id":"u","title":" ","parent":"omniview","bindings":[]`),
		"no bindings":            scheme(`"id":"u","title":"U","parent":"omniview"`),
		"an unknown parent":      scheme(`"id":"u","title":"U","parent":"nobody","bindings":[]`),
		"itself as parent":       scheme(`"id":"u","title":"U","parent":"u","bindings":[]`),
		"twice":                  `{"version":2,"revision":1,"active":"omniview","schemes":[{` + valid + `},{` + valid + `}]}`,
		"an active that is none": `{"version":2,"revision":1,"active":"nobody","schemes":[]}`,
		"null schemes":           `{"version":2,"revision":1,"active":"omniview","schemes":null}`,
		"no revision":            `{"version":2,"active":"omniview","schemes":[]}`,
		"version 1":              `{"version":1,"revision":1,"bindings":[]}`,
	} {
		_, err := ParseDocument(text) //nolint:govet // the test reuses err for each step
		require.Error(t, err, name)
	}
}

func TestAChoiceAppliesToTheMenuOnlyInTheContextsItNames(t *testing.T) {
	// host.panel.toggle has one menu row, in the global context.
	choose := func(contexts string) Keymap {
		return NewSelection(ParseSelection(`{"version":2,"revision":1,"active":"u","schemes":[{"id":"u","title":"U","parent":"omniview","bindings":[
			{"command":"host.panel.toggle","chords":["Mod+Shift+Y"]` + contexts + `}]}]}`))
	}
	for name, tc := range map[string]struct {
		contexts string
		chord    string
	}{
		"no contexts":     {"", "Mod+Shift+Y"},
		"the row's":       {`,"contexts":["list","global"]`, "Mod+Shift+Y"},
		"another context": {`,"contexts":["list"]`, "Mod+J"},
	} {
		mode, chord := choose(tc.contexts).Menu("host.panel.toggle", "darwin")
		require.Equal(t, Accelerator, mode, name)
		require.Equal(t, tc.chord, chord, name)
	}
}

func TestACheckRefusesAMenuAcceleratorThatAnotherCommandHas(t *testing.T) {
	menu := map[string]string{"mac": "accelerator"}
	root := Scheme{ID: RootScheme, Commands: map[string]string{"host.a": "A", "host.b": "B"}, Bindings: []Row{
		{Command: "host.a", Context: "global", Chord: "Mod+A", Platform: "mac", Menu: menu},
		{Command: "host.b", Context: "panel", Chord: "Mod+A", Platform: "other"},
	}}
	set := builtins{order: []string{RootScheme}, byID: map[string]Scheme{RootScheme: root}}
	require.NoError(t, set.check(), "another platform")
	root.Bindings[1].Platform = "mac"
	require.Error(t, set.check())
}

// pendingSDKReservation lists the chords of the schemes that the SDK's reserved list (plugin-sdk/pkg/action/chord.go, reservedHostChord) does not hold yet: a plugin could suggest
// them and take a scheme's key. They are for the SDK to add; the test makes a new unreserved chord a decision, not an accident.
//
//nolint:gochecknoglobals // a closed list that nothing writes
var pendingSDKReservation = []string{"Alt+ArrowLeft", "Alt+ArrowRight", "Control+Alt+S", "Control+ArrowLeft", "Control+ArrowRight", "Control+PageDown", "Control+PageUp", "Mod+Shift+A", "Mod+Shift+F12", "Mod+Shift+P", "Mod+T"}

func TestEverySchemeChordIsReservedBySDK(t *testing.T) {
	var unreserved []string
	seen := map[string]bool{}
	for _, id := range SchemeIDs() {
		rows, err := Rows(id)
		require.NoError(t, err)
		for _, row := range rows {
			if seen[row.Chord] {
				continue
			}
			seen[row.Chord] = true
			if err := action.Validate(minimal(row.Chord)); err == nil || !strings.Contains(err.Error(), "reserved by the host") { //nolint:govet // the test reuses err for each step
				unreserved = append(unreserved, row.Chord)
			}
		}
	}
	slices.Sort(unreserved)
	require.Equal(t, pendingSDKReservation, append([]string{}, unreserved...), "unreserved chords of the schemes")
}
