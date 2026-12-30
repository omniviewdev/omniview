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
		h.countPointDrop(reason, len(aggs))
		return
	}
	h.store.WriteMetrics(sampling.AggregatesToOTLP(h.res, aggs))
}

func (h *Hub) countPointDrop(reason string, n int) {
	if n <= 0 {
		return
	}
	h.dropMu.Lock()
	h.drops[reason] += uint64(n)
	h.pointDrops[reason] += uint64(n)
	h.dropMu.Unlock()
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

// uploadStamp sits between the selector and the upload batch processor and stamps each span
// with the current upload epoch.
type uploadStamp struct {
	h    *Hub
	next sdktrace.SpanProcessor
}

// stampedSpan is a span on its way to upload, with the upload epoch it was picked in.
type stampedSpan struct {
	sdktrace.ReadOnlySpan
	epoch uint64
}

func (u uploadStamp) OnStart(ctx context.Context, rw sdktrace.ReadWriteSpan) { u.next.OnStart(ctx, rw) }
func (u uploadStamp) OnEnd(s sdktrace.ReadOnlySpan) {
	u.next.OnEnd(stampedSpan{ReadOnlySpan: s, epoch: u.h.uploadEpoch.Load()})
}
func (u uploadStamp) Shutdown(ctx context.Context) error   { return u.next.Shutdown(ctx) }
func (u uploadStamp) ForceFlush(ctx context.Context) error { return u.next.ForceFlush(ctx) }

// uploadGate sits between the upload batch processor and [Options.Upload]. It applies the
// consent level at the moment of export: nothing goes out while the level uploads nothing, and
// spans picked before the upload mode was last lowered are dropped, since they were picked
// under a wider level. (A span the selector picks while the level is being lowered can still
// be stamped in the new epoch; the window is one selector decision long.)
type uploadGate struct {
	h    *Hub
	next sdktrace.SpanExporter
}

func (g uploadGate) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	if sampling.UploadMode(g.h.uploadMode.Load()) == sampling.UploadNone {
		g.h.countDrop(DropUploadLevel, len(spans))
		return nil
	}
	epoch := g.h.uploadEpoch.Load()
	kept := make([]sdktrace.ReadOnlySpan, 0, len(spans))
	for _, s := range spans {
		st, ok := s.(stampedSpan)
		if !ok || st.epoch != epoch {
			continue
		}
		kept = append(kept, st.ReadOnlySpan)
	}
	if n := len(spans) - len(kept); n > 0 {
		g.h.countDrop(DropUploadLevel, n)
	}
	if len(kept) == 0 {
		return nil
	}
	return g.next.ExportSpans(ctx, kept)
}

func (g uploadGate) Shutdown(ctx context.Context) error { return g.next.Shutdown(ctx) }

// discard is the upload processor when Options.Upload is nil.
type discard struct{}

func (discard) OnStart(context.Context, sdktrace.ReadWriteSpan) {}
func (discard) OnEnd(sdktrace.ReadOnlySpan)                     {}
func (discard) Shutdown(context.Context) error                  { return nil }
func (discard) ForceFlush(context.Context) error                { return nil }
