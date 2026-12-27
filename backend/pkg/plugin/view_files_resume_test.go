package plugin

import (
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/views"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// An update that a plugin's teardown refuses takes the old runtime up again, which is running already: no transition
// says so, and its views, withdrawn for the update, are still to be read.
func TestViewsOfARuntimeThatIsTakenUpAgainAreAwaited(t *testing.T) {
	pm := newTestManager(t)
	store := new(views.Store)
	var mu sync.Mutex
	var seen []views.Listing
	pm.SetViewFiles(store, func(uint64) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, store.List())
	})
	installPluginFixture(t, pm, "pages", []string{"ui"}, false)
	dir := pm.pluginsRoot.ResolvePath("pages")
	writeBundleFile(t, dir, pluginMetaFile, "id: pages\nname: Pages\nversion: 1.0.0\ncapabilities: [ui, views]\nviews:\n  files: [views/pump.yaml]\n")
	writeBundleFile(t, dir, "views/pump.yaml", pumpView)
	writeBundleFile(t, dir, "assets/entry.js", "bundle")
	controller := &archiveDeadRuntimeShutdownController{backend: nil, shutdownErr: nil}
	pm.connlessControllers[capability.Settings] = controller
	_, err := pm.LoadPlugin("pages", nil)
	require.NoError(t, err)
	changes := func() []views.Listing {
		(&viewHost{pm: pm, store: store}).listed(t)
		mu.Lock()
		defer mu.Unlock()
		return seen
	}
	first := changes()
	require.Len(t, first[len(first)-1].Views, 1)

	controller.shutdownErr = errors.New("shutdown refused")
	_, err = pm.InstallPluginFromPath(writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: "id: pages\nname: Pages\nversion: 2.0.0\ncapabilities: [ui]\n"},
		{name: "assets/", mode: 0755, dir: true},
		{name: "assets/entry.js", mode: 0644, body: "candidate bundle"},
	}))
	require.ErrorIs(t, err, controller.shutdownErr)
	require.Equal(t, "1.0.0", pm.records["pages"].Metadata.Version, "the old runtime is taken up again")

	all := changes()
	require.Len(t, all[len(all)-1].Views, 1)
	require.Equal(t, []string{"pages"}, all[len(all)-2].Pending, "awaited, before they are published")
}
