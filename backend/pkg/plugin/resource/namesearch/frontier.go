package namesearch

import (
	"slices"
	"sort"
)

// Rank broad sources without sorting their documents at query time. Small
// sources are cheaper to walk directly, especially when their slots are sparse.
const rankedAt = 1024

// Each bitmap word shares a single mutable ordering of its slots across all
// postings. The order stores offsets, not copies of rank keys or documents.
type rankBlock struct {
	order [blockSlots]uint8
	count int
}

func (i *Index) addRank(slot uint32) {
	block := slot >> blockShift
	if int(block) == len(i.ranks) {
		var empty rankBlock
		i.ranks = append(i.ranks, empty)
	}
	b := &i.ranks[block]
	base := slot &^ blockSlotMask
	e := &i.entries[slot]
	at := sort.Search(b.count, func(n int) bool {
		return compareEntries(e, &i.entries[base|uint32(b.order[n])]) < 0
	})
	copy(b.order[at+1:b.count+1], b.order[at:b.count])
	b.order[at] = uint8(slot & blockSlotMask)
	b.count++
}

func (i *Index) removeRank(slot uint32) {
	b := &i.ranks[slot>>blockShift]
	at := slices.Index(b.order[:b.count], uint8(slot&blockSlotMask))
	copy(b.order[at:b.count-1], b.order[at+1:b.count])
	b.count--
}

func (b *rankBlock) first(mask uint64) uint32 {
	if mask&(mask-1) == 0 {
		return firstSlotOffset(mask)
	}
	// A nonempty posting mask contains only live slots in this block.
	for at := 0; ; at++ {
		offset := b.order[at]
		if mask&(uint64(1)<<offset) != 0 {
			return uint32(offset)
		}
	}
}

type rankCursor struct {
	mask     uint64
	slot     uint32
	affinity uint8
}

// cursor finds the best remaining static rank among candidates with the most
// context matches in a block. Each preferred facet contributes at most once.
func (r *retrieval) cursor(block uint32, mask uint64) rankCursor {
	var atLeast [fieldCount + 1]uint64
	atLeast[0] = mask
	var count uint8
	for _, preferred := range r.preferred {
		if m := preferred.blockMask(block) & mask; m != 0 {
			count++
			for n := count; n > 0; n-- {
				atLeast[n] |= atLeast[n-1] & m
			}
		}
	}
	for atLeast[count] == 0 {
		count--
	}
	return rankCursor{
		mask:     mask,
		slot:     block<<blockShift | r.index.ranks[block].first(atLeast[count]),
		affinity: count,
	}
}

func (r *retrieval) better(a, b rankCursor) bool {
	if a.affinity != b.affinity {
		return a.affinity > b.affinity
	}
	return compareEntries(&r.index.entries[a.slot], &r.index.entries[b.slot]) < 0
}

// Earlier tiers are already covered. Assuming this candidate matches the
// current tier gives an upper bound on what it can still add to the heap.
func (r *retrieval) competitive(c rankCursor) bool {
	return len(r.out.hits) < r.out.limit ||
		Compare(r.index.entries[c.slot].hit(r.tier, int(c.affinity)), r.out.hits[0]) < 0
}

func (r *retrieval) siftDown(at int) {
	a := r.frontier[at]
	for child := heapBranching*at + 1; child < len(r.frontier); child = heapBranching*at + 1 {
		if right := child + 1; right < len(r.frontier) && r.better(r.frontier[right], r.frontier[child]) {
			child = right
		}
		if !r.better(r.frontier[child], a) {
			break
		}
		r.frontier[at] = r.frontier[child]
		at = child
	}
	r.frontier[at] = a
}

func (r *retrieval) visitRanked(driver, anchor *posting, implied bool, match postingMatch) bool {
	for words := driver.words; len(words) != 0; {
		left := maxPostingVisits - r.steps
		if left == 0 {
			r.stopped = true
			return false
		}
		// Reserve up to half the remaining visits for scoring if the source
		// cannot fit in one batch. Use spare visits to probe more blocks.
		reserve := min(maxCandidates-r.out.examined, left>>1)
		batch := min(len(words), left-reserve)
		r.frontier = slices.Grow(r.frontier[:0], batch)
		for _, w := range words[:batch] {
			if !r.step() {
				return false
			}
			mask := r.rankMask(w, driver, anchor, implied, match)
			if mask == 0 {
				continue
			}
			if candidate := r.cursor(w.index, mask); r.competitive(candidate) {
				r.frontier = append(r.frontier, candidate)
			}
		}
		if !r.drainFrontier(implied) {
			return false
		}
		words = words[batch:]
	}
	return true
}

func (r *retrieval) rankMask(w word, driver, anchor *posting, implied bool, match postingMatch) uint64 {
	mask := match.restrict(w.index, w.mask)
	if anchor != driver {
		mask &= anchor.blockMask(w.index)
	}
	for _, f := range r.filterLists[:len(r.plan.filters)] {
		if mask == 0 {
			return 0
		}
		if f != driver {
			mask &= f.blockMask(w.index)
		}
	}
	if implied && mask != 0 {
		var facetMask uint64
		for _, f := range r.implied {
			facetMask |= f.blockMask(w.index)
		}
		mask &= facetMask
	}
	return mask
}

// Each block contributes its best remaining candidate. The heap root bounds
// every other candidate in this batch, not the blocks still to be probed.
func (r *retrieval) drainFrontier(implied bool) bool {
	for at := len(r.frontier)/heapBranching - 1; at >= 0; at-- {
		if at&(cancelCheckEvery-1) == 0 && r.ctx.Err() != nil {
			r.stopped = true
			return false
		}
		r.siftDown(at)
	}
	for len(r.frontier) != 0 && r.competitive(r.frontier[0]) {
		c := r.frontier[0]
		if !r.step() || !r.score(c.slot, implied) {
			return false
		}
		c.mask &^= uint64(1) << (c.slot & blockSlotMask)
		if c.mask != 0 {
			r.frontier[0] = r.cursor(c.slot>>blockShift, c.mask)
		} else {
			last := len(r.frontier) - 1
			r.frontier[0] = r.frontier[last]
			r.frontier = r.frontier[:last]
		}
		if len(r.frontier) != 0 {
			r.siftDown(0)
		}
	}
	return true
}
