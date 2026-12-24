package settings

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	categories "github.com/omniviewdev/omniview/internal/settings"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

func keymapService(t *testing.T) *Service {
	t.Helper()
	service, err := Initialize(Options{
		Store:      openStore(t),
		Categories: []pkgsettings.Category{categories.Keymap, categories.Layout},
		Guards: map[string]Guard{
			categories.KeymapBindings: categories.GuardKeymap,
			categories.LayoutDocument: categories.GuardLayout(),
		},
	})
	require.NoError(t, err)
	return service
}

const (
	keymapAt1 = `{"version":2,"revision":1,"active":"mine","schemes":[{"id":"mine","title":"Mine","parent":"omniview","bindings":[{"command":"host.panel.toggle","chords":["Mod+Shift+Y"]}]}]}`
	layoutAt1 = `{"version":1,"revision":1,"lists":{},"details":{},"chrome":{}}`
)

// A commit of the keyboard bindings says that the keymap category changed, so that a window that reads another category is not woken by it, and the keymap is not woken by theirs.
func TestAKeymapCommitTellsEveryWindowThatOnlyTheKeymapCategoryChanged(t *testing.T) {
	service := keymapService(t)
	var told []Change
	service.SetChangeHandler(func(change Change) { told = append(told, change) })
	scope := Scope{Kind: hostScopeKind}

	_, err := service.Commit(scope, map[string]any{categories.KeymapBindings: keymapAt1})
	require.NoError(t, err)
	_, err = service.Commit(scope, map[string]any{categories.KeymapBindings: `{"version":2,"revision":1,"active":"omniview","schemes":[]}`})
	require.Equal(t, codes.Aborted, status.Code(err))
	_, err = service.Commit(scope, map[string]any{categories.LayoutDocument: layoutAt1})
	require.NoError(t, err)

	require.Equal(t, []Change{
		{Scope: scope, Categories: []string{"keymap"}},
		{Scope: scope, Categories: []string{"layout"}},
	}, told, "a taken keymap commit names the keymap and nothing else, a refused one tells no one, and the layout's commit does not name the keymap")
}

// A commit that writes to both says both, once each, in order.
func TestACommitOfTheKeymapAndAnotherCategoryNamesBoth(t *testing.T) {
	service := keymapService(t)
	var told []Change
	service.SetChangeHandler(func(change Change) { told = append(told, change) })
	scope := Scope{Kind: hostScopeKind}

	_, err := service.Commit(scope, map[string]any{categories.LayoutDocument: layoutAt1, categories.KeymapBindings: keymapAt1})
	require.NoError(t, err)

	require.Equal(t, []Change{{Scope: scope, Categories: []string{"keymap", "layout"}}}, told)
}
