package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	regclient "github.com/omniviewdev/registry"
)

func TestPluginReleaseChannelPersistenceAndSelection(t *testing.T) {
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient("").WithHostReleaseChannel("feature-abc")
	record := plugintypes.NewPluginRecord("sample", config.PluginMeta{ID: "sample"}, lifecycle.PhaseInstalled)
	pm.records[record.ID] = record
	require.Equal(t, "feature-abc", pm.effectiveReleaseChannel("sample"))
	require.Equal(t, "feature-abc", pm.effectiveReleaseChannel("missing"))
	record.ReleaseChannel = "stable"
	require.Equal(t, "stable", pm.effectiveReleaseChannel("sample"))
	require.Equal(t, "stable", record.ToInfo().ReleaseChannel)
	require.NoError(t, pm.writePluginStateJSON())
	states, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	require.Len(t, states, 1)
	require.Equal(t, "stable", states[0].ReleaseChannel)
	restored := plugintypes.NewPluginRecord("sample", config.PluginMeta{}, lifecycle.PhaseInstalled)
	restoreArchiveRecordFields(restored, &states[0], "")
	require.Equal(t, "stable", restored.ReleaseChannel)
}

func TestPluginChannelVersionValidation(t *testing.T) {
	pm := newTestManager(t)
	for _, pair := range [][2]string{{"nightly", "1.0.0"}, {"feature-abc", "1.0.0"}, {"feature-abc", "1.0.0-feature-other.1.1"}, {"stable", "1.0.0-feature-abc.1.1"}} {
		_, err := pm.InstallPluginChannelVersion("sample", pair[0], pair[1])
		require.EqualError(t, err, "invalid channel or version")
	}
}

func TestHostChannelSyncSkipsExplicitAndRetriesFailures(t *testing.T) {
	fail := true
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if fail {
			http.Error(w, "unavailable", http.StatusInternalServerError)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/channels") {
			_, _ = w.Write([]byte(`{"success":true,"data":[{"channel":"feature-abc","status":"active"}]}`))
			return
		}
		require.Equal(t, "feature-abc", r.URL.Query().Get("channel"))
		_, _ = w.Write([]byte(`{"success":true,"data":[{"version":"1.0.1-feature-abc.1.1","channel":"feature-abc"}]}`))
	}))
	defer server.Close()
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("feature-abc")
	pm.records["follow"] = plugintypes.NewPluginRecord("follow", config.PluginMeta{ID: "follow", Version: "1.0.1-feature-abc.1.1"}, lifecycle.PhaseInstalled)
	pm.records["explicit"] = plugintypes.NewPluginRecord("explicit", config.PluginMeta{ID: "explicit", Version: "1.0.0"}, lifecycle.PhaseInstalled)
	pm.records["explicit"].ReleaseChannel = "stable"
	pm.syncHostChannelPlugins(context.Background())
	_, err := os.Stat(pm.stateRoot.ResolvePath("plugin-channel-sync.json"))
	require.True(t, os.IsNotExist(err))
	fail = false
	paths = nil
	pm.syncHostChannelPlugins(context.Background())
	require.FileExists(t, pm.stateRoot.ResolvePath("plugin-channel-sync.json"))
	require.Len(t, paths, 2)
	for _, path := range paths {
		require.Contains(t, path, "/follow/")
	}
	paths = nil
	pm.syncHostChannelPlugins(context.Background())
	require.Empty(t, paths)
}

func TestHostChannelSyncInstallsSignedFeatureArchive(t *testing.T) {
	const version = "1.0.1-feature-abc.1.1"
	archive := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: "id: flux\nversion: 1.0.0\ncapabilities: [ui]\n"},
		{name: "assets/", mode: 0755, dir: true},
		{name: "assets/entry.js", mode: 0644, body: "feature bundle"},
	})
	data, checksum, signature, key := signedArtifact(t, archive)

	var server *httptest.Server
	var explicitRequests int
	var listedChecksum atomic.Value
	listedChecksum.Store(reviewTestChecksum)
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/explicit/") {
			explicitRequests++
			http.Error(w, "explicit plugin must not be queried", http.StatusInternalServerError)
			return
		}
		switch {
		case r.URL.Path == "/artifact":
			http.ServeContent(w, r, "artifact.tar.gz", time.Time{}, bytes.NewReader(data))
		case strings.Contains(r.URL.Path, "/download/"):
			http.Redirect(w, r, server.URL+"/artifact", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "/channels"):
			_, _ = w.Write([]byte(`{"success":true,"data":[{"channel":"feature-abc","status":"active"}]}`))
		case strings.HasSuffix(r.URL.Path, "/versions"):
			assert.Equal(t, "feature-abc", r.URL.Query().Get("channel"))
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data": []map[string]any{{
					"version": version, "channel": "feature-abc",
					"artifacts": map[string]any{
						regclient.CurrentPlatform(): map[string]any{"checksum": listedChecksum.Load()},
					},
				}},
			}))
		default:
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data": map[string]any{
					"version": version,
					"artifacts": map[string]any{
						regclient.CurrentPlatform(): map[string]string{"checksum": checksum, "signature": signature},
					},
				},
			}))
		}
	}))
	defer server.Close()

	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("feature-abc")
	pm.registryClient.Configure(server.URL, key)
	for _, id := range []string{"flux", "explicit"} {
		installPluginFixture(t, pm, id, []string{"ui"}, false)
		require.NoError(t, os.MkdirAll(pm.pluginsRoot.ResolvePath(id+"/assets"), 0755))
		_, err := pm.LoadPlugin(id, nil)
		require.NoError(t, err)
	}
	pm.records["explicit"].ReleaseChannel = "stable"
	previousVersion := pm.records["explicit"].Metadata.Version
	previousRevision := pm.records["flux"].Revision
	require.NoError(t, pm.writePluginStateJSON())
	pm.syncHostChannelPlugins(context.Background())
	require.Equal(t, previousRevision, pm.records["flux"].Revision, "a differently published signed artifact cannot replace the install")
	require.NoFileExists(t, pm.stateRoot.ResolvePath("plugin-channel-sync.json"), "a mismatch must leave the migration retryable")

	listedChecksum.Store("")
	candidate := hostChannelCandidate{id: "flux", version: pm.records["flux"].Metadata.Version, revision: previousRevision}
	require.ErrorIs(t, pm.syncHostChannelPlugin(t.Context(), "feature-abc", candidate), registry.ErrMarketplaceChanged)
	require.Equal(t, previousRevision, pm.records["flux"].Revision)

	listedChecksum.Store(checksum)
	pm.records["flux"].Metadata.Version = "2.0.0"
	candidate.version = "2.0.0"
	require.NoError(t, pm.syncHostChannelPlugin(t.Context(), "feature-abc", candidate))
	require.Equal(t, previousRevision, pm.records["flux"].Revision, "do not downgrade an install from another channel")
	pm.records["flux"].Metadata.Version = previousVersion
	pm.syncHostChannelPlugins(context.Background())
	require.Equal(t, version, pm.records["flux"].Metadata.Version)
	require.Empty(t, pm.records["flux"].ReleaseChannel)
	require.Equal(t, previousVersion, pm.records["explicit"].Metadata.Version)
	require.Equal(t, "stable", pm.records["explicit"].ReleaseChannel)
	require.Zero(t, explicitRequests)
	bundle, err := os.ReadFile(pm.pluginsRoot.ResolvePath("flux/assets/entry.js"))
	require.NoError(t, err)
	require.Equal(t, "feature bundle", string(bundle))
	states, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	for _, state := range states {
		if state.ID == "flux" {
			require.Equal(t, version, state.Metadata.Version)
			require.Empty(t, state.ReleaseChannel)
		}
	}
	require.FileExists(t, pm.stateRoot.ResolvePath("plugin-channel-sync.json"))
}

func TestChannelInstallsAndHostSyncSerialize(t *testing.T) {
	const feature = "1.0.1-feature-abc.1.1"
	const stable = "1.0.0"
	archive := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: "id: flux\nversion: 1.0.0\ncapabilities: [ui]\n"},
		{name: "assets/", mode: 0755, dir: true},
		{name: "assets/entry.js", mode: 0644, body: "bundle"},
	})
	data, checksum, signature, key := signedArtifact(t, archive)
	syncWaiting, releaseSync := make(chan struct{}), make(chan struct{})
	installWaiting, releaseInstall := make(chan struct{}), make(chan struct{})
	var downloads atomic.Int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/artifact":
			if downloads.Add(1) == 1 {
				close(installWaiting)
				<-releaseInstall
			}
			http.ServeContent(w, r, "artifact.tar.gz", time.Time{}, bytes.NewReader(data))
		case strings.Contains(r.URL.Path, "/download/"):
			http.Redirect(w, r, server.URL+"/artifact", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "/channels"):
			_, _ = w.Write([]byte(`{"success":true,"data":[{"channel":"feature-abc","status":"active"}]}`))
		case strings.HasSuffix(r.URL.Path, "/versions"):
			close(syncWaiting)
			<-releaseSync
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data": []map[string]any{{
					"version": feature, "channel": "feature-abc",
					"artifacts": map[string]any{
						regclient.CurrentPlatform(): map[string]string{"checksum": checksum},
					},
				}},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data": map[string]any{
					"version": stable,
					"artifacts": map[string]any{
						regclient.CurrentPlatform(): map[string]string{"checksum": checksum, "signature": signature},
					},
				},
			})
		}
	}))
	defer server.Close()
	defer func() {
		select {
		case <-releaseInstall:
		default:
			close(releaseInstall)
		}
		select {
		case <-releaseSync:
		default:
			close(releaseSync)
		}
	}()

	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("feature-abc")
	pm.registryClient.Configure(server.URL, key)
	installPluginFixture(t, pm, "flux", []string{"ui"}, false)
	require.NoError(t, os.MkdirAll(pm.pluginsRoot.ResolvePath("flux/assets"), 0755))
	_, err := pm.LoadPlugin("flux", nil)
	require.NoError(t, err)

	syncDone := make(chan struct{})
	go func() {
		defer close(syncDone)
		pm.syncHostChannelPlugins(context.Background())
	}()
	<-syncWaiting
	featureDone := make(chan error, 1)
	go func() {
		_, installErr := pm.InstallPluginChannelVersion("flux", "feature-abc", feature)
		featureDone <- installErr
	}()
	<-installWaiting
	stableDone := make(chan error, 1)
	go func() {
		_, installErr := pm.InstallPluginChannelVersion("flux", "stable", stable)
		stableDone <- installErr
	}()
	close(releaseInstall)
	require.NoError(t, <-featureDone)
	require.NoError(t, <-stableDone)
	close(releaseSync)
	<-syncDone

	require.Equal(t, int32(2), downloads.Load())
	require.Equal(t, stable, pm.records["flux"].Metadata.Version)
	require.Equal(t, "stable", pm.records["flux"].ReleaseChannel)
	states, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	require.Len(t, states, 1)
	require.Equal(t, stable, states[0].Metadata.Version)
	require.Equal(t, "stable", states[0].ReleaseChannel)
}
