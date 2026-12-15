//go:build ui_next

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
