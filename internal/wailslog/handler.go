// Package wailslog adapts Wails' application logger to the host.
//
// Wails logs every error that a bound method returns at Error level. For two of the host's problem types the error is not a failure:
// the person declined a confirmation, or the call was cancelled. They are answers and are logged below Error, so that app.log keeps
// Error for what went wrong.
package wailslog

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/errs"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// New wraps inner so that a Wails "Binding call failed" record whose bound method returned a user outcome is logged at Info instead
// of Error. Every other record, and the level that inner is enabled at, are unchanged.
//
// The wrapper can only lower the level of those records, never raise any level, and it never adds, removes or changes an attribute or
// a group. The host relies on that to hand Wails' own default logger through it at the unchanged LogLevel without changing what the
// framework logs, or where (it must keep logged arguments and results of bound calls at the level that Wails chose).
func New(inner slog.Handler) slog.Handler {
	return handler{inner: inner}
}

type handler struct{ inner slog.Handler }

func (h handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h handler) Handle(ctx context.Context, record slog.Record) error {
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
