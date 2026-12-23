package resource

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestSourceViewTraceSurvivesBindingReturn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		exporter := recordResourceSpans(t)
		ctrl, _, provider, target := sourceTestFixture(t)
		pages := &graphPages{open: make(map[string]application.Window)}
		retired := make(chan struct{})
		realm := invocation.NewWindowRealm(func(owner string) {
			ctrl.RetireSourceOwner(owner)
			close(retired)
		}, invocation.WithPageSweep(pages.window, time.Millisecond))
		service, request := pageViews(t, ctrl, realm, target)
		window := &graphPageWindow{id: 1, client: "document"}
		pages.set(window.client, window)
		page := invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, window), window.client)
		call, cancel := context.WithCancel(page)
		call, binding := tracer.Start(call, telemetrykeys.SpanBindingHandle)
		opened, err := service.Open(call, request)
		require.NoError(t, err)
		defer func() {
			pages.set(window.client, nil)
			<-retired
		}()
		binding.End()
		cancel()
		first := sourceNextOpen(t, provider)
		require.NoError(t, first.ctx.Err())
		providerParent := trace.SpanContextFromContext(first.ctx)
		require.Equal(t, binding.SpanContext().TraceID(), providerParent.TraceID())
		sourceSend(first.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN", Message: "private provider detail"}})
		synctest.Wait()
		syncCtx, syncBinding := tracer.Start(page, telemetrykeys.SpanBindingHandle)
		require.NoError(t, service.Sync(syncCtx, opened.ViewID))
		syncBinding.End()

		parents := make(map[string]trace.SpanID)
		ids := make(map[string]trace.SpanID)
		for _, span := range exporter.GetSpans() {
			switch span.Name {
			case telemetrykeys.SpanViewdataOpen, telemetrykeys.SpanResourceSourceOpen,
				telemetrykeys.SpanResourceSourceSnapshot, telemetrykeys.SpanViewdataSync:
			default:
				continue
			}
			parents[span.Name], ids[span.Name] = span.Parent.SpanID(), span.SpanContext.SpanID()
			attrs := make(map[string]string)
			for _, attr := range span.Attributes {
				attrs[string(attr.Key)] = attr.Value.AsString()
			}
			require.NotContains(t, attrs, "omniview.resource.kind")
			require.NotContains(t, attrs, "plugin_id")
			require.NotContains(t, attrs, "resource_type")
			require.NotContains(t, fmt.Sprint(span.Attributes, span.Events, span.Status), "private provider detail")
			if span.Name == telemetrykeys.SpanResourceSourceSnapshot || span.Name == telemetrykeys.SpanViewdataSync {
				require.Equal(t, codes.Error, span.Status.Code)
				require.Equal(t, "FORBIDDEN", attrs["omniview.error.code"])
				require.Equal(t, "forbidden", attrs["error.type"])
				require.Equal(t, "error", attrs["omniview.outcome"])
			}
		}
		require.Len(t, ids, 4)
		require.Equal(t, binding.SpanContext().SpanID(), parents[telemetrykeys.SpanViewdataOpen])
		require.Equal(t, ids[telemetrykeys.SpanViewdataOpen], parents[telemetrykeys.SpanResourceSourceSnapshot])
		require.Equal(t, ids[telemetrykeys.SpanResourceSourceSnapshot], parents[telemetrykeys.SpanResourceSourceOpen])
		require.Equal(t, providerParent.SpanID(), ids[telemetrykeys.SpanResourceSourceOpen])
		require.Equal(t, syncBinding.SpanContext().SpanID(), parents[telemetrykeys.SpanViewdataSync])

		refresh, refreshBinding := tracer.Start(page, telemetrykeys.SpanBindingHandle)
		require.NoError(t, service.Refresh(refresh, opened.ViewID))
		refreshBinding.End()
		second := sourceNextOpen(t, provider)
		require.Equal(t, refreshBinding.SpanContext().TraceID(), trace.SpanContextFromContext(second.ctx).TraceID())
		require.NoError(t, service.Close(page, opened.ViewID))
	})
}

func TestSourceTraceOpenInterestLimit(t *testing.T) {
	exporter := recordResourceSpans(t)
	ctrl, _, _, target := sourceTestFixture(t)
	sc := ctrl.sources
	sc.mu.Lock()
	for i := range maxSourceViews {
		id := strconv.Itoa(i)
		sc.interests[id] = &sourceInterest{id: id, background: true}
	}
	sc.mu.Unlock()
	_, err := ctrl.openView(testInvocationContext(), "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	sc.mu.Lock()
	remaining := len(sc.interests) - maxSourceViews
	clear(sc.interests)
	sc.mu.Unlock()
	require.Zero(t, remaining)
	require.Equal(t, apperror.ClassBusy, requireAppError(t, err).Class)
	for _, span := range exporter.GetSpans() {
		if span.Name == telemetrykeys.SpanViewdataOpen {
			require.Contains(t, span.Attributes, telemetrykeys.AttrReason.String("global_interests"))
			require.Contains(t, span.Attributes, telemetrykeys.AttrErrorCode.String("RESOURCE_LIMIT"))
			require.Contains(t, span.Attributes, telemetrykeys.AttrErrorType.String("unavailable"))
			return
		}
	}
	t.Fatal("missing viewdata.open")
}

func TestSourceTraceProviderCannotNameAdmissionGate(t *testing.T) {
	exporter := recordResourceSpans(t)
	_, span := tracer.Start(t.Context(), telemetrykeys.SpanViewdataOpen)
	endSourceOpen(span, resourcev2.NewError("RESOURCE_LIMIT", "Source session limit reached."))
	got := exporter.GetSpans()[0]
	require.Contains(t, got.Attributes, telemetrykeys.AttrReason.String("other"))
	require.Contains(t, got.Attributes, telemetrykeys.AttrErrorCode.String("RESOURCE_LIMIT"))
}

func TestSourceTraceDistinguishesProviderCancellationFromClose(t *testing.T) {
	for _, providerFailure := range []bool{true, false} {
		t.Run(fmt.Sprintf("providerFailure=%t", providerFailure), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				exporter := recordResourceSpans(t)
				ctrl, _, provider, target := sourceTestFixture(t)
				view := sourceTestOpen(t, ctrl, target)
				first := sourceNextOpen(t, provider)
				if providerFailure {
					sourceSend(first.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "CANCELLED", Message: "private"}})
					synctest.Wait()
				}
				require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
				synctest.Wait()
				requireCanceledSnapshot(t, exporter.GetSpans(), providerFailure)
			})
		})
	}
}

func TestSourceTraceProviderCancellationDuringHandover(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		exporter := recordResourceSpans(t)
		rig := newAudienceRig(t, nil)
		_, ctx := rig.window(t)
		list, _, _ := openedBeside(ctx, t, rig, "a", "", "a")
		require.NoError(t, rig.ctrl.closeView(ctx, "p1", list.ViewID))
		own := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		exporter.Reset()
		sourceSend(own.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "CANCELLED"}})
		synctest.Wait()
		require.True(t, streamClosed(own))
		requireCanceledSnapshot(t, exporter.GetSpans(), true)
	})
}

func requireCanceledSnapshot(t *testing.T, spans tracetest.SpanStubs, providerFailure bool) {
	t.Helper()
	for _, span := range spans {
		if span.Name != telemetrykeys.SpanResourceSourceSnapshot {
			continue
		}
		attrs := make(map[string]string)
		for _, attr := range span.Attributes {
			attrs[string(attr.Key)] = attr.Value.AsString()
		}
		require.Equal(t, "CANCELED", attrs["omniview.error.code"])
		if providerFailure {
			require.Equal(t, codes.Error, span.Status.Code)
			require.Equal(t, "provider_failure", attrs["stage"])
		} else {
			require.Equal(t, codes.Unset, span.Status.Code)
			require.NotContains(t, attrs, "stage")
		}
		return
	}
	t.Fatal("missing source snapshot")
}

func TestSourceTraceRejectsProviderDimensions(t *testing.T) {
	exporter := recordResourceSpans(t)
	_, span := tracer.Start(t.Context(), telemetrykeys.SpanResourceSourceOpen)
	endSourceCall(span, resourcev2.NewError("private-code", "private-message"), "")
	got := exporter.GetSpans()[0]
	require.Equal(t, codes.Error, got.Status.Code)
	require.NotContains(t, fmt.Sprint(got.Attributes, got.Events, got.Status), "private")
	attrs := make(map[string]string)
	for _, attr := range got.Attributes {
		attrs[string(attr.Key)] = attr.Value.AsString()
	}
	require.NotContains(t, attrs, "omniview.resource.kind")
	require.Equal(t, "UNKNOWN", attrs["omniview.error.code"])
}
