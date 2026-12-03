package plugin

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The plugins that the host refuses to start because it cannot find out what their connections are bound to are the ones that
// declare slots for credentials to take. A plugin that does not declare the credential capability has nothing bound to it and no
// bind: whatever the credential store is, it is started as it always was, with the real controller and a real plugin process, and
// the store is not looked at for it.

// installAmbientPluginWithoutCredential installs the plugin credentialPluginID as a process of the ambient child
// (credential_binding_ambient_child_test.go), whose manifest declares the resource capability and not the credential one, so that
// the host binds nothing to it though the process serves the capability. It returns the file that the process writes its id to.
func installAmbientPluginWithoutCredential(t *testing.T, pm *pluginManager) string {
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

// A start of a plugin that declares no credential capability goes through, for each way that the store can be unusable: its file
// cannot be read (for each state that a store is locked in), the custody is locked, the store cannot be opened, the list of erasures
// owed cannot be read. The connection is connected on what the plugin finds itself, the host says nothing of the store, and not a
// byte of the store file or of the list changes.
func TestAPluginThatDeclaresNoCredentialCapabilityIsStartedAsItAlwaysWasWhateverTheStateOfTheStore(t *testing.T) {
	cf := newCredentialStoreFixtureFor(t)
	c := &bindingChain{attachChain: &attachChain{t: t}, cf: cf, ambient: true}
	c.wire(cf.pm, cf.store, cf.custody)
	c.pids = installAmbientPluginWithoutCredential(t, c.pm)
	c.created = filepath.Join(t.TempDir(), "created")
	t.Setenv(credentialChildCreatedEnv, c.created)
	c.load()
	cf.put(t, "another-plugin", "a-token", "the-secret-of-another-plugin")
	_, bound := c.pm.credentialBinds.processes[credentialPluginID]
	require.False(t, bound, "the plugin has no bind: its manifest does not declare the capability")
	require.False(t, c.pm.HoldsCredentialSources(credentialPluginID))
	before := cf.storeBytes(t)

	// startsAsItWas starts each of the plugin's connections, and stops it again, for the host as it is now, with nothing of the
	// plugin's bindings in memory, as it is for the first start of a run of the host.
	rounds := 0
	startsAsItWas := func(t *testing.T, what string) {
		t.Helper()
		rounds++
		c.pm.forgetCredentialBindings(credentialPluginID)
		for _, connection := range credentialConsumerConnections() {
			require.NoError(t, c.start(connection), "%s: the start of %s", what, connection)
			require.Equal(t, "ambient", c.check(connection), "%s: it runs on what the plugin finds itself", what)
			require.Equal(t, sdktypes.ConnectionStatusConnected, c.stateOf(connection).Readiness, "%s: and is connected", what)
			require.NoError(t, c.stop(connection))
		}
	}
	startsAsItWas(t, "a store that can be read")

	for _, row := range unreadableStoreRows() {
		custody, restore := row.damage(t, cf)
		store := cf.open(t, custody)
		require.Equal(t, row.want, store.State())
		c.setHeld(store, custody)

		startsAsItWas(t, row.name)

		restored := restore()
		c.setHeld(cf.open(t, restored), restored)
	}

	cf.custody.fail(keycustody.ErrLocked)
	locked := cf.open(t, cf.custody)
	c.setHeld(locked, cf.custody)
	startsAsItWas(t, "the custody is locked")
	cf.custody.fail(nil)
	c.setHeld(cf.open(t, cf.custody), cf.custody)

	opened := c.records.storeFor
	c.records.storeFor = func(context.Context) (recordStore, error) { return nil, errors.New("the store cannot be opened") }
	startsAsItWas(t, "the store cannot be opened")
	c.records.storeFor = opened

	list := filepath.Join(cf.svc.Root(), owedFile)
	require.NoError(t, os.WriteFile(list, []byte("this is not a list"), 0o600))
	startsAsItWas(t, "the list of erasures owed cannot be read")
	require.NoError(t, os.Remove(list))

	require.True(t, bytes.Equal(before, cf.storeBytes(t)), "the store file is as it was")
	for _, record := range cf.sink.Records() {
		require.False(t, strings.HasPrefix(record.Message, "credential bindings"), "the host said nothing of the bindings of a plugin that has none: %s", record.Message)
	}
	require.Len(t, c.plugin(), rounds*len(credentialConsumerConnections()), "every start made its client")
}
