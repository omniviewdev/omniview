package telemetry

import (
	"context"
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

func TestExponentialViewsCoverOnlyDeclaredHistograms(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader), sdkmetric.WithView(ExponentialViews()...))
	meter := mp.Meter("test")
	exp, err := meter.Float64Histogram(telemetrykeys.MetricStartupPhaseDuration)
	if err != nil {
		t.Fatal(err)
	}
	explicit, err := meter.Float64Histogram(telemetrykeys.MetricMetricPipelineResponseBytes)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	exp.Record(ctx, 812)
	explicit.Record(ctx, 812)

	var rm metricdata.ResourceMetrics
	if collectErr := reader.Collect(ctx, &rm); collectErr != nil {
		t.Fatal(collectErr)
	}
	kinds := map[string]string{}
	for _, m := range rm.ScopeMetrics[0].Metrics {
		switch d := m.Data.(type) {
		case metricdata.ExponentialHistogram[float64]:
			kinds[m.Name] = "exponential"
			if p := d.DataPoints[0]; p.Count != 1 || len(p.PositiveBucket.Counts) == 0 {
				t.Fatalf("exponential point = %+v", p)
			}
		case metricdata.Histogram[float64]:
			kinds[m.Name] = "explicit"
		}
	}
	if kinds[telemetrykeys.MetricStartupPhaseDuration] != "exponential" {
		t.Fatalf("startup phase histogram is %q", kinds[telemetrykeys.MetricStartupPhaseDuration])
	}
	if kinds[telemetrykeys.MetricMetricPipelineResponseBytes] != "explicit" {
		t.Fatalf("response bytes histogram is %q", kinds[telemetrykeys.MetricMetricPipelineResponseBytes])
	}
	if len(ExponentialViews()) != len(telemetrykeys.ExponentialMetrics) {
		t.Fatal("one view per exponential metric")
	}
}
