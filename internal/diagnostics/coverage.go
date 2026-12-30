package diagnostics

import "regexp"

// EndpointIssue counts affected series and names one catalog instrument, never a dimension.
type EndpointIssue struct {
	Count  int    `json:"count"`
	Metric string `json:"metric,omitempty"`
}

type EndpointIssues struct {
	Added        EndpointIssue `json:"added,omitzero"`
	Missing      EndpointIssue `json:"missing,omitzero"`
	StartChanged EndpointIssue `json:"startChanged,omitzero"`
	Decreased    EndpointIssue `json:"decreased,omitzero"`
}

var instrumentName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_./-]{0,254}$`)

func (issue *EndpointIssue) record(name string) {
	issue.Count++
	if (issue.Metric == "" || name < issue.Metric) && instrumentName.MatchString(name) {
		issue.Metric = name
	}
}

type endpointReason string

const (
	added        endpointReason = "series added after first sample"
	missing      endpointReason = "series missing from last sample"
	startChanged endpointReason = "cumulative start time changed"
	decreased    endpointReason = "cumulative value or count decreased"
)

func (m Metric) cumulative() bool {
	return m.Kind == kindCounter || m.Kind == kindHistogram
}

func endpointChange(kind string, first, last *Point) endpointReason {
	switch {
	case !first.StartTime.Equal(last.StartTime):
		return startChanged
	case kind == kindCounter && last.Value < first.Value,
		kind == kindHistogram && last.Count < first.Count:
		return decreased
	default:
		return ""
	}
}

// walkEndpoints joins only cumulative instruments. A different kind cannot be
// used as a baseline, even when the name and attributes still match.
func walkEndpoints(first, last Snapshot, visit func(string, Metric, Point, Point, endpointReason)) {
	type endpoint struct {
		metric *Metric
		point  *Point
	}
	var absent Point
	starts := make(map[string]endpoint)
	for i := range first.Metrics {
		m := &first.Metrics[i]
		if !m.cumulative() {
			continue
		}
		for j := range m.Points {
			p := &m.Points[j]
			starts[pointKey(m.Name, *p)] = endpoint{m, p}
		}
	}
	for _, m := range last.Metrics {
		if !m.cumulative() {
			continue
		}
		for _, p := range m.Points {
			key := pointKey(m.Name, p)
			a, ok := starts[key]
			if !ok || a.metric.Kind != m.Kind {
				visit(key, m, absent, p, added)
				continue
			}
			delete(starts, key)
			visit(key, m, *a.point, p, endpointChange(m.Kind, a.point, &p))
		}
	}
	for key, a := range starts {
		visit(key, *a.metric, *a.point, absent, missing)
	}
}

func coverageStatus(h Health) string {
	if h.Complete {
		return statusComplete
	}
	if h.Endpoints.StartChanged.Count != 0 || h.Endpoints.Decreased.Count != 0 {
		return "reset"
	}
	return statusIncomplete
}

func captureCoverage(c *Capture) Health {
	health := Health{Complete: true}
	if len(c.Samples) < 2 {
		health.Complete = false
		health.LastError = "at least two collection endpoints required"
		return health
	}
	first, last := c.Samples[0], c.Samples[len(c.Samples)-1]
	health.Gaps = last.Health.Gaps - first.Health.Gaps
	health.Dropped = last.Health.Dropped - first.Health.Dropped
	health.Errors = last.Health.Errors - first.Health.Errors
	if health.Gaps > 0 {
		health.Complete = false
		health.LastError = "collection gaps occurred"
	}
	if health.Errors > 0 || health.Dropped > 0 {
		health.Complete = false
		health.LastError = "collection errors or truncated series occurred"
	}
	for _, sample := range c.Samples {
		if !sample.Health.Complete {
			health.Complete = false
			health.LastError = "capture includes an incomplete collection sample"
		}
		if sample.Identity.ConfigID != c.Identity.ConfigID {
			health.Complete = false
			health.LastError = "configuration changed during capture"
		}
	}
	issues := &health.Endpoints
	walkEndpoints(first, last, func(_ string, metric Metric, _, _ Point, reason endpointReason) {
		switch reason {
		case added:
			issues.Added.record(metric.Name)
		case missing:
			issues.Missing.record(metric.Name)
		case startChanged:
			issues.StartChanged.record(metric.Name)
		case decreased:
			issues.Decreased.record(metric.Name)
		}
	})
	var noIssues EndpointIssues
	if *issues != noIssues {
		health.Complete = false
		if health.LastError == "" {
			switch {
			case issues.Decreased.Count > 0:
				health.LastError = string(decreased)
			case issues.StartChanged.Count > 0:
				health.LastError = string(startChanged)
			case issues.Missing.Count > 0:
				health.LastError = string(missing)
			default:
				health.LastError = string(added)
			}
		}
	}
	return health
}
