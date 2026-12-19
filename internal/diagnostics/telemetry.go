package diagnostics

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"

	"github.com/omniviewdev/omniview/internal/perfemulate"
	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/sampling"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/omniview/internal/telemetry/sent"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/machineclass"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// TelemetryHub is the part of the host's telemetry hub the telemetry routes read.
type TelemetryHub interface {
	Status() hub.Status
	Store() *store.Reader
}

// TelemetrySource returns the running hub, or nil while there is none.
type TelemetrySource func() TelemetryHub

// HubSource adapts a getter of the concrete hub, such as the telemetry service's Hub method,
// so that a nil hub reads as no hub.
func HubSource(get func() *hub.Hub) TelemetrySource {
	return func() TelemetryHub {
		if h := get(); h != nil {
			return h
		}
		return nil
	}
}

// SetTelemetry gives the telemetry routes their hub. The endpoint starts before the telemetry
// service, so the host calls this once the service runs; until then the routes answer 404.
func (s *HTTPServer) SetTelemetry(source TelemetrySource) {
	if s == nil {
		return
	}
	s.telemetry.Store(&source)
}

func (s *HTTPServer) telemetryHub() TelemetryHub {
	source := s.telemetry.Load()
	if source == nil || *source == nil {
		return nil
	}
	return (*source)()
}

const (
	// telemetryQueryTimeout bounds one store scan; the server's write timeout is 15 s.
	telemetryQueryTimeout = 10 * time.Second
	pluginServicePrefix   = "omniview.plugin."
	// telemetryResponseCap bounds an NDJSON response (collection architecture §2.9).
	telemetryResponseCap = 16 << 20
	traceIDHexLen        = 32
)

// TelemetryStatus is the answer of /diagnostics/v1/telemetry/status.
type TelemetryStatus struct {
	Level       string `json:"level"`
	LevelSource string `json:"level_source"`
	// StoreWrites is false while the level is off or the disk is critically low.
	StoreWrites bool                     `json:"store_writes"`
	Disk        TelemetryDiskStatus      `json:"disk"`
	Store       TelemetryStoreStatus     `json:"store"`
	Sampling    TelemetrySamplingStatus  `json:"sampling"`
	Upload      TelemetrySelectionStatus `json:"upload_selection"`
	// Dropped counts spans and aggregate series kept from the store, by reason.
	Dropped map[string]uint64 `json:"dropped"`
}

// TelemetryDiskStatus is the janitor's view of disk pressure.
type TelemetryDiskStatus struct {
	Level     string  `json:"level"`
	FreeBytes *uint64 `json:"free_bytes,omitempty"`
}

// TelemetryStoreStatus counts the local store's writes since the host started.
type TelemetryStoreStatus struct {
	Queued       int               `json:"queued"`
	Written      uint64            `json:"written"`
	WrittenBytes uint64            `json:"written_bytes"`
	Rotations    uint64            `json:"rotations"`
	Compressed   uint64            `json:"compressed"`
	Evicted      uint64            `json:"evicted"`
	Errors       uint64            `json:"errors"`
	Dropped      map[string]uint64 `json:"dropped"`
}

// TelemetrySamplingStatus counts what the keep processor and the aggregator did.
type TelemetrySamplingStatus struct {
	Sampled           int64 `json:"sampled"`
	Promoted          int64 `json:"promoted"`
	Rescued           int64 `json:"rescued"`
	Followed          int64 `json:"followed"`
	Evicted           int64 `json:"evicted"`
	Held              int   `json:"held"`
	AggregatorDropped int64 `json:"aggregator_dropped"`
}

// TelemetrySelectionStatus counts what the upload selector picked and held back. It says
// nothing about whether anything was sent.
type TelemetrySelectionStatus struct {
	Traces      int64 `json:"traces"`
	ErrorTraces int64 `json:"error_traces"`
	Spans       int64 `json:"spans"`
	Mode        int64 `json:"dropped_mode"`
	ErrorBudget int64 `json:"dropped_error_budget"`
	RootRate    int64 `json:"dropped_root_rate"`
	DayBudget   int64 `json:"dropped_day_budget"`
	NoRoot      int64 `json:"dropped_no_root"`
}

func telemetryStatus(st hub.Status) TelemetryStatus {
	disk := TelemetryDiskStatus{Level: st.Disk.Level.String(), FreeBytes: nil}
	if st.Disk.FreeKnown {
		free := st.Disk.FreeBytes
		disk.FreeBytes = &free
	}
	return TelemetryStatus{
		Level:       string(st.Level),
		LevelSource: st.LevelSource.String(),
		StoreWrites: st.StoreWrites,
		Disk:        disk,
		Store: TelemetryStoreStatus{
			Queued:       st.Store.Queued,
			Written:      st.Store.Written,
			WrittenBytes: st.Store.WrittenBytes,
			Rotations:    st.Store.Rotations,
			Compressed:   st.Store.Compressed,
			Evicted:      st.Store.Evicted,
			Errors:       st.Store.Errors,
			Dropped:      nonNil(st.Store.Dropped),
		},
		Sampling: TelemetrySamplingStatus{
			Sampled:           st.Keep.Sampled,
			Promoted:          st.Keep.Promoted,
			Rescued:           st.Keep.Rescued,
			Followed:          st.Keep.Followed,
			Evicted:           st.Keep.Evicted,
			Held:              st.Keep.Held,
			AggregatorDropped: st.AggregatorDropped,
		},
		Upload: TelemetrySelectionStatus{
			Traces:      st.Selector.Traces,
			ErrorTraces: st.Selector.ErrorTraces,
			Spans:       st.Selector.Spans,
			Mode:        st.Selector.Mode,
			ErrorBudget: st.Selector.ErrorBudget,
			RootRate:    st.Selector.RootRate,
			DayBudget:   st.Selector.DayBudget,
			NoRoot:      st.Selector.NoRoot,
		},
		Dropped: nonNil(st.Dropped),
	}
}

// MachineStatus is the answer of /diagnostics/v1/machine: this machine's class as the host
// scores it (plans/06 section 2.2). It is read on each request, so on_battery and the tier
// follow the power state; the host resource keeps the tier it had at startup.
type MachineStatus struct {
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	OSVersion     string `json:"os_version,omitempty"`
	LogicalCPUs   int    `json:"logical_cpus"`
	TotalMemBytes uint64 `json:"total_mem_bytes,omitempty"`
	OnBattery     bool   `json:"on_battery"`
	CPUClass      string `json:"cpu_class"`
	MemClass      string `json:"mem_class"`
	Score         int    `json:"score"`
	PerfTier      string `json:"perf_tier"`
	WebviewEngine string `json:"webview_engine"`
	// Emulated is true when `task run:lowend` set the machine class (internal/perfemulate).
	Emulated bool `json:"emulated,omitempty"`
}

func machineStatus(m machineclass.Info) MachineStatus {
	return MachineStatus{
		OS:            m.OS,
		Arch:          m.Arch,
		OSVersion:     m.OSVersion,
		LogicalCPUs:   m.LogicalCPUs,
		TotalMemBytes: m.TotalMemBytes,
		OnBattery:     m.OnBattery,
		CPUClass:      m.CPUClass(),
		MemClass:      m.MemClass(),
		Score:         machineclass.Score(m.LogicalCPUs, m.TotalMemBytes, m.OnBattery || m.LowPower),
		PerfTier:      m.PerfTier(),
		WebviewEngine: machineclass.WebviewEngine(m.OS),
	}
}

func nonNil(m map[string]uint64) map[string]uint64 {
	if m == nil {
		return map[string]uint64{}
	}
	return m
}

// telemetryRoute names the telemetry route a path asks for, with the trace id for a trace.
func telemetryRoute(path string) (string, string, bool) {
	rest, versioned := strings.CutPrefix(path, "/diagnostics/v1/")
	if !versioned {
		return "", "", false
	}
	switch rest {
	case "telemetry/status", "machine", "sent", "spans", "aggregates", "logs", "events", routeCrashes, routeFlight:
		return rest, "", true
	}
	if id, isCrash := strings.CutPrefix(rest, "crashes/"); isCrash {
		return routeCrash, id, true
	}
	if id, isFlight := strings.CutPrefix(rest, "flight/"); isFlight {
		return routeFlightFile, id, true
	}
	if id, isTrace := strings.CutPrefix(rest, "traces/"); isTrace {
		return "traces", id, true
	}
	return "", "", false
}

// telemetryError answers with the JSON error body the other routes use.
func telemetryError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorBody{Error: errorDetail{Code: code, Message: message}})
}

// errorBody is the error answer every diagnostics route shares.
type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// serveTelemetry answers the telemetry routes (collection architecture §2.9) and reports
// whether the path was one of them. The caller has already checked the request's origin,
// token and generation, and that it is a GET.
func (s *HTTPServer) serveTelemetry(w http.ResponseWriter, r *http.Request) bool {
	route, arg, ok := telemetryRoute(r.URL.Path)
	if !ok {
		return false
	}
	if route == "machine" {
		w.Header().Set("Content-Type", "application/json")
		info, emulated := perfemulate.Detect()
		status := machineStatus(info)
		status.Emulated = emulated
		_ = json.NewEncoder(w).Encode(status)
		return true
	}
	if route == "sent" {
		s.serveSent(w, r)
		return true
	}
	h := s.telemetryHub()
	if h == nil {
		telemetryError(w, http.StatusNotFound, "telemetry_unavailable", "the telemetry hub is not running")
		return true
	}
	st := h.Status()
	if route == "telemetry/status" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(telemetryStatus(st))
		return true
	}
	if st.Level == privacy.LevelOff {
		telemetryError(w, http.StatusNotFound, "telemetry_off", "telemetry is off, so its local store is not served")
		return true
	}
	switch route {
	case routeCrashes, routeCrash, routeFlight, routeFlightFile:
		s.serveLocal(w, r, route, arg)
		return true
	}
	ctx, cancel := context.WithTimeout(r.Context(), telemetryQueryTimeout)
	defer cancel()
	q := r.URL.Query()
	var (
		lines [][]byte
		limit int
		err   error
	)
	switch route {
	case "spans":
		lines, limit, err = querySpans(ctx, h.Store(), q)
	case "traces":
		lines, err = queryTrace(ctx, h.Store(), arg)
	case "aggregates":
		lines, limit, err = queryAggregates(ctx, h.Store(), q)
	case "logs":
		lines, limit, err = queryLogs(ctx, h.Store(), q, false)
	case "events":
		lines, limit, err = queryLogs(ctx, h.Store(), q, true)
	}
	if err != nil {
		var bad queryError
		if errors.As(err, &bad) {
			telemetryError(w, http.StatusBadRequest, "invalid_request", string(bad))
		} else {
			telemetryError(w, http.StatusInternalServerError, "operation_failed", "reading the telemetry store failed")
		}
		return true
	}
	responseCap := int(s.telemetryCap.Load())
	if responseCap <= 0 {
		responseCap = telemetryResponseCap
	}
	writeNDJSON(w, lines, limit, responseCap)
	return true
}

// serveSent answers /diagnostics/v1/sent?since&signal&limit: the newest limit payloads the upload endpoint accepted, oldest first,
// one {signal, time, body} object per line with the body as OTLP/JSON. It reads the ledger on disk, so it needs no hub and answers
// at every level, off included: the ledger is what was sent, whatever the level is now.
func (s *HTTPServer) serveSent(w http.ResponseWriter, r *http.Request) {
	lines, limit, err := querySent(s.sentDir, r.URL.Query())
	if err != nil {
		var bad queryError
		if errors.As(err, &bad) {
			telemetryError(w, http.StatusBadRequest, "invalid_request", string(bad))
		} else {
			telemetryError(w, http.StatusInternalServerError, "operation_failed", "reading the sent ledger failed")
		}
		return
	}
	responseCap := int(s.telemetryCap.Load())
	if responseCap <= 0 {
		responseCap = telemetryResponseCap
	}
	writeNDJSON(w, lines, limit, responseCap)
}

func querySent(dir string, q url.Values) ([][]byte, int, error) {
	since, err := sentSince(q.Get("since"))
	if err != nil {
		return nil, 0, err
	}
	n, err := limitParam(q)
	if err != nil {
		return nil, 0, err
	}
	signal := q.Get("signal")
	if signal != "" && !sent.ValidSignal(signal) {
		return nil, 0, queryError("signal must be traces, metrics, logs or crash")
	}
	limit := effectiveLimit(n)
	lines, err := readSent(dir, sent.Query{Since: since, Signal: signal}, limit)
	return lines, limit, err
}

func sentSince(v string) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	t, err := sent.ParseSince(v, time.Now())
	if err != nil {
		return time.Time{}, queryError(err.Error())
	}
	return t, nil
}

func readSent(dir string, q sent.Query, limit int) ([][]byte, error) {
	entries, err := sent.Read(dir, q, limit)
	if err != nil {
		return nil, err
	}
	lines := make([][]byte, 0, len(entries))
	for _, e := range entries {
		line, merr := json.Marshal(e)
		if merr != nil {
			return nil, merr
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// queryError is a query parameter the route cannot use; its text names the parameter.
type queryError string

func (e queryError) Error() string { return string(e) }

// writeNDJSON writes one line per record, stopping before the response cap. Headers say how
// many records were written and why the answer may be incomplete: "size" when the cap cut it,
// "limit" when it holds as many records as the limit allowed.
func writeNDJSON(w http.ResponseWriter, lines [][]byte, limit, responseCap int) {
	total, n := 0, 0
	for _, line := range lines {
		if total+len(line)+1 > responseCap {
			break
		}
		total += len(line) + 1
		n++
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("X-Diagnostics-Records", strconv.Itoa(n))
	switch {
	case n < len(lines):
		w.Header().Set("X-Diagnostics-Truncated", "size")
	case limit > 0 && len(lines) >= limit:
		w.Header().Set("X-Diagnostics-Truncated", "limit")
	}
	w.WriteHeader(http.StatusOK)
	for _, line := range lines[:n] {
		_, _ = w.Write(line) //nolint:gosec // OTLP/JSON or JSON records served as NDJSON with nosniff to a token-holding loopback client, never HTML
		_, _ = w.Write([]byte{'\n'})
	}
}

func querySpans(ctx context.Context, r *store.Reader, q url.Values) ([][]byte, int, error) {
	since, until, err := window(q)
	if err != nil {
		return nil, 0, err
	}
	limit, err := limitParam(q)
	if err != nil {
		return nil, 0, err
	}
	minMS, err := nonNegativeInt(q, "min_ms")
	if err != nil {
		return nil, 0, err
	}
	query := store.SpanQuery{
		Since:       since,
		Until:       until,
		Name:        q.Get("name"),
		Service:     service(q),
		MinDuration: time.Duration(minMS) * time.Millisecond,
		ErrorsOnly:  false,
		Limit:       limit,
		Full:        false,
	}
	switch q.Get("status") {
	case "":
	case store.StatusError:
		query.ErrorsOnly = true
	default:
		return nil, 0, queryError("status must be error")
	}
	switch q.Get("full") {
	case "", "0":
	case "1":
		query.Full = true
	default:
		return nil, 0, queryError("full must be 0 or 1")
	}
	spans, err := r.Spans(ctx, query)
	if err != nil {
		return nil, 0, err
	}
	lines, err := spanLines(spans, query.Full)
	return lines, effectiveLimit(limit), err
}

func queryTrace(ctx context.Context, r *store.Reader, id string) ([][]byte, error) {
	if !isTraceID(id) {
		return nil, queryError("trace id must be 32 hex digits")
	}
	spans, err := r.Trace(ctx, strings.ToLower(id))
	if err != nil {
		return nil, err
	}
	return spanLines(spans, true)
}

func isTraceID(id string) bool {
	_, err := hex.DecodeString(id)
	return err == nil && len(id) == traceIDHexLen
}

// spanLines writes a summary per span, or, for full spans, one OTLP/JSON trace request
// holding the span with its resource and scope.
func spanLines(spans []store.SpanResult, full bool) ([][]byte, error) {
	lines := make([][]byte, 0, len(spans))
	for _, sp := range spans {
		var (
			line []byte
			err  error
		)
		if full {
			line, err = store.MarshalOTLPJSON(store.ToTraceRequest([]store.SpanResult{sp}))
		} else {
			line, err = json.Marshal(sp.SpanSummary)
		}
		if err != nil {
			return nil, err
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// queryAggregates returns the per-minute span aggregates, one OTLP/JSON metrics request per
// stored minute, keeping only the series of the named span when name is set.
func queryAggregates(ctx context.Context, r *store.Reader, q url.Values) ([][]byte, int, error) {
	since, until, err := window(q)
	if err != nil {
		return nil, 0, err
	}
	limit, err := limitParam(q)
	if err != nil {
		return nil, 0, err
	}
	results, err := r.Metrics(ctx, store.MetricQuery{Since: since, Until: until, Name: sampling.SpanDurationMetric, Limit: limit})
	if err != nil {
		return nil, 0, err
	}
	name := q.Get("name")
	lines := make([][]byte, 0, len(results))
	for _, m := range results {
		if name != "" && !keepOperation(m.Metric, name) {
			continue
		}
		line, encodeErr := store.MarshalOTLPJSON(&colmetricpb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
			Resource:     m.Resource,
			ScopeMetrics: []*metricspb.ScopeMetrics{{Scope: m.Scope, Metrics: []*metricspb.Metric{m.Metric}}},
		}}})
		if encodeErr != nil {
			return nil, 0, encodeErr
		}
		lines = append(lines, line)
	}
	return lines, effectiveLimit(limit), nil
}

// keepOperation drops the aggregate points of other span names and reports whether any are
// left. The metric is the reader's own copy.
func keepOperation(m *metricspb.Metric, name string) bool {
	h := m.GetExponentialHistogram()
	if h == nil {
		return false
	}
	kept := h.GetDataPoints()[:0]
	for _, dp := range h.GetDataPoints() {
		for _, kv := range dp.GetAttributes() {
			if kv.GetKey() == string(sampling.SpanOperationKey) && kv.GetValue().GetStringValue() == name {
				kept = append(kept, dp)
				break
			}
		}
	}
	h.DataPoints = kept
	return len(kept) > 0
}

func severityOf(level string) (logspb.SeverityNumber, bool) {
	switch level {
	case "trace":
		return logspb.SeverityNumber_SEVERITY_NUMBER_TRACE, true
	case "debug":
		return logspb.SeverityNumber_SEVERITY_NUMBER_DEBUG, true
	case "info":
		return logspb.SeverityNumber_SEVERITY_NUMBER_INFO, true
	case "warn":
		return logspb.SeverityNumber_SEVERITY_NUMBER_WARN, true
	case store.StatusError:
		return logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, true
	case "fatal":
		return logspb.SeverityNumber_SEVERITY_NUMBER_FATAL, true
	}
	return logspb.SeverityNumber_SEVERITY_NUMBER_UNSPECIFIED, false
}

// logFilters reads the logs route's own filters: event, trace_id and level.
func logFilters(query *store.LogQuery, q url.Values) error {
	query.Event = q.Get("event")
	if id := q.Get("trace_id"); id != "" {
		if !isTraceID(id) {
			return queryError("trace_id must be 32 hex digits")
		}
		query.TraceID = strings.ToLower(id)
	}
	if level := q.Get("level"); level != "" {
		sev, known := severityOf(level)
		if !known {
			return queryError("level must be trace, debug, info, warn, error or fatal")
		}
		query.MinSeverity = sev
	}
	return nil
}

// queryLogs returns log records, or for events only the records that carry a declared event
// name, one OTLP/JSON logs request per record.
func queryLogs(ctx context.Context, r *store.Reader, q url.Values, events bool) ([][]byte, int, error) {
	since, until, err := window(q)
	if err != nil {
		return nil, 0, err
	}
	limit, err := limitParam(q)
	if err != nil {
		return nil, 0, err
	}
	query := store.LogQuery{Since: since, Until: until, Service: service(q), Limit: limit, EventsOnly: events} //nolint:exhaustruct // set below
	if events {
		query.Event = q.Get("name")
	} else if err = logFilters(&query, q); err != nil {
		return nil, 0, err
	}
	records, err := r.Logs(ctx, query)
	if err != nil {
		return nil, 0, err
	}
	lines := make([][]byte, 0, len(records))
	for _, rec := range records {
		line, encodeErr := store.MarshalOTLPJSON(&collogpb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
			Resource:  rec.Resource,
			ScopeLogs: []*logspb.ScopeLogs{{Scope: rec.Scope, LogRecords: []*logspb.LogRecord{rec.Record}}},
		}}})
		if encodeErr != nil {
			return nil, 0, encodeErr
		}
		lines = append(lines, line)
	}
	return lines, effectiveLimit(limit), nil
}

// service reads plugin=<id> as that plugin's service name, or service=<name> as given.
func service(q url.Values) string {
	if id := q.Get("plugin"); id != "" {
		return pluginServicePrefix + id
	}
	return q.Get("service")
}

// window reads since and until. Each is an RFC 3339 time or a duration back from now, such
// as 15m.
func window(q url.Values) (time.Time, time.Time, error) {
	since, err := timeParam(q, "since")
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	until, err := timeParam(q, "until")
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if !since.IsZero() && !until.IsZero() && until.Before(since) {
		return time.Time{}, time.Time{}, queryError("until is before since")
	}
	return since, until, nil
}

func timeParam(q url.Values, key string) (time.Time, error) {
	v := q.Get(key)
	if v == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t, nil
	}
	if d, err := time.ParseDuration(v); err == nil && d >= 0 {
		return time.Now().Add(-d), nil
	}
	return time.Time{}, queryError(key + " must be an RFC 3339 time or a duration such as 15m")
}

func effectiveLimit(n int) int {
	if n == 0 {
		return store.DefaultLimit
	}
	return n
}

func limitParam(q url.Values) (int, error) {
	n, err := nonNegativeInt(q, "limit")
	if err != nil {
		return 0, err
	}
	if n > store.MaxLimit {
		return 0, queryError("limit is at most " + strconv.Itoa(store.MaxLimit))
	}
	return n, nil
}

func nonNegativeInt(q url.Values, key string) (int, error) {
	v := q.Get(key)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, queryError(key + " must be a whole number")
	}
	return n, nil
}
