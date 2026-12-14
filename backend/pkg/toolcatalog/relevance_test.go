package toolcatalog

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// relevanceCorpus is testdata/relevance.json: the fixture catalog and the
// judged queries that tool catalog search (TC3) is held to. TC0 seeds it and
// this test keeps it well formed; the scorer does not exist yet.
type relevanceCorpus struct {
	Version int               `json:"version"`
	About   string            `json:"about"`
	Source  map[string]string `json:"source"`
	Fields  map[string]string `json:"fields"`
	Entries []corpusEntry     `json:"entries"`
	Queries []corpusQuery     `json:"queries"`
}

type corpusEntry struct {
	ID          string      `json:"id"`
	Plugin      string      `json:"plugin"`
	Lane        string      `json:"lane"`
	Name        string      `json:"name"`
	Title       string      `json:"title"`
	Summary     string      `json:"summary"`
	Keywords    []string    `json:"keywords"`
	Resource    *corpusKind `json:"resource"`
	Effect      string      `json:"effect"`
	Scope       string      `json:"scope"`
	Connections []string    `json:"connections"`
}

type corpusKind struct {
	Type       string   `json:"type"`
	Kind       string   `json:"kind"`
	Group      string   `json:"group"`
	Plural     string   `json:"plural"`
	ShortNames []string `json:"shortNames"`
	Categories []string `json:"categories"`
}

type corpusQuery struct {
	ID         string            `json:"id"`
	Query      string            `json:"query"`
	Context    map[string]string `json:"context"`
	Top1       *string           `json:"top1"`
	Top3       []string          `json:"top3"`
	InResults  []string          `json:"inResults"`
	RequireAll map[string]string `json:"requireAll"`
	ExpectNone bool              `json:"expectNone"`
	Tag        string            `json:"tag"`
	KitAgrees  bool              `json:"kitAgrees"`
	Note       string            `json:"note"`
}

const minRelevanceQueries = 40

func loadRelevanceCorpus(tb testing.TB) relevanceCorpus {
	tb.Helper()
	raw, err := os.ReadFile("testdata/relevance.json")
	require.NoError(tb, err)
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var corpus relevanceCorpus
	require.NoError(tb, decoder.Decode(&corpus))
	require.ErrorIs(tb, decoder.Decode(&struct{}{}), io.EOF, "the corpus is one JSON object and nothing follows it")
	return corpus
}

// The corpus parses strictly, every id it judges exists in its own catalog, and
// every query says what it expects, so a typo in the file cannot pass as a judgement.
func TestRelevanceCorpusParses(t *testing.T) {
	corpus := loadRelevanceCorpus(t)
	require.Equal(t, 1, corpus.Version)
	require.GreaterOrEqual(t, len(corpus.Queries), minRelevanceQueries)

	lanes := map[string]bool{"op": true, "action": true, "connection-action": true, "plugin-action": true, "host": true}
	effects := map[string]bool{"read": true, "write": true, "destructive": true, "open-ui": true}
	entries := make(map[string]corpusEntry, len(corpus.Entries))
	for _, entry := range corpus.Entries {
		require.NotEmpty(t, entry.ID)
		require.LessOrEqual(t, len(entry.ID), 256, entry.ID)
		require.NotContains(t, entries, entry.ID, "duplicate entry")
		entries[entry.ID] = entry
		require.True(t, lanes[entry.Lane], "%s: lane %q", entry.ID, entry.Lane)
		require.True(t, effects[entry.Effect], "%s: effect %q", entry.ID, entry.Effect)
		require.NotEmpty(t, entry.Title, entry.ID)
		require.NotEmpty(t, entry.Summary, entry.ID)
		require.LessOrEqual(t, len(entry.Summary), 160, "%s: the summary cap", entry.ID)
		require.True(t, strings.HasPrefix(entry.ID, entry.Plugin+"/"), "%s: plugin %q", entry.ID, entry.Plugin)
		require.True(t, strings.HasSuffix(entry.ID, "/"+entry.Name), "%s: name %q", entry.ID, entry.Name)
		if entry.Lane == "host" {
			require.Equal(t, "omniview", entry.Plugin, entry.ID)
			require.Nil(t, entry.Resource, entry.ID)
		}
		if entry.Lane == "op" || entry.Lane == "action" {
			require.NotNil(t, entry.Resource, entry.ID)
			require.Contains(t, entry.ID, "/"+entry.Lane+"/"+entry.Resource.Type+"/", entry.ID)
		}
	}

	queryIDs := map[string]bool{}
	for _, query := range corpus.Queries {
		require.False(t, queryIDs[query.ID], "duplicate query id %s", query.ID)
		queryIDs[query.ID] = true
		require.NotEmpty(t, strings.TrimSpace(query.Query), query.ID)
		require.Contains(t, []string{"words", "alias", "sentence", "typo", "host", "context", "filter", "nomatch"}, query.Tag, query.ID)
		for _, id := range append(append([]string{}, query.Top3...), query.InResults...) {
			require.Contains(t, entries, id, "%s names an entry that is not in the catalog", query.ID)
		}
		if query.Context != nil {
			require.Contains(t, entries, entryOfType(corpus, query.Context["type"]), "%s: context names a type with no entry", query.ID)
		}
		if query.KitAgrees {
			// The kit's scorer takes words only: no filters, no hint.
			require.NotContains(t, query.Query, ":", query.ID)
			require.NotContains(t, query.Query, "-", query.ID)
			require.Nil(t, query.Context, query.ID)
		}
		if query.ExpectNone {
			require.Nil(t, query.Top1, query.ID)
			require.Empty(t, query.Top3, query.ID)
			require.Empty(t, query.InResults, "%s expects no rows, so nothing can be in the results", query.ID)
			require.Empty(t, query.RequireAll, query.ID)
			continue
		}
		require.NotNil(t, query.Top1, "%s needs a top1 or expectNone", query.ID)
		require.Contains(t, entries, *query.Top1, query.ID)
		require.Contains(t, query.Top3, *query.Top1, "%s: top1 is among the top 3", query.ID)
		require.LessOrEqual(t, len(distinct(query.Top3)), 3, "%s: no scorer fits more than three entries in the first three rows", query.ID)
		for key := range query.RequireAll {
			require.Contains(t, requireAllKeys, key, "%s: requireAll key", query.ID)
		}
		for _, id := range append(append([]string{*query.Top1}, query.Top3...), query.InResults...) {
			for key, want := range query.RequireAll {
				require.True(t, entrySatisfies(entries[id], key, want), "%s: %s does not satisfy requireAll %s=%q", query.ID, id, key, want)
			}
		}
	}
}

// requireAllKeys are the predicates a query's requireAll may state.
var requireAllKeys = []string{"effect", "lane", "category", "type", "connection"}

// entrySatisfies reports whether an entry meets one requireAll predicate; the
// list-valued fields (categories, connections) match by membership.
func entrySatisfies(entry corpusEntry, key, want string) bool {
	switch key {
	case "effect":
		return entry.Effect == want
	case "lane":
		return entry.Lane == want
	case "type":
		return entry.Resource != nil && entry.Resource.Type == want
	case "category":
		return entry.Resource != nil && slices.Contains(entry.Resource.Categories, want)
	case "connection":
		return slices.Contains(entry.Connections, want)
	}
	return false
}

func distinct(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

// entryOfType is the id of one entry of a resource type, or "" when there is none.
func entryOfType(corpus relevanceCorpus, resourceType string) string {
	for _, entry := range corpus.Entries {
		if entry.Resource != nil && entry.Resource.Type == resourceType {
			return entry.ID
		}
	}
	return ""
}
