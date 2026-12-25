package plugin

import (
	"testing"

	regclient "github.com/omniviewdev/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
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
}

// An update built before 0.37 is offered only to a plugin that is data alone.
func TestAnUpdateOfAnOlderPluginFormatIsNotOffered(t *testing.T) {
	update := regclient.PluginUpdate{Status: regclient.UpdateAvailable, Target: &regclient.UpdateTarget{Version: "1.1.0", MinIDEVersion: "0.35.0"}}
	_, offered := offeredTarget(registry.NewClient("http://127.0.0.1:0"), pluginUpdateCandidate{version: "1.0.0"}, update)
	assert.False(t, offered)
	_, offered = offeredTarget(registry.NewClient("http://127.0.0.1:0"), pluginUpdateCandidate{version: "1.0.0", dataOnly: true}, update)
	assert.True(t, offered)
}
