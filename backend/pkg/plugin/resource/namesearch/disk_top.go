package namesearch

import "slices"

type diskIdentity struct {
	plugin, connection, address string
}

func (m *DiskMatch) identity() diskIdentity {
	d := &m.Evidence.Document
	return diskIdentity{d.Plugin, d.Connection, m.Evidence.Identity}
}

// Keep the worst current hit at the root. A rejected or evicted address does
// not need a remembered rank: the admission threshold only improves.
type diskTop struct {
	hits    []DiskMatch
	indices map[diskIdentity]int
	bound   []byte
	limit   int
}

func (t *diskTop) add(m DiskMatch) {
	key := m.identity()
	if at, exists := t.indices[key]; exists {
		if Compare(m.Hit, t.hits[at].Hit) >= 0 {
			return
		}
		t.sink(at, m)
	} else if !t.addAddress(m) {
		return
	}
	if len(t.hits) == t.limit {
		worst := t.hits[0].Hit.rank
		t.bound = appendDiskRank(t.bound[:0], worst.length, worst.name, worst.stableKey)
	}
}

func (t *diskTop) addAddress(m DiskMatch) bool {
	if len(t.hits) == t.limit {
		if Compare(m.Hit, t.hits[0].Hit) >= 0 {
			return false
		}
		delete(t.indices, t.hits[0].identity())
		t.sink(0, m)
		return true
	}
	if t.hits == nil {
		t.hits = make([]DiskMatch, 0, t.limit)
		t.indices = make(map[diskIdentity]int, t.limit)
	}
	at := len(t.hits)
	t.hits = append(t.hits, m)
	for at > 0 {
		parent := (at - 1) / heapBranching
		if Compare(t.hits[parent].Hit, m.Hit) >= 0 {
			break
		}
		t.move(at, t.hits[parent])
		at = parent
	}
	t.move(at, m)
	return true
}

func (t *diskTop) move(to int, m DiskMatch) {
	t.hits[to] = m
	t.indices[m.identity()] = to
}

func (t *diskTop) sink(at int, m DiskMatch) {
	for child := 1 + heapBranching*at; child < len(t.hits); child = 1 + heapBranching*at {
		if other := child + 1; other < len(t.hits) && Compare(t.hits[other].Hit, t.hits[child].Hit) > 0 {
			child = other
		}
		if Compare(m.Hit, t.hits[child].Hit) >= 0 {
			break
		}
		t.move(at, t.hits[child])
		at = child
	}
	t.move(at, m)
}

func (t *diskTop) complete(tier Tier) bool {
	return len(t.hits) == t.limit && priority(t.hits[0].Hit.Tier) <= priority(tier)
}

func (t *diskTop) result() []DiskMatch {
	slices.SortFunc(t.hits, func(a, b DiskMatch) int { return Compare(a.Hit, b.Hit) })
	return t.hits
}
