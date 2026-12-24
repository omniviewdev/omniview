package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The reset of the credential store (credential_reset.go) through the credential service, over a real store in a real state root,
// with the plugins' processes faked: what each state of the store comes to, what the host forgets and who is told, what it waits for,
// and what each failure leaves.

const (
	// resetSentinel is put where a file of the state root holds it in the clear (the id of a record, the owner of one, an owner on the
	// list of erasures owed): after a reset no file of the state root holds it.
	resetSentinel = "reset-sentinel-3b7d90a1c4e2"
	resetPlugin   = bindingPluginA
	resetOther    = "kept-" + resetSentinel
)

// resetHooks is what a test runs before each call of a store that it is set for, which may hold the call up, and what the host asked
// the store to erase beside its own files. It is shared by every store that the host's records are given, the one the host holds and
// the ones that are opened for an attempt.
type resetHooks struct {
	mu     sync.Mutex
	before map[string]func()
	after  map[string]func()
	resets [][]string
}

// hook sets what runs before the call of the store named name ("Get", "Put", "ListWithDamaged", "EraseOwner", "Reset", "State"), or none.
func (h *resetHooks) hook(name string, run func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.before == nil {
		h.before = make(map[string]func())
	}
	h.before[name] = run
}

// hookAfter sets what runs after the call of the store named name has answered, and before its caller has the answer, or none.
func (h *resetHooks) hookAfter(name string, run func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.after == nil {
		h.after = make(map[string]func())
	}
	h.after[name] = run
}

func (h *resetHooks) enter(name string) {
	h.mu.Lock()
	run := h.before[name]
	h.mu.Unlock()
	if run != nil {
		run()
	}
}

func (h *resetHooks) leave(name string) {
	h.mu.Lock()
	run := h.after[name]
	h.mu.Unlock()
	if run != nil {
		run()
	}
}

func (h *resetHooks) beside() [][]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.resets)
}

// resetProbe is a store with the hooks in front of it.
type resetProbe struct {
	recordStore
	hooks *resetHooks
}

func (p *resetProbe) Get(ctx context.Context, id string) (credentialstore.Record, error) {
	p.hooks.enter("Get")
	record, err := p.recordStore.Get(ctx, id)
	p.hooks.leave("Get")
	return record, err
}

func (p *resetProbe) State() credentialstore.State {
	p.hooks.enter("State")
	return p.recordStore.State()
}

func (p *resetProbe) Put(ctx context.Context, record credentialstore.Record) error {
	p.hooks.enter("Put")
	return p.recordStore.Put(ctx, record)
}

func (p *resetProbe) ListWithDamaged(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.Summary, error) {
	p.hooks.enter("ListWithDamaged")
	return p.recordStore.ListWithDamaged(ctx, owner, kind)
}

func (p *resetProbe) EraseOwner(ctx context.Context, owner string) error {
	p.hooks.enter("EraseOwner")
	return p.recordStore.EraseOwner(ctx, owner)
}

func (p *resetProbe) Reset(ctx context.Context, beside ...string) (credentialstore.ResetResult, error) {
	p.hooks.mu.Lock()
	p.hooks.resets = append(p.hooks.resets, slices.Clone(beside))
	p.hooks.mu.Unlock()
	p.hooks.enter("Reset")
	return p.recordStore.Reset(ctx, beside...)
}

// resetFixture is a host with a plugin that has a bind, whose credential records are over a real store that a test can hold a call
// of up, and the credential service over the manager.
type resetFixture struct {
	*bindingFixture
	svc    *CredentialService
	events *testRecordingEmitter
	hooks  *resetHooks
}

func newResetFixture(t *testing.T) *resetFixture {
	t.Helper()
	f := newBindingFixture(t)
	f.install(resetPlugin, bindingInventory(resetPlugin))
	hooks := &resetHooks{}
	source := f.records.storeFor
	f.records.storeFor = func(ctx context.Context) (recordStore, error) {
		store, err := source(ctx)
		if err != nil {
			return nil, err
		}
		return &resetProbe{recordStore: store, hooks: hooks}, nil
	}
	events := &testRecordingEmitter{}
	return &resetFixture{bindingFixture: f, svc: NewCredentialService(f.pm, events, nil, nil), events: events, hooks: hooks}
}

// stored is what a person has when the reset is asked for: two credentials of the plugin bound to two connections, a watcher on the
// first, a record of another owner whose id holds the sentinel, and an owner on the list of erasures owed whose name does.
type resetHolds struct {
	first, second credentialhost.CredentialID
	told          chan credential.Replacement
	end           func()
}

func (f *resetFixture) fill() resetHolds {
	f.t.Helper()
	s := resetHolds{
		first:  f.createToken(resetPlugin, "reset-secret-one-"+resetSentinel),
		second: f.createToken(resetPlugin, "reset-secret-two-"+resetSentinel),
		told:   make(chan credential.Replacement, 4),
	}
	f.set(resetPlugin, "conn-1", "api", s.first)
	f.set(resetPlugin, "conn-2", "api", s.second)
	f.cf.put(f.t, resetOther, "token-"+resetSentinel, "reset-secret-three-"+resetSentinel)
	require.NoError(f.t, f.records.record("owed-"+resetSentinel))
	// The next list, written by a change that did not finish: the reset erases it with the list.
	require.NoError(f.t, os.WriteFile(filepath.Join(f.cf.svc.Root(), owedTemp), []byte("owed-temporary-"+resetSentinel+"\n"), 0o600))
	_, end, err := f.pm.StoredCredentials().Subscribe(f.t.Context(), who(resetPlugin), s.first, func(r credential.Replacement) { s.told <- r })
	require.NoError(f.t, err)
	s.end = end
	f.t.Cleanup(end)
	return s
}

// requireOnDisk requires what a person has before the reset: the sentinel in the files of the store and of the list of erasures owed,
// and the table of the manager holding the bindings.
func (f *resetFixture) requireOnDisk() {
	f.t.Helper()
	files := filesHolding(f.t, f.cf.svc.Root(), resetSentinel)
	require.Contains(f.t, files, credentialStoreFile, "precondition: the id of a record is in the store file")
	require.Contains(f.t, files, owedFile, "precondition: the owner owed is in the list")
	require.NotEmpty(f.t, f.table(resetPlugin, "conn-1"), "precondition: the table holds the binding")
}

// requireFirstRun requires what a reset leaves: nothing of the credential store in the state root but the store's lock file, and
// (when keyLeft) the key file of a custody that is not the one that sealed the store, nothing of the sentinel in any file under the
// root, an empty table, and a store that is Empty and lists nothing.
func (f *resetFixture) requireFirstRun(keyLeft bool) {
	f.t.Helper()
	root := f.cf.svc.Root()
	assert.Empty(f.t, filesHolding(f.t, root, resetSentinel), "no file under the state root holds what was stored")
	left := credentialEntries(f.t, root)
	slices.Sort(left)
	want := []string{credentialLockFile}
	if keyLeft {
		keys, err := filepath.Glob(filepath.Join(root, developmentKeyPrefix+"*"))
		require.NoError(f.t, err)
		for _, key := range keys {
			want = append(want, filepath.Base(key))
		}
		slices.Sort(want)
		require.NotEmpty(f.t, keys)
	}
	assert.Equal(f.t, want, left, "the files of the credential store that are left")
	assert.NoFileExists(f.t, filepath.Join(root, owedFile), "the list of erasures owed is erased")
	assert.NoFileExists(f.t, filepath.Join(root, owedTemp), "and so is the file that its next version is written to")
	assert.Empty(f.t, f.table(resetPlugin, "conn-1"), "the table of the manager is dropped")
	assert.Empty(f.t, f.table(resetPlugin, "conn-2"))
	assert.Equal(f.t, credentialstore.Empty, f.open(f.t.Context()).State(), "a store opened now finds a first run")
	listed, err := f.svc.ListCredentials(f.t.Context())
	require.NoError(f.t, err)
	assert.Empty(f.t, listed)
	bindings, err := f.svc.ListCredentialBindings(f.t.Context(), resetPlugin, "")
	require.NoError(f.t, err)
	assert.Empty(f.t, bindings)
}

// told is the payloads of the events of the name, in the order in which they were emitted.
func (f *resetFixture) told(event string) [][]any {
	var payloads [][]any
	for _, seen := range f.events.getEvents() {
		if seen.event == event {
			payloads = append(payloads, seen.data)
		}
	}
	return payloads
}

// reset asks for the reset by its name, through the service.
func (f *resetFixture) reset() (CredentialStoreStatus, error) {
	return f.svc.ResetCredentialStore(f.t.Context(), CredentialStoreEraseEverything)
}

// asApp is the typed error that the frontend is given.
func asApp(t *testing.T, err error) *apperror.AppError {
	t.Helper()
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	return app
}

// resetState is a state of the store before the reset: how it is made, the reason that the status gives for it, and whether the
// status says that a credential can be entered once it was reset.
type resetState struct {
	name string
	// make puts the store in the state, after fill, and returns the custody that the host has in it.
	make func(t *testing.T, f *resetFixture) keycustody.Custody
	// reason is why the store cannot be used in the state, and empty when it can.
	reason StoredReason
	// keyLeft says that the key file of the development custody is left, because the host's custody is not the one that sealed the
	// store and was not asked to delete its key.
	keyLeft bool
	// usable says that a credential can be entered after the reset: a host with no keychain has none to keep a key in.
	usable bool
}

func resetStates() []resetState {
	states := []resetState{
		{"a store that works", func(*testing.T, *resetFixture) keycustody.Custody { return nil }, "", false, true},
		{"a keychain that is locked", func(t *testing.T, f *resetFixture) keycustody.Custody {
			f.cf.custody.fail(keycustody.ErrLocked)
			t.Cleanup(func() { f.cf.custody.fail(nil) })
			return f.cf.custody
		}, StoredReasonCustodyLocked, false, true},
		{"a list of erasures owed that cannot be read", func(t *testing.T, f *resetFixture) keycustody.Custody {
			require.NoError(t, os.WriteFile(filepath.Join(f.cf.svc.Root(), owedFile), []byte("not a list\n"), 0o600))
			return nil
		}, StoredReasonOwedListUnreadable, false, true},
	}
	reasons := map[credentialstore.State]StoredReason{ //nolint:exhaustive // The states that only a reset ends; the others are no reason for a dead end.
		credentialstore.LockedNoCustody:          StoredReasonNoCustody,
		credentialstore.LockedKeyMissing:         StoredReasonKeyMissing,
		credentialstore.LockedKindMismatch:       StoredReasonKindMismatch,
		credentialstore.LockedDamaged:            StoredReasonDamaged,
		credentialstore.LockedUnsupportedVersion: StoredReasonUnsupportedVersion,
	}
	for _, row := range unreadableStoreRows() {
		// A custody that is not the one that sealed the file was not asked for the key, and a file of a format that this build cannot read names
		// none that it can delete: the key file of the development custody stays, an orphan that opens nothing of what was erased.
		keyLeft := row.want == credentialstore.LockedKindMismatch || row.want == credentialstore.LockedNoCustody ||
			row.want == credentialstore.LockedUnsupportedVersion
		states = append(states, resetState{row.name, func(t *testing.T, f *resetFixture) keycustody.Custody {
			custody, _ := row.damage(t, f.cf)
			return custody
		}, reasons[row.want], keyLeft, row.want != credentialstore.LockedNoCustody})
	}
	return states
}

// Every state that the store can be in ends in a store that a first run finds, through the service: no file of it in the state root
// and none that holds what was stored, the table of every plugin dropped, the watchers of the credentials told that they are gone,
// the windows told, and the status that of a first run. What the store was asked to erase beside its own files is the host's list.
func TestAResetOfEachStateOfTheStoreEndsInAFirstRunStoreAndTellsEveryoneThroughTheService(t *testing.T) {
	for _, state := range resetStates() {
		t.Run(state.name, func(t *testing.T) {
			f := newResetFixture(t)
			s := f.fill()
			f.requireOnDisk()
			if custody := state.make(t, f); custody != nil {
				f.custody = custody
				f.records.custody = custody.Kind()
				f.held = f.open(t.Context())
			}
			before := f.svc.GetCredentialStoreStatus(t.Context())
			require.Equal(t, state.reason, before.Reason, "precondition: the store is in the state")
			require.Equal(t, state.reason == "", before.Usable)

			status, err := f.reset()

			require.NoError(t, err)
			wantStatus := CredentialStoreStatus{Usable: true, Reason: "", Recovery: StoreRecoveryNone}
			if !state.usable {
				wantStatus = CredentialStoreStatus{Usable: false, Reason: StoredReasonNoCustody, Recovery: StoreRecoveryUser}
			}
			assert.Equal(t, wantStatus, status)
			f.requireFirstRun(state.keyLeft)
			assert.Equal(t, [][]string{{"credentials.owed", "credentials.owed.new", "credentials.unbind", "credentials.unbind.new"}}, f.hooks.beside(), "the store is asked to erase the host's files beside its own")
			assert.Equal(t, credential.Replacement{Revision: 2, Status: credential.StatusUnbound}, receive(t, s.told, "the watcher"),
				"a watcher of a credential that was erased is told that it is gone, at the revision after the last")
			assert.Len(t, f.told(EventCredentialStoreReset), 1, "the windows are told once")
			assert.Equal(t, [][]any{nil}, f.told(EventCredentialStoreReset), "and told nothing else")
			if before != status {
				assert.Equal(t, [][]any{{status}}, f.told(EventCredentialStoreStatusChanged), "a status that moved is told")
			}
			if state.usable {
				created, createErr := f.svc.CreateCredential(t.Context(), CreateCredentialRequest{
					Type: tokenOf(resetPlugin), Label: "after", Material: materialOf(t, map[string]string{"token": "after-the-reset"}),
				})
				require.NoError(t, createErr, "a credential can be entered again")
				assert.EqualValues(t, 1, created.Revision)
			}
		})
	}
}

// A reset that is not asked for by its name erases nothing, whatever it is given: it is refused with its own code, and nothing is told.
func TestAResetThatIsNotAskedForByItsNameErasesNothingAndIsRefusedWithItsOwnCode(t *testing.T) {
	f := newResetFixture(t)
	s := f.fill()
	f.requireOnDisk()
	for _, given := range []CredentialStoreErasure{"", "everything", "every-stored-credential", CredentialStoreErasure(resetSentinel),
		CredentialStoreErasure(" " + string(CredentialStoreEraseEverything)), CredentialStoreErasure(string(CredentialStoreEraseEverything) + "\n")} {
		status, err := f.svc.ResetCredentialStore(t.Context(), given)

		app := asApp(t, err)
		assert.Equal(t, "CREDENTIAL_RESET_NOT_CONFIRMED", app.Code)
		assert.Equal(t, apperror.TypeValidation, app.Type)
		assert.Equal(t, CredentialStoreStatus{Usable: false, Reason: "", Recovery: ""}, status)
		require.ErrorIs(t, err, ErrCredentialResetNotConfirmed)
		assert.NotContains(t, app.Error(), resetSentinel, "what was given is in no text of the refusal")
	}

	f.requireOnDisk()
	assert.Empty(t, f.hooks.beside(), "the store was not asked for anything")
	assert.Empty(t, f.told(EventCredentialStoreReset))
	listed, err := f.svc.ListCredentials(t.Context())
	require.NoError(t, err)
	assert.Len(t, listed, 2, "both credentials are there")
	select {
	case told := <-s.told:
		t.Fatalf("a watcher was told of a refused reset: %+v", told)
	default:
	}
}

// A refusal of the store before it began changes nothing and says so, and a reset that fails after it began leaves what its doc says:
// a failure at each step, and the repeat.
func TestAResetThatFailsLeavesWhatItsDocSaysAndTheRepeatFinishesIt(t *testing.T) {
	t.Run("no store could be had for the attempt", func(t *testing.T) {
		f := newResetFixture(t)
		s := f.fill()
		f.openErr = credentialstore.ErrIO

		status, err := f.reset()

		app := asApp(t, err)
		assert.Equal(t, "CREDENTIAL_STORE_IO", app.Code)
		assert.Equal(t, CredentialStoreStatus{Usable: false, Reason: StoredReasonIO, Recovery: StoreRecoveryRetry}, status)
		assert.Empty(t, f.told(EventCredentialStoreReset), "it did not begin: nobody is told")
		f.requireOnDisk()
		select {
		case told := <-s.told:
			t.Fatalf("a watcher was told of a reset that did not begin: %+v", told)
		default:
		}

		f.openErr = nil
		_, err = f.reset()
		require.NoError(t, err)
		f.requireFirstRun(false)
	})
	for name, plant := range map[string]string{
		"the list of erasures owed cannot be erased": owedFile,
		"the temporary file cannot be erased":        credentialStoreFile + ".new",
	} {
		t.Run(name, func(t *testing.T) {
			f := newResetFixture(t)
			s := f.fill()
			f.requireOnDisk()
			// A directory that is not empty, at the name of a file that the store erases: the one failure of the file system that a
			// test can plant, which the store answers with its fixed code and leaves in place.
			blocker := filepath.Join(f.cf.svc.Root(), plant)
			require.NoError(t, os.RemoveAll(blocker))
			require.NoError(t, os.MkdirAll(filepath.Join(blocker, "inner"), 0o700))

			status, err := f.reset()

			app := asApp(t, err)
			assert.Equal(t, "CREDENTIAL_STORE_IO", app.Code)
			assert.Equal(t, [][]any{nil}, f.told(EventCredentialStoreReset), "it began: every window is told, and the table is forgotten")
			assert.Equal(t, credential.Replacement{Revision: 2, Status: credential.StatusUnbound}, receive(t, s.told, "the watcher"))
			assert.Empty(t, f.table(resetPlugin, "conn-1"))
			_ = status
			assert.NoFileExists(t, filepath.Join(f.cf.svc.Root(), credentialStoreFile), "the store file is gone: it is erased before what the host keeps beside it")
			if plant == owedFile {
				assert.DirExists(t, blocker, "what the store could not erase stays, and with it the obligation that it stands for")
			}

			require.NoError(t, os.RemoveAll(blocker))
			_, err = f.reset()
			require.NoError(t, err, "the same call, made again, finishes")
			f.requireFirstRun(false)
		})
	}
}

// A context that ends before the reset gets what it needs leaves everything as it was, and says that the reset did not begin.
func TestAResetThatItsContextEndsBeforeItBeganChangesNothing(t *testing.T) {
	f := newResetFixture(t)
	f.fill()
	f.requireOnDisk()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := f.svc.ResetCredentialStore(ctx, CredentialStoreEraseEverything)

	assert.Equal(t, apperror.TypeCancelled, asApp(t, err).Type)
	assert.Empty(t, f.told(EventCredentialStoreReset))
	assert.Empty(t, f.hooks.beside())
	f.requireOnDisk()
}

// waitsInside waits until a goroutine of the test is blocked, in one of the ways that the states name ("select" for a gate or a turn,
// "sync.Mutex.Lock" for a mutex), inside the function that is named. A goroutine that is only passing through the function is not
// blocked in one of those states.
func waitsInside(t *testing.T, inside string, states ...string) {
	t.Helper()
	require.Eventually(t, func() bool {
		for _, block := range goroutineBlocks() {
			header, _, _ := strings.Cut(block, "\n")
			blocked := slices.ContainsFunc(states, func(state string) bool { return strings.Contains(header, "["+state) })
			if blocked && strings.Contains(block, inside) {
				return true
			}
		}
		return false
	}, 30*time.Second, time.Millisecond, "a goroutine is blocked inside %s", inside)
}

// resetRival is something that the reset must not overlap, and the way to run it, hold it up in the call of the store that it makes
// while it holds what it holds, and see where the reset waits for it or it waits for the reset.
type resetRival struct {
	name string
	// holdsIn is the call of the store that the rival is held up in, and holds what it holds while it is: the gate (a write, an
	// uninstall's erase), mu (the settlement of an erasure that is owed), the turn of the starts (the read of a start's bindings), or
	// nothing (a lease, which the store's own lock keeps from the reset).
	holdsIn string
	// start runs the rival on a goroutine, with the context, and returns where its end comes.
	start func(ctx context.Context, f *resetFixture, s resetHolds) <-chan error
	// resetWaits is where and how the reset is blocked while the rival holds what it needs, or "" when it is not blocked by it.
	resetWaits [2]string
	// waitsForReset is where and how the rival is blocked while the reset holds what it needs.
	waitsForReset [2]string
	// allowed is what the rival may answer besides nil, which is what it answers when it ran before the reset: a lease that reads the
	// store once, after the reset, finds no credential, and so does a start whose connection is bound to one that was erased
	// between the read of its bindings and the check of what they name.
	allowed []error
	// after requires what is left when the rival went first and when the reset did.
	after func(t *testing.T, f *resetFixture, s resetHolds, resetFirst bool)
}

// ends requires that the rival answered nil, or one of the answers that it may give.
func (r resetRival) ends(t *testing.T, err error) {
	t.Helper()
	if err == nil || slices.ContainsFunc(r.allowed, func(allowed error) bool { return errors.Is(err, allowed) }) {
		return
	}
	t.Fatalf("%s answered %v", r.name, err)
}

func run[T any](fn func() T) <-chan T {
	answer := make(chan T, 1)
	go func() { answer <- fn() }()
	return answer
}

func resetRivals() []resetRival {
	return []resetRival{
		{
			name: "a write of a credential", holdsIn: "Put",
			start: func(ctx context.Context, f *resetFixture, _ resetHolds) <-chan error {
				return run(func() error {
					_, err := f.pm.StoredCredentials().Create(ctx, NewCredential{
						Type: tokenOf(resetPlugin), Label: "rival", Material: tokenMaterial("rival-secret-" + resetSentinel),
					})
					return err
				})
			},
			resetWaits: [2]string{"(*CredentialRecords).reset", "select"}, waitsForReset: [2]string{"(*StoredCredentials).Create", "select"},
			after: func(t *testing.T, f *resetFixture, _ resetHolds, resetFirst bool) {
				listed, err := f.svc.ListCredentials(t.Context())
				require.NoError(t, err)
				if resetFirst {
					assert.Len(t, listed, 1, "a write that comes after the reset finds the store a first run's, and is the only record in it")
					return
				}
				assert.Empty(t, listed, "a write that was under way is finished first, and erased with the rest")
			},
		},
		{
			name: "a lease in flight", holdsIn: "Get",
			start: func(ctx context.Context, f *resetFixture, s resetHolds) <-chan error {
				return run(func() error {
					lease, err := f.pm.StoredCredentials().Lease(ctx, who(resetPlugin), s.first)
					if err == nil {
						lease.Wipe()
					}
					return err
				})
			},
			allowed:    []error{credentialhost.ErrNotConfigured},
			resetWaits: [2]string{"", ""}, waitsForReset: [2]string{"(*StoredCredentials).read", "select"},
			after: func(t *testing.T, f *resetFixture, s resetHolds, _ bool) {
				// The lease reads the store once, after the reset or before it: whichever it is, a credential that was erased is never
				// served after the reset, and never in part.
				_, err := f.pm.StoredCredentials().Lease(t.Context(), who(resetPlugin), s.first)
				require.ErrorIs(t, err, credentialhost.ErrNotConfigured)
			},
		},
		{
			name: "a subscription in flight", holdsIn: "Get",
			start: func(ctx context.Context, f *resetFixture, s resetHolds) <-chan error {
				return run(func() error {
					_, end, err := f.pm.StoredCredentials().Subscribe(ctx, who(resetPlugin), s.first, func(credential.Replacement) {})
					if err == nil {
						end()
					}
					return err
				})
			},
			allowed:    []error{credentialhost.ErrNotConfigured},
			resetWaits: [2]string{"", ""}, waitsForReset: [2]string{"(*StoredCredentials).read", "select"},
			after: func(t *testing.T, f *resetFixture, s resetHolds, _ bool) {
				_, _, err := f.pm.StoredCredentials().Subscribe(t.Context(), who(resetPlugin), s.first, func(credential.Replacement) {})
				require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "a credential that was erased is watched by nobody")
			},
		},
		{
			name: "the read of a start's bindings", holdsIn: "ListWithDamaged",
			start: func(ctx context.Context, f *resetFixture, _ resetHolds) <-chan error {
				f.pm.credentialBinds.drop(resetPlugin) // The table is read again at the next start, as it is at the first start of a run.
				return run(func() error { return f.pm.LoadCredentialBindings(ctx, resetPlugin, "conn-1") })
			},
			allowed:    []error{resource.ErrCredentialRequired, resource.ErrCredentialUnusable},
			resetWaits: [2]string{"(*pluginManager).ResetCredentialStore", "select"}, waitsForReset: [2]string{"(*credentialBinds).readRecords", "select"},
			after: func(t *testing.T, f *resetFixture, _ resetHolds, _ bool) {
				assert.Empty(t, f.table(resetPlugin, "conn-1"), "no binding of the connection is held, whichever came first")
				assert.True(t, !f.pm.credentialBinds.bindingsRead(resetPlugin) || len(f.table(resetPlugin, "conn-1")) == 0)
			},
		},
		{
			name: "an uninstall's erase", holdsIn: "EraseOwner",
			start: func(ctx context.Context, f *resetFixture, _ resetHolds) <-chan error {
				return run(func() error { return f.records.OnPluginUninstalled(ctx, resetPlugin) })
			},
			resetWaits: [2]string{"(*CredentialRecords).reset", "select"}, waitsForReset: [2]string{"(*CredentialRecords).erase", "select"},
			after: func(t *testing.T, f *resetFixture, _ resetHolds, _ bool) {
				assert.Empty(t, recordIDs(t, f.cf.open(t, f.custody), resetPlugin), "nothing of the plugin is left, whichever came first")
			},
		},
		{
			name: "the settlement of an erasure that is owed", holdsIn: "EraseOwner",
			start: func(ctx context.Context, f *resetFixture, _ resetHolds) <-chan error {
				return run(func() error { return f.records.settleOwner(ctx, "owed-"+resetSentinel) })
			},
			resetWaits: [2]string{"(*CredentialRecords).reset", "select"}, waitsForReset: [2]string{"(*CredentialRecords).settleOwner", "select"},
			after: func(t *testing.T, f *resetFixture, _ resetHolds, _ bool) {
				assert.NoFileExists(t, filepath.Join(f.cf.svc.Root(), owedFile), "nothing is owed once the store is reset")
			},
		},
	}
}

// What the reset must not overlap, in both orders: with the rival held up where it holds what it holds, the reset waits for it and then
// finishes, and the rival's effect is erased with the rest; with the reset held up in the store, the rival waits for it and then runs
// on a store that is a first run's. Neither runs inside the other.
func TestTheResetAndWhatItMustNotOverlapNeverRunInsideEachOther(t *testing.T) {
	for _, rival := range resetRivals() {
		t.Run(rival.name+", then the reset", func(t *testing.T) {
			f := newResetFixture(t)
			s := f.fill()
			held := newParkedCall(t)
			f.hooks.hook(rival.holdsIn, held.hold)
			ended := rival.start(t.Context(), f, s)
			receive(t, held.entered, "the rival is inside the store")
			reached := make(chan struct{})
			f.hooks.hook("Reset", func() { close(reached) })

			resetEnded := run(func() error { _, err := f.reset(); return err })

			if rival.resetWaits[0] == "" {
				require.NoError(t, receive(t, resetEnded, "a reset that nothing holds up"))
				held.release()
				rival.ends(t, receive(t, ended, "the rival"))
				rival.after(t, f, s, true)
				return
			}
			waitsInside(t, rival.resetWaits[0], rival.resetWaits[1])
			select {
			case <-reached:
				t.Fatal("the reset reached the store while the rival held what it needs")
			default:
			}
			held.release()
			require.NoError(t, receive(t, resetEnded, "the reset"))
			rival.ends(t, receive(t, ended, "the rival"))
			rival.after(t, f, s, false)
		})
		t.Run(rival.name+" after the reset began", func(t *testing.T) {
			f := newResetFixture(t)
			s := f.fill()
			held := newParkedCall(t)
			f.hooks.hook("Reset", held.hold)
			resetEnded := run(func() error { _, err := f.reset(); return err })
			receive(t, held.entered, "the reset is inside the store")
			f.hooks.hook(rival.holdsIn, nil)

			ended := rival.start(t.Context(), f, s)

			waitsInside(t, rival.waitsForReset[0], rival.waitsForReset[1])
			select {
			case err := <-ended:
				t.Fatalf("the rival ran inside the reset: %v", err)
			default:
			}
			held.release()
			require.NoError(t, receive(t, resetEnded, "the reset"))
			rival.ends(t, receive(t, ended, "the rival"))
			rival.after(t, f, s, true)
		})
	}
}

// A connection that runs on a stored credential keeps what it holds: the reset sends the plugin nothing, stops nothing and detaches
// nothing. Its plugin's next lease finds the credential not configured, and the next start of the connection finds nothing bound to it.
func TestAConnectionThatRunsOnAStoredCredentialKeepsWhatItHoldsAndItsNextStartFindsNothingBound(t *testing.T) {
	f := newResetFixture(t)
	s := f.fill()
	require.NoError(t, f.attach(resetPlugin, "conn-1", 1))
	fake := f.fakes[resetPlugin]
	held := f.attached(resetPlugin)
	require.Len(t, held, 1)
	require.Equal(t, []string{"api"}, held[0].slots, "precondition: the connection runs on a set that binds the slot")
	fake.mu.Lock()
	calls, stops := slices.Clone(fake.calls), fake.stops
	fake.mu.Unlock()

	_, err := f.reset()

	require.NoError(t, err)
	fake.mu.Lock()
	assert.Equal(t, calls, fake.calls, "the plugin was sent nothing")
	assert.Equal(t, stops, fake.stops, "nothing was stopped")
	fake.mu.Unlock()
	assert.Equal(t, held, f.attached(resetPlugin), "what the plugin holds for the connection is as it was")
	_, bound := f.pm.pinnedCredentialDeclarations(resetPlugin)
	assert.True(t, bound, "the plugin is still bound to the host")
	_, leaseErr := f.pm.StoredCredentials().Lease(t.Context(), who(resetPlugin), s.first)
	require.ErrorIs(t, leaseErr, credentialhost.ErrNotConfigured, "its next lease finds the credential not configured")

	require.NoError(t, f.attach(resetPlugin, "conn-1", 2), "the next start is not refused: nothing is bound to the connection any more")
	restarted := f.attached(resetPlugin)
	require.Len(t, restarted, 2)
	assert.Empty(t, restarted[1].slots, "it is attached the empty set")
}

// parkedChanges is what the manager orders a change of a binding by, as a test holds it up: every change waits for the registration of its
// connection until it is let go, or until its caller's context ends.
type parkedChanges struct {
	entered chan struct{}
	freed   chan struct{}
	once    sync.Once
}

func newParkedChanges(t *testing.T) *parkedChanges {
	t.Helper()
	c := &parkedChanges{entered: make(chan struct{}, 1), freed: make(chan struct{})}
	t.Cleanup(c.release)
	return c
}

func (c *parkedChanges) ChangeConnectionCredentials(
	ctx context.Context, _, _ string, change func(context.Context) error,
) (bool, error) {
	select {
	case c.entered <- struct{}{}:
	default:
	}
	select {
	case <-c.freed:
		return false, change(ctx)
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func (*parkedChanges) RestartRunningConnection(context.Context, string, string) (bool, error) {
	return false, nil
}

func (*parkedChanges) ConnectionStarted(string, string) bool { return false }

func (c *parkedChanges) release() { c.once.Do(func() { close(c.freed) }) }

// A change of a binding that wrote its record before the reset and reaches the table after it is overtaken: the table is not given a
// binding whose record is gone, whether a goroutine of the change's own makes the table for a caller that gave up, or the caller waits
// and makes the change again over the store that the reset left, where a set finds no credential and a clear changes nothing.
func TestAChangeOfABindingThatTheResetOvertookDoesNotLandOnARecordThatIsGone(t *testing.T) {
	t.Run("a finisher for a caller that gave up, after the reset", func(t *testing.T) {
		f := newResetFixture(t)
		s := f.fill()
		changes := newParkedChanges(t)
		f.pm.credentialBinds.changes = changes
		ctx, cancel := context.WithCancel(t.Context())
		saved := run(func() error {
			_, err := f.pm.SetCredentialBinding(ctx, resetPlugin, "conn-3", "api", s.second, BindingApplyAtNextStart)
			return err
		})
		receive(t, changes.entered, "the change waits for the registration of its connection")
		cancel()
		require.Error(t, receive(t, saved, "the caller, told that the change is saved and that it gave up"))
		receive(t, changes.entered, "a goroutine of the change's own waits for the registration")

		_, err := f.reset()
		require.NoError(t, err)
		changes.release()
		f.pm.credentialBinds.landing.Wait()

		assert.Empty(t, f.table(resetPlugin, "conn-3"), "the finisher did not put the binding in the table")
		assert.Empty(t, f.listed(resetPlugin, "conn-3"), "and the store has none")
	})
	t.Run("a finisher that lands while the reset is held up in the store", func(t *testing.T) {
		f := newResetFixture(t)
		s := f.fill()
		changes := newParkedChanges(t)
		f.pm.credentialBinds.changes = changes
		ctx, cancel := context.WithCancel(t.Context())
		saved := run(func() error {
			_, err := f.pm.SetCredentialBinding(ctx, resetPlugin, "conn-3", "api", s.second, BindingApplyAtNextStart)
			return err
		})
		receive(t, changes.entered, "the change waits for the registration of its connection")
		cancel()
		require.Error(t, receive(t, saved, "the caller"))
		receive(t, changes.entered, "the finisher waits")
		held := newParkedCall(t)
		f.hooks.hook("Reset", held.hold)
		resetEnded := run(func() error { _, err := f.reset(); return err })
		receive(t, held.entered, "the reset is inside the store")

		landed := run(func() struct{} { f.pm.credentialBinds.landing.Wait(); return struct{}{} })
		changes.release()
		receive(t, landed, "the finisher lands while the reset is held up")
		assert.NotEmpty(t, f.table(resetPlugin, "conn-3"), "the table is as it was until the reset has forgotten it")
		held.release()
		require.NoError(t, receive(t, resetEnded, "the reset"))

		assert.Empty(t, f.table(resetPlugin, "conn-3"), "and then it is not")
	})
	t.Run("a set whose caller waits is made again over the empty store", func(t *testing.T) {
		f := newResetFixture(t)
		s := f.fill()
		changes := newParkedChanges(t)
		f.pm.credentialBinds.changes = changes
		set := run(func() error {
			_, err := f.pm.SetCredentialBinding(t.Context(), resetPlugin, "conn-3", "api", s.second, BindingApplyAtNextStart)
			return err
		})
		receive(t, changes.entered, "the change waits for the registration of its connection")

		_, err := f.reset()
		require.NoError(t, err)
		changes.release()

		require.ErrorIs(t, receive(t, set, "the set"), ErrCredentialNotFound, "the credential that it names was erased")
		assert.Empty(t, f.table(resetPlugin, "conn-3"))
		assert.Empty(t, f.listed(resetPlugin, "conn-3"))
	})
	t.Run("a clear whose caller waits changes nothing", func(t *testing.T) {
		f := newResetFixture(t)
		f.fill()
		changes := newParkedChanges(t)
		f.pm.credentialBinds.changes = changes
		cleared := run(func() error {
			_, err := f.pm.ClearCredentialBinding(t.Context(), resetPlugin, "conn-1", "api", BindingApplyAtNextStart)
			return err
		})
		receive(t, changes.entered, "the change waits for the registration of its connection")

		_, err := f.reset()
		require.NoError(t, err)
		changes.release()

		require.NoError(t, receive(t, cleared, "the clear"))
		assert.Empty(t, f.table(resetPlugin, "conn-1"))
	})
}

// The seven states that only a reset ends tell a person to reset the store, and say what that erases and what a person can do after it;
// no other sentence of the API says a word of it, and none promises more than that: not a recovery, a repair or a restoration.
func TestExactlyTheStatesThatOnlyAResetEndsTellAPersonToResetTheStore(t *testing.T) {
	offered := map[StoredReason]bool{ //nolint:exhaustive // The reasons whose sentence offers the reset; every other reason is checked as not offering it.
		StoredReasonKeyMissing: true, StoredReasonKindMismatch: true, StoredReasonDamaged: true, StoredReasonUnsupportedVersion: true,
		StoredReasonErasureOwed: true, StoredReasonOwedListUnreadable: true, StoredReasonLegacyRecords: true,
	}
	for reason, words := range storedReasonWords() {
		sentence := strings.ToLower(words.sentence(""))
		assert.Equal(t, offered[reason], strings.Contains(sentence, "reset"), "the sentence of %s", words.code)
		if !offered[reason] {
			continue
		}
		assert.Contains(t, sentence, "erases every stored credential and binding of every plugin", words.code)
		assert.Contains(t, sentence, "enter them again", words.code)
		for _, promise := range []string{"recover", "restore", "repair", "bring back", "get back", "keep your", "back up", "undo"} {
			assert.NotContains(t, sentence, promise, "the sentence of %s promises more than the reset does", words.code)
		}
	}
	for reason := range offered {
		_, known := storedReasonWords()[reason]
		assert.True(t, known, reason)
	}
	for _, code := range []string{"CREDENTIAL_NOT_FOUND", "CREDENTIAL_PLUGIN_NOT_BOUND", "CREDENTIAL_STORE_FULL", "CREDENTIAL_BINDING_APPLY_INVALID", "CREDENTIAL_TIMEOUT", ""} {
		assert.NotContains(t, strings.ToLower(otherWords(code).sentence("")), "reset", code)
	}
	assert.Contains(t, strings.ToLower(otherWords("CREDENTIAL_RESET_NOT_CONFIRMED").sentence("")), "nothing was erased")
}

// deleteFailingCustody is a custody whose key cannot be deleted, as a keychain that denies the delete is.
type deleteFailingCustody struct{ keycustody.Custody }

func (deleteFailingCustody) Delete(context.Context, keycustody.KeyID) error {
	return keycustody.ErrLocked
}

// A reset says in one line, in fixed words, what became of the key: a key that is left in a custody is told at the level of a warning,
// and never named; and a reset whose key could not be deleted is done all the same.
func TestAResetLogsOneLineWithAFixedReasonForTheKeyAndNeverNamesIt(t *testing.T) {
	logged := func(f *resetFixture) []map[string]any {
		var lines []map[string]any
		for _, record := range f.cf.sink.Records() {
			if record.Message == credentialStoreReset || record.Message == credentialStoreResetFailed {
				fields := record.ToMap()
				fields["level"] = record.Level.String()
				fields["message"] = record.Message
				lines = append(lines, fields)
			}
		}
		return lines
	}
	t.Run("a key that was deleted", func(t *testing.T) {
		f := newResetFixture(t)
		f.fill()

		_, err := f.reset()

		require.NoError(t, err)
		lines := logged(f)
		require.Len(t, lines, 1)
		assert.Equal(t, "deleted", lines[0]["reason"])
		assert.Equal(t, logging.LevelInfo.String(), lines[0]["level"])
	})
	t.Run("a key that could not be deleted", func(t *testing.T) {
		f := newResetFixture(t)
		f.fill()
		f.custody = deleteFailingCustody{Custody: f.cf.custody}
		f.records.custody = f.custody.Kind()
		f.held = f.open(t.Context())
		keys, globErr := filepath.Glob(filepath.Join(f.cf.svc.Root(), developmentKeyPrefix+"*"))
		require.NoError(t, globErr)
		require.Len(t, keys, 1)

		status, err := f.reset()

		require.NoError(t, err, "the key is the last step, and a failure of it does not fail the reset")
		assert.True(t, status.Usable)
		lines := logged(f)
		require.Len(t, lines, 1)
		assert.Equal(t, "kept", lines[0]["reason"])
		assert.Equal(t, logging.LevelWarn.String(), lines[0]["level"])
		assert.NotContains(t, lines[0], "key", "no field names the key")
		for _, value := range lines[0] {
			assert.NotContains(t, fmt.Sprint(value), strings.TrimPrefix(filepath.Base(keys[0]), developmentKeyPrefix), "the id of the key is in no field")
		}
		assert.FileExists(t, keys[0], "the key is an orphan in the custody")
		f.requireFirstRun(true)
	})
	t.Run("a reset that failed", func(t *testing.T) {
		f := newResetFixture(t)
		f.fill()
		blocker := filepath.Join(f.cf.svc.Root(), owedFile)
		require.NoError(t, os.RemoveAll(blocker))
		require.NoError(t, os.MkdirAll(filepath.Join(blocker, "inner"), 0o700))

		_, err := f.reset()

		require.Error(t, err)
		lines := logged(f)
		require.Len(t, lines, 1)
		assert.Equal(t, credentialStoreResetFailed, lines[0]["message"])
		assert.Equal(t, true, lines[0]["begun"])
		assert.Equal(t, string(StoredReasonIO), lines[0]["reason"])
		assert.Equal(t, logging.LevelWarn.String(), lines[0]["level"])
	})
}

// A host with no keychain and nothing stored has nothing to erase: the reset answers nil, says what the status said, writes nothing to
// the disk and does not ask the custody for anything; the windows are told that it began, as for any reset.
func TestAResetOfAHostWithNoKeychainAndNothingStoredChangesNothingOnTheDisk(t *testing.T) {
	f := newResetFixture(t)
	f.custody = keycustody.Unavailable{}
	f.records.custody = keycustody.KindUnavailable
	f.held = f.open(t.Context())
	before := f.svc.GetCredentialStoreStatus(t.Context())
	require.Equal(t, CredentialStoreStatus{Usable: false, Reason: StoredReasonNoCustody, Recovery: StoreRecoveryUser}, before)
	filesBefore := filesOf(t, f.cf.svc.Root())
	require.Equal(t, []string{credentialLockFile}, credentialEntries(t, f.cf.svc.Root()), "precondition: the store's lock file is all of it that the start made")

	status, err := f.reset()

	require.NoError(t, err)
	assert.Equal(t, before, status)
	assert.Equal(t, filesBefore, filesOf(t, f.cf.svc.Root()), "nothing was made, changed or removed")
	assert.Equal(t, [][]string{{"credentials.owed", "credentials.owed.new", "credentials.unbind", "credentials.unbind.new"}}, f.hooks.beside())
	assert.Equal(t, [][]any{nil}, f.told(EventCredentialStoreReset))
	assert.Empty(t, f.told(EventCredentialStoreStatusChanged), "the status did not move")
}

// A manager that has no credential records answers the reset as it answers every other call: the store is not available, and nobody
// is told, because nothing began.
func TestAResetOfAManagerThatHasNoCredentialRecordsIsRefusedAndNobodyIsTold(t *testing.T) {
	pm := newTestManager(t)
	events := &testRecordingEmitter{}
	svc := NewCredentialService(pm, events, nil, nil)

	_, err := svc.ResetCredentialStore(t.Context(), CredentialStoreEraseEverything)

	assert.Equal(t, "CREDENTIAL_STORE_UNAVAILABLE", asApp(t, err).Code)
	assert.Empty(t, events.getEvents())
}

// The reset, the writes, the reads and the changes of bindings run together without a race, and what is left is a store that holds
// what was written after the last reset, and one more reset leaves a first run's.
func TestTheResetRunsAmongWritesReadsAndChangesWithoutARaceAndLeavesAFirstRun(t *testing.T) {
	f := newResetFixture(t)
	s := f.fill()
	stop := make(chan struct{})
	var group sync.WaitGroup
	var stopOnce sync.Once
	shutdown := func() { stopOnce.Do(func() { close(stop); group.Wait() }) }
	t.Cleanup(shutdown) // The workers end before the fixture does, whatever fails first.
	spin := func(work func(i int)) {
		group.Add(1)
		go func() {
			defer group.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
					work(i)
				}
			}
		}()
	}
	ctx := t.Context()
	spin(func(int) {
		_, _ = f.svc.CreateCredential(ctx, CreateCredentialRequest{
			Type: tokenOf(resetPlugin), Label: "racing", Material: materialOf(t, map[string]string{"token": "racing-" + resetSentinel}),
		})
	})
	spin(func(int) { _, _ = f.svc.ListCredentials(ctx) })
	spin(func(int) { _, _ = f.pm.StoredCredentials().Lease(ctx, who(resetPlugin), s.first) })
	spin(func(int) {
		_, _ = f.pm.SetCredentialBinding(ctx, resetPlugin, "conn-1", "api", s.first, BindingApplyAtNextStart)
		_ = f.pm.LoadCredentialBindings(ctx, resetPlugin, "conn-1")
	})
	for range 8 {
		_, err := f.reset()
		require.NoError(t, err)
	}
	shutdown()

	_, err := f.reset()

	require.NoError(t, err)
	f.requireFirstRun(false)
}

// promptLedger notes, for each ask of the custody for a key to open and for a key to delete, whether the context of the ask lets a
// custody prompt.
type promptLedger struct {
	mu      sync.Mutex
	opens   []bool
	deletes []bool
}

type ledgerCustody struct {
	keycustody.Custody
	ledger *promptLedger
}

func (c ledgerCustody) Open(ctx context.Context, scope keycustody.KeyID) (keycustody.Key, error) {
	c.ledger.mu.Lock()
	c.ledger.opens = append(c.ledger.opens, keycustody.PromptsAllowed(ctx))
	c.ledger.mu.Unlock()
	return c.Custody.Open(ctx, scope)
}

func (c ledgerCustody) Delete(ctx context.Context, scope keycustody.KeyID) error {
	c.ledger.mu.Lock()
	c.ledger.deletes = append(c.ledger.deletes, keycustody.PromptsAllowed(ctx))
	c.ledger.mu.Unlock()
	return c.Custody.Delete(ctx, scope)
}

// The reset is a person's request, and needs no key to erase: it opens the store for its attempt without prompts, so that a keychain
// that is locked or that wants the person's say is no obstacle to the way out. The one ask that may prompt is the delete of a key that
// the custody keeps under the state root, which a keychain never is.
func TestTheResetOpensTheStoreWithoutPromptsAndOnlyTheDeleteOfAKeyMayPrompt(t *testing.T) {
	f := newResetFixture(t)
	f.fill()
	var keyMissing unreadableRow
	for _, row := range unreadableStoreRows() {
		if row.want == credentialstore.LockedKeyMissing {
			keyMissing = row
		}
	}
	custody, _ := keyMissing.damage(t, f.cf)
	ledger := &promptLedger{}
	f.custody = ledgerCustody{Custody: custody, ledger: ledger}
	f.records.custody = f.custody.Kind()
	f.held = f.open(t.Context())
	require.Equal(t, credentialstore.LockedKeyMissing, f.held.State(), "precondition: the held store cannot be used, so that an attempt opens one")
	ledger.mu.Lock()
	ledger.opens = nil
	ledger.mu.Unlock()

	_, err := f.reset()

	require.NoError(t, err)
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	require.NotEmpty(t, ledger.opens, "the attempt opened a store, which asked the custody for the key")
	for _, allowed := range ledger.opens {
		assert.False(t, allowed, "the store that the reset opens for its attempt never lets the keychain prompt")
	}
	require.NotEmpty(t, ledger.deletes)
	for _, allowed := range ledger.deletes {
		assert.True(t, allowed, "the delete of a key is the one ask of a reset that a person's request may let prompt")
	}
}

// A list of erasures owed whose last change is not known to be on the disk cannot be relied on, and no credential can be read or written
// until it can; the reset erases the list, and with it the doubt: what the host knew of it is not carried into the first run.
func TestAResetEndsAListOfErasuresOwedWhoseLastChangeIsNotKnownToBeOnTheDisk(t *testing.T) {
	f := newResetFixture(t)
	f.fill()
	f.records.owed.fault = func(step string) error {
		if step == owedStepDirSync {
			return errors.New("the directory cannot be flushed")
		}
		return nil
	}
	f.records.owed.unsynced = true
	require.Equal(t, StoredReasonOwedListUnreadable, f.svc.GetCredentialStoreStatus(t.Context()).Reason, "precondition")

	status, err := f.reset()

	require.NoError(t, err)
	assert.Equal(t, CredentialStoreStatus{Usable: true, Reason: "", Recovery: StoreRecoveryNone}, status)
}

// TryLock and Unlock ask the records' lock whether it is free, and give it back, the way a sync.Mutex is asked: a test that watches
// what the list of erasures owed is changed under does not wait for the lock, which is a gate that a wait for ends with a context.
func (g *writeGate) TryLock() bool {
	g.once.Do(func() { g.slot = make(chan struct{}, 1) })
	select {
	case g.slot <- struct{}{}:
		return true
	default:
		return false
	}
}

func (g *writeGate) Unlock() { g.leave() }
