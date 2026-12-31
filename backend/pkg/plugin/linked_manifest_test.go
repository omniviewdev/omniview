package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
)

func editSource(t *testing.T, source, metadata string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(source, pluginMetaFile), []byte(metadata), 0o644))
}

// The installation of a linked plugin holds a copy of its manifest, which a reload has to renew: nothing else does where
// no Go code is built.
func TestAReloadOfALinkedPluginReadsItsManifestAnew(t *testing.T) {
	pm := newTestManager(t)
	pm.devServerMgr = &transactionDevServers{}
	source := devSourceFixture(t, uiOnlyYaml)
	_, err := pm.InstallDevPluginFromPath(source)
	require.NoError(t, err)

	// What a build says of its binary is the build's to write: a source that claims it is not believed.
	editSource(t, source, "id: flux\nversion: 0.9.0\ncapabilities: [ui]\nstate_isolation: {schema_version: 1, capability: made-up, sdk_module: m, sdk_revision: r}\n")
	info, err := pm.ReloadPlugin("flux")
	require.NoError(t, err)
	written, err := pm.pluginsRoot.ReadFile(filepath.Join("flux", pluginMetaFile))
	require.NoError(t, err)
	assert.NotContains(t, string(written), "made-up")
	assert.Equal(t, "0.9.0", info.Metadata.Version)
	assert.Equal(t, string(lifecycle.PhaseRunning), info.Phase)

	// A manifest that cannot be taken is said, and the plugin runs on.
	editSource(t, source, "id: flux\nversion: [\n")
	_, err = pm.ReloadPlugin("flux")
	require.ErrorIs(t, err, errLinkedManifest)
	assert.Equal(t, lifecycle.PhaseRunning, pm.records["flux"].Phase)
	editSource(t, source, "id: other\nversion: 0.9.0\ncapabilities: [ui]\n")
	_, err = pm.ReloadPlugin("flux")
	require.ErrorIs(t, err, errLinkedManifest)
	// Nothing was built for a backend that the link had none of: it would stop the plugin and load none.
	editSource(t, source, "id: flux\nversion: 0.9.1\ncapabilities: [ui, exec]\n")
	_, err = pm.ReloadPlugin("flux")
	require.ErrorIs(t, err, errLinkedManifest)
	assert.Equal(t, lifecycle.PhaseRunning, pm.records["flux"].Phase)

	// A source that is gone leaves the installed manifest.
	require.NoError(t, os.Remove(filepath.Join(source, pluginMetaFile)))
	info, err = pm.ReloadPlugin("flux")
	require.NoError(t, err)
	assert.Equal(t, "0.9.0", info.Metadata.Version)
}

func TestAReloadGivesALinkOfDataNoCode(t *testing.T) {
	const data = "id: rules\nname: Rules\nversion: 1.0.0\ncapabilities: [checks]\nchecks:\n  packs: [checks/rules.yaml]\n"
	pm := newTestManager(t)
	pm.devServerMgr = &transactionDevServers{}
	source := devSourceFixture(t, data)
	_, err := pm.InstallDevPluginFromPath(source)
	require.NoError(t, err)

	editSource(t, source, "id: rules\nname: Rules\nversion: 1.1.0\ncapabilities: [checks, ui]\nchecks:\n  packs: [checks/rules.yaml]\n")
	_, err = pm.ReloadPlugin("rules")
	require.ErrorIs(t, err, errLinkedManifest)
	assert.Equal(t, "1.0.0", pm.records["rules"].Metadata.Version)

	editSource(t, source, "id: rules\nname: Rules\nversion: 1.2.0\ncapabilities: [checks]\nchecks:\n  packs: [checks/more.yaml]\n")
	info, err := pm.ReloadPlugin("rules")
	require.NoError(t, err)
	assert.Equal(t, []string{"checks/more.yaml"}, info.Metadata.Checks.Packs)
}

// The manifest of a source that the workspace manages is published by the workspace's own lifecycle: a reload of the plugin takes none.
func TestAReloadOfASourceThatTheWorkspaceManagesLeavesItsManifest(t *testing.T) {
	pm := newTestManager(t)
	pm.devServerMgr = &transactionDevServers{}
	source := devSourceFixture(t, uiOnlyYaml)
	_, err := pm.InstallDevPluginFromPath(source)
	require.NoError(t, err)
	before, err := pm.pluginsRoot.ReadFile(filepath.Join("flux", pluginMetaFile))
	require.NoError(t, err)

	pm.devServerMgr = &managedFixtureServers{}
	editSource(t, source, "id: flux\nversion: 0.9.0\ncapabilities: [ui]\n")
	require.NoError(t, pm.readLinkedManifestAnew("flux"))

	after, err := pm.pluginsRoot.ReadFile(filepath.Join("flux", pluginMetaFile))
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after))
}
