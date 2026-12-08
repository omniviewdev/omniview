package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The edges of the reset of the credential store (credential_reset.go): what a decision to owe an erasure that was made before it does
// after it, what the sentences of a build with no keychain promise, what a watcher that fails does to it, and who waits behind it.

// lockedByAMissingKey makes the store that the host holds one that only a person can open: its key is missing from the custody.
func (f *resetFixture) lockedByAMissingKey(t *testing.T) {
	t.Helper()
	var row unreadableRow
	for _, candidate := range unreadableStoreRows() {
		if candidate.want == credentialstore.LockedKeyMissing {
			row = candidate
		}
	}
	custody, _ := row.damage(t, f.cf)
	f.custody = custody
	f.records.custody = custody.Kind()
	f.held = f.open(t.Context())
	require.Equal(t, credentialstore.LockedKeyMissing, f.held.State(), "precondition")
}

// lockedByAKeychain makes the store that the host holds one that a keychain that is locked keeps from being opened, which ends by itself.
func (f *resetFixture) lockedByAKeychain(t *testing.T) {
	t.Helper()
	f.cf.custody.fail(keycustody.ErrLocked)
	t.Cleanup(func() { f.cf.custody.fail(nil) })
	f.custody = f.cf.custody
	f.records.custody = f.custody.Kind()
	f.held = f.open(t.Context())
	require.Equal(t, credentialstore.LockedCustodyLocked, f.held.State(), "precondition")
}

// parkAfterTheStoreIsHad parks the next call of the records' source of stores once it has answered: an operation that has looked at the
// store, and holds nothing yet. Only that call is parked, and the others go through.
func (f *resetFixture) parkAfterTheStoreIsHad(t *testing.T) *parkedCall {
	t.Helper()
	parked := newParkedCall(t)
	var armed atomic.Bool
	armed.Store(true)
	source := f.records.storeFor
	f.records.storeFor = func(ctx context.Context) (recordStore, error) {
		store, err := source(ctx)
		if armed.CompareAndSwap(true, false) {
			parked.hold()
		}
		return store, err
	}
	return parked
}

// parkAtTheStateOfTheStore parks the next read of the state of a store, which an uninstall makes once its erase has answered, with the
// gate of the writes let go and the list not yet changed. Only that read is parked.
func (f *resetFixture) parkAtTheStateOfTheStore(t *testing.T) *parkedCall {
	t.Helper()
	parked := newParkedCall(t)
	var armed atomic.Bool
	armed.Store(true)
	f.hooks.hook("State", func() {
		if armed.CompareAndSwap(true, false) {
			parked.hold()
		}
	})
	return parked
}

// An erasure that an uninstall, or the rollback of an installation, decided to owe over a store that this installation cannot open is not
// put on the list after a reset has erased the store and the list: nothing of the world that was erased comes back, and no owner is
// written to a list that the reset made empty. The reset runs between the two, when the operation has looked at the store and holds
// nothing, and between its erase and the change of the list; and, in the other order, before the operation begins.
func TestWhatAnUninstallOrARollbackDecidedToOweIsNotOwedAfterAResetErasedTheStoreAndTheList(t *testing.T) {
	uninstall := func(f *resetFixture) error { return f.records.OnPluginUninstalled(t.Context(), resetPlugin) }
	rollback := func(f *resetFixture) error { return f.pm.eraseFailedInstall(t.Context(), resetPlugin) }
	cases := []struct {
		name string
		lock func(f *resetFixture, t *testing.T)
		run  func(f *resetFixture) error
	}{
		{"an uninstall over a key that is missing", (*resetFixture).lockedByAMissingKey, uninstall},
		{"the rollback of an installation over a key that is missing", (*resetFixture).lockedByAMissingKey, rollback},
		// The uninstall of a keychain that is locked stays incomplete and is tried again: it owes nothing. The rollback cannot, and owes.
		{"the rollback of an installation over a keychain that is locked", (*resetFixture).lockedByAKeychain, rollback},
	}
	for _, c := range cases {
		windows := map[string]func(f *resetFixture, t *testing.T) *parkedCall{
			"after it had the store":                      (*resetFixture).parkAfterTheStoreIsHad,
			"after its erase, before it changes the list": (*resetFixture).parkAtTheStateOfTheStore,
		}
		for window, park := range windows {
			t.Run(c.name+", the reset runs "+window, func(t *testing.T) {
				f := newResetFixture(t)
				f.fill()
				c.lock(f, t)
				parked := park(f, t)
				done := run(func() error { return c.run(f) })
				receive(t, parked.entered, "the operation has decided what it will owe, and holds nothing")

				_, err := f.reset()

				require.NoError(t, err)
				parked.release()
				require.NoError(t, receive(t, done, "the operation"), "it completes: what it was to owe was erased by the reset")
				f.requireFirstRun(false)
				assert.Empty(t, leftBehindReasons(t, f.cf.sink, resetPlugin), "it does not say that an erasure is owed")
				assert.Empty(t, owedRollbackLogs(f.cf.sink, resetPlugin), "nor does the rollback")
				assert.Equal(t, [][]any{nil}, f.told(EventCredentialStoreReset))
			})
		}
		t.Run(c.name+", the reset runs before it", func(t *testing.T) {
			f := newResetFixture(t)
			f.fill()
			c.lock(f, t)

			_, err := f.reset()
			require.NoError(t, err)

			require.NoError(t, c.run(f), "over the store that the reset left there is nothing to erase and nothing to owe")
			f.requireFirstRun(false)
			assert.Empty(t, leftBehindReasons(t, f.cf.sink, resetPlugin))
		})
	}
}

// A reset that did not finish has not erased what an erasure is owed over: the store file is still there, with the plugin's records in
// it, so the plugin is put on the list all the same. Only a reset that erased the store and the list is counted.
func TestAnErasureThatAnUninstallDecidedToOweIsStillOwedWhenTheResetBetweenDidNotFinish(t *testing.T) {
	f := newResetFixture(t)
	f.fill()
	f.lockedByAMissingKey(t)
	// A directory that is not empty at the name of the old file, which the store erases first: the one failure that a test can plant.
	blocker := filepath.Join(f.cf.svc.Root(), credentialStoreFile+".old")
	require.NoError(t, os.MkdirAll(filepath.Join(blocker, "inner"), 0o700))
	parked := f.parkAfterTheStoreIsHad(t)
	done := run(func() error { return f.records.OnPluginUninstalled(t.Context(), resetPlugin) })
	receive(t, parked.entered, "the uninstall has the store, and holds nothing")

	_, err := f.reset()

	assert.Equal(t, "CREDENTIAL_STORE_IO", asApp(t, err).Code, "the reset began and did not finish")
	assert.Contains(t, filesHolding(t, f.cf.svc.Root(), resetSentinel), credentialStoreFile, "the store file, with the plugin's records, is still there")
	parked.release()
	require.NoError(t, receive(t, done, "the uninstall"))
	assert.Contains(t, owedOnDisk(t, f.cf.svc.Root()), resetPlugin, "the plugin is owed: what it wrote is still in the store")
	assert.Len(t, leftBehindReasons(t, f.cf.sink, resetPlugin), 1, "and the uninstall says so")
}

// A decision to owe that is made with no reset between it and the list is put on the list, as it always was: the reset does not make
// the host forget what it owes afterwards.
func TestWhatAnUninstallOwesAfterAResetIsOnTheListAsItAlwaysWas(t *testing.T) {
	f := newResetFixture(t)
	f.fill()
	_, err := f.reset()
	require.NoError(t, err)
	f.requireFirstRun(false)
	// A store that was written after the reset, and cannot be opened since.
	f.cf.put(f.t, resetPlugin, "token-after", "after-"+resetSentinel)
	f.lockedByAMissingKey(t)

	require.NoError(t, f.records.OnPluginUninstalled(t.Context(), resetPlugin))

	assert.Equal(t, []string{resetPlugin}, owedOnDisk(t, f.cf.svc.Root()), "the plugin is owed: the store holds what it wrote after the reset")
	assert.Equal(t, []string{string(credentialstore.LockedKeyMissing)}, leftBehindReasons(t, f.cf.sink, resetPlugin))
}

// The sentences of the states that only a reset ends say what the reset erases and, where the host has a keychain, that the credentials can
// be entered again afterwards; where it has none, they say that the build cannot store credentials, which is what the status says after
// the reset too. The words follow the custody that the host has, for each of the six states.
func TestTheSentenceOfEachStateThatOnlyAResetEndsFollowsTheKeychainThatTheHostHasThroughTheService(t *testing.T) {
	f := newResetFixture(t)
	reasons := []StoredReason{
		StoredReasonKeyMissing, StoredReasonKindMismatch, StoredReasonDamaged, StoredReasonUnsupportedVersion, StoredReasonErasureOwed,
		StoredReasonOwedListUnreadable,
	}
	for _, kind := range []keycustody.Kind{keycustody.KindDevelopmentFile, keycustody.KindMacOSKeychain, keycustody.KindUnavailable} {
		f.records.custody = kind
		for _, reason := range reasons {
			app := asApp(t, f.svc.failure(&CredentialsUnavailableError{Reason: reason}))
			sentence := strings.ToLower(app.Detail)
			label := string(kind) + ", " + string(reason)
			assert.Contains(t, sentence, "erases every stored credential and binding of every plugin on this installation", label)
			if kind == keycustody.KindUnavailable {
				assert.Contains(t, sentence, "this build has no keychain, so it cannot store credentials", label)
				for _, promise := range []string{"enter them again", "enter them", "can then", "recover", "restore", "repair"} {
					assert.NotContains(t, sentence, promise, "a build that cannot store credentials is not promised what it cannot do: %s", label)
				}
				continue
			}
			assert.Contains(t, sentence, "enter them again", label)
			assert.NotContains(t, sentence, "cannot store credentials", label)
		}
		// What is not one of the six reads the same whatever the custody is.
		for _, reason := range []StoredReason{StoredReasonNoCustody, StoredReasonCustodyLocked, StoredReasonIO, StoredReasonUnavailable} {
			want := storedReasonWords()[reason]
			assert.Equal(t, want.sentence(""), asApp(t, f.svc.failure(&CredentialsUnavailableError{Reason: reason})).Detail, string(reason))
		}
	}
}

// The same, as a person meets it: a store file that is damaged is refused with the code of that, in the words of the host's keychain.
func TestAStoreThatIsDamagedIsRefusedInTheWordsOfTheKeychainThatTheHostHas(t *testing.T) {
	for kind, want := range map[keycustody.Kind]string{ //nolint:exhaustive // The two kinds that decide the words: a keychain that keeps credentials, and none.
		keycustody.KindDevelopmentFile: "you can then enter them again",
		keycustody.KindUnavailable:     "this build has no keychain, so it cannot store credentials",
	} {
		t.Run(string(kind), func(t *testing.T) {
			f := newResetFixture(t)
			f.fill()
			for _, row := range unreadableStoreRows() {
				if row.want == credentialstore.LockedDamaged {
					custody, _ := row.damage(t, f.cf)
					f.custody = custody
					f.held = f.open(t.Context())
				}
			}
			f.records.custody = kind

			_, err := f.svc.CreateCredential(t.Context(), resetPlugin, CreateCredentialRequest{
				Type: tokenOf(resetPlugin), Label: "refused", Material: materialOf(t, map[string]string{"token": "refused"}),
			})

			app := asApp(t, err)
			assert.Equal(t, "CREDENTIAL_STORE_DAMAGED", app.Code)
			assert.Contains(t, strings.ToLower(app.Detail), want)
		})
	}
}

// A watcher whose notification panics is told once, logged with a fixed reason and ended; the others are told, the reset finishes, and
// the next reset does not meet it again.
func TestAWatcherThatPanicsWhenItIsToldDoesNotBreakTheResetOrKeepTheOthersFromBeingTold(t *testing.T) {
	f := newResetFixture(t)
	s := f.fill()
	stored := f.pm.StoredCredentials()
	const watchers = 4
	told := make(chan credential.Replacement, 2*watchers)
	for range watchers {
		_, end, err := stored.Subscribe(t.Context(), who(resetPlugin), s.first, func(r credential.Replacement) { told <- r })
		require.NoError(t, err)
		t.Cleanup(end)
		_, end, err = stored.Subscribe(t.Context(), who(resetPlugin), s.first, func(credential.Replacement) { panic("a watcher that fails " + resetSentinel) })
		require.NoError(t, err)
		t.Cleanup(end)
	}

	status, err := f.reset()

	require.NoError(t, err, "a watcher that fails does not fail the reset")
	assert.True(t, status.Usable)
	assert.Len(t, f.told(EventCredentialStoreReset), 1, "the windows are told")
	for range watchers {
		assert.Equal(t, credential.Replacement{Revision: 2, Status: credential.StatusUnbound}, receive(t, told, "a watcher that does not fail"))
	}
	assert.Equal(t, credential.Replacement{Revision: 2, Status: credential.StatusUnbound}, receive(t, s.told, "the watcher of the fixture"))
	var failed []map[string]any
	for _, record := range f.cf.sink.Records() {
		if record.Message == credentialWatcherFailed {
			failed = append(failed, record.ToMap())
		}
	}
	require.Len(t, failed, watchers, "each watcher that failed is logged once")
	for _, line := range failed {
		assert.Equal(t, "panic", line["reason"], "with a fixed reason")
		assert.NotContains(t, toText(line), resetSentinel, "and nothing of what it said")
	}

	f.fill()
	_, err = f.reset()
	require.NoError(t, err, "a watcher that failed is ended: the next reset does not meet it")
	assert.Len(t, f.told(EventCredentialStoreReset), 2)
	failedAfter := 0
	for _, record := range f.cf.sink.Records() {
		if record.Message == credentialWatcherFailed {
			failedAfter++
		}
	}
	assert.Equal(t, watchers, failedAfter, "no watcher that failed was told again")
	assert.Empty(t, told, "and none that was told before was told again")
}

// A reset that began and did not finish is repeated on the store that it was made on, over a store that is locked, where each attempt
// would otherwise open a store of its own: the key that the erased file named is deleted by the repeat, and not left in the custody.
func TestAResetThatFailedAfterItBeganIsRepeatedOnTheStoreItWasMadeOnAndDeletesTheKeyThatItsFilesNamed(t *testing.T) {
	f := newResetFixture(t)
	f.fill()
	for _, row := range unreadableStoreRows() {
		if row.want == credentialstore.LockedDamaged {
			custody, _ := row.damage(t, f.cf)
			f.custody = custody
			f.held = f.open(t.Context())
		}
	}
	require.Equal(t, credentialstore.LockedDamaged, f.held.State(), "precondition: a store that is locked, so that each attempt opens one of its own")
	blocker := filepath.Join(f.cf.svc.Root(), owedFile)
	require.NoError(t, os.RemoveAll(blocker))
	require.NoError(t, os.MkdirAll(filepath.Join(blocker, "inner"), 0o700))

	_, err := f.reset()

	require.Equal(t, "CREDENTIAL_STORE_IO", asApp(t, err).Code)
	keys, globErr := filepath.Glob(filepath.Join(f.cf.svc.Root(), developmentKeyPrefix+"*"))
	require.NoError(t, globErr)
	require.Len(t, keys, 1, "the key that the erased file named is still there")
	require.NoError(t, os.RemoveAll(blocker))

	_, err = f.reset()

	require.NoError(t, err)
	f.requireFirstRun(false)
}

// What waits behind a reset gives up when its own context ends: it holds nothing, answers that it gave up, and the reset, which is held
// up in the store the whole while, is not disturbed.
func TestWhatWaitsBehindAResetGivesUpWhenItsOwnContextEnds(t *testing.T) {
	waiters := []struct {
		name string
		run  func(ctx context.Context, f *resetFixture, s resetHolds) error
	}{
		{"a lease", func(ctx context.Context, f *resetFixture, s resetHolds) error {
			lease, err := f.pm.StoredCredentials().Lease(ctx, who(resetPlugin), s.first)
			if err == nil {
				lease.Wipe()
			}
			return err
		}},
		{"a list of credentials", func(ctx context.Context, f *resetFixture, _ resetHolds) error {
			_, err := f.svc.ListCredentials(ctx, resetPlugin)
			return err
		}},
		{"the status of the store", func(ctx context.Context, f *resetFixture, _ resetHolds) error {
			if f.svc.GetCredentialStoreStatus(ctx) == (CredentialStoreStatus{Usable: false, Reason: StoredReasonUnavailable, Recovery: StoreRecoveryRetry}) {
				return ctx.Err() // What a status that could not be told says: the caller gave up.
			}
			return nil
		}},
		{"a change of a binding", func(ctx context.Context, f *resetFixture, s resetHolds) error {
			_, err := f.pm.SetCredentialBinding(ctx, resetPlugin, "conn-1", "api", s.second, BindingApplyAtNextStart)
			return err
		}},
		{"the settlement of an erasure that is owed", func(ctx context.Context, f *resetFixture, _ resetHolds) error {
			return f.records.settleOwner(ctx, "owed-"+resetSentinel)
		}},
	}
	f := newResetFixture(t)
	s := f.fill()
	held := newParkedCall(t)
	f.hooks.hook("Reset", held.hold)
	resetEnded := run(func() error { _, err := f.reset(); return err })
	receive(t, held.entered, "the reset is inside the store")
	f.hooks.hook("Reset", nil)

	for _, waiter := range waiters {
		ctx, cancel := context.WithCancel(t.Context())
		answered := run(func() error { return waiter.run(ctx, f, s) })
		waitsInside(t, "(*writeGate).enter", "select")

		cancel()

		err := receive(t, answered, waiter.name)
		var app *apperror.AppError
		require.True(t, errors.Is(err, context.Canceled) || (errors.As(err, &app) && app.Type == apperror.TypeCancelled),
			"%s gives up when its context ends: %v", waiter.name, err)
		select {
		case ended := <-resetEnded:
			t.Fatalf("the reset ended while %s waited for it: %v", waiter.name, ended)
		default:
		}
	}

	held.release()
	require.NoError(t, receive(t, resetEnded, "the reset"))
	f.requireFirstRun(false)
}

// A watcher that read the store before a reset and registers after it is not registered on a credential that was erased: the reset
// counts as a change for the subscriptions that are being made, which read the store again and find the credential gone.
func TestASubscriptionThatReadTheStoreBeforeAResetAndWouldRegisterAfterItWatchesNothing(t *testing.T) {
	f := newResetFixture(t)
	s := f.fill()
	stored := f.pm.StoredCredentials()
	var armed atomic.Bool
	armed.Store(true)
	held := newParkedCall(t)
	f.hooks.hookAfter("Get", func() {
		if armed.CompareAndSwap(true, false) {
			held.hold()
		}
	})
	subscribed := run(func() error {
		_, end, err := stored.Subscribe(t.Context(), who(resetPlugin), s.second, func(credential.Replacement) {})
		if err == nil {
			end()
		}
		return err
	})
	receive(t, held.entered, "the subscription has read the credential, which is there")

	_, err := f.reset()
	require.NoError(t, err)
	held.release()

	require.ErrorIs(t, receive(t, subscribed, "the subscription"), credentialhost.ErrNotConfigured, "it reads again, and finds nothing")
	stored.mu.Lock()
	defer stored.mu.Unlock()
	assert.Empty(t, stored.watching[s.second], "nothing watches a credential that is gone")
}

// A connection that was refused for a binding record that cannot be read is refused no more once a reset has erased the record: the table
// does not remember what it read of records that are gone.
func TestAConnectionRefusedForARecordThatCannotBeReadIsStartedOnceAResetErasedIt(t *testing.T) {
	f := newResetFixture(t)
	s := f.fill()
	const foreign = "conn-foreign"
	view, err := f.records.OwnerView(t.Context(), resetPlugin)
	require.NoError(t, err)
	require.NoError(t, view.Put(t.Context(), credentialstore.Record{
		ID: bindingRecordID(resetPlugin, foreign), Kind: credentialstore.KindBinding, Meta: map[string]string{"format": "3"},
	}.WithSecret(encodeBindingSecret(foreign, map[string]credentialhost.CredentialID{"api": s.first}, nil))))
	f.pm.forgetCredentialBindings(resetPlugin) // The table is read again at the next start, as it is at the first start of a run.
	require.Equal(t, resource.ErrCredentialRequired, f.attach(resetPlugin, foreign, 0), "precondition: the record cannot be read, and the start is refused")

	_, err = f.reset()

	require.NoError(t, err)
	require.NoError(t, f.attach(resetPlugin, foreign, 0), "the record is gone, and nothing is bound to the connection")
	assert.Empty(t, f.attached(resetPlugin)[0].slots)
}

// The confirmation is the name that the method documents, exactly: a name in another case is not it.
func TestAResetIsNotAskedForByTheNameInAnotherCase(t *testing.T) {
	f := newResetFixture(t)
	f.fill()
	name := string(CredentialStoreEraseEverything)
	variants := []string{strings.ToUpper(name), strings.ToUpper(name[:1]) + name[1:], strings.ReplaceAll(name, "-", "_")}
	for _, given := range variants {
		require.NotEqual(t, name, given, "the variant is not the name")

		_, err := f.svc.ResetCredentialStore(t.Context(), CredentialStoreErasure(given))

		var app *apperror.AppError
		require.ErrorAs(t, err, &app, given)
		assert.Equal(t, "CREDENTIAL_RESET_NOT_CONFIRMED", app.Code, given)
	}
	f.requireOnDisk()
	assert.Empty(t, f.told(EventCredentialStoreReset))
	assert.Empty(t, f.hooks.beside(), "the store was not asked for anything")
}
