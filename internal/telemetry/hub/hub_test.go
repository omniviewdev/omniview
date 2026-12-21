package hub

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/janitor"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/sampling"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// clock is a settable test clock. It starts near the real time so the janitor's age caps,
// which compare file modification times with it, leave fresh files alone.
type clock struct{ ns atomic.Int64 }

func newClock() *clock {
	c := &clock{}
	c.ns.Store(time.Now().UTC().Truncate(time.Minute).Add(10 * time.Second).UnixNano())
	return c
}

func (c *clock) Now() time.Time          { return time.Unix(0, c.ns.Load()).UTC() }
func (c *clock) Advance(d time.Duration) { c.ns.Add(int64(d)) }

type fixture struct {
	h      *Hub
	clock  *clock
	free   *atomic.Uint64
	upload *tracetest.InMemoryExporter
	dir    string
	tr     trace.Tracer
}

const plentyFree = uint64(100 * janitor.GiB)

func newFixture(t *testing.T, level privacy.Level, mod func(*Options)) *fixture {
	t.Helper()
	f := &fixture{clock: newClock(), free: &atomic.Uint64{}, upload: tracetest.NewInMemoryExporter(), dir: t.TempDir()}
	f.free.Store(plentyFree)
	o := Options{
		Dir:       f.dir,
		Resource:  resource.Empty(),
		Level:     level,
		Now:       f.clock.Now,
		Upload:    f.upload,
		Interval:  time.Hour, // tests drive the loop with tick
		FreeSpace: func(string) (uint64, error) { return f.free.Load(), nil },
		OnError:   func(err error) { t.Logf("hub error: %v", err) },
	}
	if mod != nil {
		mod(&o)
	}
	h, err := New(context.Background(), o)
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Shutdown(context.Background()) })
	f.h = h
	f.tr = h.TracerProvider().Tracer("hub_test")
	return f
}

// span starts a span at the clock's time and ends it d later, optionally in error.
func (f *fixture) span(ctx context.Context, name string, d time.Duration, fail bool) (context.Context, func()) {
	start := f.clock.Now()
	ctx, s := f.tr.Start(ctx, name, trace.WithTimestamp(start))
	return ctx, func() {
		if fail {
			s.SetStatus(codes.Error, "boom")
		}
		s.End(trace.WithTimestamp(start.Add(d)))
	}
}

func (f *fixture) storedSpans(t *testing.T) []store.SpanResult {
	t.Helper()
	require.NoError(t, f.h.Flush(context.Background()))
	spans, err := f.h.Store().Spans(context.Background(), store.SpanQuery{})
	require.NoError(t, err)
	return spans
}

func aggregateCount(t *testing.T, r *store.Reader) uint64 {
	t.Helper()
	res, err := r.Metrics(context.Background(), store.MetricQuery{Name: sampling.SpanDurationMetric})
	require.NoError(t, err)
	var n uint64
	for _, m := range res {
		for _, dp := range m.Metric.GetExponentialHistogram().GetDataPoints() {
			n += dp.GetCount()
		}
	}
	return n
}

func TestLevelChangesAndCallbacks(t *testing.T) {
	f := newFixture(t, "", nil)
	h := f.h
	require.Equal(t, privacy.LevelLocal, h.Level())
	require.Equal(t, sampling.UploadNone, h.sel.Mode())

	var mu sync.Mutex
	var got []privacy.Level
	cancel := h.OnLevel(func(l privacy.Level) {
		mu.Lock()
		got = append(got, l)
		mu.Unlock()
	})
	seen := func() []privacy.Level {
		mu.Lock()
		defer mu.Unlock()
		return append([]privacy.Level(nil), got...)
	}

	h.SetLevel(privacy.LevelError, SourcePolicy)
	require.Equal(t, privacy.LevelError, h.Level())
	require.Equal(t, SourcePolicy, h.Status().LevelSource)
	require.Equal(t, sampling.UploadErrors, h.sel.Mode())
	require.Equal(t, []privacy.Level{privacy.LevelError}, seen())

	h.SetLevel(privacy.LevelError, SourceEnv) // same level: no callback, new source
	require.Equal(t, SourceEnv, h.Status().LevelSource)
	require.Len(t, seen(), 1)

	h.SetLevel(privacy.LevelAll, SourceSettings)
	require.Equal(t, sampling.UploadAll, h.sel.Mode())
	h.SetLevel(privacy.LevelCrash, SourceSettings)
	require.Equal(t, sampling.UploadNone, h.sel.Mode())
	h.SetLevel("bogus", SourceRemote)
	require.Equal(t, privacy.LevelOff, h.Level(), "an unknown level fails closed")
	require.Equal(t, []privacy.Level{privacy.LevelError, privacy.LevelAll, privacy.LevelCrash, privacy.LevelOff}, seen())

	cancel()
	h.SetLevel(privacy.LevelLocal, SourceSettings)
	require.Len(t, seen(), 4, "no callback after cancel")
}

func TestOnLevelCallbackMaySetLevel(t *testing.T) {
	h := newFixture(t, privacy.LevelLocal, nil).h
	var calls []privacy.Level
	h.OnLevel(func(l privacy.Level) {
		calls = append(calls, l)
		if l == privacy.LevelAll {
			h.SetLevel(privacy.LevelError, SourceRemote) // a cap applied from a callback
		}
	})
	h.SetLevel(privacy.LevelAll, SourceSettings)
	require.Equal(t, []privacy.Level{privacy.LevelAll, privacy.LevelError}, calls)
	require.Equal(t, privacy.LevelError, h.Level())
}

func TestNewRejectsBadOptions(t *testing.T) {
	_, err := New(context.Background(), Options{})
	require.Error(t, err)
	_, err = New(context.Background(), Options{Dir: t.TempDir(), Level: "loud"})
	require.Error(t, err)
}

func TestOffIsNoopAndWritesNothing(t *testing.T) {
	f := newFixture(t, privacy.LevelOff, nil)
	_, s := f.tr.Start(context.Background(), "test.off")
	require.False(t, s.IsRecording())
	require.False(t, s.SpanContext().IsValid())
	s.End()

	// A span that started at local and ends after the switch to off is not stored either.
	f.h.SetLevel(privacy.LevelLocal, SourceSettings)
	_, end := f.span(context.Background(), "test.straddle", time.Millisecond, false)
	f.h.SetLevel(privacy.LevelOff, SourceSettings)
	end()
	require.Empty(t, f.storedSpans(t))

	f.clock.Advance(time.Minute)
	f.h.tick(context.Background())
	require.NoError(t, f.h.Flush(context.Background()))
	require.Zero(t, aggregateCount(t, f.h.Store()))
	st := f.h.Status()
	require.False(t, st.StoreWrites)
	require.Positive(t, st.Dropped[DropLevelOff])
	require.Zero(t, st.Store.Written)
}

func TestSampledSpansLandInStore(t *testing.T) {
	f := newFixture(t, privacy.LevelLocal, nil)
	ctx, endRoot := f.span(context.Background(), "test.root", 5*time.Millisecond, false)
	_, endChild := f.span(ctx, "test.child", time.Millisecond, false)
	endChild()
	endRoot()

	spans := f.storedSpans(t)
	require.Len(t, spans, 2)
	tr, err := f.h.Store().Trace(context.Background(), spans[0].TraceID)
	require.NoError(t, err)
	require.Len(t, tr, 2)
	require.Equal(t, int64(2), f.h.Status().Keep.Sampled)
}

func TestErrorSpanRescuesUnsampledSiblings(t *testing.T) {
	f := newFixture(t, privacy.LevelLocal, nil)
	// The first root of a name takes the rate limiter's token; the next one is unsampled.
	_, warm := f.span(context.Background(), "test.op", time.Millisecond, false)
	warm()

	ctx, endRoot := f.span(context.Background(), "test.op", 10*time.Millisecond, false)
	require.False(t, trace.SpanFromContext(ctx).SpanContext().IsSampled())
	traceID := trace.SpanFromContext(ctx).SpanContext().TraceID().String()
	_, endOK := f.span(ctx, "test.ok", time.Millisecond, false)
	_, endBad := f.span(ctx, "test.bad", time.Millisecond, true)
	endOK()  // held in memory
	endBad() // promoted, with test.ok rescued
	endRoot()

	tr, err := func() ([]store.SpanResult, error) {
		require.NoError(t, f.h.Flush(context.Background()))
		return f.h.Store().Trace(context.Background(), traceID)
	}()
	require.NoError(t, err)
	require.Len(t, tr, 3)
	ks := f.h.Status().Keep
	require.Equal(t, int64(1), ks.Promoted)
	require.Equal(t, int64(1), ks.Rescued)
	require.Equal(t, int64(1), ks.Followed)
}

func TestAggregatesWrittenPerMinute(t *testing.T) {
	f := newFixture(t, privacy.LevelLocal, nil)
	for range 3 {
		_, end := f.span(context.Background(), "test.agg", 2*time.Millisecond, false)
		end()
	}
	f.h.tick(context.Background()) // the minute has not ended yet
	require.NoError(t, f.h.store.Flush(context.Background()))
	require.Zero(t, aggregateCount(t, f.h.Store()))

	f.clock.Advance(time.Minute)
	f.h.tick(context.Background())
	require.NoError(t, f.h.store.Flush(context.Background()))
	require.Equal(t, uint64(3), aggregateCount(t, f.h.Store()))

	// The next minute's spans are written by the next tick, not again by this one.
	_, end := f.span(context.Background(), "test.agg", time.Millisecond, true)
	end()
	f.h.tick(context.Background())
	require.NoError(t, f.h.store.Flush(context.Background()))
	require.Equal(t, uint64(3), aggregateCount(t, f.h.Store()))
	f.clock.Advance(time.Minute)
	f.h.tick(context.Background())
	require.NoError(t, f.h.store.Flush(context.Background()))
	require.Equal(t, uint64(4), aggregateCount(t, f.h.Store()))
}

func TestLoopWritesAggregates(t *testing.T) {
	f := newFixture(t, privacy.LevelLocal, func(o *Options) { o.Interval = 10 * time.Millisecond })
	_, end := f.span(context.Background(), "test.loop", time.Millisecond, false)
	end()
	f.clock.Advance(time.Minute)
	require.Eventually(t, func() bool {
		_ = f.h.store.Flush(context.Background())
		return aggregateCount(t, f.h.Store()) == 1
	}, 5*time.Second, 10*time.Millisecond)
}

func TestUploadFollowsMode(t *testing.T) {
	f := newFixture(t, privacy.LevelLocal, nil)
	errTrace := func(name string) {
		ctx, endRoot := f.span(context.Background(), name, time.Millisecond, false)
		_, endBad := f.span(ctx, name+".bad", time.Millisecond, true)
		endBad()
		endRoot()
	}
	okTrace := func(name string) {
		_, end := f.span(context.Background(), name, time.Millisecond, false)
		end()
	}
	uploaded := func() map[string]int {
		require.NoError(t, f.h.Flush(context.Background()))
		out := map[string]int{}
		for _, s := range f.upload.GetSpans() {
			out[s.Name]++
		}
		f.upload.Reset()
		return out
	}

	errTrace("test.e1")
	okTrace("test.o1")
	require.Empty(t, uploaded(), "local uploads nothing")
	require.Len(t, f.storedSpans(t), 3, "but stores everything sampled")

	f.h.SetLevel(privacy.LevelError, SourceSettings)
	errTrace("test.e2")
	okTrace("test.o2")
	require.Equal(t, map[string]int{"test.e2": 1, "test.e2.bad": 1}, uploaded())

	f.h.SetLevel(privacy.LevelAll, SourceSettings)
	okTrace("test.o3")
	require.Equal(t, map[string]int{"test.o3": 1}, uploaded())

	f.h.SetLevel(privacy.LevelCrash, SourceSettings)
	errTrace("test.e4")
	require.Empty(t, uploaded())
}

func TestUploadDropsSpansQueuedBeforeADowngrade(t *testing.T) {
	f := newFixture(t, privacy.LevelAll, nil)
	_, end := f.span(context.Background(), "test.queued", time.Millisecond, false)
	end() // picked under all, still in the upload batch

	f.h.SetLevel(privacy.LevelError, SourceSettings)
	require.NoError(t, f.h.Flush(context.Background()))
	require.Empty(t, f.upload.GetSpans(), "a span picked under all is not uploaded under error")
	require.Equal(t, uint64(1), f.h.Status().Dropped[DropUploadLevel])

	f.h.SetLevel(privacy.LevelAll, SourceSettings)
	_, end = f.span(context.Background(), "test.after", time.Millisecond, false)
	end()
	require.NoError(t, f.h.Flush(context.Background()))
	require.Len(t, f.upload.GetSpans(), 1, "raising the level again uploads new spans")
}

func TestLowDiskStopsStoreWrites(t *testing.T) {
	f := newFixture(t, privacy.LevelLocal, nil)
	f.free.Store(uint64(100 * janitor.MiB))
	f.h.tick(context.Background())
	st := f.h.Status()
	require.True(t, st.Disk.StopStoreWrites)
	require.False(t, st.StoreWrites)

	_, end := f.span(context.Background(), "test.full", time.Millisecond, false)
	end()
	require.Empty(t, f.storedSpans(t))
	f.clock.Advance(time.Minute)
	f.h.tick(context.Background())
	require.NoError(t, f.h.Flush(context.Background()))
	require.Zero(t, aggregateCount(t, f.h.Store()))
	require.Equal(t, uint64(2), f.h.Status().Dropped[DropLowDisk], "one span and one aggregate series")
	require.Equal(t, uint64(1), f.h.Status().DroppedPoints[DropLowDisk], "only the aggregate is a point")

	f.free.Store(plentyFree)
	f.h.tick(context.Background())
	require.True(t, f.h.Status().StoreWrites)
	_, end = f.span(context.Background(), "test.room", time.Millisecond, false)
	end()
	require.Len(t, f.storedSpans(t), 1)
}

func TestShutdownFlushesAndIsIdempotent(t *testing.T) {
	f := newFixture(t, privacy.LevelLocal, nil)
	_, end := f.span(context.Background(), "test.last", time.Millisecond, false)
	end()

	require.NoError(t, f.h.Shutdown(context.Background()))
	require.NoError(t, f.h.Shutdown(context.Background()))
	require.NoError(t, f.h.Flush(context.Background()))

	_, s := f.tr.Start(context.Background(), "test.after")
	require.False(t, s.IsRecording(), "spans after shutdown are noop")
	f.h.SetLevel(privacy.LevelAll, SourceSettings)
	_, s = f.tr.Start(context.Background(), "test.after")
	require.False(t, s.IsRecording(), "a level change does not revive a shut down hub")

	r := store.NewReader(filepath.Join(f.dir, StoreDirName))
	spans, err := r.Spans(context.Background(), store.SpanQuery{})
	require.NoError(t, err)
	require.Len(t, spans, 1)
	require.Equal(t, uint64(1), aggregateCount(t, r), "the current minute's aggregates are written at shutdown")
}

func TestLevelSwitchingUnderLoadLeaksNothing(t *testing.T) {
	before := runtime.NumGoroutine()
	f := newFixture(t, privacy.LevelLocal, nil)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				c, endRoot := f.span(context.Background(), "test.load", time.Millisecond, false)
				_, endChild := f.span(c, "test.load.child", time.Millisecond, true)
				endChild()
				endRoot()
			}
		}()
	}
	levels := []privacy.Level{privacy.LevelOff, privacy.LevelLocal, privacy.LevelCrash, privacy.LevelError, privacy.LevelAll}
	for i := range 1000 {
		f.h.SetLevel(levels[i%len(levels)], SourceSettings)
	}
	cancel()
	wg.Wait()
	require.NoError(t, f.h.Shutdown(context.Background()))
	// The condition is polled here, not with require.Eventually, which runs it in a goroutine of
	// its own.
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before {
		buf := make([]byte, 1<<20)
		t.Fatalf("goroutines: %d before, %d after shutdown\n%s", before, n, buf[:runtime.Stack(buf, true)])
	}
}

func TestLevelSourceString(t *testing.T) {
	for s, want := range map[LevelSource]string{
		SourceSettings: "settings", SourcePolicy: "policy", SourceEnv: "env", SourceRemote: "remote", LevelSource(9): "unknown",
	} {
		require.Equal(t, want, s.String())
	}
}

func benchmarkStartEnd(b *testing.B, level privacy.Level) {
	b.Helper()
	h, err := New(context.Background(), Options{
		Dir: b.TempDir(), Level: level, Interval: time.Hour,
		FreeSpace: func(string) (uint64, error) { return plentyFree, nil },
	})
	require.NoError(b, err)
	b.Cleanup(func() { _ = h.Shutdown(context.Background()) })
	tr := h.TracerProvider().Tracer("bench")
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, s := tr.Start(ctx, "bench.span")
		s.End()
	}
}

func BenchmarkStartEndOff(b *testing.B)   { benchmarkStartEnd(b, privacy.LevelOff) }
func BenchmarkStartEndLocal(b *testing.B) { benchmarkStartEnd(b, privacy.LevelLocal) }

func TestShutdownFinishesAfterTheCallerGivesUp(t *testing.T) {
	f := newFixture(t, privacy.LevelLocal, nil)
	_, end := f.span(context.Background(), "test.last", time.Millisecond, false)
	end()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = f.h.Shutdown(ctx)

	r := store.NewReader(filepath.Join(f.dir, StoreDirName))
	require.Eventually(t, func() bool {
		spans, err := r.Spans(context.Background(), store.SpanQuery{})
		return err == nil && len(spans) == 1 && aggregateCount(t, r) == 1
	}, 10*time.Second, 20*time.Millisecond, "an expired shutdown context still flushes spans and aggregates")
}

func TestStartRemovesLegacyLogs(t *testing.T) {
	logDir := t.TempDir()
	for _, n := range []string{"app.log", "app-2026-01-01T00-00-00.000.log.gz", "ui.log", "omniview.log"} {
		require.NoError(t, os.WriteFile(filepath.Join(logDir, n), []byte("x"), 0o600))
	}
	newFixture(t, privacy.LevelLocal, func(o *Options) { o.LogDir = logDir })

	assert.NoFileExists(t, filepath.Join(logDir, "app.log"))
	assert.NoFileExists(t, filepath.Join(logDir, "app-2026-01-01T00-00-00.000.log.gz"))
	assert.FileExists(t, filepath.Join(logDir, "ui.log"))
	assert.FileExists(t, filepath.Join(logDir, "omniview.log"))
}
