//go:build darwin && !ios && cgo && !server

package keycustody

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The C code of keychain_darwin.go and the rules around it, tested with no keychain asked and nothing of the user's touched: the
// calls that the system keychain makes into the keychain are replaced by recorders (recordItemCalls) that note the query they are
// given, and the lock and the process's prompt setting are replaced by spies. A keychain of the tests' own and the login keychain
// are called only by keychain_darwin_test.go, which is opt-in. These run wherever the package is built for macOS with cgo: a pull
// request's own checks do not build it, so that they are what a change to the file is to be tried with (go test
// ./internal/keycustody/ on a Mac).

// statusNoSuchKeychain is what the keychain answers for a keychain file that is not there (errSecNoSuchKeychain).
const statusNoSuchKeychain int32 = -25294

// eventLog is what the spies of a test note, in the order that it happens.
type eventLog struct{ entries []string }

func (l *eventLog) note(entry string) { l.entries = append(l.entries, entry) }

// interfaceSpy is a setting of whether the keychain may prompt that notes what is done with it.
type interfaceSpy struct {
	setting bool
	log     *eventLog
	// refuse is the status that a change of the setting answers, when it is not a success.
	refuse int32
}

func (s *interfaceSpy) allowed() (bool, int32) {
	s.log.note("read")
	return s.setting, errSecSuccess
}

func (s *interfaceSpy) allow(allowed bool) int32 {
	s.log.note("allow " + strconv.FormatBool(allowed))
	if s.refuse != errSecSuccess {
		return s.refuse
	}
	s.setting = allowed
	return errSecSuccess
}

// lockSpy is the lock of a keychain that notes what is asked of it.
type lockSpy struct {
	isLocked bool
	log      *eventLog
	// lockedStatus is the status that asking whether the keychain is locked answers, and unlockStatus the status of unlocking it,
	// when they are not a success. A keychain that is unlocked is unlocked.
	lockedStatus, unlockStatus int32
}

func (l *lockSpy) locked() (bool, int32) {
	l.log.note("locked?")
	if l.lockedStatus != errSecSuccess {
		return false, l.lockedStatus
	}
	return l.isLocked, errSecSuccess
}

func (l *lockSpy) unlock() int32 {
	l.log.note("unlock")
	if l.unlockStatus != errSecSuccess {
		return l.unlockStatus
	}
	l.isLocked = false
	return errSecSuccess
}

// operation is one of the three that the system keychain makes: how it is called, what the call into the keychain is named when it
// is recorded, and the attributes that its query holds. Every query names its item by the class, the service AND the account: one
// that left the account out would name every item of the service, and a delete by it would remove another store's key. Each is
// given whole, so that an attribute that is added or taken away is seen as well: the read looks in the one keychain for the one
// item and asks for its data, and the add names the keychain that it makes the item in.
type operation struct {
	name       string
	kind       keychainOperation
	recorded   string
	call       func(systemKeychain, bool) int32
	attributes map[string]string
}

var testedItem = keychainItem{service: "a.service", account: "an-account", label: "a label"} //nolint:gochecknoglobals // A fixed item that the tests of this file name.

func operations() []operation {
	named := map[string]string{
		"class": "generic-password", "service": testedItem.service, "account": testedItem.account, "synchronizable": "false",
	}
	with := func(more map[string]string) map[string]string {
		all := maps.Clone(named)
		maps.Copy(all, more)
		return all
	}
	return []operation{
		{
			name: "add", kind: operationCreate, recorded: "add",
			call: func(k systemKeychain, interactive bool) int32 {
				return k.add(context.Background(), testedItem, make([]byte, KeySize), interactive)
			},
			attributes: with(map[string]string{
				"label": testedItem.label, "data": "data(32)", "keychain": "object",
			}),
		},
		{
			name: "read", kind: operationOpen, recorded: "read",
			call: func(k systemKeychain, interactive bool) int32 {
				_, status := k.read(context.Background(), testedItem, make([]byte, KeySize+1), interactive)
				return status
			},
			attributes: with(map[string]string{"searchList": "array(1)", "returnData": "true", "limit": "one"}),
		},
		{
			name: "remove", kind: operationDelete, recorded: "delete",
			call: func(k systemKeychain, interactive bool) int32 {
				return k.remove(context.Background(), testedItem, interactive)
			},
			attributes: with(map[string]string{"searchList": "array(1)"}),
		},
	}
}

// aKeychainFile is the path of a keychain file that is not there: nothing is asked of it, because the recorders are in the place of
// every call that would be.
func aKeychainFile(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "recorded.keychain-db")
}

func unlockedKeychain(log *eventLog) *lockSpy { return &lockSpy{isLocked: false, log: log} }

// Each operation makes one call into the keychain, with the query that names its item, and makes it with the keychain refusing to
// prompt only when the caller says that it may not. The real setting is read by the recorder while the call runs.
func TestEachOperationOfTheSystemKeychainMakesOneCallWithTheQueryThatNamesItsItemAndMakesItQuietlyOnlyWhenTheCallerSaysSo(t *testing.T) {
	for _, op := range operations() {
		for _, interactive := range []bool{false, true} {
			t.Run(op.name+" interactive "+strconv.FormatBool(interactive), func(t *testing.T) {
				keychain := systemKeychain{path: aKeychainFile(t), ui: nil, lock: unlockedKeychain(&eventLog{})}
				var status int32

				calls := recordItemCalls(errSecSuccess, errSecSuccess, errSecSuccess, func() { status = op.call(keychain, interactive) })

				assert.Equal(t, errSecSuccess, status)
				require.Len(t, calls, 1, "one call into the keychain")
				assert.Equal(t, op.recorded, calls[0].name)
				assert.Equal(t, op.attributes, calls[0].attributes, "the query that names its item")
				want := "allowed"
				if !interactive {
					want = "refused"
				}
				assert.Equal(t, want, calls[0].interaction, "whether the keychain could prompt while the call ran")
			})
		}
	}
}

// The call answers what the keychain answers, after one call: an add that the keychain refuses as a duplicate is not tried again as
// an update or as anything else, and a status that is not a success is not made into one.
func TestAnOperationOfTheSystemKeychainAnswersWhatTheKeychainAnswersAfterOneCall(t *testing.T) {
	for _, op := range operations() {
		for _, answer := range []int32{errSecDuplicateItem, errSecItemNotFound, errSecAuthFailed, errSecUserCanceled, errSecInvalidOwnerEdit, -34018} {
			t.Run(op.name+" "+strconv.Itoa(int(answer)), func(t *testing.T) {
				keychain := systemKeychain{path: aKeychainFile(t), ui: nil, lock: unlockedKeychain(&eventLog{})}
				var status int32

				calls := recordItemCalls(answer, answer, answer, func() { status = op.call(keychain, false) })

				assert.Equal(t, answer, status)
				require.Len(t, calls, 1, "the call was made once, and nothing else was asked of the keychain")
				assert.Equal(t, op.recorded, calls[0].name)
			})
		}
	}
}

// A read copies what the keychain returns into the buffer, and says the length that the item has.
func TestAReadOfTheSystemKeychainCopiesTheDataAndSaysItsLength(t *testing.T) {
	keychain := systemKeychain{path: aKeychainFile(t), ui: nil, lock: unlockedKeychain(&eventLog{})}
	buffer := make([]byte, KeySize+1)
	var length int

	recordItemCalls(errSecSuccess, errSecSuccess, errSecSuccess, func() { length, _ = keychain.read(context.Background(), testedItem, buffer, false) })

	assert.Equal(t, KeySize, length)
	assert.Equal(t, byte(1), buffer[0], "what the keychain returned is in the buffer")
	assert.Equal(t, make([]byte, KeySize), buffer[1:], "and no more of it than there was")
}

// A call that may not prompt never asks a keychain that is locked for an item: it answers that a person would have to be asked, at
// once, and makes no call into the keychain, and does not touch the setting either. That is what keeps the unlock dialog from a
// call that nobody is there to answer, which refusing prompts does not do once the process has made a call that could prompt.
func TestACallThatMayNotPromptNeverAsksAKeychainThatIsLockedForAnything(t *testing.T) {
	for _, op := range operations() {
		t.Run(op.name, func(t *testing.T) {
			log := &eventLog{}
			keychain := systemKeychain{path: aKeychainFile(t), ui: &interfaceSpy{setting: true, log: log}, lock: &lockSpy{isLocked: true, log: log}}
			var status int32

			calls := recordItemCalls(errSecSuccess, errSecSuccess, errSecSuccess, func() { status = op.call(keychain, false) })

			assert.Equal(t, errSecInteractionNotAllowed, status)
			require.ErrorIs(t, classify(op.kind, status), ErrLocked, "which is the keychain being locked, and a key that is there")
			assert.Empty(t, calls, "no call into the keychain was made")
			assert.Equal(t, []string{"locked?"}, log.entries, "the lock was looked at, and nothing else was done")
		})
	}
}

// A call that may prompt unlocks a keychain that is locked first, which is what shows the unlock dialog to the person whose call it
// is, and makes its call once the keychain is unlocked; and it does not make it at all when the person does not unlock it.
func TestACallThatMayPromptUnlocksAKeychainThatIsLockedFirstAndGoesOnOnlyIfItIs(t *testing.T) {
	for _, op := range operations() {
		t.Run(op.name+" unlocked by the person", func(t *testing.T) {
			log := &eventLog{}
			lock := &lockSpy{isLocked: true, log: log}
			var status int32

			calls := recordItemCalls(errSecSuccess, errSecSuccess, errSecSuccess, func() {
				status = op.call(systemKeychain{path: aKeychainFile(t), ui: nil, lock: lock}, true)
			})

			assert.Equal(t, errSecSuccess, status)
			assert.Equal(t, []string{"locked?", "unlock"}, log.entries)
			require.Len(t, calls, 1, "the call was made once the keychain was unlocked")
			assert.Equal(t, "allowed", calls[0].interaction)
		})
		for _, refusal := range []int32{errSecUserCanceled, errSecAuthFailed} {
			t.Run(op.name+" not unlocked: "+strconv.Itoa(int(refusal)), func(t *testing.T) {
				log := &eventLog{}
				lock := &lockSpy{isLocked: true, log: log, unlockStatus: refusal}
				var status int32

				calls := recordItemCalls(errSecSuccess, errSecSuccess, errSecSuccess, func() {
					status = op.call(systemKeychain{path: aKeychainFile(t), ui: nil, lock: lock}, true)
				})

				assert.Equal(t, refusal, status, "the person's answer is the answer")
				require.ErrorIs(t, classify(op.kind, status), ErrLocked)
				assert.Equal(t, []string{"locked?", "unlock"}, log.entries)
				assert.Empty(t, calls, "and no call was made into a keychain that is locked")
			})
		}
	}
}

// A keychain that is not locked is asked by both, and a keychain whose lock cannot be told is asked by neither: what could not be
// asked is the answer.
func TestAKeychainThatIsNotLockedIsAskedByBothAndOneWhoseLockCannotBeToldByNeither(t *testing.T) {
	for _, op := range operations() {
		for _, interactive := range []bool{false, true} {
			t.Run(op.name+" interactive "+strconv.FormatBool(interactive), func(t *testing.T) {
				log := &eventLog{}
				ui := &interfaceSpy{setting: true, log: log}
				var status int32

				calls := recordItemCalls(errSecSuccess, errSecSuccess, errSecSuccess, func() {
					status = op.call(systemKeychain{path: aKeychainFile(t), ui: ui, lock: unlockedKeychain(log)}, interactive)
				})

				assert.Equal(t, errSecSuccess, status)
				assert.Len(t, calls, 1)
				if interactive {
					assert.Equal(t, []string{"locked?"}, log.entries, "a call that may prompt leaves the setting alone")
				} else {
					assert.Equal(t, []string{"locked?", "read", "allow false", "allow true"}, log.entries,
						"one that may not makes the keychain refuse to prompt for its length, and puts the setting back")
				}

				log = &eventLog{}
				calls = recordItemCalls(errSecSuccess, errSecSuccess, errSecSuccess, func() {
					status = op.call(systemKeychain{path: aKeychainFile(t), ui: nil, lock: &lockSpy{log: log, lockedStatus: statusNoSuchKeychain}}, interactive)
				})

				assert.Equal(t, statusNoSuchKeychain, status)
				assert.Empty(t, calls)
				assert.Equal(t, []string{"locked?"}, log.entries)
			})
		}
	}
}

// A call that may not prompt is made with the keychain refusing to prompt, and the setting is put back as it was, whatever the call
// answers; a setting that cannot be made is a call that is not made.
func TestAQuietCallRunsWithTheKeychainRefusingToPromptAndTheSettingIsPutBack(t *testing.T) {
	for _, previous := range []bool{true, false} {
		log := &eventLog{}
		spy := &interfaceSpy{setting: previous, log: log}
		var during bool

		status := quietly(spy, false, func() int32 {
			during = spy.setting
			return errSecAuthFailed
		})

		assert.Equal(t, errSecAuthFailed, status, "the answer of the call is the answer")
		assert.False(t, during, "the call was made with the keychain refusing to prompt")
		assert.Equal(t, previous, spy.setting, "and the setting is as it was")
		assert.Equal(t, []string{"read", "allow false", "allow " + strconv.FormatBool(previous)}, log.entries)
	}

	log := &eventLog{}
	spy := &interfaceSpy{setting: true, log: log}
	assert.Equal(t, errSecSuccess, quietly(spy, true, func() int32 { return errSecSuccess }))
	assert.Empty(t, log.entries, "a call that may prompt leaves the setting alone")

	refused := &interfaceSpy{setting: true, log: &eventLog{}, refuse: errSecInteractionNotAllowed}
	called := false
	status := quietly(refused, false, func() int32 {
		called = true
		return errSecSuccess
	})
	assert.Equal(t, errSecInteractionNotAllowed, status)
	assert.False(t, called, "a call that may not prompt is never made with the keychain free to")
}

// The setting that the operating system keeps is the process's, so that a call that leaves it changed would leave every later call of
// the host unable to prompt: after every call, the real setting is what it was before it.
func TestTheProcessesSettingOfWhetherTheKeychainMayPromptIsPutBackByEveryCall(t *testing.T) {
	system := systemInterface{}
	before, status := system.allowed()
	require.Equal(t, errSecSuccess, status)

	for _, op := range operations() {
		for _, interactive := range []bool{false, true} {
			recordItemCalls(errSecSuccess, errSecSuccess, errSecSuccess, func() {
				op.call(systemKeychain{path: aKeychainFile(t), ui: nil, lock: unlockedKeychain(&eventLog{})}, interactive)
			})

			after, _ := system.allowed()
			assert.Equal(t, before, after, "after a %s, interactive %v", op.name, interactive)
		}
	}
}

// The system lock says that a keychain is locked when the unlock bit of its status flags is not set, whatever the other bits are.
func TestTheSystemLockReadsTheUnlockBitOfTheStatusOfTheKeychain(t *testing.T) {
	for _, tc := range []struct {
		flags  uint32
		locked bool
	}{
		{flags: 0, locked: true},
		{flags: 2 | 4, locked: true},
		{flags: 1, locked: false},
		{flags: 1 | 2 | 4, locked: false},
	} {
		var locked bool
		var status int32

		recordItemCallsOver(tc.flags, errSecSuccess, errSecSuccess, errSecSuccess, func() {
			locked, status = systemLock{path: aKeychainFile(t)}.locked()
		})

		require.Equal(t, errSecSuccess, status)
		assert.Equal(t, tc.locked, locked, "status flags %d", tc.flags)
	}
}

// Through the system's own lock, with no spy: a call that may not prompt is refused, and makes no call into the keychain, when the
// status of the keychain says that it is locked, and goes on when it does not.
func TestACallThatMayNotPromptIsRefusedBySystemLockWhenTheStatusOfTheKeychainSaysLocked(t *testing.T) {
	for _, op := range operations() {
		for flags, locked := range map[uint32]bool{0: true, unlockedStatusFlags: false} {
			t.Run(op.name+" flags "+strconv.Itoa(int(flags)), func(t *testing.T) {
				keychain := systemKeychain{path: aKeychainFile(t), ui: nil, lock: nil}
				var status int32

				calls := recordItemCallsOver(flags, errSecSuccess, errSecSuccess, errSecSuccess, func() { status = op.call(keychain, false) })

				if locked {
					assert.Equal(t, errSecInteractionNotAllowed, status)
					assert.Empty(t, calls, "no call into the keychain was made")
				} else {
					assert.Equal(t, errSecSuccess, status)
					assert.Len(t, calls, 1)
				}
			})
		}
	}
}

// What SecItemCopyMatching returns is the caller's to release: a read gives back what it was handed, whether it is data or not, and
// copies as much of the data as the buffer holds while it says the length that the data has.
func TestWhatTheKeychainReturnsIsCopiedOutAndGivenBack(t *testing.T) {
	key := make([]byte, KeySize)
	for i := range key {
		key[i] = byte(i + 1)
	}

	whole := takeDataOf(key, KeySize+1, false)
	assert.Equal(t, errSecSuccess, whole.status)
	assert.Equal(t, key, whole.copied)
	assert.Equal(t, KeySize, whole.length)
	assert.Equal(t, 1, whole.references, "the data that was returned is given back")

	longer := takeDataOf(slices.Concat(key, []byte{0xff, 0xfe}), KeySize+1, false)
	assert.Equal(t, errSecSuccess, longer.status)
	assert.Equal(t, KeySize+2, longer.length, "the length is the item's, and not the buffer's")
	assert.Equal(t, slices.Concat(key, []byte{0xff}), longer.copied, "and as much as the buffer holds is copied")
	assert.Equal(t, 1, longer.references)

	other := takeDataOf(key, KeySize+1, true)
	assert.NotEqual(t, errSecSuccess, other.status, "a result that is not data is no key")
	require.ErrorIs(t, classify(operationOpen, other.status), ErrUnavailable, "and says that nothing could be read, not that the key is gone")
	assert.Equal(t, 0, other.length)
	assert.Equal(t, 1, other.references, "and is given back as well")
}
