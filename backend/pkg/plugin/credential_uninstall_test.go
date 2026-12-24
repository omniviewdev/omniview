package plugin

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/keycustody"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// An uninstall erases the plugin's records from the credential store, through the observer the application
// registers with the manager. These tests run the real uninstall over a real store in a real state root, opened with
// the development custody the way a development host opens it, and pin what the uninstall does in each state the
// store can be in.

const (
	// The names credentialstore and keycustody give the files they make in the state root.
	credentialStoreFile  = "credentials.store"
	credentialLockFile   = "credentials.store.lock"
	developmentKeyPrefix = "devkey-"

	credentialTestWorkspace = "9d799eef-e491-493f-942a-54ac906ca34e"
	// uninstalledPlugin is the plugin the fixture installs, and the one the tests uninstall.
	uninstalledPlugin = "flux"
	// keptPlugin owns records of its own, which an uninstall of another plugin leaves alone.
	keptPlugin = "other"
)

// attemptKey marks a context as the one of a particular attempt.
type attemptKey struct{}

// observerFunc is an uninstall observer that is a function.
type observerFunc func(ctx context.Context, pluginID string) error

func (f observerFunc) OnPluginUninstalled(ctx context.Context, pluginID string) error {
	return f(ctx, pluginID)
}

// flakyCustody is a custody that a test makes fail: while it has an error, Open answers it, as the custody of a
// keystore that is locked or cannot be reached does.
type flakyCustody struct {
	keycustody.Custody
	mu  sync.Mutex
	err error
}

func (c *flakyCustody) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.err = err
}

func (c *flakyCustody) Open(ctx context.Context, scope keycustody.KeyID) (keycustody.Key, error) {
	c.mu.Lock()
	err := c.err
	c.mu.Unlock()
	if err != nil {
		return keycustody.Key{}, err
	}
	return c.Custody.Open(ctx, scope)
}

// otherKindCustody is a custody of another kind than the one that keyed the store file.
type otherKindCustody struct {
	keycustody.Custody
}

func (otherKindCustody) Kind() keycustody.Kind { return "macos-keychain" }

// failingEraser answers its failures, in turn, instead of erasing, and then lets the store erase.
type failingEraser struct {
	*credentialstore.Store
	failures []error
	calls    int
}

func (e *failingEraser) EraseOwner(ctx context.Context, owner string) error {
	e.calls++
	if len(e.failures) > 0 {
		failure := e.failures[0]
		e.failures = e.failures[1:]
		return failure
	}
	return e.Store.EraseOwner(ctx, owner)
}

// observerOver is the records of a store that is not a *credentialstore.Store.
func observerOver(eraser recordStore, custody keycustody.Kind, logger logging.Logger) *CredentialRecords {
	return &CredentialRecords{
		storeFor: func(context.Context) (recordStore, error) { return eraser, nil },
		custody:  custody,
		logger:   logger,
	}
}

// storeOf is the source of an observer that holds a store: always this one.
func storeOf(store *credentialstore.Store) func(context.Context) (*credentialstore.Store, error) {
	return func(context.Context) (*credentialstore.Store, error) { return store, nil }
}

// credentialStoreFixture is a manager with plugins installed, over a state root that holds a real credential store.
type credentialStoreFixture struct {
	pm      *pluginManager
	svc     *appstate.Service
	custody *flakyCustody
	store   *credentialstore.Store
	sink    *logtest.RecordingSink
}

func newCredentialStoreFixture(t *testing.T) *credentialStoreFixture {
	t.Helper()
	return newCredentialStoreFixtureFor(t, uninstalledPlugin)
}

// newCredentialStoreFixtureFor is a fixture whose manager has the plugins installed and loaded.
func newCredentialStoreFixtureFor(t *testing.T, pluginIDs ...string) *credentialStoreFixture {
	t.Helper()
	pm, svc := newTestManagerWithState(t)
	marker, err := keycustody.DevelopmentFrom(devcontract.InstanceDescriptor{
		WorkspaceID: credentialTestWorkspace, InstanceID: credentialTestWorkspace,
		Kind: "development", Channel: "local", StateRoot: svc.Root(),
	})
	require.NoError(t, err)
	development, err := keycustody.NewDevelopmentFile(svc.RootDir(), marker)
	require.NoError(t, err)
	f := &credentialStoreFixture{
		pm: pm, svc: svc, custody: &flakyCustody{Custody: development, mu: sync.Mutex{}, err: nil}, store: nil,
		sink: installRecordingLogger(pm),
	}
	f.store = f.open(t, f.custody)
	for _, id := range pluginIDs {
		installLoadedUIPluginAs(t, pm, id)
	}
	return f
}

// installLoadedUIPluginAs installs and loads a plugin that has no settings capability.
func installLoadedUIPluginAs(t *testing.T, pm *pluginManager, id string) {
	t.Helper()
	installPluginFixture(t, pm, id, []string{"ui"}, false)
	require.NoError(t, pm.pluginsRoot.MkdirAll(id+"/assets", 0o755))
	_, err := pm.LoadPlugin(id, nil)
	require.NoError(t, err)
	require.NoError(t, pm.writePluginStateJSON())
}

// installRefusedUIPluginAs installs a plugin of an earlier release under an ID that the ID rule now refuses. Its load fails and it stays
// listed as failed, with its files in place.
func installRefusedUIPluginAs(t *testing.T, pm *pluginManager, id string) {
	t.Helper()
	installPluginFixture(t, pm, id, []string{"ui"}, false)
	require.NoError(t, pm.pluginsRoot.MkdirAll(id+"/assets", 0o755))
	_, err := pm.LoadPlugin(id, nil)
	require.Error(t, err)
	require.NoError(t, pm.writePluginStateJSON())
}

// open opens the credential store in the state root with the custody.
func (f *credentialStoreFixture) open(t *testing.T, custody keycustody.Custody) *credentialstore.Store {
	t.Helper()
	store, err := credentialstore.Open(context.Background(), f.svc.RootDir(), custody, time.Now)
	require.NoError(t, err)
	return store
}

// observe registers the credential observer, over the source of the store, with the development custody.
func (f *credentialStoreFixture) observe(storeFor func(context.Context) (*credentialstore.Store, error)) {
	f.pm.AddUninstallObserver(NewCredentialRecords(f.svc.RootDir(), storeFor, keycustody.KindDevelopmentFile, f.pm.logger))
}

// put stores a record of the owner, which is a binding record, the only kind that a plugin owns. The id is in the clear in the store file; the secret and the meta are sealed.
func (f *credentialStoreFixture) put(t *testing.T, owner, id, secret string) {
	t.Helper()
	record := credentialstore.Record{
		ID: id, Owner: owner, Kind: credentialstore.KindBinding, Meta: map[string]string{"account": "ops-" + secret},
	}.WithSecret([]byte(secret))
	require.NoError(t, f.store.Put(context.Background(), record))
}

// restart starts a new manager over the state root, with the store opened again with the custody and registered the
// way the application registers a store it holds, and runs Initialize, which finishes a pending uninstall by itself.
func (f *credentialStoreFixture) restart(t *testing.T, custody keycustody.Custody) (*pluginManager, *credentialstore.Store) {
	t.Helper()
	restarted := newTestManager(t)
	restarted.stateRoot, restarted.pluginsRoot = f.pm.stateRoot, f.pm.pluginsRoot
	restarted.pidTracker = NewPIDTracker(f.pm.stateRoot)
	restarted.logger = f.pm.logger
	store := f.open(t, custody)
	restarted.AddUninstallObserver(NewCredentialRecords(restarted.stateRoot, storeOf(store), custody.Kind(), restarted.logger))
	require.NoError(t, restarted.Initialize(context.Background()))
	return restarted, store
}

func (f *credentialStoreFixture) storeBytes(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.svc.Root(), credentialStoreFile))
	require.NoError(t, err)
	return data
}

// credentialEntries lists what credentialstore and keycustody made in the top of the state root.
func credentialEntries(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), credentialStoreFile) || strings.HasPrefix(entry.Name(), developmentKeyPrefix) {
			names = append(names, entry.Name())
		}
	}
	return names
}

// filesHolding names the regular files under dir that hold needle.
func filesHolding(t *testing.T, dir, needle string) []string {
	t.Helper()
	var found []string
	require.NoError(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if bytes.Contains(data, []byte(needle)) {
			relative, relErr := filepath.Rel(dir, path)
			if relErr != nil {
				return relErr
			}
			found = append(found, filepath.ToSlash(relative))
		}
		return nil
	}))
	return found
}

func recordIDs(t *testing.T, store *credentialstore.Store, owner string) []string {
	t.Helper()
	summaries, err := store.List(context.Background(), owner, "")
	require.NoError(t, err)
	ids := make([]string, 0, len(summaries))
	for _, summary := range summaries {
		ids = append(ids, summary.ID)
	}
	return ids
}

func recordSecret(t *testing.T, store *credentialstore.Store, id string) string {
	t.Helper()
	record, err := store.Get(context.Background(), id)
	require.NoError(t, err)
	defer record.Wipe()
	return string(record.Secret())
}

// requireEraseOwed checks what an uninstall that owes its erase leaves: the plugin listed as failed, its installation
// gone and the recovery marker kept, which is what the retry runs from.
func requireEraseOwed(t *testing.T, pm *pluginManager, id string, info plugintypes.PluginInfo, err error) {
	t.Helper()
	require.Error(t, err)
	assert.Equal(t, "Failed", info.Phase)
	assert.NoDirExists(t, pm.pluginsRoot.ResolvePath(id))
	recovery, readErr := pm.readUninstallRecovery(id)
	require.NoError(t, readErr)
	require.NotNil(t, recovery, "the marker is kept so that the erase is retried")
	assert.True(t, recovery.cleanupStarted)
	listed, getErr := pm.GetPlugin(id)
	require.NoError(t, getErr, "the plugin stays listed, failed, while the erase is owed")
	assert.Equal(t, "Failed", listed.Phase)
}

// requireUninstallComplete checks that nothing of the uninstall is owed any more.
func requireUninstallComplete(t *testing.T, pm *pluginManager, id string) {
	t.Helper()
	recovery, err := pm.readUninstallRecovery(id)
	require.NoError(t, err)
	assert.Nil(t, recovery, "the marker goes with the last step")
	_, getErr := pm.GetPlugin(id)
	require.Error(t, getErr, "no plugin record is left")
	assert.Empty(t, pm.ListPlugins())
}

// leftBehindReasons are the reasons of the log lines of uninstalls of the plugin that completed without erasing.
func leftBehindReasons(t *testing.T, sink *logtest.RecordingSink, pluginID string) []string {
	t.Helper()
	var reasons []string
	for _, record := range sink.Records() {
		if record.Message != credentialLeftBehind {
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

func TestUninstallErasesExactlyTheUninstalledPluginsCredentialRecords(t *testing.T) {
	const sentinel = "erase-sentinel-3f9a61c07b2e"
	f := newCredentialStoreFixture(t)
	f.observe(storeOf(f.store))
	f.put(t, uninstalledPlugin, "token-"+sentinel, "flux-secret-one")
	f.put(t, uninstalledPlugin, "second", "flux-secret-two")
	f.put(t, keptPlugin, "kept-token", "kept-secret")
	require.Equal(t, credentialstore.Ready, f.store.State())
	// A record id is in the clear in the store file: the one thing of a record a scan of the files can find.
	require.Equal(t, []string{credentialStoreFile}, filesHolding(t, f.svc.Root(), sentinel), "precondition: the id is in the file")

	_, err := f.pm.UninstallPlugin(uninstalledPlugin)

	require.NoError(t, err)
	requireUninstallComplete(t, f.pm, uninstalledPlugin)
	assert.Empty(t, filesHolding(t, f.svc.Root(), sentinel), "no file under the state root still holds a record of the plugin")
	for name, store := range map[string]*credentialstore.Store{"the store in use": f.store, "the store opened again": f.open(t, f.custody)} {
		assert.Empty(t, recordIDs(t, store, uninstalledPlugin), name)
		assert.Equal(t, []string{"kept-token"}, recordIDs(t, store, keptPlugin), name)
		assert.Equal(t, "kept-secret", recordSecret(t, store, "kept-token"), name+": the other plugin's record still reads")
	}
	assert.Empty(t, leftBehindReasons(t, f.sink, uninstalledPlugin), "an erase that succeeded is not a record left behind")
}

func TestUninstallOfAPluginWithNoRecordsLeavesTheStoreAsItWas(t *testing.T) {
	f := newCredentialStoreFixture(t)
	f.observe(storeOf(f.store))
	f.put(t, keptPlugin, "kept-token", "kept-secret")
	before := f.storeBytes(t)

	_, err := f.pm.UninstallPlugin(uninstalledPlugin)

	require.NoError(t, err)
	requireUninstallComplete(t, f.pm, uninstalledPlugin)
	assert.True(t, bytes.Equal(before, f.storeBytes(t)), "nothing was erased, so nothing was rewritten")
	assert.Equal(t, "kept-secret", recordSecret(t, f.store, "kept-token"))
}

func TestUninstallInAnEmptyStoreCompletesAndMakesNoFile(t *testing.T) {
	f := newCredentialStoreFixture(t)
	f.observe(storeOf(f.store))
	require.Equal(t, credentialstore.Empty, f.store.State())
	before := credentialEntries(t, f.svc.Root())

	_, err := f.pm.UninstallPlugin(uninstalledPlugin)

	require.NoError(t, err)
	requireUninstallComplete(t, f.pm, uninstalledPlugin)
	assert.Equal(t, credentialstore.Empty, f.store.State())
	assert.Equal(t, before, credentialEntries(t, f.svc.Root()), "no store file and no key were made")
	assert.Equal(t, []string{credentialLockFile}, before, "the lock file is all that opening the store made")
	assert.Empty(t, leftBehindReasons(t, f.sink, uninstalledPlugin))
}

// A typed error from the erase keeps the uninstall incomplete, whichever it is; the user's next uninstall erases.
func TestUninstallWhoseEraseFailsStaysIncompleteUntilARepeatUninstallErases(t *testing.T) {
	for _, failure := range []error{credentialstore.ErrIO, credentialstore.ErrCommitIncomplete, credentialstore.ErrStoreExhausted} {
		t.Run(failure.Error(), func(t *testing.T) {
			f := newCredentialStoreFixture(t)
			failing := &failingEraser{Store: f.store, failures: []error{failure}, calls: 0}
			f.pm.AddUninstallObserver(observerOver(failing, keycustody.KindDevelopmentFile, f.pm.logger))
			f.put(t, uninstalledPlugin, "flux-record", "flux-secret")
			f.put(t, keptPlugin, "kept-token", "kept-secret")

			info, err := f.pm.UninstallPlugin(uninstalledPlugin)

			requireEraseOwed(t, f.pm, uninstalledPlugin, info, err)
			require.ErrorIs(t, err, failure)
			assert.Equal(t, []string{"flux-record"}, recordIDs(t, f.store, uninstalledPlugin), "nothing was erased")
			_, installErr := f.pm.InstallPluginFromPath(uiArchive(t))
			require.Error(t, installErr, "the ID cannot be installed again while the erase is owed")
			assert.NotContains(t, fmt.Sprint(err, info.LastError, f.sink.Records()), "flux-secret", "no record text in an error or a log")

			_, err = f.pm.UninstallPlugin(uninstalledPlugin)

			require.NoError(t, err)
			requireUninstallComplete(t, f.pm, uninstalledPlugin)
			assert.Equal(t, 2, failing.calls, "the repeat uninstall called the hook again")
			assert.Empty(t, recordIDs(t, f.store, uninstalledPlugin))
			assert.Equal(t, "kept-secret", recordSecret(t, f.store, "kept-token"))
		})
	}
}

func TestStartupCompletesAnUninstallWhoseCredentialEraseFailed(t *testing.T) {
	f := newCredentialStoreFixture(t)
	failing := &failingEraser{Store: f.store, failures: []error{credentialstore.ErrIO}, calls: 0}
	f.pm.AddUninstallObserver(observerOver(failing, keycustody.KindDevelopmentFile, f.pm.logger))
	f.put(t, uninstalledPlugin, "flux-record", "flux-secret")
	f.put(t, keptPlugin, "kept-token", "kept-secret")
	info, err := f.pm.UninstallPlugin(uninstalledPlugin)
	requireEraseOwed(t, f.pm, uninstalledPlugin, info, err)

	restarted, store := f.restart(t, f.custody)

	requireUninstallComplete(t, restarted, uninstalledPlugin)
	assert.Empty(t, recordIDs(t, store, uninstalledPlugin), "the start erased the records, with no one pressing a button")
	assert.Equal(t, "kept-secret", recordSecret(t, store, "kept-token"))
}

// A Ready store is not locked: a custody that does not answer the erase makes EraseOwner answer the error of a locked
// store, and the store stays Ready. What decides the uninstall is the state of the store and not the class of the
// error, so that an erase that did not happen never completes the uninstall, whichever way the custody failed.
func TestUninstallWhoseKeyCustodyDoesNotAnswerTheEraseOfAReadyStoreStaysIncomplete(t *testing.T) {
	for name, failure := range map[string]error{
		"the custody cannot be reached right now": keycustody.ErrUnavailable,
		"the custody is locked":                   keycustody.ErrLocked,
		"the custody has no key":                  keycustody.ErrNoKey,
		"the custody's key is damaged":            keycustody.ErrDamaged,
	} {
		t.Run(name, func(t *testing.T) {
			f := newCredentialStoreFixture(t)
			f.observe(storeOf(f.store))
			f.put(t, uninstalledPlugin, "flux-record", "flux-secret")
			f.put(t, keptPlugin, "kept-token", "kept-secret")
			f.custody.fail(failure)

			info, err := f.pm.UninstallPlugin(uninstalledPlugin)

			requireEraseOwed(t, f.pm, uninstalledPlugin, info, err)
			require.ErrorIs(t, err, credentialstore.ErrLocked, "the store answers the custody's failure with the error of a locked store")
			assert.Equal(t, credentialstore.Ready, f.store.State(), "and is not locked, which is why the state decides and not the error")
			assert.Empty(t, leftBehindReasons(t, f.sink, uninstalledPlugin), "an uninstall that stays incomplete leaves nothing behind")

			f.custody.fail(nil)
			assert.Equal(t, []string{"flux-record"}, recordIDs(t, f.store, uninstalledPlugin), "nothing was erased")

			_, err = f.pm.UninstallPlugin(uninstalledPlugin)

			require.NoError(t, err)
			requireUninstallComplete(t, f.pm, uninstalledPlugin)
			assert.Empty(t, recordIDs(t, f.store, uninstalledPlugin), "the repeat uninstall erased what the first could not")
			assert.Equal(t, "kept-secret", recordSecret(t, f.store, "kept-token"))
		})
	}
}

// A custody that is locked right now is a state that can end by itself: the uninstall stays incomplete and the
// records stay readable, until the store is opened again with the custody unlocked, which the next start does.
func TestUninstallWhileTheKeyCustodyIsLockedStaysIncompleteAndTheNextStartCompletesIt(t *testing.T) {
	f := newCredentialStoreFixture(t)
	f.put(t, uninstalledPlugin, "flux-record", "flux-secret")
	f.put(t, keptPlugin, "kept-token", "kept-secret")
	f.custody.fail(keycustody.ErrLocked)
	locked := f.open(t, f.custody)
	require.Equal(t, credentialstore.LockedCustodyLocked, locked.State())
	f.observe(storeOf(locked))
	before := f.storeBytes(t)

	info, err := f.pm.UninstallPlugin(uninstalledPlugin)

	requireEraseOwed(t, f.pm, uninstalledPlugin, info, err)
	require.ErrorIs(t, err, credentialstore.ErrCustodyLocked)
	info, err = f.pm.UninstallPlugin(uninstalledPlugin)
	requireEraseOwed(t, f.pm, uninstalledPlugin, info, err)
	assert.True(t, bytes.Equal(before, f.storeBytes(t)), "a locked store is not touched")
	assert.Empty(t, leftBehindReasons(t, f.sink, uninstalledPlugin), "an uninstall that stays incomplete leaves nothing behind yet")

	f.custody.fail(nil) // The user unlocks the keystore; the next start opens the store again.
	restarted, store := f.restart(t, f.custody)

	requireUninstallComplete(t, restarted, uninstalledPlugin)
	assert.Empty(t, recordIDs(t, store, uninstalledPlugin))
	assert.Equal(t, "kept-secret", recordSecret(t, store, "kept-token"))
}

// A custody that exists and did not answer when the store was opened is not "no custody": the store says
// locked-no-custody for both, and only a build with no custody at all can know it will not change. The uninstall
// stays incomplete, and completes once the custody answers.
func TestUninstallWhereACustodyThatExistsDidNotAnswerWhenTheStoreWasOpenedStaysIncomplete(t *testing.T) {
	f := newCredentialStoreFixture(t)
	f.put(t, uninstalledPlugin, "flux-record", "flux-secret")
	f.put(t, keptPlugin, "kept-token", "kept-secret")
	f.custody.fail(keycustody.ErrUnavailable)
	require.Equal(t, credentialstore.LockedNoCustody, f.open(t, f.custody).State(), "precondition: this is the store's state")
	// The store is opened again for each attempt, as the application does for a store that cannot be used as it is.
	f.observe(func(ctx context.Context) (*credentialstore.Store, error) {
		return credentialstore.Open(ctx, f.svc.RootDir(), f.custody, time.Now)
	})

	info, err := f.pm.UninstallPlugin(uninstalledPlugin)

	requireEraseOwed(t, f.pm, uninstalledPlugin, info, err)
	require.ErrorIs(t, err, credentialstore.ErrNoCustody)
	assert.Empty(t, leftBehindReasons(t, f.sink, uninstalledPlugin), "nothing is left behind: the erase is owed")

	f.custody.fail(nil)
	_, err = f.pm.UninstallPlugin(uninstalledPlugin)

	require.NoError(t, err)
	requireUninstallComplete(t, f.pm, uninstalledPlugin)
	assert.Empty(t, recordIDs(t, f.store, uninstalledPlugin), "the custody answered, and the erase happened")
	assert.Equal(t, "kept-secret", recordSecret(t, f.store, "kept-token"))
}

// A store that this installation cannot leave without a person's action does not strand the plugin's ID: the
// uninstall completes, logs a fixed reason, and leaves the store file exactly as it was.
func TestUninstallCompletesWhereTheStoreNeedsAPersonsAction(t *testing.T) {
	rows := []struct {
		name    string
		want    credentialstore.State
		custody func(f *credentialStoreFixture) keycustody.Custody
		damage  func(t *testing.T, f *credentialStoreFixture)
	}{
		{"there is no custody", credentialstore.LockedNoCustody,
			func(*credentialStoreFixture) keycustody.Custody { return keycustody.Unavailable{} },
			func(*testing.T, *credentialStoreFixture) {}},
		{"the key is missing", credentialstore.LockedKeyMissing,
			func(f *credentialStoreFixture) keycustody.Custody { return f.custody },
			func(t *testing.T, f *credentialStoreFixture) {
				keys, err := filepath.Glob(filepath.Join(f.svc.Root(), developmentKeyPrefix+"*"))
				require.NoError(t, err)
				require.Len(t, keys, 1)
				require.NoError(t, os.Remove(keys[0]))
			}},
		{"the custody is of another kind", credentialstore.LockedKindMismatch,
			func(f *credentialStoreFixture) keycustody.Custody { return otherKindCustody{Custody: f.custody} },
			func(*testing.T, *credentialStoreFixture) {}},
		{"the file is damaged", credentialstore.LockedDamaged,
			func(f *credentialStoreFixture) keycustody.Custody { return f.custody },
			func(t *testing.T, f *credentialStoreFixture) {
				data := f.storeBytes(t)
				data[len(data)-1] ^= 0x01 // The last byte is the file's tag.
				require.NoError(t, os.WriteFile(filepath.Join(f.svc.Root(), credentialStoreFile), data, 0o600))
			}},
		{"the version is unsupported", credentialstore.LockedUnsupportedVersion,
			func(f *credentialStoreFixture) keycustody.Custody { return f.custody },
			func(t *testing.T, f *credentialStoreFixture) {
				data := f.storeBytes(t)
				binary.BigEndian.PutUint16(data[len("OVCREDS\x00"):], 2)
				require.NoError(t, os.WriteFile(filepath.Join(f.svc.Root(), credentialStoreFile), data, 0o600))
			}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			f := newCredentialStoreFixture(t)
			f.put(t, uninstalledPlugin, "flux-record", "flux-secret")
			f.put(t, keptPlugin, "kept-token", "kept-secret")
			row.damage(t, f)
			custody := row.custody(f)
			locked := f.open(t, custody)
			require.Equal(t, row.want, locked.State(), "precondition: the store is in the state of the row")
			f.pm.AddUninstallObserver(NewCredentialRecords(f.svc.RootDir(), storeOf(locked), custody.Kind(), f.pm.logger))
			before := f.storeBytes(t)

			_, err := f.pm.UninstallPlugin(uninstalledPlugin)

			require.NoError(t, err, "the uninstall must not strand the plugin's ID")
			requireUninstallComplete(t, f.pm, uninstalledPlugin)
			assert.True(t, bytes.Equal(before, f.storeBytes(t)), "the store file is left exactly as it was")
			assert.Equal(t, []string{string(row.want)}, leftBehindReasons(t, f.sink, uninstalledPlugin), "one fixed reason is logged")
			for _, record := range f.sink.Records() {
				assert.NotContains(t, record.Message+fmt.Sprint(record.ToMap()), "flux-secret", "no record text in a log line")
			}
		})
	}
}

// A store that could not be had for the attempt is a cause that can end by itself: the uninstall stays incomplete
// at every attempt until there is a store, and then erases.
func TestUninstallWhoseStoreCannotBeHadStaysIncompleteUntilItCan(t *testing.T) {
	f := newCredentialStoreFixture(t)
	f.put(t, uninstalledPlugin, "flux-record", "flux-secret")
	f.put(t, keptPlugin, "kept-token", "kept-secret")
	var attempts []context.Context
	available := false
	f.observe(func(ctx context.Context) (*credentialstore.Store, error) {
		attempts = append(attempts, ctx)
		if !available {
			return nil, credentialstore.ErrIO
		}
		return f.store, nil
	})

	for range 2 {
		info, err := f.pm.UninstallPlugin(uninstalledPlugin)

		requireEraseOwed(t, f.pm, uninstalledPlugin, info, err)
		require.ErrorIs(t, err, credentialstore.ErrIO)
	}
	assert.Len(t, attempts, 2, "every attempt asks for a store")
	assert.Empty(t, leftBehindReasons(t, f.sink, uninstalledPlugin), "an uninstall that stays incomplete leaves nothing behind")
	assert.Equal(t, []string{"flux-record"}, recordIDs(t, f.store, uninstalledPlugin), "nothing was erased")

	available = true
	_, err := f.pm.UninstallPlugin(uninstalledPlugin)

	require.NoError(t, err)
	requireUninstallComplete(t, f.pm, uninstalledPlugin)
	assert.Empty(t, recordIDs(t, f.store, uninstalledPlugin))
	assert.Equal(t, "kept-secret", recordSecret(t, f.store, "kept-token"))
}

// An ID that the store cannot name owns no record: a plugin of an earlier release can be installed under an ID of any
// length (the ID rule now refuses one over 63 bytes at load), and the store holds owners of up to
// credentialstore.MaxOwnerBytes. The uninstall of such a plugin must complete, as it does where there is no store; the
// longest ID the store can name is erased like any other.
func TestUninstallOfAPluginWhoseIDTheStoreCannotNameCompletes(t *testing.T) {
	tooLong := strings.Repeat("a", credentialstore.MaxOwnerBytes+1)
	longest := strings.Repeat("b", credentialstore.MaxOwnerBytes)
	f := newCredentialStoreFixtureFor(t)
	installRefusedUIPluginAs(t, f.pm, tooLong)
	installRefusedUIPluginAs(t, f.pm, longest)
	f.observe(storeOf(f.store))
	f.put(t, longest, "long-record", "long-secret")
	f.put(t, keptPlugin, "kept-token", "kept-secret")
	before := f.storeBytes(t)

	_, err := f.pm.UninstallPlugin(tooLong)

	require.NoError(t, err, "an uninstall that can never complete would strand the plugin's ID")
	assert.NoDirExists(t, f.pm.pluginsRoot.ResolvePath(tooLong))
	recovery, readErr := f.pm.readUninstallRecovery(tooLong)
	require.NoError(t, readErr)
	assert.Nil(t, recovery)
	assert.True(t, bytes.Equal(before, f.storeBytes(t)), "an owner the store cannot name owns nothing: nothing was erased or rewritten")
	assert.Empty(t, leftBehindReasons(t, f.sink, tooLong), "nothing is left behind either")

	_, err = f.pm.UninstallPlugin(longest)

	require.NoError(t, err)
	assert.Empty(t, recordIDs(t, f.store, longest), "the longest ID the store can name is erased like any other")
	assert.Equal(t, "kept-secret", recordSecret(t, f.store, "kept-token"))
}

// What the observer waits for ends with the context of the attempt: it is the context of the erase, and of the
// source of the store, so that a store whose lock is held by a foreign process cannot hold an uninstall up for good.
func TestCredentialObserverEraseEndsWithTheContextOfTheAttempt(t *testing.T) {
	f := newCredentialStoreFixture(t)
	f.put(t, uninstalledPlugin, "flux-record", "flux-secret")
	var sourced context.Context
	observer := NewCredentialRecords(f.svc.RootDir(), func(ctx context.Context) (*credentialstore.Store, error) {
		sourced = ctx
		return f.store, nil
	}, keycustody.KindDevelopmentFile, f.pm.logger)

	attempt := context.WithValue(context.Background(), attemptKey{}, "this attempt")
	require.NoError(t, observer.OnPluginUninstalled(attempt, keptPlugin))
	require.NotNil(t, sourced)
	assert.Equal(t, "this attempt", sourced.Value(attemptKey{}), "the store is had under the context of the attempt")

	ended, cancel := context.WithCancel(context.Background())
	cancel()
	err := observer.OnPluginUninstalled(ended, uninstalledPlugin)

	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, []string{"flux-record"}, recordIDs(t, f.store, uninstalledPlugin), "a context that has ended erases nothing")

	require.NoError(t, observer.OnPluginUninstalled(context.Background(), uninstalledPlugin))
	assert.Empty(t, recordIDs(t, f.store, uninstalledPlugin))
}

func TestRegisteredObserversAreGivenTheContextOfTheUninstall(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = context.WithValue(context.Background(), attemptKey{}, "the manager's")
	var seen []context.Context
	pm.AddUninstallObserver(observerFunc(func(ctx context.Context, _ string) error {
		seen = append(seen, ctx)
		return nil
	}))
	installLoadedUIPlugin(t, pm)

	_, err := pm.UninstallPlugin(uninstalledPlugin)

	require.NoError(t, err)
	require.Len(t, seen, 1)
	assert.Equal(t, "the manager's", seen[0].Value(attemptKey{}), "the observer is called under the context of the uninstall")
}

// The time budget of the start's pass over the pending uninstalls is the deadline of the context an observer is
// given, so that a store that does not answer cannot hold the start up beyond it.
func TestStartupGivesRegisteredObserversTheDeadlineOfItsBudget(t *testing.T) {
	pm := newTestManager(t)
	pm.AddUninstallObserver(observerFunc(func(context.Context, string) error { return errors.New("store offline") }))
	installLoadedUIPlugin(t, pm)
	_, err := pm.UninstallPlugin(uninstalledPlugin)
	require.Error(t, err)

	restarted := newTestManager(t)
	restarted.stateRoot, restarted.pluginsRoot = pm.stateRoot, pm.pluginsRoot
	restarted.pidTracker = NewPIDTracker(pm.stateRoot)
	const budget = time.Hour
	restarted.startupEraseBudget = budget
	var (
		deadline    time.Time
		hasDeadline bool
		ended       error
		calls       int
	)
	restarted.AddUninstallObserver(observerFunc(func(ctx context.Context, _ string) error {
		calls++
		deadline, hasDeadline = ctx.Deadline()
		ended = ctx.Err()
		return nil
	}))

	before := time.Now()
	require.NoError(t, restarted.Initialize(context.Background()))
	after := time.Now()

	require.Equal(t, 1, calls, "the start finished the pending uninstall")
	require.True(t, hasDeadline, "the observer's context ends with the start's time budget")
	assert.False(t, deadline.Before(before.Add(budget)), "the deadline is the budget from the start of the pass")
	assert.False(t, deadline.After(after.Add(budget)), "and no later")
	assert.NoError(t, ended, "the budget was not spent when the erase began")
}

func TestCredentialObserverRunsAfterTheControllersAfterDisposalAndBeforeTheMarkerIsRemoved(t *testing.T) {
	for _, dev := range []bool{false, true} {
		name := "installed"
		if dev {
			name = "dev"
		}
		t.Run(name, func(t *testing.T) {
			f := newCredentialStoreFixture(t)
			f.put(t, uninstalledPlugin, "flux-record", "flux-secret")
			var order []string
			disposed := func(who string) {
				// The installation is disposed of for good, the only point after which anything may be erased: the
				// directory and its staging are gone, the inventory no longer lists the plugin and disposal was
				// published in the recovery marker, which is still there.
				order = append(order, who)
				require.NoDirExists(t, f.pm.pluginsRoot.ResolvePath(uninstalledPlugin))
				persisted, err := f.pm.readPluginStateJSON()
				require.NoError(t, err)
				require.Empty(t, persisted)
				recovery, err := f.pm.readUninstallRecovery(uninstalledPlugin)
				require.NoError(t, err)
				require.NotNil(t, recovery, "the marker must stay until the erase has succeeded")
				require.True(t, recovery.cleanupStarted)
				require.NoDirExists(t, f.pm.pluginsRoot.ResolvePath(recovery.Stage))
			}
			connless, connfull := newUninstallObserverStub(), newUninstallObserverStub()
			connless.onCall, connfull.onCall = func() { disposed("connless") }, func() { disposed("connfull") }
			f.pm.connlessControllers[capability.Exec] = connless
			f.pm.connfullControllers[capability.Resource] = connfull
			erasing := NewCredentialRecords(f.svc.RootDir(), storeOf(f.store), keycustody.KindDevelopmentFile, f.pm.logger)
			f.pm.AddUninstallObserver(observerFunc(func(ctx context.Context, id string) error {
				disposed("credentials")
				return erasing.OnPluginUninstalled(ctx, id)
			}))
			f.pm.records[uninstalledPlugin].DevMode = dev
			require.NoError(t, f.pm.writePluginStateJSON())

			var err error
			if dev {
				_, err = f.pm.UnlinkDevPlugin(uninstalledPlugin)
			} else {
				_, err = f.pm.UninstallPlugin(uninstalledPlugin)
			}

			require.NoError(t, err)
			require.Len(t, order, 3)
			assert.ElementsMatch(t, []string{"connless", "connfull"}, order[:2], "the controllers are called first, as before")
			assert.Equal(t, "credentials", order[2], "the registered observer is called after them")
			assert.Empty(t, recordIDs(t, f.store, uninstalledPlugin))
			requireUninstallComplete(t, f.pm, uninstalledPlugin)
		})
	}
}

func TestRolledBackUninstallErasesNoCredentialRecord(t *testing.T) {
	f := newCredentialStoreFixture(t)
	f.observe(storeOf(f.store))
	f.put(t, uninstalledPlugin, "flux-record", "flux-secret")
	// A directory where the inventory's temporary file belongs makes the inventory write fail, so the uninstall rolls
	// back after staging.
	require.NoError(t, f.pm.stateRoot.MkdirAll(stateFileName+".tmp", 0o755))

	_, err := f.pm.UninstallPlugin(uninstalledPlugin)

	require.Error(t, err)
	assert.Equal(t, []string{"flux-record"}, recordIDs(t, f.store, uninstalledPlugin), "a rolled-back uninstall erases nothing")
	assert.Equal(t, "flux-secret", recordSecret(t, f.store, "flux-record"))
	assert.DirExists(t, f.pm.pluginsRoot.ResolvePath(uninstalledPlugin), "the installation is restored")

	require.NoError(t, f.pm.stateRoot.Remove(stateFileName+".tmp"))
	_, err = f.pm.UninstallPlugin(uninstalledPlugin)
	require.NoError(t, err)
	assert.Empty(t, recordIDs(t, f.store, uninstalledPlugin), "the retry erases, once the uninstall is durable")
}

func TestRegisteredObserversAreCalledInOrderAndTheirErrorsAreJoined(t *testing.T) {
	pm := newTestManager(t)
	var order []string
	errController, errFirst, errThird := errors.New("controller failed"), errors.New("first failed"), errors.New("third failed")
	controller := newUninstallObserverStub()
	controller.err = errController
	controller.onCall = func() { order = append(order, "controller") }
	pm.connlessControllers[capability.Exec] = controller
	calls := map[string]error{"first": errFirst, "second": nil, "third": errThird}
	for _, name := range []string{"first", "second", "third"} {
		pm.AddUninstallObserver(observerFunc(func(context.Context, string) error {
			order = append(order, name)
			return calls[name]
		}))
	}
	installLoadedUIPlugin(t, pm)

	_, err := pm.UninstallPlugin(uninstalledPlugin)

	require.ErrorIs(t, err, errController)
	require.ErrorIs(t, err, errFirst)
	require.ErrorIs(t, err, errThird)
	assert.Equal(t, []string{"controller", "first", "second", "third"}, order, "every observer is called, whatever an earlier one answered")

	order, calls["first"], calls["third"], controller.err = nil, nil, nil, nil
	_, err = pm.UninstallPlugin(uninstalledPlugin)

	require.NoError(t, err)
	assert.Equal(t, []string{"controller", "first", "second", "third"}, order, "the repeat uninstall calls them all again")
}

func TestRegisteredObserverIsCalledWithoutTheManagersLocks(t *testing.T) {
	pm := newTestManager(t)
	called := false
	pm.AddUninstallObserver(observerFunc(func(context.Context, string) error {
		called = true
		for name, lock := range map[string]interface{ TryLock() bool }{"records": &pm.recordsMu, "operations": &pm.pluginOpsMu} {
			require.True(t, lock.TryLock(), "the manager's %s lock is held while an observer runs", name)
		}
		pm.recordsMu.Unlock()
		pm.pluginOpsMu.Unlock()
		return nil
	}))
	installLoadedUIPlugin(t, pm)

	_, err := pm.UninstallPlugin(uninstalledPlugin)

	require.NoError(t, err)
	assert.True(t, called)
}
