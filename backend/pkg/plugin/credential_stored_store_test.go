package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// What the stored credentials do over the store as it is, and as it fails: a restart, a store that cannot be read in each of
// the ways that it can not, an erasure that an uninstall owed, a list of those that cannot be relied on, an uninstall, a store
// whose writes are held up or fail, and the changes of one credential made at once.

func TestCredentialsRevisionsAndTheNeedsAttentionStatusSurviveARestartAndNeverGoBackwards(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := context.Background()
	id := f.createToken(storedPluginA, "secret-one")
	_, err := f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("secret-two"))
	require.NoError(t, err)
	_, err = f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("secret-three"))
	require.NoError(t, err)
	lease, err := f.lease(storedPluginA, id)
	require.NoError(t, err)
	require.NoError(t, f.stored.Reject(ctx, who(storedPluginA), id, lease.Handle, lease.Revision))
	f.stored.Release(lease)
	gone := f.createToken(storedPluginA, "secret-gone")
	require.NoError(t, f.stored.Delete(ctx, storedPluginA, gone))
	before := f.info(storedPluginA, id)
	require.EqualValues(t, 4, before.Revision, "made at 1, replaced twice and then marked")
	require.Equal(t, CredentialNeedsAttention, before.Status)

	// The host starts again over the same files: a new store, new records, nothing in memory.
	f.start()

	after := f.info(storedPluginA, id)
	require.Equal(t, before, after, "what a restart keeps is everything that was listed, the times included")
	_, err = f.lease(storedPluginA, id)
	require.ErrorIs(t, err, credentialhost.ErrSignInRequired, "the status survived")
	next, err := f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("secret-four"))
	require.NoError(t, err)
	require.EqualValues(t, 5, next, "and the revision goes on from where it was")
	revision, text := f.leased(storedPluginA, id, "token")
	require.EqualValues(t, 5, revision)
	require.Equal(t, "secret-four", text)

	f.start()
	require.EqualValues(t, 5, f.info(storedPluginA, id).Revision)
	_, err = f.lease(storedPluginA, gone)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "a credential that was deleted stays deleted")
	fresh := f.createToken(storedPluginA, "secret-fresh")
	require.NotEqual(t, gone, fresh, "an id that was deleted is not made again")
	require.EqualValues(t, 1, f.info(storedPluginA, fresh).Revision, "and a credential that is made starts at 1 under an id nobody has seen")
	_, err = f.lease(storedPluginA, gone)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured)
}

// unavailableOf is the reason of the error that says that the store cannot be used, or fails.
func unavailableOf(t *testing.T, err error) StoredReason {
	t.Helper()
	var unavailable *CredentialsUnavailableError
	require.ErrorAs(t, err, &unavailable)
	require.ErrorIs(t, err, ErrCredentialsUnavailable)
	return unavailable.Reason
}

// requireEveryOperationAnswers requires that the API, the lease source and the subscription answer as decided while the store
// is in a state that the credentials survive: the API says why with the reason, and the source answers lease and subscribe with
// the class that the state calls for and current with no lease.
func requireEveryOperationAnswers(t *testing.T, f *storedFixture, id credentialhost.CredentialID, reason StoredReason, leaseAnswer error) {
	t.Helper()
	ctx := context.Background()

	_, leaseErr := f.lease(storedPluginA, id)
	require.ErrorIs(t, leaseErr, leaseAnswer)
	_, ok := f.stored.Current(ctx, who(storedPluginA), id)
	require.False(t, ok, "no lease is the current one")
	_, cancel, subscribeErr := f.stored.Subscribe(ctx, who(storedPluginA), id, func(credential.Replacement) {})
	require.Nil(t, cancel)
	require.ErrorIs(t, subscribeErr, leaseAnswer)
	rejectErr := f.stored.Reject(ctx, who(storedPluginA), id, []byte("a-handle-0123456789"), 1)
	if errors.Is(leaseAnswer, credentialhost.ErrNotConfigured) {
		require.NoError(t, rejectErr, "an absent credential has no lease to act on")
	} else {
		require.ErrorIs(t, rejectErr, leaseAnswer)
	}

	_, err := f.stored.List(ctx, storedPluginA)
	require.Equal(t, reason, unavailableOf(t, err))
	_, err = f.stored.Create(ctx, storedPluginA, NewCredential{Type: tokenOf(storedPluginA), Label: "l", Material: tokenMaterial("t")})
	require.Equal(t, reason, unavailableOf(t, err))
	_, err = f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("t"))
	require.Equal(t, reason, unavailableOf(t, err))
	require.Equal(t, reason, unavailableOf(t, f.stored.Rename(ctx, storedPluginA, id, "renamed")))
	require.Equal(t, reason, unavailableOf(t, f.stored.Delete(ctx, storedPluginA, id)))
}

func TestEachWayTheStoreCannotBeReadIsAnsweredAsDecidedAndTheCredentialsSurviveIt(t *testing.T) {
	reasons := map[credentialstore.State]StoredReason{
		credentialstore.Empty:                    "",
		credentialstore.Ready:                    "",
		credentialstore.LockedCustodyLocked:      StoredReasonCustodyLocked,
		credentialstore.LockedNoCustody:          StoredReasonNoCustody,
		credentialstore.LockedKeyMissing:         StoredReasonKeyMissing,
		credentialstore.LockedKindMismatch:       StoredReasonKindMismatch,
		credentialstore.LockedDamaged:            StoredReasonDamaged,
		credentialstore.LockedUnsupportedVersion: StoredReasonUnsupportedVersion,
	}
	for _, row := range unreadableStoreRows() {
		t.Run(row.name, func(t *testing.T) {
			f := newStoredFixture(t, storedPluginA)
			id := f.createToken(storedPluginA, "secret-one")
			custody, restore := row.damage(t, f.cf)
			f.custody = custody
			f.start()
			require.Equal(t, row.want, f.store.State(), "the store is in the state of the row")

			// Nothing that a plugin or a sign-in can do ends it: the plugin is told that the host failed.
			requireEveryOperationAnswers(t, f, id, reasons[row.want], errStoredInternal)
			_, leaseErr := f.lease(storedPluginA, id)
			require.NotErrorIs(t, leaseErr, credentialhost.ErrNotConfigured, "the credential is not said to be absent")
			require.NotErrorIs(t, leaseErr, credentialhost.ErrSignInRequired, "and no sign-in is asked for")

			// The person puts it right, and the host opens the store again: what was stored is served.
			f.custody = restore()
			f.start()
			revision, text := f.leased(storedPluginA, id, "token")
			require.EqualValues(t, 1, revision)
			require.Equal(t, "secret-one", text)
		})
	}
}

func TestACustodyThatIsLockedIsASignInTheUserCanEndAndOneThatLaterIsLockedIsTheSame(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	id := f.createToken(storedPluginA, "secret-one")

	// The custody is locked while the store is open, which is a store that is ready and whose key cannot be had now.
	f.flaky.fail(keycustody.ErrLocked)
	requireEveryOperationAnswers(t, f, id, StoredReasonCustodyLocked, credentialhost.ErrSignInRequired)
	f.flaky.fail(nil)
	revision, text := f.leased(storedPluginA, id, "token")
	require.EqualValues(t, 1, revision)
	require.Equal(t, "secret-one", text, "the lock ended, and nothing was lost")

	// The custody is locked when the host starts, which is a store that stays locked until it is opened again.
	f.flaky.fail(keycustody.ErrLocked)
	f.start()
	require.Equal(t, credentialstore.LockedCustodyLocked, f.store.State())
	requireEveryOperationAnswers(t, f, id, StoredReasonCustodyLocked, credentialhost.ErrSignInRequired)
	f.flaky.fail(nil)
	_, err := f.lease(storedPluginA, id)
	require.ErrorIs(t, err, credentialhost.ErrSignInRequired, "a store that was opened locked stays locked")
	f.start()
	_, text = f.leased(storedPluginA, id, "token")
	require.Equal(t, "secret-one", text)

	// A custody that denies access is the same, and so is a context that ended, which keeps its own class.
	f.flaky.fail(keycustody.ErrLocked)
	ended, end := context.WithCancel(context.Background())
	end()
	_, err = f.stored.Lease(ended, who(storedPluginA), id)
	require.ErrorIs(t, err, context.Canceled, "a cancelled context is its own class, whatever the store would have said")
	expired, expire := context.WithTimeout(context.Background(), 0)
	defer expire()
	_, err = f.stored.Lease(expired, who(storedPluginA), id)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.ErrorIs(t, f.stored.Delete(ended, storedPluginA, id), context.Canceled, "and so is the API's")
	f.flaky.fail(nil)
}

func TestAnUninstallThatLeftAnErasureOwedRefusesTheNewInstallationTheOldRecordsAndTheSettlementErasesThem(t *testing.T) {
	f := newStoredFixture(t, storedPluginA, storedPluginB)
	ctx := context.Background()
	id := f.createToken(storedPluginA, "secret-of-a")
	other := f.createToken(storedPluginB, "secret-of-b")
	keyBack := func() func() keycustody.Custody {
		_, restore := unreadableStoreRows()[1].damage(t, f.cf) // The key is missing.
		return restore
	}()
	f.start()
	require.Equal(t, credentialstore.LockedKeyMissing, f.store.State())

	// Plugin A is uninstalled, and the store cannot be read: the uninstall completes, and its erasure is owed.
	require.NoError(t, f.records.OnPluginUninstalled(ctx, storedPluginA))
	require.Equal(t, []string{storedPluginA}, owedOnDisk(t, f.svc.Root()))

	// The same plugin ID is installed again. What the one before it left is not its to read, and it is told what it is told of a
	// credential that is not there; it can make none, and the API says why. Another plugin is refused as the store is.
	_, err := f.lease(storedPluginA, id)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured)
	_, ok := f.stored.Current(ctx, who(storedPluginA), id)
	require.False(t, ok)
	_, _, err = f.stored.Subscribe(ctx, who(storedPluginA), id, func(credential.Replacement) {})
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured)
	require.NoError(t, f.stored.Reject(ctx, who(storedPluginA), id, []byte("a-handle-0123456789"), 1))
	_, err = f.stored.List(ctx, storedPluginA)
	require.Equal(t, StoredReasonErasureOwed, unavailableOf(t, err))
	_, err = f.stored.Create(ctx, storedPluginA, NewCredential{Type: tokenOf(storedPluginA), Label: "l", Material: tokenMaterial("t")})
	require.Equal(t, StoredReasonErasureOwed, unavailableOf(t, err))
	require.Equal(t, StoredReasonErasureOwed, unavailableOf(t, f.stored.Delete(ctx, storedPluginA, id)))
	_, err = f.lease(storedPluginB, other)
	require.ErrorIs(t, err, errStoredInternal, "a plugin that is not owed anything is refused as the store is")

	// The key is put back and the host starts: the erasure is settled before anyone reads the plugin's records.
	f.custody = keyBack()
	f.start()
	_, err = f.lease(storedPluginA, id)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "the record is gone")
	require.Empty(t, owedOnDisk(t, f.svc.Root()), "and nothing is owed")
	infos, err := f.stored.List(ctx, storedPluginA)
	require.NoError(t, err)
	require.Empty(t, infos)
	_, text := f.leased(storedPluginB, other, "token")
	require.Equal(t, "secret-of-b", text, "the other plugin's credential was not touched")
	fresh := f.createToken(storedPluginA, "secret-new")
	require.NotEqual(t, id, fresh)
}

func TestAListOfOwedErasuresThatCannotBeReliedOnRefusesEveryPluginAndEndsWhenItIsRemoved(t *testing.T) {
	f := newStoredFixture(t, storedPluginA, storedPluginB)
	ctx := context.Background()
	id := f.createToken(storedPluginA, "secret-of-a")
	other := f.createToken(storedPluginB, "secret-of-b")
	list := filepath.Join(f.svc.Root(), owedFile)
	require.NoError(t, os.WriteFile(list, []byte("a list that is not one"), 0o600))

	for _, c := range []struct {
		plugin string
		id     credentialhost.CredentialID
	}{{storedPluginA, id}, {storedPluginB, other}} {
		_, err := f.lease(c.plugin, c.id)
		require.ErrorIs(t, err, errStoredInternal, "what is owed is not known, and not known is not nothing")
		_, ok := f.stored.Current(ctx, who(c.plugin), c.id)
		require.False(t, ok)
		_, err = f.stored.List(ctx, c.plugin)
		require.Equal(t, StoredReasonOwedListUnreadable, unavailableOf(t, err))
		_, err = f.stored.Replace(ctx, c.plugin, c.id, tokenMaterial("t"))
		require.Equal(t, StoredReasonOwedListUnreadable, unavailableOf(t, err))
	}

	require.NoError(t, os.Remove(list))
	_, text := f.leased(storedPluginA, id, "token")
	require.Equal(t, "secret-of-a", text)
	_, text = f.leased(storedPluginB, other, "token")
	require.Equal(t, "secret-of-b", text)
}

func TestAnUninstallErasesThePluginsCredentialsAndALaterLeaseWithTheOldIdIsNotConfigured(t *testing.T) {
	cf := newCredentialStoreFixtureFor(t, uninstalledPlugin)
	f := storedOver(t, cf, uninstalledPlugin, keptPlugin)
	cf.pm.AddUninstallObserver(f.records)
	ctx := context.Background()
	id := f.createToken(uninstalledPlugin, "secret-of-flux")
	kept := f.createToken(keptPlugin, "secret-of-other")
	f.create(uninstalledPlugin, loginOf(uninstalledPlugin), "a second", material(map[string]string{"user": "u", "secret": "s"}))

	_, err := cf.pm.UninstallPlugin(uninstalledPlugin)
	require.NoError(t, err)

	_, err = f.lease(uninstalledPlugin, id)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "the old id is nothing")
	_, ok := f.stored.Current(ctx, who(uninstalledPlugin), id)
	require.False(t, ok)
	infos, err := f.stored.List(ctx, uninstalledPlugin)
	require.NoError(t, err)
	require.Empty(t, infos, "every credential of the plugin was erased")
	_, text := f.leased(keptPlugin, kept, "token")
	require.Equal(t, "secret-of-other", text, "and no other plugin's")
	require.Empty(t, owedOnDisk(t, f.svc.Root()))
	require.Empty(t, filesHolding(t, f.svc.Root(), "secret-of-flux"))
	_, err = f.stored.Replace(ctx, uninstalledPlugin, id, tokenMaterial("t"))
	require.ErrorIs(t, err, ErrCredentialNotFound)
}

// hookedStore is a store with the hooks of a test in front of its reads and its writes, which can hold one up, change what it
// answers, or have it fail.
type hookedStore struct {
	*credentialstore.Store
	mu       sync.Mutex
	onGet    func(id string, next func() (credentialstore.Record, error)) (credentialstore.Record, error)
	onPut    func(record credentialstore.Record, next func() error) error
	onDelete func(id string, next func() error) error
	onErase  func(owner string, next func() error) error
}

func (s *hookedStore) hooks(get func(string, func() (credentialstore.Record, error)) (credentialstore.Record, error),
	put func(credentialstore.Record, func() error) error,
) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onGet, s.onPut = get, put
}

func (s *hookedStore) Get(ctx context.Context, id string) (credentialstore.Record, error) {
	s.mu.Lock()
	hook := s.onGet
	s.mu.Unlock()
	next := func() (credentialstore.Record, error) { return s.Store.Get(ctx, id) }
	if hook == nil {
		return next()
	}
	return hook(id, next)
}

func (s *hookedStore) Put(ctx context.Context, record credentialstore.Record) error {
	s.mu.Lock()
	hook := s.onPut
	s.mu.Unlock()
	next := func() error { return s.Store.Put(ctx, record) }
	if hook == nil {
		return next()
	}
	return hook(record, next)
}

// hookDelete and hookErase put a hook in front of the store's removal of a record and of its erase of an owner's records.
func (s *hookedStore) hookDelete(hook func(string, func() error) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onDelete = hook
}

func (s *hookedStore) hookErase(hook func(string, func() error) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onErase = hook
}

func (s *hookedStore) Delete(ctx context.Context, id string) error {
	s.mu.Lock()
	hook := s.onDelete
	s.mu.Unlock()
	next := func() error { return s.Store.Delete(ctx, id) }
	if hook == nil {
		return next()
	}
	return hook(id, next)
}

func (s *hookedStore) EraseOwner(ctx context.Context, owner string) error {
	s.mu.Lock()
	hook := s.onErase
	s.mu.Unlock()
	next := func() error { return s.Store.EraseOwner(ctx, owner) }
	if hook == nil {
		return next()
	}
	return hook(owner, next)
}

// parkedCall is a call of the store that a test holds up: entered says that a call is inside the store, and release lets it go
// on. The release also runs when the test ends, so that nothing stays held.
type parkedCall struct {
	entered chan struct{}
	freed   chan struct{}
	once    sync.Once
}

func newParkedCall(t *testing.T) *parkedCall {
	t.Helper()
	p := &parkedCall{entered: make(chan struct{}, 1), freed: make(chan struct{})}
	t.Cleanup(p.release)
	return p
}

// hold is what the hook of the store runs: it says that the call is inside the store, and waits to be let go on.
func (p *parkedCall) hold() {
	p.entered <- struct{}{}
	<-p.freed
}

func (p *parkedCall) release() { p.once.Do(func() { close(p.freed) }) }

// parkWrite holds up the call of the store that ends a write ("put", or "delete") when it is made, before the store has it.
func (s *hookedStore) parkWrite(t *testing.T, call string) *parkedCall {
	t.Helper()
	p := newParkedCall(t)
	if call == "delete" {
		s.hookDelete(func(_ string, next func() error) error { p.hold(); return next() })
	} else {
		s.hooks(nil, func(_ credentialstore.Record, next func() error) error { p.hold(); return next() })
	}
	return p
}

// parkErase holds up the store's erase of an owner's records when it is made, before the store has it.
func (s *hookedStore) parkErase(t *testing.T) *parkedCall {
	t.Helper()
	p := newParkedCall(t)
	s.hookErase(func(_ string, next func() error) error { p.hold(); return next() })
	return p
}

// hooked puts a hooked store in front of the fixture's.
func (f *storedFixture) hooked() *hookedStore {
	f.t.Helper()
	front := &hookedStore{Store: f.store}
	f.through(func(*credentialstore.Store) recordStore { return front })
	return front
}

// completes runs fn, which must return without waiting for anything that the test holds up, and requires that it has when the
// time that it is given is up. The time is only the backstop that fails the test. fn runs on a goroutine of its own, so that it
// makes no fatal assertion (require, or FailNow): it asserts with assert and reports with t.Error, which leave the goroutine of
// the test to its own end.
func completes(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	receive(t, done, what)
}

// writer runs a change of the API on a goroutine of its own and returns where its result comes.
func writer[T any](fn func() (T, error)) <-chan writerResult[T] {
	result := make(chan writerResult[T], 1)
	go func() {
		value, err := fn()
		result <- writerResult[T]{value: value, err: err}
	}()
	return result
}

type writerResult[T any] struct {
	value T
	err   error
}

func TestNoNotificationPrecedesTheWriteItReportsAndNoReaderWaitsForAWriter(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	id := f.createToken(storedPluginA, "secret-one")
	store := f.hooked()
	_, told, _ := f.watch(storedPluginA, id)
	entered, release := make(chan struct{}), make(chan struct{})
	store.hooks(nil, func(_ credentialstore.Record, next func() error) error {
		entered <- struct{}{}
		<-release // The writer is inside the store's write: the write is not made.
		return next()
	})

	replaced := writer(func() (uint64, error) {
		return f.stored.Replace(context.Background(), storedPluginA, id, tokenMaterial("secret-two"))
	})
	receive(t, entered, "the writer is inside the store's write")

	// While it is, a lease, the current lease and a new subscription are all answered, and say what the store has.
	completes(t, "the readers are not held up by the writer", func() {
		lease, err := f.lease(storedPluginA, id)
		if err != nil {
			t.Error("the lease was refused:", err)
		} else {
			assert.EqualValues(t, 1, lease.Revision)
			assert.Equal(t, "secret-one", string(lease.Material["token"]))
			f.stored.Release(lease)
		}
		identity, ok := f.stored.Current(context.Background(), who(storedPluginA), id)
		assert.True(t, ok)
		assert.EqualValues(t, 1, identity.Revision)
		snapshot, cancel, err := f.stored.Subscribe(context.Background(), who(storedPluginA), id, func(credential.Replacement) {})
		if err != nil {
			t.Error("the subscription was refused:", err)
			return
		}
		defer cancel()
		assert.Equal(t, credential.Replacement{Revision: 1, Status: credential.StatusActive}, snapshot)
	})
	nothingToldYet(t, told, "the write is not made")

	close(release)
	result := receive(t, replaced, "the writer")
	require.NoError(t, result.err)
	require.EqualValues(t, 2, result.value)
	require.Equal(t, credential.Replacement{Revision: 2, Status: credential.StatusActive}, receive(t, told, "the change"), "told once the store has it")
	revision, text := f.leased(storedPluginA, id, "token")
	require.EqualValues(t, 2, revision)
	require.Equal(t, "secret-two", text)
}

func TestAChangeThatTheStoreHasAndNobodyWasToldOfIsTheSnapshotAndIsNotToldAgain(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	id := f.createToken(storedPluginA, "secret-one")
	store := f.hooked()
	made, release := make(chan struct{}), make(chan struct{})
	store.hooks(nil, func(_ credentialstore.Record, next func() error) error {
		err := next()
		made <- struct{}{}
		<-release // The write is made and the writer has not been told so yet: nobody has been told of it.
		return err
	})
	replaced := writer(func() (uint64, error) {
		return f.stored.Replace(context.Background(), storedPluginA, id, tokenMaterial("secret-two"))
	})
	receive(t, made, "the store has the write")

	snapshot, told, _ := f.watch(storedPluginA, id)

	require.Equal(t, credential.Replacement{Revision: 2, Status: credential.StatusActive}, snapshot, "the credential is as it is in the store")
	close(release)
	require.NoError(t, receive(t, replaced, "the writer").err)
	nothingToldYet(t, told, "what the snapshot said is not a change")
	store.hooks(nil, nil)
	_, err := f.stored.Replace(context.Background(), storedPluginA, id, tokenMaterial("secret-three"))
	require.NoError(t, err)
	require.Equal(t, credential.Replacement{Revision: 3, Status: credential.StatusActive}, receive(t, told, "the change"), "the next change is")
	nothingToldYet(t, told, "once")
}

func TestASubscriptionThatAChangeOvertakesBeforeItRegistersReadsAgainAndLeavesNoChangeOut(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	id := f.createToken(storedPluginA, "secret-one")
	store := f.hooked()
	read, proceed := make(chan struct{}), make(chan struct{})
	var reads atomic.Int32
	store.hooks(func(_ string, next func() (credentialstore.Record, error)) (credentialstore.Record, error) {
		record, err := next()
		if reads.Add(1) == 1 {
			read <- struct{}{} // The subscription has the credential as it was, and has not registered yet.
			<-proceed
		}
		return record, err
	}, nil)
	told := make(chan credential.Replacement, 8)
	type subscribed struct {
		snapshot credential.Replacement
		cancel   func()
		err      error
	}
	done := make(chan subscribed, 1)
	go func() {
		snapshot, cancel, err := f.stored.Subscribe(context.Background(), who(storedPluginA), id, func(r credential.Replacement) { told <- r })
		done <- subscribed{snapshot, cancel, err}
	}()
	receive(t, read, "the subscription has read the credential")

	_, err := f.stored.Replace(context.Background(), storedPluginA, id, tokenMaterial("secret-two"))
	require.NoError(t, err)
	close(proceed)

	got := receive(t, done, "the subscription")
	require.NoError(t, got.err)
	t.Cleanup(got.cancel)
	require.Equal(t, credential.Replacement{Revision: 2, Status: credential.StatusActive}, got.snapshot,
		"what it is told is the credential as it is when it registers, which is not what it read first")
	nothingToldYet(t, told, "the change is in the snapshot")
	store.hooks(nil, nil)
	_, err = f.stored.Replace(context.Background(), storedPluginA, id, tokenMaterial("secret-three"))
	require.NoError(t, err)
	require.Equal(t, credential.Replacement{Revision: 3, Status: credential.StatusActive}, receive(t, told, "the change"))
}

func TestAWriteThatFailsTellsNobodyAndChangesNothing(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := context.Background()
	id := f.createToken(storedPluginA, "secret-one")
	store := f.hooked()
	_, told, _ := f.watch(storedPluginA, id)
	lease, err := f.lease(storedPluginA, id)
	require.NoError(t, err)
	handle := append([]byte(nil), lease.Handle...)
	f.stored.Release(lease)
	store.hooks(nil, func(credentialstore.Record, func() error) error { return credentialstore.ErrIO }) // Not made.

	_, replaceErr := f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("secret-two"))
	renameErr := f.stored.Rename(ctx, storedPluginA, id, "renamed")
	rejectErr := f.stored.Reject(ctx, who(storedPluginA), id, handle, 1)
	_, createErr := f.stored.Create(ctx, storedPluginA, NewCredential{Type: tokenOf(storedPluginA), Label: "l", Material: tokenMaterial("t")})

	for _, err := range []error{replaceErr, renameErr, createErr} {
		require.Equal(t, StoredReasonIO, unavailableOf(t, err))
	}
	require.ErrorIs(t, rejectErr, errStoredInternal)
	nothingToldYet(t, told, "no write was made")
	store.hooks(nil, nil)
	info := f.info(storedPluginA, id)
	require.EqualValues(t, 1, info.Revision)
	require.Equal(t, CredentialReady, info.Status)
	require.Equal(t, "a token", info.Label)
	infos, err := f.stored.List(ctx, storedPluginA)
	require.NoError(t, err)
	require.Len(t, infos, 1, "and no credential was made")
	_, text := f.leased(storedPluginA, id, "token")
	require.Equal(t, "secret-one", text)
}

func TestAWriteThatWasMadeButAnsweredAnIOFailureIsToldWhenTheStoreIsReadAndHasIt(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := context.Background()
	id := f.createToken(storedPluginA, "secret-one")
	store := f.hooked()
	_, told, _ := f.watch(storedPluginA, id)
	var puts atomic.Int32
	store.hooks(nil, func(_ credentialstore.Record, next func() error) error {
		puts.Add(1)
		if err := next(); err != nil {
			return err
		}
		return credentialstore.ErrIO // The write is in the store, and the caller was told that it failed.
	})

	next, err := f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("secret-two"))

	require.NoError(t, err, "the store has it, so that it is made")
	require.EqualValues(t, 2, next)
	require.Equal(t, credential.Replacement{Revision: 2, Status: credential.StatusActive}, receive(t, told, "the change"))
	made, err := f.stored.Create(ctx, storedPluginA, NewCredential{Type: tokenOf(storedPluginA), Label: "created", Material: tokenMaterial("secret-new")})
	require.NoError(t, err)
	require.Equal(t, "created", f.info(storedPluginA, made).Label)
	require.NoError(t, f.stored.Rename(ctx, storedPluginA, id, "renamed"))
	require.Equal(t, "renamed", f.info(storedPluginA, id).Label)
	lease, err := f.lease(storedPluginA, id)
	require.NoError(t, err)
	require.NoError(t, f.stored.Reject(ctx, who(storedPluginA), id, lease.Handle, 2))
	f.stored.Release(lease)
	require.Equal(t, credential.Replacement{Revision: 3, Status: credential.StatusNeedsInteraction}, receive(t, told, "the change"))
	require.EqualValues(t, 4, puts.Load(), "each write was made once")
}

func TestAWriteThatFailedAndCannotBeReadBackIsAFailureAndTheNextChangeTellsEveryoneAgain(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := context.Background()
	id := f.createToken(storedPluginA, "secret-one")
	store := f.hooked()
	_, told, _ := f.watch(storedPluginA, id)
	var written atomic.Bool
	store.hooks(func(_ string, next func() (credentialstore.Record, error)) (credentialstore.Record, error) {
		if written.Load() {
			return credentialstore.Record{}, credentialstore.ErrIO // The store cannot be read after the write.
		}
		return next()
	}, func(_ credentialstore.Record, next func() error) error {
		if err := next(); err != nil {
			return err
		}
		written.Store(true)
		return credentialstore.ErrIO
	})

	// The write is made, and it is not known: the caller is told that it failed and nobody is told of it.
	_, err := f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("secret-two"))
	require.Equal(t, StoredReasonIO, unavailableOf(t, err))
	nothingToldYet(t, told, "what is not known to be made is not told")
	store.hooks(nil, nil)
	require.EqualValues(t, 2, f.info(storedPluginA, id).Revision, "the store has it all the same")

	// A watcher that was not told is told of the next change, which has a revision that is greater than any it was told of.
	next, err := f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("secret-three"))
	require.NoError(t, err)
	require.EqualValues(t, 3, next)
	require.Equal(t, credential.Replacement{Revision: 3, Status: credential.StatusActive}, receive(t, told, "the change"))
}

// waitsAtTheGate waits until a goroutine of the test waits for the gate of the writes inside the function inside (a name that its
// stack has, such as "(*StoredCredentials).Replace"), and returns true. It returns false when finished says that what the test
// waits for is done without having waited: a test that holds the gate so that another party has to wait for it has found one that
// does not. A goroutine that waits for the gate is in a select, which is what tells it from the holder of the gate, which a test
// has parked in a call of the store.
func waitsAtTheGate(t *testing.T, inside string, finished func() bool) bool {
	t.Helper()
	waits := false
	require.Eventually(t, func() bool {
		if finished() {
			return true
		}
		for _, block := range goroutineBlocks() {
			header, _, _ := strings.Cut(block, "\n")
			if strings.Contains(header, "[select") && strings.Contains(block, inside) {
				waits = true
				return true
			}
		}
		return false
	}, 30*time.Second, time.Millisecond, "a goroutine waits for the gate")
	return waits
}

// waitsForTheGate waits until a goroutine of the test waits for the gate inside the function inside.
func waitsForTheGate(t *testing.T, inside string) {
	t.Helper()
	require.True(t, waitsAtTheGate(t, inside, func() bool { return false }), "a goroutine waits for the gate")
}

func TestAWriterWaitsForTheGateAndStopsWaitingWhenItsContextEndsWithoutHavingTouchedTheStore(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	id := f.createToken(storedPluginA, "secret-one")
	store := f.hooked()
	entered, release := make(chan struct{}), make(chan struct{})
	store.hooks(nil, func(_ credentialstore.Record, next func() error) error {
		entered <- struct{}{}
		<-release
		return next()
	})
	first := writer(func() (uint64, error) {
		return f.stored.Replace(context.Background(), storedPluginA, id, tokenMaterial("secret-two"))
	})
	receive(t, entered, "the first writer is inside the store's write, and holds the gate")
	ctx, cancel := context.WithCancel(context.Background())
	second := writer(func() (uint64, error) { return f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("secret-never")) })
	waitsForTheGate(t, "(*StoredCredentials).Replace")

	cancel()

	result := receive(t, second, "the second writer")
	require.ErrorIs(t, result.err, context.Canceled, "it stopped waiting, with the class of its context")
	close(release)
	require.NoError(t, receive(t, first, "the first writer").err)
	revision, text := f.leased(storedPluginA, id, "token")
	require.EqualValues(t, 2, revision)
	require.Equal(t, "secret-two", text, "the store has what the writer that held the gate wrote, and nothing of the one that did not")
}

func TestARejectionOfALeaseThatAReplacementOvertookWhileItWaitedIsDroppedAndDoesNotMarkTheNewMaterial(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	ctx := context.Background()
	id := f.createToken(storedPluginA, "secret-one")
	lease, err := f.lease(storedPluginA, id)
	require.NoError(t, err)
	handle := append([]byte(nil), lease.Handle...)
	f.stored.Release(lease)
	store := f.hooked()
	_, told, _ := f.watch(storedPluginA, id)
	entered, release := make(chan struct{}), make(chan struct{})
	store.hooks(nil, func(_ credentialstore.Record, next func() error) error {
		entered <- struct{}{}
		<-release
		return next()
	})
	replaced := writer(func() (uint64, error) { return f.stored.Replace(ctx, storedPluginA, id, tokenMaterial("secret-two")) })
	receive(t, entered, "the replacement is inside the store's write, and holds the gate")
	rejected := make(chan error, 1)
	go func() { rejected <- f.stored.Reject(ctx, who(storedPluginA), id, handle, 1) }()
	waitsForTheGate(t, "(*StoredCredentials).Reject")

	close(release)

	require.NoError(t, receive(t, replaced, "the replacement").err)
	require.NoError(t, receive(t, rejected, "the rejection"))
	require.Equal(t, credential.Replacement{Revision: 2, Status: credential.StatusActive}, receive(t, told, "the change"))
	nothingToldYet(t, told, "the rejection was of the lease that was replaced")
	info := f.info(storedPluginA, id)
	require.Equal(t, CredentialReady, info.Status)
	require.EqualValues(t, 2, info.Revision)
}

// observed is one lease that a reader was given: the revision it carried and the material it held.
type observed struct {
	revision uint64
	material string
}

// raceRun is what the goroutines of the linearizability test saw, which they put down under mu.
type raceRun struct {
	mu sync.Mutex
	// history is the material that each revision was made with.
	history  map[uint64]string
	seen     []observed
	snapshot []credential.Replacement
	// told is what each subscriber was told, in the order that it was told, and ends are the functions that end the subscriptions.
	told [][]credential.Replacement
	ends []func()
}

// write replaces the material n times, as writer w.
func (r *raceRun) write(t *testing.T, f *storedFixture, id credentialhost.CredentialID, w, n int) {
	for i := range n {
		text := fmt.Sprintf("m-%d-%d", w+1, i)
		revision, err := f.stored.Replace(t.Context(), storedPluginA, id, tokenMaterial(text))
		if err != nil {
			t.Error("a replacement failed:", err) // The goroutine ends; require is for the goroutine of the test.
			return
		}
		r.mu.Lock()
		r.history[revision] = text
		r.mu.Unlock()
	}
}

// read takes the lease and the current lease of the credential until done is closed, and keeps what each lease held.
func (r *raceRun) read(t *testing.T, f *storedFixture, id credentialhost.CredentialID, done <-chan struct{}) {
	var mine []observed
	var last uint64
	for {
		lease, err := f.stored.Lease(t.Context(), who(storedPluginA), id)
		if err != nil {
			t.Error("a lease failed:", err)
			return
		}
		mine = append(mine, observed{revision: lease.Revision, material: string(lease.Material["token"])})
		f.stored.Release(lease)
		identity, ok := f.stored.Current(t.Context(), who(storedPluginA), id)
		assert.True(t, ok)
		assert.GreaterOrEqual(t, identity.Revision, last, "the revision that a reader sees never goes back")
		last = identity.Revision
		select {
		case <-done:
			r.mu.Lock()
			r.seen = append(r.seen, mine...)
			r.mu.Unlock()
			return
		default:
		}
	}
}

// subscribe takes the snapshot of subscriber s and leaves its subscription open, noting each change that it is told. Nothing waits
// for a change: a change is told before the call that makes it returns, so that the test reads the whole of what each subscriber
// was told once the writers are done, and sees a change too many as well as a change too few.
func (r *raceRun) subscribe(t *testing.T, f *storedFixture, id credentialhost.CredentialID, s int) {
	first, end, err := f.stored.Subscribe(t.Context(), who(storedPluginA), id, func(change credential.Replacement) {
		r.mu.Lock()
		r.told[s] = append(r.told[s], change)
		r.mu.Unlock()
	})
	if err != nil {
		t.Error("a subscription failed:", err)
		return
	}
	r.mu.Lock()
	r.snapshot[s], r.ends[s] = first, end
	r.mu.Unlock()
}

// check requires what the run saw to be what a linearizable credential gives.
func (r *raceRun) check(t *testing.T, f *storedFixture, id credentialhost.CredentialID, total, readers int) {
	t.Helper()
	// Each revision was made by one replacement, with its own material, and they are every revision from 2 to the last.
	require.Len(t, r.history, total)
	for revision := uint64(1); revision <= uint64(total); revision++ {
		require.Contains(t, r.history, revision)
	}
	// A lease never had the material of one revision under the number of another.
	for _, lease := range r.seen {
		require.Equal(t, r.history[lease.revision], lease.material, "a lease had the material of another revision than its own")
	}
	require.GreaterOrEqual(t, len(r.seen), readers, "the readers read")
	// A subscription was told every change after its snapshot, each once and in order, and nothing else: once the writers are done
	// and the subscription is ended, what it was told is exactly the revisions that follow its snapshot.
	for s := range r.told {
		require.NotNil(t, r.ends[s], "subscriber %d has a subscription", s)
		r.ends[s]()
		want := []credential.Replacement{}
		for revision := r.snapshot[s].Revision + 1; revision <= uint64(total); revision++ {
			want = append(want, credential.Replacement{Revision: revision, Status: credential.StatusActive})
		}
		r.mu.Lock()
		got := append([]credential.Replacement{}, r.told[s]...)
		r.mu.Unlock()
		require.Equal(t, want, got, "subscriber %d was not told exactly the changes after its snapshot, once each and in order", s)
	}
	f.stored.mu.Lock()
	defer f.stored.mu.Unlock()
	require.Empty(t, f.stored.watching[id], "every subscription ended")
}

func TestReplacesLeasesAndSubscriptionsOfOneCredentialAreLinearizableUnderRace(t *testing.T) {
	const writers, replaces, readers, subscribers = 3, 4, 3, 4
	const total = 1 + writers*replaces
	f := newStoredFixture(t, storedPluginA)
	id := f.createToken(storedPluginA, "m-0")
	run := &raceRun{
		history:  map[uint64]string{1: "m-0"},
		snapshot: make([]credential.Replacement, subscribers), told: make([][]credential.Replacement, subscribers),
		ends: make([]func(), subscribers),
	}
	start, finished := make(chan struct{}), make(chan struct{})
	var writing, others sync.WaitGroup
	for w := range writers {
		writing.Add(1)
		go func() {
			defer writing.Done()
			<-start
			run.write(t, f, id, w, replaces)
		}()
	}
	for range readers {
		others.Add(1)
		go func() {
			defer others.Done()
			<-start
			run.read(t, f, id, finished)
		}()
	}
	for s := range subscribers {
		others.Add(1)
		go func() {
			defer others.Done()
			<-start
			run.subscribe(t, f, id, s)
		}()
	}

	close(start)
	writing.Wait()
	close(finished)
	completes(t, "the readers and the subscribers", others.Wait)

	run.check(t, f, id, total, readers)
}
