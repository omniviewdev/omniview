package categories

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/internal/keymap"
)

func TestTheKeymapDocumentIsAnEnvelopeAndNothingMore(t *testing.T) {
	scheme := `{"id":"u","title":"U","parent":"macos","bindings":[7,{"kind":"command"},{"command":"host.a","chords":[]}]}`
	for name, text := range map[string]string{
		"the default":            keymapDefaultDocument,
		"entries it cannot read": `{"version":2,"revision":4,"active":"u","schemes":[` + scheme + `]}`,
		"a built-in active":      `{"version":2,"revision":4,"active":"vscode","schemes":[]}`,
	} {
		require.True(t, validateKeymapDocument(text).Valid, name)
	}
	at := func(revision string) string {
		return `{"version":2,"revision":` + revision + `,"active":"omniview","schemes":[]}`
	}
	for name, text := range map[string]string{
		"not json":          `not json`,
		"version 1":         `{"version":1,"revision":0,"bindings":[]}`,
		"another version":   `{"version":3,"revision":0,"active":"omniview","schemes":[]}`,
		"no revision":       `{"version":2,"active":"omniview","schemes":[]}`,
		"a fraction":        at("1.5"),
		"negative":          at("-1"),
		"too far":           at("9007199254740993"),
		"no active":         `{"version":2,"revision":0,"schemes":[]}`,
		"no list":           `{"version":2,"revision":0,"active":"omniview"}`,
		"null list":         `{"version":2,"revision":0,"active":"omniview","schemes":null}`,
		"an unknown active": `{"version":2,"revision":0,"active":"nobody","schemes":[]}`,
		"a built-in id":     `{"version":2,"revision":0,"active":"omniview","schemes":[{"id":"vscode","title":"U","parent":"omniview","bindings":[]}]}`,
		"an unknown parent": `{"version":2,"revision":0,"active":"omniview","schemes":[{"id":"u","title":"U","parent":"zzz","bindings":[]}]}`,
		"more than 256 KiB": `{"version":2,"revision":0,"active":"omniview","schemes":[{"id":"u","title":"U","parent":"omniview","bindings":["` + strings.Repeat("x", 256<<10) + `"]}]}`,
	} {
		require.False(t, validateKeymapDocument(text).Valid, name)
	}
	require.False(t, validateKeymapDocument(7).Valid)
}

func TestTheKeymapGuardTakesTheNextRevisionOnly(t *testing.T) {
	at := func(revision string) string {
		return `{"version":2,"revision":` + revision + `,"active":"omniview","schemes":[]}`
	}
	require.NoError(t, GuardKeymap(keymapDefaultDocument, at("1")))
	require.NoError(t, GuardKeymap(at("41"), at("42")))
	for name, proposed := range map[string]string{"the same": at("41"), "an older one": at("40"), "two ahead": at("43")} {
		err := GuardKeymap(at("41"), proposed)
		require.Equal(t, codes.Aborted, status.Code(err), name)
	}
	require.Equal(t, codes.InvalidArgument, status.Code(GuardKeymap(at("0"), "not json")))
	require.Equal(t, codes.InvalidArgument, status.Code(GuardKeymap(at("0"), 5)))
	// A stored value that cannot be read is revision 0: the first commit of a window is revision 1.
	require.NoError(t, GuardKeymap("damaged", at("1")))
}

func migrated(t *testing.T, text string) (string, bool) {
	t.Helper()
	values, changed := MigrateKeymapValues(map[string]any{"bindings": text, "other": 1})
	require.Equal(t, 1, values["other"])
	document, _ := values["bindings"].(string)
	return document, changed
}

func TestMigrationKeepsEveryV1ChordInTheCustomScheme(t *testing.T) {
	document, changed := migrated(t, `{"version":1,"revision":7,"bindings":[
		{"kind":"command","command":"host.panel.toggle","chord":"Mod+Shift+Y"},
		{"kind":"command","command":"host.search","chord":null},
		{"kind":"action","pluginID":"acme","action":"restart","scope":"plugin","chord":"Mod+Alt+R","revision":"r"},
		{"kind":"command","command":"host.twice","chord":"Mod+1"},
		{"kind":"command","command":"host.twice","chord":"Mod+2"},
		7
	]}`)
	require.True(t, changed)
	require.JSONEq(t, `{"version":2,"revision":7,"active":"custom","schemes":[{"id":"custom","title":"Custom","parent":"omniview",
		"bindings":[{"command":"host.panel.toggle","chords":["Mod+Shift+Y"]},{"command":"host.search","chords":[]}],
		"actions":[{"kind":"action","pluginID":"acme","action":"restart","scope":"plugin","chord":"Mod+Alt+R","revision":"r"}]}]}`, document)
	require.True(t, validateKeymapDocument(document).Valid)
	require.NoError(t, GuardKeymap(document, `{"version":2,"revision":8,"active":"omniview","schemes":[]}`))

	selection := keymap.ParseSelection(document)
	require.Equal(t, keymap.RootScheme, selection.Scheme)
	require.Equal(t, "Mod+Shift+Y", *selection.Bound["host.panel.toggle"])
	require.Nil(t, selection.Bound["host.search"])
	require.Contains(t, selection.Bound, "host.search")
}

func TestMigrationOfAnEmptyDocumentActivatesTheRootScheme(t *testing.T) {
	document, changed := migrated(t, `{"version":1,"revision":0,"bindings":[]}`)
	require.True(t, changed)
	require.JSONEq(t, `{"version":2,"revision":0,"active":"omniview","schemes":[]}`, document)
	require.True(t, validateKeymapDocument(document).Valid)
}

func TestMigrationLeavesOtherValuesAlone(t *testing.T) {
	for name, text := range map[string]string{
		"already version 2": `{"version":2,"revision":1,"active":"omniview","schemes":[]}`,
		"not a document":    `damaged`,
		"no list":           `{"version":1,"revision":1}`,
	} {
		document, changed := migrated(t, text)
		require.False(t, changed, name)
		require.Equal(t, text, document, name)
	}
	values := map[string]any{}
	_, changed := MigrateKeymapValues(values)
	require.False(t, changed)
}

func TestTheKeymapCategoryIsTheKeyboardPage(t *testing.T) {
	require.Equal(t, "keymap", Keymap.ID)
	require.Equal(t, "Keymap", Keymap.Label)
	require.Empty(t, Keymap.Description)
	require.Equal(t, KeymapBindings, Keymap.ID+"."+Keymap.Settings["bindings"].ID)
	defaultDocument, ok := Keymap.Settings["bindings"].Default.(string)
	require.True(t, ok)
	require.JSONEq(t, keymapDefaultDocument, defaultDocument)
}

func TestMigrationIgnoresADamagedTwinOfAValidBinding(t *testing.T) {
	document, changed := migrated(t, `{"version":1,"revision":2,"bindings":[
		{"kind":"command","command":"host.panel.toggle","chord":"Mod+Shift+Y"},
		{"kind":"command","command":"host.panel.toggle","chord":"Mod+Shift+Nonsense"},
		{"kind":"command","command":"host.damaged","chord":"Hyper+Q"}
	]}`)
	require.True(t, changed)
	require.JSONEq(t, `{"version":2,"revision":2,"active":"custom","schemes":[{"id":"custom","title":"Custom","parent":"omniview",
		"bindings":[{"command":"host.panel.toggle","chords":["Mod+Shift+Y"]}]}]}`, document)
}
