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
	order       [blockSlots]uint8
	count       uint8
	withSignals uint8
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
	at := sort.Search(int(b.count), func(n int) bool {
		return compareEntries(e, &i.entries[base|uint32(b.order[n])], BaselineProfile) < 0
	})
	copy(b.order[at+1:b.count+1], b.order[at:b.count])
	b.order[at] = uint8(slot & blockSlotMask)
	b.count++
	if e.signals != (Signals{Usage: 0, UpdatedAt: 0}) {
		b.withSignals++
	}
}

func (i *Index) removeRank(slot uint32) {
	b := &i.ranks[slot>>blockShift]
	at := slices.Index(b.order[:b.count], uint8(slot&blockSlotMask))
	copy(b.order[at:b.count-1], b.order[at+1:b.count])
	b.count--
	if i.entries[slot].signals != (Signals{Usage: 0, UpdatedAt: 0}) {
		b.withSignals--
	}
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

// Host ordering ignores legacy signals. Only a block that actually holds a
// signal needs a separate search of its (at most 64) competitive slots.
func (i *Index) firstByProfile(block uint32, mask uint64, profile Profile) uint32 {
	b := &i.ranks[block]
	base := block << blockShift
	if profile != HostContextProfile || b.withSignals == 0 {
		return base | b.first(mask)
	}
	best := base | firstSlotOffset(mask)
	for mask &= mask - 1; mask != 0; mask &= mask - 1 {
		slot := base | firstSlotOffset(mask)
		if compareEntries(&i.entries[slot], &i.entries[best], profile) < 0 {
			best = slot
		}
	}
	return best
}

// The frontier visits posting blocks in order. Reuse the last position
// rather than searching the full bitmap again for each block.
type postingProbe struct {
	list     *posting
	nextWord int
}

func (p *postingProbe) blockMask(block uint32) uint64 {
	if p.list == nil || p.list.words == nil {
		return p.list.blockMask(block)
	}
	words := p.list.words[p.nextWord:]
	if len(words) == 0 || block < words[0].index {
		return 0
	}
	// On a dense run the block distance is its offset. Keep a binary
	// search fallback for holes and jumps in sparse postings.
	at := int(block - words[0].index)
	if at >= len(words) || words[at].index != block {
		var found bool
		at, found = wordLocation(words, block)
		if !found {
			p.nextWord += at
			return 0
		}
	}
	p.nextWord += at + 1
	return words[at].mask
}

type exactFacet struct {
	include postingProbe
	exclude postingProbe
}

func (i *Index) exactFacet(f field, value string) exactFacet {
	var facet exactFacet
	switch {
	case value == "":
	case value != foldFacet(value):
		facet.include.list = i.facets[facetKey{f, exactSpelling, value}]
	default:
		facet.include.list = i.facets[facetKey{f, foldedSpelling, value}]
		facet.exclude.list = i.facets[facetKey{f, otherSpelling, value}]
	}
	return facet
}

func (f *exactFacet) blockMask(block uint32) uint64 {
	mask := f.include.blockMask(block)
	if mask != 0 {
		mask &^= f.exclude.blockMask(block)
	}
	return mask
}

type preferredRoute struct {
	first      exactFacet
	second     exactFacet
	scope      exactFacet
	active     postingProbe
	activeRank uint8
}

func (p *preferredRoute) best(block uint32, mask uint64) (uint64, uint8) {
	route := mask & p.first.blockMask(block)
	if route == 0 {
		return mask, 0
	}
	route &= p.second.blockMask(block)
	if route == 0 {
		return mask, 0
	}
	affinity := uint8(hostRouteAffinity * hostRouteRankWeight)
	if scope := route & p.scope.blockMask(block); scope != 0 {
		route, affinity = scope, hostScopeAffinity*hostRouteRankWeight
	}
	if active := route & p.active.blockMask(block); active != 0 {
		return active, affinity + hostKindRankWeight + p.activeRank
	}
	return route, affinity
}

type preferredKinds struct {
	// High postings grow from the front, low postings from the back.
	// compileQuery bounds their combined count.
	lists     [MaxKindPriorities]*posting
	high, low int
}

func (p *preferredKinds) add(list *posting, priority KindPriority) {
	switch priority {
	case HighKindPriority:
		p.lists[p.high] = list
		p.high++
	case LowKindPriority:
		p.low++
		p.lists[len(p.lists)-p.low] = list
	}
}

// Find the best priority within the winning route, scope and active-kind
// mask. A slot has only one native kind, so high and low cannot overlap.
func (p *preferredKinds) best(block uint32, mask uint64) (uint64, uint8) {
	var high uint64
	for _, list := range p.lists[:p.high] {
		high |= list.blockMask(block) & mask
	}
	if high != 0 {
		return high, kindRankHigh
	}
	neutral := mask
	for _, list := range p.lists[len(p.lists)-p.low:] {
		neutral &^= list.blockMask(block)
	}
	if neutral != 0 {
		return neutral, kindRankNormal
	}
	return mask, kindRankLow
}

type rankCursor struct {
	mask     uint64
	slot     uint32
	affinity uint8
}

// cursor bounds every remaining slot in a block using the same affinity
// and tie order as collection.
func (r *retrieval) cursor(block uint32, mask uint64, route *preferredRoute) rankCursor {
	var top uint64
	var affinity uint8
	if r.plan.profile == HostContextProfile {
		top, affinity = route.best(block, mask)
		// The active-kind mask already has a single kind's rank.
		if affinity&hostKindRankWeight == 0 {
			priority := uint8(kindRankNormal)
			if affinity != 0 || r.plan.plugin != "" {
				top, priority = r.kinds.best(block, top)
			}
			affinity += priority
		}
	} else {
		top, affinity = r.bestFoldedAffinity(block, mask)
	}
	return rankCursor{mask: mask, slot: r.index.firstByProfile(block, top, r.plan.profile), affinity: affinity}
}

// Each preferred facet contributes at most one point of baseline affinity.
func (r *retrieval) bestFoldedAffinity(block uint32, mask uint64) (uint64, uint8) {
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
	return atLeast[count], count
}

func (r *retrieval) better(a, b rankCursor) bool {
	if a.affinity != b.affinity {
		return a.affinity > b.affinity
	}
	return compareEntries(&r.index.entries[a.slot], &r.index.entries[b.slot], r.plan.profile) < 0
}

// Earlier tiers are already covered. Assuming this candidate matches the
// current tier gives an upper bound on what it can still add to the heap.
func (r *retrieval) competitive(c rankCursor) bool {
	return len(r.out.hits) < r.out.limit ||
		Compare(r.index.entries[c.slot].hit(r.tier, c.affinity, r.plan.profile), r.out.hits[0]) < 0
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
	route := r.route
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
			if candidate := r.cursor(w.index, mask, &route); r.competitive(candidate) {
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
	if plugin := r.pluginFilter.include.list; plugin != nil {
		if plugin != driver {
			mask &= plugin.blockMask(w.index)
		}
		mask &^= r.pluginFilter.exclude.list.blockMask(w.index)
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
			// The heap is not in block order, so start a fresh probe.
			route := r.route
			r.frontier[0] = r.cursor(c.slot>>blockShift, c.mask, &route)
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
