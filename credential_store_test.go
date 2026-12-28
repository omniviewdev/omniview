package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/instance"
	"github.com/omniviewdev/omniview/internal/keycustody"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
)

const hostCredentialTestWorkspace = "9d799eef-e491-493f-942a-54ac906ca34e"

// resolveProduction is what instance.Resolve makes of a production instance of the channel.
func resolveProduction(t *testing.T, home, channel string) instance.Profile {
	t.Helper()
	profile, err := instance.Resolve(instance.Options{Home: home, CWD: t.TempDir(), Channel: channel, Version: "1.2.3"})
	require.NoError(t, err)
	return profile
}

// workspaceManifest writes the manifest of a development workspace and returns its path.
func workspaceManifest(t *testing.T) string {
	t.Helper()
	manifest := devcontract.WorkspaceManifest{
		SchemaVersion: 1, WorkspaceID: hostCredentialTestWorkspace, Slug: "fixture", DisplayName: "Fixture",
		Profile: devcontract.Profile{Kind: "development"}, Ports: devcontract.PortPolicy{Policy: "sticky"},
		Repositories: []devcontract.Repository{{
			ID: "omniview", Directory: "omniview", BaseRef: "main", BaseCommit: strings.Repeat("a", 40), Branch: "feature/fixture",
		}},
	}
	data, err := json.Marshal(manifest)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "workspace.json")
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

// resolveDevelopment is what instance.Resolve makes of a development instance: a workspace launch on the local channel.
func resolveDevelopment(t *testing.T, home string) instance.Profile {
	t.Helper()
	manifest := workspaceManifest(t)
	profile, err := instance.Resolve(instance.Options{
		Home: home, CWD: filepath.Dir(manifest), Workspace: manifest, Channel: "local", Generation: hostCredentialTestWorkspace,
	})
	require.NoError(t, err)
	return profile
}

// credentialStateRoot opens the state root of the profile, as the host does before it opens anything else.
func credentialStateRoot(t *testing.T, profile instance.Profile) *appstate.ScopedRoot {
	t.Helper()
	service, err := appstate.New(appstate.WithRoot(profile.Descriptor.StateRoot), appstate.WithFlock(false))
	require.NoError(t, err)
	t.Cleanup(func() { _ = service.Close() })
	return service.RootDir()
}

// stateListing describes every entry under dir: a directory, or a file with its size and permissions.
func stateListing(t *testing.T, dir string) map[string]string {
	t.Helper()
	listing := map[string]string{}
	require.NoError(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, relErr := filepath.Rel(dir, path)
		if relErr != nil || relative == "." {
			return relErr
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return infoErr
		}
		description := "directory"
		if info.Mode().IsRegular() {
			description = fmt.Sprintf("file %s of %d bytes", info.Mode().Perm(), info.Size())
		}
		listing[filepath.ToSlash(relative)] = description
		return nil
	}))
	return listing
}

func TestCredentialCustodyFollowsTheKindOfTheInstance(t *testing.T) {
	home := t.TempDir()
	cases := map[string]struct {
		profile instance.Profile
		want    keycustody.Kind
	}{
		"a stable production instance":          {resolveProduction(t, home, "stable"), productionCustodyKind},
		"a nightly production instance":         {resolveProduction(t, home, "nightly"), productionCustodyKind},
		"a feature-channel production instance": {resolveProduction(t, home, "feature-abc"), productionCustodyKind},
		"a development instance":                {resolveDevelopment(t, home), keycustody.KindDevelopmentFile},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			custody, reason := credentialCustody(c.profile.Descriptor, credentialStateRoot(t, c.profile))

			assert.Equal(t, c.want, custody.Kind())
			assert.Empty(t, reason)
		})
	}
}

// Only a workspace launch on the local channel resolves to a development instance. Every other launch is a production
// instance or an error, so no option of the launch makes a production instance a development one.
func TestOnlyAWorkspaceLaunchOnTheLocalChannelResolvesToADevelopmentInstance(t *testing.T) {
	home := t.TempDir()
	manifest := workspaceManifest(t)
	for _, channel := range []string{"stable", "nightly", "feature-abc", "local"} {
		for _, withWorkspace := range []bool{false, true} {
			options := instance.Options{Home: home, CWD: t.TempDir(), Channel: channel, Version: "1.2.3"}
			if withWorkspace {
				options.Workspace, options.CWD = manifest, filepath.Dir(manifest)
			}
			profile, err := instance.Resolve(options)
			switch {
			case channel == "local" && withWorkspace:
				require.NoError(t, err)
				assert.Equal(t, "development", profile.Descriptor.Kind)
			case channel == "local":
				require.Error(t, err, "a local launch without a workspace is not a production instance")
			case withWorkspace:
				require.Error(t, err, "a workspace launch on the %s channel is refused", channel)
			default:
				require.NoError(t, err)
				assert.Equal(t, "production", profile.Descriptor.Kind)
			}
		}
	}
}

// The selection reads the descriptor and the root, and nothing else: no environment, no build, no version. A
// production descriptor never yields the development custody, whatever else is changed in it, and a descriptor whose
// kind is anything but exactly "development" never does either.
func TestAProductionInstanceNeverGetsTheDevelopmentCustody(t *testing.T) {
	home := t.TempDir()
	production := resolveProduction(t, home, "stable")
	root := credentialStateRoot(t, production)
	t.Setenv("OMNIVIEW_CHANNEL", "local")
	t.Setenv(devcontract.WorkspaceEnvironment, workspaceManifest(t))
	require.Equal(t, "production", production.Descriptor.Kind)

	for _, kind := range []string{"production", "Production", "PRODUCTION", "development ", " development", "Development", "dev", ""} {
		for _, channel := range []string{"stable", "nightly", "feature-abc", "local", "Local", ""} {
			for _, workspace := range []string{"", hostCredentialTestWorkspace} {
				for _, stateRoot := range []string{production.Descriptor.StateRoot, "relative/state", ""} {
					descriptor := production.Descriptor
					descriptor.Kind, descriptor.Channel, descriptor.WorkspaceID, descriptor.StateRoot = kind, channel, workspace, stateRoot

					custody, _ := credentialCustody(descriptor, root)

					want := keycustody.KindUnavailable
					if kind == "production" && workspace == "" && stateRoot == production.Descriptor.StateRoot &&
						(channel == "stable" || channel == "nightly" || channel == "feature-abc") {
						want = productionCustodyKind // The one shape that instance.Resolve makes of a production instance.
					}
					assert.Equal(t, want, custody.Kind(),
						"kind %q, channel %q, workspace %q, state root %q", kind, channel, workspace, stateRoot)
				}
			}
		}
	}

	// The check can see the development custody: a development descriptor gets it.
	descriptor := production.Descriptor
	descriptor.Kind, descriptor.Channel, descriptor.WorkspaceID = "development", "local", hostCredentialTestWorkspace
	custody, reason := credentialCustody(descriptor, root)
	assert.Equal(t, keycustody.KindDevelopmentFile, custody.Kind())
	assert.Empty(t, reason)
}

// observerSpy is the manager's side of the wiring: it keeps the observers that are registered with it, and the records that it
// is given the stored credentials of.
type observerSpy struct {
	observers []plugin.UninstallObserver
	records   *plugin.CredentialRecords
}

func (s *observerSpy) AddUninstallObserver(observer plugin.UninstallObserver) {
	s.observers = append(s.observers, observer)
}

func (s *observerSpy) SetCredentialRecords(records *plugin.CredentialRecords) { s.records = records }

// recordingLogger is a logger whose records a test reads.
func recordingLogger() (logging.Logger, *logtest.RecordingSink) {
	sink := &logtest.RecordingSink{}
	logger := logging.New(logging.Config{
		Backend: logging.NewSinkBackend(sink), Level: logging.NewLevelController(logging.LevelDebug),
	})
	return logger, sink
}

// unavailableReasons are the fixed reasons the start logged for a store that it could not use.
func unavailableReasons(sink *logtest.RecordingSink) []string {
	var reasons []string
	for _, record := range sink.Records() {
		if record.Message != "credential store unavailable" {
			continue
		}
		reason, _ := record.ToMap()["reason"].(string)
		reasons = append(reasons, reason)
	}
	return reasons
}

// leftBehind are the plugins whose uninstall completed without erasing, with the fixed reason logged for each.
func leftBehind(sink *logtest.RecordingSink) map[string]string {
	left := map[string]string{}
	for _, record := range sink.Records() {
		fields := record.ToMap()
		id, hasID := fields["pluginID"].(string)
		reason, _ := fields["reason"].(string)
		if hasID && reason != "" {
			left[id] = reason
		}
	}
	return left
}

// plantRecords writes a record for each of the plugins into the credential store of the instance, through a store of
// its own, as a later writer will: the first write makes the key and the file. The id of a record is the plugin's
// ID and "-record".
func plantRecords(
	t *testing.T, descriptor devcontract.InstanceDescriptor, root *appstate.ScopedRoot, pluginIDs ...string,
) *credentialstore.Store {
	t.Helper()
	custody, refused := credentialCustody(descriptor, root)
	require.Empty(t, refused)
	require.Equal(t, keycustody.KindDevelopmentFile, custody.Kind(), "only a development instance can write a record")
	store, err := credentialstore.Open(context.Background(), root, custody, time.Now)
	require.NoError(t, err)
	for _, id := range pluginIDs {
		record := credentialstore.Record{ID: id + "-record", Owner: id, Kind: credentialstore.KindBinding}.
			WithSecret([]byte(id + "-secret"))
		require.NoError(t, store.Put(context.Background(), record))
	}
	return store
}

// recordIDsOf lists the ids of the records the plugin owns in the store.
func recordIDsOf(t *testing.T, store *credentialstore.Store, pluginID string) []string {
	t.Helper()
	summaries, err := store.List(context.Background(), pluginID, "")
	require.NoError(t, err)
	ids := make([]string, 0, len(summaries))
	for _, summary := range summaries {
		ids = append(ids, summary.ID)
	}
	return ids
}

// Opening the store makes the store's lock file, an empty private file, and nothing else: no directory, no store file
// and no key. The first write makes those. The wiring registers one observer, which is the records that it returns, and
// logs nothing for a store that is empty.
func TestWiringTheCredentialStoreOpensItInTheInstancesStateRootAndRegistersTheObserver(t *testing.T) {
	home := t.TempDir()
	for name, profile := range map[string]instance.Profile{
		"production":  resolveProduction(t, home, "stable"),
		"development": resolveDevelopment(t, home),
	} {
		t.Run(name, func(t *testing.T) {
			root := credentialStateRoot(t, profile)
			before := stateListing(t, root.ResolvePath(""))
			spy := &observerSpy{observers: nil}
			logger, sink := recordingLogger()

			records := wireCredentialStore(context.Background(), spy, profile.Descriptor, root, logger)

			require.Len(t, spy.observers, 1, "the observer that erases a plugin's records is registered")
			require.NotNil(t, records)
			assert.Same(t, records, spy.observers[0], "and it is the records that are returned: the one door to a plugin's records")
			assert.Same(t, records, spy.records, "and the manager is given them, to serve the credentials that users enter from")
			assert.Empty(t, unavailableReasons(sink), "an empty store is not a reason to log")
			after := stateListing(t, root.ResolvePath(""))
			added := map[string]string{}
			for path, description := range after {
				if before[path] != description {
					added[path] = description
				}
			}
			want := "file -rw------- of 0 bytes"
			if runtime.GOOS == "windows" {
				want = "file -rw-rw-rw- of 0 bytes" // A file there has no permission bits to set.
			}
			assert.Equal(t, map[string]string{"credentials.store.lock": want}, added, "the lock file is all that this adds to the state root")
			assert.Len(t, after, len(before)+1, "and nothing that was there is gone")

			wireCredentialStore(context.Background(), &observerSpy{observers: nil}, profile.Descriptor, root, logger)
			assert.Equal(t, after, stateListing(t, root.ResolvePath("")), "a second start makes nothing")
		})
	}
}

// The store is the one in the state root of the instance, with the custody of the instance: the observer that is
// registered erases the plugin's records from it and from no other store.
func TestTheRegisteredObserverErasesFromTheStoreInTheInstancesStateRootAndNoOther(t *testing.T) {
	home := t.TempDir()
	profile := resolveDevelopment(t, home)
	root := credentialStateRoot(t, profile)
	// The store of another state root, with a record of a plugin of the same ID: a wrong root would erase it.
	elsewhere := appstate.NewTestService(t)
	elsewhereDescriptor := profile.Descriptor
	elsewhereDescriptor.StateRoot = elsewhere.Root()
	elsewhereStore := plantRecords(t, elsewhereDescriptor, elsewhere.RootDir(), "flux")
	store := plantRecords(t, profile.Descriptor, root, "flux", "other")
	spy := &observerSpy{observers: nil}
	logger, sink := recordingLogger()

	wireCredentialStore(context.Background(), spy, profile.Descriptor, root, logger)

	require.Len(t, spy.observers, 1)
	assert.Empty(t, unavailableReasons(sink), "a store that holds records and opens with its custody is not a reason to log")
	require.NoError(t, spy.observers[0].OnPluginUninstalled(context.Background(), "flux"))
	assert.Empty(t, recordIDsOf(t, store, "flux"), "the plugin's records are erased from the store of the instance")
	assert.Equal(t, []string{"other-record"}, recordIDsOf(t, store, "other"), "the other plugin's are not")
	assert.Equal(t, []string{"flux-record"}, recordIDsOf(t, elsewhereStore, "flux"), "the store of another state root is not touched")
	assert.Empty(t, leftBehind(sink))
}

// A store that cannot be opened does not stop the host: the start logs a fixed reason and registers the observer all
// the same, which opens the store for the attempt that needs it, under that attempt's context. The wait for the store
// at the start ends with the context it is given.
func TestWiringACredentialStoreThatCannotBeOpenedStopsNothingAndTheUninstallOpensItForTheAttempt(t *testing.T) {
	home := t.TempDir()
	profile := resolveDevelopment(t, home)
	root := credentialStateRoot(t, profile)
	store := plantRecords(t, profile.Descriptor, root, "flux", "other")
	ended, cancel := context.WithCancel(context.Background())
	cancel() // The time the start gives the store is over before the open begins.
	spy := &observerSpy{observers: nil}
	logger, sink := recordingLogger()

	wireCredentialStore(ended, spy, profile.Descriptor, root, logger)

	require.Len(t, spy.observers, 1, "the observer is registered although the store could not be opened")
	assert.Equal(t, []string{credentialStoreOpenFailed}, unavailableReasons(sink), "the start logs one fixed reason")
	observer := spy.observers[0]

	// An attempt whose own context has ended cannot have a store either: the uninstall stays incomplete.
	require.ErrorIs(t, observer.OnPluginUninstalled(ended, "other"), context.Canceled)
	assert.Equal(t, []string{"other-record"}, recordIDsOf(t, store, "other"), "nothing was erased")

	// An attempt with a live context opens the store for itself and erases.
	require.NoError(t, observer.OnPluginUninstalled(context.Background(), "flux"))
	assert.Empty(t, recordIDsOf(t, store, "flux"))
	assert.Equal(t, []string{"other-record"}, recordIDsOf(t, store, "other"))
	assert.Empty(t, leftBehind(sink), "no uninstall left a record behind")
}

// A locked store stays locked until it is opened again. The observer looks again for each attempt, so that a key that
// was put back since the start is seen, and a store that still cannot be opened completes the uninstall without
// erasing only for as long as it cannot.
func TestTheObserverLooksAgainAtAStoreThatWasLockedAtTheStart(t *testing.T) {
	home := t.TempDir()
	profile := resolveDevelopment(t, home)
	root := credentialStateRoot(t, profile)
	store := plantRecords(t, profile.Descriptor, root, "flux", "other")
	keys, err := filepath.Glob(filepath.Join(root.ResolvePath(""), "devkey-*"))
	require.NoError(t, err)
	require.Len(t, keys, 1)
	key := keys[0]
	require.NoError(t, os.Rename(key, key+".away"))
	spy := &observerSpy{observers: nil}
	logger, sink := recordingLogger()

	wireCredentialStore(context.Background(), spy, profile.Descriptor, root, logger)

	require.Len(t, spy.observers, 1)
	assert.Equal(t, []string{"locked-key-missing"}, unavailableReasons(sink), "the start saw the key missing")
	observer := spy.observers[0]

	// With the key still missing, a person's action is needed: the uninstall completes without erasing, and says why.
	require.NoError(t, observer.OnPluginUninstalled(context.Background(), "other"))
	assert.Equal(t, map[string]string{"other": "locked-key-missing"}, leftBehind(sink))

	// The key is put back. The store the start opened is still locked, and the next attempt looks again.
	require.NoError(t, os.Rename(key+".away", key))
	require.NoError(t, observer.OnPluginUninstalled(context.Background(), "flux"))
	assert.Empty(t, recordIDsOf(t, store, "flux"), "the key was there: the records were erased")
	assert.Equal(t, []string{"other-record"}, recordIDsOf(t, store, "other"), "what the uninstall left behind is still there")
	assert.Equal(t, map[string]string{"other": "locked-key-missing"}, leftBehind(sink), "and the second uninstall left nothing")
}

// A production instance has no custody that opens a store file that a development instance keyed: a build with no
// keystore has none, and one with the keychain finds the file keyed by another kind of custody. Either way the build cannot
// open it: the uninstall completes without erasing, and the file is as it was.
func TestAProductionInstanceCannotOpenAStoreKeyedByTheDevelopmentCustody(t *testing.T) {
	home := t.TempDir()
	production := resolveProduction(t, home, "stable")
	root := credentialStateRoot(t, production)
	development := resolveDevelopment(t, home).Descriptor
	development.StateRoot = production.Descriptor.StateRoot
	written := plantRecords(t, development, root, "flux")
	before, err := root.ReadFile("credentials.store")
	require.NoError(t, err)
	spy := &observerSpy{observers: nil}
	logger, sink := recordingLogger()

	wireCredentialStore(context.Background(), spy, production.Descriptor, root, logger)

	require.Len(t, spy.observers, 1)
	assert.Equal(t, []string{developmentStoreInProduction}, unavailableReasons(sink))
	require.NoError(t, spy.observers[0].OnPluginUninstalled(context.Background(), "flux"),
		"a build with no custody completes the uninstall of a plugin whose records it cannot open")
	assert.Equal(t, map[string]string{"flux": developmentStoreInProduction}, leftBehind(sink))
	after, err := root.ReadFile("credentials.store")
	require.NoError(t, err)
	assert.True(t, bytes.Equal(before, after), "the store file is as it was")
	assert.Equal(t, []string{"flux-record"}, recordIDsOf(t, written, "flux"), "and the development instance still reads its record")
}

func TestADevelopmentCustodyThatIsRefusedItsRootIsReportedAndStopsNothing(t *testing.T) {
	home := t.TempDir()
	development := resolveDevelopment(t, home)
	elsewhere := resolveProduction(t, home, "nightly")
	root := credentialStateRoot(t, elsewhere) // A root outside the development instance's state root.
	spy := &observerSpy{observers: nil}
	logger, sink := recordingLogger()

	wireCredentialStore(context.Background(), spy, development.Descriptor, root, logger)

	assert.Len(t, spy.observers, 1, "the host runs with a store that has no custody")
	assert.Equal(t, []string{credentialStoreCustodyRefused}, unavailableReasons(sink))
}

// unansweringCustody is a custody of the kind it wraps whose key never answers: what the store makes of a custody that
// exists and did not answer when it was asked.
type unansweringCustody struct {
	keycustody.Custody
}

func (unansweringCustody) Open(context.Context, keycustody.KeyID) (keycustody.Key, error) {
	return keycustody.Key{}, keycustody.ErrUnavailable
}

// The records are told the kind of the custody that was wired. A store file that a custody of kind unavailable cannot
// open is one that only a person can open, and its uninstall completes with the erasure owed; one that a custody which
// exists did not answer for is not, and its uninstall stays incomplete to be tried again. A wiring that told every
// instance the kind "unavailable" would complete the second as it does the first.
func TestTheRecordsAreToldTheKindOfTheCustodyThatWasWired(t *testing.T) {
	cases := map[string]struct {
		wire     func(selected keycustody.Custody) keycustody.Custody
		complete bool
	}{
		"a development custody that did not answer": {func(selected keycustody.Custody) keycustody.Custody { return unansweringCustody{selected} }, false},
		"no custody": {func(keycustody.Custody) keycustody.Custody { return keycustody.Unavailable{} }, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			profile := resolveDevelopment(t, t.TempDir())
			root := credentialStateRoot(t, profile)
			plantRecords(t, profile.Descriptor, root, "flux")
			selected, refused := credentialCustody(profile.Descriptor, root)
			require.Empty(t, refused)
			spy := &observerSpy{observers: nil}
			logger, sink := recordingLogger()
			wireCredentialStoreWith(context.Background(), spy, c.wire(selected), "", root, logger)
			require.Len(t, spy.observers, 1)
			require.Equal(t, []string{"locked-no-custody"}, unavailableReasons(sink), "precondition: the store cannot be opened")

			err := spy.observers[0].OnPluginUninstalled(context.Background(), "flux")

			listed := stateListing(t, root.ResolvePath(""))["credentials.owed"]
			if c.complete {
				require.NoError(t, err)
				assert.Equal(t, map[string]string{"flux": "locked-no-custody"}, leftBehind(sink))
				assert.NotEmpty(t, listed, "and the erasure is on the list")
				return
			}
			require.ErrorIs(t, err, credentialstore.ErrNoCustody)
			assert.Empty(t, leftBehind(sink))
			assert.Empty(t, listed, "nothing is owed: the uninstall is tried again")
		})
	}
}

// uiPluginArchive packages a plugin that has only a UI, for the real manager's install.
func uiPluginArchive(t *testing.T, id string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), id+".tar.gz")
	file, err := os.Create(path)
	require.NoError(t, err)
	zipped := gzip.NewWriter(file)
	archive := tar.NewWriter(zipped)
	for _, entry := range [][2]string{
		{"plugin.yaml", "id: " + id + "\nversion: 1.0.0\ncapabilities: [ui]\n"}, {"assets/entry.js", "bundle"},
	} {
		require.NoError(t, archive.WriteHeader(&tar.Header{Name: entry[0], Mode: 0o644, Size: int64(len(entry[1])), Typeflag: tar.TypeReg}))
		_, err = archive.Write([]byte(entry[1]))
		require.NoError(t, err)
	}
	require.NoError(t, archive.Close())
	require.NoError(t, zipped.Close())
	require.NoError(t, file.Close())
	return path
}

// hostOver builds what main builds over a state root: the state service of the profile, a plugin manager over its roots, and the
// credential store wired into the manager with the descriptor of the profile, before Initialize. It returns the records that
// the wiring returns, which are what a reader of a plugin's records is given.
func hostOver(t *testing.T, profile instance.Profile) (plugin.Manager, *appstate.Service, *plugin.CredentialRecords) {
	t.Helper()
	logger, _ := recordingLogger()
	service, err := appstate.New(appstate.WithRoot(profile.Descriptor.StateRoot), appstate.WithFlock(false))
	require.NoError(t, err)
	t.Cleanup(func() { _ = service.Close() })
	manager := plugin.NewManager(logger, service.RootDir(), service.Plugins(), nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	manager.SetPluginStateReleaser(service.ReleasePluginRoots)
	return manager, service, wireCredentialStore(context.Background(), manager, profile.Descriptor, service.RootDir(), logger)
}

// removeKey takes the development key out of the state root, as a person who lost it does, and returns what puts it back.
func removeKey(t *testing.T, root *appstate.ScopedRoot) func() {
	t.Helper()
	keys, err := filepath.Glob(filepath.Join(root.ResolvePath(""), "devkey-*"))
	require.NoError(t, err)
	require.Len(t, keys, 1)
	key, err := os.ReadFile(keys[0])
	require.NoError(t, err)
	require.NoError(t, os.Remove(keys[0]))
	return func() { require.NoError(t, os.WriteFile(keys[0], key, 0o600)) }
}

// The wiring through the function main calls, over a real manager, real descriptors and a real state service: an uninstall
// erases the plugin's records, and one that the store cannot open owes the erasure, which the next start settles.
func TestTheWiringMainPerformsErasesAndOwesThroughARealManager(t *testing.T) {
	profile := resolveDevelopment(t, t.TempDir())
	manager, service, _ := hostOver(t, profile)
	root := service.RootDir()
	store := plantRecords(t, profile.Descriptor, root, "flux", "other")
	_, err := manager.InstallPluginFromPath(uiPluginArchive(t, "flux"))
	require.NoError(t, err)

	_, err = manager.UninstallPlugin("flux")

	require.NoError(t, err)
	assert.Empty(t, recordIDsOf(t, store, "flux"), "the uninstall erased the plugin's records through the wiring")
	assert.Equal(t, []string{"other-record"}, recordIDsOf(t, store, "other"))
	assert.NoFileExists(t, filepath.Join(root.ResolvePath(""), "credentials.owed"))

	// The key goes: the uninstall of a plugin that has records completes, and the erasure is on the list.
	require.NoError(t, store.Put(context.Background(), credentialstore.Record{ID: "again", Owner: "flux", Kind: credentialstore.KindBinding}.WithSecret([]byte("again-secret"))))
	putKeyBack := removeKey(t, root)
	_, err = manager.InstallPluginFromPath(uiPluginArchive(t, "flux"))
	require.NoError(t, err)

	_, err = manager.UninstallPlugin("flux")

	require.NoError(t, err)
	listed, err := os.ReadFile(filepath.Join(root.ResolvePath(""), "credentials.owed"))
	require.NoError(t, err)
	assert.Equal(t, "omniview-credentials-owed 1\nflux\nsha256 6fc31159eb12f1896543127ea9681d251169ce2f013b9783bce28fadc4eccec7\n", string(listed),
		"the list is in its form: a header, the owner, and the digest of both")

	// The key is back, and the host starts again over the same root: the start erases before it loads anything.
	putKeyBack()
	restarted, _, _ := hostOver(t, profile)
	require.NoError(t, restarted.Initialize(context.Background()))

	assert.Empty(t, recordIDsOf(t, store, "flux"), "the start settled the erasure")
	assert.Equal(t, []string{"other-record"}, recordIDsOf(t, store, "other"))
	assert.NoFileExists(t, filepath.Join(root.ResolvePath(""), "credentials.owed"))
}

// The records that the wiring returns are the way to a plugin's records. A plugin installed again under the ID of one that was
// uninstalled over a store that could not be read is refused them while the store cannot be read, and, as soon as it can,
// with no restart, reads none of what the old one left and writes as its own: the first access erases first. The other plugin
// reads its own throughout.
func TestTheRecordsTheWiringReturnsSettleWhatAnUninstallOwedBeforeTheFirstAccess(t *testing.T) {
	ctx := context.Background()
	profile := resolveDevelopment(t, t.TempDir())
	manager, service, door := hostOver(t, profile) // The store is empty when the host starts, as the first write has not been made.
	root := service.RootDir()
	store := plantRecords(t, profile.Descriptor, root, "flux", "other")
	putKeyBack := removeKey(t, root)
	_, err := manager.InstallPluginFromPath(uiPluginArchive(t, "flux"))
	require.NoError(t, err)
	_, err = manager.UninstallPlugin("flux")
	require.NoError(t, err, "the uninstall completes over a store that only a person can open")
	_, err = manager.InstallPluginFromPath(uiPluginArchive(t, "flux"))
	require.NoError(t, err, "and the ID can be installed again: a plugin can read nothing from a store that cannot be read")

	view, err := door.OwnerView(ctx, "flux")

	require.ErrorIs(t, err, plugin.ErrErasureOwed, "it is given no view of records that are owed an erasure")
	assert.Nil(t, view)

	putKeyBack()
	view, err = door.OwnerView(ctx, "flux")

	require.NoError(t, err, "the store can be read, and the first access erases first")
	summaries, err := view.List(ctx)
	require.NoError(t, err)
	assert.Empty(t, summaries, "none of what the old plugin left is the new one's")
	_, err = view.Get(ctx, "flux-record")
	require.ErrorIs(t, err, credentialstore.ErrNotFound)
	assert.Empty(t, recordIDsOf(t, store, "flux"), "it is gone from the store as well")
	assert.NoFileExists(t, filepath.Join(root.ResolvePath(""), "credentials.owed"))
	other, err := door.OwnerView(ctx, "other")
	require.NoError(t, err)
	record, err := other.Get(ctx, "other-record")
	require.NoError(t, err)
	assert.Equal(t, "other-secret", string(record.Secret()), "and the other plugin reads its own")
	record.Wipe()
}

// openCount counts how often the custody is asked for a key.
type openCount struct {
	keycustody.Custody
	opens *atomic.Int32
}

func (c openCount) Open(ctx context.Context, scope keycustody.KeyID) (keycustody.Key, error) {
	c.opens.Add(1)
	return c.Custody.Open(ctx, scope)
}

// A keystore that did not answer within the start's budget is not asked again before the window: the start does not wait for it
// a second time. The budget here is over before the start begins.
func TestTheStartDoesNotAskAKeystoreAgainThatDidNotAnswerIt(t *testing.T) {
	profile := resolveDevelopment(t, t.TempDir())
	logger, _ := recordingLogger()
	service, err := appstate.New(appstate.WithRoot(profile.Descriptor.StateRoot), appstate.WithFlock(false))
	require.NoError(t, err)
	t.Cleanup(func() { _ = service.Close() })
	manager := plugin.NewManager(logger, service.RootDir(), service.Plugins(), nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	manager.SetPluginStateReleaser(service.ReleasePluginRoots)
	plantRecords(t, profile.Descriptor, service.RootDir(), "flux")
	selected, refused := credentialCustody(profile.Descriptor, service.RootDir())
	require.Empty(t, refused)
	opens := &atomic.Int32{}
	over, cancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer cancel()

	wireCredentialStoreWith(over, manager, openCount{Custody: selected, opens: opens}, "", service.RootDir(), logger)
	require.NoError(t, manager.Initialize(context.Background()))

	assert.Zero(t, opens.Load())
}

// The instance's own kind decides who answers a grant, as it decides the key custody (TestCredentialCustodyFollowsTheKindOfTheInstance).
func TestTheApproverOfAnInstanceFollowsItsKind(t *testing.T) {
	home := t.TempDir()
	handWritten := resolveDevelopment(t, home).Descriptor
	handWritten.Channel = "stable"
	for name, row := range map[string]struct {
		descriptor  devcontract.InstanceDescriptor
		development bool
	}{
		"a development instance":                        {resolveDevelopment(t, home).Descriptor, true},
		"a stable production instance":                  {resolveProduction(t, home, "stable").Descriptor, false},
		"a nightly production instance":                 {resolveProduction(t, home, "nightly").Descriptor, false},
		"a feature-channel production instance":         {resolveProduction(t, home, "feature-abc").Descriptor, false},
		"a descriptor that says development and is not": {handWritten, false},
	} {
		require.Equal(t, row.development, developmentInstance(row.descriptor), name)
	}
}
