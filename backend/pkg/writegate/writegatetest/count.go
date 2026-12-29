package writegatetest

import (
	"testing"

	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// Unreferenced answers how many port forwards the host counted, from the call on, that name their resource by no reference. It takes the metrics of the process.
func Unreferenced(t *testing.T) func() int64 {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	_, err := telemetry.NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	require.NoError(t, err)
	return func() int64 {
		var data metricdata.ResourceMetrics
		require.NoError(t, reader.Collect(t.Context(), &data))
		var count int64
		for _, scope := range data.ScopeMetrics {
			for _, one := range scope.Metrics {
				if sum, ok := one.Data.(metricdata.Sum[int64]); ok && one.Name == telemetrykeys.MetricPluginSessionsUnreferenced {
					for _, point := range sum.DataPoints {
						count += point.Value
					}
				}
			}
		}
		return count
	}
}
