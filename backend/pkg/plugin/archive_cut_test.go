package plugin

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// The host can be cut off at any change it makes to its directories: a quit, a crash, a loss of power. These tests install and update with the real transaction over real directories, let the first n changes through and
// fail every one after, which leaves on the disk what a process that died there leaves, and then start a host over it.

const cutPlugin = "acme"

var errCut = errors.New("the process is gone")

type cutHost struct {
	t   *testing.T
	svc *appstate.Service
	pm  *pluginManager
	// bound bounds the wait of the next host for a process that was left. Without one, it has already run out, and a start is over when the host has given up.
	bound func(context.Context) (context.Context, context.CancelFunc)
	// logger is what the next host logs to, where a test listens.
	logger logging.Logger
	// erased is what every host over these directories was told to erase of the plugins' credentials.
	erased *erasures
}

func newCutHost(t *testing.T) *cutHost {
	t.Helper()
	pm, svc := newTestManagerWithState(t)
	h := &cutHost{t: t, svc: svc, pm: pm, erased: &erasures{}}
	h.wire(pm)
	pm.ctx = t.Context()
	return h
}

func (h *cutHost) wire(pm *pluginManager) {
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": struct{}{}}}), nil
	}
	pm.connfullControllers[capability.Resource] = &trackingController{}
	pm.AddUninstallObserver(h.erased)
	if h.logger != nil {
		pm.logger = h.logger
	}
	pm.leftoverBound = h.bound
	if h.bound == nil {
		pm.leftoverBound = func(parent context.Context) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(parent)
			cancel()
			return ctx, cancel
		}
	}
}

// cutAfter lets n changes of the host's directories through and fails every one after. A negative n lets every one through. It answers how many changes were asked for.
func (h *cutHost) cutAfter(n int) *int {
	asked := new(int)
	h.svc.InterruptChanges(func() error {
		*asked++
		if n >= 0 && *asked > n {
			h.erased.gone = true
			return errCut
		}
		return nil
	})
	return asked
}

// start is a start of the host over the same directories: nothing the old manager held is left.
func (h *cutHost) start() error {
	h.t.Helper()
	pm := newTestManager(h.t)
	pm.stateRoot, pm.pluginsRoot = h.svc.RootDir(), h.svc.Plugins()
	pm.pidTracker = NewPIDTracker(pm.stateRoot)
	h.wire(pm)
	h.pm = pm
	ctx, cancel := context.WithCancel(h.t.Context())
	h.t.Cleanup(cancel)
	err := pm.Initialize(ctx)
	if h.bound == nil {
		pm.leftoverWaits.Wait()
	}
	return err
}

func cutArchive(t *testing.T, version string) string {
	t.Helper()
	return writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0o644, body: "id: " + cutPlugin + "\nname: Acme\nversion: " + version + "\ncapabilities: [resource]\n"},
		{name: "bin/", mode: 0o755, dir: true},
		{name: "bin/" + plugintypes.BinaryName(), mode: 0o755, body: "the executable of " + version},
	})
}

func (h *cutHost) install(version string) error {
	_, err := h.pm.InstallPluginFromPath(cutArchive(h.t, version))
	return err
}

// theirs are the files a person's use of the plugin leaves in its directory.
func theirs() []string { return []string{"data/kept", "store/kept"} }

func (h *cutHost) use() {
	h.t.Helper()
	for _, name := range theirs() {
		path := filepath.Join(cutPlugin, name)
		require.NoError(h.t, h.pm.pluginsRoot.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(h.t, h.pm.pluginsRoot.WriteFile(path, []byte(name), 0o600))
	}
}

// installedVersion is the version of the manifest in the plugin's directory, or "" without one.
func (h *cutHost) installedVersion() string {
	data, err := h.svc.Plugins().ReadFile(filepath.Join(cutPlugin, "plugin.yaml"))
	if err != nil {
		return ""
	}
	_, after, _ := strings.Cut(string(data), "version: ")
	version, _, _ := strings.Cut(after, "\n")
	return version
}

func (h *cutHost) listedInState() bool {
	states, err := h.pm.readPluginStateJSON()
	require.NoError(h.t, err)
	for _, state := range states {
		if state.ID == cutPlugin {
			return true
		}
	}
	return false
}

// due is the version the host owes after a start, from what the cut left: "" says that nothing is installed. The commit is the line: before it the old installation, after it the new one. A first installation that the
// inventory lists already has nothing to go back to and is finished.
func (h *cutHost) due(from, to string) string {
	h.t.Helper()
	recovery, err := h.pm.readArchiveRecovery(cutPlugin)
	require.NoError(h.t, err)
	switch {
	case recovery == nil:
		return h.installedVersion()
	case recovery.committed:
		return to
	case from != "":
		return from
	case h.listedInState():
		return to
	default:
		return ""
	}
}

// requireWhole requires a host on which the plugin is wholly one version or wholly absent, what a person had is where it was, and the next installation goes through.
func (h *cutHost) requireWhole(version string, used bool) {
	t := h.t
	t.Helper()
	recovery, err := h.pm.readArchiveRecovery(cutPlugin)
	require.NoError(t, err)
	require.Nil(t, recovery, "the start left the installation unrecovered")
	listed := h.pm.ListPlugins()
	if version == "" {
		require.Empty(t, listed)
	} else {
		require.Len(t, listed, 1)
		require.Equal(t, cutPlugin, listed[0].ID)
		require.Equal(t, string(lifecycle.PhaseRunning), listed[0].Phase, listed[0].LastError)
		require.Equal(t, version, listed[0].Metadata.Version)
		require.Equal(t, version, h.installedVersion())
		require.True(t, h.listedInState())
	}
	if used {
		for _, name := range theirs() {
			data, readErr := h.pm.pluginsRoot.ReadFile(filepath.Join(cutPlugin, name))
			require.NoError(t, readErr)
			assert.Equal(t, name, string(data))
		}
	}
	require.NoError(t, h.install("3.0.0"), "the next installation")
	require.Equal(t, "3.0.0", h.installedVersion())
}

type cutScenario struct{ name, from, to string }

// cutScenarios are what can be cut off: a first installation and an update of a plugin that a person uses.
func cutScenarios() []cutScenario {
	return []cutScenario{{"first installation", "", "1.0.0"}, {"update", "1.0.0", "2.0.0"}}
}

// cutInstall makes a host that was cut off after n changes of its transaction, and answers how many changes it asked for. A negative n cuts nothing.
func cutInstall(t *testing.T, from, to string, n int) (*cutHost, int) {
	t.Helper()
	h := newCutHost(t)
	if from != "" {
		require.NoError(t, h.install(from))
		h.use()
	}
	archive := cutArchive(t, to)
	asked := h.cutAfter(n)
	_, _ = h.pm.InstallPluginFromPath(archive)
	h.uncut()
	return h, *asked
}

func TestAnInstallationCutOffAtAnyChangeIsWholeAfterTheNextStart(t *testing.T) {
	for _, scenario := range cutScenarios() {
		_, changes := cutInstall(t, scenario.from, scenario.to, -1)
		require.Positive(t, changes)
		for n := range changes {
			t.Run(fmt.Sprintf("%s/%d changes", scenario.name, n), func(t *testing.T) {
				h, _ := cutInstall(t, scenario.from, scenario.to, n)
				due := h.due(scenario.from, scenario.to)

				require.NoError(t, h.start())

				h.requireWhole(due, scenario.from != "")
			})
		}
	}
}

// The start that recovers can be cut off too.
func TestARecoveryCutOffAtAnyChangeIsFinishedByTheStartAfter(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: every pair of a cut of the installation and a cut of its recovery")
	}
	for _, scenario := range cutScenarios() {
		_, changes := cutInstall(t, scenario.from, scenario.to, -1)
		for n := range changes {
			measured, _ := cutInstall(t, scenario.from, scenario.to, n)
			recovery, err := measured.pm.readArchiveRecovery(cutPlugin)
			require.NoError(t, err)
			if recovery == nil {
				continue // Nothing was left to recover.
			}
			starting := measured.cutAfter(-1)
			require.NoError(t, measured.start())
			measured.svc.InterruptChanges(nil)
			for m := range *starting {
				t.Run(fmt.Sprintf("%s/%d changes then %d", scenario.name, n, m), func(t *testing.T) {
					h, _ := cutInstall(t, scenario.from, scenario.to, n)
					due := h.due(scenario.from, scenario.to)
					h.cutAfter(m)
					_ = h.start()
					h.uncut()
					if due == "" && h.listedInState() {
						due = scenario.to
					}

					require.NoError(t, h.start())

					h.requireWhole(due, scenario.from != "")
				})
			}
		}
	}
}
