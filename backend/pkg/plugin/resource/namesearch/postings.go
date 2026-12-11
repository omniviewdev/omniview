package namesearch

import (
	"iter"
	"math/bits"
	"slices"
	"strings"
)

// Small postings use sorted slots. Hot postings use sorted bitmap words so
// deleting a common gram does not shift every matching slot.
type posting struct {
	ids   []uint32
	words []word
	count int
}

type word struct {
	index uint32
	mask  uint64
}

const (
	promoteAt     = 64
	blockShift    = 6
	blockSlots    = 1 << blockShift
	blockSlotMask = blockSlots - 1
)

func firstSlotOffset(mask uint64) uint32 {
	return uint32(bits.TrailingZeros64(mask) & blockSlotMask)
}

func (p *posting) size() int {
	if p == nil {
		return 0
	}
	if p.words == nil {
		return len(p.ids)
	}
	return p.count
}

func wordLocation(words []word, block uint32) (int, bool) {
	return slices.BinarySearchFunc(words, block, func(w word, n uint32) int {
		return int(w.index) - int(n)
	})
}

func (p *posting) add(id uint32) {
	if p.words == nil {
		n, ok := slices.BinarySearch(p.ids, id)
		if ok {
			return
		}
		p.ids = slices.Insert(p.ids, n, id)
		if len(p.ids) == promoteAt {
			p.promote()
		}
		return
	}
	p.addWord(id)
}

func (p *posting) promote() {
	ids := p.ids
	span := (ids[len(ids)-1] >> blockShift) - (ids[0] >> blockShift) + 1
	p.words = make([]word, 0, min(len(ids), int(span)))
	for _, id := range ids {
		block := id >> blockShift
		mask := uint64(1) << (id & blockSlotMask)
		if last := len(p.words) - 1; last >= 0 && p.words[last].index == block {
			p.words[last].mask |= mask
		} else {
			p.words = append(p.words, word{block, mask})
		}
	}
	p.count = len(ids)
	p.ids = nil
}

func (p *posting) addWord(id uint32) {
	block := id >> blockShift
	mask := uint64(1) << (id & blockSlotMask)
	n, ok := wordLocation(p.words, block)
	if !ok {
		p.words = slices.Insert(p.words, n, word{block, mask})
		p.count++
		return
	}
	if p.words[n].mask&mask != 0 {
		return
	}
	p.words[n].mask |= mask
	p.count++
}

func (p *posting) remove(id uint32) {
	if p.words == nil {
		if n, ok := slices.BinarySearch(p.ids, id); ok {
			p.ids = slices.Delete(p.ids, n, n+1)
		}
		return
	}

	n, ok := wordLocation(p.words, id>>blockShift)
	mask := uint64(1) << (id & blockSlotMask)
	if !ok || p.words[n].mask&mask == 0 {
		return
	}
	p.words[n].mask &^= mask
	if p.words[n].mask == 0 {
		p.words = slices.Delete(p.words, n, n+1)
	}
	p.count--
	if p.count == promoteAt/2 {
		p.ids = make([]uint32, 0, p.count)
		p.visit(func(n uint32) bool {
			p.ids = append(p.ids, n)
			return true
		})
		p.words = nil
		p.count = 0
	}
}

func (p *posting) has(id uint32) bool {
	if p.words == nil {
		_, ok := slices.BinarySearch(p.ids, id)
		return ok
	}
	n, ok := wordLocation(p.words, id>>blockShift)
	return ok && p.words[n].mask&(uint64(1)<<(id&blockSlotMask)) != 0
}

func (p *posting) blockMask(block uint32) uint64 {
	if p == nil {
		return 0
	}
	if p.words != nil {
		if at, ok := wordLocation(p.words, block); ok {
			return p.words[at].mask
		}
		return 0
	}
	at, _ := slices.BinarySearch(p.ids, block<<blockShift)
	var mask uint64
	for _, slot := range p.ids[at:] {
		if slot>>blockShift != block {
			break
		}
		mask |= uint64(1) << (slot & blockSlotMask)
	}
	return mask
}

func (p *posting) merge(other *posting) {
	if other.words == nil {
		for _, id := range other.ids {
			p.add(id)
		}
		return
	}
	if p.size() == 0 {
		p.words, p.count = slices.Clone(other.words), other.count
		return
	}
	if p.words == nil {
		p.promote()
	}
	for _, w := range other.words {
		at, found := wordLocation(p.words, w.index)
		if found {
			added := w.mask &^ p.words[at].mask
			p.words[at].mask |= added
			p.count += bits.OnesCount64(added)
		} else {
			p.words = slices.Insert(p.words, at, w)
			p.count += bits.OnesCount64(w.mask)
		}
	}
}

func (p *posting) visit(yield func(uint32) bool) bool {
	if p == nil {
		return true
	}
	if p.words == nil {
		for _, id := range p.ids {
			if !yield(id) {
				return false
			}
		}
		return true
	}
	for _, w := range p.words {
		for mask := w.mask; mask != 0; mask &= mask - 1 {
			id := w.index<<blockShift | firstSlotOffset(mask)
			if !yield(id) {
				return false
			}
		}
	}
	return true
}

// A compressed byte radix tree stores name and token dictionaries. Prefix
// queries can jump to their first match without scanning the vocabulary.
type radix struct {
	edge     string
	children []*radix
	post     *posting
	union    *posting // Distinct slots under a hot prefix.
	weight   int      // Sum of posting sizes for this key and its descendants.
}

func (r *radix) child(first byte) (int, bool) {
	return slices.BinarySearchFunc(r.children, first, func(c *radix, b byte) int {
		return int(c.edge[0]) - int(b)
	})
}

func commonPrefix(a, b string) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

func (r *radix) get(key string) *posting {
	for key != "" {
		at, ok := r.child(key[0])
		if !ok {
			return nil
		}
		r = r.children[at]
		if !strings.HasPrefix(key, r.edge) {
			return nil
		}
		key = key[len(r.edge):]
	}
	return r.post
}

func (r *radix) change(key string, id uint32, add bool) {
	if add {
		r.insert(key, id)
	} else {
		r.remove(key, id)
	}
}

func (r *radix) insert(key string, id uint32) int {
	if key == "" {
		if r.post == nil {
			r.post = new(posting)
		}
		before := r.post.size()
		r.post.add(id)
		return r.added(id, r.post.size()-before)
	}
	at, ok := r.child(key[0])
	if !ok {
		child := new(radix)
		child.edge, child.post, child.weight = key, new(posting), 1
		child.post.add(id)
		r.children = slices.Insert(r.children, at, child)
		return r.added(id, 1)
	}
	child := r.children[at]
	n := commonPrefix(key, child.edge)
	if n < len(child.edge) {
		branch := new(radix)
		branch.edge, branch.children, branch.weight = child.edge[:n], []*radix{child}, child.weight
		child.edge = child.edge[n:]
		r.children[at] = branch
		child = branch
	}
	return r.added(id, child.insert(key[n:], id))
}

func (r *radix) added(id uint32, count int) int {
	if count == 0 {
		return 0
	}
	r.weight += count
	if r.union != nil {
		r.union.add(id)
	} else if r.weight >= rankedAt && len(r.children) != 0 && r.edge != "" {
		p := new(posting)
		r.mergeInto(p)
		r.union = p
	}
	return count
}

func (r *radix) mergeInto(p *posting) {
	if r.union != nil {
		p.merge(r.union)
		return
	}
	if r.post != nil {
		p.merge(r.post)
	}
	for _, child := range r.children {
		child.mergeInto(p)
	}
}

func (r *radix) remove(key string, id uint32) int {
	if key == "" {
		if r.post == nil {
			return 0
		}
		before := r.post.size()
		r.post.remove(id)
		after := r.post.size()
		if after == 0 {
			r.post = nil
		}
		return r.removed(id, before-after)
	}
	at, ok := r.child(key[0])
	if !ok {
		return 0
	}
	child := r.children[at]
	if !strings.HasPrefix(key, child.edge) {
		return 0
	}
	removed := child.remove(key[len(child.edge):], id)
	if child.post == nil {
		switch len(child.children) {
		case 0:
			r.children = slices.Delete(r.children, at, at+1)
		case 1:
			grandchild := child.children[0]
			grandchild.edge = child.edge + grandchild.edge
			r.children[at] = grandchild
		}
	}
	return r.removed(id, removed)
}

func (r *radix) removed(id uint32, count int) int {
	r.weight -= count
	if r.union != nil && count != 0 {
		if r.weight < rankedAt/2 || len(r.children) == 0 {
			r.union = nil
		} else {
			r.union.remove(id)
		}
	}
	return count
}

func (r *radix) cover() *posting {
	if len(r.children) == 0 {
		return r.post
	}
	return r.union
}

func (r *radix) withPrefix(key string) *radix {
	for key != "" {
		at, ok := r.child(key[0])
		if !ok {
			return nil
		}
		r = r.children[at]
		if strings.HasPrefix(r.edge, key) {
			return r
		}
		if !strings.HasPrefix(key, r.edge) {
			return nil
		}
		key = key[len(r.edge):]
	}
	return r
}

func (r *radix) walk(yield func(*posting) bool) bool {
	if r.post != nil && !yield(r.post) {
		return false
	}
	for _, child := range r.children {
		if !child.walk(yield) {
			return false
		}
	}
	return true
}

// Each rune fits in 21 bits. Adding one keeps folded NUL distinct from a
// shorter gram, so gram keys need neither allocations nor collision checks.
const (
	runeBits     = 21
	bigramWidth  = 2
	trigramWidth = 3
	minTypoRunes = 2*bigramWidth + 1
)

func gramMask(width int) uint64 {
	return 1<<(width*runeBits) - 1
}

func rollGram(tail uint64, r rune) uint64 {
	// Callers range over strings, so r is a nonnegative Unicode code point.
	return tail<<runeBits | uint64(r+1) //nolint:gosec // G115 cannot infer the caller's rune range.
}

func grams(s string, shortest, longest int) iter.Seq[uint64] {
	return func(yield func(uint64) bool) {
		masks := [...]uint64{0, gramMask(1), gramMask(bigramWidth), gramMask(trigramWidth)}
		var tail uint64
		size := 0
		for _, r := range s {
			tail = rollGram(tail, r)
			size = min(size+1, longest)
			for n := shortest; n <= size; n++ {
				if !yield(tail & masks[n]) {
					return
				}
			}
		}
	}
}
