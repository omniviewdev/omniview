package toolcatalog

import (
	"cmp"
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

// A node of the heap of the kept hits has this many children.
const arity = 2

// ranking is what the entries are ranked for: the words of a query, the hint, the ids used lately, newest first, and how
// many of the best hits to keep.
type ranking struct {
	words  []string
	hint   Hint
	recent []string
	keep   int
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

// rank is the best hits of the visible entries, in order, and how many hits there are. A hit matches at least half of the
// words, or one of them is a whole kind, plural or short name; with no words every visible entry is one.
func rank(entries []*Entry, view View, q ranking) ([]hit, int) {
	phrase := strings.Join(q.words, " ")
	// best is a heap with the worst of the kept hits at its root.
	var best []hit
	total := 0
	for _, entry := range entries {
		connections, visible := view(entry)
		if !visible {
			continue
		}
		score, matched, named := scoreWords(q.words, phrase, &entry.words)
		if len(q.words) > 0 && (matched == 0 || 2*matched < len(q.words) && !named) {
			continue
		}
		total++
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
		found := hit{entry: entry, connections: connections, matched: matched, score: score * lift / percent, recent: recent}
		switch {
		case len(best) < q.keep:
			best = append(best, found)
			up(best, len(best)-1)
		case len(best) > 0 && compareHits(found, best[0]) < 0:
			best[0] = found
			down(best, 0)
		}
	}
	slices.SortFunc(best, compareHits)
	return best, total
}

func up(heap []hit, at int) {
	for at > 0 {
		parent := (at - 1) / arity
		if compareHits(heap[at], heap[parent]) <= 0 {
			return
		}
		heap[at], heap[parent] = heap[parent], heap[at]
		at = parent
	}
}

func down(heap []hit, at int) {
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
