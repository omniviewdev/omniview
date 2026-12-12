//go:build darwin && !ios && cgo && !server

package keycustody

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests of this file call the operating system's keychain. They are skipped unless the environment says OMNIVIEW_KEYCHAIN_TEST=1,
// because the first of them makes an item in the login keychain of the user who runs them, and removes it again: it has a name of its
// own for each run (the state root of the instance is a directory of the test), and the custody is its own. The others make a keychain
// of their own in a temporary directory, with the security tool, and delete it afterwards. Every call into the keychain is made under
// WithoutPrompts, so that none of these tests can wait for a person.
const keychainTestEnvironment = "OMNIVIEW_KEYCHAIN_TEST"

func requireKeychainTest(t *testing.T) {
	t.Helper()
	if os.Getenv(keychainTestEnvironment) != "1" {
		t.Skip("calls the operating system's keychain: set " + keychainTestEnvironment + "=1 to run it")
	}
}

// securityTool runs the security command and returns what it printed.
func securityTool(t *testing.T, arguments ...string) string {
	t.Helper()
	output, err := exec.Command("security", arguments...).CombinedOutput()
	require.NoError(t, err, "security %v: %s", arguments[:1], output)
	return string(output)
}

func TestTheKeychainCustodyKeepsItsKeysInTheLoginKeychainOfTheUser(t *testing.T) {
	requireKeychainTest(t)
	ctx := WithoutPrompts(context.Background())
	marker := newProductionMarker(t, "feature-keychain-test")
	custody := ForProduction(marker)
	require.Equal(t, KindMacOSKeychain, custody.Kind())
	scope := NewKeyID()
	t.Cleanup(func() { _ = custody.Delete(ctx, scope) })

	created, err := custody.Create(ctx, scope)
	require.NoError(t, err, "a keychain that is locked or does not admit this program fails the test, and the item is not made")
	defer created.Destroy()

	t.Run("the item is the instance's and the scope's, in the login keychain", func(t *testing.T) {
		listing := securityTool(t, "find-generic-password", "-s", marker.service(), "-a", string(scope))

		assert.Contains(t, listing, "/Library/Keychains/login.keychain-db")
		assert.Contains(t, listing, `"svce"<blob>="`+marker.service()+`"`)
		assert.Contains(t, listing, `"acct"<blob>="`+string(scope)+`"`)
		assert.Contains(t, listing, `0x00000007 <blob>="`+marker.label()+`"`, "the label, which the tool prints under its attribute number")
	})
	t.Run("Open returns the key that Create made, and Create never replaces it", func(t *testing.T) {
		opened, openErr := custody.Open(ctx, scope)
		require.NoError(t, openErr)
		defer opened.Destroy()
		assert.True(t, bytes.Equal(copyOf(t, created), copyOf(t, opened)))
		assert.False(t, allZero(copyOf(t, opened)))

		second, createErr := custody.Create(ctx, scope)

		require.ErrorIs(t, createErr, ErrKeyExists)
		require.ErrorIs(t, second.With(func([]byte) error { return nil }), ErrDestroyed)
		again, openErr := custody.Open(ctx, scope)
		require.NoError(t, openErr)
		defer again.Destroy()
		assert.True(t, bytes.Equal(copyOf(t, created), copyOf(t, again)), "the key is the one that was made first")
	})
	t.Run("the key is found whatever HOME the process has", func(t *testing.T) {
		// The default keychain is looked for under HOME, and a process with another one would be told that a key that is there is
		// gone. The custody opens the login keychain by its file, and is not told so.
		t.Setenv("HOME", t.TempDir())

		opened, openErr := custody.Open(ctx, scope)

		require.NoError(t, openErr)
		defer opened.Destroy()
		assert.True(t, bytes.Equal(copyOf(t, created), copyOf(t, opened)))
	})
	t.Run("a keychain that cannot be opened never takes the item in its place", func(t *testing.T) {
		// SecItemAdd given a keychain that is not there makes the item in the default keychain, and a search of one that is not there
		// finds nothing. The custody checks the keychain first: it answers unavailable, and the login keychain has no such item.
		other := NewKeyID()
		t.Cleanup(func() { _ = custody.Delete(ctx, other) })
		absent, absentErr := newKeychain(systemKeychain{path: filepath.Join(t.TempDir(), "absent.keychain-db")}, marker, newGate())
		require.NoError(t, absentErr)

		_, createErr := absent.Create(ctx, other)
		_, openErr := absent.Open(ctx, other)

		require.ErrorIs(t, createErr, ErrUnavailable)
		require.ErrorIs(t, openErr, ErrUnavailable, "a keychain that is not there says nothing about a key: it is not a key that is gone")
		_, openErr = custody.Open(ctx, other)
		require.ErrorIs(t, openErr, ErrNoKey, "and the item was not made in the login keychain instead")
	})
	t.Run("Delete forgets the key, and a scope with none is not an error", func(t *testing.T) {
		require.NoError(t, custody.Delete(ctx, scope))
		require.NoError(t, custody.Delete(ctx, scope))

		_, openErr := custody.Open(ctx, scope)

		require.ErrorIs(t, openErr, ErrNoKey)
	})
}

func TestRegistryTokenRotatesInTheSystemKeychain(t *testing.T) {
	requireKeychainTest(t)
	adapter := systemKeychain{path: newPrivateKeychain(t)}
	store := &macRegistryTokens{
		keychain: keychain{api: adapter, gate: processGate, service: registryTokenService, label: registryTokenLabel},
		adapter:  adapter,
	}
	ctx := WithoutPrompts(t.Context())
	const account = "test-registry-account"
	require.NoError(t, store.Set(ctx, account, "first-registry-test-token"))
	require.NoError(t, store.Set(ctx, account, "second-registry-test-token"))
	got, err := store.Get(ctx, account)
	require.NoError(t, err)
	require.Equal(t, "second-registry-test-token", got)
	require.NoError(t, store.Delete(ctx, account))
	_, err = store.Get(ctx, account)
	require.ErrorIs(t, err, ErrNoKey)
}

// A keychain of the test's own: made with the security tool in a temporary directory, which has a password that protects nothing.
func newPrivateKeychain(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "omniview-keychain-test.keychain-db")
	securityTool(t, "create-keychain", "-p", "test", path)
	t.Cleanup(func() { _, _ = exec.Command("security", "delete-keychain", path).CombinedOutput() })
	securityTool(t, "set-keychain-settings", path)
	securityTool(t, "unlock-keychain", "-p", "test", path)
	return path
}

// How long a call that may not prompt is given before the test says that it waited for a person. Such a call is answered at once, so the
// time measures nothing: it is the bound that makes a call that waits at a dialog fail the test (and leave the dialog, to be dismissed)
// instead of hanging it.
const keychainDialogPatience = 30 * time.Second

// What the operating system answers for a keychain that is locked, which no fake can say: a key that is there is not gone, and
// nothing is asked of a person. A call that may not prompt does not ask a locked keychain for anything, so that it answers locked
// for an item that is not there as well: a locked keychain never says that a key is gone.
func TestAKeychainThatIsLockedIsLockedAndNeverAKeyThatIsGone(t *testing.T) {
	requireKeychainTest(t)
	ctx, cancel := context.WithTimeout(WithoutPrompts(context.Background()), keychainDialogPatience)
	defer cancel()
	path := newPrivateKeychain(t)
	custody, err := newKeychain(systemKeychain{path: path, ui: nil, lock: nil}, newProductionMarker(t, "feature-keychain-test"), newGate())
	require.NoError(t, err)
	scope := NewKeyID()
	created, err := custody.Create(ctx, scope)
	require.NoError(t, err)
	want := copyOf(t, created)
	before, status := systemInterface{}.allowed()
	require.Equal(t, errSecSuccess, status)

	securityTool(t, "lock-keychain", path)

	_, err = custody.Open(ctx, scope)
	require.ErrorIs(t, err, ErrLocked, "the key is there, and the keychain does not give it to a program that may not ask (the error of the context is a call that waited for a person)")
	_, err = custody.Create(ctx, NewKeyID())
	require.ErrorIs(t, err, ErrLocked, "an add is not asked of a person either")
	_, err = custody.Open(ctx, NewKeyID())
	require.ErrorIs(t, err, ErrLocked, "and an item that is not there is not said to be gone while the keychain is locked")
	after, _ := systemInterface{}.allowed()
	assert.Equal(t, before, after, "and the process's setting of whether the keychain may prompt is as it was")

	securityTool(t, "unlock-keychain", "-p", "test", path)

	opened, err := custody.Open(ctx, scope)
	require.NoError(t, err, "nothing was lost when the keychain was locked")
	assert.True(t, bytes.Equal(want, copyOf(t, opened)))
	_, err = custody.Open(ctx, NewKeyID())
	require.ErrorIs(t, err, ErrNoKey, "and an item that is not there is gone again, now that the keychain can be asked")
}

// Once a call that may prompt has been made to a keychain, a later call that may not prompt must still never show its unlock dialog
// when the keychain has locked since. Refusing prompts for the call does not stop it: the keychain keeps what the person's call
// obtained, and uses it when it is asked for an item while it is locked. So the call asks a locked keychain for nothing, answers
// locked at once, and the keychain works again when it is unlocked, with no restart of the process. A call that may prompt is not
// tried on the locked keychain here, because it would show the dialog.
func TestACallThatMayNotPromptNeverShowsTheUnlockDialogOfAKeychainThatLockedAfterAPersonsCall(t *testing.T) {
	requireKeychainTest(t)
	person := context.Background()
	quiet, cancel := context.WithTimeout(WithoutPrompts(context.Background()), keychainDialogPatience)
	defer cancel()
	path := newPrivateKeychain(t)
	custody, err := newKeychain(systemKeychain{path: path, ui: nil, lock: nil}, newProductionMarker(t, "feature-keychain-test"), newGate())
	require.NoError(t, err)
	scope := NewKeyID()
	created, err := custody.Create(person, scope)
	require.NoError(t, err, "the keychain is unlocked, so that the person's call makes no dialog")
	want := copyOf(t, created)
	opened, err := custody.Open(person, scope)
	require.NoError(t, err)
	opened.Destroy()

	securityTool(t, "lock-keychain", path)
	locked, lockStatus := systemLock{path: path}.locked()
	require.Equal(t, errSecSuccess, lockStatus)
	require.True(t, locked, "the keychain is locked before any call asks it for an item: reading its status asks nothing of a person")

	_, err = custody.Open(quiet, scope)
	require.ErrorIs(t, err, ErrLocked, "answered at once: the error of the context is a call that waited at the unlock dialog (dismiss it)")
	_, err = custody.Create(quiet, NewKeyID())
	require.ErrorIs(t, err, ErrLocked)
	require.NoError(t, quiet.Err(), "and the bound was not what ended any of them")

	securityTool(t, "unlock-keychain", "-p", "test", path)

	again, err := custody.Open(quiet, scope)
	require.NoError(t, err, "the keychain works again when it is unlocked, without a restart")
	assert.True(t, bytes.Equal(want, copyOf(t, again)))
}

// A delete removes the item of its own account and no other item of the service. The items are made in the order first, second,
// third and the later ones are deleted first: a delete that did not name the account would remove the first item that the service
// has, which is the earliest, so that deleting the earliest would not show it.
func TestADeleteRemovesTheItemOfItsAccountAndNoOtherItemOfTheService(t *testing.T) {
	requireKeychainTest(t)
	ctx := WithoutPrompts(context.Background())
	custody, err := newKeychain(systemKeychain{path: newPrivateKeychain(t), ui: nil}, newProductionMarker(t, "feature-keychain-test"), newGate())
	require.NoError(t, err)
	first, second, third := NewKeyID(), NewKeyID(), NewKeyID()
	for _, scope := range []KeyID{first, second, third} {
		key, createErr := custody.Create(ctx, scope)
		require.NoError(t, createErr)
		key.Destroy()
	}
	present := func(scope KeyID) bool {
		key, openErr := custody.Open(ctx, scope)
		if errors.Is(openErr, ErrNoKey) {
			return false
		}
		require.NoError(t, openErr)
		key.Destroy()
		return true
	}

	require.NoError(t, custody.Delete(ctx, third))

	assert.True(t, present(first), "the item of the first account is still there")
	assert.True(t, present(second), "and the item of the second")
	assert.False(t, present(third), "the item of the third is gone")

	require.NoError(t, custody.Delete(ctx, second))

	assert.True(t, present(first), "deleting the second leaves the first")
	assert.False(t, present(second))
	assert.False(t, present(third))
}
