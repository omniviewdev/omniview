package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/devsession"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// A plugin that does not end up installed owns no credential record. A user can enter a credential for a plugin while its
// first installation is still loading, because its process is bound by then; if that installation rolls back, the records
// must go with it, or the next installation of the same ID is served them. These tests run the real archive install over a
// real credential store in a real state root, opened with the development custody, fail the installation at each point that
// rolls it back, and pin what the rollback does with the records in each state the store can be in.

const (
	// rollbackSentinel is in the material of the credentials that these tests enter, and nowhere it may stay.
	rollbackSentinel = "rollback-sentinel-4e7a1c93d2b0"
	// rollbackProbe is the name of the manager of the host that a test puts in the way of a load.
	rollbackProbe = "probe"
)

// rollbackHost is a host with a plugin manager, a state root and a credential store that it opens with the development
// custody, and with the credential records wired as the application wires them: the observer of the uninstalls and the
// stored credentials of the binds. The store is the one the host holds, which tests put hooks in front of, until a test makes
// the host open one for each attempt, as the application does for a store that cannot be used as it is.
type rollbackHost struct {
	t       *testing.T
	f       *credentialStoreFixture
	pm      *pluginManager
	records *CredentialRecords
	faults  *erasureFaults
	// child says that the plugin of the archives is a real process (useChild).
	child bool
	// stages are the loads that tests hold, which a cleanup lets go before it waits for the installation that they hold.
	stages []*loadStage

	// entered says which credential of the host each record that the plugin owns binds, by the id of the record (mustOwn).
	entered map[credentialhost.CredentialID]credentialhost.CredentialID

	mu      sync.Mutex
	front   *hookedStore
	held    bool
	custody keycustody.Custody
	noStore error
}

func newRollbackHost(t *testing.T) *rollbackHost {
	t.Helper()
	f := newCredentialStoreFixtureFor(t)
	h := &rollbackHost{t: t, f: f, pm: f.pm, faults: &erasureFaults{}, front: &hookedStore{Store: f.store}, held: true, custody: f.custody}
	h.records = recordsOver(f.svc.RootDir(), h.source, f.custody.Kind(), f.pm.logger)
	f.pm.AddUninstallObserver(h.records)
	f.pm.SetCredentialRecords(h.records)
	return h
}

// source is the store of an attempt, as the application's is: the one the host holds while it can be used, or one opened for the
// attempt with the custody the host has now, with the faults of the test in front of its erase. A host with no store answers
// what the test says.
func (h *rollbackHost) source(ctx context.Context) (recordStore, error) {
	h.mu.Lock()
	front, held, custody, noStore := h.front, h.held, h.custody, h.noStore
	h.mu.Unlock()
	if noStore != nil {
		return nil, noStore
	}
	if state := front.State(); held && (state == credentialstore.Empty || state == credentialstore.Ready) {
		return front, nil
	}
	store, err := credentialstore.Open(ctx, h.f.svc.RootDir(), custody, time.Now)
	if err != nil {
		return nil, err
	}
	return &faultyStore{Store: store, faults: h.faults}, nil
}

// reopening has the host open a store for each attempt with the custody, from now on.
func (h *rollbackHost) reopening(custody keycustody.Custody) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.held, h.custody = false, custody
}

// storeUnavailable has the host fail to get a store with the error, until it is told nil.
func (h *rollbackHost) storeUnavailable(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.noStore = err
}

// holding is the hooked store the host holds.
func (h *rollbackHost) holding() *hookedStore {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.front
}

func (h *rollbackHost) root() string { return h.f.svc.Root() }

// useChild has the plugin of the archives be a real process: the child of credential_bind_child_test.go, which serves the
// credential capability through the SDK and declares the type credbind.token/v1. A process that is left over is ended with
// the test. It returns the file the processes write their ids to.
func (h *rollbackHost) useChild() string {
	h.t.Helper()
	binary, err := os.Executable()
	require.NoError(h.t, err)
	shortSocketRoot(h.t, "cr-")
	h.child = true
	pids := filepath.Join(h.t.TempDir(), "pids")
	h.t.Setenv(credentialChildBinary, binary)
	h.t.Setenv(credentialChildEnv, credentialModeSDK)
	h.t.Setenv(credentialChildPIDEnv, pids)
	h.t.Setenv(credentialChildHeardEnv, credentialHeardFile(pids))
	h.t.Cleanup(func() {
		for _, pid := range pidsIn(h.t, pids) {
			killProcess(pid)
		}
	})
	// The plugin is unloaded before its process is ended: a bind that is lost is recovered as a crash.
	h.t.Cleanup(func() {
		_ = h.pm.UnloadPlugin(credentialPluginID)
		h.pm.credentialBinds.stopping.Wait()
	})
	return pids
}

// fakeBackends is the factory of a host whose plugin is no process: each load makes a backend that holds a fake of the SDK's
// client, which declares what storedInventory does, so that nothing of the load but the process is faked.
func fakeBackends(configure ...func(*credentialClientFake)) func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
	return func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		client := &credentialClientFake{inventory: storedInventory(credentialPluginID)}
		for _, apply := range configure {
			apply(client)
		}
		return credentialFakeBackend(client), nil
	}
}

func (h *rollbackHost) useFake(configure ...func(*credentialClientFake)) {
	h.pm.backendFactory = fakeBackends(configure...)
}

// rollbackArchiveOf packages the plugin that declares the credential capability, at the version. For a host that runs the real
// child the executable is the fixture's, which starts the child; for a host that fakes the process it is a file, which is all
// that the install asks of it.
func rollbackArchiveOf(t *testing.T, version string, child bool) string {
	t.Helper()
	entries := []tarEntry{{
		name: "plugin.yaml", mode: 0o644,
		body: "id: " + credentialPluginID + "\nversion: " + version + "\ncapabilities: [" + credential.PluginID + "]\n",
	}}
	if child {
		behaviour := pluginFixtureRunsTestBinary(credentialChildBinary, "TestCredentialBindChildProcess")
		return writeTestTarball(t, append(entries, pluginFixtureArchiveEntries(t, behaviour)...))
	}
	return writeTestTarball(t, append(entries,
		tarEntry{name: "bin/", mode: 0o755, dir: true},
		tarEntry{name: "bin/" + plugintypes.BinaryName(), mode: 0o755, body: "the plugin's executable"},
	))
}

// archive is the archive of the plugin at the version, for the kind of process the host has.
func (h *rollbackHost) archive(version string) string {
	h.t.Helper()
	return rollbackArchiveOf(h.t, version, h.child)
}

// loadStage holds the load of a plugin, after its bind is in place, until the test lets it go on, and then fails it with the
// error it was given, or lets it succeed when there is none.
type loadStage struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
	held    atomic.Bool
	err     error
}

func (s *loadStage) let() { s.once.Do(func() { close(s.release) }) }

// holdLoad puts a manager of the host in the way of the next load: it is held at the step, "init" or "start", and answers err.
// The loads after it, such as that of the original plugin when an update is rolled back, go through.
func (h *rollbackHost) holdLoad(step string, err error) *loadStage {
	h.t.Helper()
	stage := &loadStage{entered: make(chan struct{}, 4), release: make(chan struct{}), err: err}
	h.t.Cleanup(stage.let)
	h.stages = append(h.stages, stage)
	hold := func(string) error {
		if !stage.held.CompareAndSwap(false, true) {
			return nil
		}
		stage.entered <- struct{}{}
		<-stage.release
		return stage.err
	}
	manager := credentialProbeManager{}
	if step == "init" {
		manager.onInit = hold
	} else {
		manager.onStart = hold
	}
	h.pm.managers[rollbackProbe] = manager
	return stage
}

// installing runs the install of the archive on a goroutine of its own, and says what it answered. The test does not end before the
// installation has: the loads that were held are let go, and then the installation is waited for.
func (h *rollbackHost) installing(archive string) <-chan error {
	done := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_, err := h.pm.InstallPluginFromPath(archive)
		done <- err
	}()
	h.t.Cleanup(func() {
		for _, stage := range h.stages {
			stage.let()
		}
		receive(h.t, finished, "the installation to end")
	})
	return done
}

// enter is the credential that a user enters for the plugin, which is bound while it loads.
func (h *rollbackHost) enter(secret string) (credentialhost.CredentialID, error) {
	return h.pm.StoredCredentials().Create(h.t.Context(), NewCredential{
		Type: tokenOf(credentialPluginID), Label: "a token", Material: tokenMaterial(secret),
	})
}

// mustEnter is enter, which must make the credential.
func (h *rollbackHost) mustEnter(secret string) credentialhost.CredentialID {
	h.t.Helper()
	id, err := h.enter(secret)
	require.NoError(h.t, err, "a plugin that is bound can have a credential entered while it loads")
	return id
}

// mustOwn is what a user does while the plugin loads: it enters a credential, which is the host's, and binds it to a connection of the
// plugin, which is what the plugin owns of it. It answers the id of the record that is the plugin's, the binding: that is what the rollback
// of an installation and the uninstall of a plugin erase, and the credential outlives it (credentialOf).
func (h *rollbackHost) mustOwn(secret string) credentialhost.CredentialID {
	h.t.Helper()
	return h.mustOwnOn(fmt.Sprintf("owned-%d", len(h.entered)), secret)
}

// mustOwnOn is mustOwn for the connection.
func (h *rollbackHost) mustOwnOn(connection, secret string) credentialhost.CredentialID {
	h.t.Helper()
	credentialID := h.mustEnter(secret)
	_, err := h.pm.SetCredentialBinding(h.t.Context(), credentialPluginID, connection, api, credentialID, BindingApplyAtNextStart)
	require.NoError(h.t, err, "a plugin that is bound can have its connection bound to a credential while it loads")
	record := credentialhost.CredentialID(bindingRecordID(credentialPluginID, connection))
	if h.entered == nil {
		h.entered = make(map[credentialhost.CredentialID]credentialhost.CredentialID)
	}
	h.entered[record] = credentialID
	return record
}

// credentialOf is the credential of the host that the record of the plugin binds.
func (h *rollbackHost) credentialOf(record credentialhost.CredentialID) credentialhost.CredentialID {
	h.t.Helper()
	id, bound := h.entered[record]
	require.True(h.t, bound, "the record binds a credential that mustOwn entered")
	return id
}

// seed puts a record of the plugin in the store, as a credential that was entered would be, for the failures that come before
// the plugin has a bind, when nothing can be entered: the rollback does not depend on how the record came to be there.
func (h *rollbackHost) seed() credentialhost.CredentialID {
	h.t.Helper()
	const id = "seeded-" + rollbackSentinel
	h.f.put(h.t, credentialPluginID, id, "secret-"+rollbackSentinel)
	return id
}

// failCommit makes the write of the inventory fail, as a directory where its temporary file belongs does, and fixCommit ends it.
func (h *rollbackHost) failCommit() {
	h.t.Helper()
	require.NoError(h.t, h.pm.stateRoot.MkdirAll(stateFileName+".tmp", 0o755))
}

func (h *rollbackHost) fixCommit() {
	h.t.Helper()
	require.NoError(h.t, h.pm.stateRoot.Remove(stateFileName+".tmp"))
}

// listed is the record the manager holds of the plugin, if it holds one.
func (h *rollbackHost) listed() (*plugintypes.PluginRecord, bool) {
	h.pm.recordsMu.RLock()
	defer h.pm.recordsMu.RUnlock()
	record, ok := h.pm.records[credentialPluginID]
	return record, ok
}

// requireRolledBack requires that the installation left nothing of the plugin: no record, no directory, no recovery proof,
// no inventory entry, and no bind.
func (h *rollbackHost) requireRolledBack() {
	t := h.t
	t.Helper()
	_, listed := h.listed()
	assert.False(t, listed, "the plugin is not listed")
	assert.NoDirExists(t, h.pm.pluginsRoot.ResolvePath(credentialPluginID))
	assert.NoFileExists(t, h.pm.stateRoot.ResolvePath(archiveRecoveryName(credentialPluginID)), "the recovery marker is gone")
	states, err := h.pm.readPluginStateJSON()
	require.NoError(t, err)
	assert.Empty(t, states, "the inventory does not list it")
	_, bound := boundCredentialOf(h.pm, credentialPluginID)
	assert.False(t, bound, "no bind is left")
}

// requireNothingOf requires that the store holds no record of the plugin, that the erasures owed are as given, and that no file
// under the state root holds the id of the record that the plugin owned or what it was made of. The credentials of the host are not
// the plugin's, and stay (requireServedNothing).
func (h *rollbackHost) requireNothingOf(id credentialhost.CredentialID, owed []string) {
	t := h.t
	t.Helper()
	assert.Empty(t, recordIDs(t, h.f.open(t, h.f.custody), credentialPluginID), "the store holds no record of the plugin")
	assert.Equal(t, owed, owedOnDisk(t, h.root()))
	assert.Empty(t, filesHolding(t, h.root(), string(id)), "no file under the state root holds the id of the record")
	assert.Empty(t, filesHolding(t, h.root(), rollbackSentinel), "or its material")
}

// requireServedNothing requires that nothing is bound for the plugin once it is installed again, so that it is served nothing, and that
// the credentials that were entered are the host's and are all still there.
func (h *rollbackHost) requireServedNothing() {
	t := h.t
	t.Helper()
	bindings, err := h.pm.CredentialBindings(t.Context(), credentialPluginID, "")
	require.NoError(t, err)
	require.Empty(t, bindings, "nothing is bound for the plugin")
	infos, err := h.pm.StoredCredentials().List(t.Context())
	require.NoError(t, err)
	require.Len(t, infos, len(h.entered), "and the credentials that were entered are the host's, and stay")
}

// requireInstallsAgain requires that the plugin is installed under the same ID, with the failure of the first installation
// ended, and that nothing of the record of the first is left bound.
func (h *rollbackHost) requireInstallsAgain(archive string, id credentialhost.CredentialID) {
	t := h.t
	t.Helper()
	delete(h.pm.managers, rollbackProbe)
	_, err := h.pm.InstallPluginFromPath(archive)
	require.NoError(t, err, "the plugin is installed again")
	record, listed := h.listed()
	require.True(t, listed)
	assert.Equal(t, lifecycle.PhaseRunning, record.Phase)
	h.requireServedNothing()
	h.requireNothingOf(id, nil)
}

func TestABindingMadeWhileAFirstInstallationLoadsDoesNotSurviveItsRollbackAndTheCredentialDoes(t *testing.T) {
	h := newRollbackHost(t)
	h.useChild()
	archive := h.archive("1.0.0")
	stage := h.holdLoad("start", errors.New("the plugin refuses to start"))

	installed := h.installing(archive)
	receive(t, stage.entered, "the plugin is loading, with its bind in place")
	id := h.mustOwn("secret-" + rollbackSentinel)
	require.Len(t, recordIDs(t, h.f.store, credentialPluginID), 1, "precondition: the store holds the plugin's binding")
	require.Equal(t, []string{credentialStoreFile}, filesHolding(t, h.root(), string(id)), "precondition: the id is in the store file, in the clear")
	stage.let()

	require.Error(t, receive(t, installed, "the first installation"), "the installation fails and is rolled back")
	h.requireRolledBack()
	h.requireNothingOf(id, nil)

	h.requireInstallsAgain(archive, id)
}

// The erase runs when the plugin's process is gone and its bind retired, so that no write lands after it; before any file of the
// installation is moved, so that the recovery marker is still there to say that the installation never committed if the host
// dies; and with no lock of the manager held, as an uninstall's does. When the plugin failed to start, the failed start ended its
// process; when the inventory could not be written, the plugin runs and is bound until the rollback stops it.
func TestTheRollbackErasesAfterTheProcessIsGoneAndTheBindRetiredAndHoldsNoLockOfTheManager(t *testing.T) {
	failures := map[string]func(h *rollbackHost){
		"the plugin refuses to start": func(h *rollbackHost) {
			h.pm.managers[rollbackProbe] = credentialProbeManager{onStart: func(string) error { return errors.New("the plugin refuses to start") }}
		},
		"the inventory cannot be written": func(h *rollbackHost) { h.failCommit() },
	}
	for name, fail := range failures {
		t.Run(name, func(t *testing.T) {
			h := newRollbackHost(t)
			pids := h.useChild()
			archive := h.archive("1.0.0")
			fail(h)
			var seen []string
			h.pm.AddUninstallObserver(observerFunc(func(_ context.Context, id string) error {
				seen = append(seen, id)
				for _, pid := range pidsIn(t, pids) {
					_, err := devsession.ObserveProcess(pid)
					require.Error(t, err, "the process of the plugin is gone when the erase runs")
				}
				_, bound := boundCredentialOf(h.pm, id)
				assert.False(t, bound, "its bind is retired")
				assert.DirExists(t, h.pm.pluginsRoot.ResolvePath(id), "no file of the installation is moved yet")
				marker, err := h.pm.readArchiveRecovery(id)
				require.NoError(t, err)
				require.NotNil(t, marker, "the recovery marker is there")
				assert.False(t, marker.committed, "and says the installation never committed")
				for name, lock := range map[string]interface{ TryLock() bool }{
					"records": &h.pm.recordsMu, "operations": &h.pm.pluginOpsMu, "the plugin's": h.pm.pluginOpsLock(id),
				} {
					if assert.True(t, lock.TryLock(), "the manager's %s lock is held while the erase runs", name) {
						switch held := lock.(type) {
						case *sync.RWMutex:
							held.Unlock()
						case *sync.Mutex:
							held.Unlock()
						}
					}
				}
				return nil
			}))

			_, err := h.pm.InstallPluginFromPath(archive)

			require.Error(t, err)
			require.Equal(t, []string{credentialPluginID}, seen, "the rollback told the observers once")
			require.Len(t, pidsIn(t, pids), 1, "precondition: a process ran")
			h.requireRolledBack()
		})
	}
}

func TestAnInstallationThatCommitsKeepsTheBindingsMadeWhileItLoadedAndServesTheirCredentials(t *testing.T) {
	h := newRollbackHost(t)
	h.useFake()
	archive := h.archive("1.0.0")
	stage := h.holdLoad("start", nil)

	installed := h.installing(archive)
	receive(t, stage.entered, "the plugin is loading")
	id := h.mustOwn("secret-" + rollbackSentinel)
	stage.let()

	require.NoError(t, receive(t, installed, "the installation"))
	require.Equal(t, []string{string(id)}, recordIDs(t, h.f.open(t, h.f.custody), credentialPluginID), "the plugin's binding is kept")
	revision, text := func() (uint64, string) {
		lease, err := h.pm.StoredCredentials().Lease(t.Context(), who(credentialPluginID), h.credentialOf(id))
		require.NoError(t, err)
		defer h.pm.StoredCredentials().Release(lease)
		return lease.Revision, string(lease.Material["token"])
	}()
	assert.EqualValues(t, 1, revision)
	assert.Equal(t, "secret-"+rollbackSentinel, text, "an installed plugin is served what was entered while it loaded")
	assert.Empty(t, owedOnDisk(t, h.root()))
}

// Each way a first installation is rolled back after files were placed: the plugin's process refuses to start, or to initialise,
// or the bind is refused, or the inventory cannot be written, or the files do not validate, or the candidate cannot be moved
// into place. A credential that was entered while the plugin was bound is erased with the rest, and the plugin installed again
// is served nothing of it. Where no process ran, nothing could be bound, and a record that was put in the store stands for
// one: the rollback does not depend on how a record came to be there.
func TestEveryWayAFirstInstallationRollsBackLeavesNoRecordOfItsPlugin(t *testing.T) {
	type attempt struct {
		// run makes the first installation fail, and returns the id of the record that the plugin's ID owns when it does.
		run func(t *testing.T, h *rollbackHost, archive string) credentialhost.CredentialID
		// requiresRecovery says that the rollback itself ends as one that requires recovery, with the erase made before.
		requiresRecovery bool
	}
	held := func(step string, err error, fix func(h *rollbackHost)) func(*testing.T, *rollbackHost, string) credentialhost.CredentialID {
		return func(t *testing.T, h *rollbackHost, archive string) credentialhost.CredentialID {
			stage := h.holdLoad(step, err)
			installed := h.installing(archive)
			receive(t, stage.entered, "the plugin is loading, with its bind in place")
			id := h.mustOwn("secret-" + rollbackSentinel)
			stage.let()
			require.Error(t, receive(t, installed, "the first installation"))
			if fix != nil {
				fix(h)
			}
			return id
		}
	}
	paths := map[string]attempt{
		"the plugin refuses to start":      {run: held("start", errors.New("refused"), nil)},
		"the plugin refuses to initialise": {run: held("init", errors.New("refused"), nil)},
		"the inventory cannot be written": {run: func(t *testing.T, h *rollbackHost, archive string) credentialhost.CredentialID {
			h.failCommit()
			return held("start", nil, func(h *rollbackHost) { h.fixCommit() })(t, h, archive)
		}},
		"the bind is refused": {run: func(t *testing.T, h *rollbackHost, archive string) credentialhost.CredentialID {
			h.useFake(func(client *credentialClientFake) {
				client.serve = func(context.Context) error { return errors.New("refused") }
			})
			id := h.seed()
			_, err := h.pm.InstallPluginFromPath(archive)
			require.Error(t, err)
			h.useFake()
			return id
		}},
		"the installed files do not validate": {run: func(t *testing.T, h *rollbackHost, archive string) credentialhost.CredentialID {
			id := h.seed()
			// The candidate is in its private staging when the host stops the plugin it replaces; the binary goes before it is published.
			h.pm.devServerMgr = &removesBeforePublication{transactionDevServers: &transactionDevServers{}, h: h}
			_, err := h.pm.InstallPluginFromPath(archive)
			require.Error(t, err)
			return id
		}},
		"the candidate cannot be moved into place": {requiresRecovery: true, run: func(t *testing.T, h *rollbackHost, archive string) credentialhost.CredentialID {
			id := h.seed()
			h.pm.devServerMgr = &occupiesBeforePublication{transactionDevServers: &transactionDevServers{}, h: h}
			_, err := h.pm.InstallPluginFromPath(archive)
			require.Error(t, err)
			return id
		}},
	}
	for name, path := range paths {
		t.Run(name, func(t *testing.T) {
			h := newRollbackHost(t)
			h.useFake()
			archive := h.archive("1.0.0")

			id := path.run(t, h, archive)

			assert.Empty(t, recordIDs(t, h.f.open(t, h.f.custody), credentialPluginID), "the store holds no record of the plugin")
			assert.Empty(t, owedOnDisk(t, h.root()))
			assert.Empty(t, filesHolding(t, h.root(), string(id)), "no file under the state root holds the id of the credential")
			if path.requiresRecovery {
				// The directory that blocked the rollback is not the host's to remove, and the plugin stays blocked from an installation.
				record, listed := h.listed()
				require.True(t, listed)
				assert.Equal(t, lifecycle.PhaseFailed, record.Phase)
				_, err := h.pm.InstallPluginFromPath(archive)
				require.Error(t, err, "the ID cannot be installed while the recovery is pending")
				return
			}
			h.requireRolledBack()
			h.requireInstallsAgain(archive, id)
		})
	}
}

// removesBeforePublication is the dev servers of a host that, when the installation of the plugin stops what it replaces, which
// comes after its recovery marker is made and before its candidate is published, removes the binary of the candidate.
type removesBeforePublication struct {
	*transactionDevServers
	h     *rollbackHost
	calls int
}

func (r *removesBeforePublication) IsManaged(id string) bool {
	r.calls++
	if r.calls == 2 {
		marker, err := r.h.pm.readArchiveRecovery(id)
		require.NoError(r.h.t, err)
		require.NotNil(r.h.t, marker)
		require.NoError(r.h.t, r.h.pm.pluginsRoot.Remove(filepath.Join(marker.Stage, "candidate", "bin", plugintypes.BinaryName())))
	}
	return r.transactionDevServers.IsManaged(id)
}

// occupiesBeforePublication is the dev servers of a host that, at the same point, puts a directory of someone else where the
// candidate is to be published.
type occupiesBeforePublication struct {
	*transactionDevServers
	h     *rollbackHost
	calls int
}

func (o *occupiesBeforePublication) IsManaged(id string) bool {
	o.calls++
	if o.calls == 2 {
		require.NoError(o.h.t, o.h.pm.pluginsRoot.MkdirAll(id, 0o700))
		require.NoError(o.h.t, o.h.pm.pluginsRoot.WriteFile(filepath.Join(id, "foreign"), []byte("not the host's"), 0o600))
	}
	return o.transactionDevServers.IsManaged(id)
}

// An update has an installation to go back to: the plugin stays installed, and its records are the user's. Whether the
// binding was made before the update or while the candidate loaded, it is there when the update is rolled back, and the
// restored plugin is served its credential.
func TestAFailedUpdateKeepsTheBindingsOfItsPluginAndTheyAreStillServed(t *testing.T) {
	t.Run("a real process, and the inventory cannot be written", func(t *testing.T) {
		h := newRollbackHost(t)
		h.useChild()
		h.requireUpdateKeepsCredentials(func(h *rollbackHost) *loadStage {
			h.failCommit()
			return h.holdLoad("start", nil)
		})
	})
	for name, failure := range map[string]func(h *rollbackHost) *loadStage{
		"the candidate refuses to start":      func(h *rollbackHost) *loadStage { return h.holdLoad("start", errors.New("refused")) },
		"the candidate refuses to initialise": func(h *rollbackHost) *loadStage { return h.holdLoad("init", errors.New("refused")) },
		"the inventory cannot be written": func(h *rollbackHost) *loadStage {
			h.failCommit()
			return h.holdLoad("start", nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newRollbackHost(t)
			h.useFake()
			h.requireUpdateKeepsCredentials(failure)
		})
	}
}

// requireUpdateKeepsCredentials installs the plugin, has a credential entered, fails an update to the next version in the way
// of failure, with another credential entered while the candidate loads, and requires that the original is back and serves both.
func (h *rollbackHost) requireUpdateKeepsCredentials(failure func(h *rollbackHost) *loadStage) {
	t := h.t
	t.Helper()
	_, err := h.pm.InstallPluginFromPath(h.archive("1.0.0"))
	require.NoError(t, err)
	before := h.mustOwn("before-" + rollbackSentinel)
	stage := failure(h)

	installed := h.installing(h.archive("1.1.0"))
	receive(t, stage.entered, "the candidate is loading")
	during := h.mustOwn("during-" + rollbackSentinel)
	stage.let()

	require.Error(t, receive(t, installed, "the update"))
	record, listed := h.listed()
	require.True(t, listed, "the plugin stays installed")
	assert.Equal(t, "1.0.0", record.Metadata.Version, "at the version it had")
	assert.Equal(t, lifecycle.PhaseRunning, record.Phase)
	assert.NoFileExists(t, h.pm.stateRoot.ResolvePath(archiveRecoveryName(credentialPluginID)))
	_, bound := boundCredentialOf(h.pm, credentialPluginID)
	assert.True(t, bound, "and is bound again")
	assert.Empty(t, owedOnDisk(t, h.root()), "nothing is owed")
	assert.ElementsMatch(t, []string{string(before), string(during)}, recordIDs(t, h.f.open(t, h.f.custody), credentialPluginID))
	for id, want := range map[credentialhost.CredentialID]string{before: "before-" + rollbackSentinel, during: "during-" + rollbackSentinel} {
		lease, leaseErr := h.pm.StoredCredentials().Lease(t.Context(), who(credentialPluginID), h.credentialOf(id))
		require.NoError(t, leaseErr, "the plugin is served the credential")
		assert.Equal(t, want, string(lease.Material["token"]))
		h.pm.StoredCredentials().Release(lease)
	}
	infos, err := h.pm.StoredCredentials().List(t.Context())
	require.NoError(t, err)
	assert.Len(t, infos, 2, "and lists both credentials")
}
