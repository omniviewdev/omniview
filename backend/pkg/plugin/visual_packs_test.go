package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

const visualPackOnlyMeta = `id: icons
name: icons
version: 1.0.0
capabilities:
  - visuals
visuals:
  packs:
    - visuals/brand.json
    - visuals/escape.json
`

func writeBundleFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

// A plugin that ships only visual packs loads with no binary and no UI; its
// packs reach the derived store while it runs and leave it when it unloads. A
// pack whose asset is a symlink out of the bundle does not load.
func TestPackOnlyPluginLoadsItsPacksWhileItRuns(t *testing.T) {
	pm := newTestManager(t)
	engine := derived.NewEngine(derived.Options{})
	pm.SetVisualPacks(engine)
	dir := pm.pluginsRoot.ResolvePath("icons")
	writeBundleFile(t, dir, "plugin.yaml", visualPackOnlyMeta)
	writeBundleFile(t, dir, "visuals/brand.json", `{"schema":"`+visuals.PackSchema+`","id":"icons/brand",`+
		`"assets":[{"id":"logo","file":"icons/logo.svg","mode":"mask"}],`+
		`"rules":[{"id":"apps","target":{"provider":"kubernetes","type":"apps::v1::Deployment"},"style":{"asset":"logo","tone":"blue"}}]}`)
	writeBundleFile(t, dir, "visuals/icons/logo.svg", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><path d="M0 0h16v16H0z"/></svg>`)
	outside := filepath.Join(t.TempDir(), "secret.svg")
	require.NoError(t, os.WriteFile(outside, []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 0o644))
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "visuals", "icons", "escape.svg")))
	writeBundleFile(t, dir, "visuals/escape.json", `{"schema":"`+visuals.PackSchema+`","id":"icons/escape",`+
		`"assets":[{"id":"logo","file":"icons/escape.svg","mode":"mask"}],`+
		`"rules":[{"id":"apps","target":{"provider":"kubernetes","type":"*"},"style":{"asset":"logo"}}]}`)

	info, err := pm.LoadPlugin("icons", nil)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)

	packs := func() []derived.CatalogPack { return engine.Catalog().Packs }
	require.Eventually(t, func() bool { return len(packs()) == 2 }, 5*time.Second, 5*time.Millisecond)
	byID := map[string]derived.CatalogPack{}
	for _, pack := range packs() {
		byID[pack.ID] = pack
	}
	brand, ok := byID["icons/brand"]
	require.True(t, ok, "packs: %+v", packs())
	require.Equal(t, "icons", brand.Plugin)
	require.True(t, brand.Enabled)
	require.Len(t, brand.Rules, 1)
	require.Equal(t, "icons/brand/apps", brand.Rules[0].ID)
	escaped, ok := byID["icons:visuals/escape.json"]
	require.True(t, ok, "the pack reaching outside the bundle is reported, not loaded: %+v", packs())
	require.False(t, escaped.Enabled)
	require.Len(t, escaped.Issues, 1)

	require.NoError(t, pm.UnloadPlugin("icons"))
	require.Eventually(t, func() bool { return len(packs()) == 0 }, 5*time.Second, 5*time.Millisecond)
}

// A plugin's folder is read through the bounded opener, not through the root's own file system, which takes a
// backslash for part of a name here.
func TestVisualPacksLoadThroughTheBundleOpener(t *testing.T) {
	if filepath.Separator != '/' {
		t.Skip("a backslash is a separator here")
	}
	dir := t.TempDir()
	writeBundleFile(t, dir, `visuals/a\b.json`, `{"schema":"`+visuals.PackSchema+`","id":"icons/brand"}`)
	engine := derived.NewEngine(derived.Options{})
	packs := &visualPacks{engine: engine, logger: nil, read: func(string) (string, []string, bool) {
		return dir, []string{`visuals/a\b.json`}, true
	}}

	packs.load("icons")

	held := engine.Catalog().Packs
	require.Len(t, held, 1)
	require.False(t, held[0].Enabled)
	require.Len(t, held[0].Issues, 1)
}

// A development plugin's packs are read from its source, so a reload shows a
// pack's edits; packs past the per-plugin bound are reported, not dropped.
func TestDevelopmentPacksReloadFromSourceAndExtraPacksAreReported(t *testing.T) {
	pm := newTestManager(t)
	engine := derived.NewEngine(derived.Options{})
	pm.SetVisualPacks(engine)
	source := t.TempDir()
	files := make([]string, 0, visuals.MaxPluginPacks+1)
	for i := range visuals.MaxPluginPacks + 1 {
		files = append(files, fmt.Sprintf("visuals/p%d.json", i))
	}
	meta := "id: icons\nname: icons\nversion: 1.0.0\ncapabilities:\n  - visuals\nvisuals:\n  packs:\n    - " + strings.Join(files, "\n    - ") + "\n"
	writeBundleFile(t, source, "plugin.yaml", meta)
	// A development link installs the source's metadata; the packs stay in the source.
	writeBundleFile(t, pm.pluginsRoot.ResolvePath("icons"), "plugin.yaml", meta)
	pack := func(tone string) string {
		return `{"schema":"` + visuals.PackSchema + `","id":"icons/p0",` +
			`"rules":[{"id":"pods","target":{"provider":"kubernetes","type":"pods"},"style":{"tone":"` + tone + `"}}]}`
	}
	writeBundleFile(t, source, files[0], pack("blue"))
	packs := func() map[string]derived.CatalogPack {
		out := map[string]derived.CatalogPack{}
		for _, pack := range engine.Catalog().Packs {
			out[pack.ID] = pack
		}
		return out
	}
	tone := func() visuals.Tone {
		if pack, ok := packs()["icons/p0"]; ok && len(pack.Rules) == 1 && pack.Rules[0].Style != nil {
			return pack.Rules[0].Style.Tone
		}
		return ""
	}

	_, err := pm.LoadPlugin("icons", &LoadPluginOptions{DevMode: true, DevModePath: source})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return tone() == visuals.ToneBlue }, 5*time.Second, 5*time.Millisecond)
	extra, ok := packs()["icons:"+files[visuals.MaxPluginPacks]]
	require.True(t, ok, "the pack past the bound is reported")
	require.Len(t, extra.Issues, 1)
	require.Contains(t, extra.Issues[0].Message, fmt.Sprintf("at most %d", visuals.MaxPluginPacks))

	writeBundleFile(t, source, files[0], pack("red"))
	_, err = pm.ReloadPlugin("icons")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return tone() == visuals.ToneRed }, 5*time.Second, 5*time.Millisecond)
}
