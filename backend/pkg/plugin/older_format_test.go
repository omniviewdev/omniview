package plugin

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	regclient "github.com/omniviewdev/registry"
)

// A package whose manifest has a key that the format no longer has was built for an older Omniview: the refusal says that, and keeps the line for the details.
func TestAPackageOfAnOlderPluginFormatIsRefusedInPlainWords(t *testing.T) {
	_, err := decodePluginManifest([]byte("id: acme\nname: Acme\nversion: 1.0.0\ntheme:\n  colors:\n    primary: '#326CE5'\n"))
	require.Error(t, err)

	var problem *apperror.AppError
	require.ErrorAs(t, incompatibleManifestError(err), &problem)
	assert.Equal(t, "PLUGIN_BUILT_FOR_OLDER_OMNIVIEW", problem.Code)
	assert.Equal(t, "No version for Omniview 0.37 yet", problem.Title)
	assert.Contains(t, problem.Detail, "theme")

	_, err = decodePluginManifest([]byte("id: acme\nname: Acme\nversion: 1.0.0\ngadget: 1\n"))
	require.ErrorAs(t, incompatibleManifestError(err), &problem)
	assert.Equal(t, "INVALID_PLUGIN_MANIFEST", problem.Code, "a mistake is not an age")

	// An empty list under a retired key is let through: what refused this one is the typo.
	_, err = decodePluginManifest([]byte("id: acme\nname: Acme\nversion: 1.0.0\ndependencies: []\ngadget: 1\n"))
	require.ErrorAs(t, incompatibleManifestError(err), &problem)
	assert.Equal(t, "INVALID_PLUGIN_MANIFEST", problem.Code)
}

// The author of a development folder reads the line and the key, however old the format.
func TestADevelopmentFolderSaysTheLineThatRefusedIt(t *testing.T) {
	pm := newTestManager(t)
	folder := devSourceFixture(t, "id: acme\nname: Acme\nversion: 1.0.0\ntheme:\n  colors:\n    primary: '#326CE5'\n")

	_, previewErr := pm.previewLocalPlugin(folder)
	_, linkErr := pm.InstallDevPluginFromPath(folder)

	for _, err := range []error{previewErr, linkErr} {
		var problem *apperror.AppError
		require.ErrorAs(t, err, &problem)
		assert.Equal(t, "INVALID_PLUGIN_MANIFEST", problem.Code)
		assert.Contains(t, problem.Detail, "line 4")
		assert.Contains(t, problem.Detail, "theme")
	}
}

// An update built before 0.37 is offered only to a plugin that runs no process.
func TestAnUpdateOfAnOlderPluginFormatIsNotOffered(t *testing.T) {
	update := regclient.PluginUpdate{Status: regclient.UpdateAvailable, Target: &regclient.UpdateTarget{Version: "1.1.0", MinIDEVersion: "0.35.0"}}
	_, offered := offeredTarget(&pluginUpdateGroup{client: registry.NewClient("http://127.0.0.1:0")}, pluginUpdateCandidate{version: "1.0.0", process: true}, update)
	assert.False(t, offered)
	_, offered = offeredTarget(&pluginUpdateGroup{client: registry.NewClient("http://127.0.0.1:0")}, pluginUpdateCandidate{version: "1.0.0"}, update)
	assert.True(t, offered)
}
