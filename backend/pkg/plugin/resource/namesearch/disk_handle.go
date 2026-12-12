package namesearch

import (
	"bytes"
	"encoding/binary"
	"errors"
	"sort"

	"github.com/google/uuid"
	bolt "go.etcd.io/bbolt"
)

const (
	diskHandleBytes      = len(uuid.UUID{})
	diskHandleEntryBytes = diskHandleBytes + diskLocationBytes
	diskHandleChunkRows  = 16
	diskHandleChunkBytes = diskHandleChunkRows * diskHandleEntryBytes
	diskHandleSplitParts = 2
	diskHandleSplitAt    = (diskHandleChunkRows / diskHandleSplitParts) * diskHandleEntryBytes
	diskHandleLastFence  = "\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff"
)

var errDiskHandleCollision = errors.New("duplicate search handle")

// The global directory stores sorted (UUID, partition, row) entries in bounded
// chunks. Each bbolt key is an inclusive upper fence, so Seek finds the only
// possible chunk. An existing fence need not move when a handle is removed.
// Packing limits the number of inodes bbolt decodes for scattered writes.
type diskHandleChunk struct {
	fence, data []byte
	offset      int
	match       bool
}

func seekDiskHandle(c *bolt.Cursor, id uuid.UUID) (diskHandleChunk, error) {
	var empty diskHandleChunk
	fence, data := c.Seek(id[:])
	if fence == nil {
		return empty, nil
	}
	if len(data) == 0 || len(data) > diskHandleChunkBytes || len(data)%diskHandleEntryBytes != 0 {
		return empty, errDiskSchema
	}
	offset := sort.Search(len(data)/diskHandleEntryBytes, func(i int) bool {
		at := i * diskHandleEntryBytes
		return bytes.Compare(data[at:at+diskHandleBytes], id[:]) >= 0
	}) * diskHandleEntryBytes
	match := offset < len(data) && bytes.Equal(data[offset:offset+diskHandleBytes], id[:])
	return diskHandleChunk{fence: fence, data: data, offset: offset, match: match}, nil
}

func diskHandleLocation(b *bolt.Bucket, id uuid.UUID) (uint64, uint64, bool, error) {
	chunk, err := seekDiskHandle(b.Cursor(), id)
	if err != nil || !chunk.match {
		return 0, 0, false, err
	}
	loc := chunk.data[chunk.offset+diskHandleBytes:]
	return binary.BigEndian.Uint64(loc), binary.BigEndian.Uint64(loc[diskRowKeyBytes:]), true, nil
}

func putDiskHandle(b *bolt.Bucket, id uuid.UUID, partition, row uint64) error {
	chunk, err := seekDiskHandle(b.Cursor(), id)
	if err != nil {
		return err
	}
	if chunk.match {
		return errDiskHandleCollision
	}
	fence := chunk.fence
	if fence == nil {
		fence = []byte(diskHandleLastFence)
	}
	data := make([]byte, len(chunk.data)+diskHandleEntryBytes)
	start := chunk.offset
	copy(data, chunk.data[:start])
	copy(data[start:], id[:])
	loc := data[start+diskHandleBytes:]
	binary.BigEndian.PutUint64(loc, partition)
	binary.BigEndian.PutUint64(loc[diskRowKeyBytes:], row)
	copy(data[start+diskHandleEntryBytes:], chunk.data[start:])
	if len(data) > diskHandleChunkBytes {
		mid := diskHandleSplitAt
		leftFence := data[mid-diskHandleEntryBytes : mid-diskLocationBytes]
		if putErr := b.Put(leftFence, data[:mid]); putErr != nil {
			return putErr
		}
		data = data[mid:]
	}
	return b.Put(fence, data)
}

func deleteDiskHandle(b *bolt.Bucket, id uuid.UUID) error {
	c := b.Cursor()
	chunk, err := seekDiskHandle(c, id)
	if err != nil {
		return err
	}
	if !chunk.match {
		return errDiskSchema
	}
	if len(chunk.data) == diskHandleEntryBytes {
		return c.Delete()
	}
	data := make([]byte, len(chunk.data)-diskHandleEntryBytes)
	copy(data, chunk.data[:chunk.offset])
	copy(data[chunk.offset:], chunk.data[chunk.offset+diskHandleEntryBytes:])
	return b.Put(chunk.fence, data)
}

func parseDiskHandle(handle string) (uuid.UUID, bool) {
	const uuidTextLength = 36
	if len(handle) != uuidTextLength {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(handle)
	return id, err == nil && id.String() == handle
}
