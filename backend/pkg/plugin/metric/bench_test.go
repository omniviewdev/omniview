package metric

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
)

// The benchmarks of this file record the host's metric paths as they are, for docs/signals/budgets.md: the legacy
// query (the path the old UI and the MCP tool read), the legacy stream's double encoding, and the finite query
// through the coordinator, which the old UI's metric hooks and the new runtime's finite hooks (B-33) read. The
// providers answer at once, so what is timed is the host's own work and never a provider's.
//
//	go test ./backend/pkg/plugin/metric -run '^$' -bench '^Benchmark(LegacyQuery|LegacyStream|FiniteQuery|FiniteWindowJSON)' -benchtime 500ms -count 5

// legacySeries is a response of the legacy protocol: one time series of `points` data points a step apart.
func legacySeries(points int) *sdk.QueryResponse {
	series := &sdk.TimeSeries{MetricID: "cpu", Labels: map[string]string{"pod": "api-7d9c8b5f5-x1"}, DataPoints: make([]sdk.DataPoint, points)}
	start := time.Date(2026, time.December, 1, 0, 0, 0, 123_000_000, time.UTC)
	for i := range series.DataPoints {
		series.DataPoints[i] = sdk.DataPoint{Timestamp: start.Add(time.Duration(i) * 15 * time.Second), Value: 0.25 + float64(i%97)/389}
	}
	return &sdk.QueryResponse{Success: true, Results: []sdk.MetricResult{{TimeSeries: series}}}
}

// legacyProvider answers a legacy query with the response it was given, at once.
type legacyProvider struct{ response *sdk.QueryResponse }

func (*legacyProvider) GetSupportedResources(*types.PluginContext) (*sdk.ProviderInfo, []sdk.Handler) {
	return &sdk.ProviderInfo{}, nil
}

func (p *legacyProvider) Query(*types.PluginContext, sdk.QueryRequest) (*sdk.QueryResponse, error) {
	return p.response, nil
}

// BenchmarkLegacyQuery measures the host's controller for a legacy query (Query, which the old UI calls) of a series
// of 1, 100 or 10,000 points: the controller finds the plugin, makes the context of its connection and calls the
// provider. JSON is the encoding of the answer, as the window's binding makes it, and its size for a point.
func BenchmarkLegacyQuery(b *testing.B) {
	for _, points := range []int{1, 100, 10_000} {
		response := legacySeries(points)
		c, ok := NewController(logging.NewNop(), nil, finiteTestConnections{}).(*controller)
		if !ok {
			b.Fatal("NewController returns the controller")
		}
		c.clients["bench"] = &legacyProvider{response: response}
		request := sdk.QueryRequest{
			ResourceKey: "core::v1::Pod", ResourceID: "api-7d9c8b5f5-x1", MetricIDs: []string{"cpu"}, Shape: sdk.ShapeTimeseries,
			StartTime: time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC), EndTime: time.Date(2026, time.December, 2, 0, 0, 0, 0, time.UTC), Step: 15 * time.Second,
		}
		ctx := invocation.HostContext(context.Background())
		b.Run(fmt.Sprintf("points=%d/controller", points), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := c.Query(ctx, "bench", "cluster", request); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("points=%d/json", points), func(b *testing.B) {
			var encoded []byte
			b.ReportAllocs()
			for b.Loop() {
				var err error
				if encoded, err = json.Marshal(response); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(encoded))/float64(points), "json-B/point")
		})
	}
}

// BenchmarkLegacyStream measures what the controller does for each output of a legacy metric stream: it encodes the
// output to JSON into a string, and Wails encodes that string again for each window (CustomEvent.ToJSON of v3.1.0),
// so the point travels twice escaped. It reports the bytes of a point after each encoding.
func BenchmarkLegacyStream(b *testing.B) {
	for _, points := range []int{1, 100} {
		b.Run(fmt.Sprintf("points=%d", points), func(b *testing.B) {
			output := sdk.StreamOutput{SubscriptionID: "9b1deb4d-3b7d-4bad-9bdd-2b0d7b3dcb6d", Results: legacySeries(points).Results, Timestamp: time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)}
			var once, twice int
			b.ReportAllocs()
			for b.Loop() {
				data, err := json.Marshal(output)
				if err != nil {
					b.Fatal(err)
				}
				once = len(data)
				event := &application.CustomEvent{Name: "core/metrics/data/" + output.SubscriptionID, Data: string(data)}
				twice = len(event.ToJSON())
			}
			b.ReportMetric(float64(once)/float64(points), "host-json-B/point")
			b.ReportMetric(float64(twice)/float64(points), "window-json-B/point")
		})
	}
}

// benchFiniteProvider answers a finite query at once, with a value for every pair, and a catalog of CPU and memory.
type benchFiniteProvider struct{}

func (*benchFiniteProvider) GetSupportedResources(*types.PluginContext) (*sdk.ProviderInfo, []sdk.Handler) {
	return &sdk.ProviderInfo{}, nil
}

func (*benchFiniteProvider) Query(*types.PluginContext, sdk.QueryRequest) (*sdk.QueryResponse, error) {
	return nil, errors.New("legacy query must not execute")
}

func (*benchFiniteProvider) StreamResourceMetrics(context.Context, chan sdk.StreamInput) (chan sdk.StreamOutput, error) {
	return nil, errors.New("legacy stream must not execute")
}

func (*benchFiniteProvider) GetResourceMetricsCatalog(_ *types.PluginContext, request sdk.ResourceMetricsCatalogRequest) (*sdk.ResourceMetricsCatalog, error) {
	shapes := []string{"current", "range"}
	return &sdk.ResourceMetricsCatalog{Source: request.Source, MaxTargets: 256, Metrics: []sdk.FiniteMetricDescriptor{
		{ID: "cpu", Name: "CPU", ResourceKey: request.ResourceKey, Unit: "cores", Shapes: shapes},
		{ID: "memory", Name: "Memory", ResourceKey: request.ResourceKey, Unit: "bytes", Shapes: shapes},
	}}, nil
}

func (*benchFiniteProvider) QueryResources(_ *types.PluginContext, q sdk.ResourceMetricsQuery) (*sdk.ResourceMetricsResponse, error) {
	observed := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	out := &sdk.ResourceMetricsResponse{Complete: true}
	for _, target := range q.Targets {
		for _, id := range q.MetricIDs {
			value := 0.25
			out.Results = append(out.Results, sdk.ResourceMetricResult{
				ResourceToken: target.Token, MetricID: id, Status: "ok", Value: &value, ObservedAt: &observed, Window: 30 * time.Second, IdentityScope: "name",
			})
		}
	}
	return out, nil
}

func benchFiniteController(b testing.TB) (*controller, context.Context) {
	b.Helper()
	c, ok := NewController(logging.NewNop(), nil, finiteTestConnections{}).(*controller)
	if !ok {
		b.Fatal("NewController returns the controller")
	}
	c.clients["kubernetes"] = &benchFiniteProvider{}
	c.SetResourceIdentityGuard(func(context.Context, string, string, resourcev2.AccessRoute, resourcev2.ResourceReference) (func(context.Context) error, error) {
		return func(context.Context) error { return nil }, nil
	})
	c.referenceAdmitter = func(ctx context.Context, op, plugin string, route resourcev2.AccessRoute, ref resourcev2.ResourceReference) (context.Context, error) {
		return invocation.NewBoundary(nil).Admit(ctx, op, invocation.Target{Provider: plugin, Connection: route.Connection, ResourceType: ref.Address.Type, Object: ref.Address.ID})
	}
	b.Cleanup(func() { c.finiteCoordinator().shutdown() })
	return c, invocation.NewScope(invocation.KindWindow).Context(context.Background())
}

// benchFiniteSpec is a read of the CPU and memory of `targets` pods, the pods named from first.
func benchFiniteSpec(first, targets int) MetricsObservationSpec {
	spec := finiteTestSpec("", "", "cpu", "memory")
	spec.Targets = make([]sdk.ResourceMetricTarget, targets)
	for i := range spec.Targets {
		object := fmt.Sprintf("pod-%06d", first+i)
		uid := "uid-" + object
		spec.Targets[i] = sdk.ResourceMetricTarget{
			Token: fmt.Sprintf("row-%d", i),
			Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
				Provider: "kubernetes", Authority: "cluster-authority", Type: "core::v1::Pod", ID: object,
				Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}},
			}, Incarnation: &uid},
			Route: resourcev2.AccessRoute{Connection: "cluster"},
		}
	}
	return spec
}

// BenchmarkFiniteQuery measures the finite read through the coordinator, which every finite reader of the host goes
// through, for 1 pod and for 256 (a table's window), CPU and memory each. A hit is a read of what the cache of
// the coordinator holds: it is admitted again, copied, and projected on the tokens of the caller. An uncached read
// is the first read of pods nothing has read: it waits for the coordinator's window for company (25 ms) and its
// start of a provider job, which the coordinator allows once every 250 ms, so the reads are 260 ms apart and
// the time is the latency of a read and not the time of an operation. The provider answers at once.
func BenchmarkFiniteQuery(b *testing.B) {
	for _, targets := range []int{1, 256} {
		b.Run(fmt.Sprintf("targets=%d/cache-hit", targets), func(b *testing.B) {
			c, ctx := benchFiniteController(b)
			spec := benchFiniteSpec(0, targets)
			if _, err := c.ReadFiniteResourceMetrics(ctx, spec); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := c.ReadFiniteResourceMetrics(ctx, spec); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("targets=%d/uncached", targets), func(b *testing.B) {
			c, ctx := benchFiniteController(b)
			var latency time.Duration
			reads := 0
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				time.Sleep(260 * time.Millisecond)
				b.StartTimer()
				begun := time.Now()
				if _, err := c.ReadFiniteResourceMetrics(ctx, benchFiniteSpec((reads+1)*1_000, targets)); err != nil {
					b.Fatal(err)
				}
				latency += time.Since(begun)
				reads++
			}
			b.ReportMetric(float64(latency.Microseconds())/1000/float64(max(reads, 1)), "latency-ms")
			b.ReportMetric(float64(latency.Microseconds())/1000/float64(max(reads, 1))-float64(finiteCoalesceDelay.Milliseconds()), "over-coalesce-ms")
		})
	}
}

// BenchmarkFiniteWindowJSON measures the answer of a finite range read for one pod and metric of 10,000 points, as the
// host encodes it for a window: on a grid (a step apart) and irregular (a step with jitter). The bytes of a point
// are what the window is sent for it.
func BenchmarkFiniteWindowJSON(b *testing.B) {
	for _, shape := range []string{"grid", "irregular"} {
		b.Run(shape, func(b *testing.B) {
			start := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
			result := sdk.ResourceMetricResult{ResourceToken: "row-0", MetricID: "cpu", Status: "ok", Points: make([]sdk.ResourceMetricPoint, 10_000), IdentityScope: "name"}
			at := start
			for i := range result.Points {
				value := 0.25 + float64(i%97)/389
				result.Points[i] = sdk.ResourceMetricPoint{Time: at, Value: &value}
				step := 15 * time.Second
				if shape == "irregular" {
					step += time.Duration(i%7) * 137 * time.Millisecond
				}
				at = at.Add(step)
			}
			response := &sdk.ResourceMetricsResponse{Results: []sdk.ResourceMetricResult{result}, Complete: true}
			var encoded []byte
			b.ReportAllocs()
			for b.Loop() {
				var err error
				if encoded, err = json.Marshal(response); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(encoded))/float64(len(result.Points)), "json-B/point")
			b.ReportMetric(float64(len(encoded))/1024, "json-KiB")
		})
	}
}
