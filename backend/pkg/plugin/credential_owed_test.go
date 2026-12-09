package plugin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/keycustody"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdkstate "github.com/omniviewdev/plugin-sdk/pkg/state"
)

// An uninstall that completes over a store that only a person can open owes the erasure of the plugin's records. The
// list of what is owed is a file in the state root; these tests run the real uninstall, start and install over real
// stores and real state roots, and pin what holds after each step, in each of the ways the store can be unreadable.

const (
	// owedSentinel is in the clear in the store file, as the id of a record of the plugin: what a scan of the files finds.
	owedSentinel = "owed-sentinel-8c41d09e5a7b"
	// startupSettleFailed is the log line of a start that could not settle what was owed.
	startupSettleFailed = "owed credential erasures could not be settled at startup"
)

// owedOnDisk reads the owners the list on disk holds, and says that nothing is owed when there is no file. What is on disk
// is also held to the form: the owners it names, made into a list by the helper of these tests, are the bytes of the file.
func owedOnDisk(t *testing.T, root string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, owedFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	require.GreaterOrEqual(t, len(lines), 3, "a list has a header, an owner and a digest")
	owners := lines[1 : len(lines)-1]
	require.Equal(t, canonicalOwed(owners...), data, "the list on disk is the form of the owners it names")
	return owners
}

// owedEntries lists what of the list is in the top of the state root: the list, and the file it is written to first.
func owedEntries(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), owedFile) {
			names = append(names, entry.Name())
		}
	}
	return names
}

// startupSettleWarnings are the reasons of the lines the start logged for what it could not settle.
func startupSettleWarnings(sink *logtest.RecordingSink) []string {
	var reasons []string
	for _, record := range sink.Records() {
		if record.Message != startupSettleFailed {
			continue
		}
		reason, _ := record.ToMap()["reason"].(string)
		reasons = append(reasons, reason)
	}
	return reasons
}

// notRecordedReasons are the reasons of the lines logged for the uninstalls of the plugin whose erasure could not be recorded.
func notRecordedReasons(t *testing.T, sink *logtest.RecordingSink, pluginID string) []string {
	t.Helper()
	var reasons []string
	for _, record := range sink.Records() {
		if record.Message != credentialNotRecorded {
			continue
		}
		assert.Equal(t, logging.LevelWarn, record.Level)
		fields := record.ToMap()
		assert.Equal(t, pluginID, fields["pluginID"])
		reason, _ := fields["reason"].(string)
		reasons = append(reasons, reason)
	}
	return reasons
}

// killAt is a fault hook that ends the process at the step, as a crash does: nothing after it runs.
func killAt(target string) func(string) error {
	return func(step string) error {
		if step == target {
			panic(processKilled{})
		}
		return nil
	}
}

// failAt is a fault hook that fails the step.
func failAt(target string, failure error) func(string) error {
	return func(step string) error {
		if step == target {
			return failure
		}
		return nil
	}
}

// erasureFaults are the faults of the stores a host opens: the erase of some owners fails, or the process ends just
// before or just after the erase of one.
type erasureFaults struct {
	mu          sync.Mutex
	fail        map[string]error
	panicBefore string
	panicAfter  string
	erased      []string
	// onState is called when a store is asked what state it is in, which an uninstall does once it has found that the
	// store cannot be read, and before it records what it owes. It is set before the uninstalls begin.
	onState func()
}

func (f *erasureFaults) failing(owner string, failure error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail == nil {
		f.fail = map[string]error{}
	}
	if failure == nil {
		delete(f.fail, owner)
		return
	}
	f.fail[owner] = failure
}

func (f *erasureFaults) erasedOwners() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.erased...)
}

// faultyStore is a store with the faults in front of its erase.
type faultyStore struct {
	*credentialstore.Store
	faults *erasureFaults
}

func (s *faultyStore) EraseOwner(ctx context.Context, owner string) error {
	s.faults.mu.Lock()
	failure, before, after := s.faults.fail[owner], s.faults.panicBefore == owner, s.faults.panicAfter == owner
	s.faults.mu.Unlock()
	if before {
		panic(processKilled{})
	}
	if failure != nil {
		return failure
	}
	err := s.Store.EraseOwner(ctx, owner)
	if err == nil {
		s.faults.mu.Lock()
		s.faults.erased = append(s.faults.erased, owner)
		s.faults.mu.Unlock()
	}
	if after {
		panic(processKilled{})
	}
	return err
}

// State is the store's, after onState has been called.
func (s *faultyStore) State() credentialstore.State {
	if s.faults.onState != nil {
		s.faults.onState()
	}
	return s.Store.State()
}

// recordsOver is the records over a source of stores, with the list in the root, as NewCredentialRecords makes them.
func recordsOver(
	root *appstate.ScopedRoot, source func(context.Context) (recordStore, error), custody keycustody.Kind, logger logging.Logger,
) *CredentialRecords {
	return &CredentialRecords{
		storeFor: source, custody: custody, logger: logger,
		owed: owedList{root: root, fault: nil, unsynced: false},
	}
}

// unreadableRow is a way for the store to be unreadable, and the way back.
type unreadableRow struct {
	name string
	want credentialstore.State
	// damage makes the store unreadable. It returns the custody the host has while it is, and what puts it right, which
	// returns the custody the host has once it is.
	damage func(t *testing.T, f *credentialStoreFixture) (custody keycustody.Custody, restore func() keycustody.Custody)
}

func unreadableStoreRows() []unreadableRow {
	return []unreadableRow{
		{"there is no custody", credentialstore.LockedNoCustody,
			func(_ *testing.T, f *credentialStoreFixture) (keycustody.Custody, func() keycustody.Custody) {
				return keycustody.Unavailable{}, func() keycustody.Custody { return f.custody }
			}},
		{"the key is missing", credentialstore.LockedKeyMissing,
			func(t *testing.T, f *credentialStoreFixture) (keycustody.Custody, func() keycustody.Custody) {
				keys, err := filepath.Glob(filepath.Join(f.svc.Root(), developmentKeyPrefix+"*"))
				require.NoError(t, err)
				require.Len(t, keys, 1)
				key, err := os.ReadFile(keys[0])
				require.NoError(t, err)
				require.NoError(t, os.Remove(keys[0]))
				return f.custody, func() keycustody.Custody {
					require.NoError(t, os.WriteFile(keys[0], key, 0o600))
					return f.custody
				}
			}},
		{"the custody is of another kind", credentialstore.LockedKindMismatch,
			func(_ *testing.T, f *credentialStoreFixture) (keycustody.Custody, func() keycustody.Custody) {
				return otherKindCustody{Custody: f.custody}, func() keycustody.Custody { return f.custody }
			}},
		{"the file is damaged", credentialstore.LockedDamaged,
			func(t *testing.T, f *credentialStoreFixture) (keycustody.Custody, func() keycustody.Custody) {
				data := f.storeBytes(t)
				damaged := bytes.Clone(data)
				damaged[len(damaged)-1] ^= 0x01 // The last byte is the file's tag.
				path := filepath.Join(f.svc.Root(), credentialStoreFile)
				require.NoError(t, os.WriteFile(path, damaged, 0o600))
				return f.custody, func() keycustody.Custody {
					require.NoError(t, os.WriteFile(path, data, 0o600))
					return f.custody
				}
			}},
		{"the version is unsupported", credentialstore.LockedUnsupportedVersion,
			func(t *testing.T, f *credentialStoreFixture) (keycustody.Custody, func() keycustody.Custody) {
				data := f.storeBytes(t)
				changed := bytes.Clone(data)
				changed[len("OVCREDS\x00")+1] = unknownStoreVersion
				path := filepath.Join(f.svc.Root(), credentialStoreFile)
				require.NoError(t, os.WriteFile(path, changed, 0o600))
				return f.custody, func() keycustody.Custody {
					require.NoError(t, os.WriteFile(path, data, 0o600))
					return f.custody
				}
			}},
	}
}

// owedScenario is a host over a state root that held records of two plugins, with its records over stores that are
// opened anew for each attempt, as the application does for a store that cannot be used as it is, with the custody
// the host has now. Faults can be put in front of what the stores erase.
type owedScenario struct {
	f       *credentialStoreFixture
	custody keycustody.Custody
	restore func() keycustody.Custody
	faults  *erasureFaults
	records *CredentialRecords
}

// root is the state root as a path.
func (s *owedScenario) root() string { return s.f.svc.Root() }

// sourceOf opens the store anew for each attempt with the custody that the host has, and puts the faults in front of its
// erase.
func (s *owedScenario) sourceOf(custody func() keycustody.Custody) func(context.Context) (recordStore, error) {
	return func(ctx context.Context) (recordStore, error) {
		store, err := credentialstore.Open(ctx, s.f.svc.RootDir(), custody(), time.Now)
		if err != nil {
			return nil, err
		}
		return &faultyStore{Store: store, faults: s.faults}, nil
	}
}

// newReadyScenario installs the plugins, if there are any, and puts records of uninstalledPlugin and of keptPlugin in the
// store, which is readable. The host's records are registered with its manager.
func newReadyScenario(t *testing.T, plugins ...string) *owedScenario {
	t.Helper()
	f := newCredentialStoreFixtureFor(t, plugins...)
	f.put(t, uninstalledPlugin, "token-"+owedSentinel, "flux-secret-one")
	f.put(t, uninstalledPlugin, "second", "flux-secret-two")
	f.put(t, keptPlugin, "kept-token", "kept-secret")
	s := &owedScenario{f: f, custody: f.custody, restore: nil, faults: &erasureFaults{}, records: nil}
	s.records = recordsOver(f.pm.stateRoot, s.sourceOf(func() keycustody.Custody { return s.custody }), s.custody.Kind(), f.pm.logger)
	f.pm.AddUninstallObserver(s.records)
	return s
}

// newUnreadableStoreScenario is newReadyScenario with the store made unreadable in the way of the row.
func newUnreadableStoreScenario(t *testing.T, row unreadableRow, plugins ...string) *owedScenario {
	t.Helper()
	f := newCredentialStoreFixtureFor(t, plugins...)
	f.put(t, uninstalledPlugin, "token-"+owedSentinel, "flux-secret-one")
	f.put(t, uninstalledPlugin, "second", "flux-secret-two")
	f.put(t, keptPlugin, "kept-token", "kept-secret")
	return unreadableScenarioOver(t, f, row)
}

// unreadableScenarioOver makes the store of the fixture, with what the caller put in it, unreadable in the way of the row,
// and registers the host's records with its manager.
func unreadableScenarioOver(t *testing.T, f *credentialStoreFixture, row unreadableRow) *owedScenario {
	t.Helper()
	s := &owedScenario{f: f, custody: nil, restore: nil, faults: &erasureFaults{}, records: nil}
	s.custody, s.restore = row.damage(t, f)
	require.Equal(t, row.want, f.open(t, s.custody).State(), "precondition: the store is in the state of the row")
	s.records = recordsOver(f.pm.stateRoot, s.sourceOf(func() keycustody.Custody { return s.custody }), s.custody.Kind(), f.pm.logger)
	f.pm.AddUninstallObserver(s.records)
	return s
}

// newUnreadableScenario is newUnreadableStoreScenario with uninstalledPlugin installed, besides the plugins. Nothing is
// uninstalled.
func newUnreadableScenario(t *testing.T, row unreadableRow, plugins ...string) *owedScenario {
	t.Helper()
	return newUnreadableStoreScenario(t, row, append([]string{uninstalledPlugin}, plugins...)...)
}

// owe records the erasures as the uninstalls of the plugins do, without installing and uninstalling them.
func (s *owedScenario) owe(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		require.NoError(t, s.records.record(id))
	}
}

// uninstall uninstalls the plugin, which completes over the unreadable store, and checks what it left.
func (s *owedScenario) uninstall(t *testing.T, id string) {
	t.Helper()
	_, err := s.f.pm.UninstallPlugin(id)
	require.NoError(t, err, "the uninstall must not strand the plugin's ID")
	recovery, readErr := s.f.pm.readUninstallRecovery(id)
	require.NoError(t, readErr)
	assert.Nil(t, recovery, "the marker goes with the last step")
	assert.Contains(t, owedOnDisk(t, s.root()), id, "the erasure is on the list")
}

// start starts a new manager over the state root, with records over stores opened with the custody, and runs Initialize,
// which settles what is owed and finishes a pending uninstall. customize runs before Initialize.
func (s *owedScenario) start(
	t *testing.T, custody keycustody.Custody, customize func(pm *pluginManager, records *CredentialRecords),
) (*pluginManager, *CredentialRecords) {
	t.Helper()
	pm := newTestManager(t)
	pm.stateRoot, pm.pluginsRoot = s.f.pm.stateRoot, s.f.pm.pluginsRoot
	pm.pidTracker = NewPIDTracker(s.f.pm.stateRoot)
	pm.logger = s.f.pm.logger
	records := recordsOver(pm.stateRoot, s.sourceOf(func() keycustody.Custody { return custody }), custody.Kind(), pm.logger)
	pm.AddUninstallObserver(records)
	if customize != nil {
		customize(pm, records)
	}
	require.NoError(t, pm.Initialize(context.Background()))
	return pm, records
}

// loadProbe is a plugin with a backend that a start loads, and what the credential store held of an owner when it did.
type loadProbe struct {
	mu     sync.Mutex
	loaded bool
	held   []string
	err    error
}

func (p *loadProbe) seen() (bool, []string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.loaded, p.held, p.err
}

// installLoadProbe puts the plugin in the plugins directory, and has the manager look at the owner's records in the store
// at the moment the plugin loads.
func installLoadProbe(t *testing.T, pm *pluginManager, store *credentialstore.Store, owner string) *loadProbe {
	t.Helper()
	const id = "load-probe"
	installPluginFixtureAt(t, pm.pluginsRoot.ResolvePath(""), id, []string{"resource"}, false)
	bin := filepath.Join(pm.pluginsRoot.ResolvePath(id), "bin")
	require.NoError(t, os.MkdirAll(bin, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(bin, plugintypes.BinaryName()), []byte("probe"), 0o755))
	probe := &loadProbe{}
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		summaries, err := store.List(context.Background(), owner, "")
		probe.mu.Lock()
		probe.loaded, probe.err = true, err
		for _, summary := range summaries {
			probe.held = append(probe.held, summary.ID)
		}
		probe.mu.Unlock()
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
			Providers: map[string]any{"resource": "mock"},
		}), nil
	}
	return probe
}

// requirePrivateFile checks that the file is private to the user, where the platform has permission bits.
func requirePrivateFile(t *testing.T, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	require.NoError(t, err)
	require.True(t, info.Mode().IsRegular())
	if runtime.GOOS != "windows" {
		assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	}
}

// newcomerArchive packages a plugin that has nothing to do with any owed erasure.
func newcomerArchive(t *testing.T) string {
	t.Helper()
	return writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0o644, body: "id: newcomer\nversion: 1.0.0\ncapabilities: [ui]\n"},
		{name: "assets/entry.js", mode: 0o644, body: "bundle"},
	})
}

func TestTheListIsKeptInTheFileTheIsolationTestsPlant(t *testing.T) {
	// internal/instance and internal/devbaseline plant a file of this name in a state root to prove that it does not
	// travel to another profile. They cannot import this package, so a change of the name is made there too.
	assert.Equal(t, "credentials.owed", owedFile)
}

func TestAnUninstallOverAnUnreadableStoreIsErasedByTheNextStartBeforeAnyPluginLoads(t *testing.T) {
	for _, row := range unreadableStoreRows() {
		t.Run(row.name, func(t *testing.T) {
			s := newUnreadableScenario(t, row, keptPlugin)
			s.uninstall(t, uninstalledPlugin)
			requirePrivateFile(t, filepath.Join(s.root(), owedFile))
			assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()))
			assert.Equal(t, []string{string(row.want)}, leftBehindReasons(t, s.f.sink, uninstalledPlugin))
			assert.Equal(t, []string{credentialStoreFile}, filesHolding(t, s.root(), owedSentinel), "precondition: the records are in the store file")

			// The host stops and starts again with the store still unreadable: the list is as it was, and the
			// plugin stays uninstalled.
			pm, _ := s.start(t, s.custody, nil)
			_, getErr := pm.GetPlugin(uninstalledPlugin)
			require.Error(t, getErr)
			assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()), "an unreadable store leaves the list as it is")
			assert.Equal(t, []string{credentialStoreFile}, filesHolding(t, s.root(), owedSentinel))
			assert.Empty(t, startupSettleWarnings(s.f.sink), "a store that cannot be read is not what the start reports here")

			// The store can be read again. The start erases the records before the first plugin loads.
			custody := s.restore()
			store := s.f.open(t, custody)
			var probe *loadProbe
			pm, _ = s.start(t, custody, func(pm *pluginManager, _ *CredentialRecords) {
				probe = installLoadProbe(t, pm, store, uninstalledPlugin)
			})
			loaded, held, probeErr := probe.seen()
			require.True(t, loaded, "precondition: the probe plugin loaded")
			require.NoError(t, probeErr)
			assert.Empty(t, held, "the records were erased before the first plugin loaded")
			assert.Empty(t, owedOnDisk(t, s.root()), "and the plugin is off the list")
			assert.Empty(t, owedEntries(t, s.root()), "the list is gone with its last owner")
			assert.Empty(t, filesHolding(t, s.root(), owedSentinel), "no file under the state root holds a record of the plugin")
			assert.Equal(t, []string{"kept-token"}, recordIDs(t, store, keptPlugin))
			assert.Equal(t, "kept-secret", recordSecret(t, store, "kept-token"), "what another plugin owns is as it was")
			_, getErr = pm.GetPlugin(uninstalledPlugin)
			require.Error(t, getErr)
		})
	}
}

func TestAPluginInstalledAgainOverAnUnreadableStoreCannotReadWhatTheOldOneLeft(t *testing.T) {
	for _, row := range unreadableStoreRows() {
		t.Run(row.name, func(t *testing.T) {
			s := newUnreadableScenario(t, row, keptPlugin)
			s.uninstall(t, uninstalledPlugin)
			ctx := context.Background()

			_, err := s.f.pm.InstallPluginFromPath(uiArchive(t))
			require.NoError(t, err, "a store that cannot be read does not stop the install: the plugin can read nothing from it")
			assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()), "and the erasure stays owed")

			// At no point before the records are erased is the plugin given a view of them.
			for range 2 {
				view, viewErr := s.records.OwnerView(ctx, uninstalledPlugin)
				require.ErrorIs(t, viewErr, ErrErasureOwed)
				require.ErrorIs(t, viewErr, credentialstore.ErrLocked, "the cause that kept the erase is with the refusal")
				assert.Nil(t, view)
			}
			// The other plugin owes nothing: it is given its view, and the unreadable store answers it.
			kept, err := s.records.OwnerView(ctx, keptPlugin)
			require.NoError(t, err)
			_, err = kept.List(ctx, "")
			require.ErrorIs(t, err, credentialstore.ErrLocked)
			assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()))

			// The store can be read again, with no restart. The first access erases first.
			s.custody = s.restore()
			view, err := s.records.OwnerView(ctx, uninstalledPlugin)
			require.NoError(t, err)
			summaries, err := view.List(ctx, "")
			require.NoError(t, err)
			assert.Empty(t, summaries, "the plugin sees none of what its predecessor left")
			_, err = view.Get(ctx, "second")
			require.ErrorIs(t, err, credentialstore.ErrNotFound)
			assert.Empty(t, owedOnDisk(t, s.root()))
			assert.Empty(t, filesHolding(t, s.root(), owedSentinel))
			keptRecord, err := kept.Get(ctx, "kept-token")
			require.NoError(t, err)
			assert.Equal(t, "kept-secret", string(keptRecord.Secret()))
			keptRecord.Wipe()
		})
	}
}

func TestAnUninstallThatErasesOrFindsNothingToEraseOwesNothing(t *testing.T) {
	t.Run("a store with no file", func(t *testing.T) {
		f := newCredentialStoreFixture(t)
		f.observe(storeOf(f.store))
		require.Equal(t, credentialstore.Empty, f.store.State())

		_, err := f.pm.UninstallPlugin(uninstalledPlugin)

		require.NoError(t, err)
		assert.Empty(t, owedEntries(t, f.svc.Root()), "nothing was recorded, and no file was made")
		assert.Equal(t, []string{credentialLockFile}, credentialEntries(t, f.svc.Root()))
	})
	t.Run("a store whose erase succeeds", func(t *testing.T) {
		f := newCredentialStoreFixture(t)
		f.observe(storeOf(f.store))
		f.put(t, uninstalledPlugin, "flux-record", "flux-secret")

		_, err := f.pm.UninstallPlugin(uninstalledPlugin)

		require.NoError(t, err)
		assert.Empty(t, recordIDs(t, f.store, uninstalledPlugin))
		assert.Empty(t, owedEntries(t, f.svc.Root()))
	})
	t.Run("a store whose erase fails, and the uninstall is retried", func(t *testing.T) {
		f := newCredentialStoreFixture(t)
		failing := &failingEraser{Store: f.store, failures: []error{credentialstore.ErrIO}, calls: 0}
		f.pm.AddUninstallObserver(observerOver(failing, keycustody.KindDevelopmentFile, f.pm.logger))
		f.put(t, uninstalledPlugin, "flux-record", "flux-secret")

		info, err := f.pm.UninstallPlugin(uninstalledPlugin)

		requireEraseOwed(t, f.pm, uninstalledPlugin, info, err)
		assert.Empty(t, owedEntries(t, f.svc.Root()), "an erase that is retried is not an erase that is owed")
	})
	t.Run("a custody that did not answer is not one that is missing", func(t *testing.T) {
		f := newCredentialStoreFixture(t)
		f.put(t, uninstalledPlugin, "flux-record", "flux-secret")
		f.custody.fail(keycustody.ErrUnavailable)
		f.observe(func(ctx context.Context) (*credentialstore.Store, error) {
			return credentialstore.Open(ctx, f.svc.RootDir(), f.custody, time.Now)
		})

		info, err := f.pm.UninstallPlugin(uninstalledPlugin)

		requireEraseOwed(t, f.pm, uninstalledPlugin, info, err)
		assert.Empty(t, owedEntries(t, f.svc.Root()))
	})
}

func TestAnUninstallWhoseErasureCannotBeRecordedStaysIncompleteAndIsRetried(t *testing.T) {
	failure := errors.New("disk full at /private/state")
	for _, step := range []string{owedStepCreate, owedStepWrite, owedStepSync, owedStepRename, owedStepDirSync} {
		t.Run(step, func(t *testing.T) {
			s := newUnreadableScenario(t, unreadableStoreRows()[1])
			s.records.owed.fault = failAt(step, failure)

			info, err := s.f.pm.UninstallPlugin(uninstalledPlugin)

			requireEraseOwed(t, s.f.pm, uninstalledPlugin, info, err)
			require.ErrorIs(t, err, errOwedNotWritten, "completing would lose what is owed")
			assert.NotContains(t, fmt.Sprint(err, info.LastError), "disk full", "no cause text in an error or a plugin's last error")
			assert.Empty(t, leftBehindReasons(t, s.f.sink, uninstalledPlugin), "an uninstall that stays incomplete leaves nothing behind")
			assert.Equal(t, []string{"not-recorded"}, notRecordedReasons(t, s.f.sink, uninstalledPlugin), "and says why")
			if step != owedStepDirSync {
				assert.Empty(t, owedEntries(t, s.root()), "the list is as it was, and no half-written file is left")
			}

			s.records.owed.fault = nil
			_, err = s.f.pm.UninstallPlugin(uninstalledPlugin)

			require.NoError(t, err, "the retry records it, and completes")
			requireUninstallComplete(t, s.f.pm, uninstalledPlugin)
			assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()))
			assert.Equal(t, []string{owedFile}, owedEntries(t, s.root()))
		})
	}
}

// killAtNth is a fault hook that ends the process at the nth time the step is taken.
func killAtNth(target string, nth int) func(string) error {
	seen := 0
	return func(step string) error {
		if step == target {
			seen++
			if seen == nth {
				panic(processKilled{})
			}
		}
		return nil
	}
}

// The process can end at any step between the record of an erasure and the end of the uninstall that owes it. After the
// start that follows, the erasure is on the list, and the uninstall is complete.
func TestACrashWhileAnErasureIsRecordedLeavesItOwed(t *testing.T) {
	row := unreadableStoreRows()[1]
	kills := map[string]func(s *owedScenario){}
	for _, step := range []string{owedStepCreate, owedStepWrite, owedStepSync, owedStepRename, owedStepDirSync} {
		kills["in the record of it, at "+step] = func(s *owedScenario) { s.records.owed.fault = killAt(step) }
	}
	kills["after the record of it, before the uninstall completes"] = func(s *owedScenario) {
		s.f.pm.AddUninstallObserver(observerFunc(func(context.Context, string) error { panic(processKilled{}) }))
	}
	for name, kill := range kills {
		t.Run(name, func(t *testing.T) {
			s := newUnreadableScenario(t, row)
			kill(s)

			killed := runUntilKilled(func() { _, _ = s.f.pm.UninstallPlugin(uninstalledPlugin) })

			require.True(t, killed, "the uninstall must have reached the step")
			recovery, err := s.f.pm.readUninstallRecovery(uninstalledPlugin)
			require.NoError(t, err)
			require.NotNil(t, recovery, "the marker survives: it is what finishes the uninstall")

			pm, _ := s.start(t, s.custody, nil)

			requireUninstallComplete(t, pm, uninstalledPlugin)
			assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()), "the erasure is not lost")
			assert.Equal(t, []string{owedFile}, owedEntries(t, s.root()), "and what the crash left beside the list is gone")

			s.start(t, s.restore(), nil)

			assert.Empty(t, owedOnDisk(t, s.root()))
			assert.Empty(t, filesHolding(t, s.root(), owedSentinel))
		})
	}
	t.Run("after the uninstall completes", func(t *testing.T) {
		s := newUnreadableScenario(t, row)
		s.uninstall(t, uninstalledPlugin)

		s.start(t, s.custody, nil)

		assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()))
		s.start(t, s.restore(), nil)
		assert.Empty(t, owedOnDisk(t, s.root()))
		assert.Empty(t, filesHolding(t, s.root(), owedSentinel))
	})
}

// crashDuringStart runs the start of a host that settles two owed erasures, and ends the process where arm says. What was
// owed is then still owed, or is discharged: an owner that is off the list has its records erased. After the start that
// follows, the records of both plugins are gone and the list with them. Two plugins are owed, so that the settlement of the
// first rewrites the list and the settlement of the second removes it.
func crashDuringStart(t *testing.T, arm func(s *owedScenario, records *CredentialRecords)) {
	t.Helper()
	s := newUnreadableStoreScenario(t, unreadableStoreRows()[1])
	s.owe(t, uninstalledPlugin, keptPlugin)
	require.Equal(t, []string{uninstalledPlugin, keptPlugin}, owedOnDisk(t, s.root()))
	custody := s.restore()
	store := s.f.open(t, custody)

	killed := runUntilKilled(func() {
		s.start(t, custody, func(_ *pluginManager, records *CredentialRecords) { arm(s, records) })
	})
	require.True(t, killed, "the start must have reached the step")
	stillOwed := owedOnDisk(t, s.root())
	for _, owner := range []string{uninstalledPlugin, keptPlugin} {
		if !slices.Contains(stillOwed, owner) {
			assert.Empty(t, recordIDs(t, store, owner), "an owner that is off the list is discharged: its records are gone")
		}
	}

	s.faults.panicBefore, s.faults.panicAfter = "", ""
	s.start(t, custody, nil)

	assert.Empty(t, owedOnDisk(t, s.root()), "what was owed is erased, and off the list")
	assert.Empty(t, owedEntries(t, s.root()))
	assert.Empty(t, recordIDs(t, store, uninstalledPlugin))
	assert.Empty(t, recordIDs(t, store, keptPlugin))
	assert.Empty(t, filesHolding(t, s.root(), owedSentinel))
}

func TestACrashWhileTheStoreErasesWhatIsOwedLeavesItOwedOrDischarged(t *testing.T) {
	t.Run("before the store erases", func(t *testing.T) {
		crashDuringStart(t, func(s *owedScenario, _ *CredentialRecords) { s.faults.panicBefore = uninstalledPlugin })
	})
	t.Run("after the store erased, before the list is changed", func(t *testing.T) {
		crashDuringStart(t, func(s *owedScenario, _ *CredentialRecords) { s.faults.panicAfter = uninstalledPlugin })
	})
}

// crashesInTheChangeOfTheList runs crashDuringStart with the process ended at each of the steps, at the nth time it is taken.
func crashesInTheChangeOfTheList(t *testing.T, steps []struct {
	step string
	nth  int
}) {
	t.Helper()
	for _, at := range steps {
		t.Run(at.step+" "+strconv.Itoa(at.nth), func(t *testing.T) {
			crashDuringStart(t, func(_ *owedScenario, records *CredentialRecords) {
				records.owed.fault = killAtNth(at.step, at.nth)
			})
		})
	}
}

// The first owner settled leaves a list of the other, which is written anew.
func TestACrashWhileTheListIsRewrittenForWhatWasSettledLeavesItOwedOrDischarged(t *testing.T) {
	crashesInTheChangeOfTheList(t, []struct {
		step string
		nth  int
	}{{owedStepCreate, 1}, {owedStepWrite, 1}, {owedStepSync, 1}, {owedStepRename, 1}, {owedStepDirSync, 1}})
}

// The last owner settled leaves no list: the file is removed.
func TestACrashWhileTheListIsRemovedForWhatWasSettledLeavesItOwedOrDischarged(t *testing.T) {
	crashesInTheChangeOfTheList(t, []struct {
		step string
		nth  int
	}{{owedStepRemove, 1}, {owedStepDirSync, 2}})
}

func TestOneOwnerWhoseErasureFailsDoesNotHoldBackTheOthers(t *testing.T) {
	s := newUnreadableScenario(t, unreadableStoreRows()[1], keptPlugin)
	s.uninstall(t, uninstalledPlugin)
	s.uninstall(t, keptPlugin)
	custody := s.restore()
	store := s.f.open(t, custody)
	s.faults.failing(uninstalledPlugin, credentialstore.ErrIO)

	s.start(t, custody, nil)

	assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()), "the one that failed stays owed")
	assert.Equal(t, []string{keptPlugin}, s.faults.erasedOwners(), "the other was settled")
	assert.Empty(t, recordIDs(t, store, keptPlugin), "its records are gone")
	assert.Equal(t, []string{"second", "token-" + owedSentinel}, recordIDs(t, store, uninstalledPlugin), "and the failed one's are there")
	assert.Equal(t, []string{"settle-failed"}, startupSettleWarnings(s.f.sink))

	s.faults.failing(uninstalledPlugin, nil)
	s.start(t, custody, nil)

	assert.Empty(t, owedOnDisk(t, s.root()), "the next start settles it")
	assert.Empty(t, recordIDs(t, store, uninstalledPlugin))
}

func TestStartupSettlesNothingWhenItsBudgetIsSpent(t *testing.T) {
	s := newUnreadableScenario(t, unreadableStoreRows()[1])
	s.uninstall(t, uninstalledPlugin)
	custody := s.restore()
	store := s.f.open(t, custody)

	s.start(t, custody, func(pm *pluginManager, _ *CredentialRecords) { pm.startupEraseBudget = -time.Second })

	assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()), "what the budget did not reach stays owed")
	assert.Equal(t, []string{"second", "token-" + owedSentinel}, recordIDs(t, store, uninstalledPlugin))
	assert.Equal(t, []string{"settle-failed"}, startupSettleWarnings(s.f.sink))

	s.start(t, custody, nil)

	assert.Empty(t, owedOnDisk(t, s.root()), "the next start has its whole budget")
	assert.Empty(t, recordIDs(t, store, uninstalledPlugin))
}

// A store that a person reset by hand has no records: what was owed to it is nothing, and the plugin may write again.
func TestAStoreThatWasResetByHandOwesNothing(t *testing.T) {
	s := newUnreadableScenario(t, unreadableStoreRows()[3])
	s.uninstall(t, uninstalledPlugin)
	for _, name := range credentialEntries(t, s.root()) {
		if name != credentialLockFile {
			require.NoError(t, os.Remove(filepath.Join(s.root(), name)))
		}
	}
	ctx := context.Background()

	view, err := s.records.OwnerView(ctx, uninstalledPlugin)

	require.NoError(t, err, "there is no record to inherit")
	assert.Empty(t, owedOnDisk(t, s.root()))
	require.NoError(t, view.Put(ctx, credentialstore.Record{ID: "fresh", Kind: credentialstore.KindCredential}.WithSecret([]byte("fresh-secret"))))
	assert.Equal(t, []string{"fresh"}, recordIDs(t, s.f.open(t, s.f.custody), uninstalledPlugin))
}

func TestInstallingAPluginThatIsOwedAnErasureSettlesItFirst(t *testing.T) {
	newScenario := func(t *testing.T) *owedScenario {
		s := newUnreadableScenario(t, unreadableStoreRows()[1], keptPlugin)
		s.uninstall(t, uninstalledPlugin)
		s.custody = s.restore()
		return s
	}
	t.Run("in a store that can be read", func(t *testing.T) {
		s := newScenario(t)
		store := s.f.open(t, s.custody)

		_, err := s.f.pm.InstallPluginFromPath(uiArchive(t))

		require.NoError(t, err)
		assert.Equal(t, []string{uninstalledPlugin}, s.faults.erasedOwners())
		assert.Empty(t, recordIDs(t, store, uninstalledPlugin), "the plugin starts with none of what its predecessor left")
		assert.Empty(t, owedOnDisk(t, s.root()))
		listed, getErr := s.f.pm.GetPlugin(uninstalledPlugin)
		require.NoError(t, getErr)
		assert.Equal(t, "Running", listed.Phase)
	})
	t.Run("in a store that can be read, whose erase fails", func(t *testing.T) {
		s := newScenario(t)
		store := s.f.open(t, s.custody)
		s.faults.failing(uninstalledPlugin, credentialstore.ErrIO)

		_, err := s.f.pm.InstallPluginFromPath(uiArchive(t))

		var appErr *apperror.AppError
		require.ErrorAs(t, err, &appErr)
		require.ErrorIs(t, err, credentialstore.ErrIO)
		assert.Equal(t, "Stored credentials of the plugin could not be erased", appErr.Title)
		assert.Equal(t, uninstalledPlugin, appErr.Instance)
		_, getErr := s.f.pm.GetPlugin(uninstalledPlugin)
		require.Error(t, getErr, "the plugin was not installed: it would own what its predecessor left")
		assert.NoDirExists(t, s.f.pm.pluginsRoot.ResolvePath(uninstalledPlugin))
		assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()))
		assert.Equal(t, []string{"second", "token-" + owedSentinel}, recordIDs(t, store, uninstalledPlugin))

		s.faults.failing(uninstalledPlugin, nil)
		_, err = s.f.pm.InstallPluginFromPath(uiArchive(t))

		require.NoError(t, err, "the install is retried")
		assert.Empty(t, owedOnDisk(t, s.root()))
		assert.Empty(t, recordIDs(t, store, uninstalledPlugin))
	})
	t.Run("a source linked in development", func(t *testing.T) {
		s := newScenario(t)
		s.f.pm.devServerMgr = &transactionDevServers{}
		store := s.f.open(t, s.custody)
		s.faults.failing(uninstalledPlugin, credentialstore.ErrIO)

		_, err := s.f.pm.InstallDevPluginFromPath(devSourceFixture(t, uiOnlyYaml))

		require.ErrorIs(t, err, credentialstore.ErrIO)
		var appErr *apperror.AppError
		require.ErrorAs(t, err, &appErr)
		assert.Equal(t, uninstalledPlugin, appErr.Instance)
		_, getErr := s.f.pm.GetPlugin(uninstalledPlugin)
		require.Error(t, getErr, "the plugin was not linked: it would own what its predecessor left")
		assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()))

		s.faults.failing(uninstalledPlugin, nil)
		_, err = s.f.pm.InstallDevPluginFromPath(devSourceFixture(t, uiOnlyYaml))

		require.NoError(t, err)
		assert.Empty(t, recordIDs(t, store, uninstalledPlugin))
		assert.Empty(t, owedOnDisk(t, s.root()))
	})
	t.Run("a plugin that is not owed one is installed without a look at the store", func(t *testing.T) {
		s := newScenario(t)

		_, err := s.f.pm.InstallPluginFromPath(newcomerArchive(t))

		require.NoError(t, err)
		assert.Empty(t, s.faults.erasedOwners())
		assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()), "what another plugin is owed is not touched")
	})
}

// A view that a plugin held before it was uninstalled does not get around the list: it settles what is owed before it
// reads, like the one obtained afterwards.
func TestAViewHeldAcrossAnUninstallSettlesBeforeItReads(t *testing.T) {
	s := newReadyScenario(t, uninstalledPlugin)
	ctx := context.Background()
	view, err := s.records.OwnerView(ctx, uninstalledPlugin)
	require.NoError(t, err)
	require.NoError(t, view.Put(ctx, credentialstore.Record{ID: "late", Kind: credentialstore.KindCredential}.WithSecret([]byte("late-secret"))))
	s.custody, s.restore = unreadableStoreRows()[1].damage(t, s.f)
	_, err = s.f.pm.UninstallPlugin(uninstalledPlugin)
	require.NoError(t, err)
	require.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()))
	_, err = s.f.pm.InstallPluginFromPath(uiArchive(t))
	require.NoError(t, err)

	_, err = view.Get(ctx, "late")
	require.ErrorIs(t, err, ErrErasureOwed, "the plugin is owed an erasure, and the store cannot be read")

	s.custody = s.restore()
	_, err = view.Get(ctx, "late")

	require.ErrorIs(t, err, credentialstore.ErrNotFound, "the view erased what the old installation left, and found nothing")
	assert.Empty(t, owedOnDisk(t, s.root()))
	assert.Empty(t, recordIDs(t, s.f.open(t, s.custody), uninstalledPlugin))
}

// Two uses of the view of one owner at once settle once: the one that comes second does not erase what the first wrote.
func TestTwoAccessesOfAnOwnerThatIsOwedAnErasureSettleItOnce(t *testing.T) {
	s := newUnreadableScenario(t, unreadableStoreRows()[1])
	s.uninstall(t, uninstalledPlugin)
	s.custody = s.restore()
	const writers = 8
	ctx := context.Background()
	failures := make(chan error, writers)
	var wg sync.WaitGroup

	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			view, err := s.records.OwnerView(ctx, uninstalledPlugin)
			if err == nil {
				record := credentialstore.Record{ID: "new-" + strconv.Itoa(i), Kind: credentialstore.KindCredential}
				err = view.Put(ctx, record.WithSecret([]byte("secret")))
			}
			failures <- err
		}()
	}
	wg.Wait()
	close(failures)

	for err := range failures {
		require.NoError(t, err)
	}
	var want []string
	for i := range writers {
		want = append(want, "new-"+strconv.Itoa(i))
	}
	assert.ElementsMatch(t, want, recordIDs(t, s.f.open(t, s.custody), uninstalledPlugin), "every write is there, and none of the old records")
	assert.Equal(t, []string{uninstalledPlugin}, s.faults.erasedOwners(), "the erase happened once")
}

func TestAnOwnersViewIsTheOwnersAlone(t *testing.T) {
	s := newReadyScenario(t)
	ctx := context.Background()
	flux, err := s.records.OwnerView(ctx, uninstalledPlugin)
	require.NoError(t, err)
	other, err := s.records.OwnerView(ctx, keptPlugin)
	require.NoError(t, err)

	forged := credentialstore.Record{ID: "forged", Owner: keptPlugin, Kind: credentialstore.KindCredential}
	require.NoError(t, flux.Put(ctx, forged.WithSecret([]byte("forged-secret"))))

	assert.Equal(t, []string{"forged", "second", "token-" + owedSentinel}, recordIDs(t, s.f.open(t, s.custody), uninstalledPlugin),
		"a record is the view's owner's, whatever owner it names")
	assert.Equal(t, []string{"kept-token"}, recordIDs(t, s.f.open(t, s.custody), keptPlugin))
	summaries, err := flux.List(ctx, "")
	require.NoError(t, err)
	assert.Len(t, summaries, 3)
	record, err := other.Get(ctx, "kept-token")
	require.NoError(t, err)
	assert.Equal(t, "kept-secret", string(record.Secret()))
	record.Wipe()
	taken, err := flux.Get(ctx, "kept-token")
	require.ErrorIs(t, err, credentialstore.ErrNotFound, "another owner's record is not found")
	assert.Nil(t, taken.Secret())

	view, err := s.records.OwnerView(ctx, "")
	require.ErrorIs(t, err, credentialstore.ErrInvalid, "an empty owner is every owner to the store's List")
	assert.Nil(t, view)
}

// The owner of the host's credentials (credentialstore.HostOwner) is no plugin's: no view is made for it, and a view of a plugin reaches none of the
// records that it owns, which the store holds all the same.
func TestTheDoorRefusesTheOwnerThatIsTheHostsAndNoViewOfAPluginReachesWhatTheHostOwns(t *testing.T) {
	s := newReadyScenario(t)
	require.Error(t, sdkstate.ValidateComponent(credentialstore.HostOwner), "no plugin is installed under the host's owner: a trailing dot is not an ID")
	ctx := context.Background()
	hostRecord := credentialstore.Record{ID: "host-credential", Owner: credentialstore.HostOwner, Kind: credentialstore.KindCredential}
	require.NoError(t, s.f.open(t, s.custody).Put(ctx, hostRecord.WithSecret([]byte("host-secret"))))

	view, err := s.records.OwnerView(ctx, credentialstore.HostOwner)

	require.ErrorIs(t, err, credentialstore.ErrInvalid, "no plugin acts as the host, whatever an ID can be")
	assert.Nil(t, view)
	flux, err := s.records.OwnerView(ctx, uninstalledPlugin)
	require.NoError(t, err)
	taken, err := flux.Get(ctx, "host-credential")
	require.ErrorIs(t, err, credentialstore.ErrNotFound, "a plugin does not find what the host owns")
	assert.Nil(t, taken.Secret())
	listed, err := flux.List(ctx, credentialstore.KindCredential)
	require.NoError(t, err)
	for _, summary := range listed {
		assert.NotEqual(t, "host-credential", summary.ID, "nor list it")
	}
	require.ErrorIs(t, flux.Delete(ctx, "host-credential"), credentialstore.ErrNotFound, "nor delete it")
	assert.Equal(t, []string{"host-credential"}, recordIDs(t, s.f.open(t, s.custody), credentialstore.HostOwner), "and it is still there")
}

// owedDamage is a way for the list to be unreadable: plant puts it at the name of the list.
type owedDamage struct {
	name  string
	plant func(t *testing.T, path string)
}

// listDamages are the ways the list can be unreadable on any file system, as what is put at its name: every content of
// damagedLists, and what is not a file. The pipe and the file that others can read are in credential_owed_fifo_unix_test.go.
func listDamages() []owedDamage {
	damages := make([]owedDamage, 0, len(damagedLists())+4)
	for _, damaged := range damagedLists() {
		damages = append(damages, owedDamage{damaged.name, func(t *testing.T, path string) {
			require.NoError(t, os.WriteFile(path, damaged.data, 0o600))
		}})
	}
	return append(damages,
		owedDamage{"a directory", func(t *testing.T, path string) { require.NoError(t, os.Mkdir(path, 0o700)) }},
		owedDamage{"a directory with a file in it", func(t *testing.T, path string) {
			require.NoError(t, os.Mkdir(path, 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(path, "flux"), canonicalOwed("flux"), 0o600))
		}},
		owedDamage{"a link to a list", func(t *testing.T, path string) {
			target := path + ".target"
			require.NoError(t, os.WriteFile(target, canonicalOwed("flux"), 0o600))
			if err := os.Symlink(target, path); err != nil {
				t.Skipf("no link can be made here: %v", err)
			}
		}},
		owedDamage{"a link to nothing", func(t *testing.T, path string) {
			if err := os.Symlink(path+".nowhere", path); err != nil {
				t.Skipf("no link can be made here: %v", err)
			}
		}},
	)
}

// damageNamed is the damage of the list with the name.
func damageNamed(t *testing.T, name string) owedDamage {
	t.Helper()
	for _, damage := range listDamages() {
		if damage.name == name {
			return damage
		}
	}
	t.Fatalf("no damage of the list is named %q", name)
	return owedDamage{name: "", plant: nil}
}

// listState is what the name of the list holds, for a comparison: its bytes, or what else it is.
func listState(t *testing.T, path string) string {
	t.Helper()
	info, err := os.Lstat(path)
	require.NoError(t, err)
	switch {
	case info.Mode().IsRegular():
		data, readErr := os.ReadFile(path)
		require.NoError(t, readErr)
		return "file " + string(data)
	case info.IsDir():
		return "directory"
	default:
		return info.Mode().String()
	}
}

// A list that is not readable says nothing of what is owed, and nothing is not what it says: no owner's records can be
// read or written, and the file is left as it is for a person to look at. Each shape is planted in one host, tried, and
// taken away again.
func TestAListThatCannotBeReadRefusesEveryOwner(t *testing.T) {
	s := newReadyScenario(t)
	path := filepath.Join(s.root(), owedFile)
	ctx := context.Background()
	for _, damage := range listDamages() {
		t.Run(damage.name, func(t *testing.T) {
			t.Cleanup(func() {
				require.NoError(t, os.RemoveAll(path))
				require.NoError(t, os.RemoveAll(path+".target"))
			})
			damage.plant(t, path)
			before := listState(t, path)

			// Nobody is given a view, an owner who is not on the list included.
			for _, owner := range []string{uninstalledPlugin, keptPlugin, "never-heard-of"} {
				view, err := s.records.OwnerView(ctx, owner)
				require.ErrorIs(t, err, ErrOwedListUnreadable, owner)
				assert.Nil(t, view)
			}

			assert.Equal(t, before, listState(t, path), "the list was not replaced, removed or repaired")

			// A person who removes it has said that nothing is owed.
			require.NoError(t, os.RemoveAll(path))
			view, err := s.records.OwnerView(ctx, uninstalledPlugin)
			require.NoError(t, err)
			assert.NotNil(t, view)
		})
	}
	assert.Equal(t, []string{"second", "token-" + owedSentinel}, recordIDs(t, s.f.open(t, s.custody), uninstalledPlugin), "nothing was erased")
}

// Nothing of the host replaces, repairs or removes a list that is not readable: not a start, which says why it settles
// nothing, not an install, which can go on because no plugin can read anything, and not an uninstall, which cannot record
// what it owes and so does not complete. A bit turned inside an ID is the damage that would owe another ID.
func TestAListThatCannotBeReadIsNeverReplacedByAStartAnInstallOrAnUninstall(t *testing.T) {
	for _, name := range []string{"garbage", "a directory", "a bit turned inside an owner"} {
		damage := damageNamed(t, name)
		t.Run(name, func(t *testing.T) {
			t.Run("in a store that can be read", func(t *testing.T) {
				s := newReadyScenario(t, uninstalledPlugin, keptPlugin)
				path := filepath.Join(s.root(), owedFile)
				damage.plant(t, path)
				before := listState(t, path)

				pm, _ := s.start(t, s.custody, nil)

				assert.Equal(t, []string{"list-unreadable"}, startupSettleWarnings(s.f.sink))
				assert.Equal(t, []string{"second", "token-" + owedSentinel}, recordIDs(t, s.f.open(t, s.custody), uninstalledPlugin), "nothing was erased")
				_, err := pm.InstallPluginFromPath(newcomerArchive(t))
				require.NoError(t, err)
				assert.Equal(t, before, listState(t, path), "the list was not replaced, removed or repaired")
			})
			t.Run("an uninstall that owes an erasure does not complete", func(t *testing.T) {
				s := newUnreadableScenario(t, unreadableStoreRows()[1])
				path := filepath.Join(s.root(), owedFile)
				damage.plant(t, path)
				before := listState(t, path)

				info, err := s.f.pm.UninstallPlugin(uninstalledPlugin)

				requireEraseOwed(t, s.f.pm, uninstalledPlugin, info, err)
				require.ErrorIs(t, err, ErrOwedListUnreadable)
				assert.Equal(t, before, listState(t, path), "the list was not replaced, removed or repaired")
				assert.Empty(t, leftBehindReasons(t, s.f.sink, uninstalledPlugin))
				assert.Equal(t, []string{"list-unreadable"}, notRecordedReasons(t, s.f.sink, uninstalledPlugin), "and says why")

				require.NoError(t, os.RemoveAll(path))
				_, err = s.f.pm.UninstallPlugin(uninstalledPlugin)

				require.NoError(t, err, "once a person has removed it, the retry records the erasure")
				assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()))
			})
		})
	}
}

// The door settles the owner it is asked for. An owner that is owed as well stays owed, and what it owns is not touched.
func TestTheDoorSettlesTheOwnerItIsAskedForAndNoOther(t *testing.T) {
	s := newReadyScenario(t)
	require.NoError(t, os.WriteFile(filepath.Join(s.root(), owedFile), canonicalOwed(keptPlugin, uninstalledPlugin), 0o600))

	view, err := s.records.OwnerView(context.Background(), uninstalledPlugin)

	require.NoError(t, err)
	assert.NotNil(t, view)
	assert.Equal(t, []string{uninstalledPlugin}, s.faults.erasedOwners())
	assert.Equal(t, []string{keptPlugin}, owedOnDisk(t, s.root()), "the owner that was settled is off, the other is still owed")
	assert.Equal(t, []string{"kept-token"}, recordIDs(t, s.f.open(t, s.custody), keptPlugin), "and nothing of its records was erased")
}

// An ID that is recorded again, because the first record was not the end of its uninstall, is on the list once. And finding
// it there is not the end of the record either: the process that wrote the list may have died between the rename and the
// flush of the directory, and what is not known to be on the disk is not a record. A new holder of the list, as a restarted
// host is, has no memory of the flush that was not made.
func TestAnIDRecordedTwiceIsOnTheListOnceAndIsFlushedBeforeTheSecondRecordAnswers(t *testing.T) {
	s := newReadyScenario(t)
	require.NoError(t, s.records.record(uninstalledPlugin))
	require.NoError(t, s.records.record(uninstalledPlugin))
	assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()))

	restarted := recordsOver(s.f.pm.stateRoot, nil, s.custody.Kind(), s.f.pm.logger)
	restarted.owed.fault = failAt(owedStepDirSync, errors.New("the directory cannot be flushed"))
	err := restarted.record(uninstalledPlugin)

	require.ErrorIs(t, err, errOwedNotWritten, "a list that is not known to be on the disk is not a record")
	assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, s.root()), "and the list is as it was")
	restarted.owed.fault = nil
	require.NoError(t, restarted.record(uninstalledPlugin))
}

// A change of the list is done when the directory is flushed. Where the flush that follows the removal of an owner failed,
// the removal may not be on the disk, and a plugin that wrote after it could lose what it wrote to a power loss that brings
// the owner back. So nothing is granted to the owner until the flush has been made. The list is removed with its last owner,
// and rewritten for any other, which are two ways to change it.
func TestAnOwnerIsGrantedNothingUntilItsRemovalFromTheListIsOnTheDisk(t *testing.T) {
	for name, others := range map[string][]string{"the last owner": nil, "one of two": {keptPlugin}} {
		t.Run(name, func(t *testing.T) {
			s := newUnreadableScenario(t, unreadableStoreRows()[1], others...)
			s.uninstall(t, uninstalledPlugin)
			for _, other := range others {
				s.uninstall(t, other)
			}
			s.custody = s.restore()
			ctx := context.Background()
			s.records.owed.fault = failAt(owedStepDirSync, errors.New("the directory cannot be flushed"))

			for range 2 {
				view, err := s.records.OwnerView(ctx, uninstalledPlugin)
				require.Error(t, err)
				assert.Nil(t, view)
			}
			assert.NotContains(t, owedOnDisk(t, s.root()), uninstalledPlugin, "precondition: the owner is off the list as the file system has it")
			assert.Equal(t, []string{uninstalledPlugin}, s.faults.erasedOwners(), "the records were erased")

			s.records.owed.fault = nil
			view, err := s.records.OwnerView(ctx, uninstalledPlugin)

			require.NoError(t, err)
			assert.NotNil(t, view)
		})
	}
}

func TestAFullListStopsAnUninstallThatWouldAddToItAndNoOther(t *testing.T) {
	s := newUnreadableScenario(t, unreadableStoreRows()[1])
	owners := make([]string, maxOwed)
	for i := range owners {
		owners[i] = "p" + strconv.Itoa(i)
	}
	owners[0] = uninstalledPlugin
	data := canonicalOwed(owners...)
	require.NoError(t, os.WriteFile(filepath.Join(s.root(), owedFile), data, 0o600))
	require.Greater(t, len(data), len(owners), "precondition: the list is a real one")
	var err error

	_, err = s.f.pm.UninstallPlugin(uninstalledPlugin)

	require.NoError(t, err, "an owner that is on a full list is on it")
	_, err = s.f.pm.InstallPluginFromPath(newcomerArchive(t))
	require.NoError(t, err)
	info, err := s.f.pm.UninstallPlugin("newcomer")
	requireEraseOwed(t, s.f.pm, "newcomer", info, err)
	require.ErrorIs(t, err, errOwedNotWritten, "a list that cannot take another owner does not complete the uninstall that would add one")
}

const (
	owedKillChildDirectory = "OMNIVIEW_TEST_OWED_KILL_DIRECTORY"
	owedKillChildStep      = "OMNIVIEW_TEST_OWED_KILL_STEP"
	owedKillChildExitCode  = 87
	owedKillKeyBackup      = "key.backup"
)

// ownedHostOver is a manager over a state service, with the credential store of its development custody, as a host start
// makes them: the custody is the development one of the instance whose state root the service has.
func ownedHostOver(t *testing.T, svc *appstate.Service) (*pluginManager, keycustody.Custody) {
	t.Helper()
	marker, err := keycustody.DevelopmentFrom(devcontract.InstanceDescriptor{
		WorkspaceID: credentialTestWorkspace, InstanceID: credentialTestWorkspace, Kind: "development", Channel: "local", StateRoot: svc.Root(),
	})
	require.NoError(t, err)
	custody, err := keycustody.NewDevelopmentFile(svc.RootDir(), marker)
	require.NoError(t, err)
	pm := newTestManager(t)
	pm.stateRoot, pm.pluginsRoot = svc.RootDir(), svc.Plugins()
	pm.pidTracker = NewPIDTracker(svc.RootDir())
	pm.SetPluginStateReleaser(svc.ReleasePluginRoots)
	return pm, custody
}

// ownedRecordsOver puts the credential records, over stores opened anew for each attempt, into the manager.
func ownedRecordsOver(pm *pluginManager, svc *appstate.Service, custody keycustody.Custody) *CredentialRecords {
	records := NewCredentialRecords(svc.RootDir(), func(ctx context.Context) (*credentialstore.Store, error) {
		return credentialstore.Open(ctx, svc.RootDir(), custody, time.Now)
	}, custody.Kind(), pm.logger)
	pm.AddUninstallObserver(records)
	return records
}

// TestAnUninstallKilledProcessWhileItsErasureIsRecordedIsCompletedByTheNextStart kills a real process: a child process of this
// test binary uninstalls a plugin over a store whose key is gone, and exits the moment the record of the erasure reaches a
// step, with no deferred function and no cleanup. This process then starts over what it left, as the next start of the host
// does: nothing of what is owed is lost, and the start that finds the key again erases it.
func TestAnUninstallKilledProcessWhileItsErasureIsRecordedIsCompletedByTheNextStart(t *testing.T) {
	for _, step := range []string{owedStepRename, owedStepDirSync} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			child := exec.Command(os.Args[0], "-test.run=^TestOwedKillHelperProcess$", "-test.count=1")
			child.Env = append(os.Environ(), owedKillChildDirectory+"="+dir, owedKillChildStep+"="+step)
			output, err := child.CombinedOutput()
			var exitErr *exec.ExitError
			require.ErrorAs(t, err, &exitErr, "the child must have been killed, not finished: %s", output)
			require.Equal(t, owedKillChildExitCode, exitErr.ExitCode(), "the child must have been killed at the step: %s", output)

			svc, err := appstate.New(appstate.WithRoot(filepath.Join(dir, "state")), appstate.WithFlock(false))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, svc.Close()) })
			pm, custody := ownedHostOver(t, svc)
			ownedRecordsOver(pm, svc, custody)
			recovery, err := pm.readUninstallRecovery(uninstalledPlugin)
			require.NoError(t, err)
			require.NotNil(t, recovery, "the marker survived the kill: it is what finishes the uninstall")

			require.NoError(t, pm.Initialize(context.Background()))

			_, getErr := pm.GetPlugin(uninstalledPlugin)
			require.Error(t, getErr, "the start finished the uninstall")
			assert.Equal(t, []string{uninstalledPlugin}, owedOnDisk(t, svc.Root()), "and what is owed is on the list")
			assert.Equal(t, []string{owedFile}, owedEntries(t, svc.Root()))

			key, err := os.ReadFile(filepath.Join(dir, owedKillKeyBackup))
			require.NoError(t, err)
			name, err := os.ReadFile(filepath.Join(dir, "key-name"))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(svc.Root(), string(name)), key, 0o600))
			next, _ := ownedHostOver(t, svc)
			ownedRecordsOver(next, svc, custody)
			require.NoError(t, next.Initialize(context.Background()))

			assert.Empty(t, owedOnDisk(t, svc.Root()), "the start that has the key erases what was owed")
			assert.Empty(t, filesHolding(t, svc.Root(), owedSentinel))
		})
	}
}

// TestOwedKillHelperProcess is the child of the test above. It does nothing in a normal run.
func TestOwedKillHelperProcess(t *testing.T) {
	dir, step := os.Getenv(owedKillChildDirectory), os.Getenv(owedKillChildStep)
	if dir == "" {
		t.Skip("helper process of TestAnUninstallKilledProcessWhileItsErasureIsRecordedIsCompletedByTheNextStart")
	}
	svc, err := appstate.New(appstate.WithRoot(filepath.Join(dir, "state")), appstate.WithFlock(false))
	require.NoError(t, err)
	pm, custody := ownedHostOver(t, svc)
	store, err := credentialstore.Open(context.Background(), svc.RootDir(), custody, time.Now)
	require.NoError(t, err)
	record := credentialstore.Record{ID: "token-" + owedSentinel, Owner: uninstalledPlugin, Kind: credentialstore.KindCredential}
	require.NoError(t, store.Put(context.Background(), record.WithSecret([]byte("flux-secret"))))
	installLoadedUIPluginAs(t, pm, uninstalledPlugin)
	// The key goes, and is kept where the parent puts it back from.
	keys, err := filepath.Glob(filepath.Join(svc.Root(), developmentKeyPrefix+"*"))
	require.NoError(t, err)
	require.Len(t, keys, 1)
	key, err := os.ReadFile(keys[0])
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, owedKillKeyBackup), key, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "key-name"), []byte(filepath.Base(keys[0])), 0o600))
	require.NoError(t, os.Remove(keys[0]))
	records := ownedRecordsOver(pm, svc, custody)
	records.owed.fault = func(taken string) error {
		if taken == step {
			os.Exit(owedKillChildExitCode)
		}
		return nil
	}

	_, _ = pm.UninstallPlugin(uninstalledPlugin)

	t.Fatal("the process was not killed at the step")
}
