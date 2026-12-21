package diagnostics

import (
	"encoding/json"
	"fmt"
	"sort"
)

func pointKey(name string, p Point) string {
	data, _ := json.Marshal(p.Attributes)
	return name + string(data)
}

func newComparison(m Metric, p Point, reason endpointReason) MetricComparison {
	var result MetricComparison
	result.Name, result.Unit, result.Kind = m.Name, m.Unit, m.Kind
	result.Attributes = p.Attributes
	result.Valid, result.Warning = reason == "", string(reason)
	return result
}

func summarize(c Capture) (map[string]MetricComparison, bool) {
	out := map[string]MetricComparison{}
	if len(c.Samples) < 2 {
		return out, false
	}
	first, last := c.Samples[0], c.Samples[len(c.Samples)-1]
	seconds := last.ElapsedSeconds - first.ElapsedSeconds
	continuous := true
	walkEndpoints(first, last, func(key string, m Metric, a, p Point, reason endpointReason) {
		if reason == missing {
			p = a
		}
		v := newComparison(m, p, reason)
		switch {
		case !v.Valid:
			continuous = false
		case m.Kind == kindCounter:
			v.Semantics = "endpoint increase per second"
			if seconds <= 0 {
				v.Valid = false
				v.Warning = "nonpositive sample interval"
			} else {
				v.Baseline = (p.Value - a.Value) / seconds
			}
		default:
			v.Semantics = "endpoint observation mean"
			switch {
			case p.Count == a.Count:
				v.Valid = false
				v.Warning = "no histogram observations"
			case p.Sum < a.Sum:
				v.Valid = false
				v.Warning = "histogram sum decreased"
			default:
				v.Baseline = (p.Sum - a.Sum) / float64(p.Count-a.Count)
			}
		}
		out[key] = v
	})
	addGaugeMeans(c.Samples, out)
	return out, continuous
}

func addGaugeMeans(samples []Snapshot, out map[string]MetricComparison) {
	type gauge struct {
		metric MetricComparison
		count  int
	}
	gauges := map[string]*gauge{}
	for _, sample := range samples {
		for _, m := range sample.Metrics {
			if m.Kind != kindGauge {
				continue
			}
			for _, p := range m.Points {
				key := pointKey(m.Name, p)
				g := gauges[key]
				if g == nil {
					g = new(gauge)
					g.metric = newComparison(m, p, "")
					g.metric.Semantics = "arithmetic mean of collected gauge samples"
					gauges[key] = g
				}
				g.metric.Baseline += p.Value
				g.count++
			}
		}
	}
	for key, g := range gauges {
		if _, conflict := out[key]; !conflict {
			g.metric.Baseline /= float64(g.count)
			out[key] = g.metric
		}
	}
}

func (s *Service) CompareCaptures(baseline, candidate string) (Comparison, error) {
	a, err := s.GetCapture(baseline)
	if err != nil {
		return Comparison{}, err
	}
	b, err := s.GetCapture(candidate)
	if err != nil {
		return Comparison{}, err
	}
	out := Comparison{Baseline: a.ID, Candidate: b.ID, Compatible: true, Warnings: []string{}, Metrics: []MetricComparison{}}
	warn := func(text string) { out.Warnings = append(out.Warnings, text); out.Compatible = false }
	if a.Identity.SessionID == "" || b.Identity.SessionID == "" {
		out.Warnings = append(out.Warnings, "process session identity unavailable")
	} else if a.Identity.SessionID != b.Identity.SessionID {
		out.Warnings = append(out.Warnings, "process sessions differ; endpoint rates are calculated independently")
	}
	if a.Identity.SourceState != "clean" || b.Identity.SourceState != "clean" {
		out.Warnings = append(out.Warnings, "modified or unknown source state; revision is not a complete source fingerprint")
	}
	if a.Status != statusComplete || b.Status != statusComplete || !a.Coverage.Complete || !b.Coverage.Complete {
		warn("captures have incomplete coverage")
	}
	if a.Identity.ConfigID != b.Identity.ConfigID {
		warn("configuration differs")
	}
	if a.Workload != b.Workload {
		warn("workload differs")
	}
	if a.Identity.Revision != b.Identity.Revision {
		out.Warnings = append(out.Warnings, "build revision differs (expected for before/after comparisons)")
	}
	if len(a.Samples) < 2 || len(b.Samples) < 2 {
		warn("at least two samples required")
	}
	left, leftContinuous := summarize(a)
	right, rightContinuous := summarize(b)
	if !leftContinuous || !rightContinuous {
		warn("cumulative series lack continuous endpoints")
	}
	keys := make([]string, 0, len(left))
	for key := range left {
		keys = append(keys, key)
	}
	for key := range right {
		if _, ok := left[key]; !ok {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		x, exists := left[key]
		y, ok := right[key]
		switch {
		case !exists:
			x = y
			x.Valid = false
			x.Candidate, x.Baseline = y.Baseline, 0
			if x.Warning == "" {
				x.Warning = "baseline series missing"
			}
		case !ok:
			x.Valid = false
			if x.Warning == "" {
				x.Warning = "candidate series missing"
			}
		case x.Unit != y.Unit || x.Kind != y.Kind:
			x.Valid = false
			x.Warning = "unit or kind differs"
			warn(fmt.Sprintf("%s has incompatible units or kind", x.Name))
		default:
			x.Candidate = y.Baseline
			x.Valid = x.Valid && y.Valid
			if x.Valid {
				x.Delta = x.Candidate - x.Baseline
			}
			if y.Warning != "" {
				x.Warning = y.Warning
			}
		}
		out.Metrics = append(out.Metrics, x)
	}
	return out, nil
}
