package telemetry

import (
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// sourceViewPoints flattens the source view measurements that were collected into "name{attributes}" and the value of each, so that what is reported is read as one table.
func sourceViewPoints(t *testing.T, measurements map[string]metricdata.Metrics) map[string]float64 {
	t.Helper()
	points := map[string]float64{}
	name := func(metric string, attrs attribute.Set) string {
		pairs := make([]string, 0, attrs.Len())
		for _, kv := range attrs.ToSlice() {
			pairs = append(pairs, string(kv.Key)+"="+kv.Value.AsString())
		}
		sort.Strings(pairs)
		return metric + "{" + strings.Join(pairs, ",") + "}"
	}
	for metric, collected := range measurements {
		if !strings.HasPrefix(metric, "omniview.source.") {
			continue
		}
		switch data := collected.Data.(type) {
		case metricdata.Gauge[int64]:
			for _, p := range data.DataPoints {
				points[name(metric, p.Attributes)] = float64(p.Value)
			}
		case metricdata.Gauge[float64]:
			for _, p := range data.DataPoints {
				points[name(metric, p.Attributes)] = p.Value
			}
		case metricdata.Sum[int64]:
			require.True(t, data.IsMonotonic, "%s only grows: it counts what the delivery did", metric)
			for _, p := range data.DataPoints {
				points[name(metric, p.Attributes)] = float64(p.Value)
			}
		default:
			t.Fatalf("unexpected data for %s: %T", metric, collected.Data)
		}
	}
	return points
}

func TestSourceViewStateIsSampledWhenCollectedFromEverySourceAndLeavesNothingBehind(t *testing.T) {
	reader := measurementReader(t)
	unregisterFirst := RegisterSourceViewState(func() SourceViewState {
		return SourceViewState{
			// Only classes, never audience identities, may reach even the raw OTel exporter.
			Upstreams: map[string]int64{"person": 2, "agent": 1, "plugin:private-id": 1},
			Lingering: map[string]int64{"person": 1, "agent:private-session": 1},
			Readers:   5, MostReaders: 3, Windows: 2, Degraded: 1,
			HeldBytes: 10, MostHeldBytes: 7, UsedBytes: 100, MostUsedBytes: 60, Coalesced: 4, Dropped: 0, Resyncs: 2,
		}
	})
	t.Cleanup(unregisterFirst)
	unregisterSecond := RegisterSourceViewState(func() SourceViewState {
		return SourceViewState{
			Upstreams: map[string]int64{"person": 1}, Lingering: nil, Readers: 1, MostReaders: 1, Windows: 1, Degraded: 0,
			HeldBytes: 5, MostHeldBytes: 5, UsedBytes: 40, MostUsedBytes: 40, Coalesced: 1, Dropped: 0, Resyncs: 0,
		}
	})
	t.Cleanup(unregisterSecond)

	require.Equal(t, map[string]float64{
		"omniview.source.upstreams{audience=person,state=reading}":   3,
		"omniview.source.upstreams{audience=person,state=lingering}": 1,
		"omniview.source.upstreams{audience=agent,state=reading}":    1,
		"omniview.source.upstreams{audience=agent,state=lingering}":  0,
		"omniview.source.readers{stat=total}":                        6,
		"omniview.source.readers{stat=most}":                         3,
		"omniview.source.share_ratio{}":                              1.5,
		"omniview.source.windows{state=open}":                        3,
		"omniview.source.windows{state=degraded}":                    1,
		"omniview.source.window.bytes{stat=total,state=held}":        15,
		"omniview.source.window.bytes{stat=most,state=held}":         7,
		"omniview.source.window.bytes{stat=total,state=used}":        140,
		"omniview.source.window.bytes{stat=most,state=used}":         60,
		"omniview.source.deliveries{kind=coalesced}":                 5,
		"omniview.source.deliveries{kind=dropped}":                   0,
		"omniview.source.deliveries{kind=resync}":                    2,
	}, sourceViewPoints(t, measurementCollect(t, reader)), "six readers over the four upstreams that have one: the share ratio is 1.5, and the lingering upstream has no reader to count")

	unregisterFirst()
	unregisterSecond()
	require.Equal(t, map[string]float64{
		"omniview.source.readers{stat=total}":                 0,
		"omniview.source.readers{stat=most}":                  0,
		"omniview.source.share_ratio{}":                       0,
		"omniview.source.windows{state=open}":                 0,
		"omniview.source.windows{state=degraded}":             0,
		"omniview.source.window.bytes{stat=total,state=held}": 0,
		"omniview.source.window.bytes{stat=most,state=held}":  0,
		"omniview.source.window.bytes{stat=total,state=used}": 0,
		"omniview.source.window.bytes{stat=most,state=used}":  0,
		"omniview.source.deliveries{kind=coalesced}":          0,
		"omniview.source.deliveries{kind=dropped}":            0,
		"omniview.source.deliveries{kind=resync}":             0,
	}, sourceViewPoints(t, measurementCollect(t, reader)), "a source that was unregistered leaves no upstream behind and nothing to count")
}
