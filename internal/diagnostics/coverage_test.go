package diagnostics

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCaptureEndpointContinuity(t *testing.T) {
	start := Point{Value: 2, Count: 2, StartTime: time.Unix(1, 0)}
	end := Point{Value: 3, Count: 3, StartTime: start.StartTime}
	changed := end
	changed.StartTime = time.Unix(2, 0)
	issue := EndpointIssue{Count: 1, Metric: "calls"}
	for _, tt := range []struct {
		name, kind  string
		first, last []Point
		status      string
		issues      EndpointIssues
		reason      endpointReason
	}{
		{"consistent", "counter", []Point{start}, []Point{end}, "complete", EndpointIssues{}, ""},
		{"added", "counter", nil, []Point{end}, "incomplete", EndpointIssues{Added: issue}, added},
		{"missing", "histogram", []Point{start}, nil, "incomplete", EndpointIssues{Missing: issue}, missing},
		{"start changed despite increase", "counter", []Point{start}, []Point{changed}, "reset", EndpointIssues{StartChanged: issue}, startChanged},
		{"counter decrease", "counter", []Point{end}, []Point{start}, "reset", EndpointIssues{Decreased: issue}, decreased},
		{"count decrease", "histogram", []Point{end}, []Point{start}, "reset", EndpointIssues{Decreased: issue}, decreased},
		{"gauge churn", "gauge", nil, []Point{end}, "complete", EndpointIssues{}, ""},
		{"gauge ended early", "gauge", []Point{start}, nil, "complete", EndpointIssues{}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := Capture{Samples: []Snapshot{
				{Health: Health{Complete: true}, Metrics: []Metric{{Name: "calls", Kind: tt.kind, Points: tt.first}}},
				{Health: Health{Complete: true}, ElapsedSeconds: 1, Metrics: []Metric{{Name: "calls", Kind: tt.kind, Points: tt.last}}},
			}}
			h := captureCoverage(&c)
			if coverageStatus(h) != tt.status || h.Endpoints != tt.issues || h.LastError != string(tt.reason) {
				t.Fatalf("coverage: %+v", h)
			}
			values, continuous := summarize(c)
			v := values["callsnull"]
			if continuous != h.Complete || v.Valid != h.Complete || v.Warning != h.LastError {
				t.Fatalf("comparison: %+v", v)
			}
		})
	}
}

func TestCaptureCoverageKeepsWindowFailureAndBoundsDetails(t *testing.T) {
	first := Snapshot{Health: Health{Complete: true}}
	last := first
	last.Metrics = []Metric{{Name: "calls", Kind: "counter", Points: []Point{
		{Attributes: map[string]string{"operation": "private-one"}},
		{Attributes: map[string]string{"operation": "private-two"}},
	}}}
	c := Capture{Samples: []Snapshot{first, {}, last}}
	h := captureCoverage(&c)
	if h.Complete || !strings.Contains(h.LastError, "incomplete collection") || h.Endpoints.Added.Count != 2 {
		t.Fatalf("lost sample or series: %+v", h)
	}
	data, err := json.Marshal(h)
	if err != nil || strings.Contains(string(data), "private") {
		t.Fatalf("unsafe coverage: %s %v", data, err)
	}
	c.Samples[1] = first
	c.Samples[1].Identity.ConfigID = "different"
	if h = captureCoverage(&c); h.Complete || !strings.Contains(h.LastError, "configuration changed") {
		t.Fatalf("lost config change: %+v", h)
	}
}

func TestHistoricalCaptureWithoutEndpointDetails(t *testing.T) {
	var c Capture
	if err := json.Unmarshal([]byte(`{"status":"reset","coverage":{"complete":false,"lastError":"counter reset or endpoint unavailable"},"samples":[{}, {"metrics":[{"name":"calls","kind":"counter","points":[{"value":1}]}]}]}`), &c); err != nil {
		t.Fatal(err)
	}
	values, continuous := summarize(c)
	if continuous || values["callsnull"].Valid || values["callsnull"].Warning != string(added) {
		t.Fatalf("historical series accepted: %+v", values)
	}
}
