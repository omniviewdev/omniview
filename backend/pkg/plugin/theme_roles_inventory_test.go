package plugin

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestThemeRoleArchiveAdmissionAndInventory(t *testing.T) {
	packageWithRoles := func(manifest string) string {
		t.Helper()
		return writeTestTarball(t, []tarEntry{
			{name: "plugin.yaml", mode: 0644, body: manifest},
			{name: "assets/entry.js", mode: 0644, body: "page"},
		})
	}
	const manifest = `id: example
version: 1.0.0
name: Example
capabilities: [ui]
accent: {colors: {primary: '#123456'}}
roles:
  - id: retrying
    refines: status-progress
    default: {light: '#112233'}
  - id: outline
    derive: accent
`
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(packageWithRoles(manifest))
	require.NoError(t, err)
	first := listedPlugin(t, pm, "example")
	require.Len(t, first.Metadata.Roles, 2)
	require.Equal(t, "status-progress", first.Metadata.Roles[0].Refines)
	require.Equal(t, "#112233", first.Metadata.Roles[0].Default["light"])
	require.Equal(t, "accent", first.Metadata.Roles[1].Derive)
	require.Equal(t, "#123456", first.Metadata.Accent.Colors.Primary)

	invalid := strings.NewReplacer("version: 1.0.0", "version: 2.0.0", "status-progress", "status-progress-tint").Replace(manifest)
	_, err = pm.InstallPluginFromPath(packageWithRoles(invalid))
	require.ErrorContains(t, err, "must name a built-in status ink")
	again := listedPlugin(t, pm, "example")
	require.Equal(t, "1.0.0", again.Metadata.Version)
	require.Equal(t, first.Metadata.Roles, again.Metadata.Roles)

	_, err = pm.InstallPluginFromPath(packageWithRoles(strings.Replace(manifest, "accent:", "theme:", 1)))
	require.ErrorContains(t, err, "accent")

	// An edit outside the install transaction is not an inventory revision.
	// Neither a fresh list nor a focused lookup may follow it.
	uncommitted := strings.NewReplacer("#123456", "#654321", "retrying", "edited").Replace(manifest)
	require.NoError(t, pm.pluginsRoot.WriteFile(filepath.Join("example", pluginMetaFile), []byte(uncommitted), 0o644))
	listed := listedPlugin(t, pm, "example")
	require.Equal(t, first.Metadata.Roles, listed.Metadata.Roles)
	require.Equal(t, first.Metadata.Accent, listed.Metadata.Accent)

	listed.Metadata.Roles[0].ID = "mutated"
	listed.Metadata.Roles[0].Default["light"] = "#FFFFFF"
	focused, err := pm.GetPlugin("example")
	require.NoError(t, err)
	require.Equal(t, "retrying", focused.Metadata.Roles[0].ID)
	require.Equal(t, "#112233", focused.Metadata.Roles[0].Default["light"])
	require.Equal(t, first.Metadata.Accent, focused.Metadata.Accent)

	// The idempotent lifecycle response is another outward snapshot.
	running, err := pm.LoadPlugin("example", nil)
	require.NoError(t, err)
	running.Metadata.Roles[0].Default["light"] = "#FFFFFF"
	require.Equal(t, "#112233", listedPlugin(t, pm, "example").Metadata.Roles[0].Default["light"])

	require.NoError(t, pm.beginArchivePersistence("example"))
	pending := listedPlugin(t, pm, "example")
	pm.endArchivePersistence("example")
	require.Empty(t, pending.Metadata.Roles)
	require.Empty(t, pending.Metadata.Accent.Colors.Primary)
}

func TestThemeInventoryUsesInstalledBindingForLinkedSource(t *testing.T) {
	pm := newTestManager(t)
	t.Cleanup(pm.Shutdown)
	source, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	const manifest = "id: arctic\nname: Arctic\nversion: 1.0.0\ncapabilities: [themes]\n" +
		"themes: {families: [" + themePath + "]}\naccent: {colors: {primary: '#123456'}}\nroles: [{id: outline, derive: accent}]\n"
	location := pm.pluginsRoot.ResolvePath(themeOwner)
	writeBundleFile(t, location, pluginMetaFile, manifest)
	writeBundleFile(t, source, pluginMetaFile, strings.NewReplacer("#123456", "#654321", "outline", "edited").Replace(manifest))
	writeBundleFile(t, source, themePath, themeFamily("#81A1C1"))
	_, err = pm.LoadPlugin(themeOwner, &LoadPluginOptions{DevMode: true, DevModePath: source})
	require.NoError(t, err)
	checkBinding := func(manager *pluginManager) {
		t.Helper()
		info, lookupErr := manager.GetPlugin(themeOwner)
		require.NoError(t, lookupErr)
		require.Equal(t, "#123456", info.Metadata.Accent.Colors.Primary)
		require.Len(t, info.Metadata.Roles, 1)
		require.Equal(t, "outline", info.Metadata.Roles[0].ID)
	}
	checkBinding(pm)

	// A stopped workspace can keep its binding after the checkout goes away,
	// but a different installed package must not inherit that binding's roles.
	stopped := newTestManager(t)
	stopped.pluginsRoot = pm.pluginsRoot
	state := pm.records[themeOwner].ToStateRecord()
	stopped.retainStoppedDevInventory(state, "")
	checkBinding(stopped)
	writeBundleFile(t, location, pluginMetaFile, strings.Replace(manifest, "1.0.0", "2.0.0", 1))
	stopped.retainStoppedDevInventory(state, "")
	unbound, err := stopped.GetPlugin(themeOwner)
	require.NoError(t, err)
	require.Empty(t, unbound.Metadata.Accent.Colors.Primary)
	require.Empty(t, unbound.Metadata.Roles)
	require.Nil(t, unbound.Metadata.Themes)
}

func TestThemeInventoryReplacesDisabledInstallation(t *testing.T) {
	pm := newTestManager(t)
	install := func(version, role, color string) {
		t.Helper()
		path := writeTestTarball(t, []tarEntry{
			{name: pluginMetaFile, mode: 0o644, body: "id: example\nname: Example\nversion: " + version +
				"\ncapabilities: [ui]\naccent: {colors: {primary: '" + color + "'}}\nroles: [{id: " + role + ", derive: accent}]\n"},
			{name: "assets/entry.js", mode: 0o644, body: "page"},
		})
		_, err := pm.InstallPluginFromPath(path)
		require.NoError(t, err)
	}
	install("1.0.0", "guide", "#123456")
	_, err := pm.SetPluginEnabled("example", false)
	require.NoError(t, err)
	install("2.0.0", "outline", "#654321")

	for _, manager := range []*pluginManager{pm, restartCacheThemeManager(t, pm)} {
		info, lookupErr := manager.GetPlugin("example")
		require.NoError(t, lookupErr)
		require.False(t, info.Enabled)
		require.Len(t, info.Metadata.Roles, 1)
		require.Equal(t, "outline", info.Metadata.Roles[0].ID)
		require.Equal(t, "#654321", info.Metadata.Accent.Colors.Primary)
	}
}
