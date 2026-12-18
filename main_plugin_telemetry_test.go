package main

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func startHubForPlugins(t *testing.T, cfg telemetry.Config) *telemetry.Service {
	t.Helper()
	svc := telemetry.New(cfg, "test", "abc", "2026-01-01", true, t.TempDir())
	svc.SetHubDir(t.TempDir())
	require.NoError(t, svc.Init(context.Background()))
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	return svc
}

func TestPluginTelemetryGoesToTheHostReceiverOnly(t *testing.T) {
	// Without a hub there is nothing for a plugin to send to.
	noHub := telemetry.New(telemetry.Config{
		UserLevel: privacy.LevelLocal, Profiling: true, PyroscopeEndpoint: "http://profiles.example",
	}, "", "", "", false, t.TempDir())
	disabled, err := pluginTelemetryConfig(noHub, "kubernetes")
	require.NoError(t, err)
	require.False(t, disabled.Enabled)
	require.Equal(t, "local", disabled.Level, "a plugin learns the level even when nothing is sent")
	require.Empty(t, disabled.OTLPEndpoint)
	require.Nil(t, disabled.Cleanup)

	// At local the plugin sends to the receiver: no export endpoint is needed or passed on.
	svc := startHubForPlugins(t, telemetry.Config{
		UserLevel: privacy.LevelLocal, Profiling: true, PyroscopeEndpoint: "http://profiles.example",
		OTLPEndpoint: "http://collector.example",
	})
	cfg, err := pluginTelemetryConfig(svc, "kubernetes")
	require.NoError(t, err)
	defer cfg.Cleanup()
	require.True(t, cfg.Enabled)
	require.Equal(t, "local", cfg.Level)
	require.NotEmpty(t, cfg.AuthToken)
	require.True(t, strings.HasPrefix(cfg.OTLPEndpoint, "http://127.0.0.1:"), cfg.OTLPEndpoint)
	require.True(t, cfg.Profiling)
	require.True(t, strings.HasPrefix(cfg.PyroscopeEndpoint, "http://127.0.0.1:"), cfg.PyroscopeEndpoint)

	noProfiling := startHubForPlugins(t, telemetry.Config{UserLevel: privacy.LevelAll, Traces: true})
	plain, err := pluginTelemetryConfig(noProfiling, "kubernetes")
	require.NoError(t, err)
	defer plain.Cleanup()
	require.False(t, plain.Profiling)
	require.Empty(t, plain.PyroscopeEndpoint)
}

func TestPluginTelemetryCarriesTheEffectiveLevel(t *testing.T) {
	inputs := telemetry.LevelInputs{Getenv: func(key string) string {
		if key == "DO_NOT_TRACK" {
			return "1"
		}
		return ""
	}, Policy: nil}
	svc := startHubForPlugins(t, telemetry.Config{
		UserLevel: privacy.LevelAll, LevelInputs: inputs, Traces: true, OTLPEndpoint: "http://127.0.0.1:4318",
	})
	cfg, err := pluginTelemetryConfig(svc, "kubernetes")
	require.NoError(t, err)
	require.Equal(t, "off", cfg.Level)
	require.False(t, cfg.Enabled, "DO_NOT_TRACK keeps the plugin's telemetry off")
	require.Empty(t, cfg.OTLPEndpoint)
}
