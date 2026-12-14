package grafana

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// These benchmarks record the Prometheus decoder of the Grafana builtin as it is, for docs/signals/budgets.md: the
// response of a range query on a recorded shape (one series of `points` samples, the time of each a number and its
// value a string, as Prometheus writes a matrix), decoded into the host's points.
//
//	go test ./internal/builtinplugins/grafana -run '^$' -bench '^BenchmarkPrometheus' -benchtime 500ms -count 5

// matrixBody is the response of a range query for one series of points samples a step apart from start.
func matrixBody(start time.Time, step time.Duration, points int) []byte {
	var body bytes.Buffer
	body.WriteString(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"fleet":"fleet-a","division":"division-a","machine":"serial-0"},"values":[`)
	for i := range points {
		if i > 0 {
			body.WriteByte(',')
		}
		at := start.Add(time.Duration(i) * step)
		body.WriteByte('[')
		body.WriteString(strconv.FormatFloat(float64(at.UnixMilli())/1000, 'f', 3, 64))
		body.WriteString(`,"`)
		body.WriteString(strconv.FormatFloat(0.25+float64(i%97)/389, 'g', -1, 64))
		body.WriteString(`"]`)
	}
	body.WriteString(`]}]}}`)
	return body.Bytes()
}

// BenchmarkPrometheusDecode measures the decoding that a query does with the body of the response once it has it:
// the JSON into the response type, and each sample (a time and a string value) into a point. It reports the time
// of a point.
func BenchmarkPrometheusDecode(b *testing.B) {
	for _, points := range []int{1000, 10_000} {
		b.Run(fmt.Sprintf("points=%d", points), func(b *testing.B) {
			end := time.Now().Add(-time.Minute).Truncate(time.Second)
			body := matrixBody(end.Add(-time.Duration(points-1)*15*time.Second), 15*time.Second, points)
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			for b.Loop() {
				var response promResponse
				if err := json.Unmarshal(body, &response); err != nil {
					b.Fatal(err)
				}
				for _, pair := range response.Data.Result[0].Values {
					if _, err := samplePoint(pair); err != nil {
						b.Fatal(err)
					}
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*points), "ns/point")
		})
	}
}

// BenchmarkPrometheusRange measures a finite range read of one metric of one pod through the provider, against a server
// that answers with the recorded body: the request, the decoding and the building of the response.
func BenchmarkPrometheusRange(b *testing.B) {
	for _, points := range []int{1000, 10_000} {
		b.Run(fmt.Sprintf("points=%d", points), func(b *testing.B) {
			end := time.Now().Add(-time.Minute).Truncate(time.Second)
			start := end.Add(-time.Duration(points-1) * 15 * time.Second)
			body := matrixBody(start, 15*time.Second, points)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(body)
			}))
			defer server.Close()
			p := fixtureProvider(b, server.URL)
			q := fixtureQuery(p)
			q.Targets, q.MetricIDs = q.Targets[:1], q.MetricIDs[:1]
			q.Shape, q.StartTime, q.EndTime, q.Step = "range", start, end, 15*time.Second
			ctx := &types.PluginContext{Context: context.Background()}
			b.ReportAllocs()
			for b.Loop() {
				out, err := p.QueryResources(ctx, q)
				if err != nil {
					b.Fatal(err)
				}
				if got := len(out.Results[0].Points); got != points {
					b.Fatalf("%d points, want %d (%s)", got, points, out.Results[0].Status)
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*points), "ns/point")
		})
	}
}
