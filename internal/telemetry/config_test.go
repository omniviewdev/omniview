package telemetry

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func TestDefaultDevConfig(t *testing.T) {
	cfg := DefaultConfig(true)
	assert.False(t, cfg.Exporting())
	assert.True(t, cfg.Traces)
	assert.True(t, cfg.Metrics)
	assert.True(t, cfg.LogsShip)
	assert.Equal(t, "debug", cfg.LogsShipLevel)
	assert.True(t, cfg.Profiling)
	assert.Equal(t, "localhost:4318", cfg.OTLPEndpoint)
	assert.Equal(t, "otlp", cfg.LogFormat)
	assert.Equal(t, "localhost:4040", cfg.PyroscopeEndpoint)
}

func TestDefaultProdConfig(t *testing.T) {
	cfg := DefaultConfig(false)
	assert.False(t, cfg.Exporting())
	assert.True(t, cfg.Traces)
	assert.True(t, cfg.Metrics)
	assert.True(t, cfg.LogsShip)
	assert.Equal(t, "warn", cfg.LogsShipLevel)
	assert.False(t, cfg.Profiling)
	assert.Empty(t, cfg.OTLPEndpoint)
	assert.Equal(t, "otlp", cfg.LogFormat)
	assert.Empty(t, cfg.PyroscopeEndpoint)
}

func TestSettingsOverlay(t *testing.T) {
	cfg := DefaultConfig(false).WithSettings(map[string]any{
		"level":           "all",
		"endpoint":        "https://otel.example/otlp",
		"endpoint_header": "Authorization: Bearer secret",
		"profiling":       true,
		"deployment_tag":  "lab-1",
	})
	assert.Equal(t, privacy.LevelAll, cfg.UserLevel)
	assert.Equal(t, "https://otel.example/otlp", cfg.OTLPEndpoint)
	assert.Equal(t, "Authorization", cfg.AuthHeader)
	assert.Equal(t, "Bearer secret", cfg.AuthValue)
	assert.True(t, cfg.Profiling)
	assert.Equal(t, "lab-1", cfg.ClientID)
	assert.True(t, cfg.Traces && cfg.Metrics && cfg.LogsShip, "the level, not a toggle, decides which signals go")

	cleared := cfg.WithSettings(map[string]any{"endpoint_header": ""})
	assert.Empty(t, cleared.AuthHeader)
	assert.Empty(t, cleared.AuthValue)

	kept := cfg.WithSettings(map[string]any{"endpoint_header": "no colon"})
	assert.Equal(t, "Authorization", kept.AuthHeader, "a header the settings would refuse changes nothing")
}

func TestParseEndpointHeader(t *testing.T) {
	for _, tc := range []struct {
		in          string
		name, value string
		ok          bool
	}{
		{"", "", "", true},
		{"  ", "", "", true},
		{"Authorization: Bearer abc", "Authorization", "Bearer abc", true},
		{"X-Api-Key:abc:def", "X-Api-Key", "abc:def", true},
		{"no colon", "", "", false},
		{"Bad Name: v", "", "", false},
		{"Authorization:", "", "", false},
		{"Authorization: a\nb", "", "", false},
		{"Content-Type: text/plain", "", "", false},
	} {
		name, value, err := ParseEndpointHeader(tc.in)
		if !tc.ok {
			require.Error(t, err, tc.in)
			continue
		}
		require.NoError(t, err, tc.in)
		assert.Equal(t, tc.name, name, tc.in)
		assert.Equal(t, tc.value, value, tc.in)
	}
	assert.Equal(t, "Authorization: v", FormatEndpointHeader("", "v"))
	assert.Equal(t, "X-Key: v", FormatEndpointHeader("X-Key", "v"))
	assert.Empty(t, FormatEndpointHeader("X-Key", ""))
}

func TestIsValidDeploymentTag(t *testing.T) {
	for _, ok := range []string{"", "a", "lab-1", "abcdefghijklmnopqrstuvwxyz012345"} {
		assert.True(t, IsValidDeploymentTag(ok), ok)
	}
	for _, bad := range []string{"Lab", "a_b", "a.b", "abcdefghijklmnopqrstuvwxyz0123456", "a b"} {
		assert.False(t, IsValidDeploymentTag(bad), bad)
	}
}

func TestAReleaseBuildCarriesNoCollectorOrProfilerEndpoint(t *testing.T) {
	cfg := DefaultConfig(false)
	assert.Empty(t, cfg.OTLPEndpoint)
	assert.Empty(t, cfg.PyroscopeEndpoint)
	assert.Empty(t, cfg.LokiEndpoint)
	assert.Empty(t, cfg.OTLPLogEndpoint)
}
