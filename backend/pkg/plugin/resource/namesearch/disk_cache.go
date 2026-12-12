package namesearch

import (
	"sync"
	"unsafe"
)

// MaxDiskRowCacheBytes caps the optional decoded-row cache independently of disk coverage.
const MaxDiskRowCacheBytes = 32 << 20

type diskCacheEntry struct {
	prev, next *diskCacheEntry
	row        DiskRow
	bytes      int64
}

// Charge a conservative map and allocation allowance per retained row, in
// addition to the entry and all owned string bytes.
const diskCacheEntryBytes = int64(unsafe.Sizeof(diskCacheEntry{})) + 64 //nolint:exhaustruct // Only the type sizes are used.

type diskRowCache struct {
	mu             sync.Mutex
	entries        map[uint64]*diskCacheEntry
	newest, oldest *diskCacheEntry
	bytes, limit   int64
}

func (c *diskRowCache) get(revision uint64) (DiskRow, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[revision]; e != nil {
		c.touch(e)
		return e.row, true
	}
	var empty DiskRow
	return empty, false
}

func (c *diskRowCache) put(row *DiskRow) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.limit == 0 {
		return
	}
	if e := c.entries[row.Revision]; e != nil {
		c.touch(e)
		return
	}
	d := &row.Document
	bytes := diskCacheEntryBytes + int64(len(row.Identity)+len(row.Incarnation)+
		len(d.ID)+len(d.StableKey)+len(d.Name)+len(d.Plugin)+len(d.Connection)+len(d.Kind)+len(d.Namespace)+
		len(d.Aliases.Plugin)+len(d.Aliases.Connection)+len(d.Aliases.Kind)+len(d.Aliases.Namespace)+len(d.NavigationKind))
	if bytes > c.limit {
		return
	}
	var e *diskCacheEntry
	for c.bytes > c.limit-bytes {
		e = c.oldest
		c.unlink(e)
		delete(c.entries, e.row.Revision)
		c.bytes -= e.bytes
	}
	if e == nil {
		e = new(diskCacheEntry)
	}
	if c.entries == nil {
		c.entries = make(map[uint64]*diskCacheEntry)
	}
	e.row, e.bytes = *row, bytes
	c.push(e)
	c.entries[row.Revision] = e
	c.bytes += bytes
}

func (c *diskRowCache) touch(e *diskCacheEntry) {
	if c.newest != e {
		c.unlink(e)
		c.push(e)
	}
}

func (c *diskRowCache) push(e *diskCacheEntry) {
	e.prev, e.next = nil, c.newest
	if c.newest != nil {
		c.newest.prev = e
	} else {
		c.oldest = e
	}
	c.newest = e
}

func (c *diskRowCache) unlink(e *diskCacheEntry) {
	if e.prev == nil {
		c.newest = e.next
	} else {
		e.prev.next = e.next
	}
	if e.next == nil {
		c.oldest = e.prev
	} else {
		e.next.prev = e.prev
	}
}

func (c *diskRowCache) setLimit(limit int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	limit = min(MaxDiskRowCacheBytes, max(0, limit))
	if limit < c.limit {
		c.clearLocked()
	}
	c.limit = limit
}

func (c *diskRowCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clearLocked()
}

func (c *diskRowCache) clearLocked() {
	c.entries, c.newest, c.oldest, c.bytes = nil, nil, nil, 0
}
