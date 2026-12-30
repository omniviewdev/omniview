package plugin

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/theme"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

func TestThemeReloadAndUnloadDoNotDependOnBackendOwnership(t *testing.T) {
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", themeFamily("#81A1C1")))
	require.NoError(t, err)
	_, err = pm.InstallPluginFromPath(writeTestTarball(t, []tarEntry{
		{name: pluginMetaFile, mode: 0644, body: "id: polar\nversion: 1.0.0\ncapabilities: [themes]\nthemes:\n  families: [" + themePath + "]\n"},
		{name: themePath, mode: 0644, body: themeFamily("#375DA1")},
	}))
	require.NoError(t, err)
	before := pm.ListThemeFamilies()
	require.Len(t, before.Owners, 2)
	arctic, polar := before.Owners[0], before.Owners[1]
	require.Equal(t, themeOwner, arctic.OwnerID)
	require.Equal(t, "polar", polar.OwnerID)
	require.NotEmpty(t, arctic.Lifetime)
	require.NotEmpty(t, polar.Lifetime)

	// Invalid process recovery state belongs to executable plugins, not this pack.
	const invalidLedger = "{"
	require.NoError(t, pm.stateRoot.WriteFile(pluginPIDFileName, []byte(invalidLedger), 0600))
	var changes []ThemeFamiliesSnapshot
	pm.emitter = extensionEventFunc(func(event string, _ ...any) {
		if event == EventThemesChanged {
			changes = append(changes, pm.ListThemeFamilies())
		}
	})

	info, err := pm.ReloadPlugin(themeOwner)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	require.Zero(t, pm.records[themeOwner].ProtocolVersion)
	require.Nil(t, pm.records[themeOwner].Backend)
	info, err = pm.GetPlugin(themeOwner)
	require.NoError(t, err)
	require.Empty(t, info.FrontendModule)
	require.Nil(t, info.Extension)
	after := pm.ListThemeFamilies()
	require.Len(t, after.Owners, 2)
	require.Equal(t, arctic.Families, after.Owners[0].Families)
	require.NotEmpty(t, after.Owners[0].Lifetime)
	require.NotEqual(t, arctic.Lifetime, after.Owners[0].Lifetime)
	require.Equal(t, polar, after.Owners[1])
	require.Len(t, changes, 2)
	require.Equal(t, []ThemeFamilyOwner{polar}, changes[0].Owners, "stop only withdraws the reloaded owner")
	require.Equal(t, after, changes[1])

	require.NoError(t, pm.UnloadPlugin(themeOwner))
	require.Len(t, changes, 3)
	require.Equal(t, []ThemeFamilyOwner{polar}, changes[2].Owners)
	require.FileExists(t, pm.pluginsRoot.ResolvePath(themeOwner+"/"+themePath), "unload is not uninstall")
	ledger, err := pm.stateRoot.ReadFile(pluginPIDFileName)
	require.NoError(t, err)
	require.Equal(t, invalidLedger, string(ledger), "data-only teardown leaves process recovery evidence untouched")
}

func TestThemeArchiveCombinesDataOnlyVisualsAndThemes(t *testing.T) {
	pm := newTestManager(t)
	engine := derived.NewEngine(derived.Options{})
	pm.SetVisualPacks(engine)
	const visual = "visuals/packs/brand.json"
	const sidecar = "visuals/packs/icons/logo.svg"
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><path d="M0 0h16v16H0z"/></svg>`
	const pack = `{"schema":"` + visuals.PackSchema + `","id":"arctic/brand",` +
		`"assets":[{"id":"logo","file":"icons/logo.svg","mode":"mask"}],` +
		`"rules":[{"id":"pods","target":{"provider":"kubernetes","type":"pods"},"style":{"tone":"blue"}}]}`
	archive := func(version, body string, data ...tarEntry) string {
		return writeTestTarball(t, append([]tarEntry{
			{name: pluginMetaFile, mode: 0644, body: "id: arctic\nversion: " + version + "\ncapabilities: [themes, visuals]\nthemes:\n  families: [" + themePath + "]\nvisuals:\n  packs: [" + visual + "]\n"},
			{name: themePath, mode: 0644, body: themeFamily("#81A1C1")},
			{name: "visuals/packs/icons/", dir: true, mode: 0755},
			{name: visual, mode: 0644, body: body},
		}, data...))
	}
	icon := tarEntry{name: sidecar, mode: 0644, body: svg}
	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", themeFamily("#81A1C1"), tarEntry{name: visual, mode: 0644, body: pack}))
	require.ErrorContains(t, err, visual, "a pure theme archive cannot ship an undeclared visual pack")
	_, err = pm.InstallPluginFromPath(archive("1.0.0", pack, icon))
	require.NoError(t, err)
	info, err := pm.GetPlugin(themeOwner)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	require.Empty(t, info.FrontendModule)
	require.Nil(t, info.Extension)
	require.Nil(t, pm.records[themeOwner].Backend)
	require.NoDirExists(t, pm.pluginsRoot.ResolvePath(themeOwner+"/bin"))
	require.NoDirExists(t, pm.pluginsRoot.ResolvePath(themeOwner+"/assets"))
	before := pm.ListThemeFamilies()
	require.Len(t, before.Owners, 1)
	require.Contains(t, before.Owners[0].VariantLifetimes, themeID)
	require.Eventually(t, func() bool {
		packs := engine.Catalog().Packs
		return len(packs) == 1 && packs[0].ID == "arctic/brand" && packs[0].Enabled
	}, time.Second, 5*time.Millisecond)

	for _, tc := range []struct {
		name, pack, where string
		entries           []tarEntry
	}{
		{name: "missing asset", pack: pack, where: sidecar},
		{name: "unrelated asset", pack: pack, where: "visuals/packs/icons/extra.svg", entries: []tarEntry{icon, {name: "visuals/packs/icons/extra.svg", mode: 0644, body: svg}}},
		{name: "unrelated directory", pack: pack, where: "visuals/packs/extra", entries: []tarEntry{icon, {name: "visuals/packs/extra/", mode: 0755, dir: true}}},
		{name: "executable asset", pack: pack, where: sidecar, entries: []tarEntry{{name: sidecar, mode: 0755, body: svg}}},
		{name: "oversized asset", pack: pack, where: sidecar, entries: []tarEntry{{name: sidecar, mode: 0644, body: svg + strings.Repeat(" ", (256<<10)-len(svg)+1)}}},
		{name: "asset link", pack: pack, where: sidecar, entries: []tarEntry{{name: sidecar, mode: 0644, link: "../brand.json"}}},
		{name: "asset traversal", pack: strings.Replace(pack, "icons/logo.svg", "../logo.svg", 1), where: "../logo.svg", entries: []tarEntry{icon}},
		{name: "case alias", pack: pack, where: "visuals/packs/icons/Logo.svg", entries: []tarEntry{icon, {name: "visuals/packs/icons/Logo.svg", mode: 0644, body: svg}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, installErr := pm.InstallPluginFromPath(archive("2.0.0", tc.pack, tc.entries...))
			require.ErrorContains(t, installErr, "Plugin archive preflight rejected")
			require.ErrorContains(t, installErr, tc.where)
			require.Equal(t, before, pm.ListThemeFamilies())
		})
	}
	info, err = pm.ReloadPlugin(themeOwner)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	require.NoError(t, pm.UnloadPlugin(themeOwner))
	require.Empty(t, pm.ListThemeFamilies().Owners)
	require.Eventually(t, func() bool { return len(engine.Catalog().Packs) == 0 }, time.Second, 5*time.Millisecond)
}

func TestArchiveDataOnlyMembersOutsideThemeBundles(t *testing.T) {
	const checks = "checks: {packs: [checks/rules.yaml]}\n"
	const themes = "themes: {families: [" + themePath + "]}\n"
	rules := tarEntry{name: "checks/rules.yaml", mode: 0644, body: strings.Replace(widgetCheckPack, "rules/", "arctic/", 1)}
	family := tarEntry{name: themePath, mode: 0644, body: themeFamily("#81A1C1")}
	visual := tarEntry{name: "visuals/brand.json", mode: 0644, body: `{"schema":"` + visuals.PackSchema + `","id":"arctic/brand",` +
		`"rules":[{"id":"pods","target":{"provider":"kubernetes","type":"pods"},"style":{"tone":"blue"}}]}`}
	for _, tc := range []struct {
		name, declarations string
		data               []tarEntry
	}{
		{"C", "capabilities: [checks]\n" + checks, []tarEntry{rules}},
		{"TC", "capabilities: [themes, checks]\n" + themes + checks, []tarEntry{family, rules}},
		{"V", "capabilities: [visuals]\nvisuals: {packs: [visuals/brand.json]}\n", []tarEntry{visual}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pm := newTestManager(t)
			manifest := tarEntry{name: pluginMetaFile, mode: 0644, body: "id: arctic\nversion: 1.0.0\n" + tc.declarations}
			install := func(entries []tarEntry) error {
				archive := writeTestTarball(t, entries)
				_, err := pm.installPluginArchive(t.Context(), archive, "", "", "", archiveVerification{requireDataOnly: true}, nil)
				return err
			}
			data := append([]tarEntry{manifest}, tc.data...)
			require.NoError(t, install(data))
			before := listedPlugin(t, pm, themeOwner)
			for _, extra := range []tarEntry{
				{name: "bin/" + plugintypes.BinaryName(), mode: 0755},
				{name: "./bin/nested/helper", mode: 0644},
				{name: "backend/bin/tool", mode: 0644},
				{name: "tools/" + plugintypes.BinaryName(), mode: 0644},
				{name: "tools/script", mode: 0700},
			} {
				err := install(append(data, extra))
				require.ErrorContains(t, err, extra.name)
				require.Equal(t, before, listedPlugin(t, pm, themeOwner))
			}
			// The extracted manifest, not the first tar header, controls admission.
			first := tarEntry{name: pluginMetaFile, mode: 0644, body: "id: arctic\ncapabilities: [ui]\n"}
			entries := append([]tarEntry{first, {name: "tools/script", mode: 0755}}, data...)
			require.ErrorContains(t, install(entries), "tools/script")
			require.Equal(t, before, listedPlugin(t, pm, themeOwner))
		})
	}
}

func TestThemeArchiveMixedWithUIAndVisualPack(t *testing.T) {
	pm := newTestManager(t)
	engine := derived.NewEngine(derived.Options{})
	pm.SetVisualPacks(engine)
	const visual = "visuals/brand.json"
	archive := writeTestTarball(t, []tarEntry{
		{name: pluginMetaFile, mode: 0644, body: "id: arctic\nversion: 1.0.0\ncapabilities: [themes, visuals, ui]\nthemes:\n  families: [" + themePath + "]\nvisuals:\n  packs: [" + visual + "]\n"},
		{name: themePath, mode: 0644, body: themeFamily("#81A1C1")},
		{name: "assets/entry.js", mode: 0644, body: "export default {}"},
		{name: visual, mode: 0644, body: `{"schema":"` + visuals.PackSchema + `","id":"arctic/brand",` +
			`"rules":[{"id":"pods","target":{"provider":"kubernetes","type":"pods"},"style":{"tone":"blue"}}]}`},
	})
	_, err := pm.InstallPluginFromPath(archive)
	require.NoError(t, err, "the data-only archive restrictions do not apply to mixed plugins")
	owners := pm.ListThemeFamilies().Owners
	require.Len(t, owners, 1)
	require.Contains(t, owners[0].VariantLifetimes, themeID)
	require.Eventually(t, func() bool {
		packs := engine.Catalog().Packs
		return len(packs) == 1 && packs[0].ID == "arctic/brand" && packs[0].Enabled
	}, time.Second, 5*time.Millisecond)

	require.NoError(t, pm.UnloadPlugin(themeOwner))
	require.Empty(t, pm.ListThemeFamilies().Owners)
	require.Eventually(t, func() bool { return len(engine.Catalog().Packs) == 0 }, time.Second, 5*time.Millisecond)
}

func TestThemeArchiveRejectsInvalidNamedMemberBeforeChangingOwner(t *testing.T) {
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", themeFamily("#81A1C1")))
	require.NoError(t, err)
	before := pm.ListThemeFamilies()
	identity, err := pm.pluginsRoot.DirectoryIdentity(themeOwner)
	require.NoError(t, err)
	const second = "themes/second.theme.json"
	manifest := fmt.Sprintf("id: arctic\nversion: 2.0.0\ncapabilities: [themes]\nthemes:\n  families: [%s, %s]\n", themePath, second)
	secondFamily := strings.Replace(themeFamily("#81A1C1"), `"id":"arctic"`, `"id":"second"`, 1)
	for _, tc := range []struct {
		name, reason string
		extra        []tarEntry
	}{
		{name: "missing"},
		{name: "invalid", extra: []tarEntry{{name: second, mode: 0644, body: strings.Replace(secondFamily, `"colors":`, `"unknown":true,"colors":`, 1)}}},
		{
			name: "oversize", reason: fmt.Sprintf("exceeds %d bytes", theme.MaxFileSize),
			extra: []tarEntry{{name: second, mode: 0644, body: secondFamily + strings.Repeat(" ", theme.MaxFileSize-len(secondFamily)+1)}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			published := false
			pm.emitter = extensionEventFunc(func(event string, _ ...any) {
				published = published || event == EventThemesChanged
			})
			archive := writeTestTarball(t, append([]tarEntry{
				{name: pluginMetaFile, mode: 0644, body: manifest},
				{name: themePath, mode: 0644, body: themeFamily("#375DA1")},
			}, tc.extra...))
			_, installErr := pm.InstallPluginFromPath(archive)
			require.ErrorContains(t, installErr, "Plugin archive preflight rejected")
			require.ErrorContains(t, installErr, second)
			if tc.reason != "" {
				require.ErrorContains(t, installErr, tc.reason)
			}
			require.False(t, published, "no part of the invalid generation may reach the catalog")
			require.Equal(t, before, pm.ListThemeFamilies())
			current, identityErr := pm.pluginsRoot.DirectoryIdentity(themeOwner)
			require.NoError(t, identityErr)
			require.Equal(t, identity, current)
			info, lookupErr := pm.GetPlugin(themeOwner)
			require.NoError(t, lookupErr)
			require.Equal(t, "1.0.0", info.Metadata.Version)
			require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
		})
	}
}
