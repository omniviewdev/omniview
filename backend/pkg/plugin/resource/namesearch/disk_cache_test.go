package namesearch

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDiskRowCacheEvictsLeastRecentlyUsed(t *testing.T) {
	var cache diskRowCache
	cache.setLimit(2 * (diskCacheEntryBytes + int64(len("alpha"))))
	cache.put(&DiskRow{Revision: 1, Document: Document{Name: "alpha"}})
	cache.put(&DiskRow{Revision: 2, Document: Document{Name: "bravo"}})
	row, ok := cache.get(1)
	require.True(t, ok)
	require.Equal(t, "alpha", row.Document.Name)

	cache.put(&DiskRow{Revision: 3, Document: Document{Name: "gamma"}})
	_, ok = cache.get(2)
	require.False(t, ok)
	_, ok = cache.get(1)
	require.True(t, ok)
	row, ok = cache.get(3)
	require.True(t, ok)
	require.Equal(t, "gamma", row.Document.Name)

	cache.setLimit(0)
	cache.put(&DiskRow{Revision: 4, Document: Document{Name: "delta"}})
	_, ok = cache.get(3)
	require.False(t, ok)
	_, ok = cache.get(4)
	require.False(t, ok)
}
