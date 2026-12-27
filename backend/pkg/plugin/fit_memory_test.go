package plugin

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/internal/contractindex"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// A release that was refused for its contract.json is remembered by checksum and app build, so that it is not
// downloaded again and not offered; another package, another build or a good install asks anew.

// refusedOnce is a manager with arctic 1.0.0 installed, whose automatic update to 2.0.0 was just refused.
func refusedOnce(t *testing.T) (*pluginManager, integrityRelease, func() int, func() error) {
	t.Helper()
	release, key := signedTestRelease(t, fitArchive(t, "2.0.0", "", kitFacts(t, "2.0.0", fitManifest("2.0.0", ""), 1, nil)))
	server, downloads := serveIntegrityReleases(t, map[string]integrityRelease{"2.0.0": release})
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(fitArchive(t, "1.0.0", ""))
	require.NoError(t, err)
	pm.registryClient = registry.NewClient(server.URL)
	pm.registryClient.Configure(server.URL, key)
	setUpdateMode(pm, "automatic")
	update := func() error {
		record := pm.records[themeOwner]
		record.ArchiveProvenance = plugintypes.ArchiveProvenance{} // A file install follows no channel.
		return pm.installHostChannelRelease(t.Context(),
			hostChannelCandidate{id: themeOwner, version: "1.0.0", revision: record.Revision, update: new(automaticUpdate)},
			registry.VersionInfo{Version: "2.0.0", RegistrySource: pm.primaryRegistry().Source, ArtifactChecksum: release.checksum})
	}
	require.Error(t, update())
	return pm, release, func() int { return int(downloads.Load()) }, update
}

func TestARefusedReleaseIsNotDownloadedAgain(t *testing.T) {
	pm, release, downloads, update := refusedOnce(t)
	before := downloads()

	require.NoError(t, update())

	assert.Equal(t, before, downloads())
	assert.Equal(t, []plugintypes.UnfitRelease{{Version: "2.0.0", Checksum: release.checksum, Fit: "too-new", Build: contractindex.Build()}},
		pm.records[themeOwner].UnfitReleases)

	versions, err := pm.GetPluginChannelVersions(themeOwner, "stable")
	require.NoError(t, err)
	require.NotEmpty(t, versions)
	assert.False(t, versions[0].Compatible)
	assert.Equal(t, "2.0.0 needs a newer Omniview.", versions[0].CompatibilityReason)

	// It is kept over a restart.
	states, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Len(t, states[0].UnfitReleases, 1)
}

func TestAnotherBuildOrAnotherPackageIsJudgedAgain(t *testing.T) {
	for name, change := range map[string]func(*plugintypes.UnfitRelease){
		"another app build": func(r *plugintypes.UnfitRelease) { r.Build = "older" },
		"another package":   func(r *plugintypes.UnfitRelease) { r.Checksum = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			pm, _, downloads, update := refusedOnce(t)
			before := downloads()
			change(&pm.records[themeOwner].UnfitReleases[0])

			require.Error(t, update())

			assert.Greater(t, downloads(), before)
		})
	}
}

func TestTheNinthRefusalDropsTheOldestAndAGoodInstallClearsTheList(t *testing.T) {
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(fitArchive(t, "1.0.0", ""))
	require.NoError(t, err)
	for i := range 9 {
		pm.rememberUnfit(themeOwner, fmt.Sprintf("2.0.%d", i), fmt.Sprintf("sum%d", i), "too-new")
	}
	kept := pm.records[themeOwner].UnfitReleases
	require.Len(t, kept, 8)
	assert.Equal(t, "2.0.1", kept[0].Version)

	_, err = pm.InstallPluginFromPath(fitArchive(t, "3.0.0", ""))
	require.NoError(t, err)
	assert.Empty(t, pm.records[themeOwner].UnfitReleases)
}

// The list of updates says it once: not offered, not also failed.
func TestARefusedReleaseIsListedOnceAsBlocked(t *testing.T) {
	pm, _, _, _ := refusedOnce(t)

	listed := pm.ListPluginUpdates(t.Context())

	assert.Empty(t, listed.Available)
	assert.Empty(t, listed.Failed)
	require.Len(t, listed.Blocked, 1)
	assert.Equal(t, "2.0.0 needs a newer Omniview.", listed.Blocked[0].Message)
}
