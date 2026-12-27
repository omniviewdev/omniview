package telemetry

import (
	"context"
	"runtime"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// Webview health (plans/05 section 2.4). A webview whose content process ends, or whose page
// stops answering the IPC heartbeat, is recorded as an error-level event (the host's event core
// turns it into a log record in the hub). The page is told of an unresponsive page in a notice, "Reload window". Three
// terminations of one window in ten minutes are a window that keeps crashing: a native dialog of that window where the
// page's process ended (macOS, Linux; webview_dialog.go), and the page's notice for WebView2, which Wails recovers.

// WebviewNoticeEvent is the page event that carries a [WebviewNotice] to the main window.
const WebviewNoticeEvent = "webview/notice"

// The kinds of [WebviewNotice].
const (
	// WebviewNoticeUnresponsive: the page missed three heartbeats; the page offers "Reload window".
	WebviewNoticeUnresponsive = "unresponsive"
	// WebviewNoticeCrashLoop: three webview terminations in [CrashLoopWindow].
	WebviewNoticeCrashLoop = "crash_loop"
)

// Crash loop settings.
const (
	// CrashLoopTerminations is the number of terminations in CrashLoopWindow that make a loop.
	CrashLoopTerminations = 3
	// CrashLoopWindow is the time in which CrashLoopTerminations terminations make a loop.
	CrashLoopWindow = 10 * time.Minute
	// HeartbeatMissLimit is the number of pings in a row that get no pong before the page is
	// unresponsive.
	HeartbeatMissLimit = 3
)

// WebviewNotice is the data of [WebviewNoticeEvent]. It carries the kind and nothing else; the
// page words the notice.
type WebviewNotice struct {
	Kind string `json:"kind"`
}

// WebviewHealthOptions configures a [WebviewHealth].
type WebviewHealthOptions struct {
	// Log receives the events. Nil means they are not recorded.
	Log logging.Logger
	// Notify tells the main window's page a notice. Nil means nobody is told.
	Notify func(WebviewNotice)
	// Now reads the clock. Nil means time.Now.
	Now func() time.Time
	// Engine is the omniview.webview.engine value of this machine. Empty means the engine of
	// the OS the host runs on.
	Engine string
}

// WebviewHealth records webview terminations and unresponsive pages, and finds crash loops.
// Its methods are nil-safe and may run on any goroutine.
type WebviewHealth struct {
	log    logging.Logger
	notify func(WebviewNotice)
	now    func() time.Time
	engine string

	mu sync.Mutex
	// terminations holds when the recent terminations of each window were, oldest first. The window is empty where the
	// engine does not say which it was (WebView2).
	terminations map[string][]time.Time
}

// NewWebviewHealth builds a [WebviewHealth].
func NewWebviewHealth(opts WebviewHealthOptions) *WebviewHealth {
	log := opts.Log
	if log == nil {
		log = logging.NewNop()
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	engine := opts.Engine
	if engine == "" {
		engine = engineOfOS(runtime.GOOS)
	}
	return &WebviewHealth{
		log:    log,
		notify: opts.Notify, now: now, engine: engine, mu: sync.Mutex{}, terminations: map[string][]time.Time{},
	}
}

// WebviewEngine is the omniview.webview.engine value of the OS the host runs on.
func WebviewEngine() string { return engineOfOS(runtime.GOOS) }

func engineOfOS(goos string) string {
	switch goos {
	case "darwin":
		return telemetrykeys.WebviewEngineWkwebview
	case "windows":
		return telemetrykeys.WebviewEngineWebview2
	default:
		return telemetrykeys.WebviewEngineWebkitgtk
	}
}

// Terminated records that the webview's content process ended, and tells the page when it is
// the third in [CrashLoopWindow]. reason is a omniview.webview.termination_reason value and
// kind a omniview.webview.process_kind value, or empty for an engine that has none.
func (w *WebviewHealth) Terminated(engine, reason, kind string) {
	if w.record("", engine, reason, kind) && w.notify != nil {
		w.notify(WebviewNotice{Kind: WebviewNoticeCrashLoop})
	}
}

// record records a termination of window and reports whether it completes a crash loop.
func (w *WebviewHealth) record(window, engine, reason, kind string) bool {
	if w == nil {
		return false
	}
	fields := []any{
		string(telemetrykeys.AttrEvent), telemetrykeys.EventWebviewProcessTerminated,
		string(telemetrykeys.AttrWebviewEngine), engine,
		string(telemetrykeys.AttrWebviewTerminationReason), reason,
	}
	if kind != "" {
		fields = append(fields, string(telemetrykeys.AttrWebviewProcessKind), kind)
	}
	w.log.Errorw(context.Background(), "webview process terminated", fields...)
	return w.countTermination(window)
}

// countTermination adds a termination of window now and reports whether it completes a loop. A loop
// starts the count again, so the notice comes once for each three terminations.
func (w *WebviewHealth) countTermination(window string) bool {
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	kept := w.terminations[window][:0]
	for _, at := range w.terminations[window] {
		if now.Sub(at) < CrashLoopWindow {
			kept = append(kept, at)
		}
	}
	kept = append(kept, now)
	if len(kept) < CrashLoopTerminations {
		w.terminations[window] = kept
		return false
	}
	delete(w.terminations, window)
	return true
}

// PageProcessEnded handles the end of the process that drew the page of window, on macOS (WKWebView) and Linux
// (WebKitGTK). ended lets go of what the page held, and then reload brings the page back, even if ended panics. For a
// termination that completes a crash loop of the window keepsEnding comes in place of reload: the person is told outside
// the page, since the page that ended can draw no notice.
func (w *WebviewHealth) PageProcessEnded(window, engine, reason string, ended, reload, keepsEnding func()) {
	next := reload
	if w.record(window, engine, reason, "") {
		next = keepsEnding
	}
	defer next()
	ended()
}

// ProcessFailed records a WebView2 process failure of the numbered ProcessFailedKind, as the
// Wails log reports it. Wails recovers by itself (see wailslog), so nothing reloads.
func (w *WebviewHealth) ProcessFailed(kind int) {
	w.Terminated(telemetrykeys.WebviewEngineWebview2, telemetrykeys.WebviewTerminationReasonUnknown, ProcessFailedKindName(kind))
}

// Unresponsive records that the page missed [HeartbeatMissLimit] heartbeats in a row and
// offers a reload. The heartbeat calls it once for each episode.
func (w *WebviewHealth) Unresponsive() {
	if w == nil {
		return
	}
	w.log.Errorw(context.Background(), "webview unresponsive",
		string(telemetrykeys.AttrEvent), telemetrykeys.EventWebviewUnresponsive,
		string(telemetrykeys.AttrWebviewEngine), w.engine)
	if w.notify != nil {
		w.notify(WebviewNotice{Kind: WebviewNoticeUnresponsive})
	}
}

// The values of WebView2's COREWEBVIEW2_PROCESS_FAILED_KIND, in the enum's order.
const (
	failedKindBrowserProcessExited = iota
	failedKindRenderProcessExited
	failedKindRenderProcessUnresponsive
	failedKindFrameRenderProcessExited
	failedKindUtilityProcessExited
	failedKindSandboxHelperProcessExited
	failedKindGpuProcessExited
	failedKindPpapiPluginProcessExited
	failedKindPpapiBrokerProcessExited
	failedKindUnknownProcessExited
)

// ProcessFailedKindName is the omniview.webview.process_kind value of a WebView2 ProcessFailedKind
// (COREWEBVIEW2_PROCESS_FAILED_KIND, by its value); "unknown" for a value this build does not know.
func ProcessFailedKindName(kind int) string {
	switch kind {
	case failedKindBrowserProcessExited:
		return telemetrykeys.WebviewProcessKindBrowserProcessExited
	case failedKindRenderProcessExited:
		return telemetrykeys.WebviewProcessKindRenderProcessExited
	case failedKindRenderProcessUnresponsive:
		return telemetrykeys.WebviewProcessKindRenderProcessUnresponsive
	case failedKindFrameRenderProcessExited:
		return telemetrykeys.WebviewProcessKindFrameRenderProcessExited
	case failedKindUtilityProcessExited:
		return telemetrykeys.WebviewProcessKindUtilityProcessExited
	case failedKindSandboxHelperProcessExited:
		return telemetrykeys.WebviewProcessKindSandboxHelperProcessExited
	case failedKindGpuProcessExited:
		return telemetrykeys.WebviewProcessKindGpuProcessExited
	case failedKindPpapiPluginProcessExited:
		return telemetrykeys.WebviewProcessKindPpapiPluginProcessExited
	case failedKindPpapiBrokerProcessExited:
		return telemetrykeys.WebviewProcessKindPpapiBrokerProcessExited
	case failedKindUnknownProcessExited:
		return telemetrykeys.WebviewProcessKindUnknownProcessExited
	default:
		return telemetrykeys.WebviewProcessKindUnknown
	}
}
