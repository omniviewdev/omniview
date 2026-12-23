package plugin

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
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
	plugintypes.PluginBackend
	child plugintypes.PluginBackend
}

func (b sharingBackend) Dispense(name string) (interface{}, error) {
	if name == "lifecycle" {
		return b.child.Dispense(name)
	}
	return b.PluginBackend.Dispense(name)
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
		if meta.ID != borrowerID {
			return backend, nil
		}
		return sharingBackend{PluginBackend: backend, child: startActivityBrokerChild(t, mode).backend}, nil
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
	assert.Equal(t, lifecycle.PhaseRunning, pm.records["owner"].Phase)
	assert.Equal(t, lifecycle.PhaseRunning, pm.records[borrowerID].Phase, pm.records[borrowerID].LastError)
	assert.Nil(t, pm.records[borrowerID].Incompatible)
	assert.NotNil(t, pm.sharing.processes[borrowerID], "the borrower is served its owner's connections")
}

// A borrower starts its owner under its own load, which takes the owner's lifecycle lock: the owner starts it only once that lock is released, and after an install only once the install is committed.
func TestABorrowerThatRequiresItsOwnerStartsOnceTheOwnerIsUpdated(t *testing.T) {
	updates := map[string]func(t *testing.T, pm *pluginManager) error{
		"loaded": func(_ *testing.T, pm *pluginManager) error {
			_, err := pm.LoadPlugin("owner", nil)
			return err
		},
		"reloaded": func(_ *testing.T, pm *pluginManager) error {
			_, err := pm.ReloadPlugin("owner")
			return err
		},
		"updated from an archive": func(t *testing.T, pm *pluginManager) error {
			_, err := pm.InstallPluginFromPath(writeTestTarball(t, []tarEntry{
				{name: "plugin.yaml", mode: 0o644, body: exportingOwner},
				{name: "bin/", mode: 0o755, dir: true},
				{name: "bin/" + plugintypes.BinaryName(), mode: 0o755, binary: pluginFixtureExecutable(t)},
			}))
			return err
		},
	}
	for name, update := range updates {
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
			assert.Equal(t, lifecycle.PhaseFailed, pm.records[borrowerID].Phase)
			require.NotNil(t, pm.records[borrowerID].Incompatible)
			assert.Equal(t, "owner", pm.records[borrowerID].Incompatible.WaitsFor)
		})
	}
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
