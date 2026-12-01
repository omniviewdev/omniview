package credentialstore

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// generationOnDisk is the generation of the store file, as someone who reads the file sees it.
func generationOnDisk(t *testing.T, f *fixture) uint64 {
	t.Helper()
	return f.image().header.generation
}

func TestAStoreThatWasEmptySeesTheFileAnotherStoreMadeWhateverItDoesFirst(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	writer, reader, eraser, deleter := f.store, f.open(nil), f.open(nil), f.open(nil)
	for _, store := range []*Store{reader, eraser, deleter} {
		require.Equal(t, Empty, store.State())
	}
	require.NoError(t, writer.Put(ctx, record("r1", "alpha", KindCredential, "one")))
	require.NoError(t, writer.Put(ctx, record("r2", "beta", KindCredential, "two")))
	require.NoError(t, writer.Put(ctx, record("r3", "gamma", KindCredential, "three")))
	require.Equal(t, uint64(3), generationOnDisk(t, f))

	got, err := reader.Get(ctx, "r1")
	require.NoError(t, err, "a store that was Empty reads the file that was made after it opened")
	got.Wipe()
	assert.Equal(t, Ready, reader.State())

	require.NoError(t, eraser.EraseOwner(ctx, "alpha"), "its first operation can be an erase")
	assert.Equal(t, uint64(4), generationOnDisk(t, f), "which committed: it did not skip the file")
	require.NoError(t, deleter.Delete(ctx, "r2"), "or a delete")
	assert.Equal(t, uint64(5), generationOnDisk(t, f))

	assert.Equal(t, map[string]string{"r3": held("gamma", KindCredential, "three")}, contents(t, writer),
		"the store that made the file sees both changes")
}

func TestAStoreNeverCommitsFromAnImageThatAnotherStoreMadeStale(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.put(record("r1", "alpha", KindCredential, "one"), record("r2", "beta", KindCredential, "two"))
	stale := f.open(nil)
	require.Equal(t, Ready, stale.State())
	require.NoError(t, f.store.Delete(ctx, "r1"))
	require.NoError(t, f.store.EraseOwner(ctx, "beta"))
	generation := generationOnDisk(t, f)

	require.NoError(t, stale.Put(ctx, record("r3", "gamma", KindCredential, "three")))

	assert.Equal(t, generation+1, generationOnDisk(t, f), "the commit is the generation on disk plus one")
	assert.Equal(t, map[string]string{"r3": held("gamma", KindCredential, "three")}, contents(t, f.store),
		"and the records that were removed are not put back")
}

func TestTwoStoresOnOneRootInterleavingLoseNoUpdateAndTheGenerationOnlyGrows(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	stores := []*Store{f.store, f.open(nil)}
	const rounds = 6
	owner := func(h int) string { return fmt.Sprintf("owner%d", h) }
	generation := uint64(0)

	for round := range rounds {
		var wg sync.WaitGroup
		start := make(chan struct{})
		for h, store := range stores {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				keep, temp := fmt.Sprintf("keep-%d-%d", h, round), fmt.Sprintf("temp-%d-%d", h, round)
				assert.NoError(t, store.Put(ctx, record(keep, owner(h), KindCredential, "k"+keep)))
				assert.NoError(t, store.Put(ctx, record(temp, owner(h), KindCredential, "t"+temp)))
				if round > 0 {
					assert.NoError(t, store.Delete(ctx, fmt.Sprintf("temp-%d-%d", h, round-1)))
				}
				_, err := store.List(ctx, "", "")
				assert.NoError(t, err)
			}()
		}
		close(start)
		wg.Wait()

		now := generationOnDisk(t, f)
		require.Greater(t, now, generation, "the generation only grows")
		generation = now
	}

	want := map[string]string{}
	for h := range stores {
		for round := range rounds {
			keep := fmt.Sprintf("keep-%d-%d", h, round)
			want[keep] = held(owner(h), KindCredential, "k"+keep)
		}
		last := fmt.Sprintf("temp-%d-%d", h, rounds-1)
		want[last] = held(owner(h), KindCredential, "t"+last)
	}
	for _, store := range stores {
		assert.Equal(t, want, contents(t, store), "every store holds exactly the union of the records that survive")
	}
	// Every change is a commit, and the first one made the file: no update was lost, none was counted twice.
	commits := 2 * (3*rounds - 1)
	assert.Equal(t, uint64(commits), generationOnDisk(t, f))
}
