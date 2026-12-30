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
	existing := map[string]any{"theme": "plugin:retired/family/night", "glass": false, "density": "compact"}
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
	require.Equal(t, "system-dark", got.Preferences.ThemeDark)
	require.Equal(t, "system-light", got.Preferences.ThemeLight)
	require.Equal(t, existing["glass"], got.Preferences.Glass)
	require.Equal(t, existing["density"], got.Preferences.Density)
	stored, err := store.LoadCategory("appearance")
	require.NoError(t, err)
	existing["themeMode"] = "fixed"
	require.Equal(t, existing, stored, "a chosen theme stays on screen now that the default follows the system")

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
		if request.Glass && applied.Load() == false {
			close(applying)
			<-finishApply
		}
		applied.Store(request.Glass)
	}, func(context.Context) AppearanceMaterial {
		shown, _ := applied.Load().(bool)
		if first.CompareAndSwap(false, true) {
			close(reading)
			<-finishRead
		}
		return AppearanceMaterial{Glass: shown, Available: true}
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
	_, err = s.Commit(hostScope(), map[string]any{"appearance.glass": false})
	close(finishRead)
	require.NoError(t, err)
	got := <-read
	require.NoError(t, got.err)
	require.False(t, got.snapshot.Preferences.Glass)
	require.False(t, got.snapshot.Material.Glass)

	committed := make(chan error, 1)
	go func() {
		_, commitErr := s.Commit(hostScope(), map[string]any{"appearance.glass": true})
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
	require.True(t, updated.Preferences.Glass)
	require.True(t, updated.Material.Glass)
	require.Greater(t, updated.Revision, got.snapshot.Revision)
}

// A person who reduces transparency gets an opaque window from the native side at once, keeps the material they chose, and gets it back when they turn the setting off.
func TestReduceTransparencyMakesTheNativeWindowOpaqueAndKeepsTheChoice(t *testing.T) {
	s, err := Initialize(Options{Store: openStore(t), Categories: []pkgsettings.Category{coresettings.Appearance}})
	require.NoError(t, err)
	var requests []AppearanceRequest
	s.SetupAppearance(func(r AppearanceRequest) { requests = append(requests, r) }, func(context.Context) AppearanceMaterial { return AppearanceMaterial{} }, func(uint64) {})
	s.SetApplyHandler(func(_ string, values map[string]any) error { s.ApplyAppearance(values); return nil })

	require.True(t, requests[len(requests)-1].Glass)

	_, err = s.Commit(hostScope(), map[string]any{"appearance.reduceTransparency": true})
	require.NoError(t, err)
	require.False(t, requests[len(requests)-1].Glass, "the native window stops being see-through")
	got, err := s.getAppearance(t.Context())
	require.NoError(t, err)
	require.True(t, got.Preferences.ReduceTransparency)
	require.True(t, got.Preferences.Glass, "the person's choice is kept")

	_, err = s.Commit(hostScope(), map[string]any{"appearance.reduceTransparency": false})
	require.NoError(t, err)
	require.True(t, requests[len(requests)-1].Glass)
	got, err = s.getAppearance(t.Context())
	require.NoError(t, err)
	require.False(t, got.Preferences.ReduceTransparency)
}
