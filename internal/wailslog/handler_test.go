package wailslog

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/errs"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// bindingFailure is the message that Wails logs for a bound method that returned err.
func bindingFailure(err error) string {
	return errs.WrapBindingCallFailedErrorf(errors.New(err.Error()), "Bound method returned an error").Error()
}

func levelOf(t *testing.T, minimum slog.Level, message string) string {
	t.Helper()
	var out bytes.Buffer
	logger := slog.New(New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: minimum})))
	logger.Error(message)
	return out.String()
}

func TestUserOutcomesAreNotLoggedAsErrors(t *testing.T) {
	declined := apperror.New(apperror.TypeActionDeclined, 499, "Declined", `The request was "not approved".`)
	for name, err := range map[string]error{"a decline": declined, "a cancellation": apperror.Cancelled()} {
		t.Run(name, func(t *testing.T) {
			got := levelOf(t, slog.LevelInfo, bindingFailure(err))
			if !strings.Contains(got, "level=INFO") || strings.Contains(got, "level=ERROR") {
				t.Fatalf("a user outcome was not logged at Info: %q", got)
			}
		})
	}
}

func TestEverythingElseKeepsItsLevel(t *testing.T) {
	for name, message := range map[string]string{
		"a refused permission":      bindingFailure(apperror.Forbidden("Access denied", "The request was not approved.")),
		"an internal error":         bindingFailure(apperror.New(apperror.TypeInternal, 500, "Internal", "x")),
		"a decline in prose only":   bindingFailure(errors.New("omniview:action/declined")),
		"another kind of Wails log": "Unable to write json payload " + apperror.Cancelled().Error(),
		"a message that is no JSON": errs.NewBindingCallFailedErrorf("unknown bound method name '%s'", "x").Error(),
		"a malformed problem":       errs.NewBindingCallFailedErrorf(`{"type":"omniview:cancelled"`).Error(),
	} {
		t.Run(name, func(t *testing.T) {
			if got := levelOf(t, slog.LevelInfo, message); !strings.Contains(got, "level=ERROR") {
				t.Fatalf("the record changed level: %q", got)
			}
		})
	}
}

func TestDowngradedRecordRespectsTheWrappedLevel(t *testing.T) {
	message := bindingFailure(apperror.Cancelled())
	if got := levelOf(t, slog.LevelError, message); got != "" {
		t.Fatalf("a record below the wrapped level was logged: %q", got)
	}
	var out bytes.Buffer
	handler := New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelError}))
	if !handler.Enabled(t.Context(), slog.LevelError) || handler.Enabled(t.Context(), slog.LevelInfo) {
		t.Fatal("the wrapper changed which levels are enabled")
	}
}

func TestAttributesAndGroupsReachTheWrappedHandler(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(New(slog.NewTextHandler(&out, nil))).With("component", "wails").WithGroup("call")
	logger.Error(bindingFailure(apperror.Cancelled()), "id", 7)
	got := out.String()
	if !strings.Contains(got, "level=INFO") || !strings.Contains(got, "component=wails") || !strings.Contains(got, "call.id=7") {
		t.Fatalf("attributes were lost or the level was not lowered: %q", got)
	}
}
