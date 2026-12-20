package telemetryutil

import (
	"context"
	"errors"
	"sync"

	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdktelemetry "github.com/omniviewdev/plugin-sdk/pkg/telemetry"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/errclass"
)

// ErrorClass returns a bounded classification without provider-controlled
// text. It is the legacy "error_class" log field; spans carry error.type.
func ErrorClass(err error) string {
	if err == nil {
		return "none"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	switch code := apperror.ForResource(err, "").Code; code {
	case "FORBIDDEN", "UNAUTHORIZED", "NOT_FOUND", "UNSUPPORTED", "INVALID_REQUEST", "CONFLICT",
		"ALREADY_EXISTS", "RESOURCE_LIMIT", "RESET_REQUIRED", "PROVIDER_ERROR", "CANCELLED",
		"TIMEOUT", "UNAVAILABLE", "INTERNAL":
		return code
	default:
		return "other"
	}
}

// RecordError puts err's outcome, error type and Go type on span and, for a
// failure or a timeout, sets the span status to Error with the error type as
// its description. No error text and no event go on the span. It is a no-op
// for a nil error.
func RecordError(span trace.Span, err error) {
	if err == nil {
		return
	}
	registerErrorClasses()
	sdktelemetry.RecordError(span, err)
}

// registerOnce registers the host's error mapper with errclass the first time
// a span records an error.
var registerOnce sync.Once //nolint:gochecknoglobals // one-time registration with the SDK's process-wide table

func registerErrorClasses() {
	registerOnce.Do(func() { errclass.Register(classifyAppError) })
}

// classifyAppError maps an *apperror.AppError by the code apperror resolves
// for it (an AppError may carry only a type URI). errclass already handles
// contexts, gRPC statuses and the SDK's coded errors; this covers the host's
// own error type. Codes errclass doesn't know fall through to its default.
func classifyAppError(err error) (errclass.Class, bool) {
	var appErr *apperror.AppError
	if !errors.As(err, &appErr) || appErr == nil {
		return errclass.Class{Outcome: "", ErrorType: ""}, false
	}
	return errclass.FromCode(apperror.ForResource(err, "").Code)
}
