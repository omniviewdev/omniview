package plugin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/pluginlog"
)

func TestLinkedThemeSavesKeepOneRunningCatalog(t *testing.T) {
	pm, state := newTestManagerWithState(t)
	servers := devserver.NewDevServerManager(pm.logger, state.RootDir(), state.Plugins(),
		&PluginRefAdapter{Mgr: pm}, &PluginReloaderAdapter{Mgr: pm}, nil)
	pm.SetDevServerManager(servers)
	stopped := false
	defer func() {
		if !stopped {
			pm.Shutdown()
		}
	}()
	logs, err := pluginlog.NewManager(t.TempDir(), pluginlog.DefaultRotation())
	require.NoError(t, err)
	pm.SetPluginLogManager(logs)

	source, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	manifest := "id: arctic\nname: Arctic\nversion: 1.0.0\ncapabilities: [themes]\nthemes:\n  families: [" + themePath + "]\n"
	writeBundleFile(t, pm.pluginsRoot.ResolvePath(themeOwner), pluginMetaFile, manifest)
	writeBundleFile(t, source, pluginMetaFile, manifest)
	writeBundleFile(t, source, themePath, themeFamily("#81A1C1"))

	service := &ThemeService{Mgr: pm}
	type notification struct {
		data     []any
		snapshot ThemeFamiliesSnapshot
	}
	events := make(chan notification, 16)
	pm.emitter = extensionEventFunc(func(event string, data ...any) {
		if event == EventThemesChanged {
			events <- notification{data: data, snapshot: service.ListThemeFamilies(t.Context())}
		}
	})
	next := func() ThemeFamiliesSnapshot {
		t.Helper()
		select {
		case got := <-events:
			require.Equal(t, []any{themeOwner}, got.data)
			return got.snapshot
		case <-time.After(3 * time.Second):
			t.Fatal("no linked theme catalog event")
			return ThemeFamiliesSnapshot{}
		}
	}

	opts := &LoadPluginOptions{DevMode: true, DevModePath: source}
	info, err := pm.LoadPlugin(themeOwner, opts)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	initial := next()
	require.Equal(t, themeFamily("#81A1C1"), onlyThemeDocument(t, initial))
	pm.recordsMu.RLock()
	original := pm.records[themeOwner]
	watch := pm.linkedThemeWatches[themeOwner]
	pm.recordsMu.RUnlock()
	require.NotNil(t, watch)

	family := filepath.Join(source, themePath)
	atomicThemeSave(t, family, themeFamily("#F3A6E8"))
	good := next()
	require.Equal(t, themeFamily("#F3A6E8"), onlyThemeDocument(t, good))
	require.Equal(t, initial.Owners[0].Lifetime, good.Owners[0].Lifetime)
	require.NotEqual(t, initial.Owners[0].Revision, good.Owners[0].Revision)

	rejected := func(count int, file string) {
		t.Helper()
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			entries := logs.GetLogs(themeOwner, 0)
			require.Len(c, entries, count)
			require.Contains(c, entries[count-1].Message, file)
			problems := servers.GetDevServerProblems(themeOwner)
			require.Len(c, problems, 1)
			require.Equal(c, devserver.SeverityError, problems[0].Severity)
			require.Contains(c, problems[0].Message, file)
		}, 3*time.Second, 15*time.Millisecond)
		require.Equal(t, good, service.ListThemeFamilies(t.Context()))
		require.Empty(t, events, "a rejected update must not announce a palette change")
	}
	atomicThemeSave(t, family, themeFamily("invalid"))
	rejected(1, themePath)
	atomicThemeSave(t, family, themeFamily("#ABCDEF"))
	good = next()
	require.Equal(t, themeFamily("#ABCDEF"), onlyThemeDocument(t, good))
	require.Empty(t, servers.GetDevServerProblems(themeOwner))

	// Even an in-root symlink must not make an undeclared generated output a theme.
	writeBundleFile(t, source, "build/other.theme.json", themeFamily("#FEDCBA"))
	require.NoError(t, os.Symlink("../build/other.theme.json", family+".link"))
	require.NoError(t, os.Rename(family+".link", family))
	rejected(2, themePath)
	atomicThemeSave(t, family, themeFamily("#ABCDEF"))
	require.Eventually(t, func() bool { return len(servers.GetDevServerProblems(themeOwner)) == 0 }, 3*time.Second, 15*time.Millisecond)
	require.Empty(t, events, "a byte-identical repair should clear Problems without republishing paint")

	// Editing the manifest to list a missing family is invalid. Then creating
	// that file must recover without another manifest save or plugin reload.
	const extra = "themes/second.theme.json"
	atomicThemeSave(t, filepath.Join(source, pluginMetaFile), strings.Replace(manifest, themePath+"]", themePath+", "+extra+"]", 1))
	rejected(3, extra)
	second := strings.Replace(themeFamily("#D0D1D2"), `"id":"arctic"`, `"id":"second"`, 1)
	writeBundleFile(t, source, extra, second)
	both := next()
	require.Len(t, both.Owners, 1)
	require.Len(t, both.Owners[0].Families, 2)
	require.Equal(t, second, string(both.Owners[0].Families[1]))
	atomicThemeSave(t, filepath.Join(source, pluginMetaFile), manifest)
	require.Equal(t, onlyThemeDocument(t, good), onlyThemeDocument(t, next()))
	pm.recordsMu.RLock()
	record := pm.records[themeOwner]
	pm.recordsMu.RUnlock()
	require.Same(t, original, record, "saving theme files cannot restart the plugin")

	// Hold a validated edit at the publication boundary while retiring the
	// original binding. Neither its palette nor its event may cross a rebind.
	publishLate := func() func() {
		ops := pm.pluginOpsLock(themeOwner)
		ops.Lock()
		defer ops.Unlock()
		atomicThemeSave(t, family, themeFamily("#CDEFED"))
		candidate, sample, readErr := pm.readInitialThemes(themeOwner, source, record.Metadata)
		require.NoError(t, readErr)
		require.NoError(t, pm.unloadPluginLocked(themeOwner))
		return func() { pm.publishLinkedThemeUpdate(watch, sample.files, candidate.Documents, nil) }
	}()
	require.Empty(t, next().Owners)
	atomicThemeSave(t, family, themeFamily("#ABCDEF"))
	_, err = pm.LoadPlugin(themeOwner, opts)
	require.NoError(t, err)
	reloaded := next()
	require.Equal(t, onlyThemeDocument(t, good), onlyThemeDocument(t, reloaded))
	require.NotEqual(t, good.Owners[0].Lifetime, reloaded.Owners[0].Lifetime)
	publishLate()
	require.Equal(t, reloaded, service.ListThemeFamilies(t.Context()))
	require.Empty(t, events)
	pm.recordsMu.RLock()
	watch = pm.linkedThemeWatches[themeOwner]
	pm.recordsMu.RUnlock()
	pm.Shutdown()
	stopped = true
	require.Empty(t, next().Owners)
	atomicThemeSave(t, family, themeFamily("#EDEDED"))
	pm.pollLinkedThemes(watch)
	// Quit fences new loads as well as edits that were already in flight.
	publishLate()
	_, err = pm.LoadPlugin(themeOwner, opts)
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, pm.ListThemeFamilies().Owners)
	require.Empty(t, events)
}

func TestLinkedThemeStartupPinsAdmittedCapabilities(t *testing.T) {
	pm, state := newTestManagerWithState(t)
	servers := devserver.NewDevServerManager(pm.logger, state.RootDir(), state.Plugins(),
		&PluginRefAdapter{Mgr: pm}, &PluginReloaderAdapter{Mgr: pm}, nil)
	pm.SetDevServerManager(servers)
	t.Cleanup(func() { require.NoError(t, servers.ServiceShutdown()) })
	t.Cleanup(pm.Shutdown)
	const dataOnly = "id: arctic\nname: Arctic\nversion: 1.0.0\ncapabilities: [themes]\nthemes:\n  families: [" + themePath + "]\n"
	source := devSourceFixture(t, dataOnly)
	writeBundleFile(t, source, themePath, themeFamily("#81A1C1"))
	manifest := filepath.Join(source, pluginMetaFile)
	executable := strings.Replace(dataOnly, "[themes]", "[themes, resource, ui]", 1)
	pm.emitter = extensionEventFunc(func(event string, _ ...any) {
		if event == EventDevInstallStart {
			// The review has admitted a data-only manifest. A save before the
			// install copy must not replace that manifest with this one.
			atomicThemeSave(t, manifest, executable)
		}
	})
	_, err := pm.InstallDevPluginFromPath(source)
	require.ErrorContains(t, err, "changed identity or capabilities")
	captured, err := pm.pluginsRoot.ReadFile(filepath.Join(themeOwner, pluginMetaFile))
	require.NoError(t, err)
	require.Equal(t, dataOnly, string(captured))
	require.False(t, servers.IsManaged(themeOwner))
	require.Empty(t, pm.ListThemeFamilies().Owners)

	pm.emitter = testNoopEmitter{}
	atomicThemeSave(t, manifest, dataOnly)
	_, err = pm.InstallDevPluginFromPath(source)
	require.NoError(t, err)
	ready := servers.GetDevServerState(themeOwner)
	require.True(t, ready.Ready, "data-only generation still participates in the dev lifecycle")
	require.Equal(t, devserver.DevProcessStatusNotApplicable, ready.ViteStatus)
	require.Equal(t, devserver.StageNotApplicable, ready.BuildStatus)
	active := pm.ListThemeFamilies()
	require.Len(t, active.Owners, 1)
	require.Equal(t, themeOwner, active.Owners[0].OwnerID)
	require.Contains(t, active.Owners[0].VariantLifetimes, themeID)
	require.NotEmpty(t, active.Owners[0].Lifetime)
	revision := active.Owners[0].Revision
	refusal := []ThemeVariantRefusal{{ID: themeID, Issues: []ThemeVariantIssue{{Code: "contrast_failed", Detail: "fg/bg-island"}}}}
	pm.ReportThemeRefusals(themeOwner, revision, refusal)
	pm.ReportThemeRefusals(themeOwner, revision, refusal)
	problems := servers.GetDevServerProblems(themeOwner)
	require.Len(t, problems, 1)
	require.Equal(t, themePath, problems[0].Location)
	require.Contains(t, problems[0].Message, "contrast_failed (fg/bg-island)")

	atomicThemeSave(t, filepath.Join(source, themePath), themeFamily("#ABCDEF"))
	require.Eventually(t, func() bool { return pm.ListThemeFamilies().Owners[0].Revision != revision }, 3*time.Second, 15*time.Millisecond)
	pm.ReportThemeRefusals(themeOwner, revision, refusal)
	require.Empty(t, servers.GetDevServerProblems(themeOwner), "a repaired source must not show retired reports")
	pm.recordsMu.RLock()
	watch := pm.linkedThemeWatches[themeOwner]
	pm.recordsMu.RUnlock()
	require.NotNil(t, watch)

	require.NoError(t, pm.StopDevPlugin(themeOwner))
	info, err := pm.GetPlugin(themeOwner)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseStopped), info.Phase)
	require.Equal(t, source, info.DevPath)
	stopped := pm.ListThemeFamilies()
	require.Empty(t, stopped.Owners)
	require.NotEqual(t, active.Revision, stopped.Revision)
	atomicThemeSave(t, filepath.Join(source, themePath), themeFamily("#375DA1"))
	pm.pollLinkedThemes(watch)
	require.Equal(t, stopped, pm.ListThemeFamilies(), "a save after stopping the link cannot republish its theme")
	atomicThemeSave(t, manifest, executable)
	_, err = servers.StartDevServer(themeOwner)
	require.ErrorContains(t, err, "changed identity or capabilities")
	require.False(t, servers.IsManaged(themeOwner), "restart must not grant the source executable capabilities")
	require.Empty(t, pm.ListThemeFamilies().Owners)

	_, err = pm.SetPluginEnabled(themeOwner, false)
	require.NoError(t, err)
	atomicThemeSave(t, manifest, dataOnly)
	states, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	entries, err := os.ReadDir(pm.pluginsRoot.ResolvePath(""))
	require.NoError(t, err)
	toLoad, toStart := pm.planPluginLoads(entries, states)
	pm.loadPluginsConcurrently(toLoad)
	pm.startDevServers(toStart)
	require.False(t, servers.IsManaged(themeOwner), "disabled links must not restore a dev lease")
	require.Empty(t, pm.ListThemeFamilies().Owners)
}

// Preserve mtime: replacement of a same-size file still changes its identity.
// Lstat also allows the edit to replace a symlink without following it.
func atomicThemeSave(t *testing.T, path, content string) {
	t.Helper()
	before, err := os.Lstat(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path+".new", []byte(content), 0600))
	require.NoError(t, os.Chtimes(path+".new", before.ModTime(), before.ModTime()))
	require.NoError(t, os.Rename(path+".new", path))
}
