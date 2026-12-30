package plugin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

// updatesRegistry serves the version list of each plugin; a missing plugin fails.
func updatesRegistry(t *testing.T, plugins map[string][]regclient.PluginVersion) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(withoutUpdateCheck(func(w http.ResponseWriter, r *http.Request) {
		id, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/v1/plugins/"), "/versions")
		versions, known := plugins[id]
		if !ok || !known {
			http.Error(w, "boom https://secret.example/token", http.StatusInternalServerError)
			return
		}
		assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": versions}))
	}))
	t.Cleanup(server.Close)
	return server
}

func published(version, channel string) regclient.PluginVersion {
	// Pages alone: what is offered here is not held to the plugin format of a process.
	return regclient.PluginVersion{
		Version: version, Channel: channel, Capabilities: []string{"ui"},
		Artifacts: map[string]regclient.Artifact{regclient.CurrentPlatform(): {Checksum: reviewTestChecksum}},
	}
}

func addInstalled(pm *pluginManager, id string) *plugintypes.PluginRecord {
	record := plugintypes.NewPluginRecord(id, config.PluginMeta{ID: id, Version: "1.0.0", Capabilities: []string{"ui"}}, lifecycle.PhaseInstalled)
	record.Revision = "revision-" + id
	pm.records[id] = record
	return record
}

func TestListPluginUpdatesOnStableHost(t *testing.T) {
	incompatible := published("3.0.0", "")
	incompatible.MinIDEVersion = "999.0.0"
	newer := []regclient.PluginVersion{published("2.0.0", "")}
	server := updatesRegistry(t, map[string][]regclient.PluginVersion{
		"b-update": newer, "a-incompatible": {incompatible, published("1.5.0", "")},
		"current": {published("1.0.0", "")}, "pinned": {published("2.0.0", ""), published("1.0.1-feature-abc.1.1", "feature-abc")},
		"ahead":    {published("2.0.0", ""), published("2.1.0-feature-abc.1.1", "feature-abc")},
		"disabled": newer, "dev": newer, "local": newer, "builtin": newer,
	})
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("stable")
	for _, id := range []string{"b-update", "a-incompatible", "current", "pinned", "ahead", "disabled", "dev", "local", "builtin", "broken"} {
		addInstalled(pm, id)
	}
	pm.records["pinned"].ReleaseChannel, pm.records["ahead"].ReleaseChannel = "feature-abc", "feature-abc"
	pm.records["disabled"].Enabled = false
	pm.records["dev"].DevMode = true
	pm.records["local"].ArchiveProvenance.Kind = plugintypes.ArchiveLocal
	pm.records["builtin"].Origin = builtinPluginOrigin

	updates := pm.ListPluginUpdates(t.Context())
	var got []string
	for _, update := range updates.Available {
		got = append(got, update.PluginID+"@"+update.Version)
	}
	require.Equal(t, []string{"a-incompatible@1.5.0", "ahead@2.1.0-feature-abc.1.1", "b-update@2.0.0", "pinned@2.0.0"}, got)
	// A registry without the batch check: what is offered is still what InstallRegistryRelease takes, pinned or not.
	source, _ := pm.registryClient.SourceSnapshot()
	previous := "1.0.0"
	require.Equal(t, RegistryRelease{
		PreviousVersion: &previous, PreviousRevision: "revision-ahead", PreviousChannel: "feature-abc", PinChannel: true,
		Version: "2.1.0-feature-abc.1.1", Channel: "feature-abc", RegistrySource: source, ArtifactChecksum: reviewTestChecksum,
		Unreviewed: true,
	}, updates.Available[1].Release)
	require.False(t, updates.Available[3].Release.PinChannel, "a stable release is taken without leaving the channel")
	require.Equal(t, "feature-abc", updates.Available[3].Release.PreviousChannel)
	require.Len(t, updates.Failed, 1)
	require.Equal(t, "broken", updates.Failed[0].PluginID)
	require.NotContains(t, updates.Failed[0].Message, "secret")
	require.NotNil(t, updates.Applied)
}

func TestListPluginUpdatesOnFeatureHostFallsBackToStable(t *testing.T) {
	server := updatesRegistry(t, map[string][]regclient.PluginVersion{
		"fallback": {published("2.0.0", "")},
		// The channel has a build, and the newer stable release has overtaken it.
		"behind": {published("0.9.0-feature-abc.1.1", "feature-abc"), published("2.0.0", "")},
		"ahead":  {published("2.0.0", ""), published("2.1.0-feature-abc.1.1", "feature-abc")},
		"pinned": {published("2.0.0", "")},
	})
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("feature-abc")
	for _, id := range []string{"fallback", "behind", "pinned", "ahead"} {
		addInstalled(pm, id)
	}
	pm.records["pinned"].ReleaseChannel = "feature-abc"

	updates := pm.ListPluginUpdates(t.Context())
	require.Empty(t, updates.Failed)
	var got []string
	for _, update := range updates.Available {
		got = append(got, update.PluginID+"@"+update.Version)
	}
	require.Equal(t, []string{"ahead@2.1.0-feature-abc.1.1", "behind@2.0.0", "fallback@2.0.0", "pinned@2.0.0"}, got)
}

func TestListPluginUpdatesReportsSyncResults(t *testing.T) {
	const next = "1.0.1-feature-abc.1.1"
	data, checksum, signature, key := signedArtifact(t, extensionRelease(t, "good", next, ""))
	var offline atomic.Bool
	var server *httptest.Server
	server = httptest.NewServer(withoutUpdateCheck(func(w http.ResponseWriter, r *http.Request) {
		reply := func(body any) {
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": body}))
		}
		artifact := regclient.Artifact{Checksum: checksum, Signature: signature, Size: int64(len(data))}
		if strings.HasPrefix(r.URL.Path, "/v1/plugins/broken/") && strings.HasSuffix(r.URL.Path, "/"+next) {
			artifact.Signature = "" // Listed, but the install is refused.
		}
		version := published(next, "feature-abc")
		version.Artifacts[regclient.CurrentPlatform()] = artifact
		switch {
		case strings.HasPrefix(r.URL.Path, "/v1/plugins/unpublished/"):
			http.NotFound(w, r)
		case strings.HasPrefix(r.URL.Path, "/v1/plugins/flaky/") && offline.Load():
			http.Error(w, "boom", http.StatusInternalServerError)
		case strings.HasPrefix(r.URL.Path, "/v1/plugins/flaky/") && strings.HasSuffix(r.URL.Path, "/versions"):
			reply([]regclient.PluginVersion{})
		case strings.HasSuffix(r.URL.Path, "/channels"):
			reply([]map[string]string{{"channel": "feature-abc", "status": "active"}})
		case strings.HasSuffix(r.URL.Path, "/latest-version"), strings.HasSuffix(r.URL.Path, "/"+next):
			reply(version)
		case strings.HasSuffix(r.URL.Path, "/versions"):
			reply([]regclient.PluginVersion{version})
		case strings.Contains(r.URL.Path, "/download/"):
			http.Redirect(w, r, server.URL+"/artifact", http.StatusFound)
		default:
			http.ServeContent(w, r, "plugin.tar.gz", time.Time{}, bytes.NewReader(data))
		}
	}))
	defer server.Close()
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("feature-abc")
	setUpdateMode(pm, "automatic")
	pm.registryClient.Configure(server.URL, key)
	for _, id := range []string{"good", "broken", "flaky", "unpublished", "orphan"} {
		addInstalled(pm, id)
	}
	// Installed from a registry that has since been removed.
	pm.records["orphan"].ArchiveProvenance = plugintypes.ArchiveProvenance{
		Kind: plugintypes.ArchiveRegistry, RegistryID: "removed", RegistryURL: "https://removed.example",
	}

	offline.Store(true)
	pm.syncHostChannelPlugins(t.Context())
	offline.Store(false)
	updates := pm.ListPluginUpdates(t.Context())
	require.Equal(t, []PluginAutoUpdate{{PluginID: "good", Name: "good", FromVersion: "1.0.0", Version: next}}, updates.Applied)
	require.Len(t, updates.Failed, 1, "only the install failure outlives the sync")
	require.Equal(t, "broken", updates.Failed[0].PluginID)
	require.Len(t, updates.Available, 1)
	require.Equal(t, "broken", updates.Available[0].PluginID)
	require.Equal(t, next, updates.Available[0].Version)

	pm.forgetPluginSyncFailure("broken")
	require.Empty(t, pm.ListPluginUpdates(t.Context()).Failed)
}

// A registry with the batch check says itself when stable has overtaken the channel. The installed plugin takes it and stays on the channel.
func TestAPluginOnAChannelIsOfferedStableAndStaysOnTheChannel(t *testing.T) {
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient("http://127.0.0.1:0")
	plugin := pluginUpdateCandidate{id: "p", version: "1.0.0-feature-abc.3.1", pinned: "feature-abc", channel: "feature-abc", revision: "r"}
	target := regclient.UpdateTarget{Version: "1.0.0", Checksum: reviewTestChecksum}
	result := PluginUpdates{}
	result.add(&pluginUpdateGroup{client: pm.registryClient, source: "s"}, plugin, regclient.PluginUpdate{
		ID: "p", Status: regclient.UpdateAvailable, ChannelActive: true, Target: &target,
	})
	require.Len(t, result.Available, 1)
	require.Equal(t, "stable", result.Available[0].Channel)
	require.False(t, result.Available[0].Release.PinChannel)
}

// What a person is offered is installed as it was offered: one press takes it, and it cannot land on another
// installation than the one it was offered for.
func TestAnOfferedReleaseInstallsAsItWasOffered(t *testing.T) {
	const next = "1.1.0"
	data, checksum, signature, key := signedArtifact(t, extensionRelease(t, "good", next, ""))
	var server *httptest.Server
	server = httptest.NewServer(withoutUpdateCheck(func(w http.ResponseWriter, r *http.Request) {
		reply := func(body any) {
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": body}))
		}
		version := published(next, "")
		version.Artifacts[regclient.CurrentPlatform()] = regclient.Artifact{Checksum: checksum, Signature: signature, Size: int64(len(data))}
		switch {
		case strings.HasSuffix(r.URL.Path, "/"+next):
			reply(version)
		case strings.HasSuffix(r.URL.Path, "/versions"):
			reply([]regclient.PluginVersion{version})
		case strings.Contains(r.URL.Path, "/download/"):
			http.Redirect(w, r, server.URL+"/artifact", http.StatusFound)
		default:
			http.ServeContent(w, r, "plugin.tar.gz", time.Time{}, bytes.NewReader(data))
		}
	}))
	defer server.Close()
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("stable")
	pm.registryClient.Configure(server.URL, key)
	addInstalled(pm, "good")

	offered := pm.ListPluginUpdates(t.Context()).Available
	require.Len(t, offered, 1)
	meta, err := pm.InstallRegistryRelease("good", offered[0].Release)
	require.NoError(t, err)
	require.Equal(t, next, meta.Version)
	require.Empty(t, pm.records["good"].ReleaseChannel, "an update does not pin a plugin")

	stays := newTestManager(t)
	stays.registryClient = registry.NewClient(server.URL)
	stays.registryClient.Configure(server.URL, key)
	addInstalled(stays, "good").ReleaseChannel = "feature-abc"
	offeredStable := stays.ListPluginUpdates(t.Context()).Available
	require.Len(t, offeredStable, 1)
	_, installErr := stays.InstallRegistryRelease("good", offeredStable[0].Release)
	require.NoError(t, installErr)
	require.Equal(t, next, stays.records["good"].Metadata.Version)
	require.Equal(t, "feature-abc", stays.records["good"].ReleaseChannel, "stable is an update on the channel, not a way out of it")

	_, err = pm.InstallRegistryRelease("good", offered[0].Release)
	require.ErrorContains(t, err, "Installed plugin changed")
}

// A borrower that is updated before its owner may need what the old owner does not give, so owners are listed first.
func TestOfferedUpdatesListAnOwnerBeforeItsBorrower(t *testing.T) {
	const next = "1.1.0"
	server := updatesRegistry(t, map[string][]regclient.PluginVersion{
		"alpha": {published(next, "")}, "beta": {published(next, "")}, "gamma": {published(next, "")},
	})
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("stable")
	borrows := func(id string, owners ...string) {
		record := addInstalled(pm, id)
		spec := &config.RequiresSpec{}
		for _, owner := range owners {
			spec.Connections = append(spec.Connections, config.ConnectionRequirement{Plugin: owner})
		}
		record.Metadata.Requires = spec
	}
	// alpha borrows from gamma, and gamma from beta. beta and gamma also borrow from each other: neither can be first.
	borrows("alpha", "gamma")
	borrows("beta", "gamma")
	borrows("gamma", "beta")

	offered := pm.ListPluginUpdates(t.Context()).Available
	got := []string{}
	for _, update := range offered {
		got = append(got, update.PluginID)
		require.NotEmpty(t, update.Registry, "a person sees which registry offers it")
	}
	require.Len(t, got, 3)
	require.Equal(t, "alpha", got[2], "the plugin that only borrows comes after those it borrows from")
}

// One press for all is no review of a release: it gives no process to a plugin that had only a part in the window.
func TestAnOfferedReleaseAddsNoProcessToAPluginThatHadNone(t *testing.T) {
	const next = "1.1.0"
	archive := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: "id: good\nversion: " + next + "\ncapabilities:\n  - resource\n"},
		{name: "bin/plugin", mode: 0755, body: "#!/bin/sh\n"},
	})
	data, checksum, signature, key := signedArtifact(t, archive)
	var server *httptest.Server
	server = httptest.NewServer(withoutUpdateCheck(func(w http.ResponseWriter, r *http.Request) {
		reply := func(body any) {
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": body}))
		}
		version := published(next, "")
		version.Artifacts[regclient.CurrentPlatform()] = regclient.Artifact{Checksum: checksum, Signature: signature, Size: int64(len(data))}
		switch {
		case strings.HasSuffix(r.URL.Path, "/"+next):
			reply(version)
		case strings.HasSuffix(r.URL.Path, "/versions"):
			reply([]regclient.PluginVersion{version})
		case strings.Contains(r.URL.Path, "/download/"):
			http.Redirect(w, r, server.URL+"/artifact", http.StatusFound)
		default:
			http.ServeContent(w, r, "plugin.tar.gz", time.Time{}, bytes.NewReader(data))
		}
	}))
	defer server.Close()
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL).WithHostReleaseChannel("stable")
	pm.registryClient.Configure(server.URL, key)
	addInstalled(pm, "good").Metadata.Capabilities = []string{"ui"}

	offered := pm.ListPluginUpdates(t.Context()).Available
	require.Len(t, offered, 1)
	_, err := pm.InstallRegistryRelease("good", offered[0].Release)
	require.ErrorContains(t, err, "adds a program")
	require.Equal(t, "1.0.0", pm.records["good"].Metadata.Version)
}
