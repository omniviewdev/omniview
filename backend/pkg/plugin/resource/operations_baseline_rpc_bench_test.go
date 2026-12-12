package resource

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// BenchmarkInvokePrepared measures warm host admission, gRPC dispatch, and
// terminal delivery over bufconn. Tracked lanes also commit to the real store.
func BenchmarkInvokePrepared(b *testing.B) {
	for _, lane := range actionBaselineLanes() {
		b.Run(lane.name, func(b *testing.B) { benchmarkActionBaselineDispatch(b, lane, false) })
	}
}

// Time raw readiness and cold discovery separately from warm dispatch.
func BenchmarkActionBaselineRPC(b *testing.B) {
	b.Run("Readiness/WarmCheck", func(b *testing.B) {
		ctx := actionBaselineContext(b)
		f := newActionBaselineExecution(b, actionBaselineDescriptor("inspect", false, sdkaction.EffectRead), nil)
		require.NoError(b, f.checkConnection(ctx))
		mark := f.wire.since(actionBaselineCounts{})
		b.ReportAllocs()
		for b.Loop() {
			if err := f.checkConnection(ctx); err != nil {
				b.Fatal(err)
			}
		}
		f.wire.since(mark).report(b)
	})
	for _, lane := range actionBaselineLanes() {
		b.Run(lane.name+"/ColdDiscovery", func(b *testing.B) { benchmarkActionBaselineDispatch(b, lane, true) })
	}
	b.Run("Unary/StaleDescriptor", benchmarkActionBaselineStaleDescriptor)
	b.Run("Stream/OpenAndCancel", benchmarkActionBaselineOpenAndCancel)
}

func benchmarkActionBaselineStaleDescriptor(b *testing.B) {
	ctx := actionBaselineContext(b)
	f := newActionBaselineExecution(b, actionBaselineDescriptor("restart", false, sdkaction.EffectWrite), nil)
	request, err := f.discover(ctx)
	require.NoError(b, err)
	f.changed.Store(true)
	f.ctrl.Registry().Invalidate(actionBaselinePlugin, request.Route.Connection)
	_, err = f.discover(ctx)
	require.NoError(b, err)
	mark := f.wire.since(actionBaselineCounts{})
	b.ReportAllocs()
	var appErr *apperror.AppError
	for b.Loop() {
		if _, dispatchErr := f.ctrl.Action(ctx, actionBaselinePlugin, request); !errors.As(dispatchErr, &appErr) || appErr.Code != "RESET_REQUIRED" {
			b.Fatalf("expected stale descriptor rejection, got %v", dispatchErr)
		}
	}
	f.wire.since(mark).report(b)
}

func benchmarkActionBaselineOpenAndCancel(b *testing.B) {
	ctx := actionBaselineContext(b)
	stopped := make(chan error, 1)
	descriptor := actionBaselineDescriptor("inspect", true, sdkaction.EffectRead)
	f := newActionBaselineExecution(b, descriptor, actionBaselineBlockingStream(true, nil, stopped))
	request, err := f.discover(ctx)
	require.NoError(b, err)
	mark := f.wire.since(actionBaselineCounts{})
	b.ReportAllocs()
	var cancellations int
	var cancelTime time.Duration
	for b.Loop() {
		id, openErr := f.ctrl.StreamAction(ctx, actionBaselinePlugin, request)
		if openErr != nil {
			b.Fatal(openErr)
		}
		start := time.Now()
		if cancelErr := f.ctrl.CancelStreamAction(ctx, id); cancelErr != nil {
			b.Fatal(cancelErr)
		}
		stoppedErr, receiveErr := actionBaselineReceive(ctx, stopped)
		if receiveErr != nil {
			b.Fatal(receiveErr)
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
}

func benchmarkActionBaselineDispatch(b *testing.B, lane actionBaselineLane, cold bool) {
	ctx := actionBaselineContext(b)
	f := newActionBaselineExecution(b, lane.descriptor(), nil)
	var request sdkresource.ActionRequest
	var err error
	if cold {
		_, _, err = f.ctrl.ObserveCatalog(ctx, actionBaselinePlugin, actionBaselineRoute())
	} else {
		request, err = f.discover(ctx)
	}
	require.NoError(b, err)
	mark := f.wire.since(actionBaselineCounts{})
	b.ReportAllocs()
	for retained := 0; b.Loop(); retained++ {
		if lane.streaming && retained == 8 {
			// Keep terminal retention from exhausting the run quota.
			b.StopTimer()
			f.ctrl.Runs().StopPlugin(actionBaselinePlugin)
			f.ctrl.Runs().StartPlugin(actionBaselinePlugin)
			b.StartTimer()
			retained = 0
		}
		if cold {
			f.ctrl.Registry().Invalidate(actionBaselinePlugin, actionBaselineConnection)
			request, err = f.discover(ctx)
			if err != nil {
				b.Fatal(err)
			}
		}
		outcome, runErr := f.run(ctx, lane, request)
		if runErr != nil {
			b.Fatal(runErr)
		}
		if lane.tracked && (outcome.record.Task == nil || outcome.record.Task.State != string(sdkaction.OutcomeSucceeded)) {
			b.Fatalf("tracked dispatch did not succeed: %+v", outcome.record)
		}
	}
	f.wire.since(mark).report(b)
}
