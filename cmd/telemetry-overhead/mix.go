//nolint:exhaustruct,gochecknoglobals,goconst,mnd // A measurement tool: literals are experiment parameters, and the span mix is fixed data.
package main

import (
	"context"
	"math"
	"math/rand"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// The span mix follows the field-telemetry prototype (experiments X2): root operations
// weighted toward terminal writes and plugin RPCs, 0 to 3 children each, 5 attributes per span,
// about 2% error spans and about 1% slow spans (over 250 ms). Durations are log-normal around
// 5 ms; timestamps are synthetic, so the generator never sleeps.

type spanKind struct {
	name, domain string
	weight       int
	children     []string
}

var spanKinds = []spanKind{
	{"exec.write", "exec", 25, nil},
	{"resource.list", "resource", 15, []string{"plugin.rpc", "kubernetes.source.snapshot"}},
	{"resource.get", "resource", 15, []string{"plugin.rpc"}},
	{"source.sync", "resource", 8, []string{"plugin.rpc", "kubernetes.informer.batch", "resource.decode"}},
	{"metric.query", "metric", 12, []string{"plugin.rpc"}},
	{"logs.batch", "logs", 10, nil},
	{"binding.call", "ui", 10, []string{"resource.get", "plugin.rpc"}},
	{"settings.read", "settings", 5, nil},
}

var (
	countBuckets = []string{"0", "1", "2-10", "11-50", "51-200", "201-1000", "1001+"}
	errorTypes   = []string{"not_found", "unauthorized", "timeout", "unavailable", "internal"}
)

// mix emits traces on tr and counts what it emitted.
type mix struct {
	r                   *rand.Rand
	tr                  trace.Tracer
	total               int
	spans, errors, slow int64
}

func newMix(seed int64, tr trace.Tracer) *mix {
	m := &mix{r: rand.New(rand.NewSource(seed)), tr: tr} //nolint:gosec // Benchmark data, not security.
	for _, k := range spanKinds {
		m.total += k.weight
	}
	return m
}

// avgSpansPerTrace converts a span rate to a trace rate.
func (m *mix) avgSpansPerTrace() float64 {
	avg := 0.0
	for _, k := range spanKinds {
		avg += float64(k.weight) / float64(m.total) * float64(1+len(k.children))
	}
	return avg
}

func (m *mix) pick() spanKind {
	n := m.r.Intn(m.total)
	for _, k := range spanKinds {
		if n < k.weight {
			return k
		}
		n -= k.weight
	}
	return spanKinds[0]
}

func (m *mix) emit(ctx context.Context, name, domain string, now time.Time) context.Context {
	r := m.r
	m.spans++
	d := time.Duration(math.Exp(r.NormFloat64()*1.2 + math.Log(5e6)))
	if r.Float64() < 0.01 {
		d = 300*time.Millisecond + time.Duration(r.Intn(2000))*time.Millisecond
		m.slow++
	}
	isErr := r.Float64() < 0.02
	outcome := "success"
	if isErr {
		outcome = "error"
	}
	attrs := []attribute.KeyValue{
		attribute.String("omniview.op.domain", domain),
		attribute.String("omniview.connection.ref", "9f2c4be01a7d3e55"),
		attribute.String("omniview.outcome", outcome),
		attribute.String("omniview.resource.kind_class", "core"),
		attribute.String("omniview.count_bucket", countBuckets[r.Intn(len(countBuckets))]),
	}
	if isErr {
		attrs[3] = attribute.String("error.type", errorTypes[r.Intn(len(errorTypes))])
		m.errors++
	}
	c, sp := m.tr.Start(ctx, name, trace.WithAttributes(attrs...), trace.WithTimestamp(now.Add(-d)))
	if isErr {
		sp.SetStatus(codes.Error, "")
	}
	sp.End(trace.WithTimestamp(now))
	return c
}

// oneTrace emits one root span and its children.
func (m *mix) oneTrace() {
	k := m.pick()
	now := time.Now()
	ctx := m.emit(context.Background(), k.name, k.domain, now)
	for _, c := range k.children {
		m.emit(ctx, c, k.domain, now)
	}
}
