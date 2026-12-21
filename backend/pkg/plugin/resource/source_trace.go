package resource

import (
	"context"
	"errors"
	"strings"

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

// Source types and failure codes are provider assertions. Never use them as
// telemetry dimensions without reducing them to the shared vocabulary.
func sourceTraceKind(resourceType string) string {
	if i := strings.LastIndex(resourceType, "::"); i >= 0 {
		resourceType = resourceType[i+2:]
	}
	switch resourceType {
	case "Pod", "pod":
		return "pod"
	case "Deployment", "deployment":
		return "deployment"
	case "CronJob", "cronjob":
		return "cronjob"
	case "StatefulSet", "statefulset":
		return "statefulset"
	case "DaemonSet", "daemonset":
		return "daemonset"
	case "ReplicaSet", "replicaset":
		return "replicaset"
	case "Job", "job":
		return "job"
	case "Service", "service":
		return "service"
	case "Namespace", "namespace":
		return "namespace"
	case "Node", "node":
		return "node"
	default:
		return "other"
	}
}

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

func startSourceSpan(ctx context.Context, name, pluginID, resourceType string) (context.Context, trace.Span) {
	ctx, span := tracer.Start(ctx, name)
	if span.IsRecording() {
		if pluginID == "kubernetes" {
			span.SetAttributes(telemetrykeys.AttrPluginIDSnake.String("kubernetes"))
		}
		if resourceType != "" {
			span.SetAttributes(telemetrykeys.AttrResourceKindSafe.String(sourceTraceKind(resourceType)))
		}
	}
	return ctx, span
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
