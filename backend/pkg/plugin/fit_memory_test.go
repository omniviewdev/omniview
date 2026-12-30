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
	assert.Equal(t, []plugintypes.UnfitRelease{{Version: "2.0.0", Checksum: release.checksum, Fit: "too-new", Build: contractindex.Build(), App: appBuild()}},
		pm.records[themeOwner].UnfitReleases)

	versions, _, err := pm.registryClient.GetPluginVersionsPage(t.Context(), themeOwner, "stable", 1)
	require.NoError(t, err)
	versions = pm.markUnfit(themeOwner, versions)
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
		"a new app version": func(r *plugintypes.UnfitRelease) { r.App = "older" },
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

// What fails after a refusal is still said, beside it.
func TestALaterFailureStaysListedBesideARefusal(t *testing.T) {
	pm, _, _, _ := refusedOnce(t)
	pm.syncResults.recordFailed(PluginUpdateFailure{PluginID: themeOwner, Name: "Arctic", Message: "The registry did not answer in time."})

	listed := pm.ListPluginUpdates(t.Context())

	require.Len(t, listed.Failed, 1)
	assert.Equal(t, "The registry did not answer in time.", listed.Failed[0].Message)
	assert.Len(t, listed.Blocked, 1)
}

// Another package under the refused version is offered, and nothing is said of the old one.
func TestARepublishedVersionIsOnlyOffered(t *testing.T) {
	pm, _, _, _ := refusedOnce(t)
	release, key := signedTestRelease(t, fitArchive(t, "2.0.0", "", kitFacts(t, "2.0.0", fitManifest("2.0.0", ""), 0, nil)))
	server, _ := serveIntegrityReleases(t, map[string]integrityRelease{"2.0.0": release})
	pm.registryClient = registry.NewClient(server.URL)
	pm.registryClient.Configure(server.URL, key)
	pm.records[themeOwner].ArchiveProvenance = plugintypes.ArchiveProvenance{}

	listed := pm.ListPluginUpdates(t.Context())

	require.Len(t, listed.Available, 1)
	assert.Empty(t, listed.Blocked)
}

// A newer version that is never offered, such as a prerelease on the stable channel, does not hide why.
func TestAVersionThatIsNeverOfferedDoesNotHideTheReason(t *testing.T) {
	pm, release, _, _ := refusedOnce(t)
	yes := true
	versions := []registry.VersionInfo{
		{Version: "3.0.0-rc.1", Compatible: true, PlatformAvailable: &yes, ArtifactChecksum: release.checksum},
		{Version: "2.0.0", PlatformAvailable: &yes, ArtifactChecksum: release.checksum},
	}
	offerable := func(v registry.VersionInfo) bool { return v.Compatible && stableVersion(v.Version) }

	blocked := pm.unfitAhead(pluginUpdateCandidate{id: themeOwner, name: "Arctic", version: "1.0.0"}, "stable", versions, offerable)

	require.NotNil(t, blocked)
	assert.Equal(t, "2.0.0", blocked.Version)
}
