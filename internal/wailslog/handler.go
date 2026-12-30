// Package wailslog adapts Wails' application logger to the host.
//
// Wails 3.1 has no public event for a WebView2 process failure, so the adapter also reads its log: the stable prefix of the record that
// Wails writes when it handles one (see [OnProcessFailed]).
//
// Wails logs every error that a bound method returns at Error level. For two of the host's problem types the error is not a failure:
// the person declined a confirmation, or the call was cancelled. They are answers and are logged below Error, so that app.log keeps
// Error for what went wrong. A problem can hold words that a plugin wrote, so of a problem only the host's classification, code
// and correlation ids are logged.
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
// of Error, and one that holds a problem holds only the members of it that [loggedProblem] names. Every other record, and the level
// that inner is enabled at, are unchanged.
//
// The wrapper can only lower the level of those records, never raise any level, and it never adds, removes or changes an attribute or
// a group. The host relies on that to hand Wails' own default logger through it at the unchanged LogLevel without changing what the
// framework logs, or where (it must keep logged arguments and results of bound calls at the level that Wails chose). The one exception is
// the content of a call of those two services: see [withoutPrivateContent].
func New(inner slog.Handler) slog.Handler {
	return handler{inner: inner}
}

// processFailedSink receives the WebView2 process failures that handlers made by [New] find in Wails' log; see [OnProcessFailed].
//
//nolint:gochecknoglobals // the logger is made before the part that records a failure exists; the sink is how they meet.
var processFailedSink atomic.Pointer[func(kind int)]

// OnProcessFailed makes fn the receiver of the WebView2 process failures that Wails logs, from now on: kind is the number of WebView2's
// ProcessFailedKind. A failure that comes before the first call is dropped. fn runs on the goroutine that logs, and must not block. A nil fn
// stops the reports. An Info record (a failure that Wails leaves to the browser process) is seen only where the wrapped handler is enabled for Info, as the wrapper never changes the level. The records themselves reach the wrapped handler exactly as they would without this (same level, same attributes).
func OnProcessFailed(fn func(kind int)) {
	if fn == nil {
		processFailedSink.Store(nil)
		return
	}
	processFailedSink.Store(&fn)
}

type handler struct{ inner slog.Handler }

func (h handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h handler) Handle(ctx context.Context, record slog.Record) error {
	if fn := processFailedSink.Load(); fn != nil {
		if kind, ok := processFailedKind(record); ok {
			(*fn)(kind)
		}
	}
	record = withoutProviderText(record)
	record = withoutPrivateContent(record)
	if record.Level >= slog.LevelError && isUserOutcome(record.Message) {
		record.Level = slog.LevelInfo
		if !h.inner.Enabled(ctx, record.Level) {
			return nil
		}
	}
	return h.inner.Handle(ctx, record)
}

func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return handler{inner: h.inner.WithAttrs(attrs)}
}

func (h handler) WithGroup(name string) slog.Handler {
	return handler{inner: h.inner.WithGroup(name)}
}

// loggedProblem is what of a bound method's problem is logged: the host's classification, code and correlation ids. Every other
// member of a problem (its title, sentence, suggestions, a denial's reason, a field map) may hold a plugin's words, which the
// window reads and no log holds.
type loggedProblem struct {
	Type          json.RawMessage `json:"type,omitempty"`
	Code          json.RawMessage `json:"code,omitempty"`
	Status        json.RawMessage `json:"status,omitempty"`
	RequestID     json.RawMessage `json:"requestId,omitempty"`
	NotDispatched json.RawMessage `json:"notDispatched,omitempty"`
	Recovery      json.RawMessage `json:"recovery,omitempty"`
}

// withoutProviderText returns record with the problem of a bound method's failure cut to a [loggedProblem]. A problem is the
// host's envelope (its type is one of the host's) or a provider's error (it has a code and a title); what follows it, a second
// error joined to it among others, is dropped. Every other record is returned as it is.
func withoutProviderText(record slog.Record) slog.Record {
	if !strings.HasPrefix(record.Message, string(errs.BindingCallFailedError)) {
		return record
	}
	start := strings.IndexByte(record.Message, '{')
	if start < 0 {
		return record
	}
	var members struct {
		loggedProblem

		Title json.RawMessage `json:"title"`
	}
	if err := json.NewDecoder(strings.NewReader(record.Message[start:])).Decode(&members); err != nil {
		return record
	}
	if !strings.HasPrefix(string(members.Type), `"omniview:`) && (members.Code == nil || members.Title == nil) {
		return record
	}
	logged, err := json.Marshal(members.loggedProblem)
	if err != nil {
		return record
	}
	// A record is a value: only its message changes, and its attributes are shared with the one it came from.
	record.Message = record.Message[:start] + string(logged)
	return record
}

const (
	callCompletePrefix = "Binding call complete"
	pkgPrefix          = "github.com/omniviewdev/omniview/backend/pkg/"
	// The services whose calls hold what a producer wrote or a person typed.
	activityFrontendPrefix = pkgPrefix + "activity.FrontendService."
	organizationPrefix     = pkgPrefix + "organization/desktop.Service."
)

// withoutPrivateContent returns Wails' debug record of a completed call of the activity or the organization service without the arguments and the result
// of the call: they hold what a producer wrote, the log lines of its run among it, or what a person typed of their connections, which is for a person's screen and for no log.
func withoutPrivateContent(record slog.Record) slog.Record {
	if !strings.HasPrefix(record.Message, callCompletePrefix) {
		return record
	}
	private := false
	record.Attrs(func(attr slog.Attr) bool {
		method := attr.Value.String()
		private = attr.Key == "method" && (strings.HasPrefix(method, activityFrontendPrefix) || strings.HasPrefix(method, organizationPrefix))
		return !private
	})
	if !private {
		return record
	}
	bare := slog.NewRecord(record.Time, record.Level, record.Message, record.PC)
	record.Attrs(func(attr slog.Attr) bool {
		if attr.Key != "args" && attr.Key != "result" {
			bare.AddAttrs(attr)
		}
		return true
	})
	return bare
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
