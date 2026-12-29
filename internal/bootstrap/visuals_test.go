package bootstrap

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

type toldAssets struct {
	visualassets.Store
	kept [][]string
}

func (a *toldAssets) Retain(root string, ids []string) {
	if root == visualassets.UserRoot {
		a.kept = append(a.kept, ids)
	}
}

func (a *toldAssets) Lookup(string) (visualassets.Asset, bool) { return visualassets.Asset{}, false }

// A saved document that is refused at the start is still saved, and its default is in effect: the pictures it names stay until the person replaces it.
func TestPicturesOfRefusedSettingsStayUntilTheyAreReplaced(t *testing.T) {
	const good = `{"version":2,"revision":1,"rules":[]}`
	picture := strings.Repeat("a", 64)
	typed := `{"version":1,"types":[{"target":{"provider":"fixture","type":"pods"},"style":{"asset":"` + picture + `"}}]}`
	for name, saved := range map[string]map[string]any{
		"rules cut short":          {"configuration": `{"version":2,"rules":[{"id`, "overrides": typed},
		"rules of a later release": {"configuration": `{"version":3,"revision":4,"rules":[]}`, "overrides": typed},
	} {
		t.Run(name, func(t *testing.T) {
			store, err := settingsstore.Open(filepath.Join(t.TempDir(), "settings.db"))
			require.NoError(t, err)
			t.Cleanup(func() { _ = store.Close() })
			require.NoError(t, store.SaveCategory(coresettings.ResourceVisuals.ID, saved))
			service, err := settingsservice.Initialize(settingsservice.Options{Store: store, Categories: []pkgsettings.Category{coresettings.ResourceVisuals}})
			require.NoError(t, err)
			assets := &toldAssets{}
			host := &Service{Settings: service, ResourceVisuals: derived.NewEngine(derived.Options{Assets: assets})}
			host.attachSettingsEffects(t.Context())
			host.applyResourceVisuals(service.CategoryValues(coresettings.ResourceVisuals.ID))
			require.Empty(t, assets.kept)

			commit := func(id string, value any) {
				t.Helper()
				_, commitErr := service.Commit(settingsservice.Scope{Kind: "host"}, map[string]any{id: value})
				require.NoError(t, commitErr)
			}
			commit(coresettings.ResourceVisualsRemoteArtwork, true)
			require.Empty(t, assets.kept, "another setting replaces no document")
			commit(coresettings.ResourceVisualsConfiguration, good)
			require.NotEmpty(t, assets.kept)
			require.Equal(t, []string{picture}, assets.kept[len(assets.kept)-1])
		})
	}
}

// Without a settings file nobody knows what the person has.
func TestPicturesStayWithoutASettingsFile(t *testing.T) {
	service, err := settingsservice.Initialize(settingsservice.Options{Categories: []pkgsettings.Category{coresettings.ResourceVisuals}})
	require.NoError(t, err)
	assets := &toldAssets{}
	host := &Service{Settings: service, ResourceVisuals: derived.NewEngine(derived.Options{Assets: assets})}
	host.applyResourceVisuals(service.CategoryValues(coresettings.ResourceVisuals.ID))
	require.Empty(t, assets.kept)
}
