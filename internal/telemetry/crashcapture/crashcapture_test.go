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

func pluginSession(t *testing.T, stateDir, pluginID, id, text string) {
	t.Helper()
	dir, err := PluginDir(stateDir, pluginID)
	require.NoError(t, err)
	writeSession(t, dir, id, false, text)
}

func TestPluginDirIsPrivateAndRefusesPathIDs(t *testing.T) {
	state := t.TempDir()
	dir, err := PluginDir(state, "alpha")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(Root(state), "plugins", "alpha"), dir)
	info, err := os.Stat(dir)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	for _, bad := range []string{"", ".", "..", "a/b", `a\b`, "../x"} {
		_, err = PluginDir(state, bad)
		require.Error(t, err, "id %q", bad)
	}
}

func TestClaimPluginReturnsEachReportOnce(t *testing.T) {
	state := t.TempDir()
	pluginSession(t, state, "alpha", "p1", panicTrace)

	got, err := ClaimPlugin(state, "alpha", "")
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "panic", got[0].Kind)
	require.Equal(t, "panic", got[0].ExitClass)
	require.Len(t, got[0].Fingerprint, 16)

	again, err := ClaimPlugin(state, "alpha", "")
	require.NoError(t, err)
	require.Empty(t, again, "a claimed report is not claimed twice")

	// The next start finds the same report on disk and records nothing.
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	require.NoError(t, Process(Root(state), LedgerPath(state), "now", tp))
	require.Empty(t, recordedNames(rec))
	require.Equal(t, []string{"p1"}, readLedger(LedgerPath(state)))
}

func TestClaimPluginWithoutReportGivesNone(t *testing.T) {
	state := t.TempDir()
	got, err := ClaimPlugin(state, "old", "panic: from an old SDK")
	require.NoError(t, err)
	require.Empty(t, got)
}

func TestProcessRecordsPluginReportOnceWithoutText(t *testing.T) {
	state := t.TempDir()
	pluginSession(t, state, "alpha", "p1", panicTrace)
	pluginSession(t, state, "beta", "p2", panicTrace)
	writeSession(t, Root(state), "h1", false, panicTrace)

	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	require.NoError(t, Process(Root(state), LedgerPath(state), "now", tp))
	require.Equal(t, map[string]int{telemetrykeys.SpanPluginCrash: 2, telemetrykeys.SpanCrashCollected: 1}, recordedNames(rec))

	plugins := map[string]bool{}
	for _, s := range rec.Ended() {
		if s.Name() != telemetrykeys.SpanPluginCrash {
			continue
		}
		require.Equal(t, codes.Error, s.Status().Code)
		attrs := map[string]string{}
		for _, kv := range s.Attributes() {
			attrs[string(kv.Key)] = kv.Value.String()
		}
		require.Len(t, attrs, 4, "kind, exit class, fingerprint, plugin id and nothing else: %v", attrs)
		require.Equal(t, "panic", attrs["omniview.crash.kind"])
		require.Equal(t, "panic", attrs["exit_class"])
		require.Len(t, attrs["omniview.crash.fingerprint"], 16)
		plugins[attrs["plugin_id"]] = true
	}
	require.Equal(t, map[string]bool{"alpha": true, "beta": true}, plugins)

	require.NoError(t, Process(Root(state), LedgerPath(state), "later", tp))
	require.Equal(t, 2, recordedNames(rec)[telemetrykeys.SpanPluginCrash], "a later start records nothing")
	require.Equal(t, []string{"h1", "p1", "p2"}, readLedger(LedgerPath(state)))

	// A claim after Process finds the report recorded already.
	got, err := ClaimPlugin(state, "alpha", "")
	require.NoError(t, err)
	require.Empty(t, got)
}

func TestProcessRemovesUncleanPluginSessionsWithoutRecording(t *testing.T) {
	state := t.TempDir()
	dir, err := PluginDir(state, "alpha")
	require.NoError(t, err)
	writeSession(t, dir, "unclean1", true, "")
	pluginSession(t, state, "alpha", "p1", panicTrace)
	writeSession(t, Root(state), "hostunclean", true, "")

	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	require.NoError(t, Process(Root(state), LedgerPath(state), "now", tp))

	require.Equal(t, map[string]int{telemetrykeys.SpanPluginCrash: 1, telemetrykeys.SpanCrashCollected: 1, telemetrykeys.SpanAppUncleanExit: 1}, recordedNames(rec))
	require.NoFileExists(t, filepath.Join(dir, "unclean1.running"))
	require.NoFileExists(t, filepath.Join(dir, "unclean1.json"))
	require.Equal(t, []string{"hostunclean", "p1"}, readLedger(LedgerPath(state)), "the host's own unclean exit is still recorded")
}

func TestPeekChangesNothing(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, "panicked1", false, panicTrace)
	writeSession(t, dir, "unclean1", true, "")
	writeSession(t, dir, "current1", true, "")
	pluginDir := filepath.Join(dir, pluginsDir, "acme")
	require.NoError(t, os.MkdirAll(pluginDir, 0o700))
	writeSession(t, pluginDir, "plug1", false, panicTrace)
	before := listing(t, dir)

	reports, err := Peek(dir, "current1")
	require.NoError(t, err)
	ids := map[string]bool{}
	for _, r := range reports {
		ids[r.SessionID] = true
		require.Empty(t, r.RawPath, "the path would point into the copy")
	}
	require.Equal(t, map[string]bool{"panicked1": true, "unclean1": true, "plug1": true}, ids)
	require.Equal(t, before, listing(t, dir), "peeking removes, moves and writes nothing")

	again, err := Peek(dir, "current1")
	require.NoError(t, err)
	require.Len(t, again, 3)

	empty, err := Peek(filepath.Join(dir, "missing"), "")
	require.NoError(t, err)
	require.Empty(t, empty)
}

func listing(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	require.NoError(t, filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, infoErr := d.Info()
		require.NoError(t, infoErr)
		out = append(out, path+"|"+info.ModTime().String())
		return nil
	}))
	return out
}
