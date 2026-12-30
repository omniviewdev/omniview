package store

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

// Query limits (collection architecture §2.9).
const (
	DefaultLimit = 1000
	MaxLimit     = 10_000
	// MaxLineBytes bounds one line (one export request); longer lines are skipped.
	MaxLineBytes = 16 << 20
	// untilSlack lets a file written shortly after Until still be read, for
	// records stamped before they were written (long spans).
	untilSlack = time.Hour
)

func clampLimit(n int) int {
	switch {
	case n <= 0:
		return DefaultLimit
	case n > MaxLimit:
		return MaxLimit
	default:
		return n
	}
}

func inWindow(t, since, until time.Time) bool {
	return (since.IsZero() || !t.Before(since)) && (until.IsZero() || !t.After(until))
}

// MarshalOTLPJSON encodes an OTLP message as one OTLP/JSON line (hex ids,
// numeric enums), the encoding the store writes.
func MarshalOTLPJSON(m proto.Message) ([]byte, error) { return marshalOTLP(m) }

// UnmarshalOTLPJSON decodes an OTLP/JSON line into m.
func UnmarshalOTLPJSON(line []byte, m proto.Message) error { return unmarshalOTLP(line, m) }

// Reader queries the store's files. It is safe to use while a [Store] writes
// to the same directory, and on a directory no Store has open.
type Reader struct {
	dir string
}

// NewReader returns a reader over the store directory dir.
func NewReader(dir string) *Reader { return &Reader{dir: dir} }

// SpanQuery selects spans by start time and properties.
type SpanQuery struct {
	Since, Until time.Time // on span start; zero is unbounded
	Name         string    // exact span name
	Service      string    // exact service.name
	MinDuration  time.Duration
	ErrorsOnly   bool
	Limit        int  // default DefaultLimit, at most MaxLimit
	Full         bool // also return the full span with its resource and scope
}

func (q SpanQuery) limit() int { return clampLimit(q.Limit) }

func (q SpanQuery) matches(s SpanSummary) bool {
	return inWindow(s.Start, q.Since, q.Until) &&
		(q.Name == "" || s.Name == q.Name) &&
		(q.Service == "" || s.Service == q.Service) &&
		s.Duration >= q.MinDuration &&
		(!q.ErrorsOnly || s.Status == StatusError)
}

// SpanResult is one span. Resource, Scope and Span are set for full queries
// and trace lookups; spans from one stored line share them.
type SpanResult struct {
	SpanSummary

	Resource *resourcepb.Resource           `json:"-"`
	Scope    *commonpb.InstrumentationScope `json:"-"`
	Span     *tracepb.Span                  `json:"-"`
}

// finishSpans sorts newest first and applies the limit.
func finishSpans(out []SpanResult, limit int) []SpanResult {
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.After(out[j].Start) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Spans returns the spans matching q, newest first.
func (r *Reader) Spans(ctx context.Context, q SpanQuery) ([]SpanResult, error) {
	limit := q.limit()
	var out []SpanResult
	filter := literalFilter(q.Name)
	err := r.scan(ctx, SignalTraces, q.Since, q.Until, func(line []byte) bool {
		if filter != nil && !bytes.Contains(line, filter) {
			return false
		}
		out = appendSpans(out, line, q.matches, q.Full)
		return false
	}, func() bool { return len(out) >= limit })
	return finishSpans(out, limit), err
}

// Trace returns every stored span of the trace with the given hex id,
// oldest first.
func (r *Reader) Trace(ctx context.Context, traceID string) ([]SpanResult, error) {
	traceID = strings.ToLower(traceID)
	if _, err := hex.DecodeString(traceID); err != nil || len(traceID) != traceIDHexLen {
		return nil, errors.New("store: trace id must be 32 hex digits")
	}
	needle := []byte(traceID)
	var out []SpanResult
	err := r.scan(ctx, SignalTraces, time.Time{}, time.Time{}, func(line []byte) bool {
		if bytes.Contains(line, needle) {
			out = appendSpans(out, line, func(s SpanSummary) bool { return s.TraceID == traceID }, true)
		}
		return false
	}, nil)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out, err
}

func appendSpans(out []SpanResult, line []byte, match func(SpanSummary) bool, full bool) []SpanResult {
	req := new(coltracepb.ExportTraceServiceRequest)
	if unmarshalOTLP(line, req) != nil {
		return out
	}
	for _, rs := range req.GetResourceSpans() {
		for _, ss := range rs.GetScopeSpans() {
			for _, sp := range ss.GetSpans() {
				sum := summarize(rs.GetResource(), sp)
				if !match(sum) {
					continue
				}
				res := SpanResult{SpanSummary: sum, Resource: nil, Scope: nil, Span: nil}
				if full {
					res.Resource, res.Scope, res.Span = rs.GetResource(), ss.GetScope(), sp
				}
				out = append(out, res)
			}
		}
	}
	return out
}

// LogQuery selects log records.
type LogQuery struct {
	Since, Until time.Time
	MinSeverity  logspb.SeverityNumber // 0 keeps every record
	TraceID      string                // hex
	Event        string                // event_name, or the event.name attribute
	EventsOnly   bool                  // only records that carry an event name
	Service      string
	Limit        int
}

// LogResult is one log record with its resource and scope.
type LogResult struct {
	Time     time.Time
	Resource *resourcepb.Resource
	Scope    *commonpb.InstrumentationScope
	Record   *logspb.LogRecord
}

// Logs returns the log records matching q, newest first.
func (r *Reader) Logs(ctx context.Context, q LogQuery) ([]LogResult, error) {
	limit := clampLimit(q.Limit)
	q.TraceID = strings.ToLower(q.TraceID)
	filter := literalFilter(q.TraceID)
	if filter == nil {
		filter = literalFilter(q.Event)
	}
	var out []LogResult
	err := r.scan(ctx, SignalLogs, q.Since, q.Until, func(line []byte) bool {
		if filter != nil && !bytes.Contains(line, filter) {
			return false
		}
		req := new(collogpb.ExportLogsServiceRequest)
		if unmarshalOTLP(line, req) == nil {
			out = q.collect(out, req)
		}
		return false
	}, func() bool { return len(out) >= limit })
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, err
}

func (q LogQuery) collect(out []LogResult, req *collogpb.ExportLogsServiceRequest) []LogResult {
	for _, rl := range req.GetResourceLogs() {
		if q.Service != "" && resourceAttr(rl.GetResource(), serviceNameKey) != q.Service {
			continue
		}
		for _, sl := range rl.GetScopeLogs() {
			for _, lr := range sl.GetLogRecords() {
				if t := logTime(lr); q.matches(t, lr) {
					out = append(out, LogResult{Time: t, Resource: rl.GetResource(), Scope: sl.GetScope(), Record: lr})
				}
			}
		}
	}
	return out
}

func (q LogQuery) matches(t time.Time, lr *logspb.LogRecord) bool {
	return inWindow(t, q.Since, q.Until) &&
		lr.GetSeverityNumber() >= q.MinSeverity &&
		(q.TraceID == "" || hex.EncodeToString(lr.GetTraceId()) == q.TraceID) &&
		(q.Event == "" || eventName(lr) == q.Event) &&
		(!q.EventsOnly || eventName(lr) != "")
}

func logTime(lr *logspb.LogRecord) time.Time {
	if t := lr.GetTimeUnixNano(); t != 0 {
		return fromNanos(t)
	}
	return fromNanos(lr.GetObservedTimeUnixNano())
}

func eventName(lr *logspb.LogRecord) string {
	if n := lr.GetEventName(); n != "" {
		return n
	}
	for _, kv := range lr.GetAttributes() {
		if kv.GetKey() == "event.name" {
			return kv.GetValue().GetStringValue()
		}
	}
	return ""
}

// MetricQuery selects metrics.
type MetricQuery struct {
	Since, Until time.Time
	Name         string // exact metric name
	Limit        int
}

// MetricResult is one metric holding only its data points inside the
// query's window. Time is its newest point.
type MetricResult struct {
	Time     time.Time
	Resource *resourcepb.Resource
	Scope    *commonpb.InstrumentationScope
	Metric   *metricspb.Metric
}

// Metrics returns the metrics matching q, newest first.
func (r *Reader) Metrics(ctx context.Context, q MetricQuery) ([]MetricResult, error) {
	limit := clampLimit(q.Limit)
	filter := literalFilter(q.Name)
	var out []MetricResult
	err := r.scan(ctx, SignalMetrics, q.Since, q.Until, func(line []byte) bool {
		if filter != nil && !bytes.Contains(line, filter) {
			return false
		}
		req := new(colmetricpb.ExportMetricsServiceRequest)
		if unmarshalOTLP(line, req) == nil {
			out = q.collect(out, req)
		}
		return false
	}, func() bool { return len(out) >= limit })
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, err
}

func (q MetricQuery) collect(out []MetricResult, req *colmetricpb.ExportMetricsServiceRequest) []MetricResult {
	for _, rm := range req.GetResourceMetrics() {
		for _, sm := range rm.GetScopeMetrics() {
			for _, m := range sm.GetMetrics() {
				if q.Name != "" && m.GetName() != q.Name {
					continue
				}
				if t, ok := trimPoints(m, q.Since, q.Until); ok {
					out = append(out, MetricResult{Time: t, Resource: rm.GetResource(), Scope: sm.GetScope(), Metric: m})
				}
			}
		}
	}
	return out
}

type timed interface{ GetTimeUnixNano() uint64 }

func keepPoints[P timed](pts []P, since, until time.Time, newest *time.Time) []P {
	kept := pts[:0]
	for _, p := range pts {
		t := fromNanos(p.GetTimeUnixNano())
		if inWindow(t, since, until) {
			kept = append(kept, p)
			*newest = latest(*newest, t)
		}
	}
	return kept
}

// trimPoints drops m's data points outside the window and reports whether
// any remain, with the newest point's time.
func trimPoints(m *metricspb.Metric, since, until time.Time) (time.Time, bool) {
	var newest time.Time
	n := 0
	switch d := m.GetData().(type) {
	case *metricspb.Metric_Gauge:
		d.Gauge.DataPoints = keepPoints(d.Gauge.GetDataPoints(), since, until, &newest)
		n = len(d.Gauge.GetDataPoints())
	case *metricspb.Metric_Sum:
		d.Sum.DataPoints = keepPoints(d.Sum.GetDataPoints(), since, until, &newest)
		n = len(d.Sum.GetDataPoints())
	case *metricspb.Metric_Histogram:
		d.Histogram.DataPoints = keepPoints(d.Histogram.GetDataPoints(), since, until, &newest)
		n = len(d.Histogram.GetDataPoints())
	case *metricspb.Metric_ExponentialHistogram:
		d.ExponentialHistogram.DataPoints = keepPoints(d.ExponentialHistogram.GetDataPoints(), since, until, &newest)
		n = len(d.ExponentialHistogram.GetDataPoints())
	case *metricspb.Metric_Summary:
		d.Summary.DataPoints = keepPoints(d.Summary.GetDataPoints(), since, until, &newest)
		n = len(d.Summary.GetDataPoints())
	}
	return newest, n > 0
}

// literalFilter returns s as a cheap byte pre-filter for lines, or nil when s
// is empty or would be escaped in JSON.
func literalFilter(s string) []byte {
	if s == "" {
		return nil
	}
	for _, c := range []byte(s) {
		if c < 0x20 || c >= 0x7f || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return nil
		}
	}
	return []byte(s)
}

// scan calls fn for every complete line of the signal's segments that can
// hold records in [since, until], newest segment first. A line without a
// trailing newline (a torn or still-being-written line) is skipped. After
// each segment, scan stops if enough reports true.
func (r *Reader) scan(ctx context.Context, sig Signal, since, until time.Time, fn func([]byte) bool, enough func() bool) error {
	segs, listErr := listSegments(r.dir, sig)
	if listErr != nil {
		return listErr
	}
	for i := len(segs) - 1; i >= 0; i-- {
		seg := segs[i]
		if !since.IsZero() && seg.day.Add(day).Before(since) {
			continue
		}
		if !until.IsZero() && seg.day.After(until.Add(untilSlack)) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := scanFile(ctx, seg, fn); err != nil {
			return err
		}
		if enough != nil && enough() {
			return nil
		}
	}
	return nil
}

func scanFile(ctx context.Context, seg segmentFile, fn func([]byte) bool) error {
	f, err := os.Open(seg.path)
	if errors.Is(err, os.ErrNotExist) && !seg.gz {
		// Compressed since listing.
		seg.gz, seg.path = true, seg.path+".gz"
		f, err = os.Open(seg.path)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil // evicted since listing
	}
	if err != nil {
		return err
	}
	defer f.Close()
	var src io.Reader = f
	if seg.gz {
		zr, gzErr := gzip.NewReader(f)
		if gzErr != nil {
			return nil // an empty or unreadable segment holds nothing to return
		}
		defer zr.Close()
		src = zr
	}
	br := bufio.NewReaderSize(src, readBufSize)
	for n := 0; ; n++ {
		if n%256 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		line, readErr := readLine(br)
		if readErr != nil {
			// io.EOF leaves a torn or unfinished line; a gzip error ends a
			// segment cut short by a crash. Either way the segment ends here.
			return nil
		}
		if len(line) > MaxLineBytes {
			continue
		}
		if fn(line) {
			return nil
		}
	}
}

// ToTraceRequest regroups span results into one export request, e.g. to
// write them as OTLP/JSON. Results must carry full spans.
func ToTraceRequest(spans []SpanResult) *coltracepb.ExportTraceServiceRequest {
	req := new(coltracepb.ExportTraceServiceRequest)
	byRes := make(map[*resourcepb.Resource]*tracepb.ResourceSpans)
	byScope := make(map[[2]any]*tracepb.ScopeSpans)
	for _, s := range spans {
		if s.Span == nil {
			continue
		}
		rs, ok := byRes[s.Resource]
		if !ok {
			rs = new(tracepb.ResourceSpans)
			rs.Resource = s.Resource
			byRes[s.Resource] = rs
			req.ResourceSpans = append(req.ResourceSpans, rs)
		}
		key := [2]any{s.Resource, s.Scope}
		ss, ok := byScope[key]
		if !ok {
			ss = new(tracepb.ScopeSpans)
			ss.Scope = s.Scope
			byScope[key] = ss
			rs.ScopeSpans = append(rs.ScopeSpans, ss)
		}
		ss.Spans = append(ss.Spans, s.Span)
	}
	return req
}
