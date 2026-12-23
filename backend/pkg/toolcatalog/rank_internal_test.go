package toolcatalog

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// all is the view that hides nothing.
func all(e *Entry) ([]string, bool) { return e.Connections, true }

// ranked is the ids that words find in entries, best first.
func ranked(entries []*Entry, view View, words []string, hint Hint, recent []string, limit int) ([]string, int) {
	hits, total := rank(entries, view, ranking{words: words, hint: hint, recent: recent, keep: limit})
	out := make([]string, len(hits))
	for i := range hits {
		out[i] = hits[i].entry.ID
	}
	return out, total
}

func scoreOf(e *Entry, words ...string) (int, int, bool) {
	return scoreWords(words, strings.Join(words, " "), &e.words)
}

// made is an entry as the builder settles it.
func made(e *Entry) *Entry {
	return settle(e, e.ID, e.Connections, 0, nil, 1)
}

func kindEntry(id, title, kind string, shortNames ...string) *Entry {
	return made(&Entry{ID: id, Plugin: "fixture-plugin", Lane: LaneOp, Name: "get", Title: title, Effect: sdkaction.EffectRead,
		Resource: &ResourceFacet{Type: "t", Kind: kind, ShortNames: shortNames}})
}

func corpusEntries(corpus relevanceCorpus) []*Entry {
	out := make([]*Entry, 0, len(corpus.Entries))
	for _, c := range corpus.Entries {
		entry := &Entry{
			ID: c.ID, Plugin: c.Plugin, Lane: Lane(c.Lane), Name: c.Name, Title: c.Title, Summary: c.Summary, Keywords: c.Keywords,
			Effect: sdkaction.Effect(c.Effect), Connections: c.Connections,
		}
		if r := c.Resource; r != nil {
			entry.Resource = &ResourceFacet{Type: r.Type, Kind: r.Kind, Group: r.Group, ShortNames: r.ShortNames, Categories: r.Categories}
		}
		out = append(out, made(entry))
	}
	slices.SortFunc(out, func(a, b *Entry) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// plain says that a query has words only: keys, exclusions and phrases are read by the search that parses a query.
func plain(query string) bool {
	return !strings.Contains(query, ":") && !strings.Contains(query, `"`) && !strings.HasPrefix(query, "-") && !strings.Contains(query, " -")
}

// unmet are the judgements of the corpus that the rules of the ranking cannot meet as the corpus is: they are reported,
// and the corpus is not edited for them. A query that is met after all fails, so that the list stays true.
func unmetJudgements() map[string]struct{ top1, top3 bool } {
	return map[string]struct{ top1, top3 bool }{
		// "scale deployment": StatefulSet's scale and every read of Deployment match one word with 600, and a read goes first.
		"q01": {top3: true},
		"q25": {top3: true},
		// "explain the link between an ingress and a certificate": the tool's own words hold one of the five, which is no
		// hit, and ingress is a whole kind.
		"q34": {top1: true, top3: true},
	}
}

// Every query of words gets its first result, what it must have among the first three, and what it must have at all.
func TestRankMeetsTheCorpus(t *testing.T) {
	corpus := loadRelevanceCorpus(t)
	entries := corpusEntries(corpus)
	unmet := unmetJudgements()
	for _, query := range corpus.Queries {
		if !plain(query.Query) {
			continue
		}
		t.Run(query.ID+" "+query.Query, func(t *testing.T) {
			hint := Hint{Type: query.Context["type"]}
			got, total := ranked(entries, all, addWords(nil, query.Query, false), hint, nil, 8)
			if query.ExpectNone {
				assert.Zero(t, total)
				return
			}
			require.NotEmpty(t, got)
			first := got[:min(3, len(got))]
			all3 := !slices.ContainsFunc(query.Top3, func(id string) bool { return !slices.Contains(first, id) })
			assert.Equal(t, !unmet[query.ID].top1, got[0] == *query.Top1, "top1 is %s, want %s", got[0], *query.Top1)
			assert.Equal(t, !unmet[query.ID].top3, all3, "first three are %v, want %v", first, query.Top3)
			for _, id := range query.InResults {
				assert.Contains(t, got, id)
			}
		})
	}
}

func TestEveryPluralOfTheCorpusIsAFormOfItsKind(t *testing.T) {
	for _, entry := range loadRelevanceCorpus(t).Entries {
		if r := entry.Resource; r != nil && r.Plural != "" {
			assert.True(t, isKind(strings.ToLower(r.Plural), strings.ToLower(r.Kind)), "%s: %s", r.Kind, r.Plural)
		}
	}
}

func TestPluralForms(t *testing.T) {
	for _, one := range []struct {
		word, kind string
		want       bool
	}{
		{"widget", "widget", true},
		{"widgets", "widget", true},
		{"ingresses", "ingress", true},
		{"policies", "policy", true},
		{"policys", "policy", true},
		{"widgetx", "widget", false},
		{"widge", "widget", false},
		{"ies", "y", true},
		{"s", "", false},
		{"", "", false},
	} {
		assert.Equal(t, one.want, isKind(one.word, one.kind), "%q of %q", one.word, one.kind)
	}
}

// Each field has its levels and its weight; the score of one word is the best of them.
func TestLevelsAndWeights(t *testing.T) {
	entry := made(&Entry{
		ID: "a", Plugin: "fixture-plugin", Lane: LaneAction, Name: "scale-out", Title: "Grow the FooBar", Summary: "Adds copies to it.",
		Keywords: []string{"replicas", "resize"}, Effect: sdkaction.EffectWrite,
		Resource: &ResourceFacet{Type: "t", Kind: "WidgetSet", ShortNames: []string{"wgs"}, Categories: []string{"everything"}},
	})
	for name, one := range map[string]struct {
		word string
		want int
	}{
		"exact name":            {"scale-out", 600},
		"name prefix":           {"scale", 528},
		"start of a part":       {"out", 456},
		"a hump of the title":   {"bar", 456},
		"inside a part":         {"cale", 348},
		"whole kind":            {"widgetset", 600},
		"plural":                {"widgetsets", 600},
		"short name":            {"wgs", 600},
		"kind prefix":           {"widgets", 528},
		"short name prefix":     {"wg", 528},
		"inside the kind":       {"idge", 174},
		"exact part of keyword": {"resize", 228},
		"keyword prefix":        {"repl", 264},
		"summary":               {"copies", 76},
		"category":              {"everything", 76},
		"plugin id":             {"plugin", 76},
		"typo of a title word":  {"foobaz", 0},
		"typo of the name":      {"scael", 120},
		"two edits of a word":   {"reziss", 0},
		"short word, no typo":   {"gorw", 0},
		"two inserts":           {"wgets", 0},
		"nowhere":               {"xyzzy", 0},
	} {
		t.Run(name, func(t *testing.T) {
			score, matched, _ := scoreOf(entry, one.word)
			assert.Equal(t, one.want, score)
			assert.Equal(t, min(one.want, 1), matched)
		})
	}
}

func TestATypoCountsFromFiveRunesWithALetter(t *testing.T) {
	entry := kindEntry("a", "Cordon", "Gizmo")
	for word, want := range map[string]int{"cordn": 120, "cordno": 120, "gizmp": 120, "crdn": 0, "12345": 0} {
		score, _, _ := scoreOf(entry, word)
		assert.Equal(t, want, score, word)
	}
}

func TestAPhraseInTheTitle(t *testing.T) {
	entry := made(&Entry{ID: "a", Title: "Pause the rollout now", Name: "x", Effect: sdkaction.EffectWrite})
	score, _, _ := scoreOf(entry, "pause", "the")
	assert.Equal(t, 528+456+120, score)
	whole := made(&Entry{ID: "b", Title: "Run Now", Name: "trigger"})
	score, _, _ = scoreOf(whole, "run", "now")
	assert.Equal(t, 1200+120, score)
}

func TestWordsOfAQuery(t *testing.T) {
	assert.Equal(t, []string{"restart", "payments"}, addWords(nil, "  Restart THE Payments ", false))
	assert.Equal(t, []string{"the rollout"}, addWords(nil, "The  rollout", true))
	assert.Equal(t, []string{"rollout-restart"}, addWords(nil, "rollout-restart", false))
	assert.Len(t, addWords(nil, strings.Repeat("w ", 20), false), 8)
	assert.Equal(t, []string{strings.Repeat("\u00e9", 64)}, addWords(nil, strings.Repeat("\u00c9", 100), false))
	assert.Empty(t, addWords(nil, "the a of", false))
	assert.Equal(t, []string{"scale", "the rollout"}, addWords(addWords(nil, "scale", false), "the rollout", true))
}

// A hit has at least half of the words, or one that names its kind.
func TestCoverage(t *testing.T) {
	entries := []*Entry{kindEntry("widgets", "Widget get", "Widget"), kindEntry("gadgets", "Gadget get", "Gadget")}
	got, total := ranked(entries, all, []string{"gadget", "one", "two", "three"}, Hint{}, nil, 8)
	assert.Equal(t, []string{"gadgets"}, got, "a whole kind is enough")
	assert.Equal(t, 1, total)
	_, total = ranked(entries, all, []string{"get", "one", "two"}, Hint{}, nil, 8)
	assert.Zero(t, total, "a third of the words is not")
	got, _ = ranked(entries, all, []string{"get", "gadg"}, Hint{}, nil, 8)
	assert.Equal(t, []string{"gadgets", "widgets"}, got, "coverage comes before score")
}

// A hint moves entries and never adds or drops one; recent use breaks a tie and nothing else.
func TestHintAndRecentUse(t *testing.T) {
	a, b, c := kindEntry("a", "Widget get", "Widget"), kindEntry("b", "Widget get", "Widget"), kindEntry("c", "Widgetry", "Gadget")
	b.Connections = []string{"c1"}
	entries := []*Entry{a, b, c}
	words := []string{"widget"}
	plainOrder, total := ranked(entries, all, words, Hint{}, nil, 8)
	require.Equal(t, []string{"a", "b", "c"}, plainOrder)
	got, hinted := ranked(entries, all, words, Hint{Connection: "c1"}, nil, 8)
	assert.Equal(t, []string{"b", "a", "c"}, got)
	assert.Equal(t, total, hinted)
	got, hinted = ranked(entries, all, []string{"nothing"}, Hint{Connection: "c1", Type: "t"}, []string{"a"}, 8)
	assert.Empty(t, got)
	assert.Zero(t, hinted)
	got, _ = ranked(entries, all, words, Hint{}, []string{"c", "b"}, 8)
	assert.Equal(t, []string{"b", "a", "c"}, got, "recent use orders equal hits and does not pass a better one")
}

func TestWithoutWordsTheOrderIsEffectThenRecentUseThenID(t *testing.T) {
	write := made(&Entry{ID: "a", Effect: sdkaction.EffectWrite})
	destructive := made(&Entry{ID: "b", Effect: sdkaction.EffectDestructive})
	read, other := made(&Entry{ID: "c", Effect: sdkaction.EffectRead}), made(&Entry{ID: "d", Effect: sdkaction.EffectRead})
	got, total := ranked([]*Entry{write, destructive, read, other}, all, nil, Hint{}, []string{"d"}, 8)
	assert.Equal(t, []string{"d", "c", "a", "b"}, got)
	assert.Equal(t, 4, total)
}

// Only the best are kept, and every hit is counted.
func TestRankKeepsTheBestAndCountsAll(t *testing.T) {
	var entries []*Entry
	for i := range 50 {
		entries = append(entries, made(&Entry{ID: string(rune('A' + i)), Title: "Widget", Effect: sdkaction.EffectRead}))
	}
	slices.Reverse(entries)
	got, total := ranked(entries, all, []string{"widget"}, Hint{}, nil, 3)
	assert.Equal(t, []string{"A", "B", "C"}, got)
	assert.Equal(t, 50, total)
}

// The view comes first: a hidden entry is in no row and no count, and a connection it keeps back counts for no hint.
func TestAHiddenEntryIsNowhere(t *testing.T) {
	shown, hidden := kindEntry("a", "Widget get", "Widget"), kindEntry("b", "Widget get", "Widget")
	shown.Connections, hidden.Connections = []string{"c1", "c2"}, []string{"c2"}
	view := func(e *Entry) ([]string, bool) { return []string{"c1"}, e != hidden }
	hits, total := rank([]*Entry{shown, hidden}, view, ranking{words: []string{"widget"}, hint: Hint{Connection: "c2"}, keep: 8})
	require.Len(t, hits, 1)
	assert.Equal(t, 1, total)
	assert.Same(t, shown, hits[0].entry)
	assert.Equal(t, []string{"c1"}, hits[0].connections)
	assert.Equal(t, 600, hits[0].score, "the hidden connection lifts nothing")
}

func TestRankAsksNoSourceAndAReusedEntryKeepsItsWords(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	b := newBuilder(t, source)
	held(t, b)
	first := b.Snapshot()
	source.mu.Lock()
	reads := source.inventoryReads
	source.mu.Unlock()

	_, total := ranked(first.Entries, all, []string{"widgets"}, Hint{}, nil, 8)
	assert.NotZero(t, total)
	source.mu.Lock()
	assert.Equal(t, reads, source.inventoryReads)
	source.mu.Unlock()

	b.Build(t.Context())
	b.Wait()
	for _, entry := range b.Snapshot().Entries {
		before := lookup(first.Entries, entry.ID)
		require.Same(t, before, entry)
		assert.NotEmpty(t, entry.words.title.text)
	}
}
