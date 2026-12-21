package devworkspace

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devcontract"
)

func TestArchiveRechecksFrontendParticipation(t *testing.T) {
	t.Parallel()
	g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
	plugin := g.workspace.Manifest.Plugins[0]
	manifest := filepath.Join(g.workspace.Root, "plugin/plugin.yaml")
	writeGraphFixture(t, manifest, "id: plugin\ncapabilities: []\n")
	_, _, err := g.PublishPluginArchive(t.Context(), plugin)
	require.ErrorContains(t, err, "no selected frontend or backend output")
	nodes, err := planBuildNodes(g.workspace)
	require.NoError(t, err)
	g.Nodes = nodes
	writeGraphFixture(t, manifest, "id: plugin\ncapabilities: [ui]\n")
	_, _, err = g.PublishPluginArchive(t.Context(), plugin)
	require.ErrorContains(t, err, "no selected frontend")
}

func TestBackendPluginLeftoversDoNotSelectPeersOrBuildUI(t *testing.T) {
	t.Parallel()
	w := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned}).workspace
	plugin := filepath.Join(w.Root, "plugin")
	manifest := filepath.Join(plugin, "plugin.yaml")
	writeGraphFixture(t, filepath.Join(plugin, "go.mod"), "module example.com/plugin\n")
	writeGraphFixture(t, filepath.Join(plugin, "ui/package.json"), `{"name":"plugin-ui","private":true,"packageManager":"pnpm@12.14.0","dependencies":{"@omniviewdev/runtime":"1.0.0","@tanstack/react-query":"5.90.21"}}`)
	writeGraphFixture(t, filepath.Join(w.Root, "host/packages/omniviewdev-runtime/package.json"), `{"name":"@omniviewdev/runtime","private":true,"version":"1.0.0","peerDependencies":{"@tanstack/react-query":"^5.105.0"}}`)
	writeGraphFixture(t, manifest, "id: plugin\ncapabilities: [resource, credential]\n")
	plan, err := makeLinkPlan(w)
	require.NoError(t, err)
	require.Contains(t, plan.GoRoots, plugin)
	for _, consumer := range plan.Consumers {
		require.NotEqual(t, filepath.Join(plugin, "ui"), consumer.Path)
	}
	nodes, err := planBuildNodes(w)
	require.NoError(t, err)
	var backend bool
	for _, node := range nodes {
		require.NotEqual(t, "plugin-ui:plugin", node.ID)
		backend = backend || node.ID == "plugin-backend:plugin"
	}
	require.True(t, backend)
	require.NoError(t, validateRuntimeUIContracts(w, plan))
	writeGraphFixture(t, manifest, "id: plugin\nname: Rebranded\ncapabilities: [credential]\n")
	require.NoError(t, devcompose.CheckInputs(*plan.Composition))
	writeGraphFixture(t, manifest, "id: plugin\ncapabilities: [resource, ui]\n")
	require.ErrorContains(t, devcompose.CheckInputs(*plan.Composition), "plugin/plugin.yaml")
	for _, meta := range []string{"id: plugin\ncapabilities: [resource, ui]\n", "id: plugin\n"} {
		writeGraphFixture(t, manifest, meta)
		_, err = makeLinkPlan(w)
		var failure *devcontract.Error
		require.ErrorAs(t, err, &failure)
		require.Equal(t, "peer_contract_mismatch", failure.Code)
	}
}
