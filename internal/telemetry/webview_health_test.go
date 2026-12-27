package telemetry

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
)

type webviewHarness struct {
	health  *WebviewHealth
	sink    *logtest.RecordingSink
	mu      sync.Mutex
	notices []WebviewNotice
	now     time.Time
}

func newWebviewHarness(t *testing.T) *webviewHarness {
	t.Helper()
	h := &webviewHarness{sink: new(logtest.RecordingSink), mu: sync.Mutex{}, notices: nil, now: time.Date(2026, time.December, 18, 9, 0, 0, 0, time.UTC)}
	h.health = NewWebviewHealth(WebviewHealthOptions{
		Log: logging.New(logging.Config{Name: "test", Backend: logging.NewSinkBackend(h.sink), Level: logging.NewLevelController(logging.LevelDebug)}),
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

// webviewEvent is a log record that carries a declared event.
type webviewEvent struct {
	name  string
	level logging.Level
	attrs map[string]string
}

// events are the records with an event field: the event name apart, the other fields are its attributes.
func (h *webviewHarness) events() []webviewEvent {
	var out []webviewEvent
	for _, r := range h.sink.Records() {
		e := webviewEvent{level: r.Level, attrs: map[string]string{}}
		for _, f := range r.Fields {
			v, _ := f.Value.(string)
			if f.Key == "event" {
				e.name = v
				continue
			}
			e.attrs[f.Key] = v
		}
		if e.name != "" {
			out = append(out, e)
		}
	}
	return out
}

func TestALinuxPageProcessThatEndsIsLoadedAgainUntilItKeepsEnding(t *testing.T) {
	h := newWebviewHarness(t)
	var did []string
	note := func(what string) func() { return func() { did = append(did, what) } }
	end := func() {
		h.health.PageProcessEnded(telemetrykeys.WebviewTerminationReasonCrashed, note("ended"), note("reload"), note("ask"))
	}

	end()
	end()
	end()
	assert.Equal(t, []string{"ended", "reload", "ended", "reload", "ended", "ask"}, did, "the third in ten minutes loads nothing by itself")
	end()
	assert.Equal(t, []string{"ended", "reload"}, did[6:], "and the count starts again")
	assert.Empty(t, h.kinds(), "the page that ended can show no notice")
	events := h.events()
	require.Len(t, events, 4)
	assert.Equal(t, telemetrykeys.WebviewEngineWebkitgtk, events[0].attrs[string(telemetrykeys.AttrWebviewEngine)])
	assert.Equal(t, telemetrykeys.WebviewTerminationReasonCrashed, events[0].attrs[string(telemetrykeys.AttrWebviewTerminationReason)])

	// What the page held is let go of by others, and the page comes back also if one of them panics.
	did = nil
	assert.Panics(t, func() {
		h.health.PageProcessEnded(telemetrykeys.WebviewTerminationReasonCrashed, func() { panic("held") }, note("reload"), note("ask"))
	})
	assert.Equal(t, []string{"reload"}, did)
}

func TestMacContentProcessTerminationIsRecordedAndReloads(t *testing.T) {
	h := newWebviewHarness(t)
	reloads := 0
	h.health.ContentProcessTerminated(func() { reloads++ })

	assert.Equal(t, 1, reloads)
	events := h.events()
	require.Len(t, events, 1)
	assert.Equal(t, telemetrykeys.EventWebviewProcessTerminated, events[0].name)
	assert.Equal(t, logging.LevelError, events[0].level)
	assert.Equal(t, map[string]string{
		"omniview.webview.engine":             "wkwebview",
		"omniview.webview.termination_reason": "unknown",
	}, events[0].attrs)
	assert.Empty(t, h.kinds())
}

func TestWebView2ProcessFailureCarriesTheKindName(t *testing.T) {
	h := newWebviewHarness(t)
	h.health.ProcessFailed(2)
	h.health.ProcessFailed(42)

	events := h.events()
	require.Len(t, events, 2)
	first, second := events[0].attrs, events[1].attrs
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

func TestUnresponsiveIsAnEventAndANotice(t *testing.T) {
	h := newWebviewHarness(t)
	h.health.Unresponsive()

	events := h.events()
	require.Len(t, events, 1)
	assert.Equal(t, telemetrykeys.EventWebviewUnresponsive, events[0].name)
	assert.Equal(t, logging.LevelError, events[0].level)
	assert.Equal(t, map[string]string{"omniview.webview.engine": "webkitgtk"}, events[0].attrs)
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
