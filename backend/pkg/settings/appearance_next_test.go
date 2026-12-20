//go:build ui_next

package settings

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	coresettings "github.com/omniviewdev/omniview/internal/settings"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

func TestAppearanceThemeSlotsPreserveSavedFixedTheme(t *testing.T) {
	store := openStore(t)
	existing := map[string]any{"theme": "plugin:retired/family/night", "windowMaterial": "glass", "density": "compact"}
	require.NoError(t, store.SaveCategory("appearance", existing))
	s, err := Initialize(Options{
		Store: store, Categories: []pkgsettings.Category{coresettings.Appearance},
		Migrations: map[string]Migration{"appearance": coresettings.MigrateAppearanceValues},
	})
	require.NoError(t, err)
	s.SetupAppearance(func(AppearanceRequest) {}, func(context.Context) AppearanceMaterial { return AppearanceMaterial{} }, func(uint64) {})
	s.SetApplyHandler(func(_ string, values map[string]any) error { s.ApplyAppearance(values); return nil })

	got, err := s.getAppearance(t.Context())
	require.NoError(t, err)
	require.Equal(t, "fixed", got.Preferences.ThemeMode)
	require.Equal(t, existing["theme"], got.Preferences.Theme)
	require.Equal(t, "void", got.Preferences.ThemeDark)
	require.Equal(t, "light", got.Preferences.ThemeLight)
	require.Equal(t, existing["windowMaterial"], got.Preferences.WindowMaterial)
	require.Equal(t, existing["density"], got.Preferences.Density)
	stored, err := store.LoadCategory("appearance")
	require.NoError(t, err)
	require.Equal(t, existing, stored, "introducing the slots must not rewrite saved values")

	_, err = s.Commit(hostScope(), map[string]any{
		"appearance.themeMode":  "system",
		"appearance.themeDark":  "plugin:one/family/night",
		"appearance.themeLight": "plugin:two/family/day",
	})
	require.NoError(t, err)
	require.False(t, s.MatchesThemeSelection(ThemeSelection{ID: got.Preferences.Theme}))
	require.False(t, s.MatchesThemeSelection(ThemeSelection{ID: "plugin:one/family/night", Scheme: "light"}))
	require.True(t, s.MatchesThemeSelection(ThemeSelection{ID: "plugin:one/family/night", Scheme: "dark"}))
	require.True(t, s.MatchesThemeSelection(ThemeSelection{ID: "plugin:two/family/day", Scheme: "light", HighContrast: true}))

	_, err = s.Commit(hostScope(), map[string]any{"appearance.themeMode": "fixed"})
	require.NoError(t, err)
	got, err = s.getAppearance(t.Context())
	require.NoError(t, err)
	require.Equal(t, existing["theme"], got.Preferences.Theme)
	require.Equal(t, "plugin:one/family/night", got.Preferences.ThemeDark)
	require.Equal(t, "plugin:two/family/day", got.Preferences.ThemeLight)
	require.True(t, s.MatchesThemeSelection(ThemeSelection{ID: got.Preferences.Theme}))
}

// A getter that began before a commit cannot publish the old native material under
// the new revision. A reader that arrives mid-apply can cancel while native UI is busy.
func TestAppearanceReadsAcrossNativePublication(t *testing.T) {
	s, err := Initialize(Options{Store: openStore(t), Categories: []pkgsettings.Category{coresettings.Appearance}})
	require.NoError(t, err)
	var applied atomic.Value
	var first atomic.Bool
	reading, finishRead := make(chan struct{}), make(chan struct{})
	applying, finishApply := make(chan struct{}), make(chan struct{})
	s.SetupAppearance(func(request AppearanceRequest) {
		if request.WindowMaterial == "translucent" {
			close(applying)
			<-finishApply
		}
		applied.Store(request.WindowMaterial)
	}, func(context.Context) AppearanceMaterial {
		material, _ := applied.Load().(string)
		if first.CompareAndSwap(false, true) {
			close(reading)
			<-finishRead
		}
		return AppearanceMaterial{Effective: material, Glass: true, Translucent: true}
	}, func(uint64) {})
	s.SetApplyHandler(func(_ string, values map[string]any) error { s.ApplyAppearance(values); return nil })
	type answer struct {
		snapshot AppearanceSnapshot
		err      error
	}
	read := make(chan answer, 1)
	go func() {
		snapshot, readErr := s.getAppearance(context.Background())
		read <- answer{snapshot, readErr}
	}()
	<-reading
	_, err = s.Commit(hostScope(), map[string]any{"appearance.windowMaterial": "glass"})
	close(finishRead)
	require.NoError(t, err)
	got := <-read
	require.NoError(t, got.err)
	require.Equal(t, "glass", got.snapshot.Preferences.WindowMaterial)
	require.Equal(t, "glass", got.snapshot.Material.Effective)

	committed := make(chan error, 1)
	go func() {
		_, commitErr := s.Commit(hostScope(), map[string]any{"appearance.windowMaterial": "translucent"})
		committed <- commitErr
	}()
	<-applying
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, readErr := s.getAppearance(ctx)
	close(finishApply)
	require.ErrorIs(t, readErr, context.Canceled)
	require.NoError(t, <-committed)
	updated, err := s.getAppearance(context.Background())
	require.NoError(t, err)
	require.Equal(t, "translucent", updated.Preferences.WindowMaterial)
	require.Equal(t, "translucent", updated.Material.Effective)
	require.Greater(t, updated.Revision, got.snapshot.Revision)
}

// A person who reduces transparency gets an opaque window from the native side at once, keeps the material they chose, and gets it back when they turn the setting off.
func TestReduceTransparencyMakesTheNativeWindowOpaqueAndKeepsTheChoice(t *testing.T) {
	s, err := Initialize(Options{Store: openStore(t), Categories: []pkgsettings.Category{coresettings.Appearance}})
	require.NoError(t, err)
	var requests []AppearanceRequest
	s.SetupAppearance(func(r AppearanceRequest) { requests = append(requests, r) }, func(context.Context) AppearanceMaterial { return AppearanceMaterial{} }, func(uint64) {})
	s.SetApplyHandler(func(_ string, values map[string]any) error { s.ApplyAppearance(values); return nil })

	_, err = s.Commit(hostScope(), map[string]any{"appearance.windowMaterial": "glass"})
	require.NoError(t, err)
	require.Equal(t, "glass", requests[len(requests)-1].WindowMaterial)

	_, err = s.Commit(hostScope(), map[string]any{"appearance.reduceTransparency": true})
	require.NoError(t, err)
	require.Equal(t, "opaque", requests[len(requests)-1].WindowMaterial, "the native window stops being see-through")
	got, err := s.getAppearance(t.Context())
	require.NoError(t, err)
	require.True(t, got.Preferences.ReduceTransparency)
	require.Equal(t, "glass", got.Preferences.WindowMaterial, "the person's choice is kept")

	_, err = s.Commit(hostScope(), map[string]any{"appearance.reduceTransparency": false})
	require.NoError(t, err)
	require.Equal(t, "glass", requests[len(requests)-1].WindowMaterial)
	got, err = s.getAppearance(t.Context())
	require.NoError(t, err)
	require.False(t, got.Preferences.ReduceTransparency)
}
