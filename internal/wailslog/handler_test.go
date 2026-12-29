package wailslog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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

// Wails logs the whole problem that a bound method returned, and a problem holds words that a plugin wrote: its title and sentence,
// suggestions, a denial's reason, a field map. Only the host's classification, code and correlation ids are logged.
func TestOnlyTheHostsClassificationOfAProblemIsLogged(t *testing.T) {
	problem := apperror.New(apperror.TypeValidation, 400, "SENTINEL-title", "SENTINEL-detail")
	problem.Code, problem.RequestID, problem.Instance = "INVALID_REQUEST", "request-7", "SENTINEL-instance"
	problem.Suggestions = []string{"SENTINEL-suggestion"}
	problem.ProviderAccess = &apperror.ProviderAccessDenial{Reason: "SENTINEL-reason", Denied: 1, Targets: 1}
	problem.Fields = map[string]string{"/passphrase": "SENTINEL-field"}
	nested := apperror.New(apperror.TypeInternal, 500, "Internal", `{"cause":{"fields":{"/a":"SENTINEL-nested"}}}`)
	nested.Code = "INTERNAL"

	for name, message := range map[string]string{
		"one problem":       bindingFailure(problem),
		"a wrapped problem": bindingFailure(fmt.Errorf("apply: %w", problem)),
		"two problems":      bindingFailure(errors.Join(problem, nested)),
		"a nested map":      bindingFailure(nested),
		"a provider's error": bindingFailure(errors.New(
			`{"code":"INVALID_INPUT","title":"SENTINEL-title","message":"SENTINEL-message","suggestions":["SENTINEL-hint"]}`)),
	} {
		t.Run(name, func(t *testing.T) {
			got := levelOf(t, slog.LevelInfo, message)
			if strings.Contains(got, "SENTINEL") || strings.Contains(got, "passphrase") {
				t.Fatalf("a plugin's words were logged: %q", got)
			}
			if !strings.Contains(got, "level=ERROR") || !strings.Contains(got, "Bound method returned an error") || !strings.Contains(got, "code") {
				t.Fatalf("the failure lost its classification: %q", got)
			}
		})
	}

	got := levelOf(t, slog.LevelInfo, bindingFailure(problem))
	for _, kept := range []string{"omniview:validation", "INVALID_REQUEST", "request-7", "400"} {
		if !strings.Contains(got, kept) {
			t.Fatalf("%s was not logged: %q", kept, got)
		}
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
// added to, removed from or changed in any record. A problem that holds nothing but what is logged keeps its message.
func TestNoRecordIsRaisedAndNoAttributeIsAdded(t *testing.T) {
	outcome := bindingFailure(errors.New(`{"type":"omniview:cancelled","status":499}`))
	messages := map[string]string{"a user outcome": outcome, "another message": "Binding call complete"}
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

// The texts below are the ones that Wails 3.1.0 logs in processFailed (pkg/application/webview_window_windows.go): the formats are copied
// from its source, and the two errors are expanded as its App.error does before it logs them.
const (
	wailsRecoveryAttempt = "webview2: process failed (kind=%d); recovery attempt %d of %d"
	wailsGivingUp        = "webview2: process failed (kind=%d) and %d consecutive recovery attempts have not restored the webview; giving up, the window will stay blank until the application restarts"
	wailsLeftToBrowser   = "webview2: process failed (kind=%d); leaving recovery to the browser process"
)

// wailsInfo logs as App.info does: the format is not expanded and the arguments follow as they are.
func wailsInfof(l *slog.Logger, format string, args ...any) { l.Info(format, args...) }

func failures(t *testing.T, minimum slog.Level, log func(*slog.Logger)) ([]int, string) {
	t.Helper()
	var kinds []int
	var buf bytes.Buffer
	OnProcessFailed(func(kind int) { kinds = append(kinds, kind) })
	t.Cleanup(func() { OnProcessFailed(nil) })
	log(slog.New(New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: minimum}))))
	return kinds, buf.String()
}

func TestProcessFailuresAreFoundInWailsLogRecords(t *testing.T) {
	// App.error expands the format, then logs the text at Error; App.info passes the format as it is and the kind as the one argument.
	kinds, out := failures(t, slog.LevelInfo, func(l *slog.Logger) {
		l.Error(fmt.Errorf(wailsRecoveryAttempt, 1, 2, 3).Error())
		l.Error(fmt.Errorf(wailsGivingUp, 9, 3).Error())
		wailsInfof(l, wailsLeftToBrowser, uint32(6)) // Wails passes its own uint32 kind type
	})
	if !slices.Equal(kinds, []int{1, 9, 6}) {
		t.Fatalf("kinds = %v", kinds)
	}
	if strings.Count(out, "level=ERROR") != 2 || !strings.Contains(out, "level=INFO") {
		t.Fatalf("the wrapped handler lost a record: %q", out)
	}
}

func TestInfoFailureReachesTheWrappedHandlerAtItsLevel(t *testing.T) {
	kinds, out := failures(t, slog.LevelInfo, func(l *slog.Logger) { wailsInfof(l, wailsLeftToBrowser, 4) })
	if !slices.Equal(kinds, []int{4}) || !strings.Contains(out, "level=INFO") {
		t.Fatalf("kinds = %v, out = %q", kinds, out)
	}
}

func TestOtherRecordsAreNotProcessFailures(t *testing.T) {
	kinds, _ := failures(t, slog.LevelDebug, func(l *slog.Logger) {
		l.Error("webview2: process failed and failure kind unavailable: boom")
		l.Error("webview2: no navigation available for renderer recovery")
		l.Error("webview2: process failed (kind=x); recovery attempt 1 of 3")
		l.Error("webview2: process failed (kind=-1); recovery attempt 1 of 3")
		wailsInfof(l, wailsLeftToBrowser, "not a number")
		l.Error("unrelated webview2: process failed (kind=1)")
	})
	if len(kinds) != 0 {
		t.Fatalf("kinds = %v", kinds)
	}
}

func TestProcessFailedIsDroppedWhileNoSinkIsSet(t *testing.T) {
	OnProcessFailed(nil)
	var buf bytes.Buffer
	logger := slog.New(New(slog.NewTextHandler(&buf, nil)))
	logger.Error(fmt.Errorf(wailsRecoveryAttempt, 1, 1, 3).Error())
	if !strings.Contains(buf.String(), "recovery attempt") {
		t.Fatalf("the record was lost: %q", buf.String())
	}
}

type boundMethod string

func (m boundMethod) String() string { return string(m) }

// Wails logs a bound method as a value with a String, and its arguments and result as JSON.
func TestTheContentOfACallThatHoldsWhatIsTypedIsNotLogged(t *testing.T) {
	for method, logged := range map[string]bool{
		"github.com/omniviewdev/omniview/backend/pkg/activity.FrontendService.ReadRun":    false,
		"github.com/omniviewdev/omniview/backend/pkg/organization/desktop.Service.Change": false,
		"github.com/omniviewdev/omniview/backend/pkg/organization/desktop.Service.Card":   false,
		"github.com/omniviewdev/omniview/backend/pkg/other.Service.Read":                  true,
	} {
		sent := slog.NewRecord(time.Unix(1, 0), slog.LevelDebug, "Binding call complete:", 0)
		sent.Add("id", "7", "method", boundMethod(method), "args", `["hunter2"]`, "result", `{"log":["hunter2"]}`)
		got := map[string]string{}
		passedOn(t, sent).Attrs(func(attr slog.Attr) bool {
			got[attr.Key] = attr.Value.String()
			return true
		})
		if got["id"] != "7" || got["method"] != method {
			t.Errorf("%s: lost what the call was: %v", method, got)
		}
		if _, ok := got["args"]; ok != logged {
			t.Errorf("%s: arguments logged = %v, want %v", method, ok, logged)
		}
		if _, ok := got["result"]; ok != logged {
			t.Errorf("%s: result logged = %v, want %v", method, ok, logged)
		}
	}
}
