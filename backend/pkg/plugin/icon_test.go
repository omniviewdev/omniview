package plugin

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

const iconSVG = `<?xml version="1.0"?><!-- brand --><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M0 0h24v24H0z" fill="#326CE5"/></svg>`

// iconPNG is the 8-byte signature and a body: the host confirms a type by its signature, not by decoding the picture.
const iconPNG = "\x89PNG\r\n\x1a\nbody"

const iconYaml = "id: flux\nversion: 0.3.0\nicon: SiFlux\nicon_url: assets/icon.svg\ncapabilities:\n  - ui\n"

func iconPackage(t *testing.T, id, declared string, entries ...tarEntry) string {
	t.Helper()
	yaml := "id: " + id + "\nversion: 0.3.0\nicon: SiLegacy\n"
	if declared != "" {
		yaml += "icon_url: " + declared + "\n"
	}
	yaml += "capabilities:\n  - ui\n"
	return writeTestTarball(t, append([]tarEntry{
		{name: "plugin.yaml", mode: 0644, body: yaml},
		{name: "assets/entry.js", mode: 0644, body: "page"},
	}, entries...))
}

func TestIconPath(t *testing.T) {
	valid := map[string][2]string{
		"assets/icon.svg":             {"assets/icon.svg", "image/svg+xml"},
		"  assets/icon.svg  ":         {"assets/icon.svg", "image/svg+xml"},
		"./assets/../assets/Icon.PNG": {"assets/Icon.PNG", "image/png"},
		"brand/mark.webp":             {"brand/mark.webp", "image/webp"},
		"mark.jpeg":                   {"mark.jpeg", "image/jpeg"},
		"mark.jpg":                    {"mark.jpg", "image/jpeg"},
		"a/../icon.svg":               {"icon.svg", "image/svg+xml"},
	}
	for declared, want := range valid {
		name, contentType, ok := iconPath(declared)
		require.True(t, ok, declared)
		require.Equal(t, want, [2]string{name, contentType}, declared)
	}
	// A glyph name, an address, a path that leaves the package and a type the host does not serve each name no icon.
	for _, declared := range []string{
		"", "   ", "SiKubernetes", "LuPlug", "https://example.com/icon.svg", "//example.com/icon.svg", "data:image/svg+xml,<svg/>",
		"/assets/icon.svg", "../icon.svg", "assets/../../icon.svg", "..", ".", "assets/", "assets/icon", "assets\\icon.svg", "C:icon.svg",
		"assets/icon.svg?x=1", "assets/icon.svg#fragment", "icon.gif", "icon.ico", "icon.svg\x00.png", "icon.svg.exe",
	} {
		_, _, ok := iconPath(declared)
		require.False(t, ok, "%q", declared)
	}
}

func TestIconRoute(t *testing.T) {
	for id, assetPath := range map[string]string{"kubernetes": "plugins/kubernetes/icon", "a.b-c_d": "plugins/a.b-c_d/icon"} {
		got, ok := IconRoute(assetPath)
		require.True(t, ok, assetPath)
		require.Equal(t, id, got)
		require.Equal(t, "/_/"+assetPath+"?v=0123", IconAddress(id, "0123"), "the address is the route the handler reads")
	}
	for _, assetPath := range []string{
		"", "plugins/icon", "plugins//icon", "plugins/a/b/icon", "plugins/kubernetes/assets/icon.svg", "plugins/kubernetes/icon/x", "other/kubernetes/icon", "plugins/kubernetes",
	} {
		_, ok := IconRoute(assetPath)
		require.False(t, ok, assetPath)
	}
}

func TestSVGDocument(t *testing.T) {
	for _, document := range []string{
		iconSVG,
		"\xEF\xBB\xBF  \n<svg/>",
		`<svg width="1"></svg>`,
		"<svg\n>",
		`<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd"><svg/>`,
		"<!-- one --><!-- two --><?xml-stylesheet href='x'?><svg/>",
		`<!DOCTYPE svg SYSTEM "a>b[1].dtd"><svg/>`,
	} {
		require.True(t, svgDocument([]byte(document)), document)
	}
	for _, document := range []string{
		"", "<svg", "<html><svg/></html>", "<svgfoo/>", "<svg2/>", "not a picture", "<!-- unterminated <svg/>", "<?xml unterminated <svg/>",
		`<!DOCTYPE svg [<!ENTITY a "aaaa">]><svg/>`, "<!DOCTYPE svg", "<div><svg/></div>",
		// A `>` in a quoted literal does not close the doctype: the subset after it is still one, and the `<svg` in the literal is not the document.
		`<!DOCTYPE svg SYSTEM "><svg " [<!ENTITY a "aaaa">]><svg/>`, `<!DOCTYPE svg SYSTEM '><svg ' [<!ENTITY a "aaaa">]><svg/>`, `<!DOCTYPE svg SYSTEM "><svg/>`,
	} {
		require.False(t, svgDocument([]byte(document)), document)
	}
}

func TestIconMatchesConfirmsTheTypeTheNameDeclares(t *testing.T) {
	require.True(t, iconMatches("image/png", []byte(iconPNG)))
	require.True(t, iconMatches("image/jpeg", []byte("\xFF\xD8\xFF\xE0jfif")))
	require.True(t, iconMatches("image/webp", []byte("RIFF\x00\x00\x00\x00WEBPVP8 ")))
	require.True(t, iconMatches("image/svg+xml", []byte(iconSVG)))
	// A picture of one type under the name of another is not served: the page a window loads is chosen by what the bytes are.
	require.False(t, iconMatches("image/svg+xml", []byte(iconPNG)))
	require.False(t, iconMatches("image/png", []byte(iconSVG)))
	require.False(t, iconMatches("image/png", []byte("<html>")))
	require.False(t, iconMatches("image/webp", []byte("RIFF\x00\x00\x00\x00WEBX")))
	require.False(t, iconMatches("image/webp", []byte("RIFF")))
	require.False(t, iconMatches("image/gif", []byte("GIF89a")))
}

func requireIcon(t *testing.T, pm *pluginManager, id, contentType string, body []byte) plugintypes.PluginInfo {
	t.Helper()
	row := listedPlugin(t, pm, id)
	image, err := pm.PluginIcon(id)
	require.NoError(t, err, id)
	require.Equal(t, body, image.Data, id)
	require.Equal(t, contentType, image.ContentType, id)
	require.Equal(t, IconAddress(id, image.Version), row.IconURL, "the descriptor says the address of the bytes that the route answers with")
	return row
}

func requireNoIcon(t *testing.T, pm *pluginManager, id, why string) {
	t.Helper()
	require.Empty(t, listedPlugin(t, pm, id).IconURL, why)
	_, err := pm.PluginIcon(id)
	require.ErrorIs(t, err, errIconUnavailable, why)
}

func TestInstalledPluginHasItsDeclaredIconWhetherOrNotItRuns(t *testing.T) {
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(iconPackage(t, "flux", "assets/icon.svg", tarEntry{name: "assets/icon.svg", mode: 0644, body: iconSVG}))
	require.NoError(t, err)

	row := requireIcon(t, pm, "flux", "image/svg+xml", []byte(iconSVG))
	require.Equal(t, "SiLegacy", row.Metadata.Icon, "the glyph name the older shell reads is untouched")
	require.True(t, strings.HasPrefix(row.IconURL, "/_/plugins/flux/icon?v="), row.IconURL)

	_, err = pm.SetPluginEnabled("flux", false)
	require.NoError(t, err)
	row = requireIcon(t, pm, "flux", "image/svg+xml", []byte(iconSVG))
	require.False(t, row.Enabled, "a plugin that is turned off keeps its mark")

	for range 3 {
		again := listedPlugin(t, pm, "flux")
		require.Equal(t, row.IconURL, again.IconURL, "listing again describes the same file by the same address")
	}
	require.Equal(t, row.IconURL, mustGetPlugin(t, pm, "flux").IconURL, "GetPlugin says what ListPlugins says")
}

// The icon is the package's, not the interface's: a plugin that is only a backend (no `ui` capability, so no bundle and no page) has its icon described and served as any other.
func TestBackendOnlyPluginHasItsDeclaredIcon(t *testing.T) {
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(iconPackage(t, "flux", "assets/icon.svg", tarEntry{name: "assets/icon.svg", mode: 0644, body: iconSVG}))
	require.NoError(t, err)
	pm.recordsMu.Lock()
	pm.records["flux"].Metadata.Capabilities = []string{"credential"}
	pm.recordsMu.Unlock()

	row := requireIcon(t, pm, "flux", "image/svg+xml", []byte(iconSVG))
	require.False(t, row.Metadata.HasUICapabilities(), "the fixture has no interface")
	require.True(t, strings.HasPrefix(row.IconURL, "/_/plugins/flux/icon?v="), row.IconURL)
}

// An icon with colours of its own for each scheme is addressed so that the window says which it is drawn in, and is answered with a file that no longer
// asks the system: the feature of the scheme asked for holds, the other does not, wherever the file asks it.
func TestPluginIconWithColoursForBothSchemesIsAnsweredForTheOneAskedFor(t *testing.T) {
	const svg = `<svg xmlns="http://www.w3.org/2000/svg"><style>path{fill:#111}@media (prefers-color-scheme: dark){path{fill:#eee}}` +
		`@media screen and (Prefers-Color-Scheme:light),print{path{fill:#222}}</style><path d="M0 0h1v1z"/></svg>`
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(iconPackage(t, "flux", "assets/icon.svg", tarEntry{name: "assets/icon.svg", mode: 0644, body: svg}))
	require.NoError(t, err)
	image, err := pm.PluginIcon("flux")
	require.NoError(t, err)
	require.Equal(t, IconAddress("flux", image.Version)+"&r=1&scheme=auto", listedPlugin(t, pm, "flux").IconURL, "the address names the rewrite as well as the file: both are kept for good")

	dark := string(IconForScheme(image, "dark"))
	require.Contains(t, dark, "@media (min-width:0px){path{fill:#eee}}")
	require.Contains(t, dark, "@media screen and (max-width:0px),print{path{fill:#222}}")
	light := string(IconForScheme(image, "light"))
	require.Contains(t, light, "@media (max-width:0px){path{fill:#eee}}")
	require.Contains(t, light, "@media screen and (min-width:0px),print{path{fill:#222}}")
	for _, scheme := range []string{"", "auto", "sepia"} {
		require.Equal(t, svg, string(IconForScheme(image, scheme)), scheme)
	}
}

func mustGetPlugin(t *testing.T, pm *pluginManager, id string) plugintypes.PluginInfo {
	t.Helper()
	info, err := pm.GetPlugin(id)
	require.NoError(t, err)
	return info
}

func TestInstalledPluginIconFollowsItsFileAndItsDeclaration(t *testing.T) {
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(iconPackage(t, "flux", "assets/icon.png", tarEntry{name: "assets/icon.png", mode: 0644, body: iconPNG}))
	require.NoError(t, err)
	first := requireIcon(t, pm, "flux", "image/png", []byte(iconPNG)).IconURL

	// A new release with other bytes is another address: no cache that holds the first one answers for the second.
	other := iconPNG + "-v2"
	_, err = pm.InstallPluginFromPath(iconPackage(t, "flux", "assets/icon.png", tarEntry{name: "assets/icon.png", mode: 0644, body: other}))
	require.NoError(t, err)
	second := requireIcon(t, pm, "flux", "image/png", []byte(other)).IconURL
	require.NotEqual(t, first, second)

	// A release that drops the declaration has no icon, though its file is still in the package.
	_, err = pm.InstallPluginFromPath(iconPackage(t, "flux", "", tarEntry{name: "assets/icon.png", mode: 0644, body: other}))
	require.NoError(t, err)
	requireNoIcon(t, pm, "flux", "nothing is declared")
}

func TestInstalledPluginIconsThatCannotServeAreNone(t *testing.T) {
	pm := newTestManager(t)
	cases := map[string]struct {
		declared string
		entries  []tarEntry
	}{
		"absent":         {declared: "assets/icon.svg"},
		"a glyph name":   {declared: "SiKubernetes", entries: []tarEntry{{name: "SiKubernetes", mode: 0644, body: iconSVG}}},
		"an address":     {declared: "https://example.com/icon.svg"},
		"leaves package": {declared: "../outside.svg"},
		"a directory":    {declared: "assets/icon.svg", entries: []tarEntry{{name: "assets/icon.svg/", mode: 0755, dir: true}}},
		"empty":          {declared: "assets/icon.svg", entries: []tarEntry{{name: "assets/icon.svg", mode: 0644, body: ""}}},
		"wrong bytes":    {declared: "assets/icon.svg", entries: []tarEntry{{name: "assets/icon.svg", mode: 0644, body: "<html><script>alert(1)</script></html>"}}},
		"too large":      {declared: "assets/icon.svg", entries: []tarEntry{{name: "assets/icon.svg", mode: 0644, body: iconSVG + strings.Repeat(" ", iconLimit)}}},
		"another type":   {declared: "assets/icon.png", entries: []tarEntry{{name: "assets/icon.png", mode: 0644, body: iconSVG}}},
	}
	for name, test := range cases {
		id := "p" + strings.NewReplacer(" ", "-").Replace(name)
		_, err := pm.InstallPluginFromPath(iconPackage(t, id, test.declared, test.entries...))
		require.NoError(t, err, name)
		requireNoIcon(t, pm, id, name)
	}
	// A file in another plugin's package is not reachable by naming it.
	_, err := pm.InstallPluginFromPath(iconPackage(t, "owner", "assets/icon.svg", tarEntry{name: "assets/icon.svg", mode: 0644, body: iconSVG}))
	require.NoError(t, err)
	_, err = pm.InstallPluginFromPath(iconPackage(t, "peer", "../owner/assets/icon.svg"))
	require.NoError(t, err)
	requireNoIcon(t, pm, "peer", "a path of another package")
	requireIcon(t, pm, "owner", "image/svg+xml", []byte(iconSVG))
}

func TestPluginIconAnswersNothingForAPluginTheHostDoesNotHold(t *testing.T) {
	pm := newTestManager(t)
	for _, id := range []string{"", "unknown", "../flux", "flux/assets"} {
		_, err := pm.PluginIcon(id)
		require.ErrorIs(t, err, errIconUnavailable, id)
	}
}

// A link's package is its source tree: nothing under plugins/<id> but its plugin.yaml and bin is read for it, so its icon is read from the source, whether or not
// its dev server answers, and an edit of the file is a new address on the next listing.
func TestDevLinkedPluginHasTheIconOfItsSource(t *testing.T) {
	t.Setenv("OMNIVIEW_DISABLE_UI_EXTENSIONS", "")
	pm := newTestManager(t)
	pm.devServerMgr = &transactionDevServers{}
	source := devSourceFixture(t, iconYaml)
	require.NoError(t, os.MkdirAll(filepath.Join(source, "assets"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(source, "assets", "icon.svg"), []byte(iconSVG), 0644))

	_, err := pm.InstallDevPluginFromPath(source)
	require.NoError(t, err)
	row := requireIcon(t, pm, "flux", "image/svg+xml", []byte(iconSVG))
	require.True(t, row.DevMode)
	_, statErr := pm.pluginsRoot.Stat("flux/assets/icon.svg")
	require.Error(t, statErr, "the icon is not copied into the install directory: it is read from the source")

	edited := strings.Replace(iconSVG, "#326CE5", "#FF9900", 1)
	require.NoError(t, os.WriteFile(filepath.Join(source, "assets", "icon.svg"), []byte(edited), 0644))
	changed := requireIcon(t, pm, "flux", "image/svg+xml", []byte(edited))
	require.NotEqual(t, row.IconURL, changed.IconURL)
}

func TestDevLinkedPluginIconCannotLeaveItsSource(t *testing.T) {
	t.Setenv("OMNIVIEW_DISABLE_UI_EXTENSIONS", "")
	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "secret.svg"), []byte(iconSVG), 0644))
	cases := map[string]func(t *testing.T, source string) string{
		"a path out of the tree": func(t *testing.T, source string) string {
			t.Helper()
			rel, err := filepath.Rel(source, filepath.Join(outside, "secret.svg"))
			require.NoError(t, err)
			return filepath.ToSlash(rel)
		},
		"a link to a file outside": func(t *testing.T, source string) string {
			t.Helper()
			require.NoError(t, os.Symlink(filepath.Join(outside, "secret.svg"), filepath.Join(source, "icon.svg")))
			return "icon.svg"
		},
		"a link to a file inside": func(t *testing.T, source string) string {
			t.Helper()
			require.NoError(t, os.WriteFile(filepath.Join(source, "real.svg"), []byte(iconSVG), 0644))
			require.NoError(t, os.Symlink("real.svg", filepath.Join(source, "icon.svg")))
			return "icon.svg"
		},
		"a directory that links out": func(t *testing.T, source string) string {
			t.Helper()
			require.NoError(t, os.Symlink(outside, filepath.Join(source, "assets")))
			return "assets/secret.svg"
		},
	}
	for name, declare := range cases {
		t.Run(name, func(t *testing.T) {
			pm := newTestManager(t)
			pm.devServerMgr = &transactionDevServers{}
			source := devSourceFixture(t, "id: flux\nversion: 0.3.0\ncapabilities:\n  - ui\n")
			declared := declare(t, source)
			require.NoError(t, os.WriteFile(filepath.Join(source, "plugin.yaml"), []byte(strings.Replace(iconYaml, "assets/icon.svg", declared, 1)), 0644))
			_, err := pm.InstallDevPluginFromPath(source)
			require.NoError(t, err)
			requireNoIcon(t, pm, "flux", name)
		})
	}
}

// A reload deletes the plugin's record for the whole of the load, and a window that mounts a picture then still asks for it.
func TestPluginIconIsServedWhileAReloadHasNoRecordOfThePlugin(t *testing.T) {
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(iconPackage(t, "flux", "assets/icon.svg", tarEntry{name: "assets/icon.svg", mode: 0644, body: iconSVG}))
	require.NoError(t, err)
	row := requireIcon(t, pm, "flux", "image/svg+xml", []byte(iconSVG))

	pm.recordsMu.Lock()
	removed := pm.records["flux"]
	delete(pm.records, "flux")
	pm.recordsMu.Unlock()
	image, err := pm.PluginIcon("flux")
	require.NoError(t, err)
	require.True(t, bytes.Equal([]byte(iconSVG), image.Data))
	require.Equal(t, row.IconURL, IconAddress("flux", image.Version))

	pm.recordsMu.Lock()
	pm.records["flux"] = removed
	pm.recordsMu.Unlock()
}

func TestBuiltinPluginsAndPluginsWithoutAnIconDoNoWorkForOne(t *testing.T) {
	pm := newTestManager(t)
	info := plugintypes.PluginInfo{}
	info.ID = "grafana"
	info.Metadata.Icon = "SiGrafana"
	pm.addIcon(&info)
	require.Empty(t, info.IconURL)
	require.Nil(t, pm.icons.get("grafana"), "nothing is held for a plugin that declares none")
}
