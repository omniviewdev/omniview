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
	nothing := because("GRANT_DENIED")
	nothing[0].Missing = []plugintypes.AccessPair{{Operation: "catalog", Type: "widgets"}}
	require.Equal(t, nothing, refused(), "an owner that exports nothing")

	installManifest(t, pm, "owner", "id: owner\ncapabilities: [resource]\nexports:\n  connections:\n    operations: [catalog]\n    resource_types: [widgets]\n")
	require.Equal(t, because("OWNER_UNAVAILABLE"), refused(), "installed and not running")

	owner := newLoadRecord("owner", connectionMeta("owner", []string{"widgets"}), nil)
	owner.Phase = lifecycle.PhaseRunning
	owner.StateMachine = nil
	pm.records["owner"] = owner
	require.Empty(t, refused())
}

// What the windows' lending is given of two plugins: the grant of the manifests, while both run.
func TestALendingIsOfTwoPluginsThatRun(t *testing.T) {
	pm := newTestManager(t)
	running := func(id string, meta config.PluginMeta) *plugintypes.PluginRecord {
		record := newLoadRecord(id, meta, nil)
		record.Phase, record.StateMachine = lifecycle.PhaseRunning, nil
		pm.records[id] = record
		return record
	}
	guest := running("guest", config.PluginMeta{ID: "guest", Capabilities: []string{"ui"}, Requires: &config.RequiresSpec{
		Connections: []config.ConnectionRequirement{catalogOf("owner", false, "widgets")},
	}})
	owner := running("owner", connectionMeta("owner", []string{"widgets"}))
	// An export names actions only where it lends a type for update.
	owner.Metadata.Exports.Connections.Grants = []config.RequirementGrant{{Operations: []string{"catalog", "update"}, ResourceTypes: []string{"gadgets"}}}
	owner.Metadata.Exports.Connections.Actions = []string{"restart"}

	lending := LendingOf(pm, "guest", "owner")
	require.Equal(t, []string{"restart"}, lending.Actions)
	require.True(t, lending.Running)
	require.Equal(t, []string{"widgets"}, lending.Requirement.ResourceTypes)
	require.True(t, lending.Grant.Allows("catalog", "widgets"))
	require.False(t, lending.Grant.Allows("get", "widgets"))
	require.Equal(t, []string{"guest"}, BorrowersOf(pm, "owner"))
	require.Empty(t, BorrowersOf(pm, "guest"), "a plugin that nobody asks of lends to nobody")

	owner.Metadata.Exports = nil
	require.False(t, LendingOf(pm, "guest", "owner").Grant.Allows("catalog", "widgets"), "a missing grant")

	owner.Phase = lifecycle.PhaseStopped
	require.False(t, LendingOf(pm, "guest", "owner").Running)
	owner.Phase, guest.Phase = lifecycle.PhaseRunning, lifecycle.PhaseStopped
	require.False(t, LendingOf(pm, "guest", "owner").Running)
	require.Empty(t, BorrowersOf(pm, "owner"), "a plugin that does not run borrows nothing")
	require.False(t, LendingOf(pm, "absent", "owner").Running)
}

// A plugin that is lent types by grants, or by a group of them, borrows: the pattern it asks is no type that a grant
// could be asked about.
func TestAPluginThatAsksByGrantsOrByAGroupBorrows(t *testing.T) {
	pm := newTestManager(t)
	running := func(id string, meta config.PluginMeta) {
		record := newLoadRecord(id, meta, nil)
		record.Phase, record.StateMachine = lifecycle.PhaseRunning, nil
		pm.records[id] = record
	}
	asking := func(id string, requirement config.ConnectionRequirement) {
		running(id, config.PluginMeta{ID: id, Capabilities: []string{"ui"}, Requires: &config.RequiresSpec{
			Connections: []config.ConnectionRequirement{requirement},
		}})
	}
	running("owner", connectionMeta("owner", []string{"core::v1::Pod", "k8s:flux.example.io/*", "k8s:other.example.io/v1/Thing"}))
	asking("grants", config.ConnectionRequirement{Plugin: "owner", Grants: []config.RequirementGrant{
		{Operations: []string{"catalog"}, ResourceTypes: []string{"core::v1::Pod"}},
	}})
	asking("group", catalogOf("owner", false, "k8s:flux.example.io/*"))
	// Of a group that is optional, what the owner does not export whole is given as far as it does.
	asking("part", catalogOf("owner", true, "k8s:other.example.io/*"))
	asking("unexported", catalogOf("owner", true, "core::v1::Secret"))

	require.Equal(t, []string{"grants", "group", "part"}, BorrowersOf(pm, "owner"))
}

// Two plugins that borrow from each other may both run, started by the person one after the other: each borrows, and the page says nothing of a cycle.
func TestACycleIsSaidOnlyWhileTheOwnerDoesNotRun(t *testing.T) {
	pm := ringOf(t, map[string]bool{"one": true, "two": true}, "one", "two")
	meta, err := pm.ownerManifest("one")
	require.NoError(t, err)
	require.Equal(t, []plugintypes.RefusedRequirement{{Plugin: "two", Code: codeDependencyCycle}}, pm.refusedRequirements(meta))

	two, err := pm.ownerManifest("two")
	require.NoError(t, err)
	owner := newLoadRecord("two", two, nil)
	owner.Phase, owner.StateMachine = lifecycle.PhaseRunning, nil
	pm.records["two"] = owner

	require.Empty(t, pm.refusedRequirements(meta))
}
