package hub

import (
	"sync"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// The SDK batches for up to 30s. Keep only local client IDs (never payloads)
// for two batches. An incoming sampled bit or trace ID alone is not authority.
const (
	maxClientLinks = 2048
	clientLinkTTL  = time.Minute
)

type clientKey struct {
	trace trace.TraceID
	span  trace.SpanID
}

type localLinks struct {
	sdktrace.SpanProcessor
	now     func() time.Time
	store   sdktrace.SpanProcessor
	enabled bool
	mu      sync.Mutex
	clients map[clientKey]time.Time
	ring    []clientKey
	next    int
}

func (l *localLinks) OnEnd(s sdktrace.ReadOnlySpan) {
	if s.SpanKind() == trace.SpanKindClient && s.SpanContext().IsValid() && s.SpanContext().IsSampled() {
		sc := s.SpanContext()
		l.remember(clientKey{trace: sc.TraceID(), span: sc.SpanID()})
	}
	l.SpanProcessor.OnEnd(s)
}

func (l *localLinks) remember(key clientKey) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, seen := l.clients[key]; !l.enabled || seen {
		return
	}
	if l.clients == nil {
		l.clients = make(map[clientKey]time.Time)
	}
	if len(l.ring) < maxClientLinks {
		l.ring = append(l.ring, key)
	} else {
		delete(l.clients, l.ring[l.next])
		l.ring[l.next] = key
		l.next = (l.next + 1) % maxClientLinks
	}
	l.clients[key] = l.now().Add(clientLinkTTL)
}

func (l *localLinks) enable(enabled bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.enabled = enabled
	if enabled {
		return
	}
	clear(l.clients)
	l.ring = l.ring[:0]
	l.next = 0
}

// Match descendants in either OTLP order. Never rescue unrelated spans sharing
// a trace ID or allow a remote client to plant a new local decision.
func (l *localLinks) linked(spans []sdktrace.ReadOnlySpan) map[clientKey]bool {
	var linked map[clientKey]bool
	for _, s := range spans {
		if s.SpanKind() != trace.SpanKindServer {
			continue
		}
		p, sc := s.Parent(), s.SpanContext()
		if !p.IsValid() || !sc.IsValid() || p.TraceID() != sc.TraceID() {
			continue
		}
		l.mu.Lock()
		until := l.clients[clientKey{trace: p.TraceID(), span: p.SpanID()}]
		l.mu.Unlock()
		if l.now().Before(until) {
			if linked == nil {
				linked = make(map[clientKey]bool)
			}
			linked[clientKey{trace: sc.TraceID(), span: sc.SpanID()}] = true
		}
	}
	if linked != nil {
		linkDescendants(linked, spans)
	}
	return linked
}

func linkDescendants(linked map[clientKey]bool, spans []sdktrace.ReadOnlySpan) {
	// Cap work for malformed or exceptionally deep plugin trees.
	for range 16 {
		before := len(linked)
		for _, s := range spans {
			p, sc := s.Parent(), s.SpanContext()
			if p.IsValid() && sc.IsValid() && p.TraceID() == sc.TraceID() && linked[clientKey{trace: p.TraceID(), span: p.SpanID()}] {
				linked[clientKey{trace: sc.TraceID(), span: sc.SpanID()}] = true
			}
		}
		if len(linked) == before {
			break
		}
	}
}
