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
			assert.Equal(t, len(found.entry.Connections), found.count)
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
	// A word is composed before it is counted.
	assert.Equal(t, []string{strings.Repeat("\u00e9", 40)}, addWords(nil, strings.Repeat("e\u0301", 40), false))
}

// Three runes inside a word spell another word by chance, in whichever field they are.
func TestAWordUnderFourRunesMatchesNoInside(t *testing.T) {
	entry := made(&Entry{ID: "a", Title: "Secret records", Name: "x-records", Summary: "Reads secrets.", Keywords: []string{"secrets"},
		Resource: &ResourceFacet{Type: "t::v1::RecordSet", Kind: "RecordSet", Categories: []string{"records"}}})
	for _, word := range []string{"rds", "ecr", "ord"} {
		score, _, _ := scoreOf(entry, word)
		assert.Zero(t, score, word)
	}
	for _, word := range []string{"ecor", "sec", "set"} {
		score, _, _ := scoreOf(entry, word)
		assert.Positive(t, score, word)
	}
}

// A short word scores only where it stands whole, or starts a name of the type: that it is a term somewhere opens no part
// of another word.
func TestAShortWordScoresOnlyWhereItIsWhole(t *testing.T) {
	typed := made(&Entry{ID: "a", Title: "Delete", Name: "delete", Resource: &ResourceFacet{Type: "de:widgets", Kind: "Gizmo"}})
	named := made(&Entry{ID: "b", Title: "Open DE", Name: "open"})
	score, _, _ := scoreOf(typed, "de")
	assert.Equal(t, 76, score, "the whole part of the type id, and nothing of Delete")
	assert.Equal(t, []string{"b", "a"}, firstIDs8([]*Entry{typed, named}, "de"))
}

// Where the typos of a query would cost more than its bound, the whole query is ranked without them: what it finds does
// not depend on which entry was looked at first.
func TestTheBoundOfTyposDoesNotDependOnTheScanOrder(t *testing.T) {
	entries := []*Entry{made(&Entry{ID: "0", Title: "edcbx", Name: "x"})}
	for i := 1; i <= 2048; i++ {
		entries = append(entries, made(&Entry{ID: strconv.Itoa(i), Name: "x",
			Title: "abcde abced abdce abdec abecd abedc acbde acbed acdbe acdeb acebd acedb adbce adbec adcbe adceb adebc adecb " +
				"aebcd aebdc aecbd aecdb aedbc aedcb bacde baced badce badec baecd baedc bcade bcaed bcdae bcdea"}))
	}
	var compared int
	forward, total := rank(entries, all, ranking{words: []string{"edcba"}, keep: 8, compared: &compared})
	reversed := slices.Clone(entries)
	slices.Reverse(reversed)
	backward, again := rank(reversed, all, ranking{words: []string{"edcba"}, keep: 8})
	assert.Equal(t, total, again)
	assert.Len(t, backward, len(forward))
	assert.Zero(t, total, "past the bound no typo is matched")
	assert.LessOrEqual(t, compared, maxTypoComparisons)
	_, total = rank(entries[:100], all, ranking{words: []string{"edcba"}, keep: 8})
	assert.Equal(t, 1, total, "within the bound it is")
}

// On a tie an operation comes before an action, whatever their ids.
func TestAnOperationComesBeforeAnActionOnATie(t *testing.T) {
	action := made(&Entry{ID: "a", Lane: LaneAction, Title: "Widget", Effect: sdkaction.EffectRead})
	operation := made(&Entry{ID: "b", Lane: LaneOp, Title: "Widget", Effect: sdkaction.EffectRead})
	for _, words := range [][]string{{"widget"}, nil} {
		got, _ := ranked([]*Entry{action, operation}, all, words, Hint{}, nil, 8)
		assert.Equal(t, []string{"b", "a"}, got)
	}
}

// An entry that matches more words goes first, also before one that scores more.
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
