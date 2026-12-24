package credentialstore

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// These tests read the state directory the way someone with the files would: byte for byte,
// every file under it, the temporary and the old file included, at every step of every change.
// The secrets and the metadata are planted as sentinels; the owner is in the clear by design,
// because the format needs it to bind a record to its owner and to filter without opening it.

const (
	secretOne   = "secret-sentinel-4f1a9c2e7b30-one"
	secretTwo   = "secret-sentinel-4f1a9c2e7b30-two"
	secretThree = "secret-sentinel-4f1a9c2e7b30-three"
	metaOne     = "meta-sentinel-8d3e5a1c9f27-one"
	metaTwo     = "meta-sentinel-8d3e5a1c9f27-two"
	ownerMarker = "owner-sentinel-6b0c2e4a8d19"
	idMarker    = "record-id-sentinel-2e7d90b1c4"
)

func sentinelRecord(id, secret, meta string) Record {
	return withMeta(record(id, ownerMarker, KindCredential, secret), "label", meta)
}

// scanner reports, under a state directory, a secret or a piece of metadata that is in a file.
func plaintextSentinels() [][]byte {
	var sentinels [][]byte
	for _, text := range []string{secretOne, secretTwo, secretThree, metaOne, metaTwo} {
		sentinels = append(sentinels, []byte(text))
	}
	return sentinels
}

func requireNoPlaintext(t *testing.T, dir, when string) {
	t.Helper()
	for _, sentinel := range plaintextSentinels() {
		requireNoneContain(t, dir, "a secret or a piece of metadata, "+when, sentinel)
	}
}

func TestNoPlaintextIsOnDiskAtAnyStepOfAnyChangeAndTheOwnerIsInTheClearByDesign(t *testing.T) {
	scans := 0
	seen := map[string]bool{}
	var f *fixture
	hook := &recorder{hook: func(step string) {
		scans++
		requireNoPlaintext(t, f.dir, "before the step "+step)
		for _, name := range fileNames(t, f.dir) {
			seen[name] = true
		}
	}}
	f = newFixture(t)
	f.store = f.open(hook.fault)
	ctx := context.Background()

	require.NoError(t, f.store.Put(ctx, sentinelRecord("r1", secretOne, metaOne)))
	requireNoPlaintext(t, f.dir, "after the first put")
	require.NoError(t, f.store.Put(ctx, sentinelRecord("r1", secretTwo, metaTwo)))
	requireNoPlaintext(t, f.dir, "after a replace")
	require.NoError(t, f.store.Put(ctx, sentinelRecord("r2", secretThree, metaOne)))
	require.NoError(t, f.store.Delete(ctx, "r1"))
	requireNoPlaintext(t, f.dir, "after a delete")
	require.NoError(t, f.store.EraseOwner(ctx, ownerMarker))
	requireNoPlaintext(t, f.dir, "after an erase")

	assert.Greater(t, scans, 20, "every step of every change was scanned")
	assert.True(t, seen[tempName] && seen[oldName], "and the scans met the temporary file and the old file")
	require.NoError(t, f.store.Put(ctx, sentinelRecord(idMarker, secretOne, metaOne)))
	assert.Equal(t, []string{storeName}, filesContaining(t, f.dir, []byte(ownerMarker)),
		"the owner is in the clear, in the store file and nowhere else")
	assert.Equal(t, []string{storeName}, filesContaining(t, f.dir, []byte(idMarker)), "and so is the id")
	requireNoPlaintext(t, f.dir, "in the end")
}

func TestAnErasedOrReplacedRecordLeavesNoCiphertextInAnyFile(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(f *fixture) error{
		"replaced": func(f *fixture) error { return f.store.Put(ctx, sentinelRecord("r1", secretTwo, metaTwo)) },
		"deleted":  func(f *fixture) error { return f.store.Delete(ctx, "r1") },
		"erased":   func(f *fixture) error { return f.store.EraseOwner(ctx, ownerMarker) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixtureIn(t, flushModes()[0])
			f.put(sentinelRecord("r1", secretOne, metaOne), record("r2", "other-owner", KindCredential, secretThree))
			gone := f.image().entries[0]
			kept := f.image().entries[1]
			require.Equal(t, "r1", gone.id)
			requireContains := func(needle []byte, what string) {
				require.Equal(t, []string{storeName}, filesContaining(t, f.dir, needle), what)
			}
			requireContains(gone.payload, "the ciphertext of the record is in the file")
			requireContains(gone.wrapped, "and so is its wrapped key")

			require.NoError(t, change(f))

			requireNoneContain(t, f.dir, "the old ciphertext of the record", gone.payload)
			requireNoneContain(t, f.dir, "the old wrapped key of the record", gone.wrapped)
			assert.Empty(t, strayNames(t, f.dir))
			if name != "erased" {
				return
			}
			requireContains(kept.payload, "another owner's record is untouched")
		})
	}
}

func TestTheOldFileIsOverwrittenWithZerosBeforeItIsRemoved(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(f *fixture) error{
		"a replace": func(f *fixture) error { return f.store.Put(ctx, sentinelRecord("r1", secretTwo, metaTwo)) },
		"a delete":  func(f *fixture) error { return f.store.Delete(ctx, "r1") },
		"an erase":  func(f *fixture) error { return f.store.EraseOwner(ctx, ownerMarker) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixtureIn(t, flushModes()[0])
			f.put(sentinelRecord("r1", secretOne, metaOne))
			old := f.storeBytes()
			wiped := newRemovals(f.dir)
			f.store = f.open((&recorder{hook: wiped.observe}).fault)

			require.NoError(t, change(f))

			require.Contains(t, wiped.seen, oldName, "the old file was removed")
			assert.Len(t, wiped.seen[oldName], len(old), "all of it was there")
			assert.True(t, wiped.zeroed(oldName), "and its blocks held zeros when it was")
			now, err := os.ReadFile(f.storePath())
			require.NoError(t, err)
			assert.False(t, bytes.Equal(old, now), "while the store file is a new one")
		})
	}
}

// developmentCustody is a development file custody over the state directory of the service: a new
// instance, as the same process another time, or another process, would make it.
func developmentCustody(t *testing.T, service *appstate.Service) keycustody.Custody {
	t.Helper()
	id := uuid.NewString()
	marker, err := keycustody.DevelopmentFrom(devcontract.InstanceDescriptor{
		WorkspaceID: id, InstanceID: id, Kind: "development", Channel: "local", StateRoot: service.Root(),
	})
	require.NoError(t, err)
	custody, err := keycustody.NewDevelopmentFile(service.RootDir(), marker)
	require.NoError(t, err)
	return custody
}

// developmentStore opens a store whose custody is the development file custody of a test state directory.
func developmentStore(t *testing.T, fault func(string) error) (*Store, *appstate.Service, keycustody.Custody) {
	t.Helper()
	service := appstate.NewTestService(t)
	custody := developmentCustody(t, service)
	store, err := open(context.Background(), service.RootDir(), custody, newTestClock().Now, fault)
	require.NoError(t, err)
	return store, service, custody
}

// canonicalKey returns the bytes of the key file in the directory, or nil while there is none: the key as
// the custody keeps it, which is the one place its bytes may be.
func canonicalKey(t *testing.T, dir string) []byte {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "devkey-*"))
	require.NoError(t, err)
	if len(matches) != 1 {
		return nil
	}
	data, err := os.ReadFile(matches[0])
	require.NoError(t, err)
	if len(data) != keycustody.KeySize {
		return nil
	}
	return data
}

func TestWithTheDevelopmentCustodyTheKeyFileIsTheOnlyPlaceKeyBytesAreAndNoPlaintextIsAnywhere(t *testing.T) {
	var service *appstate.Service
	scans := 0
	var keyBytes []byte
	hook := &recorder{hook: func(step string) {
		scans++
		requireNoPlaintext(t, service.Root(), "before the step "+step)
		if keyBytes == nil {
			// From the first step after the key is made, and not from the end of the first write.
			keyBytes = canonicalKey(t, service.Root())
		}
		if keyBytes != nil {
			names := filesContaining(t, service.Root(), keyBytes)
			require.Len(t, names, 1, "before the step %s, the key is in one file", step)
			require.Contains(t, names[0], "devkey-")
		}
	}}
	var store *Store
	store, service, _ = developmentStore(t, hook.fault)
	ctx := context.Background()

	require.NoError(t, store.Put(ctx, sentinelRecord("r1", secretOne, metaOne)))
	keyID := store.image.header.keyID
	keyFile := filepath.Join(service.Root(), "devkey-"+string(keyID))
	var err error
	keyBytes, err = os.ReadFile(keyFile)
	require.NoError(t, err)
	require.Len(t, keyBytes, keycustody.KeySize)
	require.NoError(t, store.Put(ctx, sentinelRecord("r1", secretTwo, metaTwo)))
	require.NoError(t, store.Put(ctx, sentinelRecord("r2", secretThree, metaOne)))
	require.NoError(t, store.Delete(ctx, "r2"))
	require.NoError(t, store.EraseOwner(ctx, ownerMarker))

	assert.Greater(t, scans, 20)
	assert.Equal(t, []string{"devkey-" + string(keyID)}, filesContaining(t, service.Root(), keyBytes), "only the key file holds the key")
	assert.Contains(t, fileNames(t, service.Root()), storeName)
	if runtime.GOOS != "windows" {
		for _, path := range []string{keyFile, filepath.Join(service.Root(), storeName)} {
			info, statErr := os.Stat(path)
			require.NoError(t, statErr)
			assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), filepath.Base(path))
		}
	}
}

func TestADevelopmentStoreOpensAgainWithANewCustodyOverTheSameFilesAndLocksWithoutItsKey(t *testing.T) {
	store, service, custody := developmentStore(t, nil)
	ctx := context.Background()
	require.NoError(t, store.Put(ctx, sentinelRecord("r1", secretOne, metaOne)))
	keyID := store.image.header.keyID

	again, err := Open(ctx, service.RootDir(), developmentCustody(t, service), newTestClock().Now)
	require.NoError(t, err)
	require.Equal(t, Ready, again.State())
	got, err := again.Get(ctx, "r1")
	require.NoError(t, err)
	assert.Equal(t, digest(secretOne), digest(string(got.Secret())))

	require.NoError(t, custody.Delete(ctx, keyID)) // The key file is gone: the store file is not.
	before := snapshot(t, service.Root())
	locked, err := Open(ctx, service.RootDir(), custody, newTestClock().Now)
	require.NoError(t, err)
	assert.Equal(t, LockedKeyMissing, locked.State())
	require.ErrorIs(t, locked.Put(ctx, sentinelRecord("r2", secretTwo, metaTwo)), ErrKeyMissing)
	assert.Equal(t, before, snapshot(t, service.Root()), "no replacement key file was made, and the store file is as it was")
}

func TestADevelopmentStoreIsNeverReadByAProductionCustodyAndTheReverse(t *testing.T) {
	ctx := context.Background()
	store, service, development := developmentStore(t, nil)
	require.NoError(t, store.Put(ctx, sentinelRecord("r1", secretOne, metaOne)))
	production := newFakeCustody(productionKind)
	before := snapshot(t, service.Root())

	asProduction, err := Open(ctx, service.RootDir(), production, newTestClock().Now)
	require.NoError(t, err)
	assert.Equal(t, LockedKindMismatch, asProduction.State(), "a development store is not read by a production custody")
	assert.Equal(t, before, snapshot(t, service.Root()))

	// The reverse: a store a production custody keyed, opened by the development custody.
	other := newFixture(t)
	other.custody = production
	other.reopen()
	other.put(sentinelRecord("r1", secretOne, metaOne))
	foreign := other.storeBytes()
	require.NoError(t, os.Remove(filepath.Join(service.Root(), storeName)))
	require.NoError(t, os.WriteFile(filepath.Join(service.Root(), storeName), foreign, 0o600))
	asDevelopment, err := Open(ctx, service.RootDir(), development, newTestClock().Now)
	require.NoError(t, err)
	assert.Equal(t, LockedKindMismatch, asDevelopment.State(), "and the reverse")
	require.ErrorIs(t, asDevelopment.Put(ctx, sentinelRecord("r2", secretTwo, metaTwo)), ErrKindMismatch)
}
