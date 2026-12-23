package plugin

import (
	"archive/tar"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/plugin-sdk/pkg/contract"
	"github.com/omniviewdev/plugin-sdk/pkg/theme"
)

// Every packaged plugin holds contract.json at its root. A theme bundle names its members, so it names that one too.

func factsEntry(body string) tarEntry {
	return tarEntry{name: "contract.json", mode: 0o644, body: body}
}

func TestAThemeBundleWithItsFactsInstallsAndReloads(t *testing.T) {
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", themeFamily("#81A1C1"), factsEntry("not read by the host")))
	require.NoError(t, err)
	data, err := os.ReadFile(pm.pluginsRoot.ResolvePath(themeOwner + "/contract.json"))
	require.NoError(t, err)
	require.Equal(t, "not read by the host", string(data), "the file stays in the installed package")
	_, err = pm.ReloadPlugin(themeOwner)
	require.NoError(t, err)
	require.Len(t, pm.ListThemeFamilies().Owners, 1)
}

// The facts are outside the caps of a bundle's members: a bundle that is at them still installs.
func TestAFullThemeBundleStillHoldsItsFacts(t *testing.T) {
	var families []string
	entries := []tarEntry{{name: "./", dir: true, mode: 0o755}, {name: "themes/", dir: true, mode: 0o755}}
	for i := range theme.MaxFamilies {
		path := fmt.Sprintf("themes/f%d.theme.json", i)
		families = append(families, path)
		body := strings.Replace(themeFamily("#81A1C1"), `"id":"arctic"`, fmt.Sprintf(`"id":"f%d"`, i), 1)
		entries = append(entries, tarEntry{name: path, mode: 0o644, body: body})
	}
	entries = append(entries,
		tarEntry{name: pluginMetaFile, mode: 0o644, body: "id: arctic\nname: Arctic\nversion: 1.0.0\ncapabilities: [themes]\n" +
			"themes:\n  families: [" + strings.Join(families, ", ") + "]\n"},
		tarEntry{name: archiveReadmeFile, mode: 0o644, body: "Palettes."},
		tarEntry{name: archiveLicenseFile, mode: 0o644, body: "Licence."},
		factsEntry(strings.Repeat(" ", contract.MaxIndexBytes)),
	)
	require.Len(t, entries, theme.MaxFamilies+themeArchiveEnvelopeEntries+1)
	_, err := newTestManager(t).InstallPluginFromPath(writeTestTarball(t, entries))
	require.NoError(t, err)

	full := themeArchiveEntries{strict: true, visuals: true}
	for i := range derived.MaxDataPackArchiveEntries - 1 {
		full.observe(&tar.Header{Typeflag: tar.TypeReg, Name: fmt.Sprintf("visuals/%d.json", i), Mode: 0o644})
	}
	full.size = derived.MaxDataPackArchiveBytes - 1
	full.observe(&tar.Header{Typeflag: tar.TypeReg, Name: "visuals/last.json", Mode: 0o644, Size: 1})
	require.NoError(t, full.err)
	full.observe(&tar.Header{Typeflag: tar.TypeReg, Name: "contract.json", Mode: 0o644, Size: contract.MaxIndexBytes})
	require.NoError(t, full.err)
}

// The rule of a theme bundle widens by one file only: contract.json at the root, regular, not executable and no larger
// than a facts file may be, once.
func TestAThemeBundleTakesNoOtherShapeOfFacts(t *testing.T) {
	for name, extra := range map[string][]tarEntry{
		"a folder":       {{name: "contract.json/", dir: true, mode: 0o755}},
		"in themes":      {{name: "themes/contract.json", mode: 0o644, body: "{}"}},
		"another case":   {{name: "Contract.json", mode: 0o644, body: "{}"}},
		"executable":     {{name: "contract.json", mode: 0o755, body: "{}"}},
		"a link":         {{name: "contract.json", mode: 0o644, link: "plugin.yaml"}},
		"too large":      {factsEntry(strings.Repeat(" ", contract.MaxIndexBytes+1))},
		"twice":          {factsEntry("{}"), factsEntry("{}")},
		"twice, spelled": {factsEntry("{}"), {name: "./contract.json", mode: 0o644, body: "{}"}},
	} {
		t.Run(name, func(t *testing.T) {
			pm := newTestManager(t)
			_, err := pm.InstallPluginFromPath(themeArchive(t, "1.0.0", themeFamily("#81A1C1"), extra...))
			require.ErrorContains(t, err, "Plugin archive preflight rejected")
			require.Empty(t, pm.ListPlugins())
		})
	}
}

// Windows reads environment names without their case, so another spelling there is the same variable; elsewhere it is
// another one.
func TestTheDescribeVariableIsReadAsTheSystemReadsNames(t *testing.T) {
	require.True(t, asksToDescribe("windows", "omniview_Describe"))
	require.True(t, asksToDescribe("windows", "OMNIVIEW_DESCRIBE"))
	require.True(t, asksToDescribe("linux", "OMNIVIEW_DESCRIBE"))
	require.False(t, asksToDescribe("linux", "omniview_Describe"))
	require.False(t, asksToDescribe("darwin", "omniview_Describe"))
}

func TestPluginLaunchEnvNeverAsksAPluginToDescribeItself(t *testing.T) {
	env := pluginLaunchEnv([]string{"PATH=/bin", "OMNIVIEW_DESCRIBE=1", "OMNIVIEW_DESCRIBE="}, nil)
	require.Equal(t, []string{"PATH=/bin", "OMNIVIEW_PLUGIN_LOG_FORMAT=json"}, env)
}
