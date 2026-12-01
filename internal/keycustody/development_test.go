package keycustody

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/devcontract"
)

func developmentDescriptor(stateRoot string) devcontract.InstanceDescriptor {
	id := uuid.NewString()
	return devcontract.InstanceDescriptor{
		WorkspaceID: id, InstanceID: id, Kind: "development", Channel: "local", StateRoot: stateRoot,
	}
}

// developmentFixture is a development custody over the root directory of a test state service.
type developmentFixture struct {
	custody *DevelopmentFile
	service *appstate.Service
	marker  DevelopmentMarker
}

func newDevelopment(t *testing.T) developmentFixture {
	t.Helper()
	service := appstate.NewTestService(t)
	marker, err := DevelopmentFrom(developmentDescriptor(service.Root()))
	require.NoError(t, err)
	custody, err := NewDevelopmentFile(service.RootDir(), marker)
	require.NoError(t, err)
	return developmentFixture{custody: custody, service: service, marker: marker}
}

func (f developmentFixture) keyPath(scope KeyID) string {
	return filepath.Join(f.service.Root(), keyFilePrefix+string(scope))
}

func skipOnWindows(t *testing.T, why string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip(why)
	}
}

func TestDevelopmentFromAcceptsOnlyADevelopmentInstance(t *testing.T) {
	root := t.TempDir()
	valid := developmentDescriptor(root)
	with := func(change func(*devcontract.InstanceDescriptor)) devcontract.InstanceDescriptor {
		descriptor := valid
		change(&descriptor)
		return descriptor
	}
	for name, descriptor := range map[string]devcontract.InstanceDescriptor{
		"a production instance":       with(func(d *devcontract.InstanceDescriptor) { d.Kind = "production"; d.Channel = "stable" }),
		"a production nightly":        with(func(d *devcontract.InstanceDescriptor) { d.Kind = "production"; d.Channel = "nightly" }),
		"a development kind, stable":  with(func(d *devcontract.InstanceDescriptor) { d.Channel = "stable" }),
		"a local channel, production": with(func(d *devcontract.InstanceDescriptor) { d.Kind = "production" }),
		"no kind":                     with(func(d *devcontract.InstanceDescriptor) { d.Kind = "" }),
		"no workspace":                with(func(d *devcontract.InstanceDescriptor) { d.WorkspaceID = "" }),
		"a relative state root":       with(func(d *devcontract.InstanceDescriptor) { d.StateRoot = "state" }),
		"no state root":               with(func(d *devcontract.InstanceDescriptor) { d.StateRoot = "" }),
		"the zero descriptor":         {},
	} {
		t.Run(name, func(t *testing.T) {
			marker, err := DevelopmentFrom(descriptor)
			require.ErrorIs(t, err, ErrNotDevelopment)
			assert.Equal(t, DevelopmentMarker{}, marker)
		})
	}

	marker, err := DevelopmentFrom(valid)
	require.NoError(t, err)
	assert.NotEqual(t, DevelopmentMarker{}, marker)
}

func TestNewDevelopmentFileRefusesWithoutAMarker(t *testing.T) {
	service := appstate.NewTestService(t)

	custody, err := NewDevelopmentFile(service.RootDir(), DevelopmentMarker{})
	require.ErrorIs(t, err, ErrNotDevelopment)
	assert.Nil(t, custody)

	marker, err := DevelopmentFrom(developmentDescriptor(service.Root()))
	require.NoError(t, err)
	custody, err = NewDevelopmentFile(nil, marker)
	require.ErrorIs(t, err, ErrNotDevelopment)
	assert.Nil(t, custody)
}

func TestNewDevelopmentFileRefusesADirectoryOutsideTheInstancesStateRoot(t *testing.T) {
	development := appstate.NewTestService(t)
	other := appstate.NewTestService(t) // For instance the state of a production instance.
	marker, err := DevelopmentFrom(developmentDescriptor(development.Root()))
	require.NoError(t, err)

	custody, err := NewDevelopmentFile(other.RootDir(), marker)

	require.ErrorIs(t, err, ErrNotDevelopment)
	assert.Nil(t, custody)
	entries, err := os.ReadDir(other.Root())
	require.NoError(t, err)
	for _, entry := range entries {
		assert.NotContains(t, entry.Name(), keyFilePrefix, "nothing was made in the other root")
	}
}

func TestNewDevelopmentFileAcceptsADirectoryBeneathTheStateRoot(t *testing.T) {
	service := appstate.NewTestService(t)
	marker, err := DevelopmentFrom(developmentDescriptor(service.Root()))
	require.NoError(t, err)

	custody, err := NewDevelopmentFile(service.Logs(), marker)

	require.NoError(t, err)
	assert.Equal(t, KindDevelopmentFile, custody.Kind())
}

func TestCreateWritesAPrivateFileHoldingTheKeyAndOpenReturnsTheSameKey(t *testing.T) {
	fixture := newDevelopment(t)
	ctx := context.Background()
	scope := NewKeyID()

	created, err := fixture.custody.Create(ctx, scope)
	require.NoError(t, err)
	defer created.Destroy()

	info, err := os.Lstat(fixture.keyPath(scope))
	require.NoError(t, err)
	require.True(t, info.Mode().IsRegular())
	require.Equal(t, int64(KeySize), info.Size())
	if runtime.GOOS != "windows" {
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "the key file is private to its owner")
	}
	onDisk, err := os.ReadFile(fixture.keyPath(scope))
	require.NoError(t, err)
	require.True(t, bytes.Equal(onDisk, copyOf(t, created)), "the file holds the key that Create returned")
	require.False(t, bytes.Equal(onDisk, make([]byte, KeySize)), "and the key is not zeros")

	opened, err := fixture.custody.Open(ctx, scope)
	require.NoError(t, err)
	defer opened.Destroy()
	require.True(t, bytes.Equal(copyOf(t, created), copyOf(t, opened)), "Open returns the key that was created")
}

func TestKeysOfDifferentScopesAreDifferentFiles(t *testing.T) {
	fixture := newDevelopment(t)
	ctx := context.Background()
	first, second := NewKeyID(), NewKeyID()

	a, err := fixture.custody.Create(ctx, first)
	require.NoError(t, err)
	b, err := fixture.custody.Create(ctx, second)
	require.NoError(t, err)

	require.False(t, bytes.Equal(copyOf(t, a), copyOf(t, b)), "two scopes, two keys")
	require.NotEqual(t, fixture.keyPath(first), fixture.keyPath(second))
}

func TestCreateNeverOverwritesAKey(t *testing.T) {
	fixture := newDevelopment(t)
	ctx := context.Background()
	scope := NewKeyID()
	first, err := fixture.custody.Create(ctx, scope)
	require.NoError(t, err)
	before, err := os.ReadFile(fixture.keyPath(scope))
	require.NoError(t, err)

	second, err := fixture.custody.Create(ctx, scope)

	require.ErrorIs(t, err, ErrKeyExists)
	require.ErrorIs(t, second.With(func([]byte) error { return nil }), ErrDestroyed, "no key comes back")
	after, err := os.ReadFile(fixture.keyPath(scope))
	require.NoError(t, err)
	require.True(t, bytes.Equal(before, after), "the file is as it was")
	require.True(t, bytes.Equal(before, copyOf(t, first)))
}

func TestCreateKeepsAFileThatIsAlreadyThereWhateverItHolds(t *testing.T) {
	fixture := newDevelopment(t)
	scope := NewKeyID()
	foreign := []byte("not a key, and not to be replaced")
	require.NoError(t, os.WriteFile(fixture.keyPath(scope), foreign, 0o600))

	_, err := fixture.custody.Create(context.Background(), scope)

	require.ErrorIs(t, err, ErrKeyExists)
	after, err := os.ReadFile(fixture.keyPath(scope))
	require.NoError(t, err)
	require.Equal(t, foreign, after)
}

func TestConcurrentCreatesOfOneScopeMakeOneKey(t *testing.T) {
	fixture := newDevelopment(t)
	ctx := context.Background()
	scope := NewKeyID()
	const callers = 12
	results := make([]error, callers)
	keys := make([]Key, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			keys[i], results[i] = fixture.custody.Create(ctx, scope)
		}()
	}
	wg.Wait()

	winners := 0
	var winner Key
	for i, err := range results {
		if err == nil {
			winners++
			winner = keys[i]
			continue
		}
		require.ErrorIs(t, err, ErrKeyExists)
	}
	require.Equal(t, 1, winners, "exactly one Create wins")
	opened, err := fixture.custody.Open(ctx, scope)
	require.NoError(t, err)
	require.True(t, bytes.Equal(copyOf(t, winner), copyOf(t, opened)), "the key on disk is the winner's")
}

func TestOpenOfAScopeWithoutAKeyIsErrNoKey(t *testing.T) {
	fixture := newDevelopment(t)

	key, err := fixture.custody.Open(context.Background(), NewKeyID())

	require.ErrorIs(t, err, ErrNoKey)
	require.ErrorIs(t, key.With(func([]byte) error { return nil }), ErrDestroyed)
}

func TestOpenRefusesAKeyFileWithGroupOrOtherPermissionBits(t *testing.T) {
	skipOnWindows(t, "Windows files have no permission bits; the check is the owner and the file type")
	fixture := newDevelopment(t)
	ctx := context.Background()
	scope := NewKeyID()
	_, err := fixture.custody.Create(ctx, scope)
	require.NoError(t, err)
	path := fixture.keyPath(scope)

	for _, mode := range []os.FileMode{0o640, 0o604, 0o660, 0o666, 0o644, 0o610} {
		require.NoError(t, os.Chmod(path, mode))
		_, err = fixture.custody.Open(ctx, scope)
		require.ErrorIs(t, err, ErrDamaged, "mode %o", mode)
	}
	_, err = fixture.custody.Create(ctx, scope)
	require.ErrorIs(t, err, ErrKeyExists, "a key file that is refused is not replaced")

	for _, mode := range []os.FileMode{0o600, 0o400} {
		require.NoError(t, os.Chmod(path, mode))
		key, openErr := fixture.custody.Open(ctx, scope)
		require.NoError(t, openErr, "mode %o", mode)
		key.Destroy()
	}
}

func TestOpenRefusesWhatIsNotAKeyFileAndNeverReplacesIt(t *testing.T) {
	fixture := newDevelopment(t)
	ctx := context.Background()
	zeros := make([]byte, KeySize)
	random := bytes.Repeat([]byte{0xA5}, KeySize)

	write := func(t *testing.T, scope KeyID, content []byte) {
		t.Helper()
		require.NoError(t, os.WriteFile(fixture.keyPath(scope), content, 0o600))
	}
	cases := map[string]func(t *testing.T, scope KeyID){
		"an empty file": func(t *testing.T, scope KeyID) { write(t, scope, nil) },
		"too short":     func(t *testing.T, scope KeyID) { write(t, scope, random[:KeySize-1]) },
		"too long":      func(t *testing.T, scope KeyID) { write(t, scope, append(bytes.Clone(random), 1)) },
		"all zeros":     func(t *testing.T, scope KeyID) { write(t, scope, zeros) },
		"a directory": func(t *testing.T, scope KeyID) {
			require.NoError(t, os.Mkdir(fixture.keyPath(scope), 0o700))
		},
		"a symbolic link": func(t *testing.T, scope KeyID) {
			skipOnWindows(t, "creating a symbolic link needs a privilege on Windows")
			symlinkToAKey(t, fixture, scope, random)
		},
		"an unusual shape": func(t *testing.T, scope KeyID) { write(t, scope, []byte("\x00")) },
	}
	for name, plant := range cases {
		t.Run(name, func(t *testing.T) {
			scope := NewKeyID()
			plant(t, scope)

			key, err := fixture.custody.Open(ctx, scope)
			require.ErrorIs(t, err, ErrDamaged)
			require.ErrorIs(t, key.With(func([]byte) error { return nil }), ErrDestroyed)
			_, err = fixture.custody.Create(ctx, scope)
			require.ErrorIs(t, err, ErrKeyExists, "what is there is not replaced")
		})
	}
}

func symlinkToAKey(t *testing.T, fixture developmentFixture, scope KeyID, content []byte) {
	t.Helper()
	target := filepath.Join(fixture.service.Root(), "elsewhere")
	require.NoError(t, os.WriteFile(target, content, 0o600))
	require.NoError(t, os.Symlink(target, fixture.keyPath(scope)))
}

func TestOpenOfAKeyFileThatCannotBeReadIsErrLocked(t *testing.T) {
	skipOnWindows(t, "Windows files have no permission bits")
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	fixture := newDevelopment(t)
	ctx := context.Background()
	scope := NewKeyID()
	_, err := fixture.custody.Create(ctx, scope)
	require.NoError(t, err)
	require.NoError(t, os.Chmod(fixture.keyPath(scope), 0))
	t.Cleanup(func() { _ = os.Chmod(fixture.keyPath(scope), 0o600) })

	_, err = fixture.custody.Open(ctx, scope)

	require.ErrorIs(t, err, ErrLocked)
}

// holdOpen opens the file and keeps it open, so that what Delete leaves in the blocks of a file can be read
// after its name is gone: a descriptor is a second way to the bytes that is not a second name, and a second
// name is what Delete does not overwrite. A file that is open cannot be removed on Windows.
func holdOpen(t *testing.T, path string) *os.File {
	t.Helper()
	skipOnWindows(t, "a file that is open cannot be removed")
	file, err := os.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = file.Close() })
	return file
}

// heldBytes reads the file that holdOpen opened, as its blocks hold it now.
func heldBytes(t *testing.T, file *os.File) []byte {
	t.Helper()
	info, err := file.Stat()
	require.NoError(t, err)
	data := make([]byte, info.Size())
	read, err := file.ReadAt(data, 0)
	if read != len(data) {
		require.NoError(t, err)
	}
	return data
}

func TestDeleteOverwritesTheKeyFileWithZerosBeforeUnlinkingIt(t *testing.T) {
	fixture := newDevelopment(t)
	ctx := context.Background()
	scope := NewKeyID()
	_, err := fixture.custody.Create(ctx, scope)
	require.NoError(t, err)
	held := holdOpen(t, fixture.keyPath(scope))

	require.NoError(t, fixture.custody.Delete(ctx, scope))

	_, err = os.Lstat(fixture.keyPath(scope))
	require.ErrorIs(t, err, os.ErrNotExist, "the key file is gone")
	require.True(t, bytes.Equal(make([]byte, KeySize), heldBytes(t, held)), "the blocks the key was in hold zeros, not the key")
}

// A key file that has another name is shared: the zeros would reach every name it has, and a key that something else
// keeps (a copy, a backup that links its files) would be lost with it. Only someone who can write the state root can
// make such a name; it must still not turn into the loss of a key.
func TestDeleteUnlinksWithoutOverwritingAKeyFileThatHasAnotherName(t *testing.T) {
	fixture := newDevelopment(t)
	ctx := context.Background()
	scope := NewKeyID()
	key, err := fixture.custody.Create(ctx, scope)
	require.NoError(t, err)
	want := copyOf(t, key)
	kept := filepath.Join(t.TempDir(), "kept")
	if err = os.Link(fixture.keyPath(scope), kept); err != nil {
		t.Skipf("hard links are not available here: %v", err)
	}

	require.NoError(t, fixture.custody.Delete(ctx, scope))

	_, err = os.Lstat(fixture.keyPath(scope))
	require.ErrorIs(t, err, os.ErrNotExist, "the name is gone")
	left, err := os.ReadFile(kept)
	require.NoError(t, err)
	require.True(t, bytes.Equal(want, left), "the other name still holds the key: its blocks were not overwritten")
}

func TestDeleteForgetsTheKeyAndIsIdempotent(t *testing.T) {
	fixture := newDevelopment(t)
	ctx := context.Background()
	scope := NewKeyID()

	require.NoError(t, fixture.custody.Delete(ctx, scope), "a scope with no key")
	first, err := fixture.custody.Create(ctx, scope)
	require.NoError(t, err)
	require.NoError(t, fixture.custody.Delete(ctx, scope))
	require.NoError(t, fixture.custody.Delete(ctx, scope), "again")
	_, err = fixture.custody.Open(ctx, scope)
	require.ErrorIs(t, err, ErrNoKey)

	second, err := fixture.custody.Create(ctx, scope)
	require.NoError(t, err, "the scope is free again")
	require.False(t, bytes.Equal(copyOf(t, first), copyOf(t, second)), "and gets a new key")
}

func TestDeleteWritesThroughNeitherALinkNorAFileThatIsNotAKey(t *testing.T) {
	fixture := newDevelopment(t)
	ctx := context.Background()
	untouched := bytes.Repeat([]byte{0xA5}, KeySize)

	t.Run("a symbolic link", func(t *testing.T) {
		skipOnWindows(t, "creating a symbolic link needs a privilege on Windows")
		scope := NewKeyID()
		symlinkToAKey(t, fixture, scope, untouched)

		require.ErrorIs(t, fixture.custody.Delete(ctx, scope), ErrDamaged)

		target, err := os.ReadFile(filepath.Join(fixture.service.Root(), "elsewhere"))
		require.NoError(t, err)
		require.True(t, bytes.Equal(untouched, target), "what the link points at is not overwritten")
	})
	t.Run("a file larger than a key", func(t *testing.T) {
		scope := NewKeyID()
		big := bytes.Repeat([]byte{0xA5}, maxKeyFileBytes+1)
		require.NoError(t, os.WriteFile(fixture.keyPath(scope), big, 0o600))

		require.ErrorIs(t, fixture.custody.Delete(ctx, scope), ErrDamaged)

		left, err := os.ReadFile(fixture.keyPath(scope))
		require.NoError(t, err)
		require.True(t, bytes.Equal(big, left), "it is left as it is")
	})
}

func TestMethodsRefuseAnInvalidScopeAndADoneContext(t *testing.T) {
	fixture := newDevelopment(t)
	valid := NewKeyID()
	done, cancel := context.WithCancel(context.Background())
	cancel()

	for _, scope := range []KeyID{"", "short", "../../etc/passwd", KeyID(bytes.Repeat([]byte("Z"), KeyIDLength))} {
		_, err := fixture.custody.Open(context.Background(), scope)
		require.ErrorIs(t, err, ErrInvalidKeyID)
		_, err = fixture.custody.Create(context.Background(), scope)
		require.ErrorIs(t, err, ErrInvalidKeyID)
		require.ErrorIs(t, fixture.custody.Delete(context.Background(), scope), ErrInvalidKeyID)
	}
	_, err := fixture.custody.Open(done, valid)
	require.ErrorIs(t, err, context.Canceled)
	_, err = fixture.custody.Create(done, valid)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, fixture.custody.Delete(done, valid), context.Canceled)
	_, statErr := os.Lstat(fixture.keyPath(valid))
	require.ErrorIs(t, statErr, os.ErrNotExist, "a done context made nothing")
}

func TestCustodyErrorsNameNoPathAndNoKey(t *testing.T) {
	fixture := newDevelopment(t)
	ctx := context.Background()
	scope := NewKeyID()
	require.NoError(t, os.WriteFile(fixture.keyPath(scope), []byte("short"), 0o600))

	_, openErr := fixture.custody.Open(ctx, scope)
	_, createErr := fixture.custody.Create(ctx, scope)
	deleteErr := fixture.custody.Delete(ctx, NewKeyID())

	require.Error(t, openErr)
	require.Error(t, createErr)
	require.NoError(t, deleteErr)
	for _, err := range []error{openErr, createErr} {
		assert.NotContains(t, err.Error(), fixture.service.Root(), "an error does not name a path")
		assert.NotContains(t, err.Error(), string(scope), "or the scope")
	}
}

func TestDeleteErasesWhateverRegularPrivateFileIsAtTheKeysPathUpToTheBound(t *testing.T) {
	fixture := newDevelopment(t)
	ctx := context.Background()
	for name, size := range map[string]int{
		"a key that was cut short":          KeySize - 1,
		"a file one byte longer than a key": KeySize + 1,
		"the largest file it overwrites":    maxKeyFileBytes,
		"an empty file":                     0,
	} {
		t.Run(name, func(t *testing.T) {
			scope := NewKeyID()
			path := fixture.keyPath(scope)
			require.NoError(t, os.WriteFile(path, bytes.Repeat([]byte{0xA5}, size), 0o600))
			held := holdOpen(t, path)

			require.NoError(t, fixture.custody.Delete(ctx, scope))

			_, err := os.Stat(path)
			require.ErrorIs(t, err, os.ErrNotExist, "the file is gone")
			require.True(t, bytes.Equal(make([]byte, size), heldBytes(t, held)), "and was overwritten with zeros first")
			require.NoError(t, fixture.custody.Delete(ctx, scope), "and the next Delete is not an error")
		})
	}
}
