package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/opener"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/ownservers"
	"github.com/omniviewdev/omniview/internal/version"
	sdkprofiling "github.com/omniviewdev/plugin-sdk/pkg/profiling"
)

// The bound call refuses the host's own server, as the opener does: the service passes the servers it was told of, and nothing is started for a refusal.
func TestTheBoundOpenerRefusesTheHostsOwnServersAndTheOtherSchemes(t *testing.T) {
	service := NewAppService(devcontract.InstanceDescriptor{})
	service.setOwnServers(func() []string { return []string{"localhost:34115", "", "127.0.0.1:41111"} })
	for raw, reason := range map[string]opener.Reason{
		"http://127.1:34115/":    opener.ReasonOwnServer,
		"http://localhost:41111": opener.ReasonOwnServer,
		"vscode://file/x":        opener.ReasonScheme,
		"https://u@a.example/":   opener.ReasonUserinfo,
	} {
		got, err := service.OpenExternalURL(raw)
		require.NoError(t, err)
		assert.Equal(t, opener.Result{Opened: false, Reason: reason}, got, raw)
	}
}

// The application server is where Wails binds it: WAILS_SERVER_HOST and WAILS_SERVER_PORT override the configured host and port (the e2e harness and the
// docs run on 34215), and a port that is not one is ignored as Wails ignores it.
func TestTheApplicationServerIsWhereWailsBindsIt(t *testing.T) {
	t.Setenv("WAILS_SERVER_HOST", "") // what the environment holds is not the test's
	t.Setenv("WAILS_SERVER_PORT", "")
	assert.Equal(t, "localhost:34115", wailsServerAddress(), "the control: the configured address")
	t.Setenv("WAILS_SERVER_PORT", "34215")
	assert.Equal(t, "localhost:34215", wailsServerAddress())
	t.Setenv("WAILS_SERVER_HOST", "0.0.0.0")
	assert.Equal(t, "0.0.0.0:34215", wailsServerAddress())
	t.Setenv("WAILS_SERVER_PORT", "70000")
	assert.Equal(t, "0.0.0.0:34115", wailsServerAddress(), "a port out of range is ignored")
	t.Setenv("WAILS_SERVER_PORT", "abc")
	assert.Equal(t, "0.0.0.0:34115", wailsServerAddress())

	t.Setenv("WAILS_SERVER_HOST", "")
	t.Setenv("WAILS_SERVER_PORT", "34215")
	if version.ServerBuild {
		service := NewAppService(devcontract.InstanceDescriptor{})
		service.setOwnServers(func() []string { return hostServers() })
		got, err := service.OpenExternalURL("http://127.0.0.1:34215/")
		require.NoError(t, err)
		assert.Equal(t, opener.Result{Opened: false, Reason: opener.ReasonOwnServer}, got)
	}
}

// Wails listens on the application server's address in the server build only: in the native build a user's service on that port is not the host's.
func TestTheApplicationServerIsAnOwnServerInTheServerBuildOnly(t *testing.T) {
	t.Setenv("WAILS_SERVER_HOST", "")
	t.Setenv("WAILS_SERVER_PORT", "")
	if version.ServerBuild {
		assert.Contains(t, hostServers(), "localhost:34115")
		return
	}
	assert.NotContains(t, hostServers(), "localhost:34115")
	assert.NotContains(t, hostServers(), wailsServerAddress())
}

func TestEveryListenerThatRegisteredItselfIsAnOwnServer(t *testing.T) {
	remove := ownservers.Add("127.0.0.1:45671")
	servers := hostServers(func() []string { return []string{"127.0.0.1:45672"} })
	assert.Contains(t, servers, "127.0.0.1:45671")
	assert.Contains(t, servers, "127.0.0.1:45672")
	remove()
	assert.NotContains(t, hostServers(), "127.0.0.1:45671")
}

// The Vite servers of the dev instances, the diagnostics endpoint and the host profiler are own servers through the one wiring main uses.
func TestTheWiringOfTheSourcesNamesTheViteServersTheDiagnosticsAndTheProfiler(t *testing.T) {
	sources := ownServerSources(func() string { return "127.0.0.1:45001" }, func() string { return "127.0.0.1:45002" }, func() []string { return []string{"127.0.0.1:45003"} })
	service := NewAppService(devcontract.InstanceDescriptor{})
	service.setOwnServers(func() []string { return hostServers(sources) })
	for _, raw := range []string{"http://localhost:45001/", "http://localhost:45002/", "http://[::1]:45003/"} {
		got, err := service.OpenExternalURL(raw)
		require.NoError(t, err)
		assert.Equal(t, opener.Result{Opened: false, Reason: opener.ReasonOwnServer}, got, raw)
	}
	assert.Equal(t, []string{"127.0.0.1:45001", "127.0.0.1:45002", "127.0.0.1:45003"}, sources())
}

// The profiler is listed while it runs, from the status it really has: a real profiler on a free port, whose status URL is `http://127.0.0.1:<port>/debug/pprof/`.
func TestTheRealProfilersAddressIsAnOwnServerWhileItRunsAndNotAfter(t *testing.T) {
	profiler := sdkprofiling.New(sdkprofiling.Config{Enabled: true, Port: 0}, "test")
	require.NoError(t, profiler.Start())
	t.Cleanup(func() { _ = profiler.Close() })
	status := profiler.GetStatus()
	require.True(t, status.Running, status.Error)
	source := func() string {
		current := profiler.GetStatus()
		return profilerAddress(current.Running, current.URL)
	}
	service := NewAppService(devcontract.InstanceDescriptor{})
	service.setOwnServers(func() []string {
		return hostServers(ownServerSources(func() string { return "" }, source, func() []string { return nil }))
	})
	got, err := service.OpenExternalURL(status.URL + "cmdline")
	require.NoError(t, err)
	assert.Equal(t, opener.Result{Opened: false, Reason: opener.ReasonOwnServer}, got)
	require.NoError(t, profiler.Close())
	assert.Empty(t, source(), "a closed profiler keeps no address")
	assert.Empty(t, profilerAddress(true, ""))
	assert.Empty(t, profilerAddress(false, status.URL))
}

// Wails' own MCP server, compiled in with -tags mcp, listens where WAILS_MCP_HOST and WAILS_MCP_PORT say (9099 by default).
func TestWailsMCPServerIsAnOwnServerInTheBuildsThatHaveIt(t *testing.T) {
	t.Setenv("WAILS_MCP_HOST", "")
	t.Setenv("WAILS_MCP_PORT", "")
	address, ok := wailsMCPAddress()
	assert.True(t, ok)
	assert.Equal(t, "127.0.0.1:9099", address)
	t.Setenv("WAILS_MCP_PORT", "9100")
	address, _ = wailsMCPAddress()
	assert.Equal(t, "127.0.0.1:9100", address)
	t.Setenv("WAILS_MCP_PORT", "0")
	_, ok = wailsMCPAddress()
	assert.False(t, ok, "a free port is not known")
	t.Setenv("WAILS_MCP_PORT", "")
	if version.MCPBuild {
		assert.Contains(t, hostServers(), "127.0.0.1:9099")
		return
	}
	assert.NotContains(t, hostServers(), "127.0.0.1:9099", "the native build has no such server")
}
