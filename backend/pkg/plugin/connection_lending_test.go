package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	v2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// secondOf is the error of a call that answers a value and an error.
func secondOf[T any](_ T, err error) error { return err }

func installManifest(t *testing.T, pm *pluginManager, id, manifest string) {
	t.Helper()
	root := pm.pluginsRoot.ResolvePath(id)
	require.NoError(t, os.MkdirAll(root, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "plugin.yaml"), []byte(manifest), 0o600))
}

func connectionMeta(id string, export []string, requirements ...config.ConnectionRequirement) config.PluginMeta {
	meta := config.PluginMeta{ID: id, Capabilities: []string{"resource"}}
	if export != nil {
		meta.Exports = &config.ExportsSpec{Connections: &config.ConnectionExport{Operations: []string{"catalog"}, ResourceTypes: export}}
	}
	if requirements != nil {
		meta.Requires = &config.RequiresSpec{Connections: requirements}
	}
	return meta
}

func catalogOf(owner string, optional bool, types ...string) config.ConnectionRequirement {
	return config.ConnectionRequirement{Plugin: owner, Operations: []string{"catalog"}, ResourceTypes: types, Optional: optional}
}

// The host holds back what is never lent, so an export of every type counts.
func TestAnExportOfEveryTypeIsLent(t *testing.T) {
	pm := newTestManager(t)
	installManifest(t, pm, "owner", "id: owner\ncapabilities: [resource]\nexports:\n  connections:\n    operations: [catalog]\n    resource_types: [\"*\"]\n")

	require.NoError(t, pm.validateDependencies(connectionMeta("guest", nil, catalogOf("owner", false, "widgets"))))
}

func TestAnOptionalRequirementThatIsRefusedDoesNotStopThePlugin(t *testing.T) {
	pm := newTestManager(t)
	installManifest(t, pm, "owner", "id: owner\ncapabilities: [resource]\nexports:\n  connections:\n    operations: [catalog]\n    resource_types: [widgets]\n")

	for name, requirement := range map[string]config.ConnectionRequirement{
		"not exported":  catalogOf("owner", true, "cogs"),
		"not installed": catalogOf("absent", true, "cogs"),
	} {
		require.NoError(t, pm.validateDependencies(connectionMeta("guest", nil, requirement)), name)
		required := requirement
		required.Optional = false
		require.Error(t, pm.validateDependencies(connectionMeta("guest", nil, required)), name)
	}
	require.Equal(t, "OWNER_UNAVAILABLE", v2.ErrorCode(pm.validateDependencies(
		connectionMeta("guest", nil, catalogOf("absent", false, "widgets")))))
}

// What is left out is kept with why, for the Plugins page.
func TestARefusedOptionalRequirementIsKeptWithItsReason(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = t.Context()
	pm.sharing = &sharingState{}

	refused, err := pm.startRequiredOwners(connectionMeta("guest", nil, catalogOf("absent", true, "widgets")))

	require.NoError(t, err)
	require.Equal(t, []plugintypes.RefusedRequirement{{Plugin: "absent", Code: "OWNER_UNAVAILABLE"}}, refused)
}
