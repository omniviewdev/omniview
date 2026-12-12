package plugin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

const reviewTestChecksum = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func marketplaceSelectionManager(t *testing.T) *pluginManager {
	t.Helper()
	pm := catalogManager(t, nil)
	pm.emitter = &testRecordingEmitter{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("a stale selection reached the registry")
		http.Error(w, "stale", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	pm.registryClient = registry.NewClient(server.URL)
	return pm
}

func marketplaceRecord(version string) *plugintypes.PluginRecord {
	record := plugintypes.NewPluginRecord("sample", config.PluginMeta{ID: "sample", Version: version}, lifecycle.PhaseInstalled)
	record.Enabled = true
	return record
}

func requireMarketplaceConflict(t *testing.T, err error) {
	t.Helper()
	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	require.Equal(t, http.StatusConflict, problem.Status)
	require.Equal(t, apperror.TypePluginSelectionChanged, problem.Type)
	require.Equal(t, "Installed plugin changed", problem.Title)
}

func TestMarketplaceSelectionRejectsPluginDisabledAfterConfirmation(t *testing.T) {
	pm := marketplaceSelectionManager(t)
	pm.records["sample"] = marketplaceRecord("1.0.0")
	previous := "1.0.0"
	selection := MarketplaceRelease{Version: "2.0.0", Channel: "stable", RegistrySource: "selection", ArtifactChecksum: reviewTestChecksum, PreviousVersion: &previous, PreviousRevision: pm.records["sample"].Revision}

	_, err := pm.SetPluginEnabled("sample", false)
	require.NoError(t, err)
	_, err = pm.InstallMarketplaceRelease("sample", selection)
	requireMarketplaceConflict(t, err)
	current, err := pm.GetPlugin("sample")
	require.NoError(t, err)
	require.False(t, current.Enabled)
	require.Equal(t, previous, current.Metadata.Version)
}

func TestQueuedMarketplaceSelectionRejectsSameVersionReplacement(t *testing.T) {
	pm := marketplaceSelectionManager(t)
	pm.records["sample"] = marketplaceRecord("1.0.0")
	previous := "1.0.0"
	selection := MarketplaceRelease{Version: "3.0.0", Channel: "stable", RegistrySource: "selection", ArtifactChecksum: reviewTestChecksum, PreviousVersion: &previous, PreviousRevision: pm.records["sample"].Revision}

	firstInstall := pm.installOpsLock("sample")
	firstInstall.Lock()
	attempting, completed := make(chan struct{}), make(chan error, 1)
	go func() {
		close(attempting)
		_, err := pm.InstallMarketplaceRelease("sample", selection)
		completed <- err
	}()
	<-attempting
	pm.recordsMu.Lock()
	pm.records["sample"] = marketplaceRecord("1.0.0")
	pm.recordsMu.Unlock()
	firstInstall.Unlock()

	requireMarketplaceConflict(t, <-completed)
}

func TestMarketplaceSelectionRechecksAtArchivePublication(t *testing.T) {
	pm := marketplaceSelectionManager(t)
	archive := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: "id: sample\nversion: 2.0.0\ncapabilities: [ui]\n"},
		{name: "assets/entry.js", mode: 0644, body: "marketplace bytes"},
	})
	// The approved operation was a new install. A lifecycle load put an
	// installation in the record while the archive was being acquired.
	current := marketplaceRecord("1.0.0")
	pm.records["sample"] = current
	selection := MarketplaceRelease{Version: "2.0.0", Channel: "stable", RegistrySource: "selection"}
	meta := config.PluginMeta{ID: "sample", Version: "2.0.0", Capabilities: []string{"ui"}}

	gate := pm.installOpsLock("sample")
	gate.Lock()
	published, err := pm.installArchiveCandidate(t.Context(), archive, &meta, "2.0.0", "", archiveVerification{}, selection.checkInstalled)
	gate.Unlock()

	requireMarketplaceConflict(t, err)
	require.False(t, published)
	require.Same(t, current, pm.records["sample"])
}

func TestMarketplaceStableSelectionAcceptsFeatureWordInBuildMetadata(t *testing.T) {
	require.True(t, validChannelVersion("stable", "1.2.3+ci-feature-test"))
	require.False(t, validChannelVersion("stable", "1.2.3-feature-test.1.0+ci"))
}
