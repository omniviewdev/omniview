package credentialstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// errInjected is the failure a test puts in the place of a step.
var errInjected = errors.New("injected failure")

// laterVersion is a format version that this build does not read: the one after the version it writes.
const laterVersion = formatVersion + 1

// fakeCustody is a custody in memory, whose failures a test chooses. Its keys outlive a Store,
// as the keys of a keystore outlive a process.
type fakeCustody struct {
	mu         sync.Mutex
	kind       keycustody.Kind
	keys       map[keycustody.KeyID][]byte
	fixed      []byte
	failOpen   error
	failCreate error
	failDelete error
	// openErrs makes Open of one scope fail, whatever else is true of it.
	openErrs map[keycustody.KeyID]error
	opened   []keycustody.KeyID
	created  []keycustody.KeyID
	deleted  []keycustody.KeyID
}

func newFakeCustody(kind keycustody.Kind) *fakeCustody {
	return &fakeCustody{
		mu: sync.Mutex{}, kind: kind, keys: map[keycustody.KeyID][]byte{}, fixed: nil,
		failOpen: nil, failCreate: nil, failDelete: nil, openErrs: map[keycustody.KeyID]error{},
		opened: nil, created: nil, deleted: nil,
	}
}

var _ keycustody.Custody = (*fakeCustody)(nil)

func (f *fakeCustody) Kind() keycustody.Kind { return f.kind }

func (f *fakeCustody) Open(ctx context.Context, scope keycustody.KeyID) (keycustody.Key, error) {
	if err := ctx.Err(); err != nil {
		return keycustody.Key{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, scope)
	if f.failOpen != nil {
		return keycustody.Key{}, f.failOpen
	}
	if err := f.openErrs[scope]; err != nil {
		return keycustody.Key{}, err
	}
	material, ok := f.keys[scope]
	if !ok {
		return keycustody.Key{}, keycustody.ErrNoKey
	}
	return keycustody.NewKey(bytes.Clone(material))
}

func (f *fakeCustody) Create(ctx context.Context, scope keycustody.KeyID) (keycustody.Key, error) {
	if err := ctx.Err(); err != nil {
		return keycustody.Key{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failCreate != nil {
		return keycustody.Key{}, f.failCreate
	}
	if _, exists := f.keys[scope]; exists {
		return keycustody.Key{}, keycustody.ErrKeyExists
	}
	material := bytes.Clone(f.fixed)
	if material == nil {
		material = make([]byte, keycustody.KeySize)
		_, _ = rand.Read(material)
	}
	f.keys[scope] = material
	f.created = append(f.created, scope)
	return keycustody.NewKey(bytes.Clone(material))
}

func (f *fakeCustody) Delete(ctx context.Context, scope keycustody.KeyID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failDelete != nil {
		return f.failDelete
	}
	delete(f.keys, scope)
	f.deleted = append(f.deleted, scope)
	return nil
}

// set changes how the custody fails, under its lock.
func (f *fakeCustody) set(open, create, del error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failOpen, f.failCreate, f.failDelete = open, create, del
}

// counts is how many times the custody was asked to open, to create and to delete a key.
func (f *fakeCustody) counts() (int, int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.opened), len(f.created), len(f.deleted)
}

func (f *fakeCustody) keyIDs() []keycustody.KeyID {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Sorted(maps.Keys(f.keys))
}

// material returns a copy of the key of a scope, for a test that makes a file as the key holder would.
func (f *fakeCustody) material(scope keycustody.KeyID) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return bytes.Clone(f.keys[scope])
}

// clone is a custody with the keys this one has now: the keys that are still there when the
// process that made them has died and a new one starts.
func (f *fakeCustody) clone() *fakeCustody {
	f.mu.Lock()
	defer f.mu.Unlock()
	other := newFakeCustody(f.kind)
	for scope, material := range f.keys {
		other.keys[scope] = bytes.Clone(material)
	}
	other.fixed = bytes.Clone(f.fixed)
	return other
}

// replaceKey gives the scope other key material, as a custody that deleted a scope and made it
// again would.
func (f *fakeCustody) replaceKey(scope keycustody.KeyID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	material := make([]byte, keycustody.KeySize)
	_, _ = rand.Read(material)
	f.keys[scope] = material
}

// failOpenOf makes Open of the scope answer err.
func (f *fakeCustody) failOpenOf(scope keycustody.KeyID, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.openErrs[scope] = err
}

// testClock moves one second at each reading.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock() *testClock {
	return &testClock{mu: sync.Mutex{}, now: time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC)}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(time.Second)
	return c.now
}

// flushMode is a way the directory can be known to be on the disk, or not, and it means the same on
// every platform: a test that runs under a mode does not ask the file system or the operating system.
// In the strong mode the flush of the directory succeeds, so a rename is known to be on the disk. In the
// weak mode nothing can prove it: the flush says that the file system cannot flush a directory, and
// the rename does not write through, as on a file system that answers EINVAL or ENOTSUP.
type flushMode struct {
	name   string
	flush  func() (bool, error)
	strong bool
}

// flushModes are the behaviours the crash tests run under.
func flushModes() []flushMode {
	return []flushMode{
		{name: "the directory flushes", flush: flushPretended, strong: true},
		{name: "the file system cannot flush a directory", flush: flushUnsupported, strong: false},
	}
}

// flushUnsupported is the flush of a file system that cannot flush a directory: nothing is flushed, and
// that is not an error.
func flushUnsupported() (bool, error) { return false, nil }

// flushPretended says the directory was flushed without flushing it: for a test that is about what
// the store decides on that answer, and not about how long the disk takes.
func flushPretended() (bool, error) { return true, nil }

// withFlush makes a store whose flush of the directory is the function, and whose rename does not
// write through, whatever the platform does: the function alone says whether a rename is on the disk.
func withFlush(flush func() (bool, error)) storeOption {
	return func(s *Store) {
		s.flushFn = flush
		s.writeThrough = false
	}
}

// withMaxFile makes a store whose file may be at most n bytes, so that a test crosses the bound of the file with
// kilobytes and not with the megabytes of the real one.
func withMaxFile(n int) storeOption {
	return func(s *Store) { s.maxFile = n }
}

// withWriteThrough makes a store whose rename returns only when it is on the disk, as on Windows.
func withWriteThrough() storeOption {
	return func(s *Store) { s.writeThrough = true }
}

// fixture is a state directory, a custody, a clock and a store on them.
type fixture struct {
	t       *testing.T
	service *appstate.Service
	root    *appstate.ScopedRoot
	dir     string
	custody *fakeCustody
	clock   *testClock
	store   *Store
	// flush is how the stores of the fixture flush the directory: nil is the real flush.
	flush func() (bool, error)
	// maxFile is the most bytes that the stores of the fixture hold in a file: 0 is the real bound.
	maxFile int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	service := appstate.NewTestService(t)
	f := &fixture{
		t: t, service: service, root: service.RootDir(), dir: service.Root(),
		custody: newFakeCustody(keycustody.KindDevelopmentFile), clock: newTestClock(), store: nil, flush: nil, maxFile: 0,
	}
	f.store = f.open(nil)
	return f
}

// newFixtureIn is a fixture whose stores flush the directory as the mode says.
func newFixtureIn(t *testing.T, mode flushMode) *fixture {
	t.Helper()
	f := newFixture(t)
	f.flush = mode.flush
	f.reopen()
	return f
}

// options are the options every store of the fixture is made with.
func (f *fixture) options() []storeOption {
	var options []storeOption
	if f.flush != nil {
		options = append(options, withFlush(f.flush))
	}
	if f.maxFile != 0 {
		options = append(options, withMaxFile(f.maxFile))
	}
	return options
}

// open opens a store on the fixture's directory, with a fault hook.
func (f *fixture) open(fault func(string) error) *Store {
	f.t.Helper()
	store, err := open(context.Background(), f.root, f.custody, f.clock.Now, fault, f.options()...)
	require.NoError(f.t, err)
	return store
}

// reopen replaces the fixture's store with a new one on the same directory.
func (f *fixture) reopen() *Store {
	f.t.Helper()
	f.store = f.open(nil)
	return f.store
}

// clone is a new fixture, in a directory of its own, that holds the same store file and the same
// keys: what a test needs to damage a store in many ways without writing it many times.
func (f *fixture) clone(t *testing.T) *fixture {
	t.Helper()
	other := newFixture(t)
	other.flush = f.flush
	f.custody.mu.Lock()
	for scope, material := range f.custody.keys {
		other.custody.keys[scope] = bytes.Clone(material)
	}
	f.custody.mu.Unlock()
	other.custody.kind = f.custody.kind
	if data, err := os.ReadFile(f.storePath()); err == nil {
		require.NoError(t, os.WriteFile(other.storePath(), data, 0o600))
	}
	other.reopen()
	return other
}

func (f *fixture) storePath() string { return filepath.Join(f.dir, storeName) }

func (f *fixture) put(records ...Record) {
	f.t.Helper()
	for _, record := range records {
		require.NoError(f.t, f.store.Put(context.Background(), record))
	}
}

func (f *fixture) storeBytes() []byte {
	f.t.Helper()
	data, err := os.ReadFile(f.storePath())
	require.NoError(f.t, err)
	return data
}

// image parses the store file and returns it, as someone with the file would.
func (f *fixture) image() *fileImage {
	f.t.Helper()
	image, err := parseFile(f.storeBytes(), maxFileBytes)
	require.NoError(f.t, err)
	return image
}

// material is the custody key of the store that is in the fixture's directory.
func (f *fixture) material() []byte {
	f.t.Helper()
	return f.custody.material(f.image().header.keyID)
}

func record(id, owner string, kind Kind, secret string) Record {
	return Record{ID: id, Owner: owner, Kind: kind, Meta: nil, Updated: time.Time{}}.WithSecret([]byte(secret))
}

func withMeta(r Record, pairs ...string) Record {
	r.Meta = map[string]string{}
	for i := 0; i+1 < len(pairs); i += 2 {
		r.Meta[pairs[i]] = pairs[i+1]
	}
	return r
}

// sameRecord compares two records without printing a secret in a failure.
func sameRecord(want, got Record) bool {
	return want.ID == got.ID && want.Owner == got.Owner && want.Kind == got.Kind &&
		bytes.Equal(want.Secret(), got.Secret()) && maps.Equal(want.Meta, got.Meta)
}

func requireSameRecord(t *testing.T, want, got Record) {
	t.Helper()
	require.True(t, sameRecord(want, got), "record %q is not what was stored", want.ID)
}

// secretOf returns the secret of the record with the id, or "" when there is none.
func secretOf(t *testing.T, store *Store, id string) (string, bool) {
	t.Helper()
	got, err := store.Get(context.Background(), id)
	if errors.Is(err, ErrNotFound) {
		return "", false
	}
	require.NoError(t, err)
	secret := string(got.Secret())
	got.Wipe()
	return secret, true
}

// digest stands for a secret in a comparison, so that a failure prints no plaintext.
func digest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:6])
}

// held is what contents reports for a record with the owner, the kind and the secret.
func held(owner string, kind Kind, secret string) string {
	return owner + "/" + string(kind) + "/" + digest(secret)
}

// contents is every record of a store, by id, as held reports it: a way to compare what
// two stores hold without printing it.
func contents(t *testing.T, store *Store) map[string]string {
	t.Helper()
	summaries, err := store.List(context.Background(), "", "")
	require.NoError(t, err)
	all := make(map[string]string, len(summaries))
	for _, summary := range summaries {
		secret, found := secretOf(t, store, summary.ID)
		require.True(t, found)
		all[summary.ID] = held(summary.Owner, summary.Kind, secret)
	}
	return all
}

// files returns every regular file under dir, by path relative to it, with its bytes.
func files(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	require.NoError(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		relative, relErr := filepath.Rel(dir, path)
		require.NoError(t, relErr)
		if relative == lockName {
			return nil
		}
		data, readErr := os.ReadFile(path)
		require.NoError(t, readErr)
		found[relative] = string(data)
		return nil
	}))
	return found
}

// snapshot is every regular file under dir by name, with a digest of its bytes: a way to compare
// two states of a directory without printing a file.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	state := map[string]string{}
	for name, data := range files(t, dir) {
		sum := sha256.Sum256([]byte(data))
		state[name] = hex.EncodeToString(sum[:])
	}
	return state
}

// fileNames is the sorted names of the regular files under dir.
func fileNames(t *testing.T, dir string) []string {
	t.Helper()
	return slices.Sorted(maps.Keys(files(t, dir)))
}

// filesContaining names the regular files under dir that hold needle, in any step of their bytes.
func filesContaining(t *testing.T, dir string, needle []byte) []string {
	t.Helper()
	var found []string
	all := files(t, dir)
	if data, err := os.ReadFile(filepath.Join(dir, lockName)); err == nil {
		all[lockName] = string(data) // Not a generation, but a file under the root all the same.
	}
	for name, data := range all {
		if bytes.Contains([]byte(data), needle) {
			found = append(found, name)
		}
	}
	slices.Sort(found)
	return found
}

// requireNoneContain fails, naming the files and the label but never the needle, when a file under dir holds it.
func requireNoneContain(t *testing.T, dir, label string, needle []byte) {
	t.Helper()
	require.Empty(t, filesContaining(t, dir, needle), "%s is in a file on disk", label)
}

// copyTree copies the regular files of src into a new directory and returns it.
func copyTree(t *testing.T, src string) string { return copyTreeHolding(t, src, nil) }

// copyTreeHolding is copyTree for a directory whose lock file a store holds, with the descriptor that holds it: a
// platform that denies the bytes that a lock covers to a second descriptor (Windows) has the lock file read through
// the one that holds it.
func copyTreeHolding(t *testing.T, src string, lock *os.File) string {
	t.Helper()
	dst := t.TempDir()
	require.NoError(t, filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, relErr := filepath.Rel(src, path)
		require.NoError(t, relErr)
		target := filepath.Join(dst, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		var data []byte
		var readErr error
		if relative == lockName && lock != nil {
			data, readErr = readHeld(lock)
		} else {
			data, readErr = os.ReadFile(path)
		}
		require.NoError(t, readErr)
		return os.WriteFile(target, data, 0o600)
	}))
	return dst
}

// readHeld reads the whole of a file through a descriptor that is open on it.
func readHeld(file *os.File) ([]byte, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	data := make([]byte, info.Size())
	read, err := file.ReadAt(data, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return data[:read], nil
}

// openCopy opens a store on a copy of a directory, as a restart would, and returns it with the copy.
func openCopy(t *testing.T, dir string, custody keycustody.Custody, options ...storeOption) (*Store, string) {
	t.Helper()
	copied := copyTree(t, dir)
	service, err := appstate.New(appstate.WithRoot(copied), appstate.WithFlock(false))
	require.NoError(t, err)
	t.Cleanup(func() { _ = service.Close() })
	store, err := open(context.Background(), service.RootDir(), custody, newTestClock().Now, nil, options...)
	require.NoError(t, err)
	return store, service.Root()
}

// strayNames is the names of the temporary and old files in a directory.
func strayNames(t *testing.T, dir string) []string {
	t.Helper()
	var stray []string
	for _, name := range fileNames(t, dir) {
		if strings.HasSuffix(name, ".new") || strings.HasSuffix(name, ".old") {
			stray = append(stray, name)
		}
	}
	return stray
}

// signed makes the bytes of a file from an image, with the file tag that the holder of the key would put on it.
func signed(t *testing.T, image *fileImage, material []byte) []byte {
	t.Helper()
	keys, err := newKeySet(material, image.header.storeID)
	require.NoError(t, err)
	defer keys.wipe()
	return image.file(keys)
}

// sealed returns a record sealed with a key, as the store seals it.
func sealed(t *testing.T, material []byte, image *fileImage, rec Record) entry {
	t.Helper()
	keys, err := newKeySet(material, image.header.storeID)
	require.NoError(t, err)
	defer keys.wipe()
	rec.Updated = time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC)
	made, err := keys.seal(&image.header, &rec)
	require.NoError(t, err)
	return made
}

// fullMeta is the most metadata a record may hold: MaxMetaEntries entries of MaxMetaBytes in all.
func fullMeta() map[string]string {
	meta := map[string]string{}
	for i := range MaxMetaEntries {
		key := strings.Repeat("k", MaxMetaKeyBytes-2) + string(rune('a'+i/10)) + string(rune('a'+i%10))
		meta[key] = strings.Repeat("v", MaxMetaBytes/MaxMetaEntries-MaxMetaKeyBytes)
	}
	return meta
}

// worstCaseRecord is the largest record the limits allow, in every field at once.
func worstCaseRecord() Record {
	return Record{
		ID: strings.Repeat("c", MaxIDBytes), Owner: strings.Repeat("o", MaxOwnerBytes), Kind: KindCredential,
		Meta: fullMeta(), Updated: time.Time{},
	}.WithSecret(bytes.Repeat([]byte{0xAB}, MaxSecretBytes))
}

// options are the store options that make the stores of the mode flush the directory as it says.
func (m flushMode) options() []storeOption {
	return []storeOption{withFlush(m.flush)}
}

// requireNothingBesideTheStoreFile checks what is left beside the store file once a change is done or settled:
// nothing, in either mode. No generation older than the store's is kept, and no temporary file outlives the change.
func requireNothingBesideTheStoreFile(t *testing.T, dir, why string) {
	t.Helper()
	assert.Empty(t, strayNames(t, dir), why)
}

// requireSecret checks that the record has the secret. It compares digests, so that a failure
// prints the id of the record and nothing of either secret.
func requireSecret(t *testing.T, store *Store, id, want string) {
	t.Helper()
	got, found := secretOf(t, store, id)
	require.True(t, found, "record %q is not in the store", id)
	require.Equal(t, digest(want), digest(got), "record %q has another secret", id)
}

// removals is what a fault hook sees of the files that a wipe removes: at the step that removes a file
// it has been overwritten, if it is to be, and is not yet gone, so its bytes are what the wipe left.
// It stands in for a hard link to the file, which a wipe leaves alone, and for a descriptor.
type removals struct {
	dir  string
	seen map[string][]byte
}

func newRemovals(dir string) *removals { return &removals{dir: dir, seen: map[string][]byte{}} }

// observe is a hook for a recorder: it keeps the bytes that the file has at its removal step.
func (r *removals) observe(step string) {
	var name string
	switch step {
	case stepRemoveTemp:
		name = tempName
	case stepRemoveStore:
		name = storeName
	case stepRemoveOld:
		name = oldName
	default:
		return
	}
	if data, err := os.ReadFile(filepath.Join(r.dir, name)); err == nil {
		r.seen[name] = data
	}
}

// zeroed says that the file was removed, and was all zeros when it was.
func (r *removals) zeroed(name string) bool {
	data, removed := r.seen[name]
	return removed && onlyZeros(data)
}
