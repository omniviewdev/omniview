package plugin

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// testdata/released holds the plugin.yaml of released plugins, as they shipped: each names its accent `theme`, and one lists the capability `tools`. A plugin that a
// person has installed is read with both; a package that is installed now is refused for them, as any manifest the SDK does not accept.
func TestAReleasedManifestIsReadWhereItIsInstalledAndRefusedByAnInstall(t *testing.T) {
	for _, tc := range []struct {
		release, id, accent string
		capabilities        []string
	}{
		{release: "kubernetes-0.21.2", id: "kubernetes", accent: "#326CE5", capabilities: []string{"ui", "resource", "exec", "networker", "log", "metric"}},
		{release: "aws-0.1.4", id: "aws", accent: "#FF9900", capabilities: []string{"ui", "resource"}},
		{release: "flux-0.4.2", id: "flux", accent: "#5468FF", capabilities: []string{"ui", "settings"}},
	} {
		t.Run(tc.release, func(t *testing.T) {
			manifest, err := os.ReadFile(filepath.Join("testdata", "released", tc.release+".yaml"))
			require.NoError(t, err)
			pm := newTestManager(t)

			_, err = pm.InstallPluginFromPath(writeTestTarball(t, []tarEntry{
				{name: pluginMetaFile, mode: 0644, body: string(manifest)},
				{name: "bin/" + plugintypes.BinaryName(), mode: 0755, body: "native binary"},
			}))
			requireIncompatibleManifest(t, err, `plugin manifest key "theme" has been renamed to "accent"`)

			dir := pm.pluginsRoot.ResolvePath(tc.id)
			require.NoError(t, os.MkdirAll(dir, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(dir, pluginMetaFile), manifest, 0o644))
			installed, err := pm.installedMetadata(tc.id)
			require.NoError(t, err)
			require.Equal(t, tc.accent, installed.Accent.Colors.Primary)
			require.Equal(t, tc.capabilities, installed.Capabilities)
			require.True(t, installed.HasBackendCapabilities(), "a release that had a process is a plugin with one")

			found, err := NewReconciler(testLogger(t)).Reconcile(context.Background(), pm.pluginsRoot.ResolvePath(""), nil)
			require.NoError(t, err)
			require.Contains(t, found.Records, tc.id)
			require.Equal(t, tc.accent, found.Records[tc.id].Metadata.Accent.Colors.Primary)
		})
	}
}
