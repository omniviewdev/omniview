package plugin

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

func TestUITelemetryIsTheRunningPluginsDeclaration(t *testing.T) {
	ui := &config.UITelemetrySpec{Events: []config.UIEventSpec{{Name: "opened"}}}
	withTelemetry := func(phase lifecycle.PluginPhase, spec *config.TelemetrySpec) *plugintypes.PluginRecord {
		return &plugintypes.PluginRecord{Phase: phase, Metadata: config.PluginMeta{Telemetry: spec}}
	}
	pm := joined(&pluginManager{
		pluginRecords: pluginRecords{records: map[string]*plugintypes.PluginRecord{
			"running":    withTelemetry(lifecycle.PhaseRunning, &config.TelemetrySpec{UI: ui}),
			"starting":   withTelemetry(lifecycle.PhaseStarting, &config.TelemetrySpec{UI: ui}),
			"backend":    withTelemetry(lifecycle.PhaseRunning, &config.TelemetrySpec{Registry: "telemetry.yaml"}),
			"undeclared": withTelemetry(lifecycle.PhaseRunning, nil),
		},
		},
	})

	require.Same(t, ui, pm.UITelemetry("running"))
	require.Nil(t, pm.UITelemetry("starting"), "a plugin that is not running declares nothing")
	require.Nil(t, pm.UITelemetry("backend"))
	require.Nil(t, pm.UITelemetry("undeclared"))
	require.Nil(t, pm.UITelemetry("unloaded"))

	delete(pm.records, "running")
	require.Nil(t, pm.UITelemetry("running"), "an unloaded plugin's record is gone, and so is its declaration")
}
