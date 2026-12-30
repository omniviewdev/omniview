package telemetry

import (
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"

	"github.com/omniviewdev/omniview/internal/telemetry/crashcapture"
	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// recordedLogs is a log exporter that keeps the records it is given.
type recordedLogs struct {
	mu      sync.Mutex
	records []sdklog.Record
}

func (r *recordedLogs) Export(_ context.Context, records []sdklog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range records {
		r.records = append(r.records, records[i].Clone())
	}
	return nil
}
func (r *recordedLogs) Shutdown(context.Context) error   { return nil }
func (r *recordedLogs) ForceFlush(context.Context) error { return nil }

// events are the kept records that carry an event name (the service's own log shipping
// sends plain lines to the same exporter).
func (r *recordedLogs) events() []sdklog.Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []sdklog.Record
	for i := range r.records {
		if r.records[i].EventName() != "" {
			out = append(out, r.records[i])
		}
	}
	return out
}

func startEventService(t *testing.T, level privacy.Level) (*Service, *recordedLogs, logging.Logger, string) {
	t.Helper()
	t.Cleanup(resetGlobalOTel)
	logDir := t.TempDir()
	svc := New(Config{UserLevel: level, Traces: true, OTLPEndpoint: "localhost:4318"}, "test", "abc", "2026-01-01", true, logDir)
	svc.SetHubDir(t.TempDir())
	require.NoError(t, svc.Init(context.Background()))
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	require.NotNil(t, svc.Hub())
	uploaded := &recordedLogs{}
	svc.switchableLogExp.Swap(uploaded)
	log := logging.New(logging.Config{
		Name: "test", Backend: NewZapBackend(svc.ZapLogger()), Level: logging.NewLevelController(logging.LevelDebug),
	})
	return svc, uploaded, log, logDir
}

func storedEvents(t *testing.T, svc *Service) []store.LogResult {
	t.Helper()
	require.NoError(t, svc.Hub().Flush(context.Background()))
	out, err := svc.Hub().Store().Logs(context.Background(), store.LogQuery{EventsOnly: true})
	require.NoError(t, err)
	return out
}

func attrMap(lr *logspb.LogRecord) map[string]string {
	out := map[string]string{}
	for _, kv := range lr.GetAttributes() {
		out[kv.GetKey()] = kv.GetValue().GetStringValue()
	}
	return out
}

func crashEventFields(extra ...any) []any {
	return append([]any{
		"event", telemetrykeys.EventCrashCollected,
		string(telemetrykeys.AttrCrashKind), "panic",
		string(telemetrykeys.AttrExitClass), "panic",
		string(telemetrykeys.AttrCrashFingerprint), "0123456789abcdef",
	}, extra...)
}

func TestDeclaredEventBecomesOneLogRecordWithTraceAndDeclaredAttributes(t *testing.T) {
	svc, _, log, _ := startEventService(t, privacy.LevelLocal)
	ctx, span := otel.Tracer("test").Start(context.Background(), "host.work")
	defer span.End()

	log.Errorw(ctx, "crash collected", crashEventFields("not.declared", "secret", "connection_id", "prod-eu")...)

	got := storedEvents(t, svc)
	require.Len(t, got, 1)
	rec := got[0].Record
	assert.Equal(t, telemetrykeys.EventCrashCollected, rec.GetEventName())
	assert.Equal(t, logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, rec.GetSeverityNumber(), "severity follows the registry level")
	sc := span.SpanContext()
	assert.Equal(t, sc.TraceID().String(), hex.EncodeToString(rec.GetTraceId()))
	assert.Equal(t, sc.SpanID().String(), hex.EncodeToString(rec.GetSpanId()))
	assert.Equal(t, map[string]string{
		"omniview.crash.kind": "panic", "exit_class": "panic", "omniview.crash.fingerprint": "0123456789abcdef",
	}, attrMap(rec), "only the attributes the registry declares for the event")
	assert.Equal(t, "crash collected", rec.GetBody().GetStringValue(), "the body stays in the local store")
	assert.Equal(t, uint64(2), svc.Hub().Status().Dropped[hub.DropUndeclaredEventAttribute], "the undeclared attributes are counted")
}

func TestUndeclaredEventIsDroppedAndCounted(t *testing.T) {
	svc, uploaded, log, _ := startEventService(t, privacy.LevelAll)

	log.Errorw(context.Background(), "made up", "event", "not.in.the.registry", "k", "v")

	assert.Empty(t, storedEvents(t, svc))
	assert.Empty(t, uploaded.events())
	assert.Equal(t, uint64(1), svc.Hub().Status().Dropped[hub.DropUndeclaredEvent])
}

func TestLinesWithoutAnEventAreNotEvents(t *testing.T) {
	svc, uploaded, log, logDir := startEventService(t, privacy.LevelAll)

	log.Infow(context.Background(), "plain line", "pluginID", "kubernetes")
	log.Errorw(context.Background(), "event of another kind", "event", map[string]string{"who": "audit"})
	require.NoError(t, log.Sync(context.Background()))

	assert.Empty(t, storedEvents(t, svc))
	assert.Empty(t, uploaded.events())
	assert.Empty(t, svc.Hub().Status().Dropped, "nothing is counted for a line that is not an event")
	raw, err := os.ReadFile(filepath.Join(logDir, "omniview.log"))
	require.NoError(t, err)
	assert.Contains(t, string(raw), "plain line", "the file core still gets the line")
}

func TestEventStillReachesTheLogFile(t *testing.T) {
	_, _, log, logDir := startEventService(t, privacy.LevelLocal)
	log.Errorw(context.Background(), "crash collected", crashEventFields()...)
	require.NoError(t, log.Sync(context.Background()))
	raw, err := os.ReadFile(filepath.Join(logDir, "omniview.log"))
	require.NoError(t, err)
	assert.Contains(t, string(raw), "crash collected")
}

func TestEventUploadFollowsTheConsentLevel(t *testing.T) {
	infoEvent := []any{"event", telemetrykeys.EventNativeLaunchFailed, "error_class", "exec", "stage", "start"}
	for _, tc := range []struct {
		level privacy.Level
		want  []string
	}{
		{privacy.LevelLocal, nil},
		{privacy.LevelError, []string{telemetrykeys.EventCrashCollected}},
		{privacy.LevelAll, []string{telemetrykeys.EventCrashCollected, telemetrykeys.EventNativeLaunchFailed}},
	} {
		t.Run(string(tc.level), func(t *testing.T) {
			svc, uploaded, log, _ := startEventService(t, tc.level)
			log.Errorw(context.Background(), "crash collected", crashEventFields("not.declared", "secret")...)
			log.Infow(context.Background(), "launch failed", infoEvent...)

			// Local storage is the same at every level the hub stores.
			assert.Len(t, storedEvents(t, svc), 2)
			require.Eventually(t, func() bool {
				_ = svc.Hub().Flush(context.Background())
				return len(uploaded.events()) >= len(tc.want)
			}, 5*time.Second, 10*time.Millisecond)
			var names []string
			for _, r := range uploaded.events() {
				names = append(names, r.EventName())
				assert.Equal(t, attribute.EMPTY, r.Body().Type(), "the body never leaves the machine")
				r.WalkAttributes(func(kv attribute.KeyValue) bool {
					assert.NotEqual(t, "not.declared", string(kv.Key))
					return true
				})
			}
			assert.ElementsMatch(t, tc.want, names)
		})
	}
}

func TestCrashEventsShareRecoveryContext(t *testing.T) {
	svc, _, log, _ := startEventService(t, privacy.LevelLocal)

	crashcapture.Emit(log, []*crash.Report{
		{Kind: crash.KindUncleanExit, ExitClass: "unclean_exit", Fingerprint: "aaaaaaaaaaaaaaaa"},
		{Kind: crash.KindPanic, ExitClass: "panic", Fingerprint: "bbbbbbbbbbbbbbbb"},
	})
	crashcapture.LogPluginCrash(log, "kubernetes", crashcapture.Outcome{Kind: crash.KindPanic, ExitClass: "panic", Fingerprint: "cccccccccccccccc"})
	health := svc.StartWebviewHealth(nil)
	health.ProcessFailed(1)
	health.Unresponsive()

	names := map[string]int{}
	events := storedEvents(t, svc)
	for _, r := range events {
		names[r.Record.GetEventName()]++
		assert.Equal(t, logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, r.Record.GetSeverityNumber())
	}
	assert.Equal(t, map[string]int{
		telemetrykeys.EventAppUncleanExit:           1,
		telemetrykeys.EventCrashCollected:           2,
		telemetrykeys.EventPluginCrashCollected:     1,
		telemetrykeys.EventWebviewProcessTerminated: 1,
		telemetrykeys.EventWebviewUnresponsive:      1,
	}, names)
	spans, err := svc.Hub().Store().Spans(context.Background(), store.SpanQuery{Full: true, Name: telemetrykeys.SpanAppStartupPhase})
	require.NoError(t, err)
	require.Len(t, spans, 1)
	for _, r := range events {
		switch r.Record.GetEventName() {
		case telemetrykeys.EventAppUncleanExit, telemetrykeys.EventCrashCollected:
			require.NotEmpty(t, r.Record.GetTraceId())
			require.Equal(t, spans[0].Span.GetTraceId(), r.Record.GetTraceId())
			require.Equal(t, spans[0].Span.GetSpanId(), r.Record.GetSpanId())
		}
	}
}

func TestEventsAreNotStoredAtLevelOff(t *testing.T) {
	svc, uploaded, log, _ := startEventService(t, privacy.LevelOff)
	log.Errorw(context.Background(), "crash collected", crashEventFields()...)
	assert.Empty(t, storedEvents(t, svc))
	assert.Empty(t, uploaded.events())
	assert.Equal(t, uint64(1), svc.Hub().Status().Dropped[hub.DropLevelOff])
}
