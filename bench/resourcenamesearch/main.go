// The resource-name comparison runs from this directory:
//
//	GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=2 go run -mod=readonly . -short
//
// Omit -short for 1k, 20k, and 100k. Use -size, -rounds, and -raw for longer
// or focused runs. Each arm and size gets a fresh process and emits one JSON row.
// Each row preserves the fixed trace and adds top-5/top-20 query diagnostics,
// global versus connection-scoped trials, and process resource costs by phase.
// Resource costs are phase totals; divide by operations for per-operation cost.
// Retained heap is Go heap above the loaded corpus after GC, not process RSS.
//
// To compare name ranking profiles on one shared Go index:
//
//	GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=2 go run -mod=readonly . -context-ranking -short
//	GOWORK=off GOTOOLCHAIN=local GOMAXPROCS=2 go run -mod=readonly . -context-ranking -size=100000 -rounds=64
//
// Reference 100k run: Go 1.27.4 on darwin/arm64, GOMAXPROCS=2, 64 rounds.
// Both profiles use the same corpus with no usage or recency signals. Arrows
// show baseline → context. Candidate counts are identical for both profiles.
//
//	Trace                    First correct rank  NDCG@10         p95 (µs)       Candidates
//	Duplicate name           4 → 1               .708 → 1.000    1.63 → 1.83      9
//	Broad prefix             2 → 1               .710 → .917    57.88 → 66.29    10
//	Same-tier typo           2 → 1               .710 → 1.000    1.63 → 1.63      2
//	Strict filter            1 → 1              1.000 → 1.000    1.50 → 1.50      1
//	Exact vs local typo      1 → 1              1.000 → 1.000    1.38 → 1.58      2
//	Absent context           1 → 1               .991 → .991     1.88 → 1.88      9
//
// Mean NDCG@10 was .853 → .985. Overall p95 was 55.83 → 59.71 µs.
// Both profiles averaged 5.5 candidates, 5.83 allocations, and 6,078.67 bytes
// per query. The shared index retained 99,129,008 bytes above the corpus.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	fixture "github.com/omniviewdev/omniview/internal/resourcenamesearchtest"
)

type arm interface {
	search(namesearch.Query) (namesearch.Result, error)
	upsert(namesearch.Document) error
	remove(string) error
}

type indexed struct{ *namesearch.Index }

func (a indexed) search(q namesearch.Query) (namesearch.Result, error) { return a.Search(q), nil }
func (a indexed) upsert(d namesearch.Document) error {
	if !a.Upsert(d) {
		return fmt.Errorf("index rejected %q", d.ID)
	}
	return nil
}
func (a indexed) remove(id string) error {
	a.Remove(id)
	return nil
}

func buildIndexed(docs []namesearch.Document) (indexed, error) {
	a := indexed{namesearch.New()}
	for _, d := range docs {
		if err := a.upsert(d); err != nil {
			return indexed{}, err
		}
	}
	return a, nil
}

type scanEntry struct {
	id       string
	prepared namesearch.CandidateDocument
}

type scan struct {
	mu   sync.RWMutex
	docs []scanEntry
	byID map[string]int
}

func newScan(docs []namesearch.Document) *scan {
	a := &scan{docs: make([]scanEntry, len(docs), len(docs)+1), byID: make(map[string]int, len(docs))}
	for i, d := range docs {
		a.docs[i] = scanEntry{d.ID, namesearch.AnalyzeDocument(d)}
		a.byID[d.ID] = i
	}
	return a
}

func (a *scan) search(q namesearch.Query) (namesearch.Result, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return namesearch.SelectAnalyzed(q, func(yield func(namesearch.CandidateDocument) bool) {
		for _, d := range a.docs {
			if !yield(d.prepared) {
				return
			}
		}
	}), nil
}

func (a *scan) upsert(d namesearch.Document) error {
	entry := scanEntry{d.ID, namesearch.AnalyzeDocument(d)}
	a.mu.Lock()
	defer a.mu.Unlock()
	if i, ok := a.byID[d.ID]; ok {
		a.docs[i] = entry
	} else {
		a.byID[d.ID] = len(a.docs)
		a.docs = append(a.docs, entry)
	}
	return nil
}

func (a *scan) remove(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if i, ok := a.byID[id]; ok {
		end := len(a.docs) - 1
		a.docs[i] = a.docs[end]
		a.byID[a.docs[i].id] = i
		a.docs[end] = scanEntry{}
		a.docs = a.docs[:end]
		delete(a.byID, id)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	short := flag.Bool("short", false, "1,000 documents and two rounds")
	size := flag.Int("size", 0, "one corpus size: 1000, 20000, or 100000 (default: all)")
	const maxRounds = 1000
	rounds := flag.Int("rounds", 0, "number of timed trace and mutation rounds (0 uses the default)")
	raw := flag.Bool("raw", false, "include individual warm and mixed query samples")
	engine := flag.String("arm", "", "run just one arm: scan, go, or bleve")
	contextRanking := flag.Bool("context-ranking", false, "compare Go ranking profiles on the same judged trace and index")
	flag.Parse()

	sizes := []int{1000, 20000, 100000}
	arms := []string{"scan", "go", "bleve"}
	if *size != 0 && !slices.Contains(sizes, *size) {
		return errors.New("-size must be 1000, 20000, or 100000")
	}
	if *rounds < 0 || *rounds > maxRounds {
		return fmt.Errorf("-rounds must be between 0 and %d", maxRounds)
	}
	if *rounds == 0 {
		*rounds = 8
		if *short {
			*rounds = 2
		}
	}
	if *size != 0 {
		sizes = []int{*size}
	} else if *short {
		sizes = sizes[:1]
	}
	if *contextRanking {
		if *engine != "" || len(sizes) != 1 {
			return errors.New("-context-ranking requires one corpus size (-short or -size) without -arm")
		}
		return benchmarkContextRanking(sizes[0], *rounds, *raw)
	}
	if *engine != "" {
		if !slices.Contains(arms, *engine) || len(sizes) != 1 {
			return errors.New("-arm requires scan, go, or bleve and one corpus size (-short or -size)")
		}
		return benchmark(*engine, sizes[0], *rounds, *raw)
	}

	self, err := os.Executable()
	if err != nil {
		return err
	}
	var failures error
	for i, n := range sizes {
		for j := range arms {
			name := arms[(i+j)%len(arms)]
			cmd := exec.Command(self, "-arm="+name, "-size="+strconv.Itoa(n), "-rounds="+strconv.Itoa(*rounds), "-raw="+strconv.FormatBool(*raw))
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				failures = errors.Join(failures, fmt.Errorf("%s/%d: %w", name, n, err))
			}
		}
	}
	return failures
}

type latency struct {
	Count int   `json:"count"`
	P50NS int64 `json:"p50_ns"`
	P95NS int64 `json:"p95_ns"`
	P99NS int64 `json:"p99_ns"`
}

func percentiles(samples []int64) latency {
	if len(samples) == 0 {
		return latency{}
	}
	slices.Sort(samples)
	at := func(q float64) int64 { return samples[int(math.Ceil(q*float64(len(samples))))-1] }
	return latency{len(samples), at(.50), at(.95), at(.99)}
}

type sample struct {
	Label    string `json:"query"`
	Class    string `json:"class"`
	NS       int64  `json:"ns"`
	Examined int    `json:"examined"`
	Limited  bool   `json:"limited"`
}

type queryMetrics struct {
	Latency    latency            `json:"latency"`
	ByClass    map[string]latency `json:"latency_by_class"`
	Examined   float64            `json:"mean_examined"`
	Incomplete float64            `json:"incomplete_fraction"`
	Samples    []sample           `json:"samples,omitempty"`
}

func summarize(samples []sample, raw bool) queryMetrics {
	times := make([]int64, 0, len(samples))
	groups := make(map[string][]int64)
	out := queryMetrics{ByClass: make(map[string]latency)}
	for _, s := range samples {
		times = append(times, s.NS)
		groups[s.Class] = append(groups[s.Class], s.NS)
		out.Examined += float64(s.Examined)
		if s.Limited {
			out.Incomplete++
		}
	}
	out.Latency = percentiles(times)
	out.Examined /= float64(len(samples))
	out.Incomplete /= float64(len(samples))
	for class, ts := range groups {
		out.ByClass[class] = percentiles(ts)
	}
	if raw {
		out.Samples = samples
	}
	return out
}

type judgmentMetrics struct {
	Judged             int     `json:"judged"`
	Exact              int     `json:"exact"`
	ExactTopOne        int     `json:"exact_top_one"`
	Misses             int     `json:"misses"`
	FalseHits          int     `json:"false_hit_queries"`
	Limited            int     `json:"limited"`
	IncompleteFraction float64 `json:"incomplete_fraction"`
	MRR5               float64 `json:"mrr_at_5"`
	NDCG5              float64 `json:"ndcg_at_5"`
}

type parityMetrics struct {
	Complete           int     `json:"complete"`
	Limited            int     `json:"limited"`
	IncompleteFraction float64 `json:"incomplete_fraction"`
	LimitedRecall      float64 `json:"limited_mean_recall"`
}

type verification struct {
	parity   map[int]*parityMetrics
	judged   map[string]*judgmentMetrics
	failures []error
	trace    []trialMetrics
}

func verify(a arm, docs []namesearch.Document, trace []fixture.Trial) (verification, error) {
	parity := map[int]*parityMetrics{recallLimit: {}, primaryLimit: {}}
	judged := make(map[string]*judgmentMetrics)
	var failures []error
	oracle := newOracle(docs)
	traceMetrics := make([]trialMetrics, len(trace))
	judgments := fixture.HeldOut()
	trials := make([]fixture.Trial, 0, len(trace)+len(judgments)+4)
	trials = append(trials, trace...)
	for _, j := range judgments {
		trials = append(trials, j.Trial)
	}
	for _, i := range []int{len(docs) - 1, len(docs) / 2, len(docs) / 3, 47} {
		if i%11 == 0 {
			i++ // Generated duplicate-name family; the exact gate needs a unique name.
		}
		d := docs[i]
		j := fixture.Judgment{
			Trial: fixture.Trial{Label: d.ID, Class: "scale-exact", Query: namesearch.Query{Text: d.Name, Limit: primaryLimit}},
			Exact: true, First: d.ID, Grades: map[string]uint8{d.ID: 3},
		}
		trials = append(trials, j.Trial)
		judgments = append(judgments, j)
	}
	for i, trial := range trials {
		if i < len(trace) {
			traceMetrics[i] = newTrialMetrics(trial)
		}
		for _, k := range reportedLimits {
			outcome, errs, err := oracle.evaluate(a, trial, k)
			if err != nil {
				return verification{}, err
			}
			failures = append(failures, errs...)
			if i < len(trace) {
				traceMetrics[i].ByLimit[k] = outcome
			}
			m := parity[k]
			if outcome.Limited {
				m.Limited++
				m.LimitedRecall += outcome.Recall
			} else {
				m.Complete++
			}
		}
	}
	for _, m := range parity {
		m.IncompleteFraction = float64(m.Limited) / float64(m.Complete+m.Limited)
		if m.Limited != 0 {
			m.LimitedRecall /= float64(m.Limited)
		}
	}
	for _, j := range judgments {
		m := judged[j.Class]
		if m == nil {
			m = &judgmentMetrics{}
			judged[j.Class] = m
		}
		got, err := a.search(j.Query)
		if err != nil {
			return verification{}, fmt.Errorf("judgment %q: %w", j.Label, err)
		}
		// A partial result is observable separately from its returned ranking.
		if got.Limited {
			m.Limited++
		}
		if len(j.Grades) == 0 {
			m.Misses++
			if len(got.Hits) != 0 {
				m.FalseHits++
				failures = append(failures, fmt.Errorf("unexpected hits for %q: %v", j.Label, hitIDs(got.Hits)))
			}
			continue
		}
		m.Judged++
		rr, ndcg := fixture.Scores(got.Hits, j.Grades)
		m.MRR5 += rr
		m.NDCG5 += ndcg
		if len(got.Hits) == 0 || got.Hits[0].ID != j.First || rr != 1 || ndcg < .95 {
			failures = append(failures, fmt.Errorf("%q: want %q first with RR@5=1 and nDCG@5≥.95; got %v (%.3f, %.3f)", j.Label, j.First, hitIDs(got.Hits), rr, ndcg))
		}
		if j.Exact {
			m.Exact++
			if len(got.Hits) > 0 && got.Hits[0].ID == j.First && got.Hits[0].Tier == namesearch.Exact {
				m.ExactTopOne++
			} else {
				failures = append(failures, fmt.Errorf("%q: expected exact %q first, got %v", j.Label, j.First, hitIDs(got.Hits)))
			}
		}
		for _, hit := range got.Hits {
			if slices.Contains(j.Forbidden, hit.ID) {
				failures = append(failures, fmt.Errorf("%q: forbidden hit %q", j.Label, hit.ID))
			}
		}
	}
	for _, m := range judged {
		m.IncompleteFraction = float64(m.Limited) / float64(m.Judged+m.Misses)
		if m.Judged != 0 {
			m.MRR5 /= float64(m.Judged)
			m.NDCG5 /= float64(m.Judged)
		}
	}
	return verification{parity: parity, judged: judged, failures: failures, trace: traceMetrics}, nil
}

func sameHit(a, b namesearch.Hit) bool { return a.ID == b.ID && a.Tier == b.Tier }

func hitIDs(hits []namesearch.Hit) []string {
	ids := make([]string, len(hits))
	for i, hit := range hits {
		ids[i] = hit.ID + ":" + string(hit.Tier)
	}
	return ids
}

func timedQuery(a arm, trial fixture.Trial) (sample, error) {
	start := time.Now()
	result, err := a.search(trial.Query)
	return sample{trial.Label, trial.Class, time.Since(start).Nanoseconds(), result.Examined, result.Limited}, err
}

type mutationMetrics struct {
	Write   latency `json:"write"`
	Visible latency `json:"write_and_first_verified_search"`
}

type mutationTimeline struct {
	write, visible []int64
}

type mixedSamples struct {
	readers   []sample
	mutations map[string]mutationTimeline
}

func (s mixedSamples) mutationMetrics() map[string]mutationMetrics {
	out := make(map[string]mutationMetrics, len(s.mutations))
	for label, timeline := range s.mutations {
		out[label] = mutationMetrics{percentiles(timeline.write), percentiles(timeline.visible)}
	}
	return out
}

func mixed(a arm, trace []fixture.Trial, rounds int) (mixedSamples, error) {
	type reply struct {
		sample sample
		err    error
	}
	requests := make(chan fixture.Trial)
	responses := make(chan reply, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for q := range requests {
			s, err := timedQuery(a, q)
			responses <- reply{s, err}
		}
	}()
	defer func() {
		close(requests)
		<-done
	}()

	out := mixedSamples{mutations: make(map[string]mutationTimeline)}
	q := func(name string) namesearch.Query {
		return namesearch.Query{Text: "conn:bench-mutations " + name, Limit: primaryLimit}
	}
	check := func(q namesearch.Query, id string) error {
		got, err := a.search(q)
		if err != nil {
			return err
		}
		if !got.Limited && ((id == "" && len(got.Hits) == 0) || (len(got.Hits) == 1 && got.Hits[0].ID == id && got.Hits[0].Tier == namesearch.Exact)) {
			return nil
		}
		return fmt.Errorf("mutation query %q: want %q, got %v (limited %t)", q.Text, id, hitIDs(got.Hits), got.Limited)
	}
	do := func(label string, change func() error, query namesearch.Query, id string) error {
		trial := trace[len(out.readers)%len(trace)]
		trial.Query.Limit = primaryLimit
		requests <- trial
		start := time.Now()
		err := change()
		elapsed := time.Since(start).Nanoseconds()
		if err == nil {
			err = check(query, id)
		}
		lag := time.Since(start).Nanoseconds()
		read := <-responses
		if err != nil || read.err != nil {
			return errors.Join(err, read.err)
		}
		out.readers = append(out.readers, read.sample)
		timeline := out.mutations[label]
		timeline.write = append(timeline.write, elapsed)
		timeline.visible = append(timeline.visible, lag)
		out.mutations[label] = timeline
		return nil
	}
	for i := range rounds {
		before := namesearch.Document{ID: "old-" + strconv.Itoa(i), Name: "journal-bridge", Connection: "bench-mutations", Plugin: "cluster", Kind: "Job", Namespace: "ops"}
		after := before
		after.Name = "archive-transport"
		replacement := after
		replacement.ID = "new-" + strconv.Itoa(i)
		if err := do("insert", func() error { return a.upsert(before) }, q(before.Name), before.ID); err != nil {
			return mixedSamples{}, err
		}
		if err := do("rename", func() error { return a.upsert(after) }, q(after.Name), after.ID); err != nil {
			return mixedSamples{}, err
		}
		if err := check(q(before.Name), ""); err != nil {
			return mixedSamples{}, err
		}
		if err := do("delete", func() error { return a.remove(after.ID) }, q(after.Name), ""); err != nil {
			return mixedSamples{}, err
		}
		if err := do("recreate", func() error { return a.upsert(replacement) }, q(after.Name), replacement.ID); err != nil {
			return mixedSamples{}, err
		}
		if err := a.remove(replacement.ID); err != nil {
			return mixedSamples{}, err
		}
	}
	return out, nil
}

func memory() runtime.MemStats {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m
}

func benchmarkMetadata(name string, docs []namesearch.Document, rounds int) (map[string]any, error) {
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	for _, d := range docs {
		if err := enc.Encode(d); err != nil {
			return nil, err
		}
	}
	metadata := map[string]any{
		"arm": name, "documents": len(docs), "rounds": rounds, "seed": fixture.Seed,
		"corpus_sha256": fmt.Sprintf("%x", hash.Sum(nil)), "go": runtime.Version(),
		"os": runtime.GOOS, "arch": runtime.GOARCH, "logical_cpus": runtime.NumCPU(), "gomaxprocs": runtime.GOMAXPROCS(0),
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" || setting.Key == "vcs.modified" {
				metadata[setting.Key] = setting.Value
			}
		}
		for _, dep := range info.Deps {
			if dep.Path == "github.com/blevesearch/bleve/v2" {
				metadata["bleve"] = dep.Version
			}
		}
	}
	return metadata, nil
}

func benchmark(name string, size, rounds int, raw bool) error {
	docs, trace := fixture.Corpus(size), fixture.Trace()
	metadata, err := benchmarkMetadata(name, docs, rounds)
	if err != nil {
		return err
	}
	runtime.GC()
	build := startPhase()
	var a arm
	switch name {
	case "scan":
		a = newScan(docs)
	case "go":
		a, err = buildIndexed(docs)
		if err != nil {
			return err
		}
	case "bleve":
		candidate, buildErr := newBleve(docs)
		if buildErr != nil {
			return buildErr
		}
		defer candidate.index.Close()
		a = candidate
	}
	buildCost := build.finish(size)
	metadata["build_ns"] = buildCost.WallNS
	metadata["build_allocated_bytes"] = buildCost.AllocatedBytes
	runtime.GC()
	retained := int64(memory().HeapAlloc) - int64(build.heapAlloc)
	metadata["retained_go_heap_over_corpus_bytes"] = retained
	metadata["retained_go_heap_bytes_per_document"] = float64(retained) / float64(size)
	firstTrial := trace[0]
	firstTrial.Query.Limit = primaryLimit
	first, err := timedQuery(a, firstTrial)
	if err != nil {
		return err
	}
	metadata["first_search_ns"] = first.NS
	report, err := verify(a, docs, trace)
	if err != nil {
		return err
	}
	metadata["ordered_parity"] = report.parity
	metadata["quality_by_class"] = report.judged
	costs := map[string]phaseCost{"build_documents": buildCost}
	metadata["resource_cost"] = costs

	err = func() error {
		samples, warmCost, warmErr := measureWarmQueries(a, trace, rounds, primaryLimit)
		if warmErr != nil {
			return warmErr
		}
		costs["warm_queries"] = warmCost
		metadata["warm_bytes_per_query"] = float64(warmCost.AllocatedBytes) / float64(len(samples))
		metadata["warm_allocs_per_query"] = float64(warmCost.Allocations) / float64(len(samples))
		metadata["warm"] = summarize(samples, raw)

		mixedPhase := startPhase()
		mixedRun, err := mixed(a, trace, rounds)
		if err != nil {
			return err
		}
		costs["mixed_rounds_including_validation"] = mixedPhase.finish(rounds)
		metadata["mixed_reads"] = summarize(mixedRun.readers, raw)
		metadata["mutations"] = mixedRun.mutationMetrics()

		if err := measureQueries(a, trace, report.trace, rounds, recallLimit); err != nil {
			return err
		}
		attachLatency(report.trace, samples, primaryLimit)
		metadata["trace_by_query"] = report.trace
		multi, failures, err := measureConnections(a, docs, rounds)
		report.failures = append(report.failures, failures...)
		if err != nil {
			return err
		}
		metadata["multi_connection"] = multi
		return measureUpdates(a, docs, costs)
	}()
	metadata["quality_thresholds_passed"] = err == nil && len(report.failures) == 0
	if len(report.failures) > 0 {
		failures := make([]string, len(report.failures))
		for i, failure := range report.failures {
			failures[i] = failure.Error()
		}
		metadata["quality_failures"] = failures
	}
	return errors.Join(errors.Join(report.failures...), err, json.NewEncoder(os.Stdout).Encode(metadata))
}
