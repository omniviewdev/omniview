package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/releasechannel"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

const (
	reservedSentence   = "This plugin ID is reserved for the host."
	underscoreSentence = "plugin id must not contain an underscore"
	lengthSentence     = "plugin id must be at most 63 bytes"
	formSentence       = "plugin id must be lower case letters, digits, hyphens and dots"
)

// refusedPluginIDs are plugin ids that each break one rule of ident.CheckPluginID, with the sentence of that rule.
func refusedPluginIDs() []struct{ id, sentence string } {
	return []struct{ id, sentence string }{
		{"omniview", reservedSentence},
		{"host", reservedSentence},
		{"acme_widgets", underscoreSentence},
		{"omniview_dev", underscoreSentence},
		{strings.Repeat("a", 64), lengthSentence},
		{"Acme", formSentence},
		{"acme..widgets", formSentence},
		{"-acme", formSentence},
	}
}

func pluginIDManifest(id string) string {
	return "id: " + id + "\nversion: 1.0.0\ncapabilities: [ui]\n"
}

// A plugin id is held to one rule wherever the host takes one in: an archive, a development link and a built-in. The refusal is the sentence of the rule, never a build
// error, and leaves no plugin directory, no record and no catalog entry.
func TestPluginIDRuleAtInstallLinkAndBuiltin(t *testing.T) {
	for _, tc := range refusedPluginIDs() {
		t.Run(tc.id, func(t *testing.T) {
			pm := newTestManager(t)
			manifest := pluginIDManifest(tc.id)
			archive := writeTestTarball(t, []tarEntry{
				{name: "plugin.yaml", mode: 0644, body: manifest},
				{name: "assets/", mode: 0755, dir: true},
				{name: "assets/entry.js", mode: 0644, body: "installed bundle"},
			})

			_, err := pm.InstallPluginFromPath(archive)
			require.ErrorContains(t, err, tc.sentence)
			_, err = pm.InstallDevPluginFromPath(devSourceFixture(t, manifest))
			require.ErrorContains(t, err, tc.sentence)
			require.NoDirExists(t, pm.pluginsRoot.ResolvePath(tc.id))
			require.Empty(t, pm.ListPlugins())

			_, err = NewCatalog([]CatalogEntry{{Metadata: config.PluginMeta{ID: tc.id, Version: "1.0.0"}}})
			require.ErrorContains(t, err, tc.sentence)
		})
	}
}

// The product sentence is for the reserved id only. The text of any other refusal is the rule's and holds no id.
func TestReservedPluginIDKeepsItsProductSentence(t *testing.T) {
	pm := newTestManager(t)
	archive := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: pluginIDManifest("omniview")},
		{name: "assets/", mode: 0755, dir: true},
		{name: "assets/entry.js", mode: 0644, body: "installed bundle"},
	})
	_, err := pm.InstallPluginFromPath(archive)
	require.EqualError(t, err, reservedSentence)
	_, err = pm.InstallDevPluginFromPath(devSourceFixture(t, pluginIDManifest("omniview")))
	require.EqualError(t, err, reservedSentence)

	archive = writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: pluginIDManifest("acme_widgets")},
		{name: "assets/", mode: 0755, dir: true},
		{name: "assets/entry.js", mode: 0644, body: "installed bundle"},
	})
	_, err = pm.InstallPluginFromPath(archive)
	require.EqualError(t, err, underscoreSentence)
}

// Ids that follow the rule install, load and run as before: hyphens, dots, digits.
func TestPluginIDsThatFollowTheRuleInstallAndLoad(t *testing.T) {
	for _, id := range []string{"acme-widgets", "acme.widgets", "acme-widgets.v2", "w1", strings.Repeat("a", 63)} {
		t.Run(id, func(t *testing.T) {
			pm := newTestManager(t)
			archive := writeTestTarball(t, []tarEntry{
				{name: "plugin.yaml", mode: 0644, body: pluginIDManifest(id)},
				{name: "assets/", mode: 0755, dir: true},
				{name: "assets/entry.js", mode: 0644, body: "installed bundle"},
			})
			meta, err := pm.InstallPluginFromPath(archive)
			require.NoError(t, err)
			require.Equal(t, id, meta.ID)
			info, err := pm.LoadPlugin(id, nil)
			require.NoError(t, err)
			require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
		})
	}
}

// A plugin installed under an id that the rule now refuses is not dropped. It starts nowhere, it is listed as failed with a message that names its id and the rule, and
// its files stay where they are. It can still be uninstalled.
func TestInstalledPluginWithARefusedIDIsRefusedAndKept(t *testing.T) {
	for _, tc := range refusedPluginIDs() {
		t.Run(tc.id, func(t *testing.T) {
			pm := newTestManager(t)
			installPluginFixture(t, pm, tc.id, []string{"ui"}, false)
			require.NoError(t, pm.pluginsRoot.MkdirAll(tc.id+"/assets", 0755))
			dataFile := filepath.Join(pm.pluginsRoot.ResolvePath(tc.id), "assets", "entry.js")
			require.NoError(t, os.WriteFile(dataFile, []byte("installed bundle"), 0644))

			require.NoError(t, pm.Initialize(t.Context()), "startup goes on without the plugin")

			info, err := pm.GetPlugin(tc.id)
			require.NoError(t, err, "the plugin is listed, not gone")
			require.Equal(t, string(lifecycle.PhaseFailed), info.Phase)
			require.True(t, strings.HasPrefix(info.LastError, idRefusedSentence+tc.sentence), "the last error is the host's sentence and the rule's: %q", info.LastError)
			require.NotNil(t, info.IDRefused, "the record says it was refused for its id")
			require.Contains(t, info.IDRefused.Rule, tc.sentence)
			require.NotContains(t, strings.ReplaceAll(info.LastError, tc.sentence, ""), tc.id, "the sentence holds no text of the id")
			content, err := os.ReadFile(dataFile)
			require.NoError(t, err, "its files are untouched")
			require.Equal(t, "installed bundle", string(content))

			_, err = pm.LoadPlugin(tc.id, nil)
			var refusal *apperror.AppError
			require.ErrorAs(t, err, &refusal)
			require.Equal(t, apperror.TypePluginLoadFailed, refusal.Type)
			require.Contains(t, refusal.Detail, tc.sentence)
			require.Equal(t, "Plugin "+strconv.Quote(tc.id)+" cannot be loaded", refusal.Title, "the load error names the id, quoted")
			require.Equal(t, tc.id, refusal.Instance)

			_, err = pm.UninstallPlugin(tc.id)
			require.NoError(t, err, "a refused plugin can still be uninstalled")
			require.NoDirExists(t, pm.pluginsRoot.ResolvePath(tc.id))
		})
	}
}

// Starting the host with a plugin the rule refuses must not rewrite what the host durably holds of it: its error count, its channel, its install time and its enablement stay as the
// file has them, whatever the plugin's runtime failure is. The failure is the record's in memory, and it is the rule's sentence. Turning the plugin off and on again changes only
// its enablement and does not clear the failure.
func TestRefusedPluginKeepsItsDurableRecordAcrossStartAndEnablement(t *testing.T) {
	const id = "acme_widgets"
	pm := newTestManager(t)
	installPluginFixture(t, pm, id, []string{"ui"}, false)
	require.NoError(t, pm.pluginsRoot.MkdirAll(id+"/assets", 0o755))
	dataFile := filepath.Join(pm.pluginsRoot.ResolvePath(id), "assets", "entry.js")
	require.NoError(t, os.WriteFile(dataFile, []byte("installed bundle"), 0o644))
	original := plugintypes.PluginStateRecord{
		ID: id, Phase: lifecycle.PhaseRunning, Metadata: config.PluginMeta{ID: id, Name: id, Version: "1.0.0", Capabilities: []string{"ui"}},
		Enabled: true, LastError: "an earlier failure", ErrorCount: 3, ReleaseChannel: "beta",
		InstalledAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	other := plugintypes.PluginStateRecord{ID: "acme-other", Phase: lifecycle.PhaseStopped, Enabled: true, ErrorCount: 7}
	installPluginFixture(t, pm, "acme-other", []string{"ui"}, false)
	stateMu.Lock()
	require.NoError(t, pm.writePluginStateRecords([]plugintypes.PluginStateRecord{original, other}))
	stateMu.Unlock()
	persisted := func() map[string]plugintypes.PluginStateRecord {
		records, err := pm.readPluginStateJSON()
		require.NoError(t, err)
		byID := map[string]plugintypes.PluginStateRecord{}
		for _, record := range records {
			byID[record.ID] = record
		}
		return byID
	}
	before := persisted()

	require.NoError(t, pm.Initialize(t.Context()))

	after := persisted()
	require.Equal(t, before[id], after[id], "the durable record of a refused plugin is not rewritten by startup")
	require.Contains(t, after, "acme-other", "the other plugin's record is kept")
	info, err := pm.GetPlugin(id)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseFailed), info.Phase)
	require.Equal(t, idRefusedSentence+underscoreSentence, info.LastError)
	content, err := os.ReadFile(dataFile)
	require.NoError(t, err)
	require.Equal(t, "installed bundle", string(content))

	_, err = pm.SetPluginEnabled(id, false)
	require.NoError(t, err)
	info, err = pm.GetPlugin(id)
	require.NoError(t, err)
	require.False(t, info.Enabled)
	require.Equal(t, string(lifecycle.PhaseFailed), info.Phase, "turning a refused plugin off does not clear its failure")
	require.Equal(t, idRefusedSentence+underscoreSentence, info.LastError)
	require.False(t, persisted()[id].Enabled)
	_, err = pm.SetPluginEnabled(id, true)
	require.NoError(t, err)
	info, err = pm.GetPlugin(id)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseFailed), info.Phase)
	require.Equal(t, idRefusedSentence+underscoreSentence, info.LastError)
	restored := before[id]
	require.Equal(t, restored, persisted()[id], "turned off and on again, the durable record is what it was")
}

// The other doors a plugin id comes in by: the registry (an install, a channel install and an update all end in one function), and the review of a local file or folder before it is added.
// Each refuses with the rule's sentence before it downloads, reads or writes anything.
func TestRegistryUpdateAndLocalSelectionRefuseARefusedIDBeforeAnyWork(t *testing.T) {
	for _, tc := range refusedPluginIDs() {
		t.Run(tc.id, func(t *testing.T) {
			pm := newTestManager(t)
			_, err := pm.InstallPluginVersion(tc.id, "1.0.0")
			require.ErrorContains(t, err, tc.sentence, "a registry install")
			_, err = pm.InstallPluginChannelVersion(tc.id, releasechannel.Stable, "1.0.0")
			require.ErrorContains(t, err, tc.sentence, "a channel install or update")
			err = pm.checkNewLocalPlugin(tc.id, nil)
			require.ErrorContains(t, err, tc.sentence, "the review of a local plugin")
			require.NoDirExists(t, pm.pluginsRoot.ResolvePath(tc.id))
			require.Empty(t, pm.ListPlugins())
		})
	}
}

// On a file system that ignores case, `acme` and `Acme` are one directory. Installing or linking the valid id over an installed plugin whose id is refused would overwrite its manifest and
// remove its binary, so an id that is another installed plugin's up to letter case is refused before any file is touched, whatever the file system.
func TestAnIDThatDiffersFromAnInstalledOneOnlyInCaseIsRefusedBeforeAnyFileIsTouched(t *testing.T) {
	const refused, valid = "Acme", "acme"
	pm := newTestManager(t)
	installPluginFixture(t, pm, refused, []string{"ui"}, true)
	manifestPath := filepath.Join(pm.pluginsRoot.ResolvePath(refused), "plugin.yaml")
	manifest, err := os.ReadFile(manifestPath)
	require.NoError(t, err)
	binary := filepath.Join(pm.pluginsRoot.ResolvePath(refused), "bin", plugintypes.BinaryName())
	require.FileExists(t, binary)
	archive := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: pluginIDManifest(valid)},
		{name: "assets/", mode: 0755, dir: true},
		{name: "assets/entry.js", mode: 0644, body: "installed bundle"},
	})
	const sentence = "Another installed plugin uses this folder name. Uninstall it first."

	_, err = pm.InstallPluginFromPath(archive)
	require.ErrorContains(t, err, sentence, "an archive")
	_, err = pm.InstallDevPluginFromPath(devSourceFixture(t, pluginIDManifest(valid)))
	require.ErrorContains(t, err, sentence, "a development link")
	require.ErrorContains(t, pm.checkNewLocalPlugin(valid, nil), sentence, "a local selection")
	_, err = pm.InstallPluginVersion(valid, "1.0.0")
	require.ErrorContains(t, err, sentence, "a registry install")

	after, err := os.ReadFile(manifestPath)
	require.NoError(t, err)
	require.Equal(t, manifest, after, "the manifest of the installed plugin is as it was")
	require.FileExists(t, binary, "its binary is still there")
	entries, err := os.ReadDir(pm.pluginsRoot.ResolvePath(""))
	require.NoError(t, err)
	require.Len(t, entries, 1, "no second directory")
	require.Equal(t, refused, entries[0].Name())
}

// A workspace-managed development link whose id the rule refuses is a failed record with the rule's sentence, never a stopped one, and its dev server is never started. What the state file
// holds of it is kept.
func TestManagedDevLinkWithARefusedIDIsFailedAndNeverStarted(t *testing.T) {
	const id = "acme_widgets"
	pm := newTestManager(t)
	servers := &managedFixtureServers{}
	pm.devServerMgr = servers
	installPluginFixture(t, pm, id, []string{"ui"}, false)
	source := devSourceFixture(t, pluginIDManifest(id))
	state := plugintypes.PluginStateRecord{
		ID: id, Phase: lifecycle.PhaseStopped, Metadata: config.PluginMeta{ID: id, Name: id, Version: "1.0.0", Capabilities: []string{"ui"}},
		Enabled: true, DevMode: true, DevPath: source, LastError: "an older failure", ErrorCount: 2,
	}
	files, err := os.ReadDir(pm.pluginsRoot.ResolvePath(""))
	require.NoError(t, err)

	toLoad, devPlugins := pm.planPluginLoads(files, []plugintypes.PluginStateRecord{state})

	require.Empty(t, toLoad)
	require.Empty(t, devPlugins, "no dev server is started for it")
	require.Empty(t, servers.started)
	info, err := pm.GetPlugin(id)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseFailed), info.Phase)
	require.Equal(t, idRefusedSentence+underscoreSentence, info.LastError)
	require.NotNil(t, info.IDRefused)
	require.True(t, info.DevMode)
	require.Equal(t, 2, pm.records[id].ToStateRecord().ErrorCount, "its durable record is as the state file had it")
	require.Equal(t, "an older failure", pm.records[id].ToStateRecord().LastError)
}

// The id is read from the directory name, so it is checked before the manifest is: a refused plugin whose manifest is missing or malformed is still refused with the rule's sentence, and its durable record is kept.
func TestARefusedPluginWithAMissingOrMalformedManifestIsStillRefused(t *testing.T) {
	const id = "acme_widgets"
	for name, manifest := range map[string]*string{"missing": nil, "malformed": new("id: [\n")} {
		t.Run(name, func(t *testing.T) {
			pm := newTestManager(t)
			installPluginFixture(t, pm, id, []string{"ui"}, false)
			manifestPath := filepath.Join(pm.pluginsRoot.ResolvePath(id), "plugin.yaml")
			if manifest == nil {
				require.NoError(t, os.Remove(manifestPath))
			} else {
				require.NoError(t, os.WriteFile(manifestPath, []byte(*manifest), 0o644))
			}
			original := plugintypes.PluginStateRecord{
				ID: id, Phase: lifecycle.PhaseRunning, Metadata: config.PluginMeta{ID: id, Name: "Widgets", Version: "1.0.0", Capabilities: []string{"ui"}},
				Enabled: true, LastError: "an earlier failure", ErrorCount: 4,
			}
			stateMu.Lock()
			require.NoError(t, pm.writePluginStateRecords([]plugintypes.PluginStateRecord{original}))
			stateMu.Unlock()

			require.NoError(t, pm.Initialize(t.Context()))

			info, err := pm.GetPlugin(id)
			require.NoError(t, err)
			require.Equal(t, string(lifecycle.PhaseFailed), info.Phase)
			require.NotNil(t, info.IDRefused, "the refusal is typed, not a manifest failure")
			require.Equal(t, idRefusedSentence+underscoreSentence, info.LastError)
			states, err := pm.readPluginStateJSON()
			require.NoError(t, err)
			require.Len(t, states, 1)
			require.Equal(t, 4, states[0].ErrorCount, "its durable record is as it was")
			require.Equal(t, "an earlier failure", states[0].LastError)
		})
	}
}

// Stopping a development plugin that is refused for its id does not make it a stopped plugin with no error: it ran nothing and it stays failed with the rule's sentence.
func TestStoppingARefusedDevPluginKeepsItsRefusal(t *testing.T) {
	const id = "acme_widgets"
	pm := newTestManager(t)
	pm.devServerMgr = &managedFixtureServers{}
	installPluginFixture(t, pm, id, []string{"ui"}, false)
	source := devSourceFixture(t, pluginIDManifest(id))
	state := plugintypes.PluginStateRecord{
		ID: id, Phase: lifecycle.PhaseStopped, Metadata: config.PluginMeta{ID: id, Name: id, Version: "1.0.0", Capabilities: []string{"ui"}},
		Enabled: true, DevMode: true, DevPath: source, ErrorCount: 2,
	}
	files, err := os.ReadDir(pm.pluginsRoot.ResolvePath(""))
	require.NoError(t, err)
	pm.planPluginLoads(files, []plugintypes.PluginStateRecord{state})

	require.NoError(t, pm.StopDevPlugin(id))

	info, err := pm.GetPlugin(id)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseFailed), info.Phase)
	require.Equal(t, idRefusedSentence+underscoreSentence, info.LastError)
	require.NotNil(t, info.IDRefused)
	require.Equal(t, 2, pm.records[id].ToStateRecord().ErrorCount)
}

// managedFixtureServers is a workspace-managed dev server manager that takes every source as its own and records any start.
type managedFixtureServers struct {
	transactionDevServers
	started []string
}

func (s *managedFixtureServers) ValidateManagedSource(string, string) (bool, error) { return true, nil }

func (s *managedFixtureServers) StartDevServerForPath(id, path string) (devserver.DevServerState, error) {
	s.started = append(s.started, id)
	return s.transactionDevServers.StartDevServerForPath(id, path)
}

// The window is told, in a code and the rule's sentence, that the load of a refused plugin failed, and a refusal is not what any other failure is: Retry cannot help.
func TestRefusedLoadTellsTheWindowTheCauseAndTheRule(t *testing.T) {
	const id = "acme_widgets"
	pm := newTestManager(t)
	events := &testRecordingEmitter{}
	pm.emitter = events
	installPluginFixture(t, pm, id, []string{"ui"}, false)

	_, err := pm.LoadPlugin(id, nil)
	require.Error(t, err)

	require.Equal(t, UnloadIDRefused, loadFailureCause(err))
	var told []UnloadedPayload
	for _, emitted := range events.getEvents() {
		if payload, isUnloaded := emitted.data[0].(UnloadedPayload); emitted.event == EventUnloaded && isUnloaded {
			told = append(told, payload)
		}
	}
	require.Len(t, told, 1)
	require.Equal(t, id, told[0].PluginID)
	require.Equal(t, UnloadIDRefused, told[0].Cause)
	require.Nil(t, told[0].Incompatibility, "the event carries the code and nothing else")
	info, infoErr := pm.GetPlugin(id)
	require.NoError(t, infoErr)
	require.NotNil(t, info.IDRefused)
	require.Equal(t, underscoreSentence, info.IDRefused.Rule)
	require.Nil(t, info.Incompatible)
}

// The relay quarantines the saved grants that a refused id could have owned. Uninstalling the plugin must not make the manager forget the id before the relay says its grants are quarantined in the saved
// document: a restart finds the id again, and it is dropped only once it is settled and its plugin is gone.
func TestARefusedIDIsKeptAfterUninstallUntilItsQuarantineIsSettled(t *testing.T) {
	const id = "acme_widgets"
	pm := newTestManager(t)
	installPluginFixture(t, pm, id, []string{"ui"}, false)
	require.NoError(t, pm.Initialize(t.Context()))
	require.Equal(t, []string{id}, refusedIDsOf(t, pm))

	_, err := pm.UninstallPlugin(id)
	require.NoError(t, err)
	require.Equal(t, []string{id}, refusedIDsOf(t, pm), "the id is kept after its plugin is gone")

	restarted := newTestManager(t)
	restarted.stateRoot, restarted.pluginsRoot, restarted.pidTracker = pm.stateRoot, pm.pluginsRoot, pm.pidTracker
	require.NoError(t, restarted.Initialize(t.Context()))
	require.Equal(t, []string{id}, refusedIDsOf(t, restarted), "and after a restart")

	restarted.SettleRefusedIDs([]string{id})
	require.Empty(t, refusedIDsOf(t, restarted))
	again := newTestManager(t)
	again.stateRoot, again.pluginsRoot, again.pidTracker = pm.stateRoot, pm.pluginsRoot, pm.pidTracker
	require.NoError(t, again.Initialize(t.Context()))
	require.Empty(t, refusedIDsOf(t, again), "settled and gone: forgotten for good")
}

// refusedIDsOf is what the manager tells the relay of the refused ids, from a ledger it could read.
func refusedIDsOf(t *testing.T, pm *pluginManager) []string {
	t.Helper()
	ids, err := pm.RefusedPluginIDs()
	require.NoError(t, err)
	return ids
}

// A ledger that cannot be read, that is larger than its bound or that holds more ids than its bound, or an id that no directory could be named, is not taken for an empty one: the manager says the refused ids
// are unknown, so the relay applies no saved grant without an owner. Nothing writes over it, so the ids it may hold are not lost, and an uninstall of a refused plugin, which would need to add one, does not
// happen. Once the ledger can be read again, the ids are known again.
func TestAnUnreadableLedgerFailsClosedAndIsNotWrittenOver(t *testing.T) {
	ids := func(n, size int) string {
		quoted := make([]string, n)
		for i := range quoted {
			quoted[i] = strconv.Quote(strconv.Itoa(i) + strings.Repeat("x", size))
		}
		return "[" + strings.Join(quoted, ",") + "]"
	}
	ledgers := map[string]string{
		"malformed":            `["acme_old"`,
		"null":                 `null`,
		"not a list of ids":    `[1]`,
		"over the byte bound":  `["acme_old"]` + strings.Repeat(" ", maxRefusedLedgerBytes),
		"over the entry bound": ids(maxRefusedLedgerEntries+1, 1),
		"an empty id":          `[""]`,
		"an id over 255 bytes": ids(1, maxRefusedLedgerIDBytes),
	}
	for name, ledger := range ledgers {
		t.Run(name, func(t *testing.T) {
			const id = "acme_widgets"
			pm := newTestManager(t)
			installPluginFixture(t, pm, id, []string{"ui"}, false)
			require.NoError(t, pm.stateRoot.WriteFile(refusedLedgerName, []byte(ledger), stateFilePerm))
			require.NoError(t, pm.Initialize(t.Context()))

			_, err := pm.RefusedPluginIDs()
			require.ErrorIs(t, err, errRefusedLedgerUnreadable)
			_, err = pm.UninstallPlugin(id)
			var refusal *apperror.AppError
			require.ErrorAs(t, err, &refusal)
			require.Equal(t, refusedIDNotRecordedCode, refusal.Code)
			require.DirExists(t, pm.pluginsRoot.ResolvePath(id), "the plugin is not uninstalled")
			kept, err := pm.stateRoot.ReadFile(refusedLedgerName)
			require.NoError(t, err)
			require.Equal(t, ledger, string(kept), "nothing writes over the ledger")

			require.NoError(t, pm.stateRoot.WriteFile(refusedLedgerName, []byte(`["acme_old"]`), stateFilePerm))
			require.Equal(t, []string{"acme_old", id}, refusedIDsOf(t, pm), "the ledger is read again")
		})
	}
}

// An uninstall of a refused plugin removes the one thing a restart finds the id by, its directory. So it does not happen unless the id is in the ledger on disk first: a ledger that cannot be written fails the
// uninstall with a typed error and leaves the plugin installed, and a later uninstall that can write it succeeds and leaves the id in the ledger.
func TestUninstallOfARefusedPluginWaitsUntilItsIDIsRecorded(t *testing.T) {
	const id = "acme_widgets"
	pm := newTestManager(t)
	installPluginFixture(t, pm, id, []string{"ui"}, false)
	// A directory where the ledger's temporary file goes: every write of the ledger fails.
	require.NoError(t, pm.stateRoot.MkdirAll(refusedLedgerName+".tmp", 0o755))
	require.NoError(t, pm.Initialize(t.Context()))

	_, err := pm.UninstallPlugin(id)
	var refusal *apperror.AppError
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, refusedIDNotRecordedCode, refusal.Code)
	require.DirExists(t, pm.pluginsRoot.ResolvePath(id), "the plugin is not uninstalled")
	_, err = pm.GetPlugin(id)
	require.NoError(t, err, "and is still listed")

	require.NoError(t, pm.stateRoot.Remove(refusedLedgerName+".tmp"))
	_, err = pm.UninstallPlugin(id)
	require.NoError(t, err)
	require.NoDirExists(t, pm.pluginsRoot.ResolvePath(id))
	recorded, err := pm.stateRoot.ReadFile(refusedLedgerName)
	require.NoError(t, err)
	require.JSONEq(t, `["`+id+`"]`, string(recorded))
}

// The refused ids are known only once the ledger has been read and the plugin directories have been listed. A start that stops before that (here: the plugin directory cannot be read) leaves them unknown, and
// the relay then applies no saved grant without an owner; it does not take them for an empty list.
func TestRefusedIDsStayUnknownWhenStartupStopsBeforeTheDirectoriesAreListed(t *testing.T) {
	pm := newTestManager(t)
	require.NoError(t, pm.stateRoot.WriteFile(refusedLedgerName, []byte(`["acme_old"]`), stateFilePerm))
	plugins := pm.pluginsRoot.ResolvePath("")
	require.NoError(t, os.RemoveAll(plugins))
	require.NoError(t, os.WriteFile(plugins, []byte("not a directory"), 0o644))

	require.Error(t, pm.Initialize(t.Context()))

	_, err := pm.RefusedPluginIDs()
	require.ErrorIs(t, err, errRefusedIDsUnknown)
}

// The ledger holds only the ids of refused plugins that are uninstalled and not yet settled; the installed ones are found from their directories at every start. So however many refused plugins are installed,
// the ledger's bound never stops one from being uninstalled.
func TestManyInstalledRefusedPluginsCanEachBeUninstalled(t *testing.T) {
	pm := newTestManager(t)
	for i := range maxRefusedLedgerEntries + 1 {
		installPluginFixture(t, pm, "acme_"+strconv.Itoa(i), []string{"ui"}, false)
	}
	require.NoError(t, pm.Initialize(t.Context()))
	require.Len(t, refusedIDsOf(t, pm), maxRefusedLedgerEntries+1)

	_, err := pm.UninstallPlugin("acme_0")
	require.NoError(t, err)
	recorded, err := pm.stateRoot.ReadFile(refusedLedgerName)
	require.NoError(t, err)
	require.JSONEq(t, `["acme_0"]`, string(recorded), "the ledger holds the uninstalled id only")
}

// The ledger is on disk only once the directory that holds it is synced after the rename. If that fails, the uninstall of a refused plugin does not happen.
func TestUninstallOfARefusedPluginWaitsForTheLedgerDirectoryToBeSynced(t *testing.T) {
	const id = "acme_widgets"
	pm := newTestManager(t)
	installPluginFixture(t, pm, id, []string{"ui"}, false)
	require.NoError(t, pm.Initialize(t.Context()))
	pm.syncLedgerDir = func() error { return errors.New("the directory could not be synced") }

	_, err := pm.UninstallPlugin(id)
	var refusal *apperror.AppError
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, refusedIDNotRecordedCode, refusal.Code)
	require.DirExists(t, pm.pluginsRoot.ResolvePath(id), "the plugin is not uninstalled")
}

// Settling does not forget the id of a plugin that is still installed: it is refused at every start.
func TestSettlingKeepsTheIDOfAPluginThatIsStillInstalled(t *testing.T) {
	const id = "acme_widgets"
	pm := newTestManager(t)
	installPluginFixture(t, pm, id, []string{"ui"}, false)
	require.NoError(t, pm.Initialize(t.Context()))

	pm.SettleRefusedIDs([]string{id})

	require.Equal(t, []string{id}, refusedIDsOf(t, pm))
}

// The message that names an id of a plugin directory is bounded and holds no control character: the name comes from a directory on disk.
func TestRefusedPluginIDInAMessageIsQuotedAndShort(t *testing.T) {
	err := refusePluginID("acme\nwidgets"+strings.Repeat("x", 500), checkPluginID("acme_widgets"))
	var refusal *apperror.AppError
	require.ErrorAs(t, err, &refusal)
	assert.NotContains(t, refusal.Title, "\n")
	assert.LessOrEqual(t, len(refusal.Title), 160)
}
