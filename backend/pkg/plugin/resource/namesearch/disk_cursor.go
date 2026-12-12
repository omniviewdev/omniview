package namesearch

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strings"
	"unicode/utf8"

	bolt "go.etcd.io/bbolt"
)

const (
	diskRankLengthBytes = 2
	diskMaxGroups       = maxTerms + diskGramAnchors + 3*int(fieldCount) + 3
)

type diskLiteral struct {
	name  string
	exact bool
}

func intersectDiskLiteral(a, b diskLiteral) (diskLiteral, bool) {
	switch {
	case a.name == "":
		return b, true
	case b.name == "":
		return a, true
	case a.exact:
		return a, a.name == b.name || !b.exact && strings.HasPrefix(a.name, b.name)
	case b.exact:
		return b, strings.HasPrefix(b.name, a.name)
	case strings.HasPrefix(a.name, b.name):
		return a, true
	default:
		return b, strings.HasPrefix(b.name, a.name)
	}
}

// Every posting is sorted by name length, then folded name and stable key.
// Seek over the unmatched part of each length rather than walking its rows.
// Applying this range to any posting avoids a separate name-prefix index.
type diskRange struct {
	prefix []byte
	length uint16
	exact  bool
}

func makeDiskRange(literal diskLiteral) diskRange {
	if literal.name == "" {
		var empty diskRange
		return empty
	}
	length := diskLength(utf8.RuneCountInString(literal.name))
	prefix := appendDiskText(binary.BigEndian.AppendUint16(nil, length), literal.name[:min(len(literal.name), diskRankNameBytes)])
	if literal.exact && len(literal.name) <= diskRankNameBytes {
		prefix = append(prefix, 0, 0)
	}
	return diskRange{prefix: prefix, length: length, exact: literal.exact}
}

func (r *diskRange) start() []byte {
	if r.prefix == nil {
		return []byte{}
	}
	binary.BigEndian.PutUint16(r.prefix, r.length)
	return r.prefix
}

func (r *diskRange) advance(s *diskRanker, lane *diskLane, c *diskStream, after []byte) []byte {
	switch {
	case after == nil:
		c.next(s)
	case bytes.Compare(after, r.prefix) > 0:
		c.seek(s, after)
	default:
		c.seek(s, r.prefix)
	}
	if r.prefix == nil {
		return c.rank
	}
	for c.rank != nil && s.competitive(lane, c.rank) {
		length := binary.BigEndian.Uint16(c.rank)
		if r.exact && length != r.length {
			return nil
		}
		name := r.prefix[diskRankLengthBytes:]
		actual := c.rank[diskRankLengthBytes:]
		if bytes.HasPrefix(actual, name) {
			return c.rank
		}
		switch {
		case bytes.Compare(actual, name) < 0:
			binary.BigEndian.PutUint16(r.prefix, length)
			c.seek(s, r.prefix)
		case r.exact:
			return nil
		default:
			var suffix [diskRankLengthBytes]byte
			binary.BigEndian.PutUint16(suffix[:], length+1)
			c.seek(s, suffix[:])
		}
	}
	return nil
}

type diskStream struct {
	group string
	key   []byte
	c     *bolt.Cursor
	rank  []byte
}

func (c *diskStream) atLeast(s *diskRanker, posts *bolt.Bucket, rank []byte) []byte {
	if c.c == nil {
		c.c = posts.Cursor()
		c.seek(s, rank)
	} else if c.rank != nil && bytes.Compare(c.rank, rank) < 0 {
		c.seek(s, rank)
	}
	return c.rank
}

func (c *diskStream) seek(s *diskRanker, rank []byte) {
	if !s.step() {
		c.rank = nil
		return
	}
	if c.key == nil {
		c.key = append(make([]byte, 0, len(c.group)+len(rank)), c.group...)
	}
	c.key = append(c.key[:len(c.group)], rank...)
	key, _ := c.c.Seek(c.key)
	c.read(s, key)
}

func (c *diskStream) next(s *diskRanker) {
	if !s.step() {
		c.rank = nil
		return
	}
	key, _ := c.c.Next()
	c.read(s, key)
}

func (c *diskStream) read(s *diskRanker, key []byte) {
	c.rank = nil
	if !bytes.HasPrefix(key, []byte(c.group)) {
		return
	}
	rank := key[len(c.group):]
	if len(rank) < diskRowKeyBytes+diskRankLengthBytes+4 || binary.BigEndian.Uint16(rank) > maxNameBytes {
		s.err, s.stopped = errDiskSchema, true
		return
	}
	c.rank = rank
}

func (s *diskRanker) hasGroup(posts *bolt.Bucket, group string) bool {
	if !s.step() {
		return false
	}
	key, _ := posts.Cursor().Seek([]byte(group))
	return bytes.HasPrefix(key, []byte(group))
}

func (s *diskRanker) hasGroups(posts *bolt.Bucket, groups []string) bool {
	for _, group := range groups {
		if !s.hasGroup(posts, group) {
			return false
		}
	}
	return true
}

func appendDiskGroup(dst []string, group string) []string {
	if group != "" && !slices.Contains(dst, group) {
		return append(dst, group)
	}
	return dst
}

func (s *diskRanker) visit(lane *diskLane, groups []string, literal diskLiteral, implied string) {
	literal, possible := intersectDiskLiteral(literal, s.exactName)
	if !possible || s.stopped {
		return
	}
	var required [diskMaxGroups]string
	need := s.requiredGroups(required[:0], groups, lane, implied)
	var included [diskMaxGroups]diskBitmapProbe
	var excluded [fieldCount + 1]diskBitmapProbe
	bitmaps := diskBitmapFilter{include: included[:0], exclude: excluded[:0]}
	var exclude [fieldCount + 1]diskStream
	need, bitmaps, possible = splitDiskPostings(need, lane, bitmaps, exclude[:])
	if !possible {
		return
	}
	bounds := makeDiskRange(literal)
	if len(need) == 0 {
		need = append(need, diskAllGroup)
	}
	at, ranked := s.chooseDiskDriver(lane, need, &bounds, bitmaps)
	if !ranked {
		return
	}
	need[0], need[at] = need[at], need[0]
	var watchers [diskMaxGroups]diskStream
	for i, group := range need[1:] {
		watchers[i].group = group
	}
	var driver diskStream
	driver.group, driver.c = need[0], lane.posts.Cursor()
	s.seekMatches(lane, &driver, &bounds, watchers[:len(need)-1], exclude[:], bitmaps)
}

func (s *diskRanker) chooseDiskDriver(lane *diskLane, need []string, bounds *diskRange, bitmaps diskBitmapFilter) (int, bool) {
	if len(bitmaps.include) == 0 {
		return 0, true
	}
	bitmap, rows, present := s.bitmapAnchor(lane.posts, bitmaps.include)
	if !present || bitmap < 0 {
		return 0, present
	}
	anchor := -1
	// Without a name bound, the synthetic all-rows posting cannot beat a bitmap.
	if need[0] != diskAllGroup || bounds.prefix != nil {
		anchor, present = s.rankedAnchor(lane, need, bounds, rows)
		if !present {
			return 0, false
		}
	}
	if anchor < 0 {
		s.visitRareBitmap(lane, bitmaps, bitmap)
		return 0, false
	}
	return anchor, true
}

// A missing required posting rules out the entire stage. Count only enough
// competitive ranks to tell whether driving from a ranked posting is cheaper.
func (s *diskRanker) rankedAnchor(lane *diskLane, need []string, bounds *diskRange, best int) (int, bool) {
	anchor := -1
	var stream diskStream
	for i, group := range need {
		stream.group, stream.c = group, lane.posts.Cursor()
		if stream.key != nil {
			stream.key = append(stream.key[:0], group...)
		}
		count := 0
		for rank := bounds.advance(s, lane, &stream, bounds.start()); rank != nil && s.competitive(lane, rank); {
			count++
			if count == best {
				break
			}
			rank = bounds.advance(s, lane, &stream, nil)
		}
		if s.stopped || count == 0 {
			return -1, false
		}
		if count < best {
			anchor, best = i, count
		}
	}
	return anchor, true
}

func (s *diskRanker) requiredGroups(dst, groups []string, lane *diskLane, implied string) []string {
	for _, group := range groups {
		dst = appendDiskGroup(dst, group)
	}
	dst = appendDiskGroup(dst, implied)
	for _, group := range s.filters {
		dst = appendDiskGroup(dst, group)
	}
	for _, group := range lane.need {
		dst = appendDiskGroup(dst, group)
	}
	return dst
}

func appendDiskBitmap(dst []diskBitmapProbe, group string) []diskBitmapProbe {
	var probe diskBitmapProbe
	probe.group = group
	return append(dst, probe)
}

func splitDiskPostings(need []string, lane *diskLane, bitmaps diskBitmapFilter, exclude []diskStream) ([]string, diskBitmapFilter, bool) {
	for i, group := range lane.avoid {
		if group != "" && slices.Contains(need, group) {
			return nil, bitmaps, false
		}
		if diskCompactPosting(group) {
			bitmaps.exclude = appendDiskBitmap(bitmaps.exclude, group)
		} else {
			exclude[i].group = group
		}
	}
	ranked := need[:0]
	for _, group := range need {
		if diskCompactPosting(group) {
			bitmaps.include = appendDiskBitmap(bitmaps.include, group)
		} else {
			ranked = append(ranked, group)
		}
	}
	return ranked, bitmaps, true
}

// Intersect sorted postings by seeking to the first possible common rank.
// Cursors retain no candidate collection.
func (s *diskRanker) seekMatches(lane *diskLane, driver *diskStream, bounds *diskRange, watchers, exclude []diskStream, bitmaps diskBitmapFilter) {
	for rank := bounds.advance(s, lane, driver, bounds.start()); rank != nil && s.competitive(lane, rank); {
		target := s.joinTarget(lane.posts, watchers, rank)
		if target == nil {
			return
		}
		if !bytes.Equal(target, rank) {
			rank = bounds.advance(s, lane, driver, target)
			continue
		}
		if !s.excluded(lane.posts, exclude, rank) {
			row := binary.BigEndian.Uint64(rank[len(rank)-diskRowKeyBytes:])
			if s.matchBitmaps(lane.posts, bitmaps, row) {
				s.score(lane, row)
			}
		}
		rank = bounds.advance(s, lane, driver, nil)
	}
}

func (s *diskRanker) joinTarget(posts *bolt.Bucket, watchers []diskStream, rank []byte) []byte {
	for i := range watchers {
		target := watchers[i].atLeast(s, posts, rank)
		if !bytes.Equal(target, rank) {
			return target
		}
	}
	return rank
}

func (s *diskRanker) excluded(posts *bolt.Bucket, watchers []diskStream, rank []byte) bool {
	for i := range watchers {
		watch := &watchers[i]
		if watch.group != "" && (bytes.Equal(watch.atLeast(s, posts, rank), rank) || s.stopped) {
			return true
		}
	}
	return false
}

// Short prefixes use direct membership. For a longer selective prefix,
// seek exact completions to avoid decoding rows that merely share its grams.
// A wide expansion instead intersects a short prefix with sampled grams.
func (s *diskRanker) visitTokenPrefix(lane *diskLane, groups []string, termAt int, term, implied string) {
	var exact [16][]byte
	var literal diskLiteral
	prefix := appendDiskText([]byte{diskTermGroup}, term)
	seek, count := prefix, 0
	cursor := lane.posts.Cursor()
	for s.step() {
		key, _ := cursor.Seek(seek)
		if !bytes.HasPrefix(key, prefix) {
			break
		}
		end := diskPostingGroupLen(key)
		if end <= len(prefix) {
			s.err, s.stopped = errDiskSchema, true
			return
		}
		if count == len(exact) {
			s.visit(lane, groups, literal, implied)
			return
		}
		exact[count] = key[:end]
		count++
		// Seek after this complete term and its entire ranked posting.
		seek = append(seek[:0], key[:end]...)
		seek[end-1]++
	}
	var keys [maxTerms]string
	copy(keys[1:], groups[:termAt])
	for _, key := range exact[:count] {
		if s.stopped {
			return
		}
		keys[0] = string(key)
		s.visit(lane, keys[:termAt+1], literal, implied)
	}
}
