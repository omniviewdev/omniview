package hub

import (
	"context"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/sampling"
)

// run writes aggregates and sweeps every interval until ctx is done.
func (h *Hub) run(ctx context.Context) {
	defer close(h.loopDone)
	t := time.NewTicker(h.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.tick(ctx)
		}
	}
}

// tick runs the janitor, applies the disk mode it finds, then writes the aggregates of every
// finished minute.
func (h *Hub) tick(ctx context.Context) {
	rep, err := h.jan.Sweep(ctx)
	if ctx.Err() == nil {
		h.fail(err)
	}
	h.setDiskMode(rep.Mode)
	h.writeAggregates(h.agg.Drain())
}

// writeAggregates writes aggs to the store as one metrics request, or counts them dropped
// while store writes are stopped.
func (h *Hub) writeAggregates(aggs []sampling.Aggregate) {
	if len(aggs) == 0 {
		return
	}
	if reason := h.storeBlocked(); reason != "" {
		h.countDrop(reason, len(aggs))
		return
	}
	h.store.WriteMetrics(sampling.AggregatesToOTLP(h.res, aggs))
}

func (h *Hub) countDrop(reason string, n int) {
	h.dropMu.Lock()
	h.drops[reason] += uint64(n) //nolint:gosec // n is a non-negative count.
	h.dropMu.Unlock()
}

// storeGate drops span batches while store writes are stopped (level off or critically low
// disk) and otherwise passes them to the store's exporter.
type storeGate struct {
	h    *Hub
	next sdktrace.SpanExporter
}

func (g storeGate) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	if reason := g.h.storeBlocked(); reason != "" {
		g.h.countDrop(reason, len(spans))
		return nil
	}
	return g.next.ExportSpans(ctx, spans)
}

func (g storeGate) Shutdown(ctx context.Context) error { return g.next.Shutdown(ctx) }

// discard is the upload processor when Options.Upload is nil.
type discard struct{}

func (discard) OnStart(context.Context, sdktrace.ReadWriteSpan) {}
func (discard) OnEnd(sdktrace.ReadOnlySpan)                     {}
func (discard) Shutdown(context.Context) error                  { return nil }
func (discard) ForceFlush(context.Context) error                { return nil }
