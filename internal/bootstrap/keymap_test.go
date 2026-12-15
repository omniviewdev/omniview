package bootstrap

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/internal/keymap"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// A commit of the keyboard bindings tells the native menu what a person bound for host commands: the menu follows the category.
func TestKeymapCommitsReachTheMenu(t *testing.T) {
	store, err := settingsstore.Open(filepath.Join(t.TempDir(), "settings.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	service, err := settingsservice.Initialize(settingsservice.Options{
		Store:      store,
		Categories: []pkgsettings.Category{coresettings.Keymap},
		Guards:     map[string]settingsservice.Guard{coresettings.KeymapBindings: coresettings.GuardKeymap},
	})
	require.NoError(t, err)
	var told []keymap.Bound
	bootstrap := &Service{Settings: service, Keymap: func(bound keymap.Bound) { told = append(told, bound) }}
	bootstrap.attachSettingsEffects(context.Background())
	binding := &settingsservice.Binding{Service: service}

	document := `{"version":1,"revision":1,"bindings":[{"kind":"command","command":"host.panel.toggle","chord":"Mod+Shift+Y"},{"kind":"command","command":"host.search","chord":null}]}`
	result, err := binding.Commit(settingsservice.Scope{Kind: "host"}, map[string]any{coresettings.KeymapBindings: document})
	require.NoError(t, err)
	require.True(t, result.Applied)
	require.Len(t, told, 1)
	require.Equal(t, "Mod+Shift+Y", *told[0]["host.panel.toggle"])
	require.Nil(t, told[0]["host.search"])
	mode, chord := keymap.New(told[0]).Menu("host.panel.toggle", "darwin")
	require.Equal(t, keymap.Accelerator, mode)
	require.Equal(t, "Mod+Shift+Y", chord)

	// A window that was behind is refused by the guard, and the menu is not told.
	_, err = binding.Commit(settingsservice.Scope{Kind: "host"}, map[string]any{coresettings.KeymapBindings: `{"version":1,"revision":1,"bindings":[]}`})
	require.Error(t, err)
	require.Len(t, told, 1)
}

// The menu is built again for a commit that wrote to the keymap category and for no other: the settings event of any other commit leaves it as it is, and the event of the keymap's names the keymap alone.
func TestOnlyACommitOfTheKeymapBuildsTheMenuAgain(t *testing.T) {
	store, err := settingsstore.Open(filepath.Join(t.TempDir(), "settings.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	service, err := settingsservice.Initialize(settingsservice.Options{
		Store:      store,
		Categories: []pkgsettings.Category{coresettings.Keymap, coresettings.Layout},
		Guards: map[string]settingsservice.Guard{
			coresettings.KeymapBindings: coresettings.GuardKeymap,
			coresettings.LayoutDocument: coresettings.GuardLayout(),
		},
	})
	require.NoError(t, err)
	rebuilt := 0
	bootstrap := &Service{Settings: service, Keymap: func(keymap.Bound) { rebuilt++ }}
	bootstrap.attachSettingsEffects(context.Background())
	var told []settingsservice.Change
	service.SetChangeHandler(func(change settingsservice.Change) { told = append(told, change) })
	binding := &settingsservice.Binding{Service: service}
	host := settingsservice.Scope{Kind: "host"}
	commit := func(values map[string]any) {
		t.Helper()
		result, commitErr := binding.Commit(host, values)
		require.NoError(t, commitErr)
		require.True(t, result.Applied)
	}

	commit(map[string]any{coresettings.LayoutDocument: `{"version":1,"revision":1,"lists":{},"details":{},"chrome":{}}`})
	require.Equal(t, 0, rebuilt, "a commit of another category does not build the menu again")
	require.Equal(t, []settingsservice.Change{{Scope: host, Categories: []string{"layout"}}}, told)

	commit(map[string]any{coresettings.KeymapBindings: `{"version":1,"revision":1,"bindings":[]}`})
	require.Equal(t, 1, rebuilt)
	require.Equal(t, settingsservice.Change{Scope: host, Categories: []string{"keymap"}}, told[1])

	commit(map[string]any{
		coresettings.KeymapBindings: `{"version":1,"revision":2,"bindings":[]}`,
		coresettings.LayoutDocument: `{"version":1,"revision":2,"lists":{},"details":{},"chrome":{}}`,
	})
	require.Equal(t, 2, rebuilt, "a commit that wrote to the keymap among others builds the menu once")
	require.Equal(t, settingsservice.Change{Scope: host, Categories: []string{"keymap", "layout"}}, told[2])
}
