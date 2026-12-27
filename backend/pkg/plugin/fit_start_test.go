package plugin

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/contract"
)

// An installed plugin is judged by the contract.json in its folder before anything of it starts.

const startManifest = "id: arctic\nname: Arctic\nversion: 1.0.0\ncapabilities: [ui]\n"

// installWithFacts is an installed UI plugin whose folder holds manifest and, where facts has one, a contract.json.
func installWithFacts(t *testing.T, pm *pluginManager, manifest string, facts ...tarEntry) {
	t.Helper()
	installPluginFixture(t, pm, themeOwner, []string{"ui"}, false)
	require.NoError(t, pm.pluginsRoot.MkdirAll(themeOwner+"/assets", 0o755))
	require.NoError(t, pm.pluginsRoot.WriteFile(themeOwner+"/plugin.yaml", []byte(manifest), 0o644))
	for _, entry := range facts {
		require.NoError(t, pm.pluginsRoot.WriteFile(themeOwner+"/contract.json", []byte(entry.body), 0o644))
	}
}

func TestAStartRefusesAPluginThatNoLongerFits(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = t.Context()
	recorder := &testRecordingEmitter{}
	pm.emitter = recorder
	installWithFacts(t, pm, startManifest, kitFacts(t, "1.0.0", startManifest, 1, nil))

	_, err := pm.LoadPlugin(themeOwner, nil)

	require.Error(t, err)
	info, getErr := pm.GetPlugin(themeOwner)
	require.NoError(t, getErr)
	assert.Equal(t, string(lifecycle.PhaseFailed), info.Phase)
	assert.Equal(t, "This plugin needs a newer Omniview.", info.LastError)
	require.NotNil(t, info.Unfit)
	assert.Equal(t, string(contract.FitTooNew), info.Unfit.Fit)
	require.Len(t, info.Unfit.Lacks, 1)
	assert.Equal(t, "host/kit@0", info.Unfit.Lacks[0].Surface)
	require.NotNil(t, info.Incompatible)
	assert.True(t, info.Incompatible.Contract)
	assert.True(t, info.Incompatible.Wire, "a window that does not know the mark says no protocol numbers")
	told := toldUnloaded(t, recorder.getEvents())
	require.Len(t, told, 1)
	assert.Equal(t, "incompatible", told[0]["cause"])
}

func TestAStartTakesWhatCannotBeJudged(t *testing.T) {
	other := func(f *contract.Facts) { f.Plugin.ID = "other" }
	for name, facts := range map[string][]tarEntry{
		"no facts":         nil,
		"it fits":          {kitFacts(t, "1.0.0", startManifest, 0, nil)},
		"a foreign file":   {factsEntry(`{"name":"contract"}`)},
		"a later format":   {factsEntry(`{"format":"omniview.plugin-facts/v2"}`)},
		"another plugin":   {kitFacts(t, "1.0.0", startManifest, 1, other)},
		"another version":  {kitFacts(t, "0.9.0", startManifest, 1, nil)},
		"another manifest": {kitFacts(t, "1.0.0", "other", 1, nil)},
	} {
		t.Run(name, func(t *testing.T) {
			pm := newTestManager(t)
			installWithFacts(t, pm, startManifest, facts...)
			_, err := pm.LoadPlugin(themeOwner, nil)
			require.NoError(t, err)
			assert.Equal(t, string(lifecycle.PhaseRunning), listedPlugin(t, pm, themeOwner).Phase)
			assert.Equal(t, name == "it fits", listedPlugin(t, pm, themeOwner).Fits, "only what was judged and fits says so")
		})
	}
}

// Turned off, it is not judged; turned on, it is.
func TestAPluginThatIsOffIsJudgedWhenItIsTurnedOn(t *testing.T) {
	pm := newTestManager(t)
	installWithFacts(t, pm, startManifest, kitFacts(t, "1.0.0", startManifest, 1, nil))
	off := &LoadPluginOptions{ExistingState: &plugintypes.PluginStateRecord{ID: themeOwner, Enabled: false}}
	_, err := pm.LoadPlugin(themeOwner, off)
	require.NoError(t, err)
	assert.Nil(t, listedPlugin(t, pm, themeOwner).Unfit)

	_, err = pm.LoadPlugin(themeOwner, nil)
	require.Error(t, err)
}

// A development link has no contract.json of its own build; one that lies in its folder is not read.
func TestALinkedPluginIsNotJudged(t *testing.T) {
	pm := newTestManager(t)
	pm.devServerMgr = &transactionDevServers{}
	source := devSourceFixture(t, uiOnlyYaml)
	_, err := pm.InstallDevPluginFromPath(source)
	require.NoError(t, err)
	require.NoError(t, pm.pluginsRoot.WriteFile("flux/contract.json", []byte(factsFor(t, "flux", uiOnlyYaml)), 0o644))

	_, err = pm.ReloadPlugin("flux")

	require.NoError(t, err)
}

// A plugin that reads through one that does not fit waits for it, and says how the other does not fit.
func TestAPluginThatReadsThroughOneThatDoesNotFitSaysSo(t *testing.T) {
	refused := map[string]bool{}
	pm := refusingManager(t, refused, "owner")
	installManifest(t, pm, "owner", exportingOwner)
	require.NoError(t, pm.pluginsRoot.WriteFile("owner/contract.json", []byte(factsFor(t, "owner", exportingOwner)), 0o644))

	err := pm.startRequiredOwner(config.PluginMeta{ID: "borrower"}, "owner", &LoadPluginOptions{dependencyOwner: true})

	require.Error(t, err)
	assert.Equal(t, "Waits for owner, which needs a newer Omniview.", err.Error())
	facts, ok := plugintypes.IncompatibilityOf(err)
	require.True(t, ok)
	assert.Equal(t, "owner", facts.WaitsFor)
	assert.True(t, facts.Contract)

	// Installed from a file, it is refused with the same reason.
	pm = borrowingManager(t, "supported", map[string]bool{})
	installManifest(t, pm, "owner", exportingOwner)
	require.NoError(t, pm.pluginsRoot.WriteFile("owner/contract.json", []byte(factsFor(t, "owner", exportingOwner)), 0o644))
	require.NoError(t, os.RemoveAll(pm.pluginsRoot.ResolvePath(borrowerID)))
	_, err = pm.InstallPluginFromPath(writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0o644, body: requiringManifest(borrowerID, "owner")},
		{name: "bin/", mode: 0o755, dir: true},
		{name: "bin/" + plugintypes.BinaryName(), mode: 0o755, binary: pluginFixtureExecutable(t)},
	}))
	var answer *apperror.AppError
	require.ErrorAs(t, err, &answer)
	assert.Equal(t, "This plugin needs “owner”, which needs a newer Omniview.", answer.Detail)
}

// factsFor is the facts of the plugin of manifest, one kit revision too new for this build.
func factsFor(t *testing.T, id, manifest string) string {
	t.Helper()
	var meta config.PluginMeta
	require.NoError(t, meta.Load(strings.NewReader(manifest)))
	return kitFacts(t, meta.Version, manifest, 1, func(f *contract.Facts) { f.Plugin.ID = id }).body
}

// resourceUpdate is a package of version 2.0.0 of the resource plugin owner.
func resourceUpdate(t *testing.T) string {
	t.Helper()
	return writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0o644, body: "id: owner\nname: owner\nversion: 2.0.0\ncapabilities: [resource]\n"},
		{name: "bin/", mode: 0o755, dir: true},
		{name: "bin/" + plugintypes.BinaryName(), mode: 0o755, binary: pluginFixtureExecutable(t)},
	})
}

// A refused plugin whose update fails to start is listed as refused again, with its reason.
func TestAFailedUpdateKeepsWhyTheInstalledVersionDoesNotRun(t *testing.T) {
	refused := map[string]bool{}
	pm := refusingManager(t, refused, "owner")
	installManifest(t, pm, "owner", exportingOwner)
	require.NoError(t, pm.pluginsRoot.WriteFile("owner/contract.json", []byte(factsFor(t, "owner", exportingOwner)), 0o644))
	_, err := pm.LoadPlugin("owner", nil)
	require.Error(t, err)
	refused["owner"] = true

	_, err = pm.InstallPluginFromPath(resourceUpdate(t))

	require.Error(t, err)
	info := listedPlugin(t, pm, "owner")
	assert.Equal(t, "1.0.0", info.Metadata.Version)
	require.NotNil(t, info.Unfit)
	require.NotNil(t, info.Incompatible)
}

// Putting back what ran is not judged again: a file changed under a running plugin counts at the next start.
func TestARollbackPutsBackWhatRanWithoutJudgingIt(t *testing.T) {
	refused := map[string]bool{}
	pm := refusingManager(t, refused, "owner")
	installManifest(t, pm, "owner", exportingOwner)
	_, err := pm.LoadPlugin("owner", nil)
	require.NoError(t, err)
	require.NoError(t, pm.pluginsRoot.WriteFile("owner/contract.json", []byte(factsFor(t, "owner", exportingOwner)), 0o644))
	refused["owner"] = true
	factory := pm.backendFactory
	pm.backendFactory = func(meta config.PluginMeta, path string) (plugintypes.PluginBackend, error) {
		refused["owner"] = meta.Version == "2.0.0"
		return factory(meta, path)
	}

	_, err = pm.InstallPluginFromPath(resourceUpdate(t))

	require.Error(t, err)
	info := listedPlugin(t, pm, "owner")
	assert.Equal(t, "1.0.0", info.Metadata.Version)
	assert.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
}

// startWithKey starts an installed plugin whose manifest has a key this host does not know, with what else is given.
func startWithKey(t *testing.T, manifest string, facts ...tarEntry) plugintypes.PluginInfo {
	t.Helper()
	pm := newTestManager(t)
	installWithFacts(t, pm, manifest, facts...)
	_, err := pm.LoadPlugin(themeOwner, &LoadPluginOptions{ExistingState: &plugintypes.PluginStateRecord{
		ID: themeOwner, Enabled: true, Metadata: config.PluginMeta{ID: themeOwner, Name: "Arctic", Version: "1.0.0"},
	}})
	require.Error(t, err)
	return listedPlugin(t, pm, themeOwner)
}

// A key alone is no proof of a later Omniview: an old release took any key, typos too.
func TestAnUnknownKeyWithoutEvidenceIsNotCalledNewer(t *testing.T) {
	info := startWithKey(t, startManifest+"sparkles: true\nspar kles: 1\n")

	require.NotNil(t, info.Unfit)
	assert.Equal(t, string(contract.FitMissing), info.Unfit.Fit)
	assert.Equal(t, []plugintypes.Lack{{Surface: "plugin.yaml", Item: "key:sparkles"}}, info.Unfit.Lacks)
	assert.Equal(t, 1, info.Unfit.More, "a key that is not repeated is counted")
}

func TestAnUnknownKeyBesideANewerMinimumNamesTheRelease(t *testing.T) {
	info := startWithKey(t, startManifest+"sparkles: true\nmin_ide_version: 999.0.0\n")

	require.NotNil(t, info.Incompatible)
	assert.Equal(t, &plugintypes.HostVersion{Major: 999}, info.Incompatible.MinOmniview)
}

func TestAnUnknownKeyOfAPackagerWithANewerSDKIsNewer(t *testing.T) {
	manifest := startManifest + "sparkles: true\n"
	info := startWithKey(t, manifest, kitFacts(t, "1.0.0", manifest, 0, func(f *contract.Facts) {
		f.Built = &contract.Built{SDK: "v999.0.0"}
	}))

	require.NotNil(t, info.Unfit)
	assert.Equal(t, string(contract.FitTooNew), info.Unfit.Fit)
}

// At install the key is said once, with its line.
func TestAnInstallNamesAnUnknownKeyOnce(t *testing.T) {
	_, err := newTestManager(t).InstallPluginFromPath(fitUIArchive(t))
	require.NoError(t, err)

	_, err = newTestManager(t).InstallPluginFromPath(writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0o644, body: fitUIManifest + "sparkles: true\n"},
		{name: "assets/", mode: 0o755, dir: true},
		{name: "assets/entry.js", mode: 0o644, body: "export default {}"},
	}))

	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	assert.Equal(t, `plugin.yaml line 5 has "sparkles", which this Omniview does not know.`, problem.Detail)
}

// A plugin made for a later app may name a capability that no manifest reader of this one takes, so nothing but its
// min_ide_version can be read of it: that still says which release it needs, installed, linked or being installed.
const laterCapability = "id: " + themeOwner + "\nname: Arctic\nversion: 1.0.0\ncapabilities: [ui, hologram]\nmin_ide_version: 999.0.0\n"

func TestALaterCapabilityNamesTheReleaseOfAnInstalledAndALinkedPlugin(t *testing.T) {
	for name, linked := range map[string]bool{"installed": false, "linked": true} {
		pm := newTestManager(t)
		installWithFacts(t, pm, laterCapability)
		_, err := pm.LoadPlugin(themeOwner, &LoadPluginOptions{ExistingState: &plugintypes.PluginStateRecord{
			ID: themeOwner, Enabled: true, DevMode: linked,
			Metadata: config.PluginMeta{ID: themeOwner, Name: "Arctic", Version: "1.0.0"},
		}})
		require.Error(t, err, name)

		info := listedPlugin(t, pm, themeOwner)
		require.NotNil(t, info.Incompatible, name)
		assert.Equal(t, &plugintypes.HostVersion{Major: 999}, info.Incompatible.MinOmniview, name)
	}
}

func TestALaterCapabilityNamesTheReleaseAtInstall(t *testing.T) {
	_, err := newTestManager(t).InstallPluginFromPath(writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0o644, body: laterCapability},
		{name: "assets/", mode: 0o755, dir: true},
		{name: "assets/entry.js", mode: 0o644, body: "export default {}"},
	}))

	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	assert.Equal(t, "Arctic needs Omniview 999.0 or newer", problem.Title)
}

// The manifest of a later app is not validated: only an id that a plugin may have is said of it, and else nothing of it.
func TestALaterManifestsBadIDIsNotSaid(t *testing.T) {
	for manifest, title := range map[string]string{
		"id: ../Run this now\nmin_ide_version: 999.0.0\n": "This plugin needs Omniview 999.0 or newer",
		"min_ide_version: 999.0.0\n":                      "This plugin needs Omniview 999.0 or newer",
		"id: arctic\nmin_ide_version: 999.0.0\n":          "arctic needs Omniview 999.0 or newer",
	} {
		_, err := decodePluginManifest([]byte(manifest + "capabilities: [hologram]\n"))

		var problem *apperror.AppError
		require.ErrorAs(t, err, &problem, manifest)
		assert.Equal(t, title, problem.Title, manifest)
		assert.NotContains(t, problem.Detail, "Run this", manifest)
		assert.NotContains(t, problem.Detail, "of This", manifest)
	}
}
