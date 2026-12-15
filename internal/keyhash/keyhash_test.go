package keyhash_test

import (
	"context"
	"crypto/rand"
	"io/fs"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/omniview/internal/keyhash"
)

const (
	kindOne  = "acme.serial"
	kindTwo  = "acme.token"
	secretOf = "sn-secret-0001"
)

// memoryRecord is the record of the scope, in memory.
type memoryRecord struct {
	mu     sync.Mutex
	files  map[string][]byte
	writes int
}

func newRecord() *memoryRecord { return &memoryRecord{files: make(map[string][]byte)} }

func (r *memoryRecord) ReadFile(name string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	content, found := r.files[name]
	if !found {
		return nil, fs.ErrNotExist
	}
	return append([]byte(nil), content...), nil
}

func (r *memoryRecord) WriteFile(name string, data []byte, perm fs.FileMode) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if perm != 0o600 {
		return fs.ErrPermission
	}
	r.writes++
	r.files[name] = append([]byte(nil), data...)
	return nil
}

// memoryCustody is a custody that keeps its keys in memory, and answers what a test told it to: locked, or its own kind.
type memoryCustody struct {
	mu      sync.Mutex
	kind    keycustody.Kind
	keys    map[keycustody.KeyID][]byte
	locked  error
	created int
	prompts []bool
}

func newCustody() *memoryCustody {
	return &memoryCustody{kind: keycustody.KindDevelopmentFile, keys: make(map[keycustody.KeyID][]byte)}
}

func (c *memoryCustody) Kind() keycustody.Kind { return c.kind }

func (c *memoryCustody) Open(ctx context.Context, scope keycustody.KeyID) (keycustody.Key, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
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

func prepared(t *testing.T, custody keycustody.Custody, record keyhash.Record) *keyhash.Hasher {
	t.Helper()
	hasher := keyhash.New(custody, record)
	require.True(t, hasher.Prepare(t.Context()))
	t.Cleanup(hasher.Close)
	return hasher
}

func TestHashIsTheSameForAKindAndAValueAndAnotherForAnotherKindOrValue(t *testing.T) {
	hasher := prepared(t, newCustody(), newRecord())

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
	custody, record := newCustody(), newRecord()
	first := prepared(t, custody, record)
	before, _ := first.Hash(kindOne, secretOf)

	require.Equal(t, 1, custody.created, "a key is made once for the scope")
	id, err := record.ReadFile("graph-key-scope")
	require.NoError(t, err)
	_, parseErr := keycustody.ParseKeyID(string(id))
	require.NoError(t, parseErr, "the record is exactly the id of the scope")
	assert.NotContains(t, string(id), secretOf)
	first.Close()
	_, ok := first.Hash(kindOne, secretOf)
	assert.False(t, ok, "a hasher that is closed holds no key")

	second := prepared(t, custody, record)
	after, _ := second.Hash(kindOne, secretOf)

	assert.Equal(t, before, after, "the key of an installation lasts across a start of the host")
	assert.Equal(t, 1, custody.created, "the second start made no key")
	assert.Equal(t, 1, record.writes, "the second start wrote no record")
}

func TestAnUnavailableCustodyIsAStateAndWritesNothing(t *testing.T) {
	record := newRecord()
	hasher := keyhash.New(keycustody.Unavailable{}, record)

	assert.False(t, hasher.Prepare(t.Context()))
	_, ok := hasher.Hash(kindOne, secretOf)
	assert.False(t, ok, "there is no hash to give: the host sends no plain value in its place")
	assert.Zero(t, record.writes, "a build with no custody keeps no record of a scope that can never have a key")
}

func TestACustodyThatIsLockedIsAskedAgainAndNeverMakesAPersonWait(t *testing.T) {
	custody, record := newCustody(), newRecord()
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
	custody, record := newCustody(), newRecord()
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
	assert.Equal(t, 1, record.writes, "the scope is the same")
}

func TestARecordThatIsNotAnIdIsNoRecord(t *testing.T) {
	custody, record := newCustody(), newRecord()
	record.files["graph-key-scope"] = []byte("torn")

	hasher := prepared(t, custody, record)

	_, ok := hasher.Hash(kindOne, secretOf)
	assert.True(t, ok)
	id := string(record.files["graph-key-scope"])
	_, err := keycustody.ParseKeyID(id)
	assert.NoError(t, err, "the next start made a scope of its own")
}

func TestAKeyThatIsDamagedIsNotUsedAndNothingIsMadeInItsPlace(t *testing.T) {
	custody, record := newCustody(), newRecord()
	id := keycustody.NewKeyID()
	record.files["graph-key-scope"] = []byte(id)
	custody.lock(keycustody.ErrDamaged)
	hasher := keyhash.New(custody, record)

	assert.False(t, hasher.Prepare(t.Context()))
	assert.Zero(t, custody.created, "a key that cannot be trusted is not replaced behind the person's back")
}

func TestHashAndPrepareAreSafeToCallTogether(t *testing.T) {
	hasher := keyhash.New(newCustody(), newRecord())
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
}
