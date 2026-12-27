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

// endPage ends the page process of the main window and answers what was done about it, in order.
func (h *webviewHarness) endPage(engine string) []string { return h.endPageOf("main", engine) }

func (h *webviewHarness) endPageOf(window, engine string) []string {
	var did []string
	note := func(what string) func() { return func() { did = append(did, what) } }
	h.health.PageProcessEnded(window, engine, telemetrykeys.WebviewTerminationReasonCrashed, note("ended"), note("reload"), note("ask"))
	return did
}

func TestAPageProcessThatEndsIsRecordedAndItsPageLoadedAgain(t *testing.T) {
	h := newWebviewHarness(t)

	assert.Equal(t, []string{"ended", "reload"}, h.endPage(telemetrykeys.WebviewEngineWkwebview))

	events := h.events()
	require.Len(t, events, 1)
	assert.Equal(t, telemetrykeys.EventWebviewProcessTerminated, events[0].name)
	assert.Equal(t, logging.LevelError, events[0].level)
	assert.Equal(t, map[string]string{
		"omniview.webview.engine":             "wkwebview",
		"omniview.webview.termination_reason": "crashed",
	}, events[0].attrs)
	assert.Empty(t, h.kinds())

	// What the page held is let go of by others, and the page comes back also if one of them panics.
	reloaded := false
	assert.Panics(t, func() {
		h.health.PageProcessEnded("main", telemetrykeys.WebviewEngineWebkitgtk, telemetrykeys.WebviewTerminationReasonCrashed,
			func() { panic("held") }, func() { reloaded = true }, func() {})
	})
	assert.True(t, reloaded)
}

func TestTheThirdEndInTenMinutesAsksOutsideThePageThatEnded(t *testing.T) {
	for _, engine := range []string{telemetrykeys.WebviewEngineWkwebview, telemetrykeys.WebviewEngineWebkitgtk} {
		h := newWebviewHarness(t)
		for range CrashLoopTerminations - 1 {
			assert.Equal(t, []string{"ended", "reload"}, h.endPage(engine), engine)
		}

		assert.Equal(t, []string{"ended", "ask"}, h.endPage(engine), engine)
		assert.Empty(t, h.kinds(), "%s: a notice to the page that ended is lost", engine)
		assert.Equal(t, []string{"ended", "reload"}, h.endPage(engine), "%s: the count starts again", engine)
	}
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
		h.health.ProcessFailed(1)
		h.now = h.now.Add(4 * time.Minute)
	}
	assert.Empty(t, h.kinds(), "two terminations are not a loop")
	h.health.ProcessFailed(1)
	assert.Equal(t, []string{WebviewNoticeCrashLoop}, h.kinds(), "WebView2's is told to the page")

	// A loop starts the count again: the next two are not a second one.
	h.health.ProcessFailed(1)
	h.health.ProcessFailed(1)
	assert.Equal(t, []string{WebviewNoticeCrashLoop}, h.kinds())
	h.health.ProcessFailed(1)
	assert.Equal(t, []string{WebviewNoticeCrashLoop, WebviewNoticeCrashLoop}, h.kinds())
}

func TestTerminationsSpreadOverMoreThanTenMinutesAreNoLoop(t *testing.T) {
	h := newWebviewHarness(t)
	for range 6 {
		assert.Equal(t, []string{"ended", "reload"}, h.endPage(telemetrykeys.WebviewEngineWkwebview))
		h.now = h.now.Add(CrashLoopWindow/2 + time.Second)
	}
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
	h.PageProcessEnded("main", "wkwebview", "unknown", func() {}, func() { reloaded = true }, func() {})
	assert.True(t, reloaded, "the window still reloads")
}

// A window that is not on screen asks nobody; its page is loaded when it is opened next, once. So is the page of a window
// whose person said no, which is every answer but "Reload window".
func TestADeadPageIsAskedAboutOnScreenAndLoadedAtTheNextOpeningOtherwise(t *testing.T) {
	for _, shown := range []bool{false, true} {
		var asked, loads int
		var yes func()
		page := &deadPage{
			owed:  false,
			shown: func() bool { return shown },
			ask:   func(reload func()) { asked, yes = asked+1, reload },
			load:  func() { loads++ },
		}
		page.opened()
		assert.Zero(t, loads, "a window that lost no page loads nothing when it is opened")

		page.keepsEnding(page.reload)
		assert.Zero(t, loads)
		if !shown {
			assert.Zero(t, asked, "no dialog of a hidden window")
		} else {
			assert.Equal(t, 1, asked)
		}
		page.opened()
		page.opened()
		assert.Equal(t, 1, loads, "owed once")

		if shown {
			page.keepsEnding(page.reload)
			yes()
			page.opened()
			assert.Equal(t, 2, loads, "what was loaded for the yes is owed no longer")
		}
	}
}

func TestEachWindowCountsItsOwnTerminations(t *testing.T) {
	h := newWebviewHarness(t)
	// Three pages that end at once, as for want of memory, are no loop: each is loaded again.
	for _, window := range []string{"main", "settings", "report"} {
		assert.Equal(t, []string{"ended", "reload"}, h.endPageOf(window, telemetrykeys.WebviewEngineWebkitgtk), window)
	}
	assert.Equal(t, []string{"ended", "reload"}, h.endPageOf("main", telemetrykeys.WebviewEngineWebkitgtk))
	assert.Equal(t, []string{"ended", "ask"}, h.endPageOf("main", telemetrykeys.WebviewEngineWebkitgtk))
}
