package store

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
)

// The ovperf prototype's local store reader
// (prototypes/ovperf/internal/sources/localstore) is reproduced here in
// miniature: same directory walk, file handling and JSON shapes.

type protoU64 uint64

func (v *protoU64) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*v = 0
		return nil
	}
	n, err := strconv.ParseUint(s, 10, 64)
	*v = protoU64(n)
	return err
}

type protoKV struct {
	Key   string `json:"key"`
	Value struct {
		StringValue *string `json:"stringValue"`
	} `json:"value"`
}

type protoTraces struct {
	ResourceSpans []struct {
		Resource struct {
			Attributes []protoKV `json:"attributes"`
		} `json:"resource"`
		ScopeSpans []struct {
			Spans []struct {
				TraceID           string   `json:"traceId"`
				Name              string   `json:"name"`
				StartTimeUnixNano protoU64 `json:"startTimeUnixNano"`
				EndTimeUnixNano   protoU64 `json:"endTimeUnixNano"`
			} `json:"spans"`
		} `json:"scopeSpans"`
	} `json:"resourceSpans"`
}

type protoMetrics struct {
	ResourceMetrics []struct {
		ScopeMetrics []struct {
			Metrics []struct {
				Name      string `json:"name"`
				Histogram *struct {
					AggregationTemporality int `json:"aggregationTemporality"`
					DataPoints             []struct {
						TimeUnixNano   protoU64   `json:"timeUnixNano"`
						Count          protoU64   `json:"count"`
						BucketCounts   []protoU64 `json:"bucketCounts"`
						ExplicitBounds []float64  `json:"explicitBounds"`
						Exemplars      []struct {
							TraceID string `json:"traceId"`
						} `json:"exemplars"`
					} `json:"dataPoints"`
				} `json:"histogram"`
				Sum *struct {
					AggregationTemporality int `json:"aggregationTemporality"`
					DataPoints             []struct {
						AsInt *protoU64 `json:"asInt"`
					} `json:"dataPoints"`
				} `json:"sum"`
			} `json:"metrics"`
		} `json:"scopeMetrics"`
	} `json:"resourceMetrics"`
}

type protoLogs struct {
	ResourceLogs []struct {
		ScopeLogs []struct {
			LogRecords []struct {
				TimeUnixNano   protoU64 `json:"timeUnixNano"`
				SeverityNumber int      `json:"severityNumber"`
			} `json:"logRecords"`
		} `json:"scopeLogs"`
	} `json:"resourceLogs"`
}

// readLikeOvperf walks <root>/store/<signal> as ovperf does and decodes every
// line with ovperf's shapes, returning the decoded lines and the count that
// failed to decode.
func readLikeOvperf(t *testing.T, root string, signal string, decode func([]byte) error) (int, int) {
	t.Helper()
	dir := filepath.Join(root, "store", signal)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		if !e.IsDir() && (strings.HasSuffix(e.Name(), ".jsonl") || strings.HasSuffix(e.Name(), ".jsonl.gz")) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	ok, bad := 0, 0
	for _, n := range names {
		f, openErr := os.Open(filepath.Join(dir, n))
		require.NoError(t, openErr)
		var r io.Reader = f
		if strings.HasSuffix(n, ".gz") {
			zr, gzErr := gzip.NewReader(f)
			require.NoError(t, gzErr)
			r = zr
		}
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64<<10), 16<<20)
		for sc.Scan() {
			if strings.TrimSpace(sc.Text()) == "" {
				continue
			}
			if decode(sc.Bytes()) != nil {
				bad++
			} else {
				ok++
			}
		}
		require.NoError(t, sc.Err())
		require.NoError(t, f.Close())
	}
	return ok, bad
}

func TestOvperfReaderCompatibility(t *testing.T) {
	root := t.TempDir() // <state>/telemetry
	dir := filepath.Join(root, "store")
	clock := newClock(t0)
	s := openTest(t, dir, clock, func(o *Options) { o.SegmentMaxBytes = 1 << 10 })

	tid := newTraceID()
	for i := range 5 {
		s.WriteTraces(traceReq(spanSpec{name: "op", trace: tid, start: t0.Add(time.Duration(i) * time.Second), dur: 250 * time.Millisecond}))
		s.WriteMetrics(metricsReq(t0.Add(time.Duration(i) * time.Minute)))
		s.WriteLogs(logsReq(t0, logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "e", nil))
	}
	flush(t, s)
	waitFor(t, "some segments gzip'd", func() bool { return countSuffix(files(t, dir, SignalTraces), extClosed) > 0 })
	require.NoError(t, s.Close(context.Background())) // the files stop changing

	ok, bad := readLikeOvperf(t, root, "traces", checkOvperfTraces(t, hex.EncodeToString(tid[:])))
	assert.Equal(t, 5, ok)
	assert.Zero(t, bad)
	ok, bad = readLikeOvperf(t, root, "metrics", checkOvperfMetrics(t))
	assert.Equal(t, 5, ok)
	assert.Zero(t, bad)
	ok, bad = readLikeOvperf(t, root, "logs", func(line []byte) error {
		var req protoLogs
		if err := json.Unmarshal(line, &req); err != nil {
			return err
		}
		assert.Equal(t, int(logspb.SeverityNumber_SEVERITY_NUMBER_WARN), req.ResourceLogs[0].ScopeLogs[0].LogRecords[0].SeverityNumber)
		return nil
	})
	assert.Equal(t, 5, ok)
	assert.Zero(t, bad)
}

func checkOvperfTraces(t *testing.T, traceID string) func([]byte) error {
	t.Helper()
	return func(line []byte) error {
		var req protoTraces
		if err := json.Unmarshal(line, &req); err != nil {
			return err
		}
		for _, rs := range req.ResourceSpans {
			assert.Equal(t, "service.name", rs.Resource.Attributes[0].Key)
			for _, ss := range rs.ScopeSpans {
				for _, sp := range ss.Spans {
					assert.Equal(t, traceID, sp.TraceID)
					assert.InDelta(t, 250.0, float64(sp.EndTimeUnixNano-sp.StartTimeUnixNano)/1e6, 0.001)
				}
			}
		}
		return nil
	}
}

func checkOvperfMetrics(t *testing.T) func([]byte) error {
	t.Helper()
	return func(line []byte) error {
		var req protoMetrics
		if err := json.Unmarshal(line, &req); err != nil {
			return err
		}
		for _, m := range req.ResourceMetrics[0].ScopeMetrics[0].Metrics {
			if m.Histogram != nil {
				dp := m.Histogram.DataPoints[0]
				assert.Equal(t, 1, m.Histogram.AggregationTemporality)
				assert.Len(t, dp.BucketCounts, len(dp.ExplicitBounds)+1)
				assert.Equal(t, protoU64(3), dp.Count)
				assert.Len(t, dp.Exemplars[0].TraceID, 32)
			}
			if m.Sum != nil {
				assert.Equal(t, protoU64(7), *m.Sum.DataPoints[0].AsInt)
			}
		}
		return nil
	}
}
