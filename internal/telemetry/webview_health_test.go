package telemetry

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

type webviewHarness struct {
	health  *WebviewHealth
	spans   *tracetest.InMemoryExporter
	mu      sync.Mutex
	notices []WebviewNotice
	now     time.Time
}

func newWebviewHarness(t *testing.T) *webviewHarness {
	t.Helper()
	h := &webviewHarness{spans: tracetest.NewInMemoryExporter(), mu: sync.Mutex{}, notices: nil, now: time.Date(2026, time.December, 18, 9, 0, 0, 0, time.UTC)}
	h.health = NewWebviewHealth(WebviewHealthOptions{
		Tracer: sdktrace.NewTracerProvider(sdktrace.WithSyncer(h.spans)),
		Notify: func(n WebviewNotice) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.notices = append(h.notices, n)
		},
		Now:    func() time.Time { return h.now },
		Engine: telemetrykeys.WebviewEngineWebkitgtk,
	})
	return h
}

func (h *webviewHarness) kinds() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.notices))
	for _, n := range h.notices {
		out = append(out, n.Kind)
	}
	return out
}

func attrsOf(t *testing.T, span tracetest.SpanStub) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, kv := range span.Attributes {
		out[string(kv.Key)] = kv.Value.AsString()
	}
	return out
}

func TestMacContentProcessTerminationIsRecordedAndReloads(t *testing.T) {
	h := newWebviewHarness(t)
	reloads := 0
	h.health.ContentProcessTerminated(func() { reloads++ })

	assert.Equal(t, 1, reloads)
	spans := h.spans.GetSpans()
	require.Len(t, spans, 1)
	assert.Equal(t, telemetrykeys.SpanWebviewProcessTerminated, spans[0].Name)
	assert.Equal(t, codes.Error, spans[0].Status.Code)
	assert.Equal(t, map[string]string{
		"omniview.webview.engine":             "wkwebview",
		"omniview.webview.termination_reason": "unknown",
	}, attrsOf(t, spans[0]))
	assert.Empty(t, h.kinds())
}

func TestWebView2ProcessFailureCarriesTheKindName(t *testing.T) {
	h := newWebviewHarness(t)
	h.health.ProcessFailed(2)
	h.health.ProcessFailed(42)

	spans := h.spans.GetSpans()
	require.Len(t, spans, 2)
	first, second := attrsOf(t, spans[0]), attrsOf(t, spans[1])
	assert.Equal(t, "webview2", first["omniview.webview.engine"])
	assert.Equal(t, "render_process_unresponsive", first["omniview.webview.process_kind"])
	assert.Equal(t, "unknown", second["omniview.webview.process_kind"])
}

func TestProcessFailedKindNamesFollowWebView2(t *testing.T) {
	want := []string{
		"browser_process_exited", "render_process_exited", "render_process_unresponsive", "frame_render_process_exited",
		"utility_process_exited", "sandbox_helper_process_exited", "gpu_process_exited", "ppapi_plugin_process_exited",
		"ppapi_broker_process_exited", "unknown_process_exited",
	}
	for kind, name := range want {
		assert.Equal(t, name, ProcessFailedKindName(kind))
	}
	assert.Equal(t, "unknown", ProcessFailedKindName(len(want)))
	assert.Equal(t, "unknown", ProcessFailedKindName(-1))
}

func TestThreeTerminationsInTenMinutesAreOneCrashLoop(t *testing.T) {
	h := newWebviewHarness(t)
	for range 2 {
		h.health.ContentProcessTerminated(nil)
		h.now = h.now.Add(4 * time.Minute)
	}
	assert.Empty(t, h.kinds(), "two terminations are not a loop")
	h.health.ProcessFailed(1)
	assert.Equal(t, []string{WebviewNoticeCrashLoop}, h.kinds(), "any engine counts")

	// A loop starts the count again: the next two are not a second notice.
	h.health.ContentProcessTerminated(nil)
	h.health.ContentProcessTerminated(nil)
	assert.Equal(t, []string{WebviewNoticeCrashLoop}, h.kinds())
	h.health.ContentProcessTerminated(nil)
	assert.Equal(t, []string{WebviewNoticeCrashLoop, WebviewNoticeCrashLoop}, h.kinds())
}

func TestTerminationsSpreadOverMoreThanTenMinutesAreNoLoop(t *testing.T) {
	h := newWebviewHarness(t)
	for range 6 {
		h.health.ContentProcessTerminated(nil)
		h.now = h.now.Add(CrashLoopWindow/2 + time.Second)
	}
	assert.Empty(t, h.kinds())
}

func TestUnresponsiveIsASpanAndANotice(t *testing.T) {
	h := newWebviewHarness(t)
	h.health.Unresponsive()

	spans := h.spans.GetSpans()
	require.Len(t, spans, 1)
	assert.Equal(t, telemetrykeys.SpanWebviewUnresponsive, spans[0].Name)
	assert.Equal(t, codes.Error, spans[0].Status.Code)
	assert.Equal(t, map[string]string{"omniview.webview.engine": "webkitgtk"}, attrsOf(t, spans[0]))
	assert.Equal(t, []string{WebviewNoticeUnresponsive}, h.kinds())
	// An unresponsive page is not a termination: it does not count toward a crash loop.
	h.health.Unresponsive()
	h.health.Unresponsive()
	assert.NotContains(t, h.kinds(), WebviewNoticeCrashLoop)
}

func TestNilWebviewHealthDoesNothing(t *testing.T) {
	var h *WebviewHealth
	h.Terminated("webview2", "unknown", "")
	h.Unresponsive()
	h.ProcessFailed(1)
	reloaded := false
	h.ContentProcessTerminated(func() { reloaded = true })
	assert.True(t, reloaded, "the window still reloads")
}
