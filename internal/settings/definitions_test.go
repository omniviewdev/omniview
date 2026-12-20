package categories

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/plugin-sdk/settings"
)

func TestDefinitionsUseModeSpecificTelemetryDefaults(t *testing.T) {
	for _, isDev := range []bool{false, true} {
		var definition settings.Category
		categories := Definitions(isDev)
		var ids []string
		for _, category := range categories {
			ids = append(ids, category.ID)
			if category.ID == "telemetry" {
				definition = category
			}
		}
		require.Subset(t, ids, []string{"general", "appearance", "terminal", "editor", "developer", "telemetry"})
		defaults := telemetry.DefaultConfig(isDev)
		expected := map[string]any{
			"level": "local", "endpoint": defaults.OTLPEndpoint, "endpoint_header": "",
			"profiling": defaults.Profiling, "crash_auto_send": false, "deployment_tag": "",
		}
		require.Len(t, definition.Settings, len(expected), "the telemetry settings are the collapsed set (plan 01 §2.3)")
		for id, want := range expected {
			assert.Equal(t, want, definition.Settings[id].Default, "mode=%v, setting=%s", isDev, id)
			assert.False(t, definition.Settings[id].DevOnly, "mode=%v setting=%s", isDev, id)
		}
		assert.Equal(t, "Privacy & diagnostics", definition.Label)
	}
}

func TestTelemetryLevelSetting(t *testing.T) {
	setting := Telemetry.Settings["level"]
	assert.Equal(t, settings.Text, setting.Type)
	var values []string
	for _, option := range setting.Options {
		value, _ := option.Value.(string)
		values = append(values, value)
		assert.NotEmpty(t, option.Label)
	}
	assert.Equal(t, []string{"off", "local", "crash", "error", "all"}, values)
	for _, value := range values {
		assert.True(t, setting.Validation(value).Valid, value)
	}
	for _, value := range []any{"", "ALL", "everything", true, nil} {
		assert.False(t, setting.Validation(value).Valid, "expected invalid: %v", value)
	}
}

func TestTelemetryEndpointHeaderSetting(t *testing.T) {
	setting := Telemetry.Settings["endpoint_header"]
	assert.Equal(t, settings.Password, setting.Type)
	assert.True(t, setting.Sensitive)
	for _, value := range []any{"", "Authorization: Bearer secret", "X-Api-Key: secret"} {
		assert.True(t, setting.Validation(value).Valid, "expected valid: %v", value)
	}
	for _, value := range []any{"secret", "Bad Header: secret", "Authorization: secret\nvalue", "Content-Type: secret", true} {
		result := setting.Validation(value)
		assert.False(t, result.Valid, "expected invalid: %v", value)
		assert.NotContains(t, result.Message, "secret")
	}
}

func TestTelemetryDeploymentTagSetting(t *testing.T) {
	setting := Telemetry.Settings["deployment_tag"]
	assert.Equal(t, settings.Text, setting.Type)
	assert.Empty(t, setting.Default)
	assert.True(t, setting.RequiresRestart)
	for _, value := range []any{"", "site-1", strings.Repeat("a", 32)} {
		assert.True(t, setting.Validation(value).Valid, "expected valid: %v", value)
	}
	for _, value := range []any{nil, true, "Site-1", "site_1", "site.example", strings.Repeat("a", 33)} {
		assert.False(t, setting.Validation(value).Valid, "expected invalid: %v", value)
	}
}

func TestMigrateTelemetryValues(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   map[string]any
		want map[string]any
	}{
		{"nothing stored stays as it is", map[string]any{}, nil},
		{"new keys alone stay as they are", map[string]any{"level": "error", "profiling": true}, nil},
		{"off is local", map[string]any{"enabled": false, "traces": true}, map[string]any{"level": "local"}},
		{"on without an endpoint is local", map[string]any{"enabled": true}, map[string]any{"level": "local"}},
		{
			"on with an OTLP endpoint is all, with its endpoint and header",
			map[string]any{"enabled": true, "endpoint_otlp": "https://otel.example", "auth_header": "X-Key", "auth_value": "secret", "logs_ship_level": "info"},
			map[string]any{"level": "all", "endpoint": "https://otel.example", "endpoint_header": "X-Key: secret"},
		},
		{
			"an auth value with no header name uses Authorization",
			map[string]any{"enabled": true, "endpoint_otlp": "localhost:4318", "auth_value": "Bearer t"},
			map[string]any{"level": "all", "endpoint": "localhost:4318", "endpoint_header": "Authorization: Bearer t"},
		},
		{
			"a header the new setting refuses is dropped",
			map[string]any{"enabled": true, "endpoint_otlp": "localhost:4318", "auth_header": "Content-Type", "auth_value": "x"},
			map[string]any{"level": "all", "endpoint": "localhost:4318"},
		},
		{
			"Loki only is local, and its secrets go",
			map[string]any{"enabled": true, "logs_format": "loki", "endpoint_loki": "https://loki.example", "loki_auth_value": "secret"},
			map[string]any{"level": "local"},
		},
		{"a client id becomes the deployment tag", map[string]any{"client_id": "Lab-1"}, map[string]any{"level": "local", "deployment_tag": "lab-1"}},
		{"a client id that is no tag is dropped", map[string]any{"client_id": "lab.example_1"}, map[string]any{"level": "local"}},
		{"profiling is kept", map[string]any{"enabled": false, "profiling": true}, map[string]any{"level": "local", "profiling": true}},
		{"a level already chosen wins", map[string]any{"enabled": true, "endpoint_otlp": "x:1", "level": "crash"}, map[string]any{"level": "crash"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := MigrateTelemetryValues(tc.in)
			if tc.want == nil {
				assert.False(t, changed)
				assert.Equal(t, tc.in, got)
				return
			}
			assert.True(t, changed)
			assert.Equal(t, tc.want, got)
			again, changedAgain := MigrateTelemetryValues(got)
			assert.False(t, changedAgain, "the migration runs once")
			assert.Equal(t, got, again)
			for _, value := range got {
				assert.NotEqual(t, "secret", value, "no legacy secret is kept on its own")
			}
		})
	}
}

func TestProfilingDefinitionsRemainVisibleInEveryBuild(t *testing.T) {
	for _, isDev := range []bool{false, true} {
		var developer settings.Category
		for _, category := range Definitions(isDev) {
			if category.ID == "developer" {
				developer = category
			}
		}
		enabled := developer.Settings["pprof_enabled"]
		assert.Equal(t, settings.Toggle, enabled.Type)
		assert.Equal(t, false, enabled.Default)
		assert.False(t, enabled.DevOnly)
		assert.True(t, enabled.RequiresRestart)
		pluginEnabled := developer.Settings["plugin_pprof_enabled"]
		assert.Equal(t, settings.Toggle, pluginEnabled.Type)
		assert.Equal(t, false, pluginEnabled.Default)
		assert.False(t, pluginEnabled.DevOnly)
		assert.True(t, pluginEnabled.RequiresRestart)
		port := developer.Settings["pprof_port"]
		assert.Equal(t, settings.Integer, port.Type)
		assert.Equal(t, 6060, port.Default)
		assert.False(t, port.DevOnly)
		assert.True(t, port.RequiresRestart)
	}
}

func TestProfilingPortValidation(t *testing.T) {
	port := Developer.Settings["pprof_port"]
	for _, value := range []any{0, 6060, 65535, float64(0), float64(6060), float64(65535)} {
		assert.True(t, port.Validation(value).Valid, "expected valid: %v", value)
	}
	for _, value := range []any{-1, 65536, -0.5, 6060.5, math.NaN(), math.Inf(1), math.Inf(-1), "6060", true, nil} {
		assert.False(t, port.Validation(value).Valid, "expected invalid: %v", value)
	}
}

func TestShellIntegrationIsAToggleOfTheTerminalThatIsOnByDefault(t *testing.T) {
	setting, ok := Terminal.Settings["shellIntegration"]
	require.True(t, ok, "the terminal category declares the opt-out of the shell integration")
	assert.Equal(t, "shellIntegration", setting.ID)
	assert.Equal(t, settings.Toggle, setting.Type)
	assert.Equal(t, true, setting.Default, "the integration is on until the user turns it off")
}
