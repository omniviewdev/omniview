package views_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/views"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func viewOf(resourceType string, more ...string) []byte {
	return []byte("format: omniview.view/v1\nkind: detail\ntype: " + resourceType + "\n" + strings.Join(more, "") +
		"sections:\n  - id: machines\n    kind: facts\n    title: Machines\n    rows:\n" +
		"      - {id: weight, label: Weight, value: /spec/weight, cell: number}\n")
}

func typesOf(set views.Set) []string {
	types := make([]string, 0, len(set.Views))
	for _, one := range set.Views {
		types = append(types, one.Type)
	}
	return types
}

func TestABadFileCostsOnlyItself(t *testing.T) {
	set := views.Admit("acme", []views.File{
		{Name: "views/pump.yaml", Data: viewOf("acme:pumps")},
		{Name: "views/bad.yaml", Data: []byte(strings.Replace(string(viewOf("acme:valves")), "label: Weight", "label: One two three four", 1))},
		{Name: "views/gone.yaml", Unread: "The file could not be read."},
		{Name: "views/other.yaml", Data: viewOf("acme:cogs", "provider: acme\n")},
	})
	require.Equal(t, []string{"acme:pumps", "acme:cogs"}, typesOf(set))
	require.Equal(t, "acme", set.Views[1].Provider)
	require.Len(t, set.Refused, 2)
	require.Equal(t, "views/gone.yaml", set.Refused[0].File)
	require.Equal(t, "views/bad.yaml", set.Refused[1].File)
	require.Equal(t, "/sections/0/rows/0/label", set.Refused[1].Path)
	require.Equal(t, 9, set.Refused[1].Line)
	require.NotContains(t, set.Refused[1].Message+set.Refused[1].Hint, "three four")
}

// A file of a later version costs the section with the word that this one does not know, and says so. Where that word
// could mean more than its section, as in the conditions, the file is not drawn.
func TestAWordOfALaterVersionCostsItsSectionAndIsSaid(t *testing.T) {
	later := func(section string) []byte { return append(viewOf("acme:pumps"), section...) }
	set := views.Admit("acme", []views.File{{Name: "views/pump.yaml", Data: later("  - {id: load, kind: sparkline, title: Load}\n")}})
	require.Len(t, set.Views, 1)
	require.Len(t, set.Views[0].Sections, 1)
	require.Equal(t, "machines", set.Views[0].Sections[0].ID)
	require.Len(t, set.Refused, 1)
	require.Equal(t, "views/pump.yaml", set.Refused[0].File)
	require.Equal(t, "This version does not know this kind of section. The section is left out.", set.Refused[0].Message)

	for name, file := range map[string][]byte{
		"an unknown word in the conditions": later("  - {id: c, kind: conditions, only: [Ready]}\n"),
		"a fault beside an unknown word":    later("  - {id: load, kind: sparkline}\n  - {id: t, kind: tags, title: Labels}\n"),
		"another plugin's type":             append(viewOf("other:things", "provider: other\n"), "  - {id: load, kind: sparkline}\n"...),
	} {
		refused := views.Admit("acme", []views.File{{Name: "views/pump.yaml", Data: file}})
		require.Empty(t, refused.Views, name)
		require.NotEmpty(t, refused.Refused, name)
		for _, one := range refused.Refused {
			require.NotContains(t, one.Message, "left out", name)
		}
	}
}

// No catalog is asked: a type that nothing serves today waits, and is no fault of the file.
func TestATypeThatNothingServesIsAdmitted(t *testing.T) {
	set := views.Admit("acme", []views.File{{Name: "views/later.yaml", Data: viewOf("acme:not-yet", "representations: [v9]\n")}})
	require.Empty(t, set.Refused)
	require.Equal(t, []string{"v9"}, set.Views[0].Representations)
}

// A plugin that names another as the provider of the type is not drawn, whatever it names.
func TestAViewOfAnotherPluginsTypeIsNotAdmitted(t *testing.T) {
	set := views.Admit("acme", []views.File{{Name: "views/pod.yaml", Data: viewOf("other:things", "provider: other\n")}})
	require.Empty(t, set.Views)
	require.Len(t, set.Refused, 1)
	require.Equal(t, "/provider", set.Refused[0].Path)
}

func TestTheSeventeenthFileIsRefused(t *testing.T) {
	files := make([]views.File, 17)
	for i := range files {
		files[i] = views.File{Name: fmt.Sprintf("views/%02d.yaml", i), Data: viewOf(fmt.Sprintf("acme:t%d", i))}
	}
	set := views.Admit("acme", files)
	require.Len(t, set.Views, 16)
	require.Len(t, set.Refused, 1)
	require.Equal(t, "views/16.yaml", set.Refused[0].File)
}

// Some sentences of a check name a file, and a manifest's path may hold a mark that turns the line around.
func TestNoSentenceOfARefusalHoldsADirectionMark(t *testing.T) {
	marked := "views/\u202epump.yaml"
	set := views.Admit("acme", []views.File{
		{Name: marked, Data: viewOf("acme:pumps")},
		{Name: "views/again.yaml", Data: viewOf("acme:pumps")},
	})
	require.Len(t, set.Refused, 1)
	require.Contains(t, set.Refused[0].Hint, "views/pump.yaml")
	require.NotContains(t, set.Refused[0].Hint+set.Refused[0].Message, "\u202e")
}

func TestTheStoreSaysOnlyWhatChanged(t *testing.T) {
	store := new(views.Store)
	require.Empty(t, store.List().Views)
	_, changed := store.Remove("zeta")
	require.False(t, changed)

	revision, changed := store.Put("zeta", views.Admit("zeta", []views.File{{Name: "v.yaml", Data: viewOf("zeta:a")}}))
	require.True(t, changed)
	_, changed = store.Put("zeta", views.Admit("zeta", []views.File{{Name: "v.yaml", Data: viewOf("zeta:a")}}))
	require.False(t, changed, "the same files again")
	next, changed := store.Put("acme", views.Admit("acme", []views.File{{Name: "v.yaml", Data: viewOf("acme:b")}}))
	require.True(t, changed)
	require.Greater(t, next, revision)

	listing := store.List()
	require.Equal(t, next, listing.Revision)
	require.Equal(t, []string{"acme", "zeta"}, []string{listing.Views[0].Provider, listing.Views[1].Provider})

	_, changed = store.Remove("zeta")
	require.True(t, changed)
	require.Len(t, store.List().Views, 1)
}

// A plugin whose files are still to be read is named until they are, also where they give nothing.
func TestAnAwaitedPluginIsNamedUntilItsSetIsPut(t *testing.T) {
	store := new(views.Store)
	require.NotNil(t, store.List().Pending)
	first, changed := store.Await("zeta")
	require.True(t, changed)
	_, changed = store.Await("zeta")
	require.False(t, changed)
	_, _ = store.Await("acme")
	require.Equal(t, []string{"acme", "zeta"}, store.List().Pending)

	next, changed := store.Put("zeta", views.Set{Views: nil, Refused: nil})
	require.True(t, changed)
	require.Greater(t, next, first)
	_, changed = store.Remove("acme")
	require.True(t, changed)
	require.Empty(t, store.List().Pending)
}

// windows admits the calls that a window made, the native one and the page of a browser alike, and no other.
type windows struct{ made bool }

func (w windows) AdmitCaller(context.Context) (invocation.WindowIdentity, *invocation.Scope, error) {
	var identity invocation.WindowIdentity
	if !w.made {
		return identity, nil, invocation.ErrWindowUnavailable
	}
	return identity, invocation.NewScope(invocation.KindWindow), nil
}

// A page in a browser (server mode) is admitted as a window, though the host did not create it: it reads the views.
func TestOnlyAWindowReadsTheViews(t *testing.T) {
	store := new(views.Store)
	_, err := views.NewService(store, windows{made: false}).List(t.Context())
	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
	listing, err := views.NewService(store, windows{made: true}).List(t.Context())
	require.NoError(t, err)
	require.NotNil(t, listing.Views)
	require.NotNil(t, listing.Refused)
}
