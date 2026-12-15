package categories

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestTheKeymapDocumentIsAnEnvelopeAndNothingMore(t *testing.T) {
	for name, text := range map[string]string{
		"the default":            keymapDefaultDocument,
		"entries it cannot read": `{"version":1,"revision":4,"bindings":[7,{"kind":"command"},{"kind":"unknown"}]}`,
	} {
		require.True(t, validateKeymapDocument(text).Valid, name)
	}
	for name, text := range map[string]string{
		"not json":          `not json`,
		"another version":   `{"version":2,"revision":0,"bindings":[]}`,
		"no revision":       `{"version":1,"bindings":[]}`,
		"a fraction":        `{"version":1,"revision":1.5,"bindings":[]}`,
		"negative":          `{"version":1,"revision":-1,"bindings":[]}`,
		"too far":           `{"version":1,"revision":9007199254740993,"bindings":[]}`,
		"no list":           `{"version":1,"revision":0}`,
		"null list":         `{"version":1,"revision":0,"bindings":null}`,
		"an object":         `{"version":1,"revision":0,"bindings":{}}`,
		"more than 256 KiB": `{"version":1,"revision":0,"bindings":["` + strings.Repeat("x", 256<<10) + `"]}`,
	} {
		require.False(t, validateKeymapDocument(text).Valid, name)
	}
	require.False(t, validateKeymapDocument(7).Valid)
}

func TestTheKeymapGuardTakesTheNextRevisionOnly(t *testing.T) {
	at := func(revision string) string { return `{"version":1,"revision":` + revision + `,"bindings":[]}` }
	require.NoError(t, GuardKeymap(keymapDefaultDocument, at("1")))
	require.NoError(t, GuardKeymap(at("41"), at("42")))
	for name, proposed := range map[string]string{"the same": at("41"), "an older one": at("40"), "two ahead": at("43")} {
		err := GuardKeymap(at("41"), proposed)
		require.Equal(t, codes.Aborted, status.Code(err), name)
	}
	require.Equal(t, codes.InvalidArgument, status.Code(GuardKeymap(at("0"), "not json")))
	require.Equal(t, codes.InvalidArgument, status.Code(GuardKeymap(at("0"), 5)))
	require.Equal(t, codes.InvalidArgument, status.Code(GuardKeymap(at("0"), `{"version":1,"revision":1,"bindings":["`+strings.Repeat("x", 256<<10)+`"]}`)))
	// A stored value that cannot be read is revision 0: the first commit of a window is revision 1.
	require.NoError(t, GuardKeymap("damaged", at("1")))
}

func TestTheKeymapCategoryIsTheKeyboardPage(t *testing.T) {
	require.Equal(t, "keymap", Keymap.ID)
	require.Equal(t, "Keyboard", Keymap.Label)
	require.Empty(t, Keymap.Description)
	require.Equal(t, KeymapBindings, Keymap.ID+"."+Keymap.Settings["bindings"].ID)
	defaultDocument, ok := Keymap.Settings["bindings"].Default.(string)
	require.True(t, ok)
	require.JSONEq(t, keymapDefaultDocument, defaultDocument)
}
