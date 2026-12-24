package crashcapture

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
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
	writeSessionAt(t, dir, id, marker, crashText, time.Now().Add(-time.Hour))
}

func writeSessionAt(t *testing.T, dir, id string, marker bool, crashText string, start time.Time) {
	t.Helper()
	meta, err := json.Marshal(crash.Meta{
		SessionID: id, Service: Service, AppVersion: "1.0.0", StartTime: start.UTC(),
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

	log, sink := recordingLogger()
	Emit(log, reports)
	byName := map[string]int{}
	for _, e := range recordedEvents(sink) {
		byName[e.name]++
		require.Equal(t, logging.LevelError, e.level, "a crash is an error-level event")
		require.NotEmpty(t, e.fields[string(telemetrykeys.AttrCrashKind)])
		require.NotEmpty(t, e.fields[string(telemetrykeys.AttrCrashFingerprint)])
		require.Len(t, e.fields, 4, "event name, kind, exit class and fingerprint only")
		if e.name == telemetrykeys.EventAppUncleanExit {
			require.Equal(t, crash.KindUncleanExit, e.fields[string(telemetrykeys.AttrCrashKind)])
		}
	}
	require.Equal(t, map[string]int{telemetrykeys.EventCrashCollected: 2, telemetrykeys.EventAppUncleanExit: 1}, byName)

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

// recordingLogger is a logger that keeps what it is given, for the tests to read.
func recordingLogger() (logging.Logger, *logtest.RecordingSink) {
	sink := &logtest.RecordingSink{}
	return logging.New(logging.Config{Name: "test", Backend: logging.NewSinkBackend(sink), Level: logging.NewLevelController(logging.LevelDebug)}), sink
}

type recordedEvent struct {
	name   string
	level  logging.Level
	fields map[string]any
}

// recordedEvents are the records that carry an event field, with the field's value as the name.
func recordedEvents(sink *logtest.RecordingSink) []recordedEvent {
	var out []recordedEvent
	for _, r := range sink.Records() {
		fields := map[string]any{}
		for _, f := range r.Fields {
			fields[f.Key] = f.Value
		}
		if name, ok := fields[string(telemetrykeys.AttrEvent)].(string); ok {
			out = append(out, recordedEvent{name: name, level: r.Level, fields: fields})
		}
	}
	return out
}

func recordedNames(sink *logtest.RecordingSink) map[string]int {
	out := map[string]int{}
	for _, e := range recordedEvents(sink) {
		out[e.name]++
	}
	return out
}

func TestProcessRecordsEachReportOnce(t *testing.T) {
	dir := t.TempDir()
	ledger := filepath.Join(t.TempDir(), "crashes.emitted")
	writeSession(t, dir, "unclean1", true, "")
	writeSession(t, dir, "panicked1", false, panicTrace)

	log, rec := recordingLogger()
	require.NoError(t, Process(dir, ledger, "now", log))
	require.Equal(t, map[string]int{telemetrykeys.EventCrashCollected: 2, telemetrykeys.EventAppUncleanExit: 1}, recordedNames(rec))

	// A later start finds the same two reports on disk and records nothing.
	require.NoError(t, Process(dir, ledger, "later", log))
	require.Equal(t, map[string]int{telemetrykeys.EventCrashCollected: 2, telemetrykeys.EventAppUncleanExit: 1}, recordedNames(rec))

	// A new crash is the only one recorded next.
	writeSession(t, dir, "panicked2", false, panicTrace)
	require.NoError(t, Process(dir, ledger, "later", log))
	require.Equal(t, map[string]int{telemetrykeys.EventCrashCollected: 3, telemetrykeys.EventAppUncleanExit: 1}, recordedNames(rec))
	require.Equal(t, []string{"panicked1", "panicked2", "unclean1"}, readLedger(ledger))

	// A report that is gone leaves the ledger, so it stays within the caps.
	require.NoError(t, crash.Remove(dir, "unclean1"))
	require.NoError(t, Process(dir, ledger, "later", log))
	require.Equal(t, []string{"panicked1", "panicked2"}, readLedger(ledger))
	require.Equal(t, 3, recordedNames(rec)[telemetrykeys.EventCrashCollected])
}

func TestProcessCorruptLedgerRecordsAgain(t *testing.T) {
	dir := t.TempDir()
	ledger := filepath.Join(t.TempDir(), "crashes.emitted")
	writeSession(t, dir, "panicked1", false, panicTrace)
	require.NoError(t, os.WriteFile(ledger, []byte("{not json"), 0o600))

	log, rec := recordingLogger()
	require.NoError(t, Process(dir, ledger, "now", log))
	require.Equal(t, 1, recordedNames(rec)[telemetrykeys.EventCrashCollected])
	require.Equal(t, []string{"panicked1"}, readLedger(ledger), "the ledger is rewritten")
}

func TestProcessWithoutLoggerKeepsLedger(t *testing.T) {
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
	log, rec := recordingLogger()
	require.NoError(t, Process(Root(state), LedgerPath(state), "now", log))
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

	log, rec := recordingLogger()
	require.NoError(t, Process(Root(state), LedgerPath(state), "now", log))
	require.Equal(t, map[string]int{telemetrykeys.EventPluginCrashCollected: 2, telemetrykeys.EventCrashCollected: 1}, recordedNames(rec))

	plugins := map[string]bool{}
	for _, e := range recordedEvents(rec) {
		if e.name != telemetrykeys.EventPluginCrashCollected {
			continue
		}
		require.Equal(t, logging.LevelError, e.level)
		require.Len(t, e.fields, 5, "event name, kind, exit class, fingerprint, plugin id and nothing else: %v", e.fields)
		require.Equal(t, "panic", e.fields["omniview.crash.kind"])
		require.Equal(t, "panic", e.fields["exit_class"])
		require.Len(t, e.fields["omniview.crash.fingerprint"], 16)
		id, isString := e.fields["plugin_id"].(string)
		require.True(t, isString)
		plugins[id] = true
	}
	require.Equal(t, map[string]bool{"alpha": true, "beta": true}, plugins)

	require.NoError(t, Process(Root(state), LedgerPath(state), "later", log))
	require.Equal(t, 2, recordedNames(rec)[telemetrykeys.EventPluginCrashCollected], "a later start records nothing")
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

	log, rec := recordingLogger()
	require.NoError(t, Process(Root(state), LedgerPath(state), "now", log))

	require.Equal(t, map[string]int{telemetrykeys.EventPluginCrashCollected: 1, telemetrykeys.EventCrashCollected: 1, telemetrykeys.EventAppUncleanExit: 1}, recordedNames(rec))
	require.NoFileExists(t, filepath.Join(dir, "unclean1.running"))
	require.NoFileExists(t, filepath.Join(dir, "unclean1.json"))
	require.Equal(t, []string{"hostunclean", "p1"}, readLedger(LedgerPath(state)), "the host's own unclean exit is still recorded")
}

func TestDiscardLatestUncleanKeepsWhatItCannotKnow(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name      string
		crashText string
		since     time.Time
		left      []string
	}{
		{"the previous quit", "", now.Add(-2 * time.Hour), []string{"older"}},
		{"a crash", panicTrace, now.Add(-2 * time.Hour), []string{"older", "previous"}},
		{"a session from before", "", now.Add(-30 * time.Minute), []string{"older", "previous"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeSessionAt(t, dir, "older", true, "", now.Add(-90*time.Minute))
			writeSessionAt(t, dir, "previous", true, tc.crashText, now.Add(-time.Hour))
			writeSessionAt(t, dir, "current", true, "", now)

			require.NoError(t, DiscardLatestUnclean(dir, "current", tc.since))
			reports, err := Collect(dir, "current")
			require.NoError(t, err)
			var left []string
			for _, r := range reports {
				left = append(left, r.SessionID)
			}
			require.ElementsMatch(t, tc.left, left)
			require.FileExists(t, filepath.Join(dir, "current.running"))
		})
	}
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
