package settings

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	categories "github.com/omniviewdev/omniview/internal/settings"
	"github.com/omniviewdev/omniview/internal/settings/store"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// A start of the application on dir, as backend/host does it: the switch as the person sees it, and whether icons may be
// downloaded.
type artworkStart struct {
	service *Service
	hold    *categories.ArtworkHold
}

func startArtwork(t *testing.T, dir string) artworkStart {
	t.Helper()
	saved, _ := store.Open(filepath.Join(dir, "settings.db"))
	t.Cleanup(func() { _ = saved.Close() })
	service, err := Initialize(Options{Store: saved, Categories: []pkgsettings.Category{categories.ResourceVisuals}})
	require.NoError(t, err)
	hold, err := categories.HoldArtwork(filepath.Join(dir, "held"), saved != nil, saved, service.RejectedSettingIDs())
	require.NoError(t, err)
	if hold.Held() {
		_, err = service.Provider().CommitSettings(context.Background(), map[string]any{categories.ResourceVisualsRemoteArtwork: false}, nil)
		require.NoError(t, err)
	}
	service.SetApplyHandler(func(string, map[string]any) error { hold.Release(); return nil })
	return artworkStart{service: service, hold: hold}
}

func (a artworkStart) downloads(t *testing.T) bool {
	t.Helper()
	on, err := a.service.Provider().GetBool(categories.ResourceVisualsRemoteArtwork)
	require.NoError(t, err)
	return on && !a.hold.Held()
}

func (a artworkStart) choose(t *testing.T, id string, value any) {
	t.Helper()
	_, err := a.service.Commit(Scope{Kind: hostScopeKind}, map[string]any{id: value})
	require.NoError(t, err)
}

func (a artworkStart) stop(t *testing.T) {
	t.Helper()
	require.NoError(t, a.service.store.Close())
}

func TestANewInstallDownloadsChartIcons(t *testing.T) {
	dir := t.TempDir()
	first := startArtwork(t, dir)
	require.True(t, first.downloads(t))
	first.stop(t)
	require.True(t, startArtwork(t, dir).downloads(t))
}

func TestNothingIsDownloadedWhileTheChoiceCannotBeRead(t *testing.T) {
	for name, damage := range map[string]func(t *testing.T, dir string){
		"the file": func(t *testing.T, dir string) {
			t.Helper()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "settings.db"), make([]byte, 64<<10), 0o600))
		},
		"a file that was cut": func(t *testing.T, dir string) {
			t.Helper()
			require.NoError(t, os.Truncate(filepath.Join(dir, "settings.db"), 0))
		},
		"the value": func(t *testing.T, dir string) {
			t.Helper()
			saved, err := store.Open(filepath.Join(dir, "settings.db"))
			require.NoError(t, err)
			require.NoError(t, saved.PatchSettings(map[string]any{categories.ResourceVisualsRemoteArtwork: "of"}))
			require.NoError(t, saved.Close())
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			first := startArtwork(t, dir)
			first.choose(t, categories.ResourceVisualsRemoteArtwork, false)
			first.stop(t)
			damage(t, dir)

			held := startArtwork(t, dir)
			require.False(t, held.downloads(t))
			// Another setting is no choice of this one, and neither is a restart.
			held.choose(t, categories.ResourceVisualsConfiguration, `{"version":2,"revision":1,"rules":[]}`)
			require.True(t, held.hold.Held())
			held.stop(t)
			held = startArtwork(t, dir)
			require.False(t, held.downloads(t))
			require.True(t, held.hold.Held())

			held.choose(t, categories.ResourceVisualsRemoteArtwork, true)
			require.True(t, held.downloads(t))
			held.stop(t)
			require.True(t, startArtwork(t, dir).downloads(t))
		})
	}
}

func TestNothingIsDownloadedWithNoSettingsAtAll(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "settings.db"), 0o700))
	start := startArtwork(t, dir)
	require.Nil(t, start.service.store)
	require.False(t, start.downloads(t))
}
