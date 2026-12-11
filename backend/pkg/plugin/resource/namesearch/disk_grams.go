package namesearch

import (
	"bytes"
	"encoding/binary"
	"math/bits"

	bolt "go.etcd.io/bbolt"
)

const (
	diskGramBlockShift    = 6
	diskBitmapRareRows    = 64
	diskBitmapProbeBlocks = 16
)

func diskCompactPosting(group string) bool {
	if group == "" {
		return false
	}
	kind := group[0]
	return kind == diskTermPrefixGroup || kind == diskFacetGroup || kind >= diskGramGroup && kind < diskGramGroup+diskGramWidths
}

func diskGramBlockKey(dst []byte, group string, rowBlock uint64) []byte {
	return binary.BigEndian.AppendUint64(append(dst, group...), rowBlock)
}

type diskBitmapProbe struct {
	group string
	block uint64
	mask  uint64
	valid bool
}

type diskBitmapFilter struct {
	include, exclude []diskBitmapProbe
}

func (s *diskRanker) walkBitmapBlocks(posts *bolt.Bucket, group string, visit func(block, mask uint64) bool) {
	cursor := posts.Cursor()
	prefix := []byte(group)
	if !s.step() {
		return
	}
	for key, value := cursor.Seek(prefix); bytes.HasPrefix(key, prefix); key, value = cursor.Next() {
		if len(key) != len(prefix)+diskRowKeyBytes || len(value) != diskRowKeyBytes {
			s.err, s.stopped = errDiskSchema, true
			return
		}
		block, mask := binary.BigEndian.Uint64(key[len(prefix):]), diskCompactMask(value)
		if !visit(block, mask) || !s.step() {
			return
		}
	}
}

// Find a bounded sparse posting, or prove every posting exists without
// walking a wide one. The first dense bitmap usually settles the choice.
func (s *diskRanker) bitmapAnchor(posts *bolt.Bucket, probes []diskBitmapProbe) (int, bool) {
	anchor, best := -1, diskBitmapRareRows+1
	for i, probe := range probes {
		rows, blocks := 0, 0
		s.walkBitmapBlocks(posts, probe.group, func(_ uint64, mask uint64) bool {
			rows += bits.OnesCount64(mask)
			blocks++
			return rows < best && blocks < diskBitmapProbeBlocks
		})
		if s.stopped || rows == 0 {
			return -1, false
		}
		if rows < best && blocks < diskBitmapProbeBlocks {
			anchor, best = i, rows
		}
	}
	return anchor, true
}

func (s *diskRanker) bitmapContains(posts *bolt.Bucket, probe *diskBitmapProbe, row uint64) bool {
	block := row >> diskGramBlockShift
	if !probe.valid || block != probe.block {
		if !s.step() {
			return false
		}
		var scratch [diskCompactScratch]byte
		value := posts.Get(diskGramBlockKey(scratch[:0], probe.group, block))
		if value != nil && len(value) != diskRowKeyBytes {
			s.err, s.stopped = errDiskSchema, true
			return false
		}
		probe.block, probe.mask, probe.valid = block, diskCompactMask(value), true
	}
	return probe.mask&diskCompactSlot(row) != 0
}

func (s *diskRanker) matchBitmaps(posts *bolt.Bucket, filter diskBitmapFilter, row uint64) bool {
	for i := range filter.include {
		if !s.bitmapContains(posts, &filter.include[i], row) {
			return false
		}
	}
	for i := range filter.exclude {
		if s.bitmapContains(posts, &filter.exclude[i], row) || s.stopped {
			return false
		}
	}
	return true
}

// A sparse posting bounds the entire candidate set even without rank order.
// The canonical scorer still verifies text, hard filters, and authorization.
func (s *diskRanker) visitRareBitmap(lane *diskLane, filter diskBitmapFilter, anchor int) {
	probe := &filter.include[anchor]
	s.walkBitmapBlocks(lane.posts, probe.group, func(block, mask uint64) bool {
		probe.block, probe.mask, probe.valid = block, mask, true
		for mask != 0 {
			row := block<<diskGramBlockShift | uint64(firstSlotOffset(mask))
			if s.matchBitmaps(lane.posts, filter, row) {
				s.score(lane, row)
			}
			if s.stopped {
				return false
			}
			mask &= mask - 1
		}
		return true
	})
}
