package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
	regclient "github.com/omniviewdev/registry"
)

func setShowFeatureChannels(pm *pluginManager, on bool) {
	pm.settingsProvider = pkgsettings.NewProvider(pkgsettings.ProviderOpts{PluginSettings: []pkgsettings.Category{{
		ID: "developer", Settings: map[string]pkgsettings.Setting{
			"show_feature_channels": {ID: "show_feature_channels", Type: pkgsettings.Toggle, Default: on},
		},
	}}})
}

// A registry whose one plugin has only builds of a feature channel. It lists the plugin to a host that wishes for it and to no other.
func TestPluginWithOnlyChannelBuildsIsListedAndPinned(t *testing.T) {
	const id, channel, release = "sample", "feature-rc", "0.1.0-feature-rc.1.1"
	const wish = "include_feature_channels"
	data, checksum, signature, key := signedArtifact(t, extensionRelease(t, id, release, ""))
	var asked []*url.URL
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(body any) {
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": body}))
		}
		listing := map[string]any{
			"id": id, "name": "Sample", "readme": "# Sample", "latest_version": "", "latest_release_at": nil, "version": nil,
			"channel_builds": []map[string]any{
				{"channel": channel, "version": release, "published_at": "2026-12-20T10:00:00Z"},
				{"channel": "stable", "version": "9.0.0", "published_at": "2026-12-20T10:00:00Z"},
				{"channel": "feature-other", "version": release, "published_at": "2026-12-20T10:00:00Z"},
			},
		}
		build := regclient.PluginVersion{PluginID: id, Version: release, Channel: channel, Artifacts: map[string]regclient.Artifact{
			regclient.CurrentPlatform(): {Checksum: checksum, Size: int64(len(data)), Signature: signature}}}
		if r.URL.Path != "/artifact" {
			asked = append(asked, r.URL)
		}
		wished := r.URL.Query().Get(wish) == "true"
		switch r.URL.Path {
		case "/v1/plugins":
			if wished {
				reply([]any{listing, map[string]any{"id": "released", "latest_version": "1.0.0"}})
				return
			}
			reply([]any{map[string]any{"id": "released", "latest_version": "1.0.0"}})
		case "/v1/plugins/" + id:
			if !wished {
				http.NotFound(w, r)
				return
			}
			reply(listing)
		case "/v1/plugins/" + id + "/versions":
			if r.URL.Query().Get("channel") != channel {
				reply([]regclient.PluginVersion{})
				return
			}
			reply([]regclient.PluginVersion{build})
		case "/v1/plugins/" + id + "/versions/" + release:
			reply(build)
		case "/v1/plugins/" + id + "/download/" + release + "/" + regclient.CurrentPlatform():
			http.Redirect(w, r, "http://"+r.Host+"/artifact", http.StatusFound)
		case "/artifact":
			http.ServeContent(w, r, "plugin.tar.gz", time.Time{}, bytes.NewReader(data))
		default:
			t.Errorf("unexpected lookup: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(server.URL)
	pm.registryClient.Configure(server.URL, key)
	pm.registries = newRegistrySet(pm, &registryTestVault{items: make(map[string]string)})
	service := &RegistryService{set: pm.registries, authorize: func(context.Context) bool { return true }}
	source := pm.primaryRegistry().Source
	list := func() string {
		t.Helper()
		direct, err := pm.ListAvailablePlugins()
		require.NoError(t, err)
		served, err := service.ListRegistryPlugins(t.Context(), source)
		require.NoError(t, err)
		body, err := json.Marshal(direct)
		require.NoError(t, err)
		same, err := json.Marshal(served)
		require.NoError(t, err)
		require.JSONEq(t, string(body), string(same))
		return string(body)
	}

	setShowFeatureChannels(pm, false)
	off := list()
	require.NotContains(t, off, id)
	require.NotContains(t, off, "channel_builds")
	_, err := pm.GetPluginReadme(id)
	require.Error(t, err)
	for _, address := range asked {
		require.False(t, address.Query().Has(wish), "asked with the setting off: %s", address)
	}

	// The next read has the setting, with no restart.
	setShowFeatureChannels(pm, true)
	asked = nil
	var listed []map[string]any
	require.NoError(t, json.Unmarshal([]byte(list()), &listed))
	require.Len(t, listed, 2)
	require.Empty(t, listed[0]["latest_version"])
	require.Equal(t, []any{map[string]any{"channel": channel, "version": release, "published_at": "2026-12-20T10:00:00Z"}},
		listed[0]["channel_builds"], "a build that no channel of its name can hold is not offered")
	require.NotContains(t, listed[1], "channel_builds")
	readme, err := pm.GetPluginReadme(id)
	require.NoError(t, err)
	require.Equal(t, "# Sample", readme)
	readme, err = service.GetRegistryReadme(t.Context(), source, id)
	require.NoError(t, err)
	require.Equal(t, "# Sample", readme)

	history, err := pm.GetBuiltinRegistryReleaseHistory(t.Context(), id, channel, 0)
	require.NoError(t, err)
	require.Len(t, history.Versions, 1)
	pick := history.Versions[0]
	_, err = pm.InstallRegistryRelease(id, RegistryRelease{
		Version: pick.Version, Channel: pick.Channel, PinChannel: true, RegistrySource: pick.RegistrySource, ArtifactChecksum: pick.ArtifactChecksum,
	})
	require.NoError(t, err)
	for _, address := range asked {
		wants := address.Path == "/v1/plugins" || address.Path == "/v1/plugins/"+id
		require.Equal(t, wants, address.Query().Has(wish), "the wish is of the catalog and a plugin's page only: %s", address)
	}

	// The setting off again: the plugin keeps its channel, and the builds of it are still read.
	setShowFeatureChannels(pm, false)
	require.Equal(t, channel, pm.records[id].ReleaseChannel)
	asked = nil
	history, err = pm.GetBuiltinRegistryReleaseHistory(t.Context(), id, "", 0)
	require.NoError(t, err)
	require.Equal(t, channel, history.EffectiveChannel)
	require.Len(t, history.Versions, 1)
	require.Len(t, asked, 1)
	require.Equal(t, channel, asked[0].Query().Get("channel"))
	require.NotContains(t, asked[0].RawQuery, wish)
}
