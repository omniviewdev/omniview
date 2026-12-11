package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
)

func TestRecallDoesNotCreditDuplicateOrIneligibleHits(t *testing.T) {
	o := newOracle([]namesearch.Document{
		{ID: "prod/a", Name: "api-gateway", Connection: "prod"},
		{ID: "prod/b", Name: "api-gateway", Connection: "prod"},
		{ID: "dev/a", Name: "api-gateway", Connection: "dev"},
	})
	q := namesearch.Query{Text: "api-gateway", Limit: 5, Filter: namesearch.Context{Connection: "prod"}}
	want := namesearch.SelectAnalyzed(q, slices.Values(o.docs))
	got := namesearch.Result{Limited: true, Examined: 4, Hits: []namesearch.Hit{
		{ID: "prod/a", Tier: namesearch.Exact},
		{ID: "prod/a", Tier: namesearch.Exact},
		{ID: "prod/b", Tier: namesearch.NamePrefix},
		{ID: "dev/a", Tier: namesearch.Exact},
	}}
	m, failures := o.compare("gateway", q, got, want)
	if m.Recall != .5 || m.OrderedMatch || !m.Limited || m.CandidatesScored != 4 || m.OracleCandidatesScored != 2 {
		t.Fatalf("partial query report = %+v, want half recall and 4 vs 2 candidates", m)
	}
	for _, expected := range []string{`duplicate hit "prod/a"`, `ineligible hit "prod/b"`, `ineligible hit "dev/a"`} {
		if !slices.ContainsFunc(failures, func(err error) bool { return strings.Contains(err.Error(), expected) }) {
			t.Errorf("quality gates = %v, missing %s", failures, expected)
		}
	}
}

func TestCompleteRecallDoesNotExcuseIncorrectOrder(t *testing.T) {
	o := newOracle([]namesearch.Document{
		{ID: "a", Name: "api-gateway"},
		{ID: "b", Name: "api-gateway"},
	})
	q := namesearch.Query{Text: "api-gateway", Limit: 5}
	want := namesearch.SelectAnalyzed(q, slices.Values(o.docs))
	got := namesearch.Result{Examined: 2, Hits: []namesearch.Hit{want.Hits[1], want.Hits[0]}}
	m, failures := o.compare("gateway", q, got, want)
	if m.Recall != 1 || m.OrderedMatch || len(failures) == 0 {
		t.Fatalf("complete reordered query report = %+v (%v), want full recall but failed ordered parity", m, failures)
	}
}

func TestPartialRecallDoesNotExcuseIncorrectOrder(t *testing.T) {
	o := newOracle([]namesearch.Document{
		{ID: "ordinary", Name: "api-gateway"},
		{ID: "used", Name: "api-gateway", Signals: namesearch.Signals{Usage: 1}},
	})
	q := namesearch.Query{Text: "api-gateway", Limit: recallLimit}
	want := namesearch.SelectAnalyzed(q, slices.Values(o.docs))
	got := namesearch.Result{Limited: true, Hits: []namesearch.Hit{
		{ID: "ordinary", Tier: namesearch.Exact},
		{ID: "used", Tier: namesearch.Exact},
	}}
	m, failures := o.compare("gateway", q, got, want)
	if m.Recall != 1 || !slices.ContainsFunc(failures, func(err error) bool {
		return strings.Contains(err.Error(), "out-of-order hits")
	}) {
		t.Fatalf("reordered partial query report = %+v (%v), want full recall and an ordering failure", m, failures)
	}
}

func TestConnectionDiagnosticsSeparateScopeAndTopK(t *testing.T) {
	var docs []namesearch.Document
	for _, conn := range []struct {
		name  string
		count int
	}{{"prod", 3}, {"dev", 9}, {"canary", 11}} {
		for i := range conn.count {
			docs = append(docs, namesearch.Document{
				ID: fmt.Sprintf("%s/%d", conn.name, i), Name: "api-gateway", Connection: conn.name,
			})
		}
	}
	report, failures, err := measureConnections(newScan(docs), docs, 2)
	if err != nil || len(failures) != 0 {
		t.Fatalf("measure connections: %v %v", err, failures)
	}
	for conn, eligible := range map[string]int{"": 23, "prod": 3, "dev": 9} {
		at := slices.IndexFunc(report.Queries, func(m trialMetrics) bool {
			return m.Text == "api-gateway" && m.Filter.Connection == conn
		})
		if at < 0 {
			t.Errorf("no duplicate exact report for connection %q", conn)
			continue
		}
		for _, k := range []int{5, 20} {
			m := report.Queries[at].ByLimit[k]
			if m.Recall != 1 || m.Results != min(eligible, k) || m.CandidatesScored != eligible || m.Latency.Count != 2 {
				t.Errorf("connection %q top-%d = %+v, want %d results out of %d candidates and both latency samples", conn, k, m, min(eligible, k), eligible)
			}
		}
	}
}
