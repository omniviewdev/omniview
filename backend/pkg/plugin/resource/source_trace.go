package resource

import (
	"errors"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	sourceSyncFailedCode = "SOURCE_SYNC_FAILED"
	sourceCanceledCode   = "CANCELED"
	sourceTimeoutCode    = "TIMEOUT"
	sourceDelegationCode = "DELEGATION_NOT_ACTIVE"
	sourceGrantCode      = "GRANT_DENIED"
	sourceInternalCode   = "INTERNAL"
)

// Reduce provider assertions to the shared failure vocabulary.
func sourceTraceFailure(code string) (string, string) {
	switch code {
	case unauthorizedCode:
		return code, telemetrykeys.ErrorTypeUnauthorized
	case errorCodeForbidden, errorCodeDenied, sourceGrantCode, sourceDelegationCode:
		return errorCodeForbidden, telemetrykeys.ErrorTypeForbidden
	case errorCodeNotFound:
		return code, telemetrykeys.ErrorTypeNotFound
	case "CONFLICT", "ALREADY_EXISTS":
		return "CONFLICT", telemetrykeys.ErrorTypeConflict
	case scopeCodeInvalidRequest, scopeCodeUnsupported:
		return code, telemetrykeys.ErrorTypeInvalid
	case scopeCodeResourceLimit:
		return code, telemetrykeys.ErrorTypeUnavailable
	case sourceReadUnavailableCode, graphConnectionCode, "CONNECTION_NOT_STARTED", "OWNER_UNAVAILABLE":
		return sourceReadUnavailableCode, telemetrykeys.ErrorTypeUnavailable
	case sourceTimeoutCode, "timeout":
		return sourceTimeoutCode, telemetrykeys.ErrorTypeTimeout
	case sourceCanceledCode, hostGraphCancelledCode, "canceled":
		return sourceCanceledCode, telemetrykeys.ErrorTypeCanceled
	case sourceInternalCode, "PROVIDER_ERROR":
		return code, telemetrykeys.ErrorTypeInternal
	case "sourceViewSyncFailed", sourceSyncFailedCode:
		return sourceSyncFailedCode, telemetrykeys.ErrorTypeInternal
	default:
		return "UNKNOWN", telemetrykeys.ErrorTypeUnknown
	}
}

// Keep the gate separate from the wire error: several gates share a code,
// and a provider can return the same code without hitting a host limit.
type sourceAdmissionError struct {
	reason string
	error
}

func (e sourceAdmissionError) Unwrap() error { return e.error }

const sourceAdmissionRetired = "retired"

func endSourceOpen(span trace.Span, err error) {
	var code string
	if err != nil && span.IsRecording() {
		code = sourceTraceError(err)
		var rejection sourceAdmissionError
		switch {
		case errors.As(err, &rejection):
			span.SetAttributes(telemetrykeys.AttrReason.String(rejection.reason))
		case code == scopeCodeResourceLimit:
			span.SetAttributes(telemetrykeys.AttrReason.String("other"))
		}
	}
	endSourceSpan(span, code)
}

func sourceTraceError(err error) string {
	var operation *resourcev2.ResourceOperationError
	if errors.As(err, &operation) && operation != nil {
		if operation.Code == "" {
			return "UNKNOWN"
		}
		return operation.Code
	}
	return telemetryutil.ErrorClass(err)
}

func endSourceSpan(span trace.Span, code string) {
	if span.IsRecording() {
		outcome := telemetrykeys.OutcomeSuccess
		if code != "" {
			safe, kind := sourceTraceFailure(code)
			span.SetAttributes(telemetrykeys.AttrErrorCode.String(safe), telemetrykeys.AttrErrorType.String(kind))
			outcome = telemetrykeys.OutcomeError
			if kind == telemetrykeys.ErrorTypeCanceled {
				outcome = telemetrykeys.OutcomeCanceled
			} else {
				span.SetStatus(codes.Error, kind)
			}
		}
		span.SetAttributes(telemetrykeys.AttrOutcome.String(outcome))
	}
	span.End()
}

func endSourceCall(span trace.Span, err error, statusCode string) {
	if err != nil && span.IsRecording() {
		statusCode = sourceTraceError(err)
	}
	endSourceSpan(span, statusCode)
}
