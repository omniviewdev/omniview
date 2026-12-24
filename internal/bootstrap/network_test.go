package bootstrap

import (
	"context"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/internal/netconfig"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// A commit of the proxy settings reaches the transport that is already in use, and a commit that the validator refuses does not.
func TestProxyCommitsReachTheTransport(t *testing.T) {
	store, err := settingsstore.Open(filepath.Join(t.TempDir(), "settings.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	service, err := settingsservice.Initialize(settingsservice.Options{Store: store, Categories: []pkgsettings.Category{coresettings.Network}})
	require.NoError(t, err)

	transport := &http.Transport{}
	controller, errs := netconfig.Install(transport, netconfig.FromValues(service.CategoryValues("network")))
	require.Empty(t, errs)
	bootstrap := &Service{Settings: service, Network: controller}
	bootstrap.attachSettingsEffects(context.Background())
	binding := &settingsservice.Binding{Service: service}
	host := settingsservice.Scope{Kind: "host"}

	proxyOf := func() *url.URL {
		t.Helper()
		request, reqErr := http.NewRequest(http.MethodGet, "https://registry.example.com/", http.NoBody)
		require.NoError(t, reqErr)
		got, proxyErr := transport.Proxy(request)
		require.NoError(t, proxyErr)
		return got
	}

	t.Setenv("HTTPS_PROXY", "")
	require.Nil(t, proxyOf())

	result, err := binding.Commit(t.Context(), host, map[string]any{"network.proxyMode": "manual", "network.proxyUrl": "http://corp.proxy:3128"})
	require.NoError(t, err)
	require.True(t, result.Applied)
	require.Equal(t, "corp.proxy:3128", proxyOf().Host)

	_, err = binding.Commit(t.Context(), host, map[string]any{"network.proxyUrl": "http://user:secret@corp.proxy:3128"})
	require.Error(t, err)
	require.Equal(t, "corp.proxy:3128", proxyOf().Host, "a refused value changes nothing")

	_, err = binding.Commit(t.Context(), host, map[string]any{"network.proxyMode": "none"})
	require.NoError(t, err)
	require.Nil(t, proxyOf())
}
