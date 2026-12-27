package themepack

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

const (
	uiManifest = "id: logs-viewer\nversion: 1.0.0\nname: Logs\ncapabilities: [ui]\n"
	// The page may record logs.search; the metric's unit is wrong, so the whole block is invalid.
	invalidTelemetry = "telemetry:\n  ui:\n    spans: [{name: logs.search}]\n" +
		"    metrics: [{name: logs.render, instrument: histogram, unit: seconds}]\n"
	validTelemetry = "telemetry:\n  ui:\n    spans: [{name: logs.search, attributes: " +
		"[{key: plugin.result_bucket, type: enum, values: [\"0\", \"1\", \"2-10\", \"11+\"]}]}]\n" +
		"    metrics: [{name: logs.render, instrument: histogram, unit: ms}]\n" +
		"    events: [{name: watch.reset}]\n"
)

func TestDecodeManifestKeepsValidTelemetry(t *testing.T) {
	manifest, err := DecodeManifest([]byte(uiManifest + validTelemetry))
	require.NoError(t, err)
	require.NoError(t, manifest.DroppedTelemetry)
	require.NotNil(t, manifest.Meta.Telemetry)
	require.NotNil(t, manifest.Meta.Telemetry.UI)
	assert.Equal(t, "logs.search", manifest.Meta.Telemetry.UI.Spans[0].Name)
	assert.Equal(t, "plugin.result_bucket", manifest.Meta.Telemetry.UI.Spans[0].Attributes[0].Key)
}

func TestDecodeManifestDropsInvalidTelemetryAndLoads(t *testing.T) {
	manifest, err := DecodeManifest([]byte(uiManifest + invalidTelemetry))
	require.NoError(t, err)
	require.ErrorIs(t, manifest.DroppedTelemetry, config.ErrInvalidTelemetry)
	assert.Nil(t, manifest.Meta.Telemetry)
	assert.Equal(t, "logs-viewer", manifest.Meta.ID)
	assert.Equal(t, []string{"ui"}, manifest.Meta.Capabilities)
	assert.Equal(t, "1.0.0", manifest.Meta.Version)
}

func TestDecodeManifestDropsTelemetryAnywhereInTheMapping(t *testing.T) {
	raw := "id: logs-viewer\n" + invalidTelemetry + "version: 1.0.0\nname: Logs\ncapabilities: [ui]\n"
	manifest, err := DecodeManifest([]byte(raw))
	require.NoError(t, err)
	require.ErrorIs(t, manifest.DroppedTelemetry, config.ErrInvalidTelemetry)
	assert.Equal(t, "1.0.0", manifest.Meta.Version)
	assert.Equal(t, []string{"ui"}, manifest.Meta.Capabilities)
}

func TestDecodeManifestDropsAMisspelledTelemetryField(t *testing.T) {
	// A misspelled key inside the block is an invalid telemetry declaration: the block goes, the plugin loads.
	manifest, err := DecodeManifest([]byte(uiManifest + "telemetry:\n  ui:\n    spanz: [{name: logs.search}]\n"))
	require.NoError(t, err)
	require.ErrorIs(t, manifest.DroppedTelemetry, config.ErrInvalidTelemetry)
	assert.Nil(t, manifest.Meta.Telemetry)
	assert.Equal(t, "logs-viewer", manifest.Meta.ID)
}

func TestDecodeManifestStillFailsOnOtherErrors(t *testing.T) {
	for name, raw := range map[string]string{
		"second document": uiManifest + "---\nid: shifted\n",
		// After the telemetry block is dropped, the themes declaration still fails.
		"error behind telemetry": "id: arctic\ncapabilities: [themes]\n" + invalidTelemetry,
	} {
		t.Run(name, func(t *testing.T) {
			manifest, err := DecodeManifest([]byte(raw))
			require.Error(t, err)
			require.NoError(t, manifest.DroppedTelemetry)
			assert.Empty(t, manifest.Meta.ID)
		})
	}
}

func TestDecodeManifestTelemetryRetryCannotHideOtherDeclarations(t *testing.T) {
	const invalid = uiManifest + "telemetry: {unknown: true}\n"
	for name, suffix := range map[string]string{
		"second document": "---\nid: other\n",
		"duplicate key":   validTelemetry,
	} {
		t.Run(name, func(t *testing.T) {
			manifest, err := DecodeManifest([]byte(invalid + suffix))
			require.ErrorIs(t, err, config.ErrInvalidTelemetry)
			require.ErrorContains(t, err, "telemetry.unknown")
			require.Zero(t, manifest)
		})
	}
}

func TestDecodeManifestRefusesAMergedTelemetryBlock(t *testing.T) {
	// The block reaches the manifest only through a merge, so no top-level key can be dropped. The SDK refuses a merge key, so the manifest fails whole.
	raw := "<<: {telemetry: {ui: {metrics: [{name: logs.render, instrument: gauge}]}}}\n" + uiManifest
	manifest, err := DecodeManifest([]byte(raw))
	require.Error(t, err)
	require.NoError(t, manifest.DroppedTelemetry)
	assert.Empty(t, manifest.Meta.ID)
}

func TestReadMetadataReportingDropsInvalidTelemetry(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, manifestName), []byte(uiManifest+invalidTelemetry), 0o600))
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer root.Close()

	manifest, err := ReadMetadataReporting(root)
	require.NoError(t, err)
	require.ErrorIs(t, manifest.DroppedTelemetry, config.ErrInvalidTelemetry)
	assert.Nil(t, manifest.Meta.Telemetry)

	plain, err := ReadMetadata(root)
	require.NoError(t, err)
	assert.Equal(t, manifest.Meta, plain)
}

// The SDK holds some declarations to the release that a manifest names, and a grant checks the manifest again: the
// manifest that is kept names it too.
func TestDecodeManifestKeepsTheMinimumVersion(t *testing.T) {
	manifest, err := DecodeManifest([]byte(uiManifest + "min_ide_version: 0.37.0\n"))
	require.NoError(t, err)
	assert.Equal(t, "0.37.0", manifest.Meta.MinIDEVersion)
	assert.Equal(t, "0.37.0", manifest.MinIDEVersion)
}
