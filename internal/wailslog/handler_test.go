package wailslog

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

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

// recorder keeps the records that reach it, so that a test can compare them with what was logged.
type recorder struct {
	level   slog.Level
	records *[]slog.Record
}

func (r recorder) Enabled(_ context.Context, level slog.Level) bool { return level >= r.level }

func (r recorder) Handle(_ context.Context, record slog.Record) error {
	*r.records = append(*r.records, record)
	return nil
}

func (r recorder) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r recorder) WithGroup(string) slog.Handler      { return r }

func attrsOf(record slog.Record) []slog.Attr {
	var attrs []slog.Attr
	record.Attrs(func(attr slog.Attr) bool {
		attrs = append(attrs, attr)
		return true
	})
	return attrs
}

// The wrapper only ever lowers Error records of user outcomes. No record is raised, whatever its message, and no attribute is
// added to, removed from or changed in any record.
func TestNoRecordIsRaisedAndNoAttributeIsAdded(t *testing.T) {
	messages := map[string]string{"a user outcome": bindingFailure(apperror.Cancelled()), "another message": "Binding call complete"}
	for _, level := range []slog.Level{slog.LevelDebug - 4, slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError, slog.LevelError + 4} {
		for name, message := range messages {
			t.Run(name+" at "+level.String(), func(t *testing.T) {
				want := level
				if name == "a user outcome" && level >= slog.LevelError {
					want = slog.LevelInfo
				}
				sent := slog.NewRecord(time.Unix(1, 0), level, message, 0)
				sent.AddAttrs(slog.String("a", "b"), slog.Int("n", 1))
				requireOnlyLevelChanged(t, passedOn(t, sent), sent, want)
			})
		}
	}
}

// passedOn is the one record that the wrapper hands to the handler it wraps for record.
func passedOn(t *testing.T, record slog.Record) slog.Record {
	t.Helper()
	var got []slog.Record
	if err := New(recorder{level: slog.LevelDebug - 8, records: &got}).Handle(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("expected the record to be passed on once, got %d", len(got))
	}
	return got[0]
}

// requireOnlyLevelChanged fails unless got is sent with the level want, and with the same message, time, call site and attributes.
func requireOnlyLevelChanged(t *testing.T, got, sent slog.Record, want slog.Level) {
	t.Helper()
	if got.Level > sent.Level {
		t.Fatalf("a record was raised from %s to %s", sent.Level, got.Level)
	}
	if got.Level != want {
		t.Fatalf("the level of a %s record became %s, not %s", sent.Level, got.Level, want)
	}
	if got.Message != sent.Message || !got.Time.Equal(sent.Time) || got.PC != sent.PC {
		t.Fatalf("the record changed besides its level: %+v", got)
	}
	if before, after := attrsOf(sent), attrsOf(got); !slices.EqualFunc(before, after, slog.Attr.Equal) {
		t.Fatalf("the attributes changed: %v became %v", before, after)
	}
}
