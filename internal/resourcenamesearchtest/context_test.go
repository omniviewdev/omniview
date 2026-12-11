package resourcenamesearchtest

import (
	"cmp"
	"slices"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
)

func TestContextScoreIncludesRanksSixThroughTen(t *testing.T) {
	const intendedRank = 7
	const id = "intended"
	hits := make([]namesearch.Hit, ContextRankingLimit+1)
	hits[intendedRank-1].ID = id
	j := ContextJudgment{First: id, Grades: map[string]uint8{id: 1}}
	got := j.score(namesearch.Result{Hits: hits})
	if got.FirstCorrectRank != intendedRank || got.NDCG10 != 1.0/3 {
		t.Fatalf("rank seven should earn discounted credit: %+v", got)
	}

	hits[intendedRank-1].ID, hits[ContextRankingLimit].ID = "", id
	got = j.score(namesearch.Result{Hits: hits})
	if got.FirstCorrectRank != 0 || got.NDCG10 != 0 {
		t.Fatalf("rank eleven should earn no credit: %+v", got)
	}
}

func TestContextRankingAcceptance(t *testing.T) {
	const corpusSize = 1000
	index := contextTestIndex(t, ContextCorpus(corpusSize))
	for _, judgment := range ContextJudgments() {
		t.Run(judgment.Label, func(t *testing.T) {
			baseline := index.Search(judgment.Trial(false).Query)
			contextual := index.Search(judgment.Trial(true).Query)
			if _, err := judgment.Compare(baseline, contextual); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestContextRankingPreservesEligibility(t *testing.T) {
	// Compare complete hit sets without the generated tail crowding top ten.
	index := contextTestIndex(t, contextDocuments(0))
	for _, judgment := range ContextJudgments() {
		t.Run(judgment.Label, func(t *testing.T) {
			baseline := index.Search(judgment.Trial(false).Query)
			contextual := index.Search(judgment.Trial(true).Query)
			for _, got := range []namesearch.Result{baseline, contextual} {
				if got.Limited || len(got.Hits) >= ContextRankingLimit {
					t.Fatal("eligibility check must cover the full result set")
				}
				slices.SortFunc(got.Hits, func(a, b namesearch.Hit) int { return cmp.Compare(a.ID, b.ID) })
			}
			if !slices.EqualFunc(baseline.Hits, contextual.Hits, sameMatch) {
				t.Fatalf("context changed eligible hits: baseline %+v, contextual %+v", baseline.Hits, contextual.Hits)
			}
		})
	}
}

func contextTestIndex(t *testing.T, docs []namesearch.Document) *namesearch.Index {
	t.Helper()
	index := namesearch.New()
	for _, doc := range docs {
		if !index.Upsert(doc) {
			t.Fatalf("index rejected %q", doc.ID)
		}
	}
	return index
}
