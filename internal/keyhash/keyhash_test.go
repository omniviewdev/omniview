package keyhash_test

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/omniview/internal/keyhash"
)

const (
	kindOne  = "acme.serial"
	kindTwo  = "acme.token"
	secretOf = "sn-secret-0001"
	// recordFile is the file of the record of the scope, in the directory the hasher is given.
	recordFile = "graph-key-scope"
	// someID is an id that parses.
	someID = "0123456789abcdef0123456789abcdef"
	// guard is how long a test waits for a call that must end before it fails. It decides no outcome.
	guard = 5 * time.Second
)

// openedFile is a file the hasher opened in the directory of the record.
type openedFile struct {
	name string
	flag int
	perm fs.FileMode
}

// renamedFile is a file the hasher renamed, and what it held when it was.
type renamedFile struct {
	from string
	to   string
	held string
}

// testRecord is the record of the scope in a directory of its own, as the state root of the host is one. It answers what a test tells it to: it can fail to read or to rename, and it says
// what the hasher did to the directory.
type testRecord struct {
	*os.Root
	dir string

	mu sync.Mutex
	// readErr is what a read answers, in place of the file, while it is set; renameErr is what a rename answers, with nothing renamed.
	readErr, renameErr error
	reads              int
	opened             []openedFile
	renamed            []renamedFile
}

func newRecord(t *testing.T) *testRecord {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, root.Close()) })
	return &testRecord{Root: root, dir: dir, mu: sync.Mutex{}, readErr: nil, renameErr: nil, reads: 0, opened: nil, renamed: nil}
}

func (r *testRecord) ReadFile(name string) ([]byte, error) {
	r.mu.Lock()
	r.reads++
	failure := r.readErr
	r.mu.Unlock()
	if failure != nil {
		return nil, &fs.PathError{Op: "read", Path: name, Err: failure}
	}
	return r.Root.ReadFile(name)
}

func (r *testRecord) OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error) {
	r.mu.Lock()
	r.opened = append(r.opened, openedFile{name: name, flag: flag, perm: perm})
	r.mu.Unlock()
	return r.Root.OpenFile(name, flag, perm)
}

func (r *testRecord) Rename(from, to string) error {
	r.mu.Lock()
	failure := r.renameErr
	r.mu.Unlock()
	if failure != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: failure}
	}
	held, _ := r.Root.ReadFile(from)
	r.mu.Lock()
	r.renamed = append(r.renamed, renamedFile{from: from, to: to, held: string(held)})
	r.mu.Unlock()
	return r.Root.Rename(from, to)
}

// failReads makes every read of the record answer the error, and none when it is nil.
func (r *testRecord) failReads(err error) {
	r.mu.Lock()
	r.readErr = err
	r.mu.Unlock()
}

// failRenames makes every rename answer the error, with nothing renamed, and none when it is nil.
func (r *testRecord) failRenames(err error) {
	r.mu.Lock()
	r.renameErr = err
	r.mu.Unlock()
}

// writes says how many times the record was made: renamed into place.
func (r *testRecord) writes() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	made := 0
	for _, renamed := range r.renamed {
		if renamed.to == recordFile {
			made++
		}
	}
	return made
}

// plant puts content in the record, as another program, a failed disk or a person would.
func (r *testRecord) plant(t *testing.T, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(r.dir, recordFile), []byte(content), 0o600))
}

// content is what the record holds on the disk, whatever a test made reads answer.
func (r *testRecord) content(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(r.dir, recordFile))
	require.NoError(t, err)
	return string(content)
}

// names lists the files in the directory of the record.
func (r *testRecord) names(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(r.dir)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// memoryCustody is a custody that keeps its keys in memory, and answers what a test told it to: locked, or its own kind.
type memoryCustody struct {
	mu      sync.Mutex
	kind    keycustody.Kind
	keys    map[keycustody.KeyID][]byte
	locked  error
	created int
	calls   int
	prompts []bool
}

func newCustody() *memoryCustody {
	return &memoryCustody{kind: keycustody.KindDevelopmentFile, keys: make(map[keycustody.KeyID][]byte)}
}

func (c *memoryCustody) Kind() keycustody.Kind { return c.kind }

func (c *memoryCustody) Open(ctx context.Context, scope keycustody.KeyID) (keycustody.Key, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.prompts = append(c.prompts, keycustody.PromptsAllowed(ctx))
	if c.locked != nil {
		return keycustody.Key{}, c.locked
	}
	material, found := c.keys[scope]
	if !found {
		return keycustody.Key{}, keycustody.ErrNoKey
	}
	return keycustody.NewKey(append([]byte(nil), material...))
}

func (c *memoryCustody) Create(ctx context.Context, scope keycustody.KeyID) (keycustody.Key, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.prompts = append(c.prompts, keycustody.PromptsAllowed(ctx))
	if c.locked != nil {
		return keycustody.Key{}, c.locked
	}
	if _, found := c.keys[scope]; found {
		return keycustody.Key{}, keycustody.ErrKeyExists
	}
	material := make([]byte, keycustody.KeySize)
	if _, err := rand.Read(material); err != nil {
		return keycustody.Key{}, err
	}
	c.keys[scope] = append([]byte(nil), material...)
	c.created++
	return keycustody.NewKey(material)
}

func (c *memoryCustody) Delete(_ context.Context, scope keycustody.KeyID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	delete(c.keys, scope)
	return nil
}

func (c *memoryCustody) lock(err error) {
	c.mu.Lock()
	c.locked = err
	c.mu.Unlock()
}

func (c *memoryCustody) promptsAllowed() []bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]bool(nil), c.prompts...)
}

// stuckCustody is a custody that another call holds, as the login keychain is while a person answers a dialog: Open waits until the test lets it go, and ends with its context, as a keystore
// does that gives the context's error as soon as the context is done.
type stuckCustody struct {
	*memoryCustody
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func newStuckCustody(held *memoryCustody) *stuckCustody {
	return &stuckCustody{memoryCustody: held, entered: make(chan struct{}, 16), release: make(chan struct{}), once: sync.Once{}}
}

func (c *stuckCustody) Open(ctx context.Context, scope keycustody.KeyID) (keycustody.Key, error) {
	c.entered <- struct{}{}
	select {
	case <-c.release:
		return c.memoryCustody.Open(ctx, scope)
	case <-ctx.Done():
		return keycustody.Key{}, ctx.Err()
	}
}

// let ends the wait of every call, and of every call that comes.
func (c *stuckCustody) let() { c.once.Do(func() { close(c.release) }) }

func prepared(t *testing.T, custody keycustody.Custody, record keyhash.Record) *keyhash.Hasher {
	t.Helper()
	hasher := keyhash.New(custody, record)
	require.True(t, hasher.Prepare(t.Context()))
	t.Cleanup(hasher.Close)
	return hasher
}

func TestHashIsTheSameForAKindAndAValueAndAnotherForAnotherKindOrValue(t *testing.T) {
	hasher := prepared(t, newCustody(), newRecord(t))

	one, ok := hasher.Hash(kindOne, secretOf)
	require.True(t, ok)
	again, _ := hasher.Hash(kindOne, secretOf)
	otherKind, _ := hasher.Hash(kindTwo, secretOf)
	otherValue, _ := hasher.Hash(kindOne, secretOf+"1")
	glued, _ := hasher.Hash(kindOne+"\x00", secretOf)

	assert.Equal(t, one, again, "the same kind and value give the same hash for as long as the key lasts")
	assert.NotEqual(t, one, otherKind, "a hash is compared only with the hash of its own kind")
	assert.NotEqual(t, one, otherValue)
	assert.NotEqual(t, one, glued, "the kind and the value cannot be moved into each other")
	assert.True(t, strings.HasPrefix(one, keyhash.Prefix))
	assert.Len(t, one, len(keyhash.Prefix)+64, "the hash is 256 bits, in hex")
	assert.NotContains(t, one, secretOf, "the value is not in its hash")
}

func TestPrepareMakesTheKeyOnceForAScopeAndTheNextStartFindsIt(t *testing.T) {
	custody, record := newCustody(), newRecord(t)
	first := prepared(t, custody, record)
	before, _ := first.Hash(kindOne, secretOf)

	require.Equal(t, 1, custody.created, "a key is made once for the scope")
	id := record.content(t)
	_, parseErr := keycustody.ParseKeyID(id)
	require.NoError(t, parseErr, "the record is exactly the id of the scope")
	assert.NotContains(t, id, secretOf)
	first.Close()
	_, ok := first.Hash(kindOne, secretOf)
	assert.False(t, ok, "a hasher that is closed holds no key")

	second := prepared(t, custody, record)
	after, _ := second.Hash(kindOne, secretOf)

	assert.Equal(t, before, after, "the key of an installation lasts across a start of the host")
	assert.Equal(t, 1, custody.created, "the second start made no key")
	assert.Equal(t, 1, record.writes(), "the second start wrote no record")
	assert.Equal(t, id, record.content(t))
}

func TestAHasherThatIsMadeAndNeverPreparedAsksTheCustodyForNothingAndTouchesNoRecord(t *testing.T) {
	custody, record := newCustody(), newRecord(t)

	hasher := keyhash.New(custody, record)
	_, ok := hasher.Hash(kindOne, secretOf)
	hasher.Close()

	assert.False(t, ok)
	assert.Zero(t, custody.calls, "nothing reaches the custody before the first call of Prepare")
	assert.Zero(t, record.reads)
	assert.Empty(t, record.opened)
	assert.Empty(t, record.names(t), "and the state root holds no record of a scope that nothing needed")
}

func TestAnUnavailableCustodyIsAStateAndWritesNothing(t *testing.T) {
	record := newRecord(t)
	hasher := keyhash.New(keycustody.Unavailable{}, record)

	assert.False(t, hasher.Prepare(t.Context()))
	_, ok := hasher.Hash(kindOne, secretOf)
	assert.False(t, ok, "there is no hash to give: the host sends no plain value in its place")
	assert.Zero(t, record.writes(), "a build with no custody keeps no record of a scope that can never have a key")
	assert.Empty(t, record.names(t))
}

func TestACustodyThatIsLockedIsAskedAgainAndNeverMakesAPersonWait(t *testing.T) {
	custody, record := newCustody(), newRecord(t)
	custody.lock(keycustody.ErrLocked)
	hasher := keyhash.New(custody, record)

	assert.False(t, hasher.Prepare(t.Context()), "a keystore that is locked is not available now")
	_, ok := hasher.Hash(kindOne, secretOf)
	assert.False(t, ok)
	custody.lock(nil)
	assert.True(t, hasher.Prepare(t.Context()), "a later call finds it open")
	_, ok = hasher.Hash(kindOne, secretOf)
	assert.True(t, ok)

	for _, allowed := range custody.promptsAllowed() {
		assert.False(t, allowed, "the host never waits for a person to unlock a keystore")
	}
	hasher.Close()
}

func TestALostKeyIsMadeAgainUnderTheScopeAndItsHashesMatchNothingOfTheOldKey(t *testing.T) {
	custody, record := newCustody(), newRecord(t)
	first := prepared(t, custody, record)
	before, _ := first.Hash(kindOne, secretOf)
	first.Close()
	for scope := range custody.keys {
		require.NoError(t, custody.Delete(t.Context(), scope))
	}

	second := prepared(t, custody, record)
	after, ok := second.Hash(kindOne, secretOf)

	require.True(t, ok)
	assert.NotEqual(t, before, after, "rotation is not built: a key that was lost is a new key")
	assert.Equal(t, 2, custody.created)
	assert.Equal(t, 1, record.writes(), "the scope is the same")
}

func TestARecordThatIsNotThereIsMadeWholeInAFileOfItsOwnAndRenamedIntoPlace(t *testing.T) {
	custody, record := newCustody(), newRecord(t)

	prepared(t, custody, record)

	id := record.content(t)
	var written []openedFile
	for _, file := range record.opened {
		if file.flag&(os.O_WRONLY|os.O_RDWR) != 0 {
			written = append(written, file)
		}
	}
	require.Len(t, written, 1, "the hasher writes one file")
	temporary := written[0]
	assert.NotEqual(t, recordFile, temporary.name, "nothing writes the record in place: a crash in the middle of such a write leaves a part of an id, which names no scope")
	assert.True(t, strings.HasPrefix(temporary.name, recordFile+"."), "a file of its own, named for the record")
	assert.NotContains(t, temporary.name, "/", "in the directory of the record, so that the rename is one the disk makes whole")
	assert.NotZero(t, temporary.flag&os.O_EXCL, "a new file: it never opens one that is there")
	assert.Equal(t, fs.FileMode(0o600), temporary.perm, "private to the user")
	assert.Equal(t, []renamedFile{{from: temporary.name, to: recordFile, held: id}}, record.renamed, "the file that is put in place already holds the whole id")
	if runtime.GOOS != "windows" {
		assert.Contains(t, record.opened, openedFile{name: ".", flag: os.O_RDONLY, perm: 0}, "the directory is opened to be flushed after the rename, so that the record outlives a crash")
	}
	assert.Equal(t, []string{recordFile}, record.names(t), "and no file of the hasher's is left in the directory")
}

func TestAWriteThatCannotEndLeavesNoRecordAndNoFileAndTheNextCallMakesTheScope(t *testing.T) {
	custody, record := newCustody(), newRecord(t)
	record.failRenames(syscall.EIO)
	hasher := keyhash.New(custody, record)
	t.Cleanup(hasher.Close)

	assert.False(t, hasher.Prepare(t.Context()), "a record that could not be made leaves the hasher not available")

	assert.Empty(t, record.names(t), "no part of a record stays, and neither does the file it was written in")
	assert.Zero(t, custody.created, "no key is made for a scope that nothing records")
	record.failRenames(nil)
	assert.True(t, hasher.Prepare(t.Context()), "the next call makes the scope")
	assert.Equal(t, 1, custody.created)
	assert.Equal(t, []string{recordFile}, record.names(t))
}

func TestARecordThatCannotBeReadMakesNoScopeAndIsReadAgainByTheNextCall(t *testing.T) {
	for name, failure := range map[string]error{
		"too many open files": syscall.EMFILE,
		"an I/O error":        syscall.EIO,
		"access denied":       fs.ErrPermission,
		"anything else":       errors.New("the disk is gone"),
	} {
		t.Run(name, func(t *testing.T) {
			custody, record := newCustody(), newRecord(t)
			first := prepared(t, custody, record)
			before, _ := first.Hash(kindOne, secretOf)
			first.Close()
			id := record.content(t)
			record.failReads(failure)
			second := keyhash.New(custody, record)
			t.Cleanup(second.Close)

			assert.False(t, second.Prepare(t.Context()), "a record that cannot be read now is a state, as a locked keystore is: the hasher is not available")
			_, ok := second.Hash(kindOne, secretOf)
			assert.False(t, ok)
			assert.Equal(t, id, record.content(t), "the record is as it was: a read that failed once does not end the scope that the hashes of the history were made under")
			assert.Equal(t, 1, custody.created, "and no key is made for a scope that is not the recorded one")
			assert.Equal(t, 1, record.writes())

			record.failReads(nil)
			require.True(t, second.Prepare(t.Context()), "the next call reads it again")
			after, _ := second.Hash(kindOne, secretOf)
			assert.Equal(t, before, after, "and finds the key that those hashes were made with")
		})
	}
}

func TestARecordThatIsNotExactlyAnIdIsNeverReplacedAndTheHasherIsNotAvailableUntilThePersonRemovesIt(t *testing.T) {
	for name, content := range map[string]string{
		"empty":           "",
		"torn":            someID[:len(someID)/2],
		"another content": "torn",
		"a line":          someID + "\n",
		"upper case":      strings.ToUpper(someID),
		"two ids":         someID + someID,
	} {
		t.Run(name, func(t *testing.T) {
			custody, record := newCustody(), newRecord(t)
			record.plant(t, content)
			hasher := keyhash.New(custody, record)
			t.Cleanup(hasher.Close)

			assert.False(t, hasher.Prepare(t.Context()), "a record that names no scope names no key")
			_, ok := hasher.Hash(kindOne, secretOf)
			assert.False(t, ok)
			assert.Equal(t, content, record.content(t), "it is not replaced: the hashes of the history were made under the key of the scope it was, and a scope of the host's own would leave them matching nothing for good")
			assert.Zero(t, record.writes())
			assert.Zero(t, custody.created)
			assert.False(t, hasher.Prepare(t.Context()), "the next call finds the same")

			require.NoError(t, os.Remove(filepath.Join(record.dir, recordFile)), "the person removes the file")
			assert.True(t, hasher.Prepare(t.Context()), "and the host makes a scope of its own")
			_, parseErr := keycustody.ParseKeyID(record.content(t))
			assert.NoError(t, parseErr)
		})
	}
}

func TestAKeyThatIsDamagedIsNotUsedAndNothingIsMadeInItsPlace(t *testing.T) {
	custody, record := newCustody(), newRecord(t)
	id := keycustody.NewKeyID()
	record.plant(t, string(id))
	custody.lock(keycustody.ErrDamaged)
	hasher := keyhash.New(custody, record)

	assert.False(t, hasher.Prepare(t.Context()))
	assert.Zero(t, custody.created, "a key that cannot be trusted is not replaced behind the person's back")
}

func TestAPrepareThatEndsWithItsContextBeforeItStartsTouchesNothing(t *testing.T) {
	custody, record := newCustody(), newRecord(t)
	hasher := keyhash.New(custody, record)
	t.Cleanup(hasher.Close)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	assert.False(t, hasher.Prepare(ctx))

	assert.Zero(t, custody.calls, "a call that is over asks the custody for nothing")
	assert.Empty(t, record.names(t), "and records no scope that it will not make a key for")
}

func TestAPrepareThatWaitsBehindAnotherEndsWithItsContextAndNotWhenTheOtherDoes(t *testing.T) {
	seed, record := newCustody(), newRecord(t)
	prepared(t, seed, record)
	stuck := newStuckCustody(seed)
	t.Cleanup(stuck.let)
	hasher := keyhash.New(stuck, record)
	t.Cleanup(hasher.Close)
	holding := make(chan bool, 1)
	go func() { holding <- hasher.Prepare(t.Context()) }()
	<-stuck.entered
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	waiting := make(chan bool, 1)

	go func() { waiting <- hasher.Prepare(ctx) }()

	select {
	case ok := <-waiting:
		assert.False(t, ok, "a call that has waited as long as its context lets it leaves the hasher not available")
	case <-time.After(guard):
		require.FailNow(t, "a call waited for another, which waits for the custody, longer than its own context lets it")
	}
	stuck.let()
	select {
	case ok := <-holding:
		assert.True(t, ok, "the call that held the custody goes on when the custody answers")
	case <-time.After(guard):
		require.FailNow(t, "the call that held the custody did not end when it answered")
	}
}

func TestHashAndPrepareAreSafeToCallTogether(t *testing.T) {
	custody, record := newCustody(), newRecord(t)
	hasher := keyhash.New(custody, record)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				if hasher.Prepare(t.Context()) {
					_, ok := hasher.Hash(kindOne, secretOf)
					assert.True(t, ok)
				}
			}
		}()
	}
	wg.Wait()
	hasher.Close()
	assert.Equal(t, 1, custody.created, "the callers made one key between them")
	assert.Equal(t, []string{recordFile}, record.names(t), "and one record")
}
