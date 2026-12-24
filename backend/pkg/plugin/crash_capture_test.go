package plugin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/telemetry/crashcapture"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdkcrash "github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
)

const crashFixtureTrace = `panic: secret-customer-cluster failed

goroutine 1 [running]:
github.com/omniviewdev/omniview/backend/pkg/plugin.Do(...)
	/src/plugin.go:12 +0x1d
main.main()
	/src/main.go:5 +0x1d
`

func writePluginCrashFixture(t *testing.T, pm *pluginManager, pluginID, session string) {
	t.Helper()
	writePluginSession(t, pm, pluginID, session, crashFixtureTrace)
}

// writePluginSession leaves the files of an ended session; with no text it is an unclean exit, as of a plugin killed by the host.
func writePluginSession(t *testing.T, pm *pluginManager, pluginID, session, text string) {
	t.Helper()
	dir, err := crashcapture.PluginDir(pm.stateRoot.ResolvePath(""), pluginID)
	require.NoError(t, err)
	meta, err := json.Marshal(sdkcrash.Meta{
		SessionID: session, Service: "omniview.plugin." + pluginID, PluginID: pluginID, AppVersion: "1.0.0",
		StartTime: time.Now().Add(-time.Hour).UTC(), OS: "linux", Arch: "amd64", PID: 2147483646, Mode: "file",
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, session+".json"), meta, 0o600))
	if text != "" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, session+".crash"), []byte(text), 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, session+".running"), []byte("2147483646\n"), 0o600))
}

func crashingManager(t *testing.T, id string) *pluginManager {
	t.Helper()
	pm := newTestManager(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the fallback retry returns immediately
	pm.ctx = ctx
	record := plugintypes.NewPluginRecord(id, config.PluginMeta{ID: id}, lifecycle.PhaseRunning)
	record.Backend = &exitedBackend{}
	pm.records[id] = record
	return pm
}

func crashSpans(recorder *tracetest.SpanRecorder) []sdktrace.ReadOnlySpan {
	var out []sdktrace.ReadOnlySpan
	for _, s := range recorder.Ended() {
		if s.Name() == "plugin.Crash" {
			out = append(out, s)
		}
	}
	return out
}

func TestPluginCrashEnvNamesThePluginCrashDirectory(t *testing.T) {
	pm := newTestManager(t)
	env := pm.pluginCrashEnv("alpha")
	want := filepath.Join(pm.stateRoot.ResolvePath(""), "telemetry", "crashes", "plugins", "alpha")
	require.Equal(t, []string{"OMNIVIEW_CRASH_DIR=" + want}, env)
	info, err := os.Stat(want)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	require.Nil(t, pm.pluginCrashEnv("../escape"))
}

func TestStderrRingKeepsTheLast64KiB(t *testing.T) {
	ring := newStderrRing()
	require.Empty(t, ring.Tail())

	_, _ = ring.Write([]byte("first\n"))
	require.Equal(t, "first\n", ring.Tail())

	var all strings.Builder
	all.WriteString("first\n")
	for i := 0; i < 50; i++ {
		line := strings.Repeat(string(rune('a'+i%26)), 4000) + "\n"
		all.WriteString(line)
		n, err := ring.Write([]byte(line))
		require.NoError(t, err)
		require.Equal(t, len(line), n)
	}
	want := all.String()
	require.Equal(t, want[len(want)-stderrRingSize:], ring.Tail())

	big := strings.Repeat("x", stderrRingSize+10) + "END"
	_, _ = ring.Write([]byte(big))
	require.Equal(t, big[len(big)-stderrRingSize:], ring.Tail(), "one write larger than the ring")
	require.Len(t, ring.Tail(), stderrRingSize)
	require.Empty(t, (*stderrRing)(nil).Tail())
}

func TestStderrRingKeepsAWriteThatEndsAtTheEndOfTheBuffer(t *testing.T) {
	ring := newStderrRing()
	half := strings.Repeat("a", stderrRingSize/2)
	rest := strings.Repeat("b", stderrRingSize-len(half))
	_, _ = ring.Write([]byte(half))
	_, _ = ring.Write([]byte(rest))
	require.Equal(t, half+rest, ring.Tail())
}

func TestHandlePluginCrashRecordsReportOnce(t *testing.T) {
	recorder := recordLifecycleSpans(t)
	pm := crashingManager(t, "crashy")
	writePluginCrashFixture(t, pm, "crashy", "sess1")

	pm.reportCrash("crashy")
	spans := crashSpans(recorder)
	require.Len(t, spans, 1)
	attrs := map[string]string{}
	for _, kv := range spans[0].Attributes() {
		attrs[string(kv.Key)] = kv.Value.String()
		require.NotContains(t, kv.Value.String(), "secret-customer-cluster", "no crash text on the span")
	}
	require.Equal(t, "panic", attrs["exit_class"], "the report's class replaces the exit status")
	require.Equal(t, "panic", attrs["omniview.crash.kind"])
	require.Len(t, attrs["omniview.crash.fingerprint"], 16)
	fingerprint := attrs["omniview.crash.fingerprint"]

	// A second report of the process while the plugin is recovering is the same crash.
	pm.reportCrash("crashy")
	require.Len(t, crashSpans(recorder), 1)

	// The same report is not recorded again by the next crash of the plugin, nor by the next start.
	pm.records["crashy"].Phase = lifecycle.PhaseRunning
	pm.reportCrash("crashy")
	spans = crashSpans(recorder)
	require.Len(t, spans, 2)
	for _, kv := range spans[1].Attributes() {
		require.NotEqual(t, "omniview.crash.fingerprint", string(kv.Key))
		require.NotEqual(t, fingerprint, kv.Value.String())
	}
	exit, _ := lifecycleSpanAttr(spans[1], "exit_class")
	require.Equal(t, "exited", exit.AsString())
}

func TestHandlePluginCrashWithoutReportKeepsExitStatusClass(t *testing.T) {
	recorder := recordLifecycleSpans(t)
	pm := crashingManager(t, "old")
	ring := pm.newStderrRing("old")
	_, _ = ring.Write([]byte("fatal error: out of memory\n"))

	pm.reportCrash("old")

	spans := crashSpans(recorder)
	require.Len(t, spans, 1)
	exit, _ := lifecycleSpanAttr(spans[0], "exit_class")
	require.Equal(t, "exited", exit.AsString())
	_, hasFingerprint := lifecycleSpanAttr(spans[0], "omniview.crash.fingerprint")
	require.False(t, hasFingerprint)
}

func sessionFiles(t *testing.T, pm *pluginManager, pluginID string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(pm.stateRoot.ResolvePath(""), "telemetry", "crashes", "plugins", pluginID))
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// A plugin the host kills itself leaves a session with no crash text; it is removed, and nothing records it.
func TestHostStopOfPluginDropsUncleanSession(t *testing.T) {
	recorder := recordLifecycleSpans(t)
	pm := newTestManager(t)
	writePluginSession(t, pm, "stopped", "unclean1", "")
	writePluginSession(t, pm, "stopped", "panicked1", crashFixtureTrace)
	record := plugintypes.NewPluginRecord("stopped", config.PluginMeta{ID: "stopped"}, lifecycle.PhaseRunning)
	record.Backend = &exitedBackend{}

	require.NoError(t, pm.shutdownBackend(context.Background(), "stopped", record))

	for _, name := range sessionFiles(t, pm, "stopped") {
		require.NotContains(t, name, "unclean1")
	}
	require.Contains(t, strings.Join(sessionFiles(t, pm, "stopped"), " "), "panicked1.crash", "crash text is kept")
	require.Empty(t, crashSpans(recorder))
}

// A plugin that died by its own exit, with a marker and no crash text, is recorded by the live path with the exit-status class.
func TestHandlePluginCrashRecordsUncleanSessionOfUnexpectedExit(t *testing.T) {
	recorder := recordLifecycleSpans(t)
	pm := crashingManager(t, "died")
	writePluginSession(t, pm, "died", "unclean1", "")

	pm.reportCrash("died")

	spans := crashSpans(recorder)
	require.Len(t, spans, 1)
	exit, _ := lifecycleSpanAttr(spans[0], "exit_class")
	require.Equal(t, "exited", exit.AsString())
	kind, _ := lifecycleSpanAttr(spans[0], "omniview.crash.kind")
	require.Equal(t, "unclean_exit", kind.AsString())
}

// An earlier unrecorded report is an event of its own; the crash being handled keeps its plugin.Crash span, and none is a second span.
func TestHandlePluginCrashRecordsEarlierReportAsEvent(t *testing.T) {
	recorder := recordLifecycleSpans(t)
	pm := crashingManager(t, "crashy")
	sink := &logtest.RecordingSink{}
	pm.logger = logging.New(logging.Config{Name: "plugins", Backend: logging.NewSinkBackend(sink), Level: logging.NewLevelController(logging.LevelDebug)})
	writePluginCrashFixture(t, pm, "crashy", "sess1")
	writePluginCrashFixture(t, pm, "crashy", "sess2")

	pm.reportCrash("crashy")

	require.Len(t, crashSpans(recorder), 1)
	var events int
	for _, r := range sink.Records() {
		fields := map[string]any{}
		for _, f := range r.Fields {
			fields[f.Key] = f.Value
		}
		if fields["event"] != telemetrykeys.EventPluginCrashCollected {
			continue
		}
		events++
		require.Equal(t, logging.LevelError, r.Level)
		require.Equal(t, "crashy", fields["plugin_id"])
		require.Equal(t, "panic", fields["omniview.crash.kind"])
	}
	require.Equal(t, 1, events)
}
