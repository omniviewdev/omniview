package toolcatalog

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// firstIDs is the ids that the words of query find in entries, best first.
func firstIDs8(entries []*Entry, query string) []string {
	got, _ := ranked(entries, all, addWords(nil, query, false), Hint{}, nil, 8)
	return got
}

// The type id is searched: it is where a plugin names the service of a bare kind.
func TestTheTypeIDIsSearched(t *testing.T) {
	entry := made(&Entry{ID: "a", Title: "Cluster get", Name: "get", Resource: &ResourceFacet{Type: "xy2::v1::Cluster", Kind: "Cluster"}})
	for _, word := range []string{"xy2", "v1::cluster", "xy"} {
		got := firstIDs8([]*Entry{entry}, word)
		if word == "xy" {
			assert.Empty(t, got, "a word under three runes is the whole of a term or starts a name of the type")
			continue
		}
		assert.Equal(t, []string{"a"}, got, word)
	}
}

// Coverage is counted over the words that some visible entry matches, so that a word of the asker's own does not hide
// the tool. A hidden entry makes no word count.
func TestAWordThatNoVisibleEntryHasIsNotCounted(t *testing.T) {
	find := made(&Entry{ID: "find", Title: "Find things", Name: "find", Effect: sdkaction.EffectRead})
	hidden := made(&Entry{ID: "hidden", Title: "Payments invoices ledgers", Name: "x"})
	query := []string{"find", "payments", "invoices", "ledgers"}
	view := func(e *Entry) ([]string, bool) { return nil, e != hidden }
	got, total := ranked([]*Entry{find, hidden}, view, query, Hint{}, nil, 8)
	assert.Equal(t, []string{"find"}, got)
	assert.Equal(t, 1, total)
	got, _ = ranked([]*Entry{find, hidden}, all, query, Hint{}, nil, 8)
	assert.Equal(t, []string{"hidden"}, got, "where the words are visible they count")
	_, total = ranked([]*Entry{find}, all, []string{"nothing", "atall"}, Hint{}, nil, 8)
	assert.Zero(t, total)
}

func TestAShortWordMatchesOnlyAWholeTermOrTheStartOfAName(t *testing.T) {
	entry := kindEntry("a", "Disruption budget", "DisruptionBudget", "pdb")
	entry.Summary = "Reads an ox."
	entry.words = wordsOfEntry(entry)
	for word, want := range map[string]bool{"is": false, "ru": false, "pd": true, "di": true, "ox": false} {
		score, _, _ := scoreOf(entry, word)
		assert.Equal(t, want, score > 0, word)
	}
}

// A part or an inside of the name weighs as a keyword does: a long id does not outrank the action named by the word.
func TestAPartOfTheNameWeighsAsAKeyword(t *testing.T) {
	entry := made(&Entry{ID: "a", Title: "Read", Name: "vendor.widget-replicas.v1"})
	score, _, _ := scoreOf(entry, "replicas")
	assert.Equal(t, 76*3, score)
}

// Each kind and short name is one name: a word of a kind of several words is not the whole of it.
func TestAKindOfSeveralWordsIsOneName(t *testing.T) {
	entry := made(&Entry{ID: "a", Title: "x", Name: "x", Resource: &ResourceFacet{Type: "t", Kind: "Access Policy"}})
	for word, want := range map[string]int{"access": 528, "policy": 76 * 3} {
		score, _, named := scoreOf(entry, word)
		assert.Equal(t, want, score, word)
		assert.False(t, named, word)
	}
	score, _, named := scoreOf(entry, "access policy")
	assert.Equal(t, 600, score)
	assert.True(t, named)
}

func TestAPluralIsMatchedAsTheKindIs(t *testing.T) {
	policy, ingress := kindEntry("a", "x", "Policy"), kindEntry("b", "x", "Ingress")
	for _, one := range []struct {
		entry *Entry
		word  string
		want  int
	}{{policy, "policies", 600}, {policy, "policie", 528}, {ingress, "ingresse", 528}, {policy, "olicies", 58 * 3}} {
		score, _, _ := scoreOf(one.entry, one.word)
		assert.Equal(t, one.want, score, one.word)
	}
	// The end of a kind and the ending of its plural spell words of their own.
	score, _, _ := scoreOf(kindEntry("c", "x", "Dashboard"), "rds")
	assert.Zero(t, score)
}

// A view may answer every entry in one slice of its own: a kept hit holds its own connections.
func TestAKeptHitHoldsItsOwnConnections(t *testing.T) {
	a, b := kindEntry("a", "Widget", "Widget"), kindEntry("b", "Widget", "Widget")
	a.Connections, b.Connections = []string{"c1"}, []string{"c2", "c3"}
	var scratch []string
	view := func(e *Entry) ([]string, bool) {
		scratch = append(scratch[:0], e.Connections...)
		return scratch, true
	}
	for _, keep := range []int{1, 2} {
		hits, _ := rank([]*Entry{a, b}, view, ranking{words: []string{"widget"}, keep: keep})
		require.Len(t, hits, keep)
		for _, found := range hits {
			assert.Equal(t, found.entry.Connections, found.connections, "%s with %d kept", found.entry.ID, keep)
		}
	}
}

func TestTheTermsOfAnEntryHoldNoMoreThanThey(t *testing.T) {
	listed := []string{"b", "a", "b", "a"}
	got := rightSized(listed)
	assert.Equal(t, []string{"a", "b"}, got)
	assert.Equal(t, 2, cap(got))
	assert.NotSame(t, &listed[0], &got[0])
}

func TestAPartStartsAlsoWhereTextIsDecomposedOrSeparatorsFollowEachOther(t *testing.T) {
	for _, text := range []string{"Caf\u00e9Scale", "Cafe\u0301Scale"} {
		assert.Equal(t, 76, newField(text).level("scale"), "%q", text)
	}
	assert.Equal(t, 76, newField("View (JSON)").level("(json)"))
}

func TestAQueryIsCutBeforeItIsFolded(t *testing.T) {
	assert.Empty(t, addWords(nil, strings.Repeat(" ", 300)+"zebra", false))
	assert.Equal(t, []string{strings.Repeat("z", 64)}, addWords(nil, strings.Repeat("Z", 1_000_000), false))
}

// A word that more entries match goes first, also before an entry that scores more.
func TestCoverageComesBeforeScore(t *testing.T) {
	both := made(&Entry{ID: "b", Title: "x", Name: "x", Summary: "alpha widget"})
	one := kindEntry("a", "y", "Widget")
	got, _ := ranked([]*Entry{one, both}, all, []string{"alpha", "widget"}, Hint{}, nil, 8)
	assert.Equal(t, []string{"b", "a"}, got)
}

// A hint is small: a hinted entry does not pass one that scores a fifth more.
func TestAHintDoesNotPassAClearlyBetterEntry(t *testing.T) {
	better := made(&Entry{ID: "a", Title: "x", Name: "x", Keywords: []string{"resize"}})
	hinted := made(&Entry{ID: "b", Title: "x", Name: "x", Keywords: []string{"x-resize"},
		Resource: &ResourceFacet{Type: "t", Kind: "Gizmo"}, Connections: []string{"c1"}})
	for name, hint := range map[string]Hint{"type": {Type: "t"}, "connection": {Connection: "c1"}, "both": {Type: "t", Connection: "c1"}} {
		got, _ := ranked([]*Entry{better, hinted}, all, []string{"resize"}, hint, nil, 8)
		assert.Equal(t, []string{"a", "b"}, got, name)
	}
}

// The typos of a query cost a bounded number of comparisons, and words that are nowhere near any term cost none.
func TestTheTyposOfAQueryCostABoundedNumberOfComparisons(t *testing.T) {
	entries := make([]*Entry, 4000)
	for i := range entries {
		entries[i] = made(&Entry{ID: strconv.Itoa(i), Title: "abcde abcdf abcdg abcdh abcdi", Name: "x"})
	}
	slices.SortFunc(entries, func(a, b *Entry) int { return strings.Compare(a.ID, b.ID) })
	var compared int
	rank(entries, all, ranking{words: []string{"qqqqqzzz", "wwwwwyyy", "jjjjjkkk"}, keep: 8, compared: &compared})
	assert.Zero(t, compared)
	rank(entries, all, ranking{words: []string{"abcdx", "abcdy", "abcdz", "abcdw", "abcdv", "abcdu", "abcdt", "abcds"}, keep: 8,
		compared: &compared})
	assert.Positive(t, compared)
	assert.LessOrEqual(t, compared, maxTypoComparisons)
}
