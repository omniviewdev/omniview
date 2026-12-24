package plugin

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// The test binary is a development build, so it is compared as the release its source holds: far below 999.0.0 and
// above 0.1.0.

// themeNeeding is a theme bundle whose manifest has the lines of minimum.
func themeNeeding(t *testing.T, version, minimum string) string {
	t.Helper()
	return writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0o644, body: "id: arctic\nname: Arctic\nversion: " + version + "\ncapabilities: [themes]\n" +
			"themes:\n  families: [" + themePath + "]\n" + minimum},
		{name: "themes/", dir: true, mode: 0o755},
		{name: themePath, mode: 0o644, body: themeFamily("#81A1C1")},
	})
}

func requireTooOld(t *testing.T, err error) {
	t.Helper()
	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	assert.Equal(t, "Arctic needs Omniview 999.0 or newer", problem.Title)
	assert.Contains(t, problem.Detail, "Update Omniview, then install it again, or install an earlier version of Arctic.")
}

// A file, a picked file and a registry release: none installs, and what was installed stays.
func TestNoArchiveInstallTakesAPluginThatNeedsANewerOmniview(t *testing.T) {
	newer := themeNeeding(t, "2.0.0", "min_ide_version: 999.0.0\n")
	release, key := signedTestRelease(t, newer)
	server, _ := serveIntegrityReleases(t, map[string]integrityRelease{"2.0.0": release})
	someone := &person{allow: true}
	for name, install := range map[string]func(*pluginManager) error{
		"a path": func(pm *pluginManager) error {
			_, err := pm.InstallPluginFromPath(newer)
			return err
		},
		"a picked file": func(pm *pluginManager) error {
			_, err := pm.installPickedFile(t.Context(), newer, someone.ask)
			return err
		},
		"a registry": func(pm *pluginManager) error {
			pm.registryClient = registry.NewClient(server.URL)
			pm.registryClient.Configure(server.URL, key)
			_, err := pm.InstallPluginVersion(themeOwner, "2.0.0")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			pm := newTestManager(t)
			requireTooOld(t, install(pm))
			require.Empty(t, pm.ListPlugins())

			// One without the member installs, and the refused one does not replace it.
			_, err := pm.InstallPluginFromPath(themeNeeding(t, "1.0.0", ""))
			require.NoError(t, err)
			requireTooOld(t, install(pm))
			installed := listedPlugin(t, pm, themeOwner)
			assert.Equal(t, "1.0.0", installed.Metadata.Version)
			assert.Equal(t, string(lifecycle.PhaseRunning), installed.Phase)
		})
	}
	assert.Empty(t, someone.asked, "a package that cannot be installed is not offered")
}

func TestAPluginThatNeedsThisOmniviewInstalls(t *testing.T) {
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(themeNeeding(t, "1.0.0", "min_ide_version: 0.1.0\n"))
	require.NoError(t, err)
	assert.Equal(t, string(lifecycle.PhaseRunning), listedPlugin(t, pm, themeOwner).Phase)
}

func TestADevelopmentInstallRefusesAPluginThatNeedsANewerOmniview(t *testing.T) {
	pm := newTestManager(t)
	pm.devServerMgr = &transactionDevServers{}
	_, err := pm.InstallDevPluginFromPath(devSourceFixture(t, uiOnlyYaml+"min_ide_version: 999.0.0\n"))
	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	assert.Equal(t, "flux needs Omniview 999.0 or newer", problem.Title)
	require.Empty(t, pm.ListPlugins())
}

func TestAMinimumThatIsNotAVersionIsRefusedAtInstall(t *testing.T) {
	for _, value := range []string{"0.37", "1.0.0-rc.1", "latest", "[1.0.0]"} {
		t.Run(value, func(t *testing.T) {
			pm := newTestManager(t)
			_, err := pm.InstallPluginFromPath(themeNeeding(t, "1.0.0", "min_ide_version: "+value+"\n"))
			require.ErrorContains(t, err, "min_ide_version must be a version")
			require.Empty(t, pm.ListPlugins())
		})
	}
}

// A start refuses what an install on this host would: the plugin stays listed as failed, with no Retry, and the window
// is told the version. A minimum that is not a version was ignored by the host that installed it, so it still starts.
func TestAStartReadsTheMinimumOfAnInstalledPlugin(t *testing.T) {
	for name, c := range map[string]struct {
		minimum string
		phase   lifecycle.PluginPhase
	}{
		"newer":         {"min_ide_version: 999.1.2\n", lifecycle.PhaseFailed},
		"this one":      {"min_ide_version: 0.1.0\n", lifecycle.PhaseRunning},
		"no member":     {"", lifecycle.PhaseRunning},
		"not a version": {"min_ide_version: latest\n", lifecycle.PhaseRunning},
	} {
		t.Run(name, func(t *testing.T) {
			pm := newTestManager(t)
			pm.ctx = t.Context()
			recorder := &testRecordingEmitter{}
			pm.emitter = recorder
			installPluginFixture(t, pm, "acme", []string{"ui"}, false)
			require.NoError(t, pm.pluginsRoot.MkdirAll("acme/assets", 0o755))
			manifest := "id: acme\nname: Acme\nversion: 1.0.0\ncapabilities: [ui]\n" + c.minimum
			require.NoError(t, pm.pluginsRoot.WriteFile("acme/plugin.yaml", []byte(manifest), 0o644))

			_, err := pm.LoadPlugin("acme", nil)
			info, getErr := pm.GetPlugin("acme")
			require.NoError(t, getErr)
			require.Equal(t, string(c.phase), info.Phase)
			if c.phase == lifecycle.PhaseRunning {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.NotNil(t, info.Incompatible)
			assert.Equal(t, "Needs Omniview 999.1.2 or newer. Update Omniview, or install an earlier version of this plugin.", info.LastError)
			told := toldUnloaded(t, recorder.getEvents())
			require.Len(t, told, 1)
			assert.Equal(t, "incompatible", told[0]["cause"])
			assert.Equal(t, &plugintypes.HostVersion{Major: 999, Minor: 1, Patch: 2}, info.Incompatible.MinOmniview)
			assert.Contains(t, fmt.Sprint(told[0]["incompatibility"]), "minOmniview:map[major:999 minor:1 patch:2]")
		})
	}
}
