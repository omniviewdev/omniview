package telemetry

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/internal/telemetry/stall"
	"github.com/omniviewdev/plugin-sdk/pkg/diagnostics"
	lifecyclepb "github.com/omniviewdev/plugin-sdk/proto/v1/lifecycle"
)

// Plugin diagnostics pull in-plugin measurements over the lifecycle RPC and
// surface them through a reader-level producer, so the existing collector's
// limits, captures, comparison, /metrics and OTLP forwarding apply unchanged.
//
// Identity is host-owned: every point is labelled with the plugin ID of the
// host's own record, never a value from the reply. Sampling runs in its own
// goroutine; the producer only reads the cache.

const (
	pluginDiagnosticsInterval = 2 * time.Second
	pluginDiagnosticsTimeout  = 500 * time.Millisecond
	// pluginDiagnosticsStale is three polling intervals.
	pluginDiagnosticsStale = 3 * pluginDiagnosticsInterval
	rpcFailureThreshold    = 3

	maxPluginDiagnosticsBytes = 64 << 10
	// Byte cost charged against the host-wide budget: a point, each of its attributes, each bucket.
	pointCost, attrCost, bucketCost = 96, 48, 16
	// Host-wide budgets. The collector rejects a whole sample over 256 KiB and a
	// metric over 64 series, so plugin data gets a fixed share of both.
	maxPluginDiagnosticsPlugins = 32
	// A plugin sends at most the most the host can grant plus the reserved runtime slots.
	maxPluginDiagnosticsNames   = diagnostics.MaxGrantedMetrics + diagnostics.RuntimeSlots
	maxPluginSeriesPerMetric    = 64
	pluginDiagnosticsByteBudget = 96 << 10

	// PluginDiagnosticsMetricBudget is the metric slots the host grants a schema 2 plugin
	// (outside the reserved runtime slots). A schema 1 plugin keeps its own limit of
	// legacyPluginDiagnosticsMetrics.
	PluginDiagnosticsMetricBudget = diagnostics.MaxMetrics
	// PluginDiagnosticsSchema is the newest payload schema the host asks for.
	PluginDiagnosticsSchema = diagnostics.SchemaVersion

	// A plugin built before SDK 0.53 answers schema 1, with at most this many metrics. The SDK no longer serves
	// that schema, so the host names what it still reads of one.
	legacyPluginDiagnosticsSchema  = 1
	legacyPluginDiagnosticsMetrics = 24

	// PluginDiagnosticsStatusMetric is the host-owned availability gauge.
	PluginDiagnosticsStatusMetric = "omniview.plugin.diagnostics.status"
	// PluginHealthMetric is the host-owned readiness gauge: one series per plugin, labelled with the
	// readiness the plugin reports. PluginHealthReasonsMetric carries the closed reason codes a
	// degraded or failing plugin reports; it never carries free text.
	PluginHealthMetric        = "omniview.plugin.health"
	PluginHealthReasonsMetric = "omniview.plugin.health.reasons"
	pluginDiagnosticsScope    = "omniview/plugin-diagnostics"
)

// Availability states reported by PluginDiagnosticsStatusMetric. A plugin that
// is not "ok" or "truncated" contributes no measurement points.
const (
	DiagnosticsOK          = "ok"
	DiagnosticsTruncated   = "truncated"
	DiagnosticsUnsupported = "unsupported"
	DiagnosticsError       = "error"
	DiagnosticsInvalid     = "invalid"
	DiagnosticsStale       = "stale"
)

// PluginDiagnosticsTarget is one running plugin backend. Generation is a
// comparable token that changes whenever the backend is replaced; a
// capability probe result is only reused for the same generation.
type PluginDiagnosticsTarget struct {
	PluginID   string
	Generation any
	Fetch      func(ctx context.Context) (*lifecyclepb.GetDiagnosticsResponse, error)
	// Health reads the plugin's readiness. Nil, or an Unimplemented reply, means the plugin reports none.
	Health func(ctx context.Context) (*lifecyclepb.HealthCheckResponse, error)
}

type pluginDiagnosticsEntry struct {
	generation any
	ordinal    uint64
	window     stall.RPCWindow
	failures   int
	firstFail  time.Time
	state      string
	inFlight   bool
	at         time.Time
	reply      *validatedDiagnostics
	health     *validatedHealth
	probeStart time.Time
	healthAt   time.Time
}

// validatedHealth is the readiness of one plugin, reduced to closed tokens.
type validatedHealth struct {
	state   string
	reasons []healthReason
}

// healthReason is one reason code with the times it was reported, summed over scopes.
type healthReason struct {
	code  string
	count uint32
}

type validatedDiagnostics struct {
	startNano int64
	metrics   []*lifecyclepb.DiagMetric
	truncated bool
	schema    uint32
}

var pluginDiagnostics = struct {
	sync.Mutex
	entries map[string]*pluginDiagnosticsEntry
	monitor *stall.Monitor
	ordinal uint64
	stop    context.CancelFunc
	now     func() time.Time
}{
	Mutex: sync.Mutex{}, entries: map[string]*pluginDiagnosticsEntry{},
	monitor: nil, ordinal: 0, stop: nil, now: time.Now,
}

// RegisterPluginDiagnosticsSource supplies running backends and starts the
// polling goroutine. Passing nil stops polling and drops every cached reply.
func RegisterPluginDiagnosticsSource(source func() []PluginDiagnosticsTarget) {
	pluginDiagnostics.Lock()
	if pluginDiagnostics.stop != nil {
		pluginDiagnostics.stop()
		pluginDiagnostics.stop = nil
	}
	pluginDiagnostics.entries = map[string]*pluginDiagnosticsEntry{}
	if source == nil {
		pluginDiagnostics.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	pluginDiagnostics.stop = cancel
	pluginDiagnostics.Unlock()
	go func() {
		ticker := time.NewTicker(pluginDiagnosticsInterval)
		defer ticker.Stop()
		for {
			pollPluginDiagnostics(ctx, source())
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// StopPluginDiagnostics ends polling (telemetry shutdown).
func StopPluginDiagnostics() { RegisterPluginDiagnosticsSource(nil) }

// pollPluginDiagnostics starts at most one call in flight per plugin and never
// waits for them: a slow plugin cannot delay others or the collector.
func pollPluginDiagnostics(ctx context.Context, targets []PluginDiagnosticsTarget) {
	sort.Slice(targets, func(i, j int) bool { return targets[i].PluginID < targets[j].PluginID })
	pluginDiagnostics.Lock()
	if ctx.Err() != nil {
		pluginDiagnostics.Unlock()
		return
	}
	window := pluginDiagnostics.monitor.RPCWindow()
	live := make(map[string]bool, len(targets))
	var launch []launchedDiagnostics
	for _, target := range targets {
		if len(live) >= maxPluginDiagnosticsPlugins {
			break
		}
		if !pluginIDPattern.MatchString(target.PluginID) || target.Fetch == nil {
			continue
		}
		live[target.PluginID] = true
		entry := pluginDiagnostics.entries[target.PluginID]
		if entry == nil || entry.generation != target.Generation {
			// New or replaced backend: the old reply and probe result are void.
			pluginDiagnostics.ordinal++
			entry = new(pluginDiagnosticsEntry)
			entry.generation = target.Generation
			entry.ordinal = pluginDiagnostics.ordinal
			pluginDiagnostics.entries[target.PluginID] = entry
		}
		skipDiagnostics := entry.state == DiagnosticsUnsupported
		if entry.inFlight || (skipDiagnostics && target.Health == nil) {
			continue
		}
		entry.inFlight = true
		launch = append(launch, launchedDiagnostics{target: target, skipDiagnostics: skipDiagnostics})
	}
	for id := range pluginDiagnostics.entries {
		if !live[id] {
			delete(pluginDiagnostics.entries, id)
		}
	}
	pluginDiagnostics.Unlock()
	for _, l := range launch {
		go fetchPluginDiagnostics(ctx, l.target, l.skipDiagnostics, window)
	}
}

// launchedDiagnostics is one poll: a plugin whose diagnostics are known to be unsupported is
// polled for its readiness alone.
type launchedDiagnostics struct {
	target          PluginDiagnosticsTarget
	skipDiagnostics bool
}

func fetchPluginDiagnostics(ctx context.Context, target PluginDiagnosticsTarget, skipDiagnostics bool, window stall.RPCWindow) {
	start := time.Now()
	state, valid := DiagnosticsUnsupported, (*validatedDiagnostics)(nil)
	if !skipDiagnostics {
		state, valid = fetchDiagnosticsReply(ctx, target)
	}
	healthStart := time.Now()
	var health *validatedHealth
	code := codes.Unimplemented
	if target.Health != nil {
		health, code = fetchPluginHealth(ctx, target)
	}
	end := time.Now()
	pluginDiagnostics.Lock()
	entry := pluginDiagnostics.entries[target.PluginID]
	if ctx.Err() != nil || entry == nil || entry.generation != target.Generation {
		pluginDiagnostics.Unlock()
		return // backend replaced or removed while the call was in flight
	}
	entry.inFlight = false
	entry.state = state
	if !skipDiagnostics {
		entry.reply = valid
		if valid != nil {
			entry.at = pluginDiagnostics.now()
		}
	}
	if target.Health != nil && (code == codes.OK || code == codes.Unimplemented) {
		entry.health = health
		// A probe already in flight at opt-in does not belong to the new interval.
		entry.probeStart = healthStart
		entry.healthAt = pluginDiagnostics.now()
	}

	// Three consecutive failed readiness RPCs, not a plugin reporting unhealthy.
	// This diagnostic never participates in recovery or issues another call.
	if entry.window != window {
		entry.window = window
		entry.failures = 0
	}
	if window == (stall.RPCWindow{}) || (code != codes.DeadlineExceeded && code != codes.Unavailable) {
		entry.failures = 0
		pluginDiagnostics.Unlock()
		return
	}
	if entry.failures == 0 {
		entry.firstFail = healthStart
	}
	entry.failures++
	capture := entry.failures >= rpcFailureThreshold
	ordinal, elapsed := entry.ordinal, end.Sub(entry.firstFail)
	pluginDiagnostics.Unlock()
	if capture {
		window.Snapshot(ordinal, code == codes.DeadlineExceeded, healthStart.Sub(start), end.Sub(healthStart), elapsed)
	}
}

func fetchDiagnosticsReply(ctx context.Context, target PluginDiagnosticsTarget) (string, *validatedDiagnostics) {
	callCtx, cancel := context.WithTimeout(ctx, pluginDiagnosticsTimeout)
	defer cancel()
	reply, err := target.Fetch(callCtx)
	switch {
	case err != nil && status.Code(err) == codes.Unimplemented:
		return DiagnosticsUnsupported, nil
	case err != nil:
		return DiagnosticsError, nil
	}
	valid, ok := validatePluginDiagnostics(target.PluginID, reply)
	switch {
	case !ok:
		return DiagnosticsInvalid, nil
	case valid.truncated:
		return DiagnosticsTruncated, valid
	}
	return DiagnosticsOK, valid
}

// fetchPluginHealth discards error text at the RPC boundary.
func fetchPluginHealth(ctx context.Context, target PluginDiagnosticsTarget) (*validatedHealth, codes.Code) {
	callCtx, cancel := context.WithTimeout(ctx, pluginDiagnosticsTimeout)
	defer cancel()
	reply, err := target.Health(callCtx)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, codes.DeadlineExceeded
	}
	if err != nil {
		return nil, status.Code(err)
	}
	return validatePluginHealth(reply), codes.OK
}

// healthState is the token of a readiness; empty for a plugin that reports none or one this host
// does not know.
func healthState(readiness lifecyclepb.HealthReadiness) string {
	switch readiness {
	case lifecyclepb.HealthReadiness_HEALTH_READINESS_STARTING:
		return "starting"
	case lifecyclepb.HealthReadiness_HEALTH_READINESS_READY:
		return "ready"
	case lifecyclepb.HealthReadiness_HEALTH_READINESS_DEGRADED:
		return "degraded"
	case lifecyclepb.HealthReadiness_HEALTH_READINESS_FAILING:
		return "failing"
	case lifecyclepb.HealthReadiness_HEALTH_READINESS_UNSPECIFIED:
		return ""
	default:
		return ""
	}
}

// healthReasonOther is the reason of a code this host does not know.
const healthReasonOther = "other"

// maxHealthReasons bounds the reasons read from one reply: the closed code set times two scopes.
const maxHealthReasons = 16

// validatePluginHealth reduces a reply to the closed readiness states and reason codes. Reasons
// matter only below READY. A readiness this host does not know, or none (a plugin built before
// SDK 0.53), gives nil: unknown is absent, never guessed.
func validatePluginHealth(reply *lifecyclepb.HealthCheckResponse) *validatedHealth {
	state := healthState(reply.GetReadiness())
	if state == "" {
		return nil
	}
	out := &validatedHealth{state: state, reasons: nil}
	if state != "degraded" && state != "failing" {
		return out
	}
	counts := map[string]uint32{}
	for i, reason := range reply.GetReasons() {
		if i >= maxHealthReasons {
			break
		}
		code := healthReasonCode(reason.GetCode())
		counts[code] = satAdd(counts[code], reason.GetCount())
	}
	for code, count := range counts {
		out.reasons = append(out.reasons, healthReason{code: code, count: count})
	}
	sort.Slice(out.reasons, func(i, j int) bool { return out.reasons[i].code < out.reasons[j].code })
	return out
}

func satAdd(a, b uint32) uint32 {
	if math.MaxUint32-a < b {
		return math.MaxUint32
	}
	return a + b
}

// healthReasonCode is the lower-case name of a reason code, or "other" for a code from a newer plugin.
func healthReasonCode(code lifecyclepb.DegradedReasonCode) string {
	if code <= lifecyclepb.DegradedReasonCode_DEGRADED_REASON_CODE_UNSPECIFIED ||
		code > lifecyclepb.DegradedReasonCode_DEGRADED_REASON_CODE_CONFIG_INVALID {
		return healthReasonOther
	}
	return strings.ToLower(strings.TrimPrefix(code.String(), "DEGRADED_REASON_CODE_"))
}

// validatePluginDiagnostics rejects the whole reply for a schema the host did not ask for,
// wrong plugin_id or oversize payload, and drops (never clamps) nonconforming metrics and
// points. A schema 1 reply holds at most legacyPluginDiagnosticsMetrics metrics and none of the
// schema 2 fields. A schema 2 reply holds at most the granted budget plus the reserved runtime metrics.
func validatePluginDiagnostics(pluginID string, reply *lifecyclepb.GetDiagnosticsResponse) (*validatedDiagnostics, bool) {
	schema := reply.GetSchemaVersion()
	if reply == nil || schema < legacyPluginDiagnosticsSchema || schema > PluginDiagnosticsSchema ||
		reply.GetPluginId() != pluginID || reply.GetProcessStartUnixNs() <= 0 || proto.Size(reply) > maxPluginDiagnosticsBytes {
		return nil, false
	}
	budget := legacyPluginDiagnosticsMetrics
	if schema >= diagnostics.SchemaVersion {
		budget = PluginDiagnosticsMetricBudget
	}
	out := &validatedDiagnostics{startNano: reply.GetProcessStartUnixNs(), metrics: nil, truncated: reply.GetTruncated(), schema: schema}
	seen := map[string]bool{}
	plain, runtime := 0, 0
	for _, metric := range reply.GetMetrics() {
		reserved := strings.HasPrefix(metric.GetName(), diagnostics.RuntimePrefix)
		if reserved {
			runtime++
		} else {
			plain++
		}
		if (reserved && (schema < diagnostics.SchemaVersion || runtime > diagnostics.RuntimeSlots)) || (!reserved && plain > budget) {
			out.truncated = true
			continue
		}
		clean, ok := validateDiagMetric(schema, metric)
		if !ok || seen[metric.GetName()] {
			out.truncated = true
			continue
		}
		seen[metric.GetName()] = true
		if len(clean.Points) < len(metric.GetPoints()) {
			out.truncated = true
		}
		if len(clean.Points) > 0 {
			out.metrics = append(out.metrics, clean)
		}
	}
	return out, true
}

func validateDiagMetric(schema uint32, metric *lifecyclepb.DiagMetric) (*lifecyclepb.DiagMetric, bool) {
	kind := metric.GetKind()
	if !diagnostics.ValidName(metric.GetName()) || !diagnostics.ValidUnit(metric.GetUnit()) ||
		kind < lifecyclepb.DiagKind_DIAG_KIND_COUNTER || kind > lifecyclepb.DiagKind_DIAG_KIND_HISTOGRAM {
		return nil, false
	}
	clean := &lifecyclepb.DiagMetric{Name: metric.GetName(), Unit: metric.GetUnit(), Kind: kind}
	seen := map[string]bool{}
	for _, point := range metric.GetPoints() {
		if len(clean.Points) >= diagnostics.MaxPoints {
			break
		}
		id, ok := validateDiagPoint(schema, kind, point)
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		clean.Points = append(clean.Points, point)
	}
	return clean, true
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func validateDiagPoint(schema uint32, kind lifecyclepb.DiagKind, point *lifecyclepb.DiagPoint) (string, bool) {
	id, ok := pointIdentity(schema, point)
	if !ok {
		return "", false
	}
	switch kind {
	case lifecyclepb.DiagKind_DIAG_KIND_COUNTER:
		return id, finite(point.GetValue()) && point.GetValue() >= 0 && point.GetExp() == nil && point.GetExemplar() == nil
	case lifecyclepb.DiagKind_DIAG_KIND_GAUGE:
		return id, finite(point.GetValue()) && point.GetExp() == nil && point.GetExemplar() == nil
	case lifecyclepb.DiagKind_DIAG_KIND_UNSPECIFIED, lifecyclepb.DiagKind_DIAG_KIND_HISTOGRAM:
	}
	if schema < diagnostics.SchemaVersion && (point.GetExp() != nil || point.GetExemplar() != nil) {
		return "", false
	}
	if !validExemplar(point.GetExemplar()) {
		point.Exemplar = nil // a bad exemplar costs the exemplar, not the measurement
	}
	if point.GetExp() != nil {
		return id, validExpHistogram(point)
	}
	return id, validExplicitHistogram(point)
}

// pointIdentity checks the attributes of a point and returns the series identity they make.
// The class keys exist in schema 2 only.
func pointIdentity(schema uint32, point *lifecyclepb.DiagPoint) (string, bool) {
	if point == nil || len(point.GetAttrs()) > diagnostics.MaxAttrs {
		return "", false
	}
	keys := map[lifecyclepb.DiagKey]bool{}
	attrs := append([]*lifecyclepb.DiagAttr(nil), point.GetAttrs()...)
	sort.Slice(attrs, func(i, j int) bool { return attrs[i].GetKey() < attrs[j].GetKey() })
	id := ""
	for _, attr := range attrs {
		if !diagnostics.ValidKey(attr.GetKey()) || !diagnostics.ValidValue(attr.GetValue()) || keys[attr.GetKey()] ||
			(schema < diagnostics.SchemaVersion && attr.GetKey() > diagnostics.KeyEvent) {
			return "", false
		}
		keys[attr.GetKey()] = true
		id += attr.GetKey().String() + "=" + attr.GetValue() + ";"
	}
	return id, true
}

func validExplicitHistogram(point *lifecyclepb.DiagPoint) bool {
	bounds, buckets := point.GetBounds(), point.GetBucketCounts()
	if len(bounds) == 0 || len(bounds) > diagnostics.MaxBounds || len(buckets) != len(bounds)+1 || !finite(point.GetSum()) {
		return false
	}
	var total uint64
	for i, bound := range bounds {
		if !finite(bound) || (i > 0 && bound <= bounds[i-1]) {
			return false
		}
	}
	for _, count := range buckets {
		if math.MaxUint64-total < count {
			return false
		}
		total += count
	}
	return total == point.GetCount()
}

// pluginDiagnosticsProducer converts cached replies to OpenTelemetry data. It
// never performs I/O.
type pluginDiagnosticsProducer struct{}

// pluginDiagnosticsReaderOption attaches the producer to the existing periodic reader.
func pluginDiagnosticsReaderOption() sdkmetric.PeriodicReaderOption {
	return sdkmetric.WithProducer(pluginDiagnosticsProducer{})
}

func (pluginDiagnosticsProducer) Produce(context.Context) ([]metricdata.ScopeMetrics, error) {
	return producePluginDiagnostics(time.Now()), nil
}

type cachedDiagnostics struct {
	id     string
	state  string
	reply  *validatedDiagnostics
	health *validatedHealth
}

// fieldPluginHealth samples the latest fresh probe per plugin, not every poll.
// Advance the watermark under the same lock that publishes completed probes,
// so a flush never recounts a cached reply or skips an in-flight refresh.
func (d *fieldSession) fieldPluginHealth() []metricdata.ScopeMetrics {
	pluginDiagnostics.Lock()
	now, previous := time.Now(), d.healthSnapshot
	d.healthSnapshot = now
	start := previous
	if start.IsZero() {
		start = d.since
	}
	var cached []cachedDiagnostics
	for id, entry := range pluginDiagnostics.entries {
		if entry.health == nil || entry.probeStart.Before(d.since) ||
			!entry.healthAt.After(previous) || now.Sub(entry.healthAt) > pluginDiagnosticsStale {
			continue
		}
		if previous.IsZero() && d.since.IsZero() && (start.IsZero() || entry.probeStart.Before(start)) {
			start = entry.probeStart
		}
		cached = append(cached, cachedDiagnostics{id: id, state: "", reply: nil, health: entry.health})
	}
	pluginDiagnostics.Unlock()
	if len(cached) == 0 {
		return nil
	}
	sort.Slice(cached, func(i, j int) bool { return cached[i].id < cached[j].id })
	point := func(id string, dimension attribute.KeyValue) metricdata.DataPoint[int64] {
		return metricdata.DataPoint[int64]{
			Attributes: attribute.NewSet(attribute.String("plugin", id), dimension),
			StartTime:  start, Time: now, Value: 1, Exemplars: nil,
		}
	}
	states := make([]metricdata.DataPoint[int64], 0, len(cached))
	var reasons []metricdata.DataPoint[int64]
	limit := healthReasonLimit(cached)
	for _, c := range cached {
		states = append(states, point(c.id, attribute.String("state", c.health.state)))
		// A reason is present once per snapshot, regardless of the plugin's
		// running count or how many scopes reported the same code.
		for _, reason := range c.health.reasons[:min(limit, len(c.health.reasons))] {
			reasons = append(reasons, point(c.id, attribute.String("reason", reason.code)))
		}
	}
	observations := func(name string, points []metricdata.DataPoint[int64]) metricdata.Metrics {
		return metricdata.Metrics{
			Name: name, Unit: "{observation}", Description: "",
			Data: metricdata.Sum[int64]{DataPoints: points, Temporality: metricdata.DeltaTemporality, IsMonotonic: true},
		}
	}
	metrics := []metricdata.Metrics{observations("omniview.plugin.health.observations", states)}
	if len(reasons) > 0 {
		metrics = append(metrics, observations("omniview.plugin.health.reason_observations", reasons))
	}
	scope := instrumentation.Scope{Name: pluginDiagnosticsScope, Version: "", SchemaURL: "", Attributes: attribute.NewSet()}
	return []metricdata.ScopeMetrics{{Scope: scope, Metrics: metrics}}
}

func producePluginDiagnostics(now time.Time) []metricdata.ScopeMetrics {
	pluginDiagnostics.Lock()
	cached := make([]cachedDiagnostics, 0, len(pluginDiagnostics.entries))
	for id, entry := range pluginDiagnostics.entries {
		state := entry.state
		if state == "" {
			continue // first poll not finished: neither available nor failed yet
		}
		reply := entry.reply
		if reply != nil && now.Sub(entry.at) > pluginDiagnosticsStale {
			state, reply = DiagnosticsStale, nil
		}
		health := entry.health
		if health != nil && now.Sub(entry.healthAt) > pluginDiagnosticsStale {
			health = nil
		}
		cached = append(cached, cachedDiagnostics{id: id, state: state, reply: reply, health: health})
	}
	pluginDiagnostics.Unlock()
	if len(cached) == 0 {
		return nil
	}
	sort.Slice(cached, func(i, j int) bool { return cached[i].id < cached[j].id })

	reporting := 0
	for _, c := range cached {
		if c.reply != nil {
			reporting++
		}
	}
	perPlugin := diagnostics.MaxPoints
	if reporting > 0 && maxPluginSeriesPerMetric/reporting < perPlugin {
		perPlugin = max(1, maxPluginSeriesPerMetric/reporting)
	}

	type merged struct {
		unit, kind string
		sum        *metricdata.Sum[float64]
		gauge      *metricdata.Gauge[float64]
		hist       *metricdata.Histogram[float64]
		exp        *metricdata.ExponentialHistogram[float64]
	}
	// One metric name is one data type. It is exponential only when every plugin that
	// reports it does; one explicit-bucket series (a schema 1 plugin) makes the rest explicit.
	explicitNames := map[string]bool{}
	for _, c := range cached {
		if c.reply == nil {
			continue
		}
		for _, metric := range c.reply.metrics {
			for _, point := range metric.GetPoints() {
				if metric.GetKind() == lifecyclepb.DiagKind_DIAG_KIND_HISTOGRAM && point.GetExp() == nil {
					explicitNames[metric.GetName()] = true
				}
			}
		}
	}
	byName := map[string]*merged{}
	var names []string
	budget := pluginDiagnosticsByteBudget
	status := make([]metricdata.DataPoint[float64], 0, len(cached))
	for _, c := range cached {
		state := c.state
		if c.reply != nil {
			dropped := c.reply.truncated
			start := time.Unix(0, c.reply.startNano)
			for _, metric := range c.reply.metrics {
				m := byName[metric.GetName()]
				if m == nil {
					if len(names) >= maxPluginDiagnosticsNames {
						dropped = true
						continue
					}
					m = &merged{unit: metric.GetUnit(), kind: metric.GetKind().String()}
					switch {
					case metric.GetKind() == lifecyclepb.DiagKind_DIAG_KIND_COUNTER:
						m.sum = &metricdata.Sum[float64]{Temporality: metricdata.CumulativeTemporality, IsMonotonic: true}
					case metric.GetKind() == lifecyclepb.DiagKind_DIAG_KIND_GAUGE:
						m.gauge = &metricdata.Gauge[float64]{}
					case explicitNames[metric.GetName()]:
						m.hist = &metricdata.Histogram[float64]{Temporality: metricdata.CumulativeTemporality}
					default:
						m.exp = &metricdata.ExponentialHistogram[float64]{DataPoints: nil, Temporality: metricdata.CumulativeTemporality}
					}
					byName[metric.GetName()] = m
					names = append(names, metric.GetName())
				} else if m.kind != metric.GetKind().String() || m.unit != metric.GetUnit() {
					dropped = true // plugins disagree about this name: first by ID wins
					continue
				}
				for i, point := range metric.GetPoints() {
					cost := pointCost + attrCost*len(point.GetAttrs()) + bucketCost*(len(point.GetBucketCounts())+len(point.GetExp().GetCounts()))
					if point.GetExemplar() != nil {
						cost += exemplarCost
					}
					if i >= perPlugin || cost > budget {
						dropped = true
						continue
					}
					budget -= cost
					kvs := make([]attribute.KeyValue, 0, len(point.GetAttrs())+1)
					kvs = append(kvs, attribute.String("plugin", c.id))
					for _, attr := range point.GetAttrs() {
						kvs = append(kvs, diagAttr(attr.GetKey(), attr.GetValue()))
					}
					set := attribute.NewSet(kvs...)
					switch {
					case m.sum != nil:
						m.sum.DataPoints = append(m.sum.DataPoints, metricdata.DataPoint[float64]{Attributes: set, StartTime: start, Time: now, Value: point.GetValue()})
					case m.gauge != nil:
						m.gauge.DataPoints = append(m.gauge.DataPoints, metricdata.DataPoint[float64]{Attributes: set, StartTime: start, Time: now, Value: point.GetValue()})
					case m.hist != nil:
						bounds, buckets := point.GetBounds(), point.GetBucketCounts()
						if exp := point.GetExp(); exp != nil {
							bounds, buckets = explicitBuckets(exp)
						}
						m.hist.DataPoints = append(m.hist.DataPoints, metricdata.HistogramDataPoint[float64]{
							Attributes: set, StartTime: start, Time: now, Count: point.GetCount(), Sum: point.GetSum(),
							Bounds: append([]float64(nil), bounds...), BucketCounts: append([]uint64(nil), buckets...),
							Exemplars: exemplarsOf(point),
						})
					default:
						exp := point.GetExp()
						m.exp.DataPoints = append(m.exp.DataPoints, metricdata.ExponentialHistogramDataPoint[float64]{
							Attributes: set, StartTime: start, Time: now, Count: point.GetCount(), Sum: point.GetSum(),
							Min: metricdata.Extrema[float64]{}, Max: metricdata.Extrema[float64]{},
							Scale: exp.GetScale(), ZeroCount: exp.GetZeroCount(), ZeroThreshold: 0,
							PositiveBucket: metricdata.ExponentialBucket{Offset: exp.GetOffset(), Counts: append([]uint64(nil), exp.GetCounts()...)},
							NegativeBucket: metricdata.ExponentialBucket{Offset: 0, Counts: nil},
							Exemplars:      exemplarsOf(point),
						})
					}
				}
			}
			if dropped {
				state = DiagnosticsTruncated
			}
		}
		status = append(status, metricdata.DataPoint[float64]{
			Attributes: attribute.NewSet(attribute.String("plugin", c.id), attribute.String("state", state)),
			Time:       now, Value: 1,
		})
	}
	metrics := make([]metricdata.Metrics, 0, len(names)+1)
	metrics = append(metrics, metricdata.Metrics{
		Name: PluginDiagnosticsStatusMetric, Description: "Plugin diagnostics availability; absent measurements are unavailable, not zero.", Unit: "1",
		Data: metricdata.Gauge[float64]{DataPoints: status},
	})
	metrics = appendPluginHealth(metrics, cached, now)
	sort.Strings(names)
	for _, name := range names {
		m := byName[name]
		out := metricdata.Metrics{Name: name, Unit: m.unit}
		switch {
		case m.sum != nil && len(m.sum.DataPoints) > 0:
			out.Data = *m.sum
		case m.gauge != nil && len(m.gauge.DataPoints) > 0:
			out.Data = *m.gauge
		case m.hist != nil && len(m.hist.DataPoints) > 0:
			out.Data = *m.hist
		case m.exp != nil && len(m.exp.DataPoints) > 0:
			out.Data = *m.exp
		default:
			continue
		}
		metrics = append(metrics, out)
	}
	return []metricdata.ScopeMetrics{{Scope: instrumentation.Scope{Name: pluginDiagnosticsScope}, Metrics: metrics}}
}

func healthReasonLimit(cached []cachedDiagnostics) int {
	below := 0
	for _, c := range cached {
		if c.health != nil && len(c.health.reasons) > 0 {
			below++
		}
	}
	return max(1, maxPluginSeriesPerMetric/max(below, 1))
}

// appendPluginHealth adds the readiness gauge, one series per plugin that reports one, and the reason
// gauge for the plugins below READY. Every attribute value is a closed token: a state, or a reason code.
// A collector rejects a metric over 64 series, so the reasons share that count.
func appendPluginHealth(metrics []metricdata.Metrics, cached []cachedDiagnostics, now time.Time) []metricdata.Metrics {
	var states, reasons []metricdata.DataPoint[float64]
	perPlugin := healthReasonLimit(cached)
	for _, c := range cached {
		if c.health == nil {
			continue
		}
		states = append(states, metricdata.DataPoint[float64]{
			Attributes: attribute.NewSet(attribute.String("plugin", c.id), attribute.String("state", c.health.state)),
			StartTime:  time.Time{}, Time: now, Value: 1, Exemplars: nil,
		})
		for i, reason := range c.health.reasons {
			if i >= perPlugin {
				break
			}
			reasons = append(reasons, metricdata.DataPoint[float64]{
				Attributes: attribute.NewSet(attribute.String("plugin", c.id), attribute.String("reason", reason.code)),
				StartTime:  time.Time{}, Time: now, Value: float64(reason.count), Exemplars: nil,
			})
		}
	}
	if len(states) > 0 {
		metrics = append(metrics, metricdata.Metrics{
			Name: PluginHealthMetric, Unit: "1", Data: metricdata.Gauge[float64]{DataPoints: states},
			Description: "Readiness a plugin reports; absent when it reports none.",
		})
	}
	if len(reasons) > 0 {
		metrics = append(metrics, metricdata.Metrics{
			Name: PluginHealthReasonsMetric, Unit: "{report}", Data: metricdata.Gauge[float64]{DataPoints: reasons},
			Description: "Times a plugin reported each degraded or failing reason since it recovered from it.",
		})
	}
	return metrics
}

// diagAttr returns the series attribute of a plugin diagnostics key: each closed SDK key has
// its own declared attribute key, and a key this host does not know is an event.
func diagAttr(key lifecyclepb.DiagKey, value string) attribute.KeyValue {
	switch key {
	case diagnostics.KeyOperation:
		return attribute.String("operation", value)
	case diagnostics.KeyOutcome:
		return attribute.String("outcome", value)
	case diagnostics.KeyPhase:
		return attribute.String("phase", value)
	case diagnostics.KeyState:
		return attribute.String("state", value)
	case diagnostics.KeyReason:
		return attribute.String("reason", value)
	case diagnostics.KeyCache:
		return attribute.String("cache", value)
	case diagnostics.KeyQueue:
		return attribute.String("queue", value)
	case diagnostics.KeyDirection:
		return attribute.String("direction", value)
	case diagnostics.KeyKindClass:
		return attribute.String("kind_class", value)
	case diagnostics.KeyVerbClass:
		return attribute.String("verb_class", value)
	case diagnostics.KeyReasonClass:
		return attribute.String("reason_class", value)
	default:
		return attribute.String("event", value)
	}
}
