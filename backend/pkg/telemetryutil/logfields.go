package telemetryutil

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	logging "github.com/omniviewdev/plugin-sdk/log"
)

// Log field keys with a privacy class. The keys that are local stay in the local log
// file: the host's shipping log core drops them (LocalOnlyLogKey), at every level.
const (
	// LogKeyErrorType is the bounded classification of an error (ErrorType). It is
	// technical and may leave the machine.
	LogKeyErrorType = "error.type"
	// LogKeyErrorText is the raw text of an error. Local.
	LogKeyErrorText = "error.text"
	// LogKeyConnectionID is the raw id of a connection. Local.
	LogKeyConnectionID = "connection_id"
	// LogKeyCrashReason is the last error line a plugin wrote before it crashed. Local.
	LogKeyCrashReason = "crash.reason"
	// LogKeyCrashContext is the last lines a plugin wrote before it crashed. Local.
	LogKeyCrashContext = "crash.context"
)

// legacyConnectionIDKey is the camelCase spelling some Info and Debug log sites still
// use; it is as local as LogKeyConnectionID.
const legacyConnectionIDKey = "connectionID"

// LocalOnlyLogKey reports whether a log field with this key must stay on the machine.
func LocalOnlyLogKey(key string) bool {
	switch key {
	case LogKeyErrorText, LogKeyConnectionID, legacyConnectionIDKey, LogKeyCrashReason, LogKeyCrashContext:
		return true
	default:
		return false
	}
}

// ErrorType is a bounded classification of err that carries none of its text:
// "canceled" or "deadline_exceeded" for a context error, "grpc.<Code>" for a gRPC
// status, and otherwise the Go type of the first error in the chain that is not a
// plain wrapper (fmt.Errorf with %w, errors.Join). It is "" for a nil error.
func ErrorType(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	}
	if s, ok := status.FromError(err); ok && s.Code() != codes.OK {
		return "grpc." + s.Code().String()
	}
	return goType(err)
}

// maxUnwrap bounds the walk over an error chain in goType.
const maxUnwrap = 16

func goType(err error) string {
	for range maxUnwrap {
		name := fmt.Sprintf("%T", err)
		if name != "*fmt.wrapError" && name != "*fmt.wrapErrors" && name != "*errors.joinError" {
			return name
		}
		next := errors.Unwrap(err)
		var multi interface{ Unwrap() []error }
		if next == nil && errors.As(err, &multi) {
			if inner := multi.Unwrap(); len(inner) > 0 {
				next = inner[0]
			}
		}
		if next == nil {
			return name
		}
		err = next
	}
	return fmt.Sprintf("%T", err)
}

// LogError logs msg at level (Warn or Error; anything else is logged at Error) with
// the error's classification under LogKeyErrorType and the caller's key/value pairs.
// The error's text goes only into a second record at Debug, under LogKeyErrorText,
// which the shipping log core never sends. A nil logger or a nil error logs nothing
// about the error: a nil error logs msg alone at level.
func LogError(ctx context.Context, l logging.Logger, level logging.Level, msg string, err error, kv ...any) {
	if l == nil {
		return
	}
	fields := kv
	if err != nil {
		// Clip, so that appending never writes into the caller's array.
		fields = append(slices.Clip(kv), LogKeyErrorType, ErrorType(err))
	}
	if level == logging.LevelWarn {
		l.Warnw(ctx, msg, fields...)
	} else {
		l.Errorw(ctx, msg, fields...)
	}
	if err != nil {
		l.Debugw(ctx, msg, append(slices.Clip(kv), LogKeyErrorText, err)...)
	}
}
