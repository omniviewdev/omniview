package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"

	fixture "github.com/omniviewdev/omniview/internal/resourcenamesearchtest"
)

type contextTrialMetrics struct {
	fixture.ContextJudgment
	fixture.ContextComparison
}

type contextProfileMetrics struct {
	Warm           queryMetrics `json:"warm"`
	BytesPerQuery  float64      `json:"bytes_per_query"`
	AllocsPerQuery float64      `json:"allocs_per_query"`
}

func compareContextRanking(a indexed, judgments []fixture.ContextJudgment) ([]contextTrialMetrics, error) {
	quality := make([]contextTrialMetrics, len(judgments))
	var failures error
	for i, j := range judgments {
		baseline := a.Search(j.Trial(false).Query)
		contextual := a.Search(j.Trial(true).Query)
		m, err := j.Compare(baseline, contextual)
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("%q: %w", j.Label, err))
		}
		quality[i] = contextTrialMetrics{ContextJudgment: j, ContextComparison: m}
	}
	return quality, failures
}

func measureContextProfile(a indexed, judgments []fixture.ContextJudgment, contextual bool, rounds int, raw bool) (contextProfileMetrics, error) {
	trace := make([]fixture.Trial, len(judgments))
	for i, j := range judgments {
		trace[i] = j.Trial(contextual)
	}
	samples, cost, err := measureWarmQueries(a, trace, rounds, fixture.ContextRankingLimit)
	if err != nil {
		return contextProfileMetrics{}, err
	}
	return contextProfileMetrics{
		Warm: summarize(samples, raw), BytesPerQuery: float64(cost.AllocatedBytes) / float64(len(samples)),
		AllocsPerQuery: float64(cost.Allocations) / float64(len(samples)),
	}, nil
}

func benchmarkContextRanking(size, rounds int, raw bool) error {
	docs := fixture.ContextCorpus(size)
	metadata, err := benchmarkMetadata("context-ranking", docs, rounds)
	if err != nil {
		return err
	}
	runtime.GC()
	build := startPhase()
	a, err := buildIndexed(docs)
	if err != nil {
		return err
	}
	buildCost := build.finish(size)
	runtime.GC()
	retained := float64(memory().HeapAlloc) - float64(build.heapAlloc)
	runtime.KeepAlive(docs)
	metadata["build"] = buildCost
	metadata["shared_retained_go_heap_over_corpus_bytes"] = retained
	metadata["shared_retained_go_heap_bytes_per_document"] = retained / float64(size)
	metadata["limit"] = fixture.ContextRankingLimit

	judgments := fixture.ContextJudgments()
	baseline, err := measureContextProfile(a, judgments, false, rounds, raw)
	if err != nil {
		return err
	}
	contextual, err := measureContextProfile(a, judgments, true, rounds, raw)
	if err != nil {
		return err
	}
	metadata["baseline"] = baseline
	metadata["contextual"] = contextual
	quality, qualityErr := compareContextRanking(a, judgments)
	metadata["trace"] = quality
	metadata["quality_thresholds_passed"] = qualityErr == nil
	if qualityErr != nil {
		metadata["quality_failures"] = qualityErr.Error()
	}
	return errors.Join(qualityErr, json.NewEncoder(os.Stdout).Encode(metadata))
}
