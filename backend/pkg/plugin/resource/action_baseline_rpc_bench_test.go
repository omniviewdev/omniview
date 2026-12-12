package resource

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/stretchr/testify/require"
)

// All loops reuse a connected bufconn pair. Warm dispatch starts with the
// caller's discovered descriptor. ColdDiscovery creates a fresh observation
// before each dispatch, with route authority already bound. The raw readiness
// call is timed separately; it is never hidden in a dispatch sample.
func BenchmarkActionBaselineRPC(b *testing.B) {
	b.Run("Readiness/WarmCheck", func(b *testing.B) {
		ctx := actionBaselineContext(b)
		f := newActionBaselineExecution(b, false, false, nil)
		require.NoError(b, f.checkConnection(ctx)) // Prime features outside the loop.
		mark := f.wire.since(actionBaselineCounts{})
		b.ReportAllocs()
		for b.Loop() {
			if err := f.checkConnection(ctx); err != nil {
				b.Fatal(err)
			}
		}
		f.wire.since(mark).report(b)
	})
	for _, lane := range actionBaselineLanes {
		for _, mode := range []struct {
			name string
			cold bool
		}{{"Warm", false}, {"ColdDiscovery", true}} {
			b.Run(lane.name+"/"+mode.name, func(b *testing.B) {
				benchmarkActionBaselineDispatch(b, lane, mode.cold)
			})
		}
	}
	b.Run("Unary/StaleDescriptor", func(b *testing.B) {
		ctx := actionBaselineContext(b)
		f := newActionBaselineExecution(b, false, false, nil)
		request, err := actionBaselineDiscover(ctx, f.ctrl)
		require.NoError(b, err)
		f.changed.Store(true)
		mark := f.wire.since(actionBaselineCounts{})
		b.ReportAllocs()
		var appErr *apperror.AppError
		for b.Loop() {
			if _, err := f.ctrl.Action(ctx, actionBaselinePlugin, request); !errors.As(err, &appErr) || appErr.Code != "RESET_REQUIRED" {
				b.Fatalf("expected stale descriptor rejection, got %v", err)
			}
		}
		f.wire.since(mark).report(b)
	})
	b.Run("Stream/OpenAndCancel", func(b *testing.B) {
		ctx := actionBaselineContext(b)
		stopped := make(chan error, 1)
		f := newActionBaselineExecution(b, true, false, actionBaselineBlockingStream(true, nil, stopped))
		request, err := actionBaselineDiscover(ctx, f.ctrl)
		require.NoError(b, err)
		mark := f.wire.since(actionBaselineCounts{})
		b.ReportAllocs()
		var cancellations int
		var cancelTime time.Duration
		for b.Loop() {
			id, err := f.ctrl.StreamAction(ctx, actionBaselinePlugin, request)
			if err != nil {
				b.Fatal(err)
			}
			start := time.Now()
			if err = f.ctrl.CancelStreamAction(ctx, id); err != nil {
				b.Fatal(err)
			}
			stoppedErr, err := actionBaselineReceive(ctx, stopped)
			if err != nil {
				b.Fatal(err)
			}
			if !errors.Is(stoppedErr, context.Canceled) {
				b.Fatalf("provider did not observe cancellation: %v", stoppedErr)
			}
			cancelTime += time.Since(start)
			cancellations++
		}
		f.wire.since(mark).report(b)
		b.ReportMetric(float64(cancellations)/float64(b.N), "provider-cancellations/op")
		b.ReportMetric(float64(cancelTime.Nanoseconds())/float64(b.N), "cancel-ack-ns/op")
	})
}

func benchmarkActionBaselineDispatch(b *testing.B, lane actionBaselineLane, cold bool) {
	ctx := actionBaselineContext(b)
	f := newActionBaselineExecution(b, lane.streaming, false, nil)
	var request sdkresource.ActionRequest
	var err error
	if cold {
		_, _, err = f.ctrl.ObserveCatalog(ctx, actionBaselinePlugin, actionBaselineRoute)
	} else {
		request, err = actionBaselineDiscover(ctx, f.ctrl)
	}
	require.NoError(b, err)
	mark := f.wire.since(actionBaselineCounts{})
	b.ReportAllocs()
	for retained := 0; b.Loop(); retained++ {
		if lane.streaming && retained == actionRealmQuota/2 {
			// Expire completed handles without timing a synthetic stop
			// or charging terminal retention against the next sample.
			b.StopTimer()
			f.ctrl.actions.stopPlugin(actionBaselinePlugin)
			f.ctrl.actions.startPlugin(actionBaselinePlugin)
			b.StartTimer()
			retained = 0
		}
		if cold {
			request, err = actionBaselineDiscover(ctx, f.ctrl)
			if err != nil {
				b.Fatal(err)
			}
		}
		if _, err := f.run(ctx, lane, request); err != nil {
			b.Fatal(err)
		}
	}
	f.wire.since(mark).report(b)
}
