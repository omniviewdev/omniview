package plugin

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

const (
	killedUpdateDirectory = "OMNIVIEW_TEST_KILLED_UPDATE_DIRECTORY"
	killedUpdateLoading   = "the new version is loading"
)

// sharedHost is a host over the state directory that the test and its child process both use.
func sharedHost(t *testing.T, dir string) *cutHost {
	t.Helper()
	svc, err := appstate.New(appstate.WithRoot(dir), appstate.WithFlock(false))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, svc.Close()) })
	return &cutHost{t: t, svc: svc, pm: nil, erased: &erasures{}}
}

// A real process, killed with no deferred function and no cleanup while the new version of an update loads: the old version's files are moved aside and the plugin's data is with the new one.
func TestAnUpdateOfAKilledProcessIsUndoneByTheNextStart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestKilledUpdateHelperProcess$", "-test.count=1")
	child.Env = append(os.Environ(), killedUpdateDirectory+"="+dir)
	held, err := child.StdinPipe()
	require.NoError(t, err)
	defer func() { _ = held.Close() }()
	output, err := child.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, child.Start())
	lines := bufio.NewScanner(output)
	loading := false
	for !loading && lines.Scan() {
		loading = lines.Text() == killedUpdateLoading
	}
	require.True(t, loading, "the child ended before the new version loaded")

	require.NoError(t, child.Process.Kill())
	require.Error(t, child.Wait())

	h := sharedHost(t, dir)
	require.NoError(t, h.start())
	h.requireWhole("1.0.0", true)
}

// TestKilledUpdateHelperProcess is the child of the test above. It does nothing in a normal run.
func TestKilledUpdateHelperProcess(t *testing.T) {
	dir := os.Getenv(killedUpdateDirectory)
	if dir == "" {
		t.Skip("helper process of TestAnUpdateOfAKilledProcessIsUndoneByTheNextStart")
	}
	h := sharedHost(t, dir)
	require.NoError(t, h.start())
	require.NoError(t, h.install("1.0.0"))
	h.use()
	h.pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		_, _ = os.Stdout.WriteString("\n" + killedUpdateLoading + "\n")
		// Held until the parent kills the process; a parent that is gone closes the pipe.
		_, _ = os.Stdin.Read(make([]byte, 1))
		os.Exit(1)
		return nil, nil
	}
	_ = h.install("2.0.0")
}
