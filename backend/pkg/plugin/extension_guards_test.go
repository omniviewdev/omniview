package plugin

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// Each test here fails when one guard of the generation fence is taken out, a guard that no other test exercises.

// exitingBackend is a backend whose process can be made to exit; the in-process one never does.
type exitingBackend struct {
	plugintypes.PluginBackend
	exited atomic.Bool
}

func (b *exitingBackend) Exited() bool { return b.exited.Load() }

// The record of a plugin whose process died still says Running until the crash is noticed: until then only the
// process itself says that its source is gone.
func TestAnExtensionSourceEndsWhenItsProcessExits(t *testing.T) {
	pm := newTestManager(t)
	installPluginFixture(t, pm, "flux", []string{"resource", "ui"}, true)
	require.NoError(t, pm.pluginsRoot.MkdirAll("flux/assets", 0755))
	require.NoError(t, pm.pluginsRoot.WriteFile("flux/assets/extensions.v1.json", []byte(extensionManifestFor("flux")), 0644))
	require.NoError(t, pm.pluginsRoot.WriteFile("flux/assets/views.js", []byte(extensionViewsFor("flux")), 0644))
	backend := &exitingBackend{PluginBackend: plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
		Providers: map[string]interface{}{"resource": "provider"},
	})}
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) { return backend, nil }
	_, err := pm.LoadPlugin("flux", nil)
	require.NoError(t, err)
	generation := extensionGeneration(t, pm, "flux")
	_, err = pm.ReadExtensionAsset("flux", generation, "views")
	require.NoError(t, err, "while its process runs, its module reads")

	backend.exited.Store(true)
	require.Equal(t, string(lifecycle.PhaseRunning), listedPlugin(t, pm, "flux").Phase, "the record has not noticed")
	requireNoSource(t, pm, "flux", generation, "a process that exited publishes no source")
}

func TestAnExtensionSourceBelongsToTheStateMachineOfItsLoad(t *testing.T) {
	pm := newTestManager(t)
	installExtension(t, pm, "flux")
	generation := extensionGeneration(t, pm, "flux")
	// Another Running record under the ID, however it got there, is not the load that the generation was issued for.
	pm.recordsMu.Lock()
	pm.records["flux"] = plugintypes.NewPluginRecord("flux", pm.records["flux"].Metadata, lifecycle.PhaseRunning)
	pm.recordsMu.Unlock()
	requireNoSource(t, pm, "flux", generation, "a record with another state machine")
}

// A crash takes the source away first: the window is told, and the plugin is recovered, after. The record still says
// Running when the crash is announced, so only the retirement at the start of the crash handler fences the source.
func TestACrashRetiresTheSourceBeforeAnythingIsToldOrRecovered(t *testing.T) {
	pm := newTestManager(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the manager's own retry gives up at once
	pm.ctx = ctx
	installExtension(t, pm, "flux")
	generation := extensionGeneration(t, pm, "flux")
	announced := false
	pm.emitter = extensionEventFunc(func(event string, _ ...any) {
		if event != EventCrash {
			return
		}
		announced = true
		require.Equal(t, string(lifecycle.PhaseRunning), listedPlugin(t, pm, "flux").Phase)
		requireNoSource(t, pm, "flux", generation, "a crash")
	})

	pm.HandlePluginCrash("flux")

	require.True(t, announced)
}

// A replacement that cannot start because the original refuses to stop leaves the original running: its source comes
// back under a new generation, and the windows that dropped the old one are told.
func TestARefusedUnloadResumesTheOriginalUnderANewGeneration(t *testing.T) {
	pm := newTestManager(t)
	installExtension(t, pm, "flux")
	old := extensionGeneration(t, pm, "flux")
	pm.connlessControllers[sdktypes.CapabilitySettings] = &transactionStopFailure{}
	announced := 0
	pm.emitter = extensionEventFunc(func(event string, _ ...any) {
		if event == EventInventoryChanged {
			announced++
		}
	})

	_, err := pm.InstallPluginFromPath(extensionPackage(t, "flux", ""))

	require.Error(t, err, "the replacement is refused")
	fresh := extensionGeneration(t, pm, "flux")
	require.NotEqual(t, old, fresh)
	require.Equal(t, 1, announced)
	_, err = pm.ReadExtensionAsset("flux", old, "views")
	require.ErrorIs(t, err, errExtensionUnavailable)
	_, err = pm.ReadExtensionAsset("flux", fresh, "views")
	require.NoError(t, err)
}

// os.Root follows a link that stays inside its root, so a name that was a directory when it was inspected and became a
// link to another plugin's directory before it was opened would pass that plugin's files off as its own. Only the
// comparison of what was opened with what was inspected refuses it.
func TestADirectoryReplacedAfterItWasInspectedIsNotOpened(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "alpha"), 0o755))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "beta"), 0o755))
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })
	before, err := root.Lstat("beta")
	require.NoError(t, err)
	opened, err := openDescribedDirectory(root, "beta", before)
	require.NoError(t, err, "while it is still the directory that was inspected, it opens")
	require.NoError(t, opened.Close())

	refused := func(why string) {
		t.Helper()
		_, openErr := openDescribedDirectory(root, "beta", before)
		require.ErrorIs(t, openErr, errExtensionUnavailable, why)
	}
	require.NoError(t, os.Rename(filepath.Join(dir, "beta"), filepath.Join(dir, "beta-moved")))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "beta"), 0o755))
	refused("another directory under the same name")
	require.NoError(t, os.Remove(filepath.Join(dir, "beta")))
	if err = os.Symlink("alpha", filepath.Join(dir, "beta")); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
	refused("a link to another plugin's directory")
}

// The same for the module itself: a name that was a regular file when it was inspected is another file when it is opened.
func TestAFileReplacedAfterItWasInspectedIsNotRead(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "views.js"), []byte("inspected"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "other.js"), []byte("another file"), 0o644))
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })
	before, err := root.Lstat("views.js")
	require.NoError(t, err)
	data, err := readDescribedFile(root, "views.js", before, extensionModuleLimit)
	require.NoError(t, err)
	require.Equal(t, "inspected", string(data), "while it is still the file that was inspected, it reads")

	require.NoError(t, os.Rename(filepath.Join(dir, "other.js"), filepath.Join(dir, "views.js")))
	_, err = readDescribedFile(root, "views.js", before, extensionModuleLimit)
	require.ErrorIs(t, err, errExtensionUnavailable)
}
