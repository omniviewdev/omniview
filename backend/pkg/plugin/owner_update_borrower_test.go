package plugin

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// The borrower is a real child process that serves the lifecycle service, and it reports this id.
const borrowerID = "untrusted-child-metadata"

const exportingOwner = "id: owner\nname: owner\nversion: 1.0.0\ncapabilities: [resource]\n" +
	"exports:\n  connections:\n    operations: [catalog]\n    resource_types: [objects/*]\n"

func requiringManifest(id, owner string) string {
	return "id: " + id + "\nname: " + id + "\nversion: 1.0.0\ncapabilities: [resource]\n" +
		"exports:\n  connections:\n    operations: [catalog]\n    resource_types: [objects/*]\n" +
		"requires:\n  connections:\n    - plugin: " + owner + "\n      operations: [catalog]\n      resource_types: [objects/*]\n"
}

func installBackendManifest(t *testing.T, pm *pluginManager, id, manifest string) {
	t.Helper()
	installPluginFixture(t, pm, id, []string{"resource"}, true)
	installManifest(t, pm, id, manifest)
}

// sharingBackend is a resource plugin whose lifecycle service is the child's.
type sharingBackend struct {
	*plugintypes.InProcessBackend // It reports what it provides, as a plugin's process does, so the host starts its controllers.
	child                         plugintypes.PluginBackend
}

func (b sharingBackend) Dispense(name string) (interface{}, error) {
	if name == "lifecycle" {
		return b.child.Dispense(name)
	}
	return b.InProcessBackend.Dispense(name)
}

// borrowingManager holds an owner that lends its connections and a borrower that requires it, with connection sharing configured. mode is the child's; refused says whose resource wire the host refuses.
func borrowingManager(t *testing.T, mode string, refused map[string]bool) *pluginManager {
	t.Helper()
	pm := newTestManager(t)
	pm.ctx = t.Context()
	pm.sharing = &sharingState{
		resources: sharingBrokerController{}, boundary: invocation.NewBoundary(activityBrokerRegistrar{}),
		processes: make(map[string]*sharingProcess),
	}
	pm.backendFactory = func(meta config.PluginMeta, _ string) (plugintypes.PluginBackend, error) {
		backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": struct{}{}}})
		if meta.Requires == nil {
			return backend, nil
		}
		return sharingBackend{InProcessBackend: backend, child: startActivityBrokerChild(t, mode, activityBrokerChildIDEnv+"="+meta.ID).backend}, nil
	}
	pm.connfullControllers[capability.Resource] = &idRefusingController{refused: refused}
	installBackendManifest(t, pm, "owner", exportingOwner)
	installBackendManifest(t, pm, borrowerID, requiringManifest(borrowerID, "owner"))
	t.Cleanup(func() { pm.retireConnectionSharing(borrowerID) })
	return pm
}

// waitingBorrower loads both plugins while the owner needs an update.
func waitingBorrower(t *testing.T, pm *pluginManager, refused map[string]bool) {
	t.Helper()
	refused["owner"] = true
	_, err := pm.LoadPlugin("owner", nil)
	require.Error(t, err)
	_, err = pm.LoadPlugin(borrowerID, nil)

	var answer *apperror.AppError
	require.ErrorAs(t, err, &answer)
	assert.Equal(t, http.StatusUnprocessableEntity, answer.Status)
	assert.Equal(t, "Waits for owner, which needs an update.", answer.Detail)
	require.NoError(t, pm.writePluginStateJSON())
	delete(refused, "owner")
}

func requireBothRun(t *testing.T, pm *pluginManager) {
	t.Helper()
	pm.borrowerStarts.Wait()
	assert.Equal(t, lifecycle.PhaseRunning, pm.records["owner"].Phase)
	assert.Equal(t, lifecycle.PhaseRunning, pm.records[borrowerID].Phase, pm.records[borrowerID].LastError)
	assert.Nil(t, pm.records[borrowerID].Incompatible)
	assert.NotNil(t, pm.sharing.processes[borrowerID], "the borrower is served its owner's connections")
}

// ownerUpdates are the ways in which an owner that needed an update comes to run.
func ownerUpdates() map[string]func(t *testing.T, pm *pluginManager) error {
	return map[string]func(t *testing.T, pm *pluginManager) error{
		"loaded": func(_ *testing.T, pm *pluginManager) error {
			_, err := pm.LoadPlugin("owner", nil)
			return err
		},
		"reloaded": func(_ *testing.T, pm *pluginManager) error {
			_, err := pm.ReloadPlugin("owner")
			return err
		},
		"reloaded from its linked source": func(t *testing.T, pm *pluginManager) error {
			pm.devServerMgr = &managedSource{}
			record := pm.records["owner"]
			record.DevMode, record.DevPath = true, t.TempDir()
			return pm.ReloadManagedPlugin(pm.ctx, "owner", record.DevPath, "generation")
		},
		"updated from an archive": func(t *testing.T, pm *pluginManager) error {
			_, err := pm.InstallPluginFromPath(ownerArchive(t))
			return err
		},
	}
}

func ownerArchive(t *testing.T) string {
	t.Helper()
	return writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0o644, body: exportingOwner},
		{name: "bin/", mode: 0o755, dir: true},
		{name: "bin/" + plugintypes.BinaryName(), mode: 0o755, binary: pluginFixtureExecutable(t)},
	})
}

// A borrower starts its owner under its own load, which takes the owner's lifecycle lock: the owner starts it only once that lock is released, and after an install only once the install is committed.
func TestABorrowerThatRequiresItsOwnerStartsOnceTheOwnerIsUpdated(t *testing.T) {
	for name, update := range ownerUpdates() {
		t.Run(name, func(t *testing.T) {
			refused := map[string]bool{}
			pm := borrowingManager(t, "supported", refused)
			waitingBorrower(t, pm, refused)
			revision := pm.records[borrowerID].Revision

			require.NoError(t, update(t, pm))

			requireBothRun(t, pm)
			assert.Equal(t, revision, pm.records[borrowerID].Revision, "the borrower's package did not change")
		})
	}
}

// stuckController does not answer the start of one plugin until it is released: a plugin whose list of connections never comes.
type stuckController struct {
	*idRefusingController
	stuck            string
	entered, release chan struct{}
}

func (c *stuckController) OnPluginStart(id string, meta config.PluginMeta, backend plugintypes.PluginBackend) error {
	if id == c.stuck {
		c.entered <- struct{}{}
		<-c.release
	}
	return c.idRefusingController.OnPluginStart(id, meta, backend)
}

func (c *stuckController) OnPluginStartWithoutAutoConnect(id string, meta config.PluginMeta, backend plugintypes.PluginBackend) error {
	return c.OnPluginStart(id, meta, backend)
}

// The owner's update is over when the owner runs, whatever its borrowers do after it.
func TestABorrowerThatNeverAnswersDoesNotKeepItsOwnerLocked(t *testing.T) {
	for name, update := range ownerUpdates() {
		t.Run(name, func(t *testing.T) {
			refused := map[string]bool{}
			pm := borrowingManager(t, "supported", refused)
			waitingBorrower(t, pm, refused)
			stuck := &stuckController{idRefusingController: &idRefusingController{refused: refused}, stuck: borrowerID, entered: make(chan struct{}, 1), release: make(chan struct{})}
			pm.connfullControllers[capability.Resource] = stuck
			t.Cleanup(func() {
				close(stuck.release)
				pm.borrowerStarts.Wait()
			})

			require.NoError(t, update(t, pm))
			<-stuck.entered
			_, err := pm.SetPluginEnabled("owner", false)

			require.NoError(t, err)
		})
	}
}

type onEvent struct {
	event string
	do    func()
}

func (e onEvent) Emit(event string, _ ...any) {
	if event == e.event {
		e.do()
	}
}

// An update that is committed and cannot clear its recovery files has the new version installed and running.
func TestABorrowerStartsThoughTheCleanupOfTheOwnersUpdateFails(t *testing.T) {
	refused := map[string]bool{}
	pm := borrowingManager(t, "supported", refused)
	waitingBorrower(t, pm, refused)
	pm.emitter = onEvent{event: EventInstallFinished, do: func() {
		recovery, err := pm.readArchiveRecovery("owner")
		require.NoError(t, err)
		require.NoError(t, pm.pluginsRoot.WriteFile(filepath.Join(recovery.Stage, "not-the-transaction's"), nil, 0o600))
	}}

	_, err := pm.InstallPluginFromPath(ownerArchive(t))

	var answer *apperror.AppError
	require.ErrorAs(t, err, &answer)
	require.Equal(t, apperror.TypePluginCommittedCleanupPending, answer.Type)
	requireBothRun(t, pm)
}

// A crash recovery holds the owner's lifecycle lock while it reloads it.
func TestACrashRecoveryOfTheOwnerStartsTheBorrowerThatWaitsForIt(t *testing.T) {
	refused := map[string]bool{}
	pm := borrowingManager(t, "supported", refused)
	waitingBorrower(t, pm, refused)
	// The owner runs without having started the borrower.
	_, err := pm.LoadPlugin("owner", &LoadPluginOptions{dependencyOwner: true})
	require.NoError(t, err)
	hc := NewHealthChecker(testLogger(t), pm)
	pm.healthChecker = hc
	var immediate CrashRecoveryState
	hc.recoveryStates["owner"] = &immediate

	hc.handleCrashWithBackoff("owner", crashedReport(pm, "owner"))

	requireBothRun(t, pm)
}

// A borrower built for an older host connections wire is refused for that, by name: it needs an update of its own.
func TestABorrowerOfAnOlderHostConnectionsWireNeedsAnUpdate(t *testing.T) {
	refused := map[string]bool{}
	pm := borrowingManager(t, "host-wire1", refused)
	waitingBorrower(t, pm, refused)

	_, err := pm.LoadPlugin("owner", nil)

	require.NoError(t, err)
	pm.borrowerStarts.Wait()
	borrower := pm.records[borrowerID]
	require.NotNil(t, borrower.Incompatible, borrower.LastError)
	assert.True(t, borrower.Incompatible.Wire)
	assert.Empty(t, borrower.Incompatible.WaitsFor)
	assert.Equal(t, plugintypes.IncompatibleSentence, borrower.LastError)
}

func TestOnlyAnEnabledBorrowerOfARunningOwnerIsStarted(t *testing.T) {
	rows := map[string]func(t *testing.T, pm *pluginManager) *LoadPluginOptions{
		"the owner is disabled": func(_ *testing.T, pm *pluginManager) *LoadPluginOptions {
			state := pm.records["owner"].ToStateRecord()
			state.Enabled = false
			return &LoadPluginOptions{ExistingState: &state}
		},
		"the borrower is disabled": func(_ *testing.T, pm *pluginManager) *LoadPluginOptions {
			pm.records[borrowerID].Enabled = false
			return nil
		},
	}
	for name, arrange := range rows {
		t.Run(name, func(t *testing.T) {
			refused := map[string]bool{}
			pm := borrowingManager(t, "supported", refused)
			waitingBorrower(t, pm, refused)

			_, err := pm.LoadPlugin("owner", arrange(t, pm))

			require.NoError(t, err)
			pm.borrowerStarts.Wait()
			assert.Equal(t, lifecycle.PhaseFailed, pm.records[borrowerID].Phase)
			require.NotNil(t, pm.records[borrowerID].Incompatible)
			assert.Equal(t, "owner", pm.records[borrowerID].Incompatible.WaitsFor)
		})
	}
}

// A host that quits starts nothing: a load begun now would start a process after the shutdown has looked for what to stop.
func TestAHostThatQuitsStartsNoBorrower(t *testing.T) {
	refused := map[string]bool{}
	pm := borrowingManager(t, "supported", refused)
	waitingBorrower(t, pm, refused)
	_, err := pm.LoadPlugin("owner", &LoadPluginOptions{dependencyOwner: true}) // The owner runs and the borrower still waits.
	require.NoError(t, err)
	delete(pm.pluginOpsLocks, borrowerID) // A load takes the plugin's lock, and makes it first.
	pm.quit.begin()
	t.Cleanup(pm.quit.finish)

	pm.loadWaiting("owner")
	pm.borrowerStarts.Wait()

	assert.NotContains(t, pm.pluginOpsLocks, borrowerID, "no load of it was begun")
}

// otherBorrowerID is a second plugin that borrows from the owner.
const otherBorrowerID = "other-borrower"

// twoWaitingBorrowers loads the owner and two borrowers of it while the owner needs an update, and counts the processes
// started from then on, by plugin.
func twoWaitingBorrowers(t *testing.T, pm *pluginManager, refused map[string]bool) func(id string) int {
	t.Helper()
	installBackendManifest(t, pm, otherBorrowerID, requiringManifest(otherBorrowerID, "owner"))
	t.Cleanup(func() { pm.retireConnectionSharing(otherBorrowerID) })
	waitingBorrower(t, pm, refused)
	refused["owner"] = true
	_, err := pm.LoadPlugin(otherBorrowerID, nil)
	require.Error(t, err)
	require.NoError(t, pm.writePluginStateJSON())
	delete(refused, "owner")

	var mu sync.Mutex
	starts := map[string]int{}
	start := pm.backendFactory
	pm.backendFactory = func(meta config.PluginMeta, location string) (plugintypes.PluginBackend, error) {
		mu.Lock()
		starts[meta.ID]++
		mu.Unlock()
		return start(meta, location)
	}
	return func(id string) int {
		mu.Lock()
		defer mu.Unlock()
		return starts[id]
	}
}

func borrowerArchive(t *testing.T) string {
	t.Helper()
	return writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0o644, body: requiringManifest(borrowerID, "owner")},
		{name: "bin/", mode: 0o755, dir: true},
		{name: "bin/" + plugintypes.BinaryName(), mode: 0o755, binary: pluginFixtureExecutable(t)},
	})
}

// A borrower's load starts its owner on the way: the other borrowers that waited for it start too, however that load ends.
func TestAnOwnerStartedForABorrowerStartsTheOthersThatWaitedForIt(t *testing.T) {
	load := func(pm *pluginManager) error {
		_, err := pm.LoadPlugin(borrowerID, nil)
		return err
	}
	install := func(t *testing.T) func(pm *pluginManager) error {
		return func(pm *pluginManager) error {
			_, err := pm.InstallPluginFromPath(borrowerArchive(t))
			return err
		}
	}
	rows := map[string]struct {
		act   func(t *testing.T) func(pm *pluginManager) error
		fails bool // The borrower that is loaded refuses its own start.
	}{
		"loaded": {act: func(*testing.T) func(*pluginManager) error { return load }},
		"retried": {act: func(*testing.T) func(*pluginManager) error {
			return func(pm *pluginManager) error {
				_, err := pm.RetryFailedPlugin(borrowerID)
				return err
			}
		}},
		"loaded and failed":                     {act: func(*testing.T) func(*pluginManager) error { return load }, fails: true},
		"updated from an archive":               {act: install},
		"updated from an archive, and put back": {act: install, fails: true},
	}
	for name, row := range rows {
		t.Run(name, func(t *testing.T) {
			refused := map[string]bool{}
			pm := borrowingManager(t, "supported", refused)
			starts := twoWaitingBorrowers(t, pm, refused)
			refused[borrowerID] = row.fails
			act := row.act(t)

			err := act(pm)

			if row.fails {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			pm.borrowerStarts.Wait()
			assert.Equal(t, lifecycle.PhaseRunning, pm.records["owner"].Phase)
			assert.Equal(t, lifecycle.PhaseRunning, pm.records[otherBorrowerID].Phase, pm.records[otherBorrowerID].LastError)
			assert.Equal(t, 1, starts("owner"))
			assert.Equal(t, 1, starts(otherBorrowerID))
		})
	}
}

// An install of a borrower whose owner is not updated says whose update comes first, by the name that the owner is installed with, and what was not done.
func TestAnUpdateOfABorrowerNamesTheOwnerThatIsToBeUpdatedFirst(t *testing.T) {
	for title, installed := range map[string]bool{"Update not installed": true, "Plugin not installed": false} {
		t.Run(title, func(t *testing.T) {
			refused := map[string]bool{}
			pm := borrowingManager(t, "supported", refused)
			// A name is the plugin's own text: what would turn the sentence around is left out.
			installManifest(t, pm, "owner", strings.Replace(exportingOwner, "name: owner", "name: \"Ce\\u202Edar\"", 1))
			if installed {
				waitingBorrower(t, pm, refused)
			} else {
				require.NoError(t, os.RemoveAll(pm.pluginsRoot.ResolvePath(borrowerID)))
			}
			refused["owner"] = true
			if !installed {
				_, err := pm.LoadPlugin("owner", nil)
				require.Error(t, err)
			}
			archive := writeTestTarball(t, []tarEntry{
				{name: "plugin.yaml", mode: 0o644, body: requiringManifest(borrowerID, "owner")},
				{name: "bin/", mode: 0o755, dir: true},
				{name: "bin/" + plugintypes.BinaryName(), mode: 0o755, binary: pluginFixtureExecutable(t)},
			})

			_, err := pm.InstallPluginFromPath(archive)

			var answer *apperror.AppError
			require.ErrorAs(t, err, &answer)
			assert.Equal(t, "omniview:plugin/owner-update-needed", answer.Type)
			assert.Equal(t, title, answer.Title)
			assert.Equal(t, "This plugin needs the “Cedar” update first.", answer.Detail)
			assert.Equal(t, answer.Detail, pluginUpdateMessage(err), "the automatic pass says the same")
		})
	}
}

func TestALoadThatStartsNoOwnerStartsNoBorrowerOfIt(t *testing.T) {
	rows := map[string]func(pm *pluginManager, refused map[string]bool){
		"the owner fails": func(_ *pluginManager, refused map[string]bool) { refused["owner"] = true },
		"the other borrower is switched off": func(pm *pluginManager, _ map[string]bool) {
			pm.records[otherBorrowerID].Enabled = false
		},
	}
	for name, arrange := range rows {
		t.Run(name, func(t *testing.T) {
			refused := map[string]bool{}
			pm := borrowingManager(t, "supported", refused)
			starts := twoWaitingBorrowers(t, pm, refused)
			arrange(pm, refused)

			_, _ = pm.LoadPlugin(borrowerID, nil)

			pm.borrowerStarts.Wait()
			assert.Zero(t, starts(otherBorrowerID))
			assert.Equal(t, lifecycle.PhaseFailed, pm.records[otherBorrowerID].Phase)
		})
	}
}

// onLoadFailure runs then when the host logs that the load of id failed, which it does once that load's lock is released.
type onLoadFailure struct {
	logging.Logger
	id   string
	then func()
}

func (l onLoadFailure) Errorw(ctx context.Context, msg string, kv ...any) {
	l.Logger.Errorw(ctx, msg, kv...)
	if msg == "plugin load failed" && len(kv) > 1 && kv[1] == l.id {
		l.then()
	}
}

// The owner can come to run, and its borrowers be looked for, between its refusal of a borrower's start and the record
// that says the borrower waits.
func TestAnOwnerThatRunsBeforeItsBorrowerSaysItWaitsStartsIt(t *testing.T) {
	refused := map[string]bool{"owner": true}
	pm := borrowingManager(t, "supported", refused)
	var once sync.Once
	pm.logger = onLoadFailure{Logger: pm.logger, id: "owner", then: func() {
		once.Do(func() {
			delete(refused, "owner")
			_, err := pm.LoadPlugin("owner", nil)
			require.NoError(t, err)
		})
	}}

	_, err := pm.LoadPlugin(borrowerID, nil)

	require.Error(t, err, "the load that met the refusal still answers it")
	requireBothRun(t, pm)
}

// An owner that itself waits passes on what it waits for: that update is the one that starts them all.
func TestABorrowerOfAWaitingOwnerWaitsForTheSamePlugin(t *testing.T) {
	refused := map[string]bool{"first": true}
	pm := refusingManager(t, refused)
	pm.ctx = t.Context()
	pm.sharing = &sharingState{}
	installBackendManifest(t, pm, "first", strings.ReplaceAll(exportingOwner, "owner", "first"))
	installBackendManifest(t, pm, "second", requiringManifest("second", "first"))
	installBackendManifest(t, pm, "third", requiringManifest("third", "second"))

	_, err := pm.LoadPlugin("third", nil)

	facts, waits := plugintypes.IncompatibilityOf(err)
	require.True(t, waits, "%v", err)
	assert.Equal(t, "first", facts.WaitsFor)
}

// A borrower that is started again for its owner stays in the inventory: an update offered for it is still there while it
// starts, which is when one press for all reaches it.
func TestABorrowerThatIsStartedAgainStaysListed(t *testing.T) {
	refused := map[string]bool{}
	pm := borrowingManager(t, "supported", refused)
	waitingBorrower(t, pm, refused)
	stuck := &stuckController{idRefusingController: &idRefusingController{refused: refused}, stuck: borrowerID, entered: make(chan struct{}, 1), release: make(chan struct{})}
	pm.connfullControllers[capability.Resource] = stuck
	t.Cleanup(func() {
		close(stuck.release)
		pm.borrowerStarts.Wait()
	})
	revision := pm.records[borrowerID].Revision

	_, err := pm.LoadPlugin("owner", nil)
	require.NoError(t, err)
	<-stuck.entered

	listed, err := pm.GetPlugin(borrowerID)
	require.NoError(t, err)
	assert.Equal(t, revision, listed.Revision)
}
