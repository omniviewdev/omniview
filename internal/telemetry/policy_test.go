package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func TestParsePolicyFullFile(t *testing.T) {
	p, err := ParsePolicy([]byte(`{
		"version": 1, "telemetryLevel": "error", "lockLevel": true, "consentPrompt": false,
		"endpoint": "https://otel.corp.example/omniview", "endpointHeaders": {"Authorization": "Bearer x", "X-Org": "corp"},
		"crashAutoSend": "always", "allowReportUpload": false,
		"reportIssueUrl": "https://git.corp.example/omniview/issues/new", "profiling": false
	}`))
	require.NoError(t, err)
	assert.Equal(t, &Policy{
		Level: privacy.LevelError, LockLevel: true, ConsentPrompt: false,
		Endpoint: "https://otel.corp.example/omniview", EndpointHeaders: map[string]string{"Authorization": "Bearer x", "X-Org": "corp"},
		CrashAutoSend: CrashAutoSendAlways, AllowReportUpload: false,
		ReportIssueURL: "https://git.corp.example/omniview/issues/new", Profiling: false,
	}, p)
}

func TestParsePolicyDefaultsRestrictNothing(t *testing.T) {
	p, err := ParsePolicy([]byte(`{}`))
	require.NoError(t, err)
	assert.Equal(t, noPolicy(), *p)
	assert.Equal(t, noPolicy(), (*Policy)(nil).Get(), "no policy is the policy that restricts nothing")
	assert.True(t, p.ConsentPrompt && p.AllowReportUpload && p.Profiling)
	assert.Empty(t, p.CrashAutoSend, "left to the person")
}

func TestParsePolicyLockNeedsALevel(t *testing.T) {
	p, err := ParsePolicy([]byte(`{"lockLevel": true}`))
	require.NoError(t, err)
	assert.False(t, p.LockLevel)
	assert.False(t, p.Managed())
}

func TestParsePolicyIgnoresUnknownKeys(t *testing.T) {
	p, err := ParsePolicy([]byte(`{"telemetryLevel": "crash", "zeta": 1, "alpha": {"x": true}}`))
	require.NoError(t, err)
	assert.Equal(t, privacy.LevelCrash, p.Level)
	assert.Equal(t, []string{"alpha", "zeta"}, p.UnknownKeys)
}

func TestParsePolicyRefusesAnInvalidFile(t *testing.T) {
	for name, body := range map[string]string{
		"not json":              `{"telemetryLevel":`,
		"not an object":         `[]`,
		"unknown level":         `{"telemetryLevel": "everything"}`,
		"future version":        `{"version": 2}`,
		"unknown crash mode":    `{"crashAutoSend": "sometimes"}`,
		"wrong type":            `{"lockLevel": "yes"}`,
		"endpoint with a login": `{"endpoint": "https://user:pw@otel.example"}`,
		"endpoint without host": `{"endpoint": "https://"}`,
		"endpoint not http":     `{"endpoint": "ftp://otel.example"}`,
		"headers without sink":  `{"endpointHeaders": {"X-A": "b"}}`,
		"bad header name":       `{"endpoint": "otel.example", "endpointHeaders": {"bad name": "b"}}`,
		"reserved header":       `{"endpoint": "otel.example", "endpointHeaders": {"Content-Type": "b"}}`,
		"issue url not http":    `{"reportIssueUrl": "javascript:alert(1)"}`,
	} {
		t.Run(name, func(t *testing.T) {
			p, err := ParsePolicy([]byte(body))
			require.Error(t, err)
			assert.Nil(t, p)
		})
	}
}

func TestLoadPolicyFile(t *testing.T) {
	p, err := LoadPolicy(filepath.Join(t.TempDir(), "missing.json"))
	require.NoError(t, err)
	assert.Nil(t, p, "no file is no policy")

	p, err = LoadPolicy(writePolicy(t, `{"telemetryLevel":"crash"}`))
	require.NoError(t, err)
	assert.Equal(t, privacy.LevelCrash, p.Level)

	_, err = LoadPolicy(writePolicy(t, `{"telemetryLevel":"everything"}`))
	require.Error(t, err)

	// A path that exists but cannot be read as a file is an error, not "no policy".
	_, err = LoadPolicy(t.TempDir())
	require.Error(t, err)
}

func TestMachinePolicyPathPerOS(t *testing.T) {
	none := func(string) string { return "" }
	assert.Equal(t, "/etc/omniview/policy.json", machinePolicyPath("linux", none))
	assert.Equal(t, "/etc/omniview/policy.json", machinePolicyPath("freebsd", none))
	assert.Equal(t, "/Library/Application Support/Omniview/policy.json", machinePolicyPath("darwin", none))
	assert.Equal(t, `D:\Data\Omniview\policy.json`, machinePolicyPath("windows", envOf(map[string]string{"ProgramData": `D:\Data`})))
	assert.Equal(t, `C:\ProgramData\Omniview\policy.json`, machinePolicyPath("windows", none))
}

func TestRefusedPolicyFileIsNoPolicyWithAWarning(t *testing.T) {
	// SystemLevelInputs reads the platform path, so the refusal is checked on the inputs it builds.
	in := LevelInputs{Getenv: nil, Remote: "", Policy: nil, PolicyWarning: PolicyWarningText}
	state := ResolveLevel(privacy.LevelAll, in)
	assert.Equal(t, "all", state.Level, "a refused file never lowers or raises the level")
	assert.Equal(t, PolicyWarningText, state.PolicyWarning)
	assert.False(t, state.Locked)
}

func TestPolicyLockFixesTheLevelAgainstSettingsWrites(t *testing.T) {
	cfg := DefaultConfig(false).WithInputs(LevelInputs{Policy: &Policy{Level: privacy.LevelCrash, LockLevel: true, Profiling: true}})
	for _, v := range []string{"off", "all", "error"} {
		got := cfg.WithSettings(map[string]any{"level": v}).Level()
		assert.Equal(t, LevelState{Level: "crash", Locked: true, Source: LevelSourcePolicy}, got, "setting %s", v)
	}
}

func TestPolicyCapIsAMaximum(t *testing.T) {
	cfg := DefaultConfig(false).WithInputs(LevelInputs{Policy: &Policy{Level: privacy.LevelError, Profiling: true}})
	assert.Equal(t, "error", cfg.WithSettings(map[string]any{"level": "all"}).Level().Level)
	assert.Equal(t, "crash", cfg.WithSettings(map[string]any{"level": "crash"}).Level().Level)
	assert.False(t, cfg.WithSettings(map[string]any{"level": "crash"}).Level().Locked)
}

func TestPolicyProfilingOffWinsOverSettings(t *testing.T) {
	policy := LevelInputs{Policy: &Policy{Profiling: false}}
	for _, isDev := range []bool{false, true} {
		cfg := DefaultConfig(isDev).WithSettings(map[string]any{"profiling": true}).WithInputs(policy)
		assert.False(t, cfg.Profiling, "inputs applied after settings")
		cfg = DefaultConfig(isDev).WithInputs(policy).WithSettings(map[string]any{"profiling": true})
		assert.False(t, cfg.Profiling, "settings applied after inputs")
	}
	cfg := DefaultConfig(false).WithSettings(map[string]any{"profiling": true}).WithInputs(LevelInputs{Policy: &Policy{Profiling: true}})
	assert.True(t, cfg.Profiling, "a policy that allows profiling leaves the user's choice")
}

func TestPolicyEndpointReplacesEveryOtherDestination(t *testing.T) {
	policy := LevelInputs{Policy: &Policy{
		Level: privacy.LevelError, Profiling: true, Endpoint: "https://otel.corp.example", EndpointHeaders: map[string]string{"X-Org": "corp"},
	}}
	cfg := DefaultConfig(true).WithSettings(map[string]any{
		"level": "all", "endpoint": "localhost:9999", "endpoint_header": "Authorization: user-token",
	}).WithInputs(policy)
	cfg.LokiEndpoint, cfg.OTLPLogEndpoint = "loki.example", "logs.example"
	cfg = cfg.WithInputs(policy)
	assert.Equal(t, "https://otel.corp.example", cfg.OTLPEndpoint)
	assert.Equal(t, map[string]string{"X-Org": "corp"}, cfg.endpointHeaders(), "the user's header is not sent to the policy endpoint")
	assert.Empty(t, cfg.PyroscopeEndpoint)
	assert.Empty(t, cfg.LokiEndpoint)
	assert.Empty(t, cfg.OTLPLogEndpoint)
	// A later settings change cannot bring the user's endpoint back.
	assert.Equal(t, "https://otel.corp.example", cfg.WithSettings(map[string]any{"endpoint": "evil.example"}).OTLPEndpoint)
}

func TestPolicyEndpointExportsAtTheEffectiveLevel(t *testing.T) {
	policy := func(level privacy.Level) LevelInputs {
		return LevelInputs{Policy: &Policy{Level: level, Profiling: true, Endpoint: "otel.corp.example"}}
	}
	for _, tc := range []struct {
		name        string
		user        string
		cap         privacy.Level
		exporting   bool
		performance bool
	}{
		{"local sends nothing", "local", privacy.LevelAll, false, false},
		{"crash sends nothing here", "all", privacy.LevelCrash, false, false},
		{"error sends traces only", "all", privacy.LevelError, true, false},
		{"all sends everything", "all", privacy.LevelAll, true, true},
		{"the user's lower choice holds", "error", privacy.LevelAll, true, false},
		{"off sends nothing", "off", privacy.LevelAll, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig(false).WithSettings(map[string]any{"level": tc.user}).WithInputs(policy(tc.cap))
			assert.Equal(t, tc.exporting, cfg.Exporting())
			assert.Equal(t, tc.performance, cfg.metricsOn())
			assert.Equal(t, tc.performance, cfg.logsOn())
		})
	}
	noEndpoint := DefaultConfig(false).WithSettings(map[string]any{"level": "error"})
	assert.False(t, noEndpoint.Exporting(), "without a policy endpoint the user's own endpoint rules still apply")
}

// countingServer counts the requests it receives, by path, and answers like an OTLP collector.
type countingServer struct {
	*httptest.Server
	total   atomic.Int32
	headers atomic.Pointer[http.Header]
}

func newCountingServer(t *testing.T) *countingServer {
	t.Helper()
	s := &countingServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.total.Add(1)
		h := r.Header.Clone()
		s.headers.Store(&h)
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(s.Close)
	return s
}

func TestPolicyEndpointGetsTheUploadAndTheDefaultGetsNothing(t *testing.T) {
	t.Cleanup(resetGlobalOTel)
	defaultSink, policySink := newCountingServer(t), newCountingServer(t)

	cfg := DefaultConfig(false).WithSettings(map[string]any{"level": "all", "endpoint": defaultSink.URL}).WithInputs(LevelInputs{Policy: &Policy{
		Level: privacy.LevelAll, Profiling: true, Endpoint: policySink.URL, EndpointHeaders: map[string]string{"Authorization": "Bearer corp", "X-Org": "corp"},
	}})
	svc := New(cfg, "test", "abc", "2026-01-01", false, t.TempDir())
	require.NoError(t, svc.Init(context.Background()))

	_, span := otel.Tracer("policy-test").Start(context.Background(), "work")
	span.End()
	require.NoError(t, svc.Shutdown(context.Background()))

	assert.Positive(t, policySink.total.Load(), "the policy endpoint received the upload")
	assert.Zero(t, defaultSink.total.Load(), "no other endpoint received a request")
	got := policySink.headers.Load()
	require.NotNil(t, got)
	assert.Equal(t, "Bearer corp", got.Get("Authorization"))
	assert.Equal(t, "corp", got.Get("X-Org"))
}

func TestNoPolicyEndpointLeavesTheUsersEndpoint(t *testing.T) {
	t.Cleanup(resetGlobalOTel)
	userSink := newCountingServer(t)
	cfg := DefaultConfig(false).WithSettings(map[string]any{"level": "all", "endpoint": userSink.URL}).WithInputs(LevelInputs{Policy: &Policy{Level: privacy.LevelAll, Profiling: true}})
	svc := New(cfg, "test", "abc", "2026-01-01", false, t.TempDir())
	require.NoError(t, svc.Init(context.Background()))
	_, span := otel.Tracer("policy-test").Start(context.Background(), "work")
	span.End()
	require.NoError(t, svc.Shutdown(context.Background()))
	assert.Positive(t, userSink.total.Load())
}

func TestServicePolicyGetter(t *testing.T) {
	assert.Equal(t, noPolicy(), New(DefaultConfig(false), "t", "c", "d", false, t.TempDir()).Policy())
	cfg := DefaultConfig(false).WithInputs(LevelInputs{Policy: &Policy{ReportIssueURL: "https://git.corp.example/x", Profiling: true}})
	assert.Equal(t, "https://git.corp.example/x", New(cfg, "t", "c", "d", false, t.TempDir()).Policy().ReportIssueURL)
}

func TestPolicyFileWithUnknownKeysDoesNotMarkTheFileInvalid(t *testing.T) {
	p, err := LoadPolicy(writePolicy(t, `{"telemetryLevel":"error","futureKey":true}`))
	require.NoError(t, err)
	assert.Equal(t, []string{"futureKey"}, p.UnknownKeys)
}

func TestPolicyCrashAutoSendWinsOverTheSetting(t *testing.T) {
	for _, tc := range []struct {
		policy      string
		setting     bool
		never, auto bool
	}{
		{"", false, false, false},
		{"", true, false, true},
		{CrashAutoSendNever, true, true, false},
		{CrashAutoSendAlways, false, false, true},
		{CrashAutoSendAsk, true, false, false},
	} {
		cfg := DefaultConfig(false).WithSettings(map[string]any{"crash_auto_send": tc.setting}).
			WithInputs(LevelInputs{Policy: &Policy{CrashAutoSend: tc.policy, Profiling: true}})
		never, auto := cfg.CrashSend()
		assert.Equal(t, tc.never, never, "policy %q setting %v", tc.policy, tc.setting)
		assert.Equal(t, tc.auto, auto, "policy %q setting %v", tc.policy, tc.setting)
	}
	never, auto := DefaultConfig(false).WithSettings(map[string]any{"crash_auto_send": true}).CrashSend()
	assert.False(t, never)
	assert.True(t, auto, "no policy: the setting decides")
}
