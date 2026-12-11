package resourcenamesearchtest

import (
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
)

func TestDuplicateResultEarnsNoAdditionalCredit(t *testing.T) {
	hits := []namesearch.Hit{{ID: "winner"}, {ID: "winner"}}
	rr, ndcg := Scores(hits, map[string]uint8{"winner": 3})
	if rr != 1 || ndcg != 1 {
		t.Fatalf("duplicate result inflated relevance: rr = %v, ndcg = %v", rr, ndcg)
	}
}
