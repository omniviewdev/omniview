package plugin

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/omniview/internal/version"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
	regclient "github.com/omniviewdev/registry"
)

// withoutUpdateCheck is a registry older than the batch update check.
func withoutUpdateCheck(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/plugins/updates" {
			http.NotFound(w, r)
			return
		}
		next(w, r)
	})
}

func setUpdateMode(pm *pluginManager, mode string) {
	pm.settingsProvider = pkgsettings.NewProvider(pkgsettings.ProviderOpts{PluginSettings: []pkgsettings.Category{{
		ID: "general", Settings: map[string]pkgsettings.Setting{
			"update_mode": {ID: "update_mode", Type: pkgsettings.Text, Default: mode},
		},
	}}})
}

func TestHostChannelSyncInstallsOnlyWhenAutomatic(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	defer server.Close()
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("feature-abc")
	pm.records["sample"] = plugintypes.NewPluginRecord("sample", config.PluginMeta{ID: "sample", Version: "1.0.0"}, lifecycle.PhaseInstalled)

	pm.syncHostChannelPlugins(t.Context()) // No settings at all.
	pm.settingsProvider = pkgsettings.NewProvider(pkgsettings.ProviderOpts{})
	pm.syncHostChannelPlugins(t.Context()) // The setting is missing.
	for _, mode := range []string{"", "check_only", "manual"} {
		setUpdateMode(pm, mode)
		pm.syncHostChannelPlugins(t.Context())
	}
	require.Zero(t, requests.Load())
	setUpdateMode(pm, "automatic")
	pm.syncHostChannelPlugins(t.Context())
	require.Positive(t, requests.Load())
}

func TestArchiveUpdateCodeConsentMatrix(t *testing.T) {
	shapes := []struct {
		name     string
		caps     []string
		dataOnly bool
	}{
		{"T", []string{"themes"}, true},
		{"TV", []string{"themes", "visuals"}, true},
		{"C", []string{"checks"}, true},
		{"TC", []string{"themes", "checks"}, true},
		{"V", []string{"visuals"}, true},
		{"B", []string{"resource"}, false},
		{"TB", []string{"themes", "resource"}, false},
		{"N", nil, false},
	}
	for _, from := range shapes {
		record := plugintypes.NewPluginRecord("sample", config.PluginMeta{
			ID: "sample", Version: "1.0.0", Capabilities: from.caps,
		}, lifecycle.PhaseRunning)
		current := hostChannelCandidate{id: record.ID, version: record.Metadata.Version, revision: record.Revision}
		release, eligible := current.selection(record, registry.VersionInfo{Version: "2.0.0"})
		require.True(t, eligible)
		for _, to := range shapes {
			t.Run(from.name+"-to-"+to.name, func(t *testing.T) {
				next := &config.PluginMeta{ID: record.ID, Version: release.Version, Capabilities: to.caps}
				check := func(err error, refused bool) {
					t.Helper()
					if !refused {
						require.NoError(t, err)
						return
					}
					var problem *apperror.AppError
					require.ErrorAs(t, err, &problem)
					require.Equal(t, apperror.TypePluginThemeConsentMismatch, problem.Type)
				}
				needsConsent := from.dataOnly && !to.dataOnly
				check(keepUnreviewedUpdateDataOnly(record, next), needsConsent)
				check(checkCodeConsent(release.RequireDataOnly, next), needsConsent)
				check(checkCodeConsent(true, next), !to.dataOnly)
				check(checkCodeConsent(false, next), false)
			})
		}
	}
}

// The window that asks for an unselected update may have no release review, so its
// refusal says what happened to the plugin and names no place to go.
func TestUnreviewedCodeUpdateSentenceNamesNoScreen(t *testing.T) {
	record := plugintypes.NewPluginRecord("sample", config.PluginMeta{
		ID: "sample", Version: "1.0.0", Capabilities: []string{"checks"},
	}, lifecycle.PhaseRunning)
	err := keepUnreviewedUpdateDataOnly(record, &config.PluginMeta{ID: "sample", Version: "2.0.0", Capabilities: []string{"resource"}})
	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	require.Equal(t, apperror.TypePluginThemeConsentMismatch, problem.Type)
	require.Equal(t, "This release adds plugin code to a plugin that had none, so the installed version was kept.", problem.Detail)
}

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
	for _, pair := range [][2]string{{"nightly", "1.0.0"}, {"feature-abc", "1.0.0"}, {"feature-abc", "1.0.0-feature-other.1.1"}, {"stable", "1.0.0-feature-abc.1.1"}} {
		require.False(t, validChannelVersion(pair[0], pair[1]), pair)
	}
	require.True(t, validChannelVersion("stable", "1.0.0"))
	require.True(t, validChannelVersion("feature-abc", "1.0.0-feature-abc.1.1"))
}

func TestHostChannelSyncSkipsExplicitAndRetriesFailures(t *testing.T) {
	var attempts, heads atomic.Int32
	server := httptest.NewServer(withoutUpdateCheck(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/plugins/follow/channels":
			switch attempts.Add(1) {
			case 1:
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
			case 2:
				_, _ = w.Write([]byte(`{"success":true,"data":[{"channel":"feature-abc","status":"archived"}]}`))
			default:
				_, _ = w.Write([]byte(`{"success":true,"data":[{"channel":"feature-abc","status":"active"}]}`))
			}
		case "/v1/plugins/follow/latest-version":
			heads.Add(1)
			assert.Equal(t, "feature-abc", r.URL.Query().Get("channel"))
			assert.Equal(t, version.CompatibilityVersion(), r.URL.Query().Get("ide_version"))
			assert.False(t, r.URL.Query().Has("include_incompatible"))
			// Even a newer stable fallback is not a matching channel build.
			_, _ = w.Write([]byte(`{"success":true,"data":{"version":"9.0.0","channel":""}}`))
		default:
			t.Errorf("unexpected lookup: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("feature-abc")
	setUpdateMode(pm, "automatic")
	pm.syncHostChannelPlugins(t.Context())
	require.Zero(t, attempts.Load(), "an empty profile needs no discovery or install")

	for _, id := range []string{"follow", "stable", "pinned", "disabled", "builtin", "dev", "local", "unknown-version"} {
		pm.records[id] = plugintypes.NewPluginRecord(id, config.PluginMeta{ID: id, Version: "1.0.0"}, lifecycle.PhaseInstalled)
	}
	pm.records["stable"].ReleaseChannel = "stable"
	pm.records["pinned"].ReleaseChannel = "feature-other"
	pm.records["disabled"].Enabled = false
	pm.records["builtin"].Origin = builtinPluginOrigin
	pm.records["dev"].DevMode = true
	pm.records["local"].ArchiveProvenance.Kind = plugintypes.ArchiveLocal
	pm.records["unknown-version"].Metadata.Version = "not-semver"
	for _, host := range []string{"stable", "nightly", "local"} {
		pm.registryClient.WithHostReleaseChannel(host)
		pm.syncHostChannelPlugins(t.Context())
	}
	require.Zero(t, attempts.Load())
	pm.registryClient.WithHostReleaseChannel("feature-abc")
	for i := int32(1); i <= 4; i++ {
		pm.syncHostChannelPlugins(t.Context())
		require.Equal(t, i, attempts.Load(), "one attempt per launch, even after a successful empty pass")
		require.Equal(t, max(i-2, 0), heads.Load(), "only active streams require a release lookup")
	}
	require.Equal(t, "1.0.0", pm.records["follow"].Metadata.Version)
}

func TestHostChannelSyncRejectsIneligibleHeads(t *testing.T) {
	const host = "feature-abc"
	const next = "2.0.1-feature-abc.2.1"
	heads := map[string]regclient.PluginVersion{
		"older":        {Channel: host, Version: "1.0.1-feature-abc.2.1"},
		"wrong-stream": {Channel: "feature-def", Version: "2.0.1-feature-def.2.1"},
		"wrong-id":     {Channel: host, Version: next, PluginID: "elsewhere"},
		"bad-tag":      {Channel: host, Version: "2.0.1-feature-def.2.1"},
		"incompatible": {Channel: host, Version: next, MinIDEVersion: "999.0.0"},
		"busy":         {Channel: host, Version: next},
	}
	var checked atomic.Int32
	server := httptest.NewServer(withoutUpdateCheck(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/channels"):
			_, _ = w.Write([]byte(`{"success":true,"data":[{"channel":"feature-abc","status":"active"}]}`))
		case strings.HasSuffix(r.URL.Path, "/latest-version"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/plugins/"), "/latest-version")
			checked.Add(1)
			head := heads[id]
			head.Artifacts = map[string]regclient.Artifact{regclient.CurrentPlatform(): {Checksum: reviewTestChecksum}}
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": head}))
		default:
			t.Errorf("an ineligible or busy plugin reached installation: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel(host)
	setUpdateMode(pm, "automatic")
	for id := range heads {
		pm.records[id] = plugintypes.NewPluginRecord(id, config.PluginMeta{ID: id, Version: "2.0.0"}, lifecycle.PhaseInstalled)
	}

	// An interactive operation can already be in progress when the head arrives. Its plugin is tried again later, and holds up no other.
	busy := pm.installOpsLock("busy")
	busy.Lock()
	defer busy.Unlock()
	pm.SetPrepareReplace(nil, func(string) (func(), int, int, string, <-chan struct{}) { return func() {}, 0, 0, "", nil })
	ctx, quit := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		pm.syncHostChannelPlugins(ctx)
	}()
	require.Eventually(t, func() bool { return checked.Load() == int32(len(heads)) }, 10*time.Second, time.Millisecond)
	select {
	case <-done:
		t.Error("the busy plugin was given up")
	case <-time.After(100 * time.Millisecond):
	}
	quit()
	<-done
	require.Equal(t, int32(len(heads)), checked.Load())
	for id := range heads {
		require.Equal(t, "2.0.0", pm.records[id].Metadata.Version)
	}
}

func TestHostChannelUserInstallRequiresConfirmedRelease(t *testing.T) {
	const host = "feature-ui-next"
	const release = "1.0.1-feature-ui-next.4.1"
	const id = "sample"
	data, checksum, signature, key := signedArtifact(t, extensionRelease(t, id, release, ""))
	var requests, downloads atomic.Int32
	var published atomic.Bool
	var trusted atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		reply := func(body any) {
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": body}))
		}
		artifact := regclient.Artifact{Checksum: checksum, Size: int64(len(data)), Signature: signature}
		current := regclient.PluginVersion{PluginID: id, Version: release, Channel: host,
			Artifacts: map[string]regclient.Artifact{regclient.CurrentPlatform(): artifact}}
		switch r.URL.Path {
		case "/v1/plugins":
			reply([]map[string]string{{"id": id, "latest_version": "1.0.0"}})
		case "/v1/plugins/sample/versions":
			assert.Equal(t, host, r.URL.Query().Get("channel"))
			assert.Equal(t, "true", r.URL.Query().Get("summary"))
			if !published.Load() {
				reply([]regclient.PluginVersion{})
				return
			}
			reply([]regclient.PluginVersion{current})
		case "/v1/plugins/sample/versions/" + release:
			assert.False(t, r.URL.Query().Has("include_incompatible"))
			if !trusted.Load() {
				artifact.Signature = ""
				current.Artifacts[regclient.CurrentPlatform()] = artifact
			}
			reply(current)
		case "/v1/plugins/sample/download/" + release + "/" + regclient.CurrentPlatform():
			http.Redirect(w, r, "http://"+r.Host+"/artifact", http.StatusFound)
		case "/artifact":
			downloads.Add(1)
			http.ServeContent(w, r, "plugin.tar.gz", time.Time{}, bytes.NewReader(data))
		default:
			t.Errorf("unexpected lookup: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel(host)
	setUpdateMode(pm, "automatic")
	pm.registryClient.Configure(server.URL, key)
	require.NoError(t, pm.stateRoot.WriteFile("plugin-channel-sync.json", []byte(`{"hostChannel":"feature-ui-next"}`), 0600))
	pm.syncHostChannelPlugins(t.Context())
	require.Zero(t, requests.Load())
	catalog, err := pm.ListAvailablePlugins()
	require.NoError(t, err)
	require.Len(t, catalog, 1)
	history, err := pm.GetBuiltinRegistryReleaseHistory(t.Context(), catalog[0].ID, "", 0)
	require.NoError(t, err)
	require.Empty(t, history.Versions)

	published.Store(true)
	history, err = pm.GetBuiltinRegistryReleaseHistory(t.Context(), id, "", 0)
	require.NoError(t, err)
	require.Equal(t, host, history.EffectiveChannel)
	require.False(t, history.ShowFeatureChannels, "following the host does not require developer settings")
	require.Len(t, history.Versions, 1)
	pick := history.Versions[0]
	require.True(t, pick.Compatible)
	require.NotNil(t, pick.PlatformAvailable)
	require.True(t, *pick.PlatformAvailable)
	require.Equal(t, release, pick.Version)
	require.Equal(t, host, pick.Channel)
	require.Zero(t, downloads.Load(), "browsing never accepts an install")
	require.Empty(t, pm.records)

	selection := RegistryRelease{Version: pick.Version, Channel: pick.Channel,
		RegistrySource: pick.RegistrySource, ArtifactChecksum: pick.ArtifactChecksum}
	_, err = pm.InstallRegistryRelease(id, selection)
	require.ErrorIs(t, err, regclient.ErrUnsignedArtifact)
	require.Empty(t, pm.records)
	trusted.Store(true)
	_, err = pm.InstallRegistryRelease(id, selection)
	require.NoError(t, err)
	installed := listedPlugin(t, pm, id)
	require.Equal(t, release, installed.Metadata.Version)
	require.Empty(t, installed.ReleaseChannel)
	require.Equal(t, checksum, installed.ArchiveProvenance.VerifiedSHA256)
	require.Equal(t, plugintypes.ArchiveRegistry, installed.ArchiveProvenance.Kind)
}

func TestHostChannelSyncInstallsSignedFeatureArchive(t *testing.T) {
	const version = "1.0.1-feature-abc.1.1"
	archive := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: "id: flux\nversion: " + version + "\ncapabilities: [ui]\n"},
		{name: "assets/", mode: 0755, dir: true},
		{name: "assets/entry.js", mode: 0644, body: "feature bundle"},
	})
	data, checksum, signature, key := signedArtifact(t, archive)

	var server *httptest.Server
	var explicitRequests int
	var listedChecksum atomic.Value
	var published atomic.Bool
	var downloads atomic.Int32
	listedChecksum.Store(reviewTestChecksum)
	server = httptest.NewServer(withoutUpdateCheck(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/explicit/") {
			explicitRequests++
			http.Error(w, "explicit plugin must not be queried", http.StatusInternalServerError)
			return
		}
		switch {
		case r.URL.Path == "/artifact":
			downloads.Add(1)
			http.ServeContent(w, r, "artifact.tar.gz", time.Time{}, bytes.NewReader(data))
		case strings.Contains(r.URL.Path, "/download/"):
			http.Redirect(w, r, server.URL+"/artifact", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "/channels"):
			_, _ = w.Write([]byte(`{"success":true,"data":[{"channel":"feature-abc","status":"active"}]}`))
		case strings.HasSuffix(r.URL.Path, "/latest-version"):
			assert.Equal(t, "feature-abc", r.URL.Query().Get("channel"))
			if !published.Load() {
				_, _ = w.Write([]byte(`{"success":true,"data":{"version":"1.0.0","channel":""}}`))
				return
			}
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data": map[string]any{
					"version": version, "channel": "feature-abc",
					"artifacts": map[string]any{
						regclient.CurrentPlatform(): map[string]any{"checksum": listedChecksum.Load()},
					},
				},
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
	setUpdateMode(pm, "automatic")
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
	require.NoError(t, pm.stateRoot.WriteFile("plugin-channel-sync.json", []byte(`{"hostChannel":"feature-abc"}`), 0600))
	pm.syncHostChannelPlugins(t.Context())
	require.Zero(t, downloads.Load(), "the stream is active, but no matching build has been published")
	published.Store(true)
	pm.syncHostChannelPlugins(t.Context())
	require.Equal(t, int32(1), downloads.Load(), "a late release must be checked even with a legacy sync marker")
	require.Equal(t, previousRevision, pm.records["flux"].Revision, "a differently published signed artifact cannot replace the install")

	listedChecksum.Store("")
	candidate := hostChannelCandidate{id: "flux", version: pm.records["flux"].Metadata.Version, revision: previousRevision, update: new(automaticUpdate)}
	require.ErrorIs(t, pm.syncHostChannelPlugin(t.Context(), "feature-abc", candidate), registry.ErrRegistryChanged)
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
	revision := pm.records["flux"].Revision
	pm.syncHostChannelPlugins(t.Context())
	require.Equal(t, revision, pm.records["flux"].Revision, "the same release must not be reinstalled")
	require.Equal(t, int32(2), downloads.Load(), "only the mismatched and successful downloads were needed")
}

// The automatic pass is no review of a release either: it gives no process to a plugin that had only a part in the window.
func TestHostChannelSyncAddsNoProcessToAPluginThatHadNone(t *testing.T) {
	const next = "1.0.1-feature-abc.1.1"
	archive := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: "id: good\nversion: " + next + "\ncapabilities: [resource]\n"},
		{name: "bin/plugin", mode: 0755, body: "#!/bin/sh\n"},
	})
	data, checksum, signature, key := signedArtifact(t, archive)
	var server *httptest.Server
	server = httptest.NewServer(withoutUpdateCheck(func(w http.ResponseWriter, r *http.Request) {
		reply := func(body any) {
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": body}))
		}
		version := published(next, "feature-abc")
		version.Artifacts[regclient.CurrentPlatform()] = regclient.Artifact{Checksum: checksum, Signature: signature, Size: int64(len(data))}
		switch {
		case r.URL.Path == "/artifact":
			http.ServeContent(w, r, "plugin.tar.gz", time.Time{}, bytes.NewReader(data))
		case strings.Contains(r.URL.Path, "/download/"):
			http.Redirect(w, r, server.URL+"/artifact", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "/channels"):
			reply([]map[string]string{{"channel": "feature-abc", "status": "active"}})
		case strings.HasSuffix(r.URL.Path, "/versions"):
			reply([]regclient.PluginVersion{version})
		default:
			reply(version)
		}
	}))
	defer server.Close()
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("feature-abc")
	pm.registryClient.Configure(server.URL, key)
	setUpdateMode(pm, "automatic")
	addInstalled(pm, "good").Metadata.Capabilities = []string{"ui"}
	// The program would run: nothing but the refusal keeps the release out.
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": struct{}{}}}), nil
	}

	pm.syncHostChannelPlugins(t.Context())

	require.Equal(t, "1.0.0", pm.records["good"].Metadata.Version)
	listed := pm.ListPluginUpdates(t.Context())
	require.Len(t, listed.Failed, 1)
	require.Contains(t, listed.Failed[0].Message, "adds a program")
	require.Len(t, listed.Available, 1, "the release stays listed for a review")
	require.Equal(t, next, listed.Available[0].Version)
}

func TestChannelInstallsAndHostSyncSerialize(t *testing.T) {
	const feature = "1.0.1-feature-abc.1.1"
	const stable = "1.0.0"
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	releases := map[string]integrityRelease{}
	for _, version := range []string{feature, stable} {
		data, checksum, signature := signTestArchive(t, writeTestTarball(t, []tarEntry{
			{name: "plugin.yaml", mode: 0644, body: "id: flux\nversion: " + version + "\ncapabilities: [ui]\n"},
			{name: "assets/", mode: 0755, dir: true},
			{name: "assets/entry.js", mode: 0644, body: "bundle"},
		}), privateKey)
		releases[version] = integrityRelease{data, checksum, signature}
	}
	syncWaiting, releaseSync := make(chan struct{}), make(chan struct{})
	installWaiting, releaseInstall := make(chan struct{}), make(chan struct{})
	var downloads atomic.Int32
	var server *httptest.Server
	server = httptest.NewServer(withoutUpdateCheck(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/artifact/"):
			if downloads.Add(1) == 1 {
				close(installWaiting)
				<-releaseInstall
			}
			http.ServeContent(w, r, "artifact.tar.gz", time.Time{}, bytes.NewReader(releases[path.Base(r.URL.Path)].data))
		case strings.Contains(r.URL.Path, "/download/"):
			http.Redirect(w, r, server.URL+"/artifact/"+path.Base(path.Dir(r.URL.Path)), http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "/channels"):
			_, _ = w.Write([]byte(`{"success":true,"data":[{"channel":"feature-abc","status":"active"}]}`))
		case strings.HasSuffix(r.URL.Path, "/latest-version"):
			close(syncWaiting)
			<-releaseSync
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data": map[string]any{
					"version": feature, "channel": "feature-abc",
					"artifacts": map[string]any{
						regclient.CurrentPlatform(): map[string]string{"checksum": releases[feature].checksum},
					},
				},
			})
		default:
			version := path.Base(r.URL.Path)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": releases[version].metadata(version)})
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
	setUpdateMode(pm, "automatic")
	pm.registryClient.Configure(server.URL, hex.EncodeToString(publicKey))
	installPluginFixture(t, pm, "flux", []string{"ui"}, false)
	require.NoError(t, os.MkdirAll(pm.pluginsRoot.ResolvePath("flux/assets"), 0755))
	_, err = pm.LoadPlugin("flux", nil)
	require.NoError(t, err)

	syncDone := make(chan struct{})
	go func() {
		defer close(syncDone)
		pm.syncHostChannelPlugins(context.Background())
	}()
	select {
	case <-syncWaiting:
	case <-syncDone:
		t.Fatal("sync never reached the active channel's head")
	case <-time.After(2 * time.Second):
		t.Fatal("sync blocked before the release lookup")
	}
	install := func(channel, version string) error {
		installMu := pm.installOpsLock("flux")
		installMu.Lock()
		defer installMu.Unlock()
		_, installErr := pm.installPluginVersionLocked("flux", version, channel, nil, true, keycustody.Person{})
		return installErr
	}
	featureDone := make(chan error, 1)
	go func() {
		featureDone <- install("feature-abc", feature)
	}()
	<-installWaiting
	stableDone := make(chan error, 1)
	go func() {
		stableDone <- install("stable", stable)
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
