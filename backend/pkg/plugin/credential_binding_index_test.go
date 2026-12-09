package plugin

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// What a start does while the key of the credential store is not available (the keychain is locked, the key is gone, the file was keyed by another
// kind of custody, the build has no custody): the connection that the clear index of the store file lists no record of bindings for is started, as an
// unbound connection is, and the one that it lists a record for is refused as it was (credential_binding.go, startWithoutTheKey). Over a real store in a
// real state root; the same with a real plugin process is in credential_binding_index_child_test.go.

// keyIsUnavailable says whether a store that is in the state is locked for want of its key, as opposed to a file that is damaged or of another version.
func keyIsUnavailable(state credentialstore.State) bool {
	switch state {
	case credentialstore.LockedNoCustody, credentialstore.LockedCustodyLocked, credentialstore.LockedKeyMissing, credentialstore.LockedKindMismatch:
		return true
	case credentialstore.Empty, credentialstore.Ready, credentialstore.LockedDamaged, credentialstore.LockedUnsupportedVersion:
		return false
	}
	return false
}

// storeSpy notes what reaches the store that the host's records are given. The records may ask it to list and to give a record, to put one, to remove
// one, to erase an owner's and to reset it, and for the clear index of its file.
type storeSpy struct {
	mu    sync.Mutex
	calls []string
}

func (s *storeSpy) note(call string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, call)
}

// called is the names of the calls that reached the store, each once, in order of name.
func (s *storeSpy) called() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Compact(slices.Sorted(slices.Values(s.calls)))
}

// spiedStore is a store that notes its calls into a storeSpy and lets them through.
type spiedStore struct {
	recordStore
	spy *storeSpy
}

func (s *spiedStore) EraseOwner(ctx context.Context, owner string) error {
	s.spy.note("EraseOwner")
	return s.recordStore.EraseOwner(ctx, owner)
}

func (s *spiedStore) List(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.Summary, error) {
	s.spy.note("List")
	return s.recordStore.List(ctx, owner, kind)
}

func (s *spiedStore) ListWithDamaged(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.Summary, error) {
	s.spy.note("ListWithDamaged")
	return s.recordStore.ListWithDamaged(ctx, owner, kind)
}

func (s *spiedStore) UnauthenticatedIndex(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.IndexEntry, error) {
	s.spy.note("UnauthenticatedIndex")
	return s.recordStore.UnauthenticatedIndex(ctx, owner, kind)
}

func (s *spiedStore) Get(ctx context.Context, id string) (credentialstore.Record, error) {
	s.spy.note("Get")
	return s.recordStore.Get(ctx, id)
}

func (s *spiedStore) Put(ctx context.Context, record credentialstore.Record) error {
	s.spy.note("Put")
	return s.recordStore.Put(ctx, record)
}

func (s *spiedStore) Delete(ctx context.Context, id string) error {
	s.spy.note("Delete")
	return s.recordStore.Delete(ctx, id)
}

func (s *spiedStore) Reset(ctx context.Context, beside ...string) (credentialstore.ResetResult, error) {
	s.spy.note("Reset")
	return s.recordStore.Reset(ctx, beside...)
}

// spyOnTheStore puts a spy in front of every store that the host's records are given from now on.
func (f *bindingFixture) spyOnTheStore() *storeSpy {
	f.t.Helper()
	spy := &storeSpy{}
	inner := f.records.storeFor
	f.records.storeFor = func(ctx context.Context) (recordStore, error) {
		store, err := inner(ctx)
		if err != nil {
			return nil, err
		}
		return &spiedStore{recordStore: store, spy: spy}, nil
	}
	return spy
}

// indexFailingStore is a store whose clear index cannot be had: it answers failure instead, whatever the file holds.
type indexFailingStore struct {
	recordStore
	failure error
}

func (s *indexFailingStore) UnauthenticatedIndex(context.Context, string, credentialstore.Kind) ([]credentialstore.IndexEntry, error) {
	return nil, s.failure
}

// failTheIndexWith makes the clear index of every store that the host's records are given from now on fail with the error.
func (f *bindingFixture) failTheIndexWith(failure error) {
	f.t.Helper()
	inner := f.records.storeFor
	f.records.storeFor = func(ctx context.Context) (recordStore, error) {
		store, err := inner(ctx)
		if err != nil {
			return nil, err
		}
		return &indexFailingStore{recordStore: store, failure: failure}, nil
	}
}

// provisionalOf is the connections of the plugin whose start was decided from the clear index of a store that could not be opened, in order.
func (f *bindingFixture) provisionalOf(plugin string) []string {
	f.pm.credentialBinds.mu.Lock()
	defer f.pm.credentialBinds.mu.Unlock()
	return slices.Sorted(maps.Keys(f.pm.credentialBinds.provisional[plugin]))
}

// ownersKnown is whether the host knows which owners hold a record of bindings, and the owners that it has.
func ownersKnown(records *CredentialRecords) (bool, []string) {
	records.unbindMu.Lock()
	defer records.unbindMu.Unlock()
	return records.holdsKnown, slices.Sorted(maps.Keys(records.holds))
}

// requireAttachedNothing requires that every set that the plugin was attached is the empty one, whichever connection it was for.
func (f *bindingFixture) requireAttachedNothing(plugin string) {
	f.t.Helper()
	for _, attached := range f.attached(plugin) {
		require.Empty(f.t, attached.slots, "nothing was attached to a connection but the empty set, whatever the index says")
		require.Empty(f.t, attached.refs, "and no reference was made")
	}
}

// storeEntry is one record of a store file as its framing has it: its id, owner and kind in the clear, and the bytes of the whole entry.
type storeEntry struct {
	id, owner, kind string
	raw             []byte
}

// splitStoreFile reads the framing of a store file of the first version, from the layout that credentialstore/format.go documents and not from the
// store's code: the head, the entries and the tag. Nothing here has the key, and the tag is not checked.
func splitStoreFile(t *testing.T, data []byte) ([]byte, []storeEntry, []byte) {
	t.Helper()
	const (
		magicAndVersion = 8 + 2
		storeIDAndGen   = 16 + 8
		keyID           = 32
		countBytes      = 4
		wrappedKey      = 60
		tagBytes        = 32
	)
	kindAt := magicAndVersion + storeIDAndGen
	headEnd := kindAt + 1 + int(data[kindAt]) + keyID
	count := int(binary.BigEndian.Uint32(data[headEnd:]))
	cursor, end := headEnd+countBytes, len(data)-tagBytes
	text := func() string {
		size := int(data[cursor])
		value := string(data[cursor+1 : cursor+1+size])
		cursor += 1 + size
		return value
	}
	entries := make([]storeEntry, 0, count)
	for range count {
		start := cursor
		id, owner, kind := text(), text(), text()
		cursor += wrappedKey
		cursor += countBytes + int(binary.BigEndian.Uint32(data[cursor:]))
		entries = append(entries, storeEntry{id: id, owner: owner, kind: kind, raw: data[start:cursor]})
	}
	require.Equal(t, end, cursor, "the entries end where the tag begins")
	return data[:headEnd], entries, data[end:]
}

// forgedEntry is an entry that the framing admits and that holds nothing: a wrapped key and a payload of zeros, the shortest that the framing allows.
func forgedEntry(id, owner, kind string) storeEntry {
	const wrappedKey, shortestPayload = 60, 28
	raw := []byte{byte(len(id))}
	raw = append(raw, id...)
	raw = append(raw, byte(len(owner)))
	raw = append(raw, owner...)
	raw = append(raw, byte(len(kind)))
	raw = append(raw, kind...)
	raw = append(raw, make([]byte, wrappedKey)...)
	raw = binary.BigEndian.AppendUint32(raw, shortestPayload)
	raw = append(raw, make([]byte, shortestPayload)...)
	return storeEntry{id: id, owner: owner, kind: kind, raw: raw}
}

// forgeIndex is the store file with the entries that drop names left out and the ones that add makes put in, in the order of their ids, and with the tag that
// was there, which no longer verifies: what someone who can write the file and has no key can make of it.
func forgeIndex(t *testing.T, data []byte, drop func(storeEntry) bool, add ...storeEntry) []byte {
	t.Helper()
	head, entries, tag := splitStoreFile(t, data)
	kept := slices.DeleteFunc(slices.Clone(entries), drop)
	entries = slices.SortedFunc(slices.Values(append(kept, add...)), func(a, b storeEntry) int { return strings.Compare(a.id, b.id) })
	forged := bytes.Clone(head)
	forged = binary.BigEndian.AppendUint32(forged, uint32(len(entries)))
	for _, entry := range entries {
		forged = append(forged, entry.raw...)
	}
	return append(forged, tag...)
}

// A store whose key is not available, in each way that it can be not, takes down no connection but the ones that have a record of bindings: the one that
// has none is started, attached the empty set and nothing else, the one that has a record is refused as it was, with nothing attached for it. The
// plugin's bindings are not marked as read, nothing is written, no record is asked of the store, and the start that the key allows decides again.
func TestWhileTheKeyOfTheStoreIsNotAvailableAConnectionWithNoRecordOfBindingsStartsAndOneWithARecordIsRefused(t *testing.T) {
	for _, row := range unreadableStoreRows() {
		if !keyIsUnavailable(row.want) {
			continue
		}
		t.Run(row.name, func(t *testing.T) {
			f := newBindingFixture(t)
			f.install(bindingPluginA, bindingInventory(bindingPluginA))
			token := f.createToken(bindingPluginA, "secret-a")
			bound, unbound := bindingConnection("bound"), bindingConnection("unbound")
			f.set(bindingPluginA, bound, api, token)
			custody, restore := row.damage(t, f.cf)
			f.custody = custody
			f.restart()
			require.Equal(t, row.want, f.held.State(), "precondition: the store is locked for want of its key")
			before := f.cf.storeBytes(t)
			spy := f.spyOnTheStore()

			require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, bound, 0), "the connection that has a record is refused as it was")
			require.NoError(t, f.attach(bindingPluginA, unbound, 0), "and the one that has none is started")
			require.NoError(t, f.attach(bindingPluginA, unbound, 1), "at each start, for the decision is made again at each")

			attached := f.attached(bindingPluginA)
			require.Len(t, attached, 2, "nothing was attached for the connection that was refused")
			f.requireAttachedNothing(bindingPluginA)
			assert.Equal(t, []string{unbound}, f.provisionalOf(bindingPluginA), "the start of the connection that has none was decided from the index")
			assert.False(t, f.pm.credentialBinds.bindingsRead(bindingPluginA), "and the plugin's bindings are not marked as read: nothing in the table was authenticated")
			assert.False(t, f.pm.BindsCredentialSources(bindingPluginA, bound), "the table says nothing of what is bound")
			assert.ElementsMatch(t, []string{"ListWithDamaged", "UnauthenticatedIndex"}, spy.called(), "the store was asked for no record, and for no change")
			assert.Equal(t, before, f.cf.storeBytes(t), "the store file is as it was")
			assert.Equal(t, []string{credentialStoreFile, credentialLockFile}, credentialFilesOf(t, f.cf.svc.Root()), "and no file was made beside it")
			said := f.said()
			assert.Equal(t, 1, strings.Count(said, "so the start of its connection is refused"), "only the refused start says so")
			assert.NotContains(t, said, storedSentinel, "and it names no connection")

			f.custody = restore()
			f.held = f.open(t.Context())
			require.NoError(t, f.attach(bindingPluginA, bound, 1), "once the key is available the connection takes its binding")
			assert.Equal(t, []string{api}, f.attached(bindingPluginA)[2].slots)
			assert.True(t, f.pm.credentialBinds.bindingsRead(bindingPluginA), "and the table was read, with the key")
			assert.Empty(t, f.provisionalOf(bindingPluginA), "which is all that the decision was")
			require.NoError(t, f.attach(bindingPluginA, unbound, 2))
			assert.Empty(t, f.attached(bindingPluginA)[3].slots)
		})
	}
}

// A keychain that locks after the host started is not a store that was opened without its key: the store that the host holds is Ready, and what fails is the
// key, at the first read of the plugin's bindings. The connection that has no record is started all the same, the one that has is refused, and nothing asked
// the keychain to prompt.
func TestAKeychainThatLocksAfterTheHostStartedDoesNotTakeDownTheConnectionsBoundToNothing(t *testing.T) {
	f, keychain := newKeychainFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	bound, unbound := bindingConnection("bound"), bindingConnection("unbound")
	f.set(bindingPluginA, bound, api, token)
	f.restart()
	keychain.forgetDialogs()
	require.Equal(t, credentialstore.Ready, f.held.State(), "the host started with the keychain unlocked")
	keychain.lock()

	require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, bound, 0))
	require.NoError(t, f.attach(bindingPluginA, unbound, 0))

	require.Len(t, f.attached(bindingPluginA), 1, "nothing was attached for the connection that was refused")
	f.requireAttachedNothing(bindingPluginA)
	require.Equal(t, credentialstore.Ready, f.held.State(), "the store is Ready still: it is its key that is gone")
	require.Zero(t, keychain.raised(), "and nothing asked the keychain to prompt")
	keychain.unlock()
	require.NoError(t, f.attach(bindingPluginA, bound, 1), "the keychain unlocked, the connection takes its binding")
	require.Equal(t, []string{api}, f.attached(bindingPluginA)[1].slots)
}

// What was decided from the index is decided again at the next start, and is never taken for what the table says: a connection that was started because no
// record of bindings was in the file, and bound afterwards (a person unlocks the keychain, binds it, and the keychain locks again), is refused by the start
// that follows, whether the host has run on or begins again over the same file. The status of the store says what it said: the keychain is locked.
func TestTheDecisionFromTheIndexIsMadeAgainAtEveryStartAndIsNeverStaleOnceTheConnectionIsBound(t *testing.T) {
	f, keychain := newKeychainFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	late := bindingConnection("late")
	keychain.lock()
	f.restart()
	keychain.forgetDialogs()
	status, _, ok := f.records.status(t.Context())
	require.True(t, ok)
	require.Equal(t, CredentialStoreStatus{Usable: false, Reason: StoredReasonCustodyLocked, Recovery: StoreRecoveryRetry}, status)

	require.NoError(t, f.attach(bindingPluginA, late, 0), "no record of bindings is in the file: the connection is started, as the index says")
	require.Equal(t, []string{late}, f.provisionalOf(bindingPluginA))
	after, _, ok := f.records.status(t.Context())
	require.True(t, ok)
	require.Equal(t, status, after, "and the status says what it said")

	keychain.unlock()
	f.set(bindingPluginA, late, api, token) // A person binds it, with the keychain unlocked: the record is written, and the table is read.
	keychain.lock()
	require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, late, 1), "bound now: refused, and not started on what was decided before")
	require.Empty(t, f.provisionalOf(bindingPluginA), "the table was read, and says what is bound")
	f.restart()
	keychain.forgetDialogs()
	require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, late, 0), "a host that begins again over the same file is told by the index")

	keychain.unlock()
	require.NoError(t, f.attach(bindingPluginA, late, 1))
	require.Equal(t, []string{api}, f.attached(bindingPluginA)[0].slots, "and with the key the connection takes its binding")
	require.Zero(t, keychain.raised(), "no start asked the keychain to prompt")
}

// A store file that cannot be taken for the one generation of the store is not read for its index, whatever the key would have made of it: every connection
// of the plugin is refused as it was, the one that has a record and the one that has none, and nothing is attached or decided. A file that is damaged or of
// another version is not read for it either (the store is not locked for want of its key), and neither is an index that cannot be had. Each shape is
// made of a file that, as it was, started the connection that has no record, so that it is the shape that refuses it.
func TestWhatTheIndexCannotBeTakenForRefusesEveryConnectionOfThePluginAsItWas(t *testing.T) {
	rewrite := func(from, to string, copyOnly bool) func(*testing.T, string) {
		return func(t *testing.T, root string) {
			t.Helper()
			data, err := os.ReadFile(filepath.Join(root, from))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(root, to), data, 0o600))
			if !copyOnly {
				require.NoError(t, os.Remove(filepath.Join(root, from)))
			}
		}
	}
	otherVersion := func(t *testing.T, data []byte) []byte {
		t.Helper()
		changed := bytes.Clone(data)
		binary.BigEndian.PutUint16(changed[len("OVCREDS\x00"):], unknownStoreVersion)
		return changed
	}
	shapes := []struct {
		name    string
		files   func(t *testing.T, root string)
		failure error
		want    credentialstore.State
	}{
		{"a temporary file that is a whole generation, beside the store file", rewrite(credentialStoreFile, storeNewFileName, true), nil, credentialstore.LockedNoCustody},
		{"an old file that is a whole generation, beside the store file", rewrite(credentialStoreFile, storeOldFileName, true), nil, credentialstore.LockedNoCustody},
		{"the store file is gone, and a temporary file holds the store", rewrite(credentialStoreFile, storeNewFileName, false), nil, credentialstore.LockedNoCustody},
		{"the store file is gone, and an old file holds the store", rewrite(credentialStoreFile, storeOldFileName, false), nil, credentialstore.LockedNoCustody},
		{"the store file is zeros, and a temporary file holds the store", func(t *testing.T, root string) {
			rewrite(credentialStoreFile, storeNewFileName, true)(t, root)
			data, err := os.ReadFile(filepath.Join(root, credentialStoreFile))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(root, credentialStoreFile), make([]byte, len(data)), 0o600))
		}, nil, credentialstore.LockedNoCustody},
		{"a store file that is damaged in its framing", func(t *testing.T, root string) {
			data, err := os.ReadFile(filepath.Join(root, credentialStoreFile))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(root, credentialStoreFile), data[:len(data)/2], 0o600))
		}, nil, credentialstore.LockedDamaged},
		{"a store file of another version", func(t *testing.T, root string) {
			data, err := os.ReadFile(filepath.Join(root, credentialStoreFile))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(root, credentialStoreFile), otherVersion(t, data), 0o600))
		}, nil, credentialstore.LockedUnsupportedVersion},
		{"a temporary file of another version, beside the store file", func(t *testing.T, root string) {
			data, err := os.ReadFile(filepath.Join(root, credentialStoreFile))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(root, storeNewFileName), otherVersion(t, data), 0o600))
		}, nil, credentialstore.LockedUnsupportedVersion},
		{"a name of the store that is not a file", func(t *testing.T, root string) {
			require.NoError(t, os.Mkdir(filepath.Join(root, storeOldFileName), 0o700))
		}, nil, credentialstore.LockedDamaged},
		{"a store file that is not private", func(t *testing.T, root string) {
			if runtime.GOOS == "windows" {
				t.Skip("Windows files have no permission bits")
			}
			require.NoError(t, os.Chmod(filepath.Join(root, credentialStoreFile), 0o644))
		}, nil, credentialstore.LockedDamaged},
		{"an index that cannot be had for a failure of the file system", nil, credentialstore.ErrIO, credentialstore.LockedNoCustody},
		{"an index that cannot be had for any other reason", nil, errors.New("anything else"), credentialstore.LockedNoCustody},
		{"an index of a file that was found damaged meanwhile", nil, errors.Join(credentialstore.ErrLocked, credentialstore.ErrDamaged), credentialstore.LockedNoCustody},
		{"an index of a store that is not locked any more", nil, fmt.Errorf("%w: state", credentialstore.ErrInvalid), credentialstore.LockedNoCustody},
	}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			f := newBindingFixture(t)
			f.install(bindingPluginA, bindingInventory(bindingPluginA))
			token := f.createToken(bindingPluginA, "secret-a")
			bound, unbound := bindingConnection("bound"), bindingConnection("unbound")
			f.set(bindingPluginA, bound, api, token)
			f.custody = keycustody.Unavailable{}
			f.restart()
			require.NoError(t, f.attach(bindingPluginA, unbound, 0), "control: with the file as it was, the connection that has no record is started")
			if shape.files != nil {
				shape.files(t, f.cf.svc.Root())
			}
			f.restart()
			require.Equal(t, shape.want, f.held.State(), "precondition: the state that the store is in")
			if shape.failure != nil {
				f.failTheIndexWith(shape.failure)
			}

			for _, connection := range []string{bound, unbound} {
				require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, connection, 0), "refused as it was")
			}

			require.Empty(t, f.attached(bindingPluginA), "nothing was attached")
			require.Empty(t, f.provisionalOf(bindingPluginA), "and nothing was decided from the index")
			require.False(t, f.pm.credentialBinds.bindingsRead(bindingPluginA))
			require.Equal(t, 2, strings.Count(f.said(), "so the start of its connection is refused"), "each refused start says so")
		})
	}
}

// A forged index is what someone who can write the file and has no key makes of it: a connection that is bound starts unbound, which the store accepts as it
// accepts that the file is deleted, and a connection that has no record is refused. It is all that a forged index does: no credential is attached, no lease is
// made, nothing is asked of the store but its list and its index, nothing is erased or removed, the file is as it was, and the owners that the host knows to
// hold a record are not narrowed by it, so that a removal is still owed for a connection that the index called unbound. And once the key is back the
// forgery is of no consequence: the file is read with it.
func TestAForgedIndexCanOnlyMakeAConnectionStartUnboundOrRefuseItAndDecidesNothingElse(t *testing.T) {
	f, keychain := newKeychainFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	bound, unbound, third, fourth := bindingConnection("bound"), bindingConnection("unbound"), bindingConnection("third"), bindingConnection("fourth")
	f.set(bindingPluginA, bound, api, token)
	f.set(bindingPluginA, third, api, token)
	root := f.cf.svc.Root()
	storePath := filepath.Join(root, credentialStoreFile)
	genuine := f.cf.storeBytes(t)
	forged := forgeIndex(t, genuine,
		func(e storeEntry) bool { return e.id == bindingRecordID(bindingPluginA, bound) },
		forgedEntry(bindingRecordID(bindingPluginA, unbound), bindingPluginA, "binding"),
		forgedEntry(bindingRecordID(bindingPluginA, fourth), bindingPluginB, "credential"),
		forgedEntry("a-credential-that-nobody-entered", bindingPluginA, "credential"),
		forgedEntry(bindingRecordID(bindingPluginB, bound), bindingPluginB, "binding"),
	)
	require.NoError(t, os.WriteFile(storePath, forged, 0o600))
	withKey, err := credentialstore.Open(t.Context(), f.pm.stateRoot, f.cf.custody, time.Now)
	require.NoError(t, err)
	require.Equal(t, credentialstore.LockedDamaged, withKey.State(), "a control: with the key the file is found to be forged, which only the key can find")
	require.Equal(t, forged, f.cf.storeBytes(t), "and nothing was repaired")
	keychain.lock()
	f.restart()
	keychain.forgetDialogs()
	require.Equal(t, credentialstore.LockedCustodyLocked, f.held.State())
	f.pm.settleOwedAtStart(t.Context()) // The start of the host cannot list the records of bindings: it does not know which owners hold one.
	known, owners := ownersKnown(f.records)
	require.False(t, known)
	require.Empty(t, owners)
	spy := f.spyOnTheStore()

	require.NoError(t, f.attach(bindingPluginA, bound, 0), "a connection that is bound is started unbound: the accepted equivalent of the deletion of the file")
	require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, unbound, 0), "and one that has no record is refused for the entry that was put in")
	require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, third, 0))
	require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, fourth, 0), "so is one for whose id an entry of another owner and kind was put in: it is a record that is there")

	f.requireAttachedNothing(bindingPluginA)
	require.Len(t, f.attached(bindingPluginA), 1)
	require.ElementsMatch(t, []string{"ListWithDamaged", "UnauthenticatedIndex"}, spy.called(), "the store was asked for no record, and for no change")
	require.Equal(t, forged, f.cf.storeBytes(t), "and the file is as it was")
	require.Equal(t, []string{credentialStoreFile, credentialLockFile}, credentialFilesOf(t, root), "with no file beside it")
	require.Nil(t, owedOnDisk(t, root))
	require.Nil(t, unbindOnDisk(t, root))
	known, owners = ownersKnown(f.records)
	require.False(t, known, "the owners that hold a record are not known from an index that nothing authenticates")
	require.Empty(t, owners)
	require.False(t, f.records.knowsNoBindings(bindingPluginA))
	require.False(t, f.pm.credentialBinds.bindingsRead(bindingPluginA))

	require.NoError(t, os.WriteFile(storePath, genuine, 0o600))
	require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, bound, 1), "every start decides again, from the index as the file has it then: it lists the record that the forged one did not")
	require.Empty(t, f.provisionalOf(bindingPluginA), "and what the first start was granted is gone with it")
	require.NoError(t, os.WriteFile(storePath, forged, 0o600))

	f.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, bound)
	require.Equal(t, []string{removalOf(bindingPluginA, bound)}, unbindOnDisk(t, root), "the removal of the connection that the index called unbound is owed all the same")

	require.NoError(t, os.WriteFile(storePath, genuine, 0o600))
	keychain.unlock()
	require.NoError(t, f.attach(bindingPluginA, bound, 1), "the removal that is owed is made first, with the key, and the connection starts with none")
	require.Empty(t, f.attached(bindingPluginA)[1].slots)
	require.NoError(t, f.attach(bindingPluginA, third, 1), "and the connection that has a record takes its binding")
	require.Equal(t, []string{api}, f.attached(bindingPluginA)[2].slots)
	require.Empty(t, unbindOnDisk(t, root))
	require.Zero(t, keychain.raised())
}

// The removals and the erasures that are owed are decided before the index and as they were. The removal of a connection's record that is owed, in this run or
// in an earlier one, refuses the start of that connection until it is made, the record being in the file that the index lists: no connection created under the
// ID of a removed one is started on what it was bound to. A connection that has no record, whose own removal is not owed, is started all the same; a list of the
// removals that cannot be relied on is refused as that, and a list of the erasures that cannot be read as that. The erasure that an uninstall owes is
// decided from the list, where the old installation's records are in the index and are not asked.
func TestOwedRemovalsAndErasuresAreDecidedBeforeTheIndexAndAsTheyWere(t *testing.T) {
	fresh := bindingConnection("fresh")
	t.Run("a removal that was owed in an earlier run", func(t *testing.T) {
		r := newRemovalFixture(t, true)
		root := r.cf.svc.Root()
		r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
		require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root))
		r.restart()
		r.keychain.forgetDialogs()
		require.False(t, r.hinted(bindingPluginA, r.removed), "a new run remembers nothing of it, and the list does")

		require.ErrorIs(t, r.attach(bindingPluginA, r.removed, 0), resource.ErrCredentialStoreUnreadable, "the connection that is created under the ID is refused")
		require.ErrorIs(t, r.attach(bindingPluginA, r.kept, 0), resource.ErrCredentialStoreUnreadable, "so is the one that has a record, by the index")
		require.NoError(t, r.attach(bindingPluginA, fresh, 0), "and the one that has none is started: the removal that is owed is not its own")

		require.Len(t, r.attached(bindingPluginA), 1)
		r.requireAttachedNothing(bindingPluginA)
		require.Equal(t, []string{removalOf(bindingPluginA, r.removed)}, unbindOnDisk(t, root), "the removal is still owed")
		require.True(t, r.holdsBinding(r.removed), "and its record is in the store, which nothing could remove")
		r.keychain.unlock()
		require.NoError(t, r.attach(bindingPluginA, r.removed, 1), "with the key the removal is made first, and the connection starts with none")
		require.Empty(t, r.attached(bindingPluginA)[1].slots)
		require.False(t, r.holdsBinding(r.removed))
		require.NoError(t, r.attach(bindingPluginA, r.kept, 0))
		require.Equal(t, []string{api}, r.attached(bindingPluginA)[2].slots)
		require.Empty(t, unbindOnDisk(t, root))
	})
	t.Run("a removal that is owed in this run", func(t *testing.T) {
		r := newRemovalFixture(t, true)
		r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
		require.True(t, r.hinted(bindingPluginA, r.removed))

		require.ErrorIs(t, r.attach(bindingPluginA, r.removed, 0), resource.ErrCredentialStoreUnreadable)
		require.NoError(t, r.attach(bindingPluginA, fresh, 0))

		require.Len(t, r.attached(bindingPluginA), 1)
		r.requireAttachedNothing(bindingPluginA)
	})
	t.Run("a list of removals that cannot be relied on", func(t *testing.T) {
		r := newRemovalFixture(t, true)
		require.NoError(t, os.WriteFile(filepath.Join(r.cf.svc.Root(), unbindFile), []byte("not a list"), 0o600))

		for _, connection := range []string{fresh, r.kept} {
			require.ErrorIs(t, r.attach(bindingPluginA, connection, 0), resource.ErrCredentialRemovalListUnusable, "refused as that, and not as a store that cannot be read")
		}

		require.Empty(t, r.attached(bindingPluginA))
		require.Contains(t, r.said(), owedReasonRemovalListUnusable)
	})
	t.Run("a list of erasures that cannot be read", func(t *testing.T) {
		f := newBindingFixture(t)
		f.install(bindingPluginA, bindingInventory(bindingPluginA))
		token := f.createToken(bindingPluginA, "secret-a")
		bound := bindingConnection("bound")
		f.set(bindingPluginA, bound, api, token)
		custody, _ := unreadableStoreRows()[1].damage(t, f.cf) // The key is missing.
		f.custody = custody
		f.restart()
		require.Equal(t, credentialstore.LockedKeyMissing, f.held.State())
		require.NoError(t, os.WriteFile(filepath.Join(f.cf.svc.Root(), owedFile), []byte("this is not a list"), 0o600))

		for _, connection := range []string{bound, fresh} {
			require.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, connection, 0))
		}

		require.Empty(t, f.attached(bindingPluginA))
		require.Contains(t, f.said(), string(StoredReasonOwedListUnreadable))
	})
	t.Run("an erasure that is owed for the plugin", func(t *testing.T) {
		f := newBindingFixture(t)
		f.install(bindingPluginA, bindingInventory(bindingPluginA))
		token := f.createToken(bindingPluginA, "secret-a")
		one := bindingConnection("one")
		f.set(bindingPluginA, one, api, token)
		custody, restore := unreadableStoreRows()[1].damage(t, f.cf) // The key is missing.
		f.custody = custody
		f.held = f.open(t.Context())
		_, err := f.pm.UninstallPlugin(bindingPluginA)
		require.NoError(t, err)
		require.Equal(t, []string{bindingPluginA}, owedOnDisk(t, f.cf.svc.Root()), "the erasure is owed")
		installPluginFixture(t, f.pm, bindingPluginA, []string{"credential"}, true)
		f.load(bindingPluginA)
		index, err := f.held.UnauthenticatedIndex(t.Context(), bindingPluginA, credentialstore.KindBinding)
		require.NoError(t, err)
		require.Equal(t, []credentialstore.IndexEntry{{ID: bindingRecordID(bindingPluginA, one), Owner: bindingPluginA, Kind: credentialstore.KindBinding}}, index,
			"precondition: the index lists the record of the old installation's binding of the connection")
		spy := f.spyOnTheStore()

		require.NoError(t, f.attach(bindingPluginA, one, 0), "the plugin installed again has nothing bound: the erasure that is owed says so")

		require.Empty(t, f.attached(bindingPluginA)[0].slots)
		require.NotContains(t, spy.called(), "UnauthenticatedIndex", "and the index is not asked what the old installation bound")
		require.Empty(t, f.provisionalOf(bindingPluginA))
		f.custody = restore()
		f.held = f.open(t.Context())
		require.Empty(t, f.listed(bindingPluginA, ""), "once the key is back the records of the old installation are erased")
	})
}

// A plugin that declares no slot has nothing bound and no bindings to read: whatever the store is, its start does not reach for the store at all, and the
// index of the file is not read for it.
func TestAPluginThatDeclaresNoSlotIsNotReadThroughTheIndexWhateverTheStoreIs(t *testing.T) {
	f := newBindingFixture(t)
	inventory := bindingInventory(bindingPluginA)
	inventory.Slots = nil
	f.install(bindingPluginA, inventory)
	f.createToken(bindingPluginA, "secret-a")
	custody, _ := unreadableStoreRows()[0].damage(t, f.cf) // There is no custody.
	f.custody = custody
	f.restart()
	require.Equal(t, credentialstore.LockedNoCustody, f.held.State())
	spy := f.spyOnTheStore()

	require.NoError(t, f.attach(bindingPluginA, "any-connection", 0))

	require.Empty(t, spy.called(), "nothing of the store was asked")
	require.Empty(t, f.said())
	require.Empty(t, f.attached(bindingPluginA))
	require.Empty(t, f.provisionalOf(bindingPluginA))
}

// Starts that are made together while the key is not available are each decided for their own connection, and none takes the decision of another: the
// connections that have a record are refused and the others are started, and with the key every one takes what it is bound to.
func TestStartsMadeTogetherWhileTheKeyIsNotAvailableAreEachDecidedForTheirOwnConnection(t *testing.T) {
	const connections = 8
	f, keychain := newKeychainFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	ids := make([]string, connections)
	var unbound []string
	for i := range ids {
		ids[i] = bindingConnection(fmt.Sprintf("conn-%d", i))
		if i%2 == 0 {
			f.set(bindingPluginA, ids[i], api, token)
		} else {
			unbound = append(unbound, ids[i])
		}
	}
	keychain.lock()
	f.restart()
	keychain.forgetDialogs()
	each := func(do func(i int)) {
		var done sync.WaitGroup
		for i := range ids {
			done.Add(1)
			go func() {
				defer done.Done()
				do(i)
			}()
		}
		done.Wait()
	}

	each(func(i int) {
		if i%2 == 0 {
			assert.Equal(t, resource.ErrCredentialStoreUnreadable, f.attach(bindingPluginA, ids[i], 0))
			return
		}
		assert.NoError(t, f.attach(bindingPluginA, ids[i], 0))
	})

	require.Len(t, f.attached(bindingPluginA), connections/2)
	f.requireAttachedNothing(bindingPluginA)
	require.Equal(t, slices.Sorted(slices.Values(unbound)), f.provisionalOf(bindingPluginA))
	keychain.unlock()
	each(func(i int) { assert.NoError(t, f.attach(bindingPluginA, ids[i], 1)) })
	for _, attached := range f.attached(bindingPluginA)[connections/2:] {
		if slices.Index(ids, attached.connection)%2 == 0 {
			assert.Equal(t, []string{api}, attached.slots)
		} else {
			assert.Empty(t, attached.slots)
		}
	}
	require.Empty(t, f.provisionalOf(bindingPluginA), "the table was read, with the key")
	require.Zero(t, keychain.raised())
}

// With no store file and nothing bound, which is every host that has not stored a credential, a start is what it was before the index was read for a locked
// store: the same answers, the same sets attached, the same words logged, the same files, and the same of what the host remembers. The expected lines
// are what the host made of the same steps before the index was read.
func TestStartsWithNoStoreFileAndNothingBoundHaveTheTranscriptTheyAlwaysHad(t *testing.T) {
	for _, c := range []struct {
		name    string
		custody func(f *bindingFixture) keycustody.Custody
	}{
		{"the development custody", func(f *bindingFixture) keycustody.Custody { return f.cf.custody }},
		{"no custody", func(*bindingFixture) keycustody.Custody { return keycustody.Unavailable{} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newBindingFixture(t)
			f.install(bindingPluginA, bindingInventory(bindingPluginA))
			f.custody = c.custody(f)
			f.held = f.open(t.Context())
			require.Equal(t, credentialstore.Empty, f.held.State())
			one, two := "conn-one", "conn-two"
			var transcript []string
			step := func(what string, err error) {
				var attached []string
				for _, set := range f.attached(bindingPluginA) {
					attached = append(attached, fmt.Sprintf("%s%v", set.connection, set.slots))
				}
				transcript = append(transcript, fmt.Sprintf("%s: err=%v attached=%v binds=%t read=%t said=%q files=%v", what, err, attached,
					f.pm.BindsCredentialSources(bindingPluginA, one), f.pm.credentialBinds.bindingsRead(bindingPluginA), f.said(),
					credentialFilesOf(t, f.cf.svc.Root())))
			}

			step("a first start", f.attach(bindingPluginA, one, 0))
			step("the same start again", f.attach(bindingPluginA, one, 0))
			step("a start under another epoch", f.attach(bindingPluginA, one, 1))
			step("a start of another connection", f.attach(bindingPluginA, two, 0))

			require.Equal(t, []string{
				"a first start: err=<nil> attached=[conn-one[]] binds=false read=true said=\"\" files=[credentials.store.lock]",
				"the same start again: err=<nil> attached=[conn-one[]] binds=false read=true said=\"\" files=[credentials.store.lock]",
				"a start under another epoch: err=<nil> attached=[conn-one[] conn-one[]] binds=false read=true said=\"\" files=[credentials.store.lock]",
				"a start of another connection: err=<nil> attached=[conn-one[] conn-one[] conn-two[]] binds=false read=true said=\"\" files=[credentials.store.lock]",
			}, transcript)
		})
	}
}

// Only the failures of a store that could not be read for want of its key are decided from the index. The rest refuse as they did: a file that is damaged or of
// another version, a failure of the file system, a failure that names one of the host's lists, a record that fails authentication, the context.
func TestOnlyAStoreLockedForWantOfItsKeyIsDecidedFromTheIndex(t *testing.T) {
	locked := func(cause error) error { return errors.Join(credentialstore.ErrLocked, cause) }
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"the custody is locked", locked(credentialstore.ErrCustodyLocked), true},
		{"there is no custody", locked(credentialstore.ErrNoCustody), true},
		{"the key is missing", locked(credentialstore.ErrKeyMissing), true},
		{"the custody is of another kind", locked(credentialstore.ErrKindMismatch), true},
		{"the file is damaged", locked(credentialstore.ErrDamaged), false},
		{"the file is of another version", locked(credentialstore.ErrUnsupportedVersion), false},
		{"a cause that is not a lock", credentialstore.ErrNoCustody, false},
		{"a failure of the file system", credentialstore.ErrIO, false},
		{"a record that fails authentication", credentialstore.ErrRecordDamaged, false},
		{"the list of the removals owed cannot be relied on", ErrRemovalListUnusable, false},
		{"the list of the removals owed cannot be relied on, and the key is locked too", errors.Join(locked(credentialstore.ErrCustodyLocked), ErrRemovalListUnusable), false},
		{"the erasure that is owed", errors.Join(ErrErasureOwed, locked(credentialstore.ErrCustodyLocked)), false},
		{"the list of the erasures owed cannot be read", errors.Join(ErrOwedListUnreadable, locked(credentialstore.ErrKeyMissing)), false},
		{"the caller gave up", context.Canceled, false},
		{"nothing failed", nil, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.want, lockedForWantOfItsKey(c.err))
		})
	}
}

// What a start decided from the index is not the table: it is asked by the attach of that start and by nothing else, only while the plugin's bindings are not
// read, and never after: a table that was read says what the connection is bound to, and that its record cannot be read, whatever was decided before. And it
// is granted only if the table was not read, changed or dropped, and the store not reset, since the index was read.
func TestWhatAStartDecidedFromTheIndexIsAskedOnlyWhileThePluginsBindingsAreUnread(t *testing.T) {
	var table credentialBinds
	connection := "conn"
	attachable := func(connection string) bool {
		table.mu.Lock()
		defer table.mu.Unlock()
		return table.attachableLocked(bindingPluginA, connection)
	}
	grant := func(connection string) bool {
		dropped, changed := table.marks(bindingPluginA)
		return table.grantProvisional(bindingPluginA, connection, dropped, changed)
	}
	require.False(t, attachable(connection), "nothing is known of the connection")

	require.True(t, grant(connection))
	require.True(t, attachable(connection), "the start that was decided from the index is attached")
	require.False(t, attachable("another"), "and no other connection is")
	table.revokeProvisional(bindingPluginA, connection)
	require.False(t, attachable(connection), "a start that is decided otherwise leaves none")

	require.True(t, grant(connection))
	unreadable := map[string]bindingRecord{bindingRecordID(bindingPluginA, connection): bindingRecordUnreadable}
	require.True(t, table.install(bindingPluginA, nil, nil, unreadable, 0, 0), "the plugin's bindings are read, and the record of this connection cannot be")
	require.False(t, attachable(connection), "the table says so, and the decision that was made before is gone")
	require.False(t, grant("late"), "a decision that came after the read is not granted: the table is what is asked")
	require.Empty(t, table.provisional)

	table.drop(bindingPluginA)
	staleDropped, staleChanged := table.marks(bindingPluginA)
	table.drop(bindingPluginA)
	require.False(t, table.grantProvisional(bindingPluginA, connection, staleDropped, staleChanged), "the plugin's table was dropped since the index was read")
	staleDropped, staleChanged = table.marks(bindingPluginA)
	table.dropAll()
	require.False(t, table.grantProvisional(bindingPluginA, connection, staleDropped, staleChanged), "the store was reset since the index was read")
	staleDropped, staleChanged = table.marks(bindingPluginA)
	require.NoError(t, table.apply(bindingPluginA, connection, map[string]credentialhost.CredentialID{api: "a-credential"}, nil, staleDropped))
	require.False(t, table.grantProvisional(bindingPluginA, connection, staleDropped, staleChanged), "the table was changed since the index was read")
	require.Empty(t, table.provisional)

	require.True(t, grant(connection))
	table.dropAll()
	require.Empty(t, table.provisional, "a reset of the store drops what was decided from the index of the file that it erased")
}

// indexHookStore is a store whose clear index is read as the file has it, and which something happens to before the caller has the answer.
type indexHookStore struct {
	recordStore
	after func()
}

func (s *indexHookStore) UnauthenticatedIndex(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.IndexEntry, error) {
	entries, err := s.recordStore.UnauthenticatedIndex(ctx, owner, kind)
	s.after()
	return entries, err
}

// A start whose decision from the index is overtaken while the index is read, by the install of the plugin's table, a drop of it, or a reset of the store, is
// refused and is granted nothing: what the index said is not what the table says. The start that follows decides again.
func TestADecisionFromTheIndexThatTheTableOvertookIsRefusedAndGrantsNothing(t *testing.T) {
	for _, c := range []struct {
		name     string
		overtake func(f *bindingFixture, connection string, credential credentialhost.CredentialID)
	}{
		{"the table is installed with the connection bound", func(f *bindingFixture, connection string, credential credentialhost.CredentialID) {
			b := &f.pm.credentialBinds
			dropped, changed := b.marks(bindingPluginA)
			loaded := map[string]map[string]credentialhost.CredentialID{connection: {api: credential}}
			assert.True(t, b.install(bindingPluginA, loaded, nil, nil, dropped, changed))
		}},
		{"the table is dropped", func(f *bindingFixture, _ string, _ credentialhost.CredentialID) {
			f.pm.credentialBinds.drop(bindingPluginA)
		}},
		{"the store is reset", func(f *bindingFixture, _ string, _ credentialhost.CredentialID) { f.pm.credentialBinds.dropAll() }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, keychain := newKeychainFixture(t)
			f.install(bindingPluginA, bindingInventory(bindingPluginA))
			credential := f.createToken(bindingPluginA, "secret-a")
			other, unbound := bindingConnection("other"), bindingConnection("unbound")
			f.set(bindingPluginA, other, api, credential)
			keychain.lock()
			f.restart()
			keychain.forgetDialogs()
			inner := f.records.storeFor
			overtaken := false
			f.records.storeFor = func(ctx context.Context) (recordStore, error) {
				store, err := inner(ctx)
				if err != nil {
					return nil, err
				}
				return &indexHookStore{recordStore: store, after: func() {
					if !overtaken {
						overtaken = true
						c.overtake(f, unbound, credential)
					}
				}}, nil
			}

			require.Equal(t, resource.ErrCredentialRequired, f.attach(bindingPluginA, unbound, 0), "refused: the index said that it has no record, and the table was overtaken")

			require.Empty(t, f.attached(bindingPluginA), "nothing was attached")
			require.Empty(t, f.provisionalOf(bindingPluginA), "and nothing was granted")
		})
	}
}

// A bitFlip is one bit of a store file: the byte that it is in, and which bit of that byte.
type bitFlip struct {
	offset int
	bit    uint
}

// bitsInByte is how many bits of a byte a flip can turn over.
const bitsInByte = 8

// What a record of a store file is made of, from the layout of format.go, as far as the flips need it: the three names are each led by a length of one byte,
// the wrapped key has 60 bytes, the payload is led by a length of four, and the records are led by a count of four.
const (
	storeNameLength     = 1
	storeNameLengths    = 3
	storeWrappedKeySize = 60
	storePayloadLength  = 4
	storeCountSize      = 4
)

// flipsOf is every flip of one bit of the bytes of a file from the offset from up to, and not including, the offset to.
func flipsOf(from, to int) []bitFlip {
	flips := make([]bitFlip, 0, (to-from)*bitsInByte)
	for offset := from; offset < to; offset++ {
		for bit := range uint(bitsInByte) {
			flips = append(flips, bitFlip{offset: offset, bit: bit})
		}
	}
	return flips
}

// flipped is the file with the bit turned over.
func (b bitFlip) flipped(file []byte) []byte {
	flipped := bytes.Clone(file)
	flipped[b.offset] ^= 1 << b.bit
	return flipped
}

// startsOf says which of the two connections of a smallStore had its start made.
type startsOf struct {
	bound, unbound bool
}

// smallStore is a host over the smallest store file that has a bound connection and an unbound one: the credential that the bound connection is bound to,
// and the record of that binding. The key custody is a keychain that a test locks.
type smallStore struct {
	t              *testing.T
	f              *bindingFixture
	keychain       *keychainCustody
	genuine        []byte
	bound, unbound string
	id             string
	at             int
}

func newSmallStore(t *testing.T) *smallStore {
	t.Helper()
	f, keychain := newKeychainFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	token := f.createToken(bindingPluginA, "secret-a")
	s := &smallStore{t: t, f: f, keychain: keychain, bound: bindingConnection("bound"), unbound: bindingConnection("unbound")}
	f.set(bindingPluginA, s.bound, api, token)
	s.genuine = f.cf.storeBytes(t)
	s.id = bindingRecordID(bindingPluginA, s.bound)
	require.Equal(t, 1, bytes.Count(s.genuine, []byte(s.id)), "precondition: the id of the record is in the clear in the file, once")
	s.at = bytes.Index(s.genuine, []byte(s.id))
	return s
}

// cold is the host that began with the keychain locked, so that the store that it holds was opened without its key. With shortcut, the store that every attempt
// is given is that one, so that a sweep does not open one for each of the thousands of files that it writes: a store that is opened on a file that is
// damaged is refused for that, and one that is opened on a file whose framing is whole is locked for want of its key as this one is, so that what a start makes
// of the file is the same.
func (s *smallStore) cold(shortcut bool) {
	s.t.Helper()
	s.keychain.lock()
	s.f.restart()
	s.keychain.forgetDialogs()
	require.Equal(s.t, credentialstore.LockedCustodyLocked, s.f.held.State(), "precondition: the host began with the keychain locked")
	if shortcut {
		held := s.f.held
		s.f.records.storeFor = func(context.Context) (recordStore, error) { return held, nil }
	}
}

// warm is the host that began with the keychain unlocked, and read the store: the store that it holds is Ready, and the plugin's bindings were not read yet. The
// keychain locks afterwards.
func (s *smallStore) warm() {
	s.t.Helper()
	s.f.restart()
	s.keychain.forgetDialogs()
	require.Equal(s.t, credentialstore.Ready, s.f.held.State(), "precondition: the host began with the keychain unlocked")
	require.False(s.t, s.f.pm.credentialBinds.bindingsRead(bindingPluginA), "and has not read the plugin's bindings")
	s.keychain.lock()
}

// read is warm, but for the plugin's bindings having been read, with the key, by the start of the bound connection.
func (s *smallStore) read() {
	s.t.Helper()
	s.f.restart()
	s.keychain.forgetDialogs()
	require.NoError(s.t, s.f.attach(bindingPluginA, s.bound, 0))
	require.Equal(s.t, []string{api}, s.f.attached(bindingPluginA)[0].slots, "precondition: the bound connection takes its binding")
	require.True(s.t, s.f.pm.credentialBinds.bindingsRead(bindingPluginA), "and the plugin's bindings were read")
	s.keychain.lock()
}

// start says whether the start of the connection is made: its bindings are loaded as a start loads them, which answers nothing, or the refusal of a store that
// cannot be read. What a start decided from the index was granted is taken back, so that each start stands for itself.
func (s *smallStore) start(connection string) bool {
	s.t.Helper()
	err := s.f.pm.LoadCredentialBindings(s.t.Context(), bindingPluginA, connection)
	if err == nil {
		s.f.pm.credentialBinds.revokeProvisional(bindingPluginA, connection)
		return true
	}
	require.ErrorIs(s.t, err, resource.ErrCredentialStoreUnreadable, "a start is made, or refused as a store that cannot be read")
	return false
}

// sweep makes the start of both connections over the file with each of the flips in turn, and says which were made. The file is the genuine one again at the end.
func (s *smallStore) sweep(flips []bitFlip) map[bitFlip]startsOf {
	s.t.Helper()
	path := filepath.Join(s.f.cf.svc.Root(), credentialStoreFile)
	started := make(map[bitFlip]startsOf, len(flips))
	for _, flip := range flips {
		require.NoError(s.t, os.WriteFile(path, flip.flipped(s.genuine), 0o600))
		started[flip] = startsOf{bound: s.start(s.bound), unbound: s.start(s.unbound)}
	}
	require.NoError(s.t, os.WriteFile(path, s.genuine, 0o600))
	return started
}

// idFlips is every flip of a bit of the id of the record of the bound connection's binding and of the length that leads it.
func (s *smallStore) idFlips() []bitFlip {
	return flipsOf(s.at-storeNameLength, s.at+len(s.id))
}

// hexSwaps is the flips of a bit of one of the digits of the id that leave another digit of lower case hexadecimal: the ones that leave an id that is well
// formed, which nothing in the clear can tell from the id of another connection's record.
func (s *smallStore) hexSwaps() map[bitFlip]bool {
	swaps := make(map[bitFlip]bool)
	for _, flip := range flipsOf(s.at+len(bindingIDPrefix), s.at+len(s.id)) {
		changed := s.genuine[flip.offset] ^ 1<<flip.bit
		if (changed >= '0' && changed <= '9') || (changed >= 'a' && changed <= 'f') {
			swaps[flip] = true
		}
	}
	return swaps
}

// sealedFlips is the flips of the bytes that the file seals, which an index does not carry, and of its tag: the wrapped key and the payload of each record.
func sealedFlips(t *testing.T, file []byte) []bitFlip {
	t.Helper()
	head, entries, tag := splitStoreFile(t, file)
	var flips []bitFlip
	at := len(head) + storeCountSize
	for _, entry := range entries {
		named := at + storeNameLengths + len(entry.id) + len(entry.owner) + len(entry.kind)
		flips = append(flips, flipsOf(named, named+storeWrappedKeySize)...)
		flips = append(flips, flipsOf(named+storeWrappedKeySize+storePayloadLength, at+len(entry.raw))...)
		at += len(entry.raw)
	}
	return append(flips, flipsOf(len(file)-len(tag), len(file))...)
}

// flipsWhere is the flips of a sweep that the predicate says something is wrong with, in no order.
func flipsWhere(started map[bitFlip]startsOf, wrong func(flip bitFlip, made startsOf) bool) []bitFlip {
	var flips []bitFlip
	for flip, made := range started {
		if wrong(flip, made) {
			flips = append(flips, flip)
		}
	}
	return flips
}

// framingAllows is how many flips of the id of the bound connection's record leave a file whose index the store lists without that record: what the framing
// alone lets through, whatever the host makes of the entries. The flips that leave a well formed id are among them.
func (s *smallStore) framingAllows(swaps map[bitFlip]bool) int {
	s.t.Helper()
	path := filepath.Join(s.f.cf.svc.Root(), credentialStoreFile)
	allowed := 0
	for _, flip := range s.idFlips() {
		require.NoError(s.t, os.WriteFile(path, flip.flipped(s.genuine), 0o600))
		entries, err := s.f.held.UnauthenticatedIndex(s.t.Context(), "", "")
		absent := err == nil && !slices.ContainsFunc(entries, func(e credentialstore.IndexEntry) bool { return e.ID == s.id })
		if absent {
			allowed++
		}
		require.False(s.t, swaps[flip] && !absent, "a flip that leaves a well formed id is one that the framing allows")
	}
	require.NoError(s.t, os.WriteFile(path, s.genuine, 0o600))
	return allowed
}

// While the key of the store is not available, no flipped bit of the store file starts the bound connection unbound, but the ones that leave an id that is well
// formed: the ones of a digit of the id that leave another digit of lower case hexadecimal, whose set is decided exactly here, so that anything that widens it
// fails. Every other bit of the id, of the prefix and of the length that leads it leaves an id that the host does not take for one of its own (or a file that
// the framing refuses), and the start is refused. The framing alone would have let more of them through.
func TestWhileTheKeyIsNotAvailableNoFlippedBitOfTheStoreFileStartsABoundConnectionUnboundButThoseThatLeaveAWellFormedId(t *testing.T) {
	t.Run("the id of the record, as the host opens a store at each attempt", func(t *testing.T) {
		s := newSmallStore(t)
		swaps := s.hexSwaps()
		require.NotEmpty(t, swaps, "precondition: some flips of a digit leave another digit")
		s.cold(false)
		require.Greater(t, s.framingAllows(swaps), len(swaps), "precondition: the framing alone lets more flips through than the ones that leave a well formed id")

		started := s.sweep(s.idFlips())

		wrong := flipsWhere(started, func(flip bitFlip, made startsOf) bool { return made.bound != swaps[flip] })
		require.Empty(t, wrong, "the bound connection is started for the flips that leave a well formed id and for no other")
	})
	t.Run("every bit of the file", func(t *testing.T) {
		if testing.Short() {
			t.Skip("slow: it starts two connections over each of thousands of files")
		}
		s := newSmallStore(t)
		swaps := s.hexSwaps()
		sealed := make(map[bitFlip]bool)
		for _, flip := range sealedFlips(t, s.genuine) {
			sealed[flip] = true
		}
		s.cold(true)

		started := s.sweep(flipsOf(0, len(s.genuine)))

		wrong := flipsWhere(started, func(flip bitFlip, made startsOf) bool { return made.bound != swaps[flip] })
		require.Empty(t, wrong, "the bound connection is started for the flips that leave a well formed id and for no other")
		unsealed := flipsWhere(started, func(flip bitFlip, made startsOf) bool {
			return sealed[flip] && made != (startsOf{bound: false, unbound: true})
		})
		require.Empty(t, unsealed, "a flip of what the file seals leaves the index as it was: the unbound connection is started, and the bound one is refused")
	})
}

// A session that read the store before its key went away has authenticated knowledge that wins over the index, and no flipped bit of an id starts the bound
// connection unbound in it, not even the ones that leave a well formed id and that the index alone cannot tell: where the plugin's bindings were read, the table
// decides and the index is not asked; where they were not, the store that the host holds is Ready and lists what it authenticated. Nor is a start refused that
// the index would rightly allow: the unbound connection is started over every flip that leaves an id that the framing accepts.
func TestInASessionThatReadTheStoreBeforeTheKeyWentAwayNoFlippedBitOfAnIdStartsABoundConnectionUnbound(t *testing.T) {
	t.Run("the plugin's bindings were not read, and the store is Ready", func(t *testing.T) {
		s := newSmallStore(t)
		swaps := s.hexSwaps()
		s.warm()
		spy := s.f.spyOnTheStore()

		started := s.sweep(s.idFlips())

		bound := flipsWhere(started, func(_ bitFlip, made startsOf) bool { return made.bound })
		require.Empty(t, bound, "the bound connection is started over no flip")
		refused := flipsWhere(started, func(flip bitFlip, made startsOf) bool { return swaps[flip] && !made.unbound })
		require.Empty(t, refused, "and the unbound one is started over every flip that leaves a well formed id")
		require.Contains(t, spy.called(), "UnauthenticatedIndex", "the index was asked, for the table was not read")
		require.Equal(t, credentialstore.Ready, s.f.held.State(), "the store is Ready as it was")
	})
	t.Run("the plugin's bindings were read", func(t *testing.T) {
		s := newSmallStore(t)
		s.read()
		spy := s.f.spyOnTheStore()

		started := s.sweep(s.idFlips())

		wrong := flipsWhere(started, func(_ bitFlip, made startsOf) bool { return made != (startsOf{bound: false, unbound: true}) })
		require.Empty(t, wrong, "the table decides, over every flip: the bound connection is refused and the unbound one is started")
		require.NotContains(t, spy.called(), "UnauthenticatedIndex", "and the index is not asked")
	})
}

// indexReturningStore is a store whose clear index is the entries that a test says, whatever the file holds.
type indexReturningStore struct {
	recordStore
	entries []credentialstore.IndexEntry
}

func (s *indexReturningStore) UnauthenticatedIndex(context.Context, string, credentialstore.Kind) ([]credentialstore.IndexEntry, error) {
	return slices.Clone(s.entries), nil
}

// The clear index is taken for the store's only if every entry of it is well formed for its kind: the id of a record of bindings has the shape of the ids that the
// host makes, the owner is a name that a plugin has, the kind is one that the store knows, and no id is listed twice. With one that is not, every start is
// refused as it is for a file that cannot be had, the connection that has no record included and nothing is decided from the entries; with entries that are, the
// connection that none of them is the record of is started.
func TestAnIndexThatHasAnEntryThatIsNotWellFormedIsNotTakenForTheStoresAndRefusesEveryStart(t *testing.T) {
	const digits = "0123456789abcdef0123456789abcdef0123456789abcdef"
	credentialEntry := credentialstore.IndexEntry{ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Owner: bindingPluginA, Kind: credentialstore.KindCredential}
	binding := func(id string) credentialstore.IndexEntry {
		return credentialstore.IndexEntry{ID: id, Owner: bindingPluginA, Kind: credentialstore.KindBinding}
	}
	good := binding("bind-" + digits)
	later := binding("bind-" + strings.Repeat("f", len(digits)))
	withOwner := func(owner string) credentialstore.IndexEntry {
		return credentialstore.IndexEntry{ID: credentialEntry.ID, Owner: owner, Kind: credentialstore.KindCredential}
	}
	list := func(entries ...credentialstore.IndexEntry) []credentialstore.IndexEntry { return entries }
	for _, c := range []struct {
		name    string
		entries []credentialstore.IndexEntry
		trusted bool
	}{
		{"no entry", nil, true},
		{"a credential and a record of bindings that are well formed", list(credentialEntry, good), true},
		{"records of bindings that are well formed, in order", list(credentialEntry, good, later), true},
		{"an id of one digit too few", list(credentialEntry, binding(good.ID[:len(good.ID)-1])), false},
		{"an id of one digit too many", list(credentialEntry, binding(good.ID+"0")), false},
		{"a digit of upper case", list(credentialEntry, binding("bind-"+strings.ToUpper(digits))), false},
		{"a character that is no digit", list(credentialEntry, binding(good.ID[:len(good.ID)-1]+"g")), false},
		{"a prefix of upper case", list(credentialEntry, binding("Bind-"+digits)), false},
		{"another prefix", list(credentialEntry, binding("bond-"+digits)), false},
		{"no prefix", list(credentialEntry, binding(digits)), false},
		{"no id", list(binding("")), false},
		{"a kind that the store does not know", list(credentialEntry, credentialstore.IndexEntry{ID: "x", Owner: bindingPluginA, Kind: "session"}), false},
		{"no kind", list(credentialEntry, credentialstore.IndexEntry{ID: "x", Owner: bindingPluginA, Kind: ""}), false},
		{"no owner", list(withOwner(""), good), false},
		{"an owner with a space", list(withOwner("a plugin"), good), false},
		{"an owner with a separator", list(withOwner("a/plugin"), good), false},
		{"an owner that is not ASCII", list(withOwner("plugin\u00e9"), good), false},
		{"an owner that is too long", list(withOwner(strings.Repeat("a", credentialstore.MaxOwnerBytes+1)), good), false},
		{"an owner of the longest length", list(withOwner(strings.Repeat("a", credentialstore.MaxOwnerBytes)), good), true},
		{"an id that is listed twice", list(credentialEntry, good, good), false},
		{"an id that is listed twice, as two kinds", list(credentialEntry, good, credentialstore.IndexEntry{ID: good.ID, Owner: bindingPluginA, Kind: credentialstore.KindCredential}), false},
		{"ids that are not in order", list(good, credentialEntry), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newBindingFixture(t)
			f.install(bindingPluginA, bindingInventory(bindingPluginA))
			f.createToken(bindingPluginA, "secret-a")
			custody, _ := unreadableStoreRows()[1].damage(t, f.cf) // The key is missing.
			f.custody = custody
			f.restart()
			require.Equal(t, credentialstore.LockedKeyMissing, f.held.State(), "precondition: the key is not available")
			base := f.records.storeFor
			f.records.storeFor = func(ctx context.Context) (recordStore, error) {
				store, err := base(ctx)
				if err != nil {
					return nil, err
				}
				return &indexReturningStore{recordStore: store, entries: c.entries}, nil
			}
			unbound := bindingConnection("unbound")

			err := f.attach(bindingPluginA, unbound, 0)

			if c.trusted {
				require.NoError(t, err, "the connection that none of the entries is the record of is started")
				require.Equal(t, []string{unbound}, f.provisionalOf(bindingPluginA))
				return
			}
			require.Equal(t, resource.ErrCredentialStoreUnreadable, err, "the start is refused as for a store that cannot be read")
			require.Empty(t, f.attached(bindingPluginA), "nothing was attached")
			require.Empty(t, f.provisionalOf(bindingPluginA), "and nothing was decided from the entries")
			require.Contains(t, f.said(), "so the start of its connection is refused", "and the host said that it refused")
		})
	}
}

// The owners that the host knows to hold a record of bindings are not evidence against an index that lists none: the set grows with the writes of a record and an
// owner stays in it after the removal of its last one, so that refusing for it would refuse a start that the index rightly allows. Here the keychain locks after
// the host began, and after the last record of the plugin was removed with the key: a connection that was never bound is started.
func TestAnOwnerThatIsKnownToHoldRecordsAndHoldsNoneDoesNotRefuseTheStartsTheIndexAllows(t *testing.T) {
	r := newRemovalFixture(t, false)
	fresh := bindingConnection("fresh")
	r.pm.settleOwedAtStart(t.Context()) // The start of the host, with the key, learns which plugins hold a record of bindings.
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.removed)
	r.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, r.kept)
	r.pm.settleOwedAtStart(t.Context()) // The next start, with the key, makes the removals that are owed and learns no owner out of what is left.
	require.False(t, r.holdsBinding(r.removed), "precondition: the removals were made, with the key")
	require.False(t, r.holdsBinding(r.kept))
	known, owners := ownersKnown(r.records)
	require.True(t, known)
	require.Equal(t, []string{bindingPluginA}, owners, "precondition: the host still takes the plugin to hold a record of bindings")
	require.False(t, r.pm.credentialBinds.bindingsRead(bindingPluginA), "and has not read the plugin's bindings")
	r.keychain.lock()
	spy := r.spyOnTheStore()

	require.NoError(t, r.attach(bindingPluginA, fresh, 0), "the connection that was never bound is started")

	require.Contains(t, spy.called(), "UnauthenticatedIndex", "by the index, which lists no record of the plugin's")
	require.Equal(t, []string{fresh}, r.provisionalOf(bindingPluginA))
	r.requireAttachedNothing(bindingPluginA)
}

// listFailingStore is a store whose list of the records of an owner fails with the error that a test says, whatever the file holds.
type listFailingStore struct {
	recordStore
	failure error
}

func (s *listFailingStore) ListWithDamaged(context.Context, string, credentialstore.Kind) ([]credentialstore.Summary, error) {
	return nil, s.failure
}

// A settlement that could not make a removal for want of the key, and could not take the removals that it did make off the list, answers the lock and the list at
// once, and what is not to be relied on is the list: the start of a connection that the index lists no record for is refused as that, and is not started.
func TestARemovalListThatCannotBeReliedOnRefusesTheStartEvenWhenTheKeyIsNotAvailableToo(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	f.createToken(bindingPluginA, "secret-a")
	custody, _ := unreadableStoreRows()[1].damage(t, f.cf) // The key is missing.
	f.custody = custody
	f.restart()
	require.Equal(t, credentialstore.LockedKeyMissing, f.held.State(), "precondition: the key is not available")
	base := f.records.storeFor
	f.records.storeFor = func(ctx context.Context) (recordStore, error) {
		store, err := base(ctx)
		if err != nil {
			return nil, err
		}
		failure := errors.Join(credentialstore.ErrLocked, credentialstore.ErrKeyMissing, ErrRemovalListUnusable)
		return &listFailingStore{recordStore: store, failure: failure}, nil
	}

	err := f.attach(bindingPluginA, bindingConnection("fresh"), 0)

	require.Equal(t, resource.ErrCredentialRemovalListUnusable, err, "the start is refused as for a list that cannot be relied on")
	require.Empty(t, f.provisionalOf(bindingPluginA), "and nothing was decided from the index")
	require.Empty(t, f.attached(bindingPluginA), "nothing was attached")
}
