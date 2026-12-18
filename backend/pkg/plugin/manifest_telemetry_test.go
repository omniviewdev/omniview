package plugin

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// installUIPluginWithTelemetry installs a UI-only plugin whose manifest ends with block.
func installUIPluginWithTelemetry(t *testing.T, pm *pluginManager, id, block string) {
	t.Helper()
	installPluginFixture(t, pm, id, []string{"ui"}, false)
	dir := pm.pluginsRoot.ResolvePath(id)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "assets"), 0o755))
	manifest, err := os.ReadFile(filepath.Join(dir, "plugin.yaml"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "plugin.yaml"), append(manifest, block...), 0o600))
}

func TestLoadPluginKeepsAValidTelemetryBlock(t *testing.T) {
	pm := newTestManager(t)
	installUIPluginWithTelemetry(t, pm, "logs-viewer",
		"telemetry:\n  ui:\n    spans: [{name: logs.search}]\n")

	_, err := pm.LoadPlugin("logs-viewer", nil)
	require.NoError(t, err)
	meta := pm.records["logs-viewer"].Metadata
	require.NotNil(t, meta.Telemetry)
	require.NotNil(t, meta.Telemetry.UI)
	assert.Equal(t, "logs.search", meta.Telemetry.UI.Spans[0].Name)
}

// The host drops an invalid telemetry block, counts the load, and loads the
// plugin: its pages then record no telemetry (plans/03 sections 2.12, 2.13).
// NewMetrics installs a process-global registry, so the check runs in its own process.
func TestLoadPluginDropsAndCountsAnInvalidTelemetryBlock(t *testing.T) {
	const child = "OMNIVIEW_MANIFEST_TELEMETRY_CHILD"
	if os.Getenv(child) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestLoadPluginDropsAndCountsAnInvalidTelemetryBlock$")
		cmd.Env = append(os.Environ(), child+"=1")
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, "isolated metric test:\n%s", output)
		return
	}
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { require.NoError(t, provider.Shutdown(context.Background())) })
	_, err := telemetry.NewMetrics(provider)
	require.NoError(t, err)

	pm := newTestManager(t)
	// A counter takes no bounds, so the whole block is invalid.
	installUIPluginWithTelemetry(t, pm, "logs-viewer",
		"telemetry:\n  ui:\n    metrics: [{name: logs.render, instrument: counter, bounds: [1, 2]}]\n")

	info, err := pm.LoadPlugin("logs-viewer", nil)
	require.NoError(t, err)
	assert.Equal(t, "logs-viewer", info.ID)
	assert.Nil(t, pm.records["logs-viewer"].Metadata.Telemetry)

	// Other reads of the manifest drop the block too, but only the load counts.
	meta, err := pm.installedMetadata("logs-viewer")
	require.NoError(t, err)
	assert.Nil(t, meta.Telemetry)

	var data metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &data))
	var points []metricdata.DataPoint[int64]
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name == telemetrykeys.MetricPluginManifestTelemetryRejected {
				sum, ok := m.Data.(metricdata.Sum[int64])
				require.True(t, ok)
				points = sum.DataPoints
			}
		}
	}
	require.Len(t, points, 1)
	assert.EqualValues(t, 1, points[0].Value)
	id, ok := points[0].Attributes.Value(telemetrykeys.AttrPluginID)
	require.True(t, ok)
	assert.Equal(t, "logs-viewer", id.AsString())
}

func TestDecodePluginManifestInstallsWithoutAnInvalidTelemetryBlock(t *testing.T) {
	meta, err := decodePluginManifest([]byte("id: logs-viewer\nname: Logs\nversion: 1.0.0\ncapabilities: [ui]\n" +
		"telemetry:\n  ui:\n    events: [{name: plugin.reset}]\n"))
	require.NoError(t, err)
	assert.Equal(t, "logs-viewer", meta.ID)
	assert.Nil(t, meta.Telemetry)

	// A misspelled key inside the block is an invalid telemetry declaration too: the block goes, the plugin installs.
	meta, err = decodePluginManifest([]byte("id: logs-viewer\ntelemetry:\n  ui:\n    events: [{nam: reset}]\n"))
	require.NoError(t, err)
	assert.Nil(t, meta.Telemetry)

	// Any other error still makes the manifest invalid.
	_, err = decodePluginManifest([]byte("id: logs-viewer\n---\nid: shifted\n"))
	require.ErrorIs(t, err, errInvalidPluginManifest)
}
