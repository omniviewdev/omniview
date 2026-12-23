package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	v2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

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

// Why an optional requirement gives nothing is what holds when the plugin is read, not when it started: an owner can be
// installed or removed since.
func TestWhyAnOptionalRequirementGivesNothingIsReadWithThePlugin(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = t.Context()
	meta := connectionMeta("guest", nil, catalogOf("owner", true, "widgets"))
	pm.records["guest"] = newLoadRecord("guest", meta, nil)
	refused := func() []plugintypes.RefusedRequirement {
		t.Helper()
		info, err := pm.GetPlugin("guest")
		require.NoError(t, err)
		return info.RefusedRequirements
	}
	because := func(code string) []plugintypes.RefusedRequirement {
		return []plugintypes.RefusedRequirement{{Plugin: "owner", Code: code}}
	}

	require.Equal(t, because("OWNER_UNAVAILABLE"), refused())

	installManifest(t, pm, "owner", "id: owner\ncapabilities: [resource]\n")
	require.Equal(t, because("GRANT_DENIED"), refused())

	installManifest(t, pm, "owner", "id: owner\ncapabilities: [resource]\nexports:\n  connections:\n    operations: [catalog]\n    resource_types: [widgets]\n")
	require.Equal(t, because("OWNER_UNAVAILABLE"), refused(), "installed and not running")

	owner := newLoadRecord("owner", connectionMeta("owner", []string{"widgets"}), nil)
	owner.Phase = lifecycle.PhaseRunning
	owner.StateMachine = nil
	pm.records["owner"] = owner
	require.Empty(t, refused())
}
