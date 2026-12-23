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
	// Requests are judged over testdata/catalogue.json (rank_requests_internal_test.go).
	Requests []corpusRequest `json:"requests"`
}

// corpusRequest is one thing an agent asks: one of First3 is among the first three results, unless Unmet says why none is.
type corpusRequest struct {
	ID     string   `json:"id"`
	Query  string   `json:"query"`
	First3 []string `json:"first3"`
	Unmet  string   `json:"unmet"`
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
	// Provisional says that the family of a host tool has not landed: its ids and words follow the plans.
	Provisional bool `json:"provisional"`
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

	entries := make(map[string]corpusEntry, len(corpus.Entries))
	for _, entry := range corpus.Entries {
		require.NotContains(t, entries, entry.ID, "duplicate entry")
		entries[entry.ID] = entry
		checkCorpusEntry(t, entry)
	}

	queryIDs := map[string]bool{}
	for _, query := range corpus.Queries {
		require.False(t, queryIDs[query.ID], "duplicate query id %s", query.ID)
		queryIDs[query.ID] = true
		checkCorpusQuery(t, corpus, entries, query)
	}
}

func checkCorpusEntry(t *testing.T, entry corpusEntry) {
	t.Helper()
	require.NotEmpty(t, entry.ID)
	require.LessOrEqual(t, len(entry.ID), 256, entry.ID)
	require.Contains(t, []string{"op", "action", "connection-action", "plugin-action", "host"}, entry.Lane, entry.ID)
	require.Contains(t, []string{"read", "write", "destructive", "open-ui"}, entry.Effect, entry.ID)
	require.NotEmpty(t, entry.Title, entry.ID)
	// An action whose descriptor declares no description has no summary.
	if entry.Lane != "action" {
		require.NotEmpty(t, entry.Summary, entry.ID)
	}
	require.LessOrEqual(t, len(entry.Summary), 160, "%s: the summary cap", entry.ID)
	require.True(t, strings.HasPrefix(entry.ID, entry.Plugin+"/"), "%s: plugin %q", entry.ID, entry.Plugin)
	require.True(t, strings.HasSuffix(entry.ID, "/"+entry.Name), "%s: name %q", entry.ID, entry.Name)
	if entry.Lane == "host" {
		require.Equal(t, "omniview", entry.Plugin, entry.ID)
		require.Nil(t, entry.Resource, entry.ID)
		// The host's delete and apply have no entry: the hub runs them, and no tool is made of them.
		require.NotContains(t, []string{HostDeleteID, "omniview/resource.apply.v1"}, entry.ID)
	} else {
		require.False(t, entry.Provisional, "%s: only a host family can be planned", entry.ID)
	}
	if entry.Resource != nil && entry.Plugin == "kubernetes" {
		require.Regexp(t, `^(k8s|helm):`, entry.Resource.Type, entry.ID)
	}
	if entry.Lane == "op" {
		require.NotEmpty(t, opGroup(entry.Name), "%s: an operation the catalog does not make", entry.ID)
		// An operation's words are the host's: the corpus says what the builder says.
		made := newOpEntry(entry.Plugin, entry.Name, "", &ResourceFacet{
			Type: entry.Resource.Type, Kind: entry.Resource.Kind, Group: entry.Resource.Group,
			ShortNames: entry.Resource.ShortNames, Categories: entry.Resource.Categories, ActionsIndexed: true,
		}, entry.Keywords)
		require.Equal(t, made.Title, entry.Title, entry.ID)
		require.Equal(t, made.Summary, entry.Summary, entry.ID)
		require.Equal(t, string(made.Effect), entry.Effect, entry.ID)
		require.Equal(t, string(made.Scope), entry.Scope, entry.ID)
		require.Equal(t, resourceID(entry.Plugin, LaneOp, entry.Resource.Type, entry.Name), entry.ID)
	}
	if entry.Lane == "op" || entry.Lane == "action" {
		require.NotNil(t, entry.Resource, entry.ID)
		require.Contains(t, entry.ID, "/"+entry.Lane+"/"+entry.Resource.Type+"/", entry.ID)
	}
}

func checkCorpusQuery(t *testing.T, corpus relevanceCorpus, entries map[string]corpusEntry, query corpusQuery) {
	t.Helper()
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
		return
	}
	require.NotNil(t, query.Top1, "%s needs a top1 or expectNone", query.ID)
	require.Contains(t, entries, *query.Top1, query.ID)
	require.Contains(t, query.Top3, *query.Top1, "%s: top1 is among the top 3", query.ID)
	require.LessOrEqual(t, len(distinct(query.Top3)), 3, "%s: no scorer fits more than three entries in the first three rows", query.ID)
	// Every judged entry must meet every requireAll predicate; a key entrySatisfies does not know fails here.
	for _, id := range append(append([]string{*query.Top1}, query.Top3...), query.InResults...) {
		for key, want := range query.RequireAll {
			require.True(t, entrySatisfies(entries[id], key, want), "%s: %s does not satisfy requireAll %s=%q", query.ID, id, key, want)
		}
	}
}

// entrySatisfies reports whether an entry meets one requireAll predicate (plugin,
// effect, lane, type, category or connection; any other key is false). The
// list-valued fields (categories, connections) match by membership.
func entrySatisfies(entry corpusEntry, key, want string) bool {
	switch key {
	case "plugin":
		return entry.Plugin == want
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
