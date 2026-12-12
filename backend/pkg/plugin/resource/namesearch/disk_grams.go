package namesearch

import (
	"bytes"

	bolt "go.etcd.io/bbolt"
)

const (
	diskBitmapRareRows    = 64
	diskBitmapProbeBlocks = 16
)

func diskCompactPosting(group string) bool {
	return group != "" && diskCompactKind(group[0])
}

func diskCompactKind(kind byte) bool {
	return kind == diskTermPrefixGroup || kind == diskFacetGroup || kind >= diskGramGroup && kind < diskGramGroup+diskGramWidths
}

type diskBitmapProbe struct {
	group string
	block uint64
	value diskCompactValue
	valid bool
}

type diskBitmapFilter struct {
	include, exclude []diskBitmapProbe
}

func (s *diskRanker) walkBitmapBlocks(posts *bolt.Bucket, group string, visit func(block uint64, value diskCompactValue) bool) {
	cursor := posts.Cursor()
	prefix := []byte(group)
	if !s.step() {
		return
	}
	for key, value := cursor.Seek(prefix); bytes.HasPrefix(key, prefix); key, value = cursor.Next() {
		block, ok := readDiskCompactBlock(key[len(prefix):])
		bitmap := diskCompactValue(value)
		if !ok || !bitmap.valid() {
			s.err, s.stopped = errDiskSchema, true
			return
		}
		if !visit(block, bitmap) || !s.step() {
			return
		}
	}
}

// Find a bounded sparse posting, or prove every posting exists without
// walking a wide one. The first dense bitmap usually settles the choice.
func (s *diskRanker) bitmapAnchor(posts *bolt.Bucket, probes []diskBitmapProbe) (int, int, bool) {
	anchor, best := -1, diskBitmapRareRows+1
	for i, probe := range probes {
		rows, blocks := 0, 0
		s.walkBitmapBlocks(posts, probe.group, func(_ uint64, value diskCompactValue) bool {
			rows += value.count()
			blocks++
			return rows < best && blocks < diskBitmapProbeBlocks
		})
		if s.stopped || rows == 0 {
			return -1, 0, false
		}
		if rows < best && blocks < diskBitmapProbeBlocks {
			anchor, best = i, rows
		}
	}
	return anchor, best, true
}

func (s *diskRanker) bitmapContains(posts *bolt.Bucket, probe *diskBitmapProbe, row uint64) bool {
	block := row >> diskCompactBlockShift
	if !probe.valid || block != probe.block {
		if !s.step() {
			return false
		}
		var scratch [diskCompactScratch]byte
		key := appendDiskCompactBlock(append(scratch[:0], probe.group...), block)
		value := diskCompactValue(posts.Get(key))
		if !value.valid() {
			s.err, s.stopped = errDiskSchema, true
			return false
		}
		probe.block, probe.value, probe.valid = block, value, true
	}
	return probe.value.contains(row)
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
	s.walkBitmapBlocks(lane.posts, probe.group, func(block uint64, value diskCompactValue) bool {
		probe.block, probe.value, probe.valid = block, value, true
		return value.visitSlots(func(slot uint64) bool {
			row := block<<diskCompactBlockShift | slot
			if s.matchBitmaps(lane.posts, filter, row) {
				s.score(lane, row)
			}
			return !s.stopped
		})
	})
}
