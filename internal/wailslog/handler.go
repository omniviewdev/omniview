// Package wailslog adapts Wails' application logger to the host.
//
// Wails 3.1 has no public event for a WebView2 process failure, so the adapter also reads its log: the stable prefix of the record that
// Wails writes when it handles one (see [WithProcessFailed]).
//
// Wails logs every error that a bound method returns at Error level. For two of the host's problem types the error is not a failure:
// the person declined a confirmation, or the call was cancelled. They are answers and are logged below Error, so that app.log keeps
// Error for what went wrong.
package wailslog

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/errs"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// New wraps inner so that a Wails "Binding call failed" record whose bound method returned a user outcome is logged at Info instead
// of Error. Every other record, and the level that inner is enabled at, are unchanged.
//
// The wrapper can only lower the level of those records, never raise any level, and it never adds, removes or changes an attribute or
// a group. The host relies on that to hand Wails' own default logger through it at the unchanged LogLevel without changing what the
// framework logs, or where (it must keep logged arguments and results of bound calls at the level that Wails chose).
func New(inner slog.Handler, opts ...Option) slog.Handler {
	h := handler{inner: inner, failures: nil}
	for _, opt := range opts {
		opt(&h)
	}
	return h
}

// Option configures [New].
type Option func(*handler)

// WithProcessFailed makes the handler tell sink of each WebView2 process failure that Wails logs.
func WithProcessFailed(sink *ProcessFailedSink) Option {
	return func(h *handler) { h.failures = sink }
}

// ProcessFailedSink receives the WebView2 process failures that the handler finds in Wails' log. The logger is made before the part that
// records the failure exists, so the sink is made first and set later; a failure that comes before that is dropped.
type ProcessFailedSink struct {
	fn atomic.Pointer[func(kind int)]
}

// Set makes fn the receiver of the failures that come next: kind is the number of WebView2's ProcessFailedKind. fn runs on the goroutine
// that logs, and must not block.
func (s *ProcessFailedSink) Set(fn func(kind int)) {
	if s != nil {
		s.fn.Store(&fn)
	}
}

func (s *ProcessFailedSink) report(kind int) {
	if fn := s.fn.Load(); fn != nil {
		(*fn)(kind)
	}
}

type handler struct {
	inner    slog.Handler
	failures *ProcessFailedSink
}

// Enabled says yes to Info records when a sink listens, whatever the wrapped level: Wails logs a failure that it leaves to the browser
// process at Info. Handle gives such a record to the wrapped handler only if that handler is enabled for it.
func (h handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level) || (h.failures != nil && level >= slog.LevelInfo)
}

func (h handler) Handle(ctx context.Context, record slog.Record) error {
	if h.failures != nil {
		if kind, ok := processFailedKind(record); ok {
			h.failures.report(kind)
		}
		if !h.inner.Enabled(ctx, record.Level) {
			return nil
		}
	}
	if record.Level >= slog.LevelError && isUserOutcome(record.Message) {
		record.Level = slog.LevelInfo
		if !h.inner.Enabled(ctx, record.Level) {
			return nil
		}
	}
	return h.inner.Handle(ctx, record)
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return handler{inner: h.inner.WithAttrs(attrs), failures: h.failures}
}

func (h handler) WithGroup(name string) slog.Handler {
	return handler{inner: h.inner.WithGroup(name), failures: h.failures}
}

// isUserOutcome reports whether message is Wails' record of a bound method that returned one of the host's user-outcome problems.
// Wails puts the error's text after its own prefix, and the host's error text is its problem JSON, whose type is the stable part.
func isUserOutcome(message string) bool {
	if !strings.HasPrefix(message, string(errs.BindingCallFailedError)) {
		return false
	}
	start := strings.IndexByte(message, '{')
	if start < 0 {
		return false
	}
	var problem struct {
		Type string `json:"type"`
	}
	if err := json.NewDecoder(strings.NewReader(message[start:])).Decode(&problem); err != nil {
		return false
	}
	return IsUserOutcomeType(problem.Type)
}

// IsUserOutcomeType reports whether a problem type URI is one of a bound call that ended by the person's choice: a declined
// confirmation or a cancellation. The binding trace middleware (internal/telemetry/bindingtrace) classifies binding.handle by it too.
func IsUserOutcomeType(problemType string) bool {
	switch problemType {
	case apperror.TypeActionDeclined, apperror.TypeCancelled:
		return true
	default:
		return false
	}
}

// processFailedPrefix is the start of every record that Wails 3.1 writes for a WebView2 process failure it handles
// (pkg/application/webview_window_windows.go, processFailed): "webview2: process failed (kind=%d)", followed by what Wails does next. Wails
// logs it as an Error when it recovers or gives up, with the kind in the text, and as an Info when it leaves the recovery to the browser
// process, with the format verb unexpanded and the kind as the one argument.
const processFailedPrefix = "webview2: process failed (kind="

// processFailedKind returns the ProcessFailedKind number of a Wails record of a WebView2 process failure.
func processFailedKind(record slog.Record) (int, bool) {
	rest, ok := strings.CutPrefix(record.Message, processFailedPrefix)
	if !ok {
		return 0, false
	}
	if strings.HasPrefix(rest, "%d)") {
		kind, found := -1, false
		record.Attrs(func(attr slog.Attr) bool {
			// Wails' kind is a uint32 type, which slog keeps as Uint64.
			if k := attr.Value.Kind(); k == slog.KindInt64 {
				kind, found = int(attr.Value.Int64()), true
			} else if k == slog.KindUint64 {
				kind, found = int(attr.Value.Uint64()), true //nolint:gosec // a ProcessFailedKind is a small number
			}
			return !found
		})
		return kind, found && kind >= 0
	}
	digits, _, ok := strings.Cut(rest, ")")
	if !ok {
		return 0, false
	}
	kind, err := strconv.Atoi(digits)
	return kind, err == nil && kind >= 0
}
