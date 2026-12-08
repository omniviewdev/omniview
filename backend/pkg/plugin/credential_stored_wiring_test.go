package plugin

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// What giving the manager the host's credential records (SetCredentialRecords) changes, and what it leaves as it was.

// credentialFilesOf is the files of the credential store in the state root: the store file, when it is there, and the file that
// its stores lock to take turns, which is there as soon as the store is open.
func credentialFilesOf(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), credentialStoreFile) {
			names = append(names, entry.Name())
		}
	}
	return names
}

func TestTheManagersStoredCredentialsAreTheLeaseSourceOfItsBindsAndAreCheckedAgainstWhatItsBindPinned(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	fake := &credentialClientFake{inventory: storedInventory(credentialPluginID)}
	installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(fake) })
	require.Nil(t, pm.StoredCredentials(), "until the host gives its records there are no stored credentials")
	require.Nil(t, pm.credentialBinds.source, "and no lease source")

	pm.SetCredentialRecords(newStoredFixture(t).records)

	stored := pm.StoredCredentials()
	require.NotNil(t, stored)
	router, ok := pm.credentialBinds.source.(*credentialRouter)
	require.True(t, ok, "the lease source of every bind is the router of the host's two sources")
	require.Same(t, stored, router.stored, "and the credentials that a user entered are what it gets their leases from")
	enter := NewCredential{Type: tokenOf(credentialPluginID), Label: "the token", Material: tokenMaterial("secret-1")}
	_, err := stored.Create(t.Context(), credentialPluginID, enter)
	require.ErrorIs(t, err, ErrCredentialPluginNotBound, "a plugin that has no bind has no declarations to check a credential against")

	_, err = pm.LoadPlugin(credentialPluginID, nil)
	require.NoError(t, err)
	id, err := stored.Create(t.Context(), credentialPluginID, enter)
	require.NoError(t, err, "the declarations that its bind pinned are what a credential is checked against")
	_, err = stored.Create(t.Context(), credentialPluginID, NewCredential{
		Type: tokenOf(credentialPluginID), Label: "the token", Material: material(map[string]string{"token": "t", "other": "x"}),
	})
	require.ErrorIs(t, err, ErrCredentialInvalid)

	require.NoError(t, pm.UnloadPlugin(credentialPluginID))
	pm.credentialBinds.stopping.Wait()
	_, err = stored.Create(t.Context(), credentialPluginID, enter)
	require.ErrorIs(t, err, ErrCredentialPluginNotBound, "the pin goes with the bind")
	infos, err := stored.List(t.Context(), credentialPluginID)
	require.NoError(t, err)
	require.Len(t, infos, 1, "and what was entered stays")
	require.Equal(t, id, infos[0].ID)
}

// lifecycleOfAPluginThatDeclaresCredentials is what the host does and says from the load of a plugin that declares the credential
// capability to its unload: each call it makes to the plugin's client, how it attached and what it told, the events and the
// messages that it logged, with the part of each that differs from run to run (paths, times, ids) left out.
func lifecycleOfAPluginThatDeclaresCredentials(t *testing.T, wired bool) []string {
	t.Helper()
	pm, recorder, logs := newCredentialBindManager(t)
	fake := &credentialClientFake{inventory: storedInventory(credentialPluginID)}
	installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(fake) })
	var root string
	if wired {
		f := newStoredFixture(t)
		root = f.svc.Root()
		pm.SetCredentialRecords(f.records)
	}
	_, err := pm.LoadPlugin(credentialPluginID, nil)
	require.NoError(t, err)
	process := requireBoundCredential(t, pm, credentialPluginID)
	lines := []string{"attached sets: " + string(rune('0'+len(process.attached)))}
	require.NoError(t, pm.UnloadPlugin(credentialPluginID))
	pm.credentialBinds.stopping.Wait()

	fake.mu.Lock()
	lines = append(lines, "client calls: "+strings.Join(fake.calls, ","), "attaches: "+string(rune('0'+len(fake.attached))))
	lines = append(lines, "stops and fences: "+string(rune('0'+fake.stops))+string(rune('0'+fake.fences)))
	fake.mu.Unlock()
	for _, event := range recorder.getEvents() {
		lines = append(lines, "event: "+event.event)
	}
	for _, entry := range logs.logs.All() {
		lines = append(lines, "log: "+entry.Level.String()+" "+entry.Message)
	}
	if wired {
		require.Equal(t, []string{credentialStoreFile + ".lock"}, credentialFilesOf(t, root),
			"with nothing stored the store has only its lock file in the state root")
	}
	return lines
}

func TestWiringTheStoredCredentialsChangesNothingOfWhatTheHostDoesForAPluginWhileNothingIsStored(t *testing.T) {
	before := lifecycleOfAPluginThatDeclaresCredentials(t, false)
	require.Contains(t, before, "client calls: negotiate,declarations,serve", "the transcript is not empty")

	after := lifecycleOfAPluginThatDeclaresCredentials(t, true)

	require.Equal(t, before, after, "the host loads, binds, attaches nothing and unloads as it did")
	require.False(t, slices.ContainsFunc(after, func(line string) bool { return strings.HasPrefix(line, "attaches: ") && line != "attaches: 0" }))
}

func TestTheStoreFileComesWithTheFirstCredentialAndNotBefore(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := t.Context()
	require.Equal(t, []string{credentialStoreFile + ".lock"}, credentialFilesOf(t, f.svc.Root()), "an open store has only its lock file")

	infos, err := f.stored.List(ctx, storedPluginA)
	require.NoError(t, err)
	require.Empty(t, infos)
	_, err = f.lease(storedPluginA, "nothing")
	require.Error(t, err)
	require.ErrorIs(t, f.stored.Delete(ctx, storedPluginA, "nothing"), ErrCredentialNotFound)
	require.Equal(t, []string{credentialStoreFile + ".lock"}, credentialFilesOf(t, f.svc.Root()), "reading and deleting what is not there write nothing")

	f.createToken(storedPluginA, "secret-1")

	require.Equal(t, []string{credentialStoreFile, credentialStoreFile + ".lock"}, credentialFilesOf(t, f.svc.Root()))
}
