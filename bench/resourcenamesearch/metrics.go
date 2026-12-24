package main

import (
	"fmt"
	"runtime"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	fixture "github.com/omniviewdev/omniview/internal/resourcenamesearchtest"
)

const (
	recallLimit  = 5
	primaryLimit = 20
)

var reportedLimits = [...]int{recallLimit, primaryLimit}

type retrievalMetrics struct {
	Recall                 float64 `json:"recall"`
	OrderedMatch           bool    `json:"ordered_match"`
	Limited                bool    `json:"limited"`
	Results                int     `json:"results"`
	OracleResults          int     `json:"oracle_results"`
	CandidatesScored       int     `json:"candidates_scored"`
	OracleCandidatesScored int     `json:"oracle_candidates_scored"`
	Latency                latency `json:"latency"`
}

type trialMetrics struct {
	Label    string                   `json:"query"`
	Class    string                   `json:"class"`
	Text     string                   `json:"text"`
	Filter   namesearch.Context       `json:"filter,omitzero"`
	HasAllow bool                     `json:"has_allow,omitempty"`
	ByLimit  map[int]retrievalMetrics `json:"by_limit"`
}

func newTrialMetrics(trial fixture.Trial) trialMetrics {
	return trialMetrics{
		Label: trial.Label, Class: trial.Class, Text: trial.Query.Text, Filter: trial.Query.Filter,
		HasAllow: trial.Query.Allow != nil, ByLimit: make(map[int]retrievalMetrics, len(reportedLimits)),
	}
}

type searchOracle struct {
	docs []namesearch.CandidateDocument
	byID map[string]int
}

func newOracle(docs []namesearch.Document) searchOracle {
	o := searchOracle{
		docs: make([]namesearch.CandidateDocument, len(docs)),
		byID: make(map[string]int, len(docs)),
	}
	for i, d := range docs {
		o.byID[d.ID] = i
		o.docs[i] = namesearch.AnalyzeDocument(d)
	}
	return o
}

func (o searchOracle) evaluate(a arm, trial fixture.Trial, k int) (retrievalMetrics, []error, error) {
	q := trial.Query
	q.Limit = k
	want := namesearch.SelectAnalyzed(q, slices.Values(o.docs))
	got, err := a.search(q)
	if err != nil {
		return retrievalMetrics{}, nil, fmt.Errorf("%q top-%d: %w", trial.Label, k, err)
	}
	if want.Limited {
		return retrievalMetrics{}, nil, fmt.Errorf("oracle incomplete for %q top-%d", trial.Label, k)
	}
	outcome, failures := o.compare(trial.Label, q, got, want)
	return outcome, failures, nil
}

func (o searchOracle) compare(label string, q namesearch.Query, got, want namesearch.Result) (retrievalMetrics, []error) {
	m := retrievalMetrics{
		OrderedMatch: slices.EqualFunc(got.Hits, want.Hits, sameHit), Limited: got.Limited,
		Results: len(got.Hits), OracleResults: len(want.Hits),
		CandidatesScored: got.Examined, OracleCandidatesScored: want.Examined,
	}
	// Count each oracle hit at most once. Empty truth has nothing to miss;
	// false positives are independently rejected by ordered parity or eligibility.
	if m.OrderedMatch || len(want.Hits) == 0 {
		m.Recall = 1
	} else {
		var common int
		for _, expected := range want.Hits {
			if slices.ContainsFunc(got.Hits, func(h namesearch.Hit) bool { return sameHit(expected, h) }) {
				common++
			}
		}
		m.Recall = float64(common) / float64(len(want.Hits))
	}
	var failures []error
	if !got.Limited {
		if !m.OrderedMatch {
			failures = append(failures, fmt.Errorf("%q top-%d parity: got %v, want %v", label, q.Limit, hitIDs(got.Hits), hitIDs(want.Hits)))
		}
		return m, failures
	}
	if len(got.Hits) > q.Limit {
		failures = append(failures, fmt.Errorf("%q top-%d returned %d hits", label, q.Limit, len(got.Hits)))
	}
	var previous namesearch.Hit
	havePrevious, ordered := false, true
	seen := make(map[string]bool, len(got.Hits))
	for _, hit := range got.Hits {
		i, ok := o.byID[hit.ID]
		if !ok || seen[hit.ID] {
			failures = append(failures, fmt.Errorf("%q returned unknown or duplicate hit %q", label, hit.ID))
			continue
		}
		seen[hit.ID] = true
		verified := namesearch.SelectAnalyzed(q, slices.Values(o.docs[i:i+1]))
		if len(verified.Hits) != 1 || !sameHit(hit, verified.Hits[0]) {
			failures = append(failures, fmt.Errorf("%q returned ineligible hit %q", label, hit.ID))
			continue
		}
		current := verified.Hits[0]
		if havePrevious && namesearch.Compare(previous, current) > 0 {
			ordered = false
		}
		previous, havePrevious = current, true
	}
	if !ordered {
		failures = append(failures, fmt.Errorf("%q top-%d returned out-of-order hits", label, q.Limit))
	}
	return m, failures
}

func timeTrace(a arm, trace []fixture.Trial, rounds, limit int, samples []sample) ([]sample, error) {
	for round := range rounds {
		for i := range trace {
			trial := trace[(i+round*5)%len(trace)]
			trial.Query.Limit = limit
			s, err := timedQuery(a, trial)
			if err != nil {
				return nil, fmt.Errorf("timing %q: %w", trial.Label, err)
			}
			samples = append(samples, s)
		}
	}
	return samples, nil
}

func measureWarmQueries(a arm, trace []fixture.Trial, rounds, limit int) ([]sample, phaseCost, error) {
	samples := make([]sample, 0, rounds*len(trace))
	var cost phaseCost
	for _, t := range trace {
		t.Query.Limit = limit
		if _, err := a.search(t.Query); err != nil {
			return nil, cost, err
		}
	}
	runtime.GC()
	warm := startPhase()
	samples, err := timeTrace(a, trace, rounds, limit, samples)
	if err == nil {
		cost = warm.finish(len(samples))
	}
	return samples, cost, err
}

func attachLatency(out []trialMetrics, samples []sample, limit int) {
	times := make(map[string][]int64, len(out))
	for _, s := range samples {
		times[s.Label] = append(times[s.Label], s.NS)
	}
	for _, t := range out {
		m := t.ByLimit[limit]
		m.Latency = percentiles(times[t.Label])
		t.ByLimit[limit] = m
	}
}

func measureQueries(a arm, trace []fixture.Trial, out []trialMetrics, rounds, limit int) error {
	samples, err := timeTrace(a, trace, rounds, limit, make([]sample, 0, rounds*len(trace)))
	if err == nil {
		attachLatency(out, samples, limit)
	}
	return err
}

type connectionMetrics struct {
	Documents map[string]int `json:"documents_by_connection"`
	Queries   []trialMetrics `json:"queries"`
}

func connectionTrace() []fixture.Trial {
	// All scopes use the same corpus, text, and ranking rules. Compare a hot
	// exact-name family, a broad prefix, and its more selective extension.
	var trials []fixture.Trial
	for _, text := range []string{"api-gateway", "api", "api-gateway-can"} {
		for _, conn := range []string{"", "prod", "dev"} {
			class, label := "global", text+"/global"
			if conn != "" {
				class, label = "hard-scope", text+"/"+conn
			}
			trials = append(trials, fixture.Trial{
				Label: label, Class: class,
				Query: namesearch.Query{Text: text, Filter: namesearch.Context{Connection: conn}},
			})
		}
	}
	return trials
}

func measureConnections(a arm, docs []namesearch.Document, rounds int) (connectionMetrics, []error, error) {
	trace := connectionTrace()
	queries, failures, err := newOracle(docs).evaluateTrace(a, trace)
	if err != nil {
		return connectionMetrics{}, nil, err
	}
	out := connectionMetrics{Documents: make(map[string]int), Queries: queries}
	for _, d := range docs {
		out.Documents[d.Connection]++
	}
	for _, k := range reportedLimits {
		if err := measureQueries(a, trace, out.Queries, rounds, k); err != nil {
			return out, failures, err
		}
	}
	return out, failures, nil
}

func (o searchOracle) evaluateTrace(a arm, trace []fixture.Trial) ([]trialMetrics, []error, error) {
	out := make([]trialMetrics, len(trace))
	var failures []error
	for i, trial := range trace {
		out[i] = newTrialMetrics(trial)
		for _, k := range reportedLimits {
			m, errs, err := o.evaluate(a, trial, k)
			if err != nil {
				return out, failures, err
			}
			failures = append(failures, errs...)
			out[i].ByLimit[k] = m
		}
	}
	return out, failures, nil
}

type phaseCost struct {
	Operations     int    `json:"operations"`
	WallNS         int64  `json:"wall_ns"`
	CPUNS          *int64 `json:"cpu_ns,omitempty"`
	AllocatedBytes uint64 `json:"allocated_bytes"`
	Allocations    uint64 `json:"allocations"`
}

type phaseTimer struct {
	wall      time.Time
	cpuNS     int64
	cpuOK     bool
	allocated uint64
	mallocs   uint64
	heapAlloc uint64
}

func startPhase() phaseTimer {
	m := memory()
	cpu, ok := processCPU()
	return phaseTimer{
		wall: time.Now(), cpuNS: cpu, cpuOK: ok,
		allocated: m.TotalAlloc, mallocs: m.Mallocs, heapAlloc: m.HeapAlloc,
	}
}

func (p phaseTimer) finish(operations int) phaseCost {
	wall := time.Since(p.wall).Nanoseconds()
	cpu, ok := processCPU()
	m := memory()
	cost := phaseCost{Operations: operations, WallNS: wall, AllocatedBytes: m.TotalAlloc - p.allocated, Allocations: m.Mallocs - p.mallocs}
	// Process user + system CPU includes all engine threads and GC, and may
	// exceed elapsed wall time. Do not substitute wall time if unavailable.
	if ok && p.cpuOK {
		elapsed := cpu - p.cpuNS
		cost.CPUNS = &elapsed
	}
	return cost
}

func measureUpdates(a arm, docs []namesearch.Document, costs map[string]phaseCost) error {
	// Time writes in batches so CPU accounting need not resolve one update.
	// Use existing rows spread across the corpus and prepare changes untimed.
	const batchSize = 128
	var updates [batchSize]namesearch.Document
	for i := range updates {
		d := docs[i*len(docs)/batchSize]
		d.Signals.Usage++
		updates[i] = d
	}
	for _, phase := range []string{"signal_upserts", "rename_upserts"} {
		if phase == "rename_upserts" {
			for i := range updates {
				updates[i].Name += "-bench-revision"
			}
		}
		runtime.GC()
		start := startPhase()
		for _, d := range updates {
			if err := a.upsert(d); err != nil {
				return fmt.Errorf("%s: %w", phase, err)
			}
		}
		costs[phase] = start.finish(len(updates))
	}
	return nil
}
