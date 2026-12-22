package bundle

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestMetricExemplarRoundTrip(t *testing.T) {
	tid := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	sid := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	at := time.Unix(100, 5).UTC()
	rm := &metricdata.ResourceMetrics{ScopeMetrics: []metricdata.ScopeMetrics{{Metrics: []metricdata.Metrics{{
		Name: "h", Data: metricdata.Histogram[float64]{Temporality: metricdata.DeltaTemporality, DataPoints: []metricdata.HistogramDataPoint[float64]{{
			Count: 1, Bounds: []float64{1}, BucketCounts: []uint64{1, 0}, Sum: 0.5,
			Exemplars: []metricdata.Exemplar[float64]{
				{Time: at, Value: 0.5, TraceID: tid, SpanID: sid, FilteredAttributes: []attribute.KeyValue{attribute.String("secret", "x")}},
				{Time: at, Value: 0.5, TraceID: make([]byte, 16), SpanID: sid},
				{Time: at, Value: 0.5, TraceID: tid},
			},
		}}},
	}}}}}
	pm := MetricsToProto(rm).GetScopeMetrics()[0].GetMetrics()[0]
	ex := pm.GetHistogram().GetDataPoints()[0].GetExemplars()
	require.Len(t, ex, 1)
	require.Equal(t, tid, ex[0].GetTraceId())
	require.Equal(t, sid, ex[0].GetSpanId())
	require.Empty(t, ex[0].GetFilteredAttributes())
	back, ok := MetricToSDK(pm)
	require.True(t, ok)
	hist, ok := back.Data.(metricdata.Histogram[float64])
	require.True(t, ok)
	got := hist.DataPoints[0].Exemplars
	require.Len(t, got, 1)
	require.Equal(t, tid, got[0].TraceID)
	require.Nil(t, got[0].FilteredAttributes)

	const large = int64(1<<54 + 1)
	rm.ScopeMetrics[0].Metrics[0].Data = metricdata.Sum[int64]{DataPoints: []metricdata.DataPoint[int64]{{
		Value: large, Exemplars: []metricdata.Exemplar[int64]{{Time: at, Value: large, TraceID: tid, SpanID: sid}},
	}}}
	count := MetricsToProto(rm).GetScopeMetrics()[0].GetMetrics()[0]
	back, ok = MetricToSDK(count)
	require.True(t, ok)
	sum, ok := back.Data.(metricdata.Sum[int64])
	require.True(t, ok)
	counter := sum.DataPoints[0].Exemplars
	require.Len(t, counter, 1)
	require.Equal(t, large, counter[0].Value)
	require.Equal(t, sid, counter[0].SpanID)
}
