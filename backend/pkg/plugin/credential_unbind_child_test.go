package plugin

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The bindings of a connection follow its ID, and an ID is used again (the Kubernetes plugin names a connection after its kubeconfig
// context): a connection that is removed has its bindings removed with it, also when the store cannot be read at that moment, which
// the keychain being locked makes it. These tests run the removal through the real controller, over a real store and the real plugin
// process, and then create a connection under the same ID and start it (credential_unbind.go).

const (
	// unbindListName is the name of the list of removals owed in the state root, as the files of an instance are told apart by it.
	unbindListName = "credentials.unbind"
	// unbindTestHeader is the first line of that list, as its form says it.
	unbindTestHeader = "omniview-credentials-unbind 1\n"
)

// keychainCustody is a custody that answers as the login keychain of a person does. While it is locked, a call that may not prompt is
// answered "locked" at once, and a call that may raises a dialog, which the person answers by unlocking the keychain when answers is set
// and declines otherwise. dialogs counts the dialogs that were raised: nothing that no person asked for raises one.
type keychainCustody struct {
	keycustody.Custody
	mu      sync.Mutex
	locked  bool
	answers bool
	dialogs int
}

func (k *keychainCustody) lock() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.locked = true
}

func (k *keychainCustody) unlock() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.locked = false
}

// raised is how many dialogs were raised since the last call of forgetDialogs.
func (k *keychainCustody) raised() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.dialogs
}

// forgetDialogs drops what was counted, so that what a test does to get ready is not counted.
func (k *keychainCustody) forgetDialogs() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.dialogs = 0
}

func (k *keychainCustody) Open(ctx context.Context, scope keycustody.KeyID) (keycustody.Key, error) {
	k.mu.Lock()
	if k.locked && keycustody.PromptsAllowed(ctx) {
		k.dialogs++
		k.locked = !k.answers
	}
	locked := k.locked
	k.mu.Unlock()
	if locked {
		return keycustody.Key{}, keycustody.ErrLocked
	}
	return k.Custody.Open(ctx, scope)
}

// unbindOnDisk is the lines that the list of removals owed holds on the disk, and nothing when there is no file. What is on the disk is
// held to the form: the lines that it names, made into a list by the helper of these tests, are the bytes of the file.
func unbindOnDisk(t *testing.T, root string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, unbindListName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	require.GreaterOrEqual(t, len(lines), 3, "a list has a header, a line and a digest")
	entries := lines[1 : len(lines)-1]
	require.Equal(t, owedWithDigest(unbindTestHeader+strings.Join(entries, "\n")+"\n"), data, "the list on the disk is the form of the lines it names")
	return entries
}

// requireNoCredentialFileHolds requires that no file of the credential store, and of the lists beside it, in the state root holds the
// text in the clear. The other files of the state root are the plugins' own.
func requireNoCredentialFileHolds(t *testing.T, root, text string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "credentials.") {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(root, entry.Name()))
		require.NoError(t, readErr)
		require.False(t, bytes.Contains(data, []byte(text)), "%s holds the text in the clear", entry.Name())
	}
}

// A connection that is removed while the store cannot be read has the removal of its bindings owed, and a connection that is created under
// its ID is never started on them: it is refused while the store cannot be read, and it starts with none once it can. The bindings of the
// plugin's other connections are as they were, and the keychain was never asked to prompt. The host may have started again in between.
func TestAConnectionCreatedUnderTheIDOfOneRemovedWhileTheStoreWasLockedStartsWithNoneOfItsBindings(t *testing.T) {
	for name, hostStartsAgain := range map[string]bool{"in the run that removed the first": false, "after the host started again": true} {
		t.Run(name, func(t *testing.T) {
			c := newBindingChain(t)
			one, two := c.enter("secret-1"), c.enter("secret-2")
			c.set("conn-1", one)
			c.set("conn-2", two)
			require.NoError(t, c.start("conn-1"))
			root := c.cf.svc.Root()

			keychain := &keychainCustody{Custody: c.cf.custody, locked: true}
			c = c.restartWith(keychain) // The host starts with the keychain locked: it cannot read its store, and does not prompt.
			keychain.forgetDialogs()
			require.NoError(t, c.loadConnections())
			require.NoError(t, c.ctrl.RemoveConnection(c.hostContext(), credentialPluginID, "conn-1"), "the removal is not held up by the keychain")
			require.Len(t, unbindOnDisk(t, root), 1, "the removal of its bindings is owed, and written down where no store is needed")
			requireNoCredentialFileHolds(t, root, "conn-1")

			if hostStartsAgain {
				c = c.restartWith(keychain)
				keychain.forgetDialogs()
			}
			_, err := c.ctrl.ResetConnectionProfile(c.hostContext(), credentialPluginID, "conn-1")
			require.NoError(t, err, "a connection is created under the ID")
			requireCode(t, "CREDENTIAL_STORE_UNREADABLE", c.start("conn-1"))

			keychain.unlock()
			requireCode(t, "UNAUTHORIZED", c.start("conn-1"))
			attached := c.observer.attaches()
			require.NotEmpty(t, attached)
			require.Empty(t, attached[len(attached)-1].slots, "it was attached no source: nothing is bound to it")
			require.Empty(t, c.bindings("conn-1"), "and the record of what the removed one was bound to is gone")
			require.Equal(t, c.boundTo("conn-2", two), c.bindings(""), "the bindings of the other connections are as they were")
			require.Empty(t, unbindOnDisk(t, root), "nothing is owed any more")
			require.Zero(t, keychain.raised(), "and the keychain was never asked to prompt")
		})
	}
}

// A removal that the store could not make when a start settled it, because the store failed and not because it could not be read, keeps
// the start of the ID refused: the connection that is created under the ID is not started while the removal cannot be made.
func TestAConnectionRemovedWhoseRecordCouldNotBeRemovedIsNotStartedOnItsBindingsEither(t *testing.T) {
	c := newBindingChain(t)
	one := c.enter("secret-1")
	c.set("conn-1", one)
	require.NoError(t, c.start("conn-1"))
	c.hooks().hookDelete(func(string, func() error) error { return credentialstore.ErrIO })

	require.NoError(t, c.ctrl.RemoveConnection(c.hostContext(), credentialPluginID, "conn-1"))
	require.Len(t, unbindOnDisk(t, c.cf.svc.Root()), 1)
	_, err := c.ctrl.ResetConnectionProfile(c.hostContext(), credentialPluginID, "conn-1")
	require.NoError(t, err)
	requireCode(t, "CREDENTIAL_STORE_UNREADABLE", c.start("conn-1"))

	c.hooks().hookDelete(nil)
	requireCode(t, "UNAUTHORIZED", c.start("conn-1"))
	require.Empty(t, c.bindings("conn-1"))
	require.Empty(t, unbindOnDisk(t, c.cf.svc.Root()))
}

// A connection that is removed while the store can be read has its record removed by the next read of the plugin's bindings, and nothing
// is owed afterwards: a connection created under the ID starts with none.
func TestAConnectionRemovedWhileTheStoreCanBeReadLosesItsBindingsAndOwesNothing(t *testing.T) {
	c := newBindingChain(t)
	one := c.enter("secret-1")
	c.set("conn-1", one)
	require.NoError(t, c.start("conn-1"))

	require.NoError(t, c.ctrl.RemoveConnection(c.hostContext(), credentialPluginID, "conn-1"))

	require.Empty(t, c.bindings("conn-1"), "its binding went with it")
	require.Empty(t, unbindOnDisk(t, c.cf.svc.Root()), "and nothing is owed")
	_, err := c.ctrl.ResetConnectionProfile(c.hostContext(), credentialPluginID, "conn-1")
	require.NoError(t, err)
	requireCode(t, "UNAUTHORIZED", c.start("conn-1"))
	attached := c.observer.attaches()
	require.Empty(t, attached[len(attached)-1].slots)
}

// A connection whose configuration changes keeps its bindings: it is not removed, and nothing is owed.
func TestAChangeOfAConnectionsConfigurationKeepsItsBindingsAndOwesNothing(t *testing.T) {
	c := newBindingChain(t)
	one := c.enter("secret-1")
	c.set("conn-1", one)
	require.NoError(t, c.start("conn-1"))

	_, err := c.ctrl.SaveConnectionProfile(c.hostContext(), credentialPluginID,
		sdktypes.Connection{ID: "conn-1", Name: "conn-1", Data: map[string]any{"endpoint": "another"}}, nil)

	require.NoError(t, err)
	require.Equal(t, c.boundTo("conn-1", one), c.bindings("conn-1"), "its binding is as it was")
	require.Empty(t, unbindOnDisk(t, c.cf.svc.Root()), "and no removal is owed")
	require.NoError(t, c.start("conn-1"))
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check("conn-1"), "it runs on what it is bound to")
}

// A person's keychain dialog holds the credential records, for any plugin, for as long as it is open. The removal of a connection that the
// real controller makes is not held up by it, and what it owes is on the disk before the dialog is answered; once it is, the next read
// settles it, and the connection that is created under the ID starts with none of what the removed one was bound to.
func TestTheRemovalOfAConnectionThroughTheControllerIsNotHeldUpByAPersonsKeychainDialog(t *testing.T) {
	c := newBindingChain(t)
	one, two := c.enter("secret-1"), c.enter("secret-2")
	c.set("conn-1", one)
	c.set("conn-2", two)
	require.NoError(t, c.start("conn-1"))
	root := c.cf.svc.Root()
	keychain := &keychainCustody{Custody: c.cf.custody, locked: true, answers: true}
	c = c.restartWith(keychain)
	keychain.forgetDialogs()
	require.NoError(t, c.loadConnections())
	raised, answer := raiseDialogIn(t, c.records)
	listed := make(chan error, 1)
	go func() {
		_, err := c.pm.CredentialBindings(c.hostContext(), credentialPluginID, "")
		listed <- err
	}()
	receive(t, raised, "the dialog of the person's request")
	removal := make(chan error, 1)

	go func() { removal <- c.ctrl.RemoveConnection(c.hostContext(), credentialPluginID, "conn-1") }()

	require.NoError(t, receive(t, removal, "the removal of the connection, while the dialog is open"))
	require.Len(t, unbindOnDisk(t, root), 1, "and it is on the disk: a host that quits now does not lose it")
	answer()
	require.NoError(t, receive(t, listed, "the listing that the person asked for"))
	require.Equal(t, c.boundTo("conn-2", two), c.bindings(""), "the bindings of the other connection are as they were, and the removed one's are gone")
	_, err := c.ctrl.ResetConnectionProfile(c.hostContext(), credentialPluginID, "conn-1")
	require.NoError(t, err)
	requireCode(t, "UNAUTHORIZED", c.start("conn-1"))
	attached := c.observer.attaches()
	require.Empty(t, attached[len(attached)-1].slots, "it was attached no source: nothing is bound to it")
	require.Empty(t, unbindOnDisk(t, root))
}

// installCredentialAmbientPluginWithoutTheCapability is installCredentialAmbientPlugin for a plugin whose manifest declares the resource
// capability and not the credential capability: it is launched and spoken to as it was before the host could bind one.
func installCredentialAmbientPluginWithoutTheCapability(t *testing.T, pm *pluginManager) string {
	t.Helper()
	binary, err := os.Executable()
	require.NoError(t, err)
	shortSocketRoot(t, "cr-")
	pids := filepath.Join(t.TempDir(), "pids")
	t.Setenv(credentialChildBinary, binary)
	t.Setenv(credentialAmbientEnv, "1")
	t.Setenv(credentialChildPIDEnv, pids)
	installPluginFixture(t, pm, credentialPluginID, []string{"resource"}, true)
	writePluginFixture(t, filepath.Join(pm.pluginsRoot.ResolvePath(credentialPluginID), "bin"),
		pluginFixtureRunsTestBinary(credentialChildBinary, "TestCredentialBindingAmbientChildProcess"))
	t.Cleanup(func() {
		for _, pid := range pidsIn(t, pids) {
			killProcess(pid)
		}
	})
	return pids
}

// A plugin that holds no record of bindings owes nothing when a connection of it is removed through the real controller, which the host
// knows from the listing that it made when it started; a plugin whose manifest declares no credential capability is no exception either way:
// when the listing could not be made (the keychain was locked), the host does not know, and the removal is written down.
func TestTheRemovalOfAConnectionOfAPluginWithoutTheCredentialCapabilityIsSkippedOnlyWhenTheHostKnowsItHoldsNoRecord(t *testing.T) {
	for name, locked := range map[string]bool{"the listing was made": false, "the listing could not be made": true} {
		t.Run(name, func(t *testing.T) {
			cf := newCredentialStoreFixtureFor(t)
			c := &bindingChain{attachChain: &attachChain{t: t}, cf: cf, ambient: true}
			c.wire(cf.pm, cf.store, cf.custody)
			c.pids = installCredentialAmbientPluginWithoutTheCapability(t, c.pm)
			c.created = filepath.Join(t.TempDir(), "created")
			t.Setenv(credentialChildCreatedEnv, c.created)
			cf.put(t, "another-plugin", "another-credential", "another-secret")
			require.FileExists(t, filepath.Join(cf.svc.Root(), storeFileName), "the store has a file")
			if locked {
				unlock := c.lock() // and it cannot be read when the host starts
				defer unlock()
			}
			c.pm.settleOwedAtStart(t.Context())
			c.load()
			require.NoError(t, c.loadConnections())

			require.NoError(t, c.ctrl.RemoveConnection(c.hostContext(), credentialPluginID, "conn-1"))

			if locked {
				require.FileExists(t, filepath.Join(cf.svc.Root(), unbindListName), "the host does not know what the plugin holds: the removal is owed")
				return
			}
			require.NoFileExists(t, filepath.Join(cf.svc.Root(), unbindListName), "nothing is owed for a plugin that holds no record")
			for _, record := range cf.sink.Records() {
				require.NotContains(t, record.Message, "credential bindings", "and the host says nothing of it")
				require.NotEqual(t, bindingRemovalNotRecorded, record.Message)
			}
		})
	}
}
