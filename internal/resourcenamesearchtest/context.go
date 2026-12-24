package resourcenamesearchtest

import (
	"fmt"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"

	_ "embed"
)

//go:embed testdata/context_resources.json
var contextResourceFixture []byte

//go:embed testdata/context_judgments.json
var contextJudgmentFixture []byte

// ContextRankingLimit is the common cutoff for both ranking profiles.
const ContextRankingLimit = 10

func contextDocuments(capacity int) []namesearch.Document {
	docs := decodeFixture(resourceFixture, make([]namesearch.Document, 0, capacity))
	return append(docs, decodeFixture(contextResourceFixture, []namesearch.Document(nil))...)
}

// ContextCorpus augments the shared corpus with hand-authored ambiguous names.
// Clear other ranking signals so the profiles differ only in active context.
func ContextCorpus(size int) []namesearch.Document {
	docs := fillCorpus(size, contextDocuments(size))
	var noSignals namesearch.Signals
	for i := range docs {
		docs[i].Signals = noSignals
	}
	return docs
}

// ContextJudgment describes one intent held fixed across both profiles.
// Eligible, when set, lists every eligible hit independently of rank.
type ContextJudgment struct {
	Label    string                 `json:"label"`
	Intent   string                 `json:"intent"`
	Text     string                 `json:"text"`
	Filter   namesearch.Context     `json:"filter,omitzero"`
	Active   namesearch.HostContext `json:"active,omitzero"`
	First    string                 `json:"first"`
	Tier     namesearch.Tier        `json:"tier"`
	Grades   map[string]uint8       `json:"grades"`
	Improve  bool                   `json:"improve"`
	Eligible []string               `json:"eligible,omitempty"`
}

// ContextJudgments returns the independently graded context trace.
func ContextJudgments() []ContextJudgment {
	return decodeFixture(contextJudgmentFixture, []ContextJudgment(nil))
}

// Trial changes only the ranking profile and active context.
func (j ContextJudgment) Trial(contextual bool) Trial {
	var q namesearch.Query
	q.Text, q.Filter, q.Limit = j.Text, j.Filter, ContextRankingLimit
	if contextual {
		q.Profile, q.HostContext = namesearch.HostContextProfile, j.Active
	}
	return Trial{Label: j.Label, Class: j.Label, Query: q}
}

// ContextScore gives the intended resource's rank (zero if outside top ten)
// and the overall quality of the ranking according to the graded alternatives.
type ContextScore struct {
	FirstCorrectRank int     `json:"first_correct_rank"`
	NDCG10           float64 `json:"ndcg_at_10"`
	CandidatesScored int     `json:"candidates_scored"`
	Limited          bool    `json:"limited"`
}

// ContextComparison records quality scores before and after applying context.
type ContextComparison struct {
	Baseline   ContextScore `json:"baseline"`
	Contextual ContextScore `json:"contextual"`
}

func (j ContextJudgment) score(result namesearch.Result) ContextScore {
	hits := result.Hits[:min(ContextRankingLimit, len(result.Hits))]
	rank := slices.IndexFunc(hits, func(hit namesearch.Hit) bool { return hit.ID == j.First }) + 1
	_, ndcg := scoresAt(hits, j.Grades, ContextRankingLimit)
	return ContextScore{FirstCorrectRank: rank, NDCG10: ndcg, CandidatesScored: result.Examined, Limited: result.Limited}
}

// Compare scores both profiles against the same judgments and checks that the
// expected gains do not cost eligibility, exact matches, or neutral ordering.
func (j ContextJudgment) Compare(baseline, contextual namesearch.Result) (ContextComparison, error) {
	m := ContextComparison{Baseline: j.score(baseline), Contextual: j.score(contextual)}
	switch {
	case baseline.Limited || contextual.Limited:
		return m, fmt.Errorf("incomplete results: baseline %t, contextual %t", baseline.Limited, contextual.Limited)
	case m.Contextual.FirstCorrectRank != 1:
		return m, fmt.Errorf("want %q first, got rank %d", j.First, m.Contextual.FirstCorrectRank)
	case contextual.Hits[0].Tier != j.Tier:
		return m, fmt.Errorf("want %q in tier %q, got %q", j.First, j.Tier, contextual.Hits[0].Tier)
	case !j.hasEligibleHits(baseline.Hits) || !j.hasEligibleHits(contextual.Hits):
		return m, fmt.Errorf("expected only eligible hits %v", j.Eligible)
	case j.Improve && (m.Baseline.FirstCorrectRank == 1 || m.Contextual.NDCG10 <= m.Baseline.NDCG10):
		return m, fmt.Errorf("expected better rank and nDCG@10 with context: %+v", m)
	case !j.Improve && !slices.EqualFunc(baseline.Hits, contextual.Hits, sameMatch):
		return m, fmt.Errorf("ranking changed for neutral intent %q", j.Intent)
	}
	return m, nil
}

func (j ContextJudgment) hasEligibleHits(hits []namesearch.Hit) bool {
	if len(j.Eligible) == 0 {
		return true
	}
	if len(hits) != len(j.Eligible) {
		return false
	}
	for _, id := range j.Eligible {
		if !slices.ContainsFunc(hits, func(hit namesearch.Hit) bool { return hit.ID == id }) {
			return false
		}
	}
	return true
}

// sameMatch ignores ranking attributes while comparing result identity and tier.
func sameMatch(a, b namesearch.Hit) bool {
	return a.ID == b.ID && a.Tier == b.Tier
}
