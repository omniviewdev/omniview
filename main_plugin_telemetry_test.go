package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func TestPluginTelemetryStartupRespectsMasterSwitch(t *testing.T) {
	svc := telemetry.New(telemetry.Config{
		UserLevel: privacy.LevelLocal, Profiling: true, PyroscopeEndpoint: "http://profiles.example",
	}, "", "", "", false, t.TempDir())
	disabled, err := pluginTelemetryConfig(svc, "kubernetes")
	require.NoError(t, err)
	require.False(t, disabled.Enabled)
	require.Equal(t, "local", disabled.Level, "a plugin learns the level even when nothing is exported")
	require.Empty(t, disabled.OTLPEndpoint)
	require.Nil(t, disabled.Cleanup)

	// The running SDK has already seen the disabled value. A new launch is required.
	require.NoError(t, svc.ApplyConfig(context.Background(), telemetry.Config{
		UserLevel: privacy.LevelAll, Traces: true, OTLPEndpoint: "http://127.0.0.1:4318",
	}))
	restarted, err := pluginTelemetryConfig(svc, "kubernetes")
	require.NoError(t, err)
	require.True(t, restarted.Enabled)
	require.Equal(t, "all", restarted.Level)
	require.NotEmpty(t, restarted.OTLPEndpoint)
	require.NotEmpty(t, restarted.AuthToken)
	defer restarted.Cleanup()

	tracingDisabled := telemetry.New(telemetry.Config{UserLevel: privacy.LevelAll}, "", "", "", false, t.TempDir())
	noTrace, err := pluginTelemetryConfig(tracingDisabled, "kubernetes")
	require.NoError(t, err)
	require.False(t, noTrace.Enabled)
	require.Nil(t, noTrace.Cleanup)

	profiling := telemetry.New(telemetry.Config{
		UserLevel: privacy.LevelAll, Profiling: true, PyroscopeEndpoint: "http://profiles.example",
	}, "", "", "", false, t.TempDir())
	configured, err := pluginTelemetryConfig(profiling, "kubernetes")
	require.NoError(t, err)
	require.True(t, configured.Profiling)
	require.Equal(t, "http://profiles.example", configured.PyroscopeEndpoint)
	defer configured.Cleanup()
}

func TestPluginTelemetryCarriesTheEffectiveLevel(t *testing.T) {
	inputs := telemetry.LevelInputs{Getenv: func(key string) string {
		if key == "DO_NOT_TRACK" {
			return "1"
		}
		return ""
	}, Policy: nil}
	svc := telemetry.New(telemetry.Config{
		UserLevel: privacy.LevelAll, LevelInputs: inputs, Traces: true, OTLPEndpoint: "http://127.0.0.1:4318",
	}, "", "", "", false, t.TempDir())
	cfg, err := pluginTelemetryConfig(svc, "kubernetes")
	require.NoError(t, err)
	require.Equal(t, "off", cfg.Level)
	require.False(t, cfg.Enabled, "DO_NOT_TRACK keeps the plugin's trace export off")
	require.Empty(t, cfg.OTLPEndpoint)
}
