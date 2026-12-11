package namesearch_test

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	fixture "github.com/omniviewdev/omniview/internal/resourcenamesearchtest"
)

func buildSearch(t *testing.T, docs []namesearch.Document) *namesearch.Index {
	t.Helper()
	index := namesearch.New()
	for _, doc := range docs {
		if !index.Upsert(doc) {
			t.Fatalf("document %q was not indexed", doc.ID)
		}
	}
	return index
}

func TestHeldOutNameSearchQuality(t *testing.T) {
	index := buildSearch(t, fixture.Corpus(1000))
	for _, judgment := range fixture.HeldOut() {
		t.Run(judgment.Label, func(t *testing.T) {
			assertJudgment(t, judgment, index.Search(judgment.Query))
		})
	}
}

func assertJudgment(t *testing.T, judgment fixture.Judgment, result namesearch.Result) {
	t.Helper()
	if result.Limited {
		t.Fatalf("held-out query %q was incomplete", judgment.Query.Text)
	}
	if len(judgment.Grades) == 0 {
		if len(result.Hits) != 0 {
			t.Fatalf("query %q should have no matches, got %+v", judgment.Query.Text, result.Hits)
		}
		return
	}
	for _, hit := range result.Hits {
		if slices.Contains(judgment.Forbidden, hit.ID) {
			t.Errorf("query %q returned forbidden hit %q", judgment.Query.Text, hit.ID)
		}
	}
	if len(result.Hits) == 0 || result.Hits[0].ID != judgment.First {
		t.Fatalf("query %q: want %q first, got %+v", judgment.Query.Text, judgment.First, result.Hits)
	}
	if judgment.Exact && result.Hits[0].Tier != namesearch.Exact {
		t.Errorf("query %q: exact hit classified as %v", judgment.Query.Text, result.Hits[0].Tier)
	}
	rr, ndcg := fixture.Scores(result.Hits, judgment.Grades)
	if rr != 1 || ndcg < .95 {
		t.Errorf("query %q: RR@5=%.3f nDCG@5=%.3f, hits %+v", judgment.Query.Text, rr, ndcg, result.Hits)
	}
}

func TestNameSearchTopKParity(t *testing.T) {
	docs := fixture.Corpus(1000)
	index := buildSearch(t, docs)
	trials := fixture.Trace()
	for _, judgment := range fixture.HeldOut() {
		trials = append(trials, judgment.Trial)
	}
	for i := 79; i < len(docs); i += 59 {
		name := []rune(docs[i].Name)
		trials = append(trials,
			fixture.Trial{Label: fmt.Sprintf("exact-%d", i), Query: namesearch.Query{Text: string(name)}},
			fixture.Trial{Label: fmt.Sprintf("substring-%d", i), Query: namesearch.Query{Text: string(name[2:8])}},
		)
	}
	for _, trial := range trials {
		t.Run(trial.Label, func(t *testing.T) {
			for _, k := range []int{5, 20} {
				query := trial.Query
				query.Limit = k
				got := index.Search(query)
				want := namesearch.Select(query, slices.Values(docs))
				assertParity(t, query, got, want)
			}
		})
	}
}

func TestNameSearchOracleAfterMutation(t *testing.T) {
	resource := namesearch.Document{ID: "uid-a", Name: "edge-observer", Connection: "blue", Kind: "Pod", Namespace: "tools"}
	duplicate := namesearch.Document{ID: "uid-other-scope", Name: resource.Name, Connection: "red", Kind: resource.Kind, Namespace: resource.Namespace, Signals: namesearch.Signals{Usage: 100}}
	denied := resource
	denied.ID = "uid-denied"
	denied.Signals.Usage = 500
	index := buildSearch(t, []namesearch.Document{resource, duplicate, denied})
	docs := map[string]namesearch.Document{resource.ID: resource, duplicate.ID: duplicate, denied.ID: denied}
	upsert := func(doc namesearch.Document) {
		t.Helper()
		if !index.Upsert(doc) {
			t.Fatalf("upsert %q was dropped", doc.ID)
		}
		docs[doc.ID] = doc
	}
	remove := func(id string) {
		index.Remove(id)
		delete(docs, id)
	}
	assert := func(name, id string) {
		t.Helper()
		query := namesearch.Query{
			Text: "conn:blue " + name, Limit: 1,
			Allow: func(id string) bool { return id != denied.ID },
		}
		got := index.Search(query)
		assertParity(t, query, got, namesearch.Select(query, maps.Values(docs)))
		if id == "" {
			if len(got.Hits) != 0 {
				t.Fatalf("%q: deleted or unqualified hit remains: %+v", name, got.Hits)
			}
			return
		}
		if len(got.Hits) != 1 || got.Hits[0].ID != id || got.Hits[0].Tier != namesearch.Exact {
			t.Fatalf("%q: want exact %q, got %+v", name, id, got.Hits)
		}
	}
	assert(resource.Name, resource.ID)
	oldName := resource.Name
	resource.Name = "schedule-mirror"
	upsert(resource)
	assert(resource.Name, resource.ID)
	assert(oldName, "")
	remove(resource.ID)
	assert(resource.Name, "")
	resource.ID = "uid-b"
	upsert(resource)
	assert(resource.Name, resource.ID)
}

func assertParity(t *testing.T, query namesearch.Query, got, want namesearch.Result) {
	t.Helper()
	if got.Limited || want.Limited {
		t.Fatalf("%q (k=%d): small corpus should yield a complete search (index=%t, scan=%t)", query.Text, query.Limit, got.Limited, want.Limited)
	}
	if !slices.EqualFunc(got.Hits, want.Hits, func(a, b namesearch.Hit) bool {
		return a.ID == b.ID && a.Tier == b.Tier
	}) {
		t.Fatalf("%q (k=%d): index %+v; scan %+v", query.Text, query.Limit, got.Hits, want.Hits)
	}
}
