package crashcapture

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
)

// deadPID names no process: a session that holds it ended without a clean quit.
const deadPID = "2147483646\n"

const panicTrace = `panic: boom

goroutine 1 [running]:
github.com/omniviewdev/omniview/internal/thing.Do(...)
	/src/internal/thing/thing.go:12 +0x1d
main.main()
	/src/main.go:5 +0x1d
`

func writeSession(t *testing.T, dir, id string, marker bool, crashText string) {
	t.Helper()
	meta, err := json.Marshal(crash.Meta{
		SessionID: id, Service: Service, AppVersion: "1.0.0", StartTime: time.Now().Add(-time.Hour).UTC(),
		OS: "linux", Arch: "amd64", PID: 2147483646, Mode: "monitor",
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, id+".json"), meta, 0o600))
	if marker {
		require.NoError(t, os.WriteFile(filepath.Join(dir, id+".running"), []byte(deadPID), 0o600))
	}
	if crashText != "" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, id+".crash"), []byte(crashText), 0o600))
	}
}

func TestCollectAndEmit(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "unclean1", true, "")
	writeSession(t, dir, "panicked1", false, panicTrace)
	writeSession(t, dir, "current1", true, "")

	reports, err := Collect(dir, "current1")
	require.NoError(t, err)
	kinds := map[string]*crash.Report{}
	for _, r := range reports {
		kinds[r.Kind] = r
	}
	require.Len(t, reports, 2, "the current session is not collected")
	require.Contains(t, kinds, crash.KindUncleanExit)
	require.Contains(t, kinds, crash.KindPanic)
	require.NotEmpty(t, kinds[crash.KindPanic].Fingerprint)
	require.NotEmpty(t, kinds[crash.KindPanic].Crashed.Frames)
	require.True(t, kinds[crash.KindPanic].Crashed.Frames[0].InApp, "omniview functions are in-app")

	rec := tracetest.NewSpanRecorder()
	Emit(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)), reports)
	byName := map[string]int{}
	for _, s := range rec.Ended() {
		byName[s.Name()]++
		var kind, fp string
		for _, a := range s.Attributes() {
			switch a.Key {
			case telemetrykeys.AttrCrashKind:
				kind = a.Value.AsString()
			case telemetrykeys.AttrCrashFingerprint:
				fp = a.Value.AsString()
			}
		}
		require.NotEmpty(t, kind)
		require.NotEmpty(t, fp)
		require.Equal(t, codes.Error, s.Status().Code, "error spans survive the hub's rate limit")
		require.Len(t, s.Attributes(), 3, "kind, exit class and fingerprint only")
		if s.Name() == telemetrykeys.SpanAppUncleanExit {
			require.Equal(t, crash.KindUncleanExit, kind)
		}
	}
	require.Equal(t, map[string]int{telemetrykeys.SpanCrashCollected: 2, telemetrykeys.SpanAppUncleanExit: 1}, byName)

	// The reports stay on disk until something removes them: a second start collects them again.
	again, err := Collect(dir, "current1")
	require.NoError(t, err)
	require.Len(t, again, 2)
}

func TestCollectMissingDir(t *testing.T) {
	reports, err := Collect(filepath.Join(t.TempDir(), "none"), "x")
	require.NoError(t, err)
	require.Empty(t, reports)
}

func TestKindValueMapsUnknown(t *testing.T) {
	require.Equal(t, crash.KindUnknown, kindValue("something else"))
	require.Equal(t, crash.KindSignal, kindValue(crash.KindSignal))
}

func TestStartInstallsInFileMode(t *testing.T) {
	var got crash.Options
	c, err := start("d", crash.Meta{SessionID: "s"}, func(_ string, o crash.Options) (*crash.Session, error) { got = o; return &crash.Session{}, nil })
	require.NoError(t, err)
	require.NotNil(t, c)
	require.Equal(t, Service, got.Service, "the service defaults to omniview")
	require.Equal(t, "s", got.SessionID)
}

func TestStartFailureLeavesNoCapture(t *testing.T) {
	installErr := errors.New("no install")
	c, err := start("d", crash.Meta{}, func(string, crash.Options) (*crash.Session, error) { return nil, installErr })
	require.ErrorIs(t, err, ErrNoCapture)
	require.ErrorIs(t, err, installErr)
	require.Nil(t, c)
	require.NoError(t, c.Close(), "a missing capture closes without error")
}

func recordedNames(rec *tracetest.SpanRecorder) map[string]int {
	out := map[string]int{}
	for _, s := range rec.Ended() {
		out[s.Name()]++
	}
	return out
}

func TestProcessRecordsEachReportOnce(t *testing.T) {
	dir := t.TempDir()
	ledger := filepath.Join(t.TempDir(), "crashes.emitted")
	writeSession(t, dir, "unclean1", true, "")
	writeSession(t, dir, "panicked1", false, panicTrace)

	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	require.NoError(t, Process(dir, ledger, "now", tp))
	require.Equal(t, map[string]int{telemetrykeys.SpanCrashCollected: 2, telemetrykeys.SpanAppUncleanExit: 1}, recordedNames(rec))

	// A later start finds the same two reports on disk and records nothing.
	require.NoError(t, Process(dir, ledger, "later", tp))
	require.Equal(t, map[string]int{telemetrykeys.SpanCrashCollected: 2, telemetrykeys.SpanAppUncleanExit: 1}, recordedNames(rec))

	// A new crash is the only one recorded next.
	writeSession(t, dir, "panicked2", false, panicTrace)
	require.NoError(t, Process(dir, ledger, "later", tp))
	require.Equal(t, map[string]int{telemetrykeys.SpanCrashCollected: 3, telemetrykeys.SpanAppUncleanExit: 1}, recordedNames(rec))
	require.Equal(t, []string{"panicked1", "panicked2", "unclean1"}, readLedger(ledger))

	// A report that is gone leaves the ledger, so it stays within the caps.
	require.NoError(t, crash.Remove(dir, "unclean1"))
	require.NoError(t, Process(dir, ledger, "later", tp))
	require.Equal(t, []string{"panicked1", "panicked2"}, readLedger(ledger))
	require.Equal(t, 3, recordedNames(rec)[telemetrykeys.SpanCrashCollected])
}

func TestProcessCorruptLedgerRecordsAgain(t *testing.T) {
	dir := t.TempDir()
	ledger := filepath.Join(t.TempDir(), "crashes.emitted")
	writeSession(t, dir, "panicked1", false, panicTrace)
	require.NoError(t, os.WriteFile(ledger, []byte("{not json"), 0o600))

	rec := tracetest.NewSpanRecorder()
	require.NoError(t, Process(dir, ledger, "now", sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))))
	require.Equal(t, 1, recordedNames(rec)[telemetrykeys.SpanCrashCollected])
	require.Equal(t, []string{"panicked1"}, readLedger(ledger), "the ledger is rewritten")
}

func TestProcessWithoutTracerKeepsLedger(t *testing.T) {
	dir := t.TempDir()
	ledger := filepath.Join(t.TempDir(), "crashes.emitted")
	writeSession(t, dir, "panicked1", false, panicTrace)
	require.NoError(t, Process(dir, ledger, "now", nil))
	_, err := os.Stat(ledger)
	require.ErrorIs(t, err, os.ErrNotExist)
}
