package toolcatalog

import (
	"cmp"
	"math/bits"
	"slices"
	"strings"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// viewFunc says whether an entry is seen, and on which of its connections. rank asks it before anything else, once for
// each entry, and knows nothing of what it hides.
type viewFunc func(*Entry) (connections []string, visible bool)

// Hint is what the caller looks at. It lifts entries of the type and of the connection, and never adds or removes one.
type Hint struct {
	Connection, Type string
}

// The lifts of a hint, in percent.
const (
	hintTypePercent       = 10
	hintConnectionPercent = 5
	percent               = 100
)

// The order of the effects of equal hits, the mildest first.
const (
	rankRead = iota
	rankWrite
	rankDestructive
	rankOther
)

// A node of the heap of the kept hits has this many children, and a hit needs one in this many of the words.
const arity = 2

// ranking is what the entries are ranked for: the words of a query, the hint, the ids used lately, newest first, and how
// many of the best hits to keep. first are the connections that the query asks for or the caller looks at, which a hit
// lists before the others.
type ranking struct {
	words  []string
	hint   Hint
	recent []string
	first  []string
	keep   int
	// compared, where set, is told how many one-edit comparisons the typos of the query cost.
	compared *int
	// matched, where set, is given the words that some visible entry matches, a bit for each.
	matched *uint16
}

// hit is one entry that a query finds, with how many connections the view left of it and those of them that a row can
// list.
type hit struct {
	entry       *Entry
	connections []string
	count       int
	matched     int
	score       int
	recent      int
	// borrowed is that of [matches].
	borrowed bool
}

func effectRank(effect sdkaction.Effect) int {
	switch effect {
	case sdkaction.EffectRead:
		return rankRead
	case sdkaction.EffectWrite:
		return rankWrite
	case sdkaction.EffectDestructive:
		return rankDestructive
	case sdkaction.EffectOpenUI:
	}
	return rankOther
}

// laneRank puts an operation before anything else on a tie.
func laneRank(lane Lane) int {
	if lane == LaneOp {
		return 0
	}
	return 1
}

// compareHits orders the better hit first: more words matched, the higher score, the milder effect, the later use, an
// operation before the rest, the id.
func compareHits(a, b hit) int {
	return cmp.Or(
		cmp.Compare(b.matched, a.matched),
		compareBorrowed(a.borrowed, b.borrowed),
		cmp.Compare(b.score, a.score),
		cmp.Compare(effectRank(a.entry.Effect), effectRank(b.entry.Effect)),
		cmp.Compare(a.recent, b.recent),
		cmp.Compare(laneRank(a.entry.Lane), laneRank(b.entry.Lane)),
		cmp.Compare(a.entry.ID, b.entry.ID),
	)
}

// compareBorrowed orders a hit that matches by its own words before one that destroys and borrows one.
func compareBorrowed(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// scored is the hit of an entry that matches as found says, lifted by the hint. Its connections are not yet its own.
func (q ranking) scored(entry *Entry, connections []string, found matches) hit {
	lift := percent
	if q.hint.Type != "" && entry.Resource != nil && entry.Resource.Type == q.hint.Type {
		lift += hintTypePercent
	}
	if q.hint.Connection != "" && slices.Contains(connections, q.hint.Connection) {
		lift += hintConnectionPercent
	}
	recent := slices.Index(q.recent, entry.ID)
	if recent < 0 {
		recent = len(q.recent)
	}
	return hit{
		entry: entry, connections: nil, count: len(connections), matched: bits.OnesCount16(found.words), score: found.score * lift / percent, recent: recent, borrowed: found.borrowed,
	}
}

// keptHits is a heap of the best hits offered to it, the worst of them at its root.
type keptHits []hit

// listed appends to into the connections of a hit that a row can list: those of first that it has, then the others.
func listed(into, connections, first []string) []string {
	for _, wanted := range first {
		if len(into) < maxRowConnections && slices.Contains(connections, wanted) && !slices.Contains(into, wanted) {
			into = append(into, wanted)
		}
	}
	for _, connection := range connections {
		if len(into) == maxRowConnections {
			break
		}
		if !slices.Contains(first, connection) {
			into = append(into, connection)
		}
	}
	return into
}

// offer keeps found where it is among the best keep. connections are the view's, which may use them again: a hit that is
// kept holds a copy of those a row can list, in the storage of the one it replaces.
func (k *keptHits) offer(found hit, connections, first []string, keep int) {
	switch {
	case len(*k) < keep:
		found.connections = listed(make([]string, 0, min(len(connections), maxRowConnections)), connections, first)
		*k = append(*k, found)
		up(*k, len(*k)-1)
	case len(*k) > 0 && compareHits(found, (*k)[0]) < 0:
		found.connections = listed((*k)[0].connections[:0], connections, first)
		(*k)[0] = found
		down(*k, 0)
	}
}

// tally collects the hits of one reading of a query. Which words count is known only at the end, so the hits that name
// nothing are kept and counted by the words they match; those that are too few for the end are all behind those that are
// enough.
type tally struct {
	named, rest keptHits
	known       uint16
	total       int
	counted     [maxQueryWords + 1]int
}

func (t *tally) add(q *ranking, entry *Entry, connections []string, found matches) {
	if len(q.words) > 0 && found.words == 0 {
		return
	}
	t.known |= found.words
	scored := q.scored(entry, connections, found)
	if found.named {
		t.total++
		t.named.offer(scored, connections, q.first, q.keep)
		return
	}
	t.counted[scored.matched]++
	t.rest.offer(scored, connections, q.first, q.keep)
}

// best is the best hits, in order, and how many hits there are.
func (t *tally) best(keep int) ([]hit, int) {
	enough := func(matched int) bool { return arity*matched >= bits.OnesCount16(t.known) }
	total := t.total
	for matched, count := range t.counted {
		if enough(matched) {
			total += count
		}
	}
	best := slices.Concat(t.named, slices.DeleteFunc(t.rest, func(h hit) bool { return !enough(h.matched) }))
	slices.SortFunc(best, compareHits)
	return best[:min(len(best), max(keep, 0))], total
}

// rank is the best hits of the visible entries, in order, and how many hits there are. A hit matches at least half of the
// words that some visible entry matches, or one of them is a whole kind, plural or short name; with no words every visible
// entry is one. What the view hides is never scored, so it makes no word count.
//
// The typos of a query have a bound. Where the visible entries would cost more, the whole query is ranked without them:
// both rankings are made in the one reading, so that neither depends on the order of the entries.
func rank(entries []*Entry, view viewFunc, q ranking) ([]hit, int) {
	phrase := strings.Join(q.words, " ")
	words := make([]queryWord, len(q.words))
	var typos bool
	for i, word := range q.words {
		words[i] = newQueryWord(word)
		typos = typos || words[i].letters != 0
	}
	left := maxTypoComparisons
	var loose, strict tally
	for _, entry := range entries {
		connections, visible := view(entry)
		if !visible {
			continue
		}
		withTypos, without := scoreWords(words, phrase, &entry.words, &left)
		if left >= 0 {
			loose.add(&q, entry, connections, withTypos)
		}
		if typos {
			strict.add(&q, entry, connections, without)
		}
	}
	if q.compared != nil {
		*q.compared = maxTypoComparisons - max(left, 0)
	}
	read := &loose
	if left < 0 {
		read = &strict
	}
	if q.matched != nil {
		*q.matched = read.known
	}
	return read.best(q.keep)
}

func up(heap keptHits, at int) {
	for at > 0 {
		parent := (at - 1) / arity
		if compareHits(heap[at], heap[parent]) <= 0 {
			return
		}
		heap[at], heap[parent] = heap[parent], heap[at]
		at = parent
	}
}

func down(heap keptHits, at int) {
	for {
		worst := at
		for child := arity*at + 1; child <= arity*at+arity && child < len(heap); child++ {
			if compareHits(heap[child], heap[worst]) > 0 {
				worst = child
			}
		}
		if worst == at {
			return
		}
		heap[at], heap[worst] = heap[worst], heap[at]
		at = worst
	}
}
