package plugin

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/internal/contractindex"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/contract"
)

// A package whose contract.json needs what this build lacks is refused before anything of the installed plugin is
// touched; one that cannot be judged installs as before.

func fitManifest(version, minimum string) string {
	return "id: arctic\nname: Arctic\nversion: " + version + "\ncapabilities: [themes]\n" +
		"themes:\n  families: [" + themePath + "]\n" + minimum
}

// kitFacts is the facts of arctic that need host/kit at ahead revisions above this build's.
func kitFacts(t *testing.T, version, manifest string, ahead int, change func(*contract.Facts)) tarEntry {
	t.Helper()
	index, err := contractindex.Index()
	require.NoError(t, err)
	sum := sha256.Sum256([]byte(manifest))
	facts := contract.Facts{
		Format: contract.FactsFormat, Plugin: contract.Plugin{ID: "arctic", Version: version},
		ManifestDigest: "sha256:" + hex.EncodeToString(sum[:]),
		Uses:           []contract.Use{}, Offers: []contract.Offer{}, Binaries: []contract.Binary{},
	}
	for _, row := range index.Surfaces {
		if row.ID == "host/kit@0" {
			facts.Uses = append(facts.Uses, contract.Use{Surface: row.ID, Required: row.Revision + ahead, Items: []string{}})
		}
	}
	require.Len(t, facts.Uses, 1)
	if change != nil {
		change(&facts)
	}
	data, err := contract.MarshalFacts(facts)
	require.NoError(t, err)
	return factsEntry(string(data))
}

func fitArchive(t *testing.T, version, minimum string, facts ...tarEntry) string {
	t.Helper()
	return writeTestTarball(t, append([]tarEntry{
		{name: "plugin.yaml", mode: 0o644, body: fitManifest(version, minimum)},
		{name: "themes/", dir: true, mode: 0o755},
		{name: themePath, mode: 0o644, body: themeFamily("#81A1C1")},
	}, facts...))
}

func TestNoArchiveInstallTakesAPluginThatDoesNotFit(t *testing.T) {
	newer := fitArchive(t, "2.0.0", "", kitFacts(t, "2.0.0", fitManifest("2.0.0", ""), 1, nil))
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
		"an automatic update": func(pm *pluginManager) error {
			pm.registryClient = registry.NewClient(server.URL)
			pm.registryClient.Configure(server.URL, key)
			setUpdateMode(pm, "automatic")
			record := pm.records[themeOwner]
			record.ArchiveProvenance = plugintypes.ArchiveProvenance{} // A file install follows no channel.
			return pm.installHostChannelRelease(t.Context(),
				hostChannelCandidate{id: themeOwner, version: "1.0.0", revision: record.Revision, update: new(automaticUpdate)},
				registry.VersionInfo{Version: "2.0.0", RegistrySource: pm.primaryRegistry().Source, ArtifactChecksum: release.checksum})
		},
	} {
		t.Run(name, func(t *testing.T) {
			pm := newTestManager(t)
			_, err := pm.InstallPluginFromPath(fitArchive(t, "1.0.0", ""))
			require.NoError(t, err)
			installed := pm.pluginsRoot.ResolvePath(themeOwner + "/plugin.yaml")
			before, err := os.ReadFile(installed)
			require.NoError(t, err)
			recorder := &testRecordingEmitter{}
			pm.emitter = recorder

			err = install(pm)

			var problem *apperror.AppError
			require.ErrorAs(t, err, &problem)
			assert.Equal(t, apperror.TypePluginNeedsNewerOmniview, problem.Type)
			assert.Equal(t, "Arctic 2.0.0 needs a newer Omniview", problem.Title)
			assert.Equal(t, "1.0.0", listedPlugin(t, pm, themeOwner).Metadata.Version)
			assert.Empty(t, toldUnloaded(t, recorder.getEvents()))
			after, err := os.ReadFile(installed)
			require.NoError(t, err)
			assert.Equal(t, before, after)
		})
	}
	assert.Empty(t, someone.asked, "a package that cannot be installed is not offered")
}

func TestAPackageThatCannotBeJudgedInstalls(t *testing.T) {
	manifest := fitManifest("1.0.0", "")
	for name, facts := range map[string][]tarEntry{
		"no facts":         nil,
		"it fits":          {kitFacts(t, "1.0.0", manifest, 0, nil)},
		"a foreign file":   {factsEntry(`{"name":"contract"}`)},
		"a later format":   {factsEntry(`{"format":"omniview.plugin-facts/v2"}`)},
		"another plugin":   {kitFacts(t, "1.0.0", manifest, 1, func(f *contract.Facts) { f.Plugin.ID = "other" })},
		"another version":  {kitFacts(t, "1.0.0", manifest, 1, func(f *contract.Facts) { f.Plugin.Version = "9.0.0" })},
		"another manifest": {kitFacts(t, "1.0.0", "other", 1, nil)},
		"another plugin's surface": {kitFacts(t, "1.0.0", manifest, 0, func(f *contract.Facts) {
			f.Uses = append(f.Uses, contract.Use{Surface: "kubernetes/extension-points@1", Items: []string{}})
		})},
		"a later extension manifest": {kitFacts(t, "1.0.0", manifest, 0, func(f *contract.Facts) {
			f.Uses = append(f.Uses, contract.Use{Surface: "host/extension-manifest@2", Required: 1000, Items: []string{}})
		})},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := newTestManager(t).InstallPluginFromPath(fitArchive(t, "1.0.0", "", facts...))
			require.NoError(t, err)
		})
	}
}

// The typed minimum goes first: it names the release.
func TestTheTypedMinimumNamesTheReleaseBeforeTheFactsDo(t *testing.T) {
	const minimum = "min_ide_version: 999.0.0\n"
	_, err := newTestManager(t).InstallPluginFromPath(
		fitArchive(t, "1.0.0", minimum, kitFacts(t, "1.0.0", fitManifest("1.0.0", minimum), 1, nil)))
	requireTooOld(t, err)
}

// A part that is gone rather than newer is another class of refusal.
func TestAPackageThatUsesWhatIsNotHereIsRefusedAsIncompatible(t *testing.T) {
	manifest := fitManifest("1.0.0", "")
	_, err := newTestManager(t).InstallPluginFromPath(fitArchive(t, "1.0.0", "",
		kitFacts(t, "1.0.0", manifest, 0, func(f *contract.Facts) {
			f.Uses = append(f.Uses, contract.Use{Surface: "host/none@0", Items: []string{}})
		})))
	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	assert.Equal(t, apperror.TypePluginIncompatible, problem.Type)
	assert.Equal(t, "Arctic 1.0.0 uses something this Omniview does not have", problem.Title)
}

// An update that does not fit never starts, and the running process is not touched.
func TestARefusedUpdateLeavesTheProcessRunning(t *testing.T) {
	pm := refusingManager(t, map[string]bool{})
	started := 0
	factory := pm.backendFactory
	pm.backendFactory = func(meta config.PluginMeta, path string) (plugintypes.PluginBackend, error) {
		started++
		return factory(meta, path)
	}
	manifest := func(version string) string {
		return "id: arctic\nname: Arctic\nversion: " + version + "\ncapabilities: [resource]\n"
	}
	archive := func(version string, facts ...tarEntry) string {
		return writeTestTarball(t, append([]tarEntry{
			{name: "plugin.yaml", mode: 0o644, body: manifest(version)},
			{name: "bin/", mode: 0o755, dir: true},
			{name: "bin/" + plugintypes.BinaryName(), mode: 0o755, binary: pluginFixtureExecutable(t)},
		}, facts...))
	}
	_, err := pm.InstallPluginFromPath(archive("1.0.0"))
	require.NoError(t, err)
	before := started
	require.Positive(t, before)
	recorder := &testRecordingEmitter{}
	pm.emitter = recorder

	_, err = pm.InstallPluginFromPath(archive("2.0.0", kitFacts(t, "2.0.0", manifest("2.0.0"), 1, nil)))

	require.Error(t, err)
	assert.Equal(t, before, started)
	assert.Empty(t, toldUnloaded(t, recorder.getEvents()))
	assert.Equal(t, "1.0.0", listedPlugin(t, pm, themeOwner).Metadata.Version)
}
