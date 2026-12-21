package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
)

// These benchmarks record the MCP telemetry tool as it is, for docs/signals/budgets.md: the operations of
// `<plugin>_resource_telemetry` (events, health, metrics, logs), each called through DispatchResource with the
// arguments an agent gives and encoded as the relay encodes a result. The plugin's side answers at once with
// fixtures of the size each operation is allowed, so what is timed is the host's own work (argument checks,
// admission, the read, the encoding), and what is reported is the bytes of the result, which an agent receives
// whole. Consent and audit are the relay's, around this call, and are not in it.
//
//	go test ./internal/mcprelay -run '^$' -bench '^BenchmarkTelemetryTool$' -benchtime 500ms -count 5

// telemetryService is the lane fixture with events and health that a read answers.
type telemetryService struct {
	*laneService
	events []resourcev2.ResourceEvent
	health *resourcev2.ResourceHealth
}

func (s *telemetryService) GetResourceEvents(_ context.Context, _ string, _ resourcev2.GetRequest, limit uint32) ([]resourcev2.ResourceEvent, error) {
	return s.events[:min(int(limit), len(s.events))], nil
}

func (s *telemetryService) GetHealth(context.Context, string, resourcev2.GetRequest, resourcev2.Value) (*resourcev2.ResourceHealth, error) {
	return s.health, nil
}

func telemetryEvents(n int) []resourcev2.ResourceEvent {
	events := make([]resourcev2.ResourceEvent, n)
	at := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)
	for i := range events {
		events[i] = resourcev2.ResourceEvent{
			Type: resourcev2.SeverityWarning, Reason: "BackOff", Source: "kubelet",
			Message: fmt.Sprintf("Back-off restarting failed container api in pod api-7d9c8b5f5-x%d_default(0c6b6c9e-6f2d-4d0b-8a52-2f4e3b1f7a10)", i),
			Count:   int32(i%9 + 1), FirstSeen: at, LastSeen: at.Add(time.Duration(i) * time.Minute),
		}
	}
	return events
}

func telemetryLogs(n int) *hostlogs.HeadlessResult {
	lines := make([]sdklogs.LogLine, n)
	at := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)
	for i := range lines {
		lines[i] = sdklogs.LogLine{
			SessionID: "9b1deb4d-3b7d-4bad-9bdd-2b0d7b3dcb6d", SourceID: "api-7d9c8b5f5-x1/main", Labels: map[string]string{"pod": "api-7d9c8b5f5-x1", "container": "main"},
			Timestamp: at.Add(time.Duration(i) * time.Second), Origin: sdklogs.LogLineOriginCurrent, Level: sdklogs.LogLevelInfo,
			Content: fmt.Sprintf("GET /api/v1/orders/%06d 200 served from the cache for the caller", i),
		}
	}
	return &hostlogs.HeadlessResult{Lines: lines, SourceMayBeTruncated: true}
}

func telemetryMetrics(points int) *sdkmetric.QueryResponse {
	series := &sdkmetric.TimeSeries{MetricID: "cpu", Labels: map[string]string{"pod": "api-7d9c8b5f5-x1"}, DataPoints: make([]sdkmetric.DataPoint, points)}
	start := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	for i := range series.DataPoints {
		series.DataPoints[i] = sdkmetric.DataPoint{Timestamp: start.Add(time.Duration(i) * time.Minute), Value: 0.25 + float64(i%97)/389}
	}
	return &sdkmetric.QueryResponse{Success: true, Results: []sdkmetric.MetricResult{{TimeSeries: series}}}
}

func BenchmarkTelemetryTool(b *testing.B) {
	ctrl, source := generatedController(b)
	source.gets = true
	base := newLaneService(b, ctrl)
	service := &telemetryService{
		laneService: base, events: telemetryEvents(agentout.EventsMax),
		health: &resourcev2.ResourceHealth{Status: resourcev2.HealthDegraded, Reason: "ContainersNotReady", Message: "containers with unready status: [api]", Conditions: []resourcev2.HealthCondition{
			{Type: "Ready", Status: "False", Reason: "ContainersNotReady"}, {Type: "ContainersReady", Status: "False", Reason: "ContainersNotReady"},
			{Type: "PodScheduled", Status: "True"}, {Type: "Initialized", Status: "True"},
		}},
	}
	metrics := &fakeMetricReader{response: telemetryMetrics(1000)}
	logsV2 := &fakeLogsV2{plugins: fixtureItemsV2(), result: telemetryLogs(200)}
	readers := ResourceReaders{Logs: nil, LogsV2: logsV2, Metrics: metrics}
	tools := laneTools(b, service, readers)
	events, health := findGenerated(b, tools, "route-a", opGetResourceEvents), findGenerated(b, tools, "route-a", opGetHealth)
	metricTool := findGenerated(b, tools, "route-a", opMetricQuery)
	var logsTool ToolInfo
	for _, tool := range tools {
		if tool.Resource.Route.Connection == "route-a" && tool.Resource.Operation == "logs.CreateSession" {
			logsTool = tool
		}
	}
	require.NotNil(b, logsTool.Resource, "the fixture plugin has a logs tool")

	ctx := invocation.HostContext(context.Background())
	run := func(b *testing.B, tool ToolInfo, args map[string]any) {
		raw := mustJSON(b, args)
		var size int
		b.ReportAllocs()
		for b.Loop() {
			value, err := DispatchResource(ctx, service, tool, raw)
			if err != nil {
				b.Fatal(err)
			}
			encoded, err := json.Marshal(value)
			if err != nil {
				b.Fatal(err)
			}
			size = len(encoded)
		}
		b.ReportMetric(float64(size), "result-B")
	}

	b.Run("events/limit=50", func(b *testing.B) {
		run(b, events, map[string]any{"reference": laneReference(events, "opaque/items"), "limit": 50})
	})
	b.Run("events/limit=256", func(b *testing.B) {
		run(b, events, map[string]any{"reference": laneReference(events, "opaque/items"), "limit": agentout.EventsMax})
	})
	b.Run("health", func(b *testing.B) {
		run(b, health, map[string]any{"reference": laneReference(health, "opaque/items")})
	})
	for _, points := range []int{1000, 9999} {
		b.Run(fmt.Sprintf("metrics/points=%d", points), func(b *testing.B) {
			metrics.response = telemetryMetrics(points)
			end := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(points) * time.Minute)
			run(b, metricTool, map[string]any{
				"reference": laneReference(metricTool, "opaque/items"), "metricIDs": []string{"cpu"}, "shape": "timeseries",
				"startTime": "2026-12-01T00:00:00Z", "endTime": end.Format(time.RFC3339), "stepSeconds": 60,
			})
		})
	}
	for _, lines := range []int{200, 5000} {
		b.Run(fmt.Sprintf("logs/lines=%d", lines), func(b *testing.B) {
			logsV2.result = telemetryLogs(lines)
			run(b, logsTool, map[string]any{"reference": laneReference(logsTool, "opaque/items"), "tailLines": lines})
		})
	}
}
