package toolcatalog

import (
	"cmp"
	"math/bits"
	"slices"
	"strings"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// View is the caller's rule of what it may see: whether an entry is visible, and on which of its connections. A search asks
// it before anything else, once for each entry, and knows nothing of what it hides.
type View func(*Entry) (connections []string, visible bool)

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
// many of the best hits to keep.
type ranking struct {
	words  []string
	hint   Hint
	recent []string
	keep   int
	// compared, where set, is told how many one-edit comparisons the typos of the query cost.
	compared *int
}

// hit is one entry that a query finds, with the connections the view left of it.
type hit struct {
	entry       *Entry
	connections []string
	matched     int
	score       int
	recent      int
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

// compareHits orders the better hit first: more words matched, the higher score, the milder effect, the later use, the id.
func compareHits(a, b hit) int {
	return cmp.Or(
		cmp.Compare(b.matched, a.matched),
		cmp.Compare(b.score, a.score),
		cmp.Compare(effectRank(a.entry.Effect), effectRank(b.entry.Effect)),
		cmp.Compare(a.recent, b.recent),
		cmp.Compare(a.entry.ID, b.entry.ID),
	)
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
		entry: entry, connections: nil, matched: bits.OnesCount16(found.words), score: found.score * lift / percent, recent: recent,
	}
}

// keptHits is a heap of the best hits offered to it, the worst of them at its root.
type keptHits []hit

// offer keeps found where it is among the best keep. connections are the view's, which may use them again: a hit that is
// kept holds a copy, in the storage of the one it replaces.
func (k *keptHits) offer(found hit, connections []string, keep int) {
	switch {
	case len(*k) < keep:
		found.connections = slices.Clone(connections)
		*k = append(*k, found)
		up(*k, len(*k)-1)
	case len(*k) > 0 && compareHits(found, (*k)[0]) < 0:
		reused := (*k)[0].connections[:0]
		reused = append(reused, connections...)
		found.connections = reused
		(*k)[0] = found
		down(*k, 0)
	}
}

// rank is the best hits of the visible entries, in order, and how many hits there are. A hit matches at least half of the
// words that some visible entry matches, or one of them is a whole kind, plural or short name; with no words every visible
// entry is one. What the view hides is never scored, so it makes no word count.
func rank(entries []*Entry, view View, q ranking) ([]hit, int) {
	phrase := strings.Join(q.words, " ")
	words := make([]queryWord, len(q.words))
	for i, word := range q.words {
		words[i] = newQueryWord(word)
	}
	left := maxTypoComparisons
	// Which words count is known only at the end, so the hits that name nothing are kept and counted by the words they
	// match; those that are too few for the end are all behind those that are enough.
	var named, rest keptHits
	var known uint16
	var total int
	var counted [maxQueryWords + 1]int
	for _, entry := range entries {
		connections, visible := view(entry)
		if !visible {
			continue
		}
		found := scoreWords(words, phrase, &entry.words, &left)
		if len(words) > 0 && found.words == 0 {
			continue
		}
		known |= found.words
		scored := q.scored(entry, connections, found)
		if found.named {
			total++
			named.offer(scored, connections, q.keep)
		} else {
			counted[scored.matched]++
			rest.offer(scored, connections, q.keep)
		}
	}
	if q.compared != nil {
		*q.compared = maxTypoComparisons - left
	}
	enough := func(matched int) bool { return arity*matched >= bits.OnesCount16(known) }
	for matched, count := range counted {
		if enough(matched) {
			total += count
		}
	}
	best := slices.Concat(named, slices.DeleteFunc(rest, func(h hit) bool { return !enough(h.matched) }))
	slices.SortFunc(best, compareHits)
	return best[:min(len(best), max(q.keep, 0))], total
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
