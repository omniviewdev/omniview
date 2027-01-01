package bootstrap

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

func TestAppearanceBootAndCommittedEffects(t *testing.T) {
	store, err := settingsstore.Open(filepath.Join(t.TempDir(), "settings.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	require.NoError(t, store.SaveCategory("appearance", map[string]any{
		"transparency": 45, "motion": "reduced", "tabLabels": "short",
		"density": "loose", // Rejected during hydration, before any window sees it.
	}))
	category := coresettings.Appearance
	category.Settings = maps.Clone(category.Settings)
	category.Settings["future"] = pkgsettings.Setting{ID: "future", Type: pkgsettings.Password, Default: "private-example", Sensitive: true}
	service, err := settingsservice.Initialize(settingsservice.Options{Store: store, Categories: []pkgsettings.Category{category}})
	require.NoError(t, err)
	var applied []settingsservice.AppearanceRequest
	var notifications []uint64
	material := settingsservice.AppearanceMaterial{Reason: "unsupported"}
	service.SetupAppearance(
		func(request settingsservice.AppearanceRequest) { applied = append(applied, request) },
		func(context.Context) settingsservice.AppearanceMaterial { return material },
		func(revision uint64) { notifications = append(notifications, revision) },
	)
	bootstrap := &Service{Settings: service}
	bootstrap.attachSettingsEffects(context.Background())
	binding := &settingsservice.Binding{Service: service}
	read := func() settingsservice.AppearanceSnapshot {
		t.Helper()
		snapshot, readErr := binding.GetAppearance(context.Background())
		require.NoError(t, readErr)
		return snapshot
	}
	commit := func(key string, value any) {
		t.Helper()
		result, commitErr := binding.Commit(t.Context(), settingsservice.Scope{Kind: "host"}, map[string]any{"appearance." + key: value})
		require.NoError(t, commitErr)
		require.True(t, result.Applied)
	}
	initial := read()
	require.Equal(t, 45, initial.Preferences.Transparency)
	require.Equal(t, "short", initial.Preferences.TabLabels)
	require.Equal(t, "comfortable", initial.Preferences.Density)
	require.Equal(t, "reduced", initial.Preferences.Motion)
	require.Equal(t, material, initial.Material)
	require.Equal(t, []settingsservice.AppearanceRequest{{Glass: true, Theme: "system-dark", ThemeMode: "system", ThemeDark: "system-dark", ThemeLight: "system-light"}}, applied)
	wire, err := json.Marshal(initial)
	require.NoError(t, err)
	require.NotContains(t, string(wire), "private-example")
	require.NotContains(t, string(wire), "future")

	// Independent windows commit only their own scalar, over the same durable store.
	commit("tabLabels", "icon")
	commit("density", "compact")
	paint := read()
	require.Equal(t, initial.Revision+2, paint.Revision)
	require.Equal(t, "icon", paint.Preferences.TabLabels)
	require.Equal(t, "compact", paint.Preferences.Density)
	require.Len(t, applied, 1, "what a page draws is not native work")
	commit("tabLabels", "icon")
	commit("future", "another-private-example")
	require.Equal(t, paint, read(), "unrelated and identical changes do not invalidate the projection")
	require.Equal(t, []uint64{initial.Revision + 1, paint.Revision}, notifications)
	commit("motion", "normal")
	normal := read()
	require.Equal(t, "normal", normal.Preferences.Motion)
	require.Equal(t, paint.Revision+1, normal.Revision)
	require.Equal(t, []uint64{initial.Revision + 1, paint.Revision, normal.Revision}, notifications)
	require.Len(t, applied, 1, "changing motion notifies every window without reapplying native materials")
	commit("transparency", 78)
	require.Equal(t, 80, read().Preferences.Transparency, "a value between two steps of the slider")
	require.Len(t, applied, 1, "how much shows is drawn by the page: the material behind it stays")
	commit("transparency", 0)
	require.Len(t, applied, 2)
	require.False(t, applied[1].Glass)

	beforeOverride := read()
	material = settingsservice.AppearanceMaterial{ForcedOpaque: true, Reason: "accessibility"}
	service.AppearanceChanged()
	override := read()
	require.Greater(t, override.Revision, beforeOverride.Revision)
	require.Equal(t, beforeOverride.Preferences, override.Preferences)
	require.Equal(t, material, override.Material)
	saved, err := store.LoadCategory("appearance")
	require.NoError(t, err)
	require.EqualValues(t, 0, saved["transparency"])
	require.Equal(t, "icon", saved["tabLabels"])
	require.Equal(t, "normal", saved["motion"])

	_, err = binding.Commit(t.Context(), settingsservice.Scope{Kind: "host"}, map[string]any{"appearance.density": "loose"})
	require.Error(t, err)
	require.NoError(t, store.Close())
	_, err = binding.Commit(t.Context(), settingsservice.Scope{Kind: "host"}, map[string]any{"appearance.transparency": 60})
	require.Error(t, err)
	require.Equal(t, override, read(), "rejected and failed writes do not change committed paint")
	require.Len(t, applied, 2)
}
