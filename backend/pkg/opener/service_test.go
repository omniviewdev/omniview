package opener

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/ownservers"
	"github.com/omniviewdev/omniview/internal/version"
	sdkprofiling "github.com/omniviewdev/plugin-sdk/pkg/profiling"
)

// boundOpener is the service a page calls, over an opener that was told where the host's own servers are. It starts no
// browser: a test of it asks only for what is refused.
func boundOpener(own func() []string) *Service {
	opener := withOpen(func(string) error { return nil })
	opener.SetOwn(own)
	return NewService(opener)
}

// The bound call refuses the host's own server, as the opener does: the servers the opener was told of count, and nothing is started for a refusal.
func TestTheBoundOpenerRefusesTheHostsOwnServersAndTheOtherSchemes(t *testing.T) {
	service := boundOpener(func() []string { return []string{"localhost:34115", "", "127.0.0.1:41111"} })
	for raw, reason := range map[string]Reason{
		"http://127.1:34115/":    ReasonOwnServer,
		"http://localhost:41111": ReasonOwnServer,
		"vscode://file/x":        ReasonScheme,
		"https://u@a.example/":   ReasonUserinfo,
	} {
		got, err := service.OpenExternalURL(raw)
		require.NoError(t, err)
		assert.Equal(t, Result{Opened: false, Reason: reason}, got, raw)
	}
}

// In the server build the application server is refused where Wails binds it.
func TestTheBoundOpenerRefusesTheApplicationServerOfAServerBuild(t *testing.T) {
	t.Setenv("WAILS_SERVER_HOST", "")
	t.Setenv("WAILS_SERVER_PORT", "34215")
	if !version.ServerBuild {
		return
	}
	got, err := boundOpener(func() []string { return ownservers.Host() }).OpenExternalURL("http://127.0.0.1:34215/")
	require.NoError(t, err)
	assert.Equal(t, Result{Opened: false, Reason: ReasonOwnServer}, got)
}

// The Vite servers of the dev instances, the diagnostics endpoint and the host profiler are own servers through the one wiring main uses.
func TestTheWiringOfTheSourcesNamesTheViteServersTheDiagnosticsAndTheProfiler(t *testing.T) {
	sources := ownservers.Sources(func() string { return "127.0.0.1:45001" }, func() string { return "127.0.0.1:45002" }, func() []string { return []string{"127.0.0.1:45003"} })
	service := boundOpener(func() []string { return ownservers.Host(sources) })
	for _, raw := range []string{"http://localhost:45001/", "http://localhost:45002/", "http://[::1]:45003/"} {
		got, err := service.OpenExternalURL(raw)
		require.NoError(t, err)
		assert.Equal(t, Result{Opened: false, Reason: ReasonOwnServer}, got, raw)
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
		return ownservers.ProfilerAddress(current.Running, current.URL)
	}
	service := boundOpener(func() []string {
		return ownservers.Host(ownservers.Sources(func() string { return "" }, source, func() []string { return nil }))
	})
	got, err := service.OpenExternalURL(status.URL + "cmdline")
	require.NoError(t, err)
	assert.Equal(t, Result{Opened: false, Reason: ReasonOwnServer}, got)
	require.NoError(t, profiler.Close())
	assert.Empty(t, source(), "a closed profiler keeps no address")
	assert.Empty(t, ownservers.ProfilerAddress(true, ""))
	assert.Empty(t, ownservers.ProfilerAddress(false, status.URL))
}
