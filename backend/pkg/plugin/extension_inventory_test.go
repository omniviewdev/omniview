package plugin

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	regclient "github.com/omniviewdev/registry"
)

const extensionTestManifest = `{"schemaVersion":2,"id":"flux","points":[],"offers":[{"id":"note","kind":"menu","label":"Note","protocol":"owner/actions@1","fields":{},"requests":[],"action":{"kind":"info"}},{"id":"peer-view","kind":"view","label":"View","protocol":"owner/view@1","fields":{},"requests":[]}],"bindings":[{"offer":"note","target":"owner/actions"},{"offer":"peer-view","target":"owner/sidebar"}]}`
const extensionTestFeatures = `System.register([], (function (ex) { 'use strict'; return {execute: (function () { ex('note', note); function note() { throw 1; } })}; }));`
const extensionTestViews = `System.register(['react/jsx-runtime','@omniviewdev/kit'], (function (ex) { 'use strict'; var jsx, Card; return {setters: [function(m){jsx=m.jsx;},function(m){Card=m.Card;}],execute: (function () { ex({'peer-view': Body}); function Body() { return jsx(Card, {}); } })}; }));`

func extensionManifestFor(id string) string {
	return strings.Replace(extensionTestManifest, `"id":"flux"`, `"id":"`+id+`"`, 1)
}

// Each plugin's views module differs, so a read of one that answers with another's is visible.
func extensionViewsFor(id string) string { return extensionTestViews + "\n/* " + id + " */" }

// extensionPackage is the archive of a UI plugin with an extension manifest and both role modules. An empty manifest
// stands for the plugin's standard one.
func extensionPackage(t *testing.T, id, manifest string, additional ...tarEntry) string {
	t.Helper()
	if manifest == "" {
		manifest = extensionManifestFor(id)
	}
	entries := []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: strings.Replace(uiOnlyYaml, "id: flux", "id: "+id, 1)},
		{name: "assets/extensions.v2.json", mode: 0644, body: manifest},
		{name: "assets/extensions.js", mode: 0644, body: extensionTestFeatures},
		{name: "assets/views.js", mode: 0644, body: extensionViewsFor(id)},
	}
	return writeTestTarball(t, append(entries, additional...))
}

func installExtension(t *testing.T, pm *pluginManager, id string, additional ...tarEntry) {
	t.Helper()
	_, err := pm.InstallPluginFromPath(extensionPackage(t, id, "", additional...))
	require.NoError(t, err)
}

// signedArtifact signs the archive as the registry does and trusts the key: the registry client verifies the signature
// of the checksum, and the host verifies the extracted archive against that checksum.
func signedArtifact(t *testing.T, archive string) ([]byte, string, string, string) {
	t.Helper()
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	data, checksum, signature := signTestArchive(t, archive, privateKey)
	return data, checksum, signature, hex.EncodeToString(publicKey)
}

func signTestArchive(t *testing.T, archive string, privateKey ed25519.PrivateKey) ([]byte, string, string) {
	t.Helper()
	data, err := os.ReadFile(archive)
	require.NoError(t, err)
	hash := sha256.Sum256(data)
	checksum := hex.EncodeToString(hash[:])
	return data, checksum, base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, []byte(checksum)))
}

// installSignedExtension installs through the real registry client: the signature and the checksum of the download are
// verified, and so is the extracted archive.
func installSignedExtension(t *testing.T, pm *pluginManager, id, archive string) {
	t.Helper()
	data, checksum, signature, key := signedArtifact(t, archive)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/package":
			http.ServeContent(w, r, "plugin.tar.gz", time.Time{}, bytes.NewReader(data))
		case strings.Contains(r.URL.Path, "/download/"):
			http.Redirect(w, r, "http://"+r.Host+"/package", http.StatusFound)
		default:
			encodeErr := json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{
				"version": "1.0.0", "artifacts": map[string]any{regclient.CurrentPlatform(): map[string]any{
					"checksum": checksum, "signature": signature, "size": len(data),
				}},
			}})
			if encodeErr != nil {
				t.Error(encodeErr)
			}
		}
	}))
	defer server.Close()
	pm.registryClient = registry.NewClient(server.URL)
	pm.registryClient.Configure(server.URL, key)
	_, err := pm.InstallPluginVersion(id, "1.0.0")
	require.NoError(t, err)
}

type extensionEventFunc func(string, ...any)

func (f extensionEventFunc) Emit(event string, args ...any) { f(event, args...) }

func listedPlugin(t *testing.T, pm *pluginManager, id string) plugintypes.PluginInfo {
	t.Helper()
	for _, row := range pm.ListPlugins() {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("plugin %q is not listed", id)
	return plugintypes.PluginInfo{}
}

func extensionGeneration(t *testing.T, pm *pluginManager, id string) string {
	t.Helper()
	row := listedPlugin(t, pm, id)
	require.NotNil(t, row.Extension, id)
	require.NotEmpty(t, row.Extension.Generation, id)
	return row.Extension.Generation
}

func requireNoSource(t *testing.T, pm *pluginManager, id, generation, why string) {
	t.Helper()
	require.Nil(t, listedPlugin(t, pm, id).Extension, why)
	_, err := pm.ReadExtensionAsset(id, generation, "views")
	require.ErrorIs(t, err, errExtensionUnavailable, why)
}

// The registry and a local archive publish alike. The development workspace's archive runtime installs the archive it
// builds through InstallPluginFromPath ("plugin.install-archive"), so it is the second case. A development link is not
// one: see TestDevLinkOverAnArchiveInstallPublishesNothingFromItsStaleAssets.
func TestExtensionSourceFromRegistryAndArchiveInstalls(t *testing.T) {
	t.Setenv("OMNIVIEW_DISABLE_UI_EXTENSIONS", "")
	pm := newTestManager(t)
	// The registry: the download's signature and checksum are verified, and so is the extracted archive.
	installSignedExtension(t, pm, "from-registry", extensionPackage(t, "from-registry", ""))
	// A local archive carries no signature and no digest.
	archive := extensionPackage(t, "from-archive", "")
	_, err := pm.InstallPluginFromPath(archive)
	require.NoError(t, err)

	current, seen := make(map[string]string), make(map[string]bool)
	issued := func(id, load string) string {
		t.Helper()
		generation := extensionGeneration(t, pm, id)
		require.False(t, seen[generation], "%s: %s must not reuse a generation", id, load)
		seen[generation], current[id] = true, generation
		return generation
	}
	for _, id := range []string{"from-registry", "from-archive"} {
		row := listedPlugin(t, pm, id)
		require.NotNil(t, row.Extension, id)
		require.Equal(t, extensionManifestFor(id), row.Extension.Manifest, "%s publishes its manifest byte for byte", id)
		require.Empty(t, row.Extension.Error, id)
		issued(id, "its install")
		views, readErr := pm.ReadExtensionAsset(id, current[id], "views")
		require.NoError(t, readErr, id)
		require.Equal(t, extensionViewsFor(id), views, id)
	}

	// A reload, and the very same archive installed again, swap a source in place: a new generation every time, and
	// nothing of the old one answers any more.
	swap := func(id, load string, replace func()) {
		t.Helper()
		old := current[id]
		replace()
		fresh := issued(id, load)
		_, readErr := pm.ReadExtensionAsset(id, old, "views")
		require.ErrorIs(t, readErr, errExtensionUnavailable, "%s after %s", id, load)
		_, readErr = pm.ReadExtensionAsset(id, fresh, "views")
		require.NoError(t, readErr, "%s after %s", id, load)
	}
	for _, id := range []string{"from-registry", "from-archive"} {
		for range 3 {
			swap(id, "a reload", func() {
				_, reloadErr := pm.ReloadPlugin(id)
				require.NoError(t, reloadErr)
			})
		}
	}
	for range 3 {
		swap("from-archive", "a reinstall of the same archive", func() {
			_, installErr := pm.InstallPluginFromPath(archive)
			require.NoError(t, installErr)
		})
	}
	for range 2 {
		require.Equal(t, current["from-archive"], extensionGeneration(t, pm, "from-archive"), "listing issues nothing")
	}
}

// A development link keeps only plugin.yaml and bin under plugins/<id>: its interface comes from its dev server, so it
// publishes no source until one is served from there. What an earlier install of the same ID left under assets is the
// build of another time, and is never read for the link.
func TestDevLinkOverAnArchiveInstallPublishesNothingFromItsStaleAssets(t *testing.T) {
	t.Setenv(devcontract.WorkspaceEnvironment, "")
	pm := newTestManager(t)
	pm.devServerMgr = &transactionDevServers{}
	installExtension(t, pm, "flux", tarEntry{name: "assets/entry.js", mode: 0644, body: "page"})
	old := extensionGeneration(t, pm, "flux")

	_, err := pm.InstallDevPluginFromPath(devSourceFixture(t, uiOnlyYaml))
	require.NoError(t, err)

	stale, err := pm.pluginsRoot.ReadFile("flux/assets/views.js")
	require.NoError(t, err)
	require.Equal(t, extensionViewsFor("flux"), string(stale), "the files of the archive install are still there")
	row := listedPlugin(t, pm, "flux")
	require.True(t, row.DevMode)
	require.Nil(t, row.Extension, "and none of them is published for the link")
	require.NotNil(t, row.HasPage, "the link has said nothing of its page yet, and says there is none until its dev server answers")
	require.False(t, *row.HasPage, "so that nothing of the archive's page is promised")
	_, err = pm.ReadExtensionAsset("flux", old, "views")
	require.ErrorIs(t, err, errExtensionUnavailable)
}

func TestExtensionSourceNeedsARunningEnabledLoad(t *testing.T) {
	t.Run("a pending archive publication", func(t *testing.T) {
		pm := newTestManager(t)
		installExtension(t, pm, "flux")
		generation := extensionGeneration(t, pm, "flux")
		require.NoError(t, pm.beginArchivePersistence("flux"))
		requireNoSource(t, pm, "flux", generation, "a candidate can be Running before its commit is durable")
		require.False(t, *listedPlugin(t, pm, "flux").HasPage, "and its ordinary page is withheld too")
		pm.endArchivePersistence("flux")
		require.Equal(t, generation, extensionGeneration(t, pm, "flux"), "an aborted publication leaves the load as it was")
	})
	t.Run("a disabled plugin", func(t *testing.T) {
		pm := newTestManager(t)
		installExtension(t, pm, "flux")
		generation := extensionGeneration(t, pm, "flux")
		_, err := pm.SetPluginEnabled("flux", false)
		require.NoError(t, err)
		requireNoSource(t, pm, "flux", generation, "disabled")
		_, err = pm.SetPluginEnabled("flux", true)
		require.NoError(t, err)
		requireNoSource(t, pm, "flux", generation, "enabling alone does not run the plugin")
	})
}

func TestExtensionHasPageFollowsTheManifest(t *testing.T) {
	pm := newTestManager(t)
	installExtension(t, pm, "owner", tarEntry{name: "assets/entry.js", mode: 0644, body: "page"})
	installExtension(t, pm, "route-less")
	// A package with no manifest is an ordinary plugin: nothing about it changes.
	_, err := pm.InstallPluginFromPath(writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: strings.Replace(uiOnlyYaml, "id: flux", "id: plain", 1)},
		{name: "assets/entry.js", mode: 0644, body: "page"},
	}))
	require.NoError(t, err)
	_, err = pm.InstallPluginFromPath(extensionPackage(t, "heavy", strings.Repeat(" ", extensionManifestLimit+1)))
	require.NoError(t, err)
	_, err = pm.InstallPluginFromPath(writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: strings.Replace(uiOnlyYaml, "id: flux", "id: broken", 1)},
		{name: "assets/extensions.v2.json", mode: 0644, dir: true},
	}))
	require.NoError(t, err)

	owner := listedPlugin(t, pm, "owner")
	require.NotNil(t, owner.HasPage)
	require.True(t, *owner.HasPage)
	require.NotNil(t, owner.Extension)

	routeless := listedPlugin(t, pm, "route-less")
	require.NotNil(t, routeless.HasPage)
	require.False(t, *routeless.HasPage, "a route-less contributor loads no page")
	require.NotNil(t, routeless.Extension)

	plain := listedPlugin(t, pm, "plain")
	require.Nil(t, plain.HasPage)
	require.Nil(t, plain.Extension)

	heavy := listedPlugin(t, pm, "heavy")
	require.NotNil(t, heavy.Extension)
	require.NotEmpty(t, heavy.Extension.Generation)
	require.Empty(t, heavy.Extension.Manifest)
	require.Equal(t, "extensions.v2.json is larger than 256 KiB.", heavy.Extension.Error)

	broken := listedPlugin(t, pm, "broken")
	require.NotNil(t, broken.Extension)
	require.Equal(t, "extensions.v2.json could not be read.", broken.Extension.Error)

	// The page is known, not guessed, while the plugin runs no more: a window never tries to load a page that is not there.
	pm.retireExtension("route-less")
	crashed := listedPlugin(t, pm, "route-less")
	require.Nil(t, crashed.Extension)
	require.NotNil(t, crashed.HasPage)
	require.False(t, *crashed.HasPage)

	// A manifest of exactly the limit is published.
	require.NoError(t, pm.pluginsRoot.WriteFile("owner/assets/extensions.v2.json", []byte(strings.Repeat(" ", extensionManifestLimit)), 0644))
	_, err = pm.ReloadPlugin("owner")
	require.NoError(t, err)
	exact := listedPlugin(t, pm, "owner")
	require.NotNil(t, exact.Extension)
	require.Empty(t, exact.Extension.Error)
	require.Len(t, exact.Extension.Manifest, extensionManifestLimit)
}

// A file that is not UTF-8 is not JSON. Published, its bytes would be replaced on the way to the window, which would then run a manifest that no check of the host had read.
func TestAManifestThatIsNotUTF8IsNotPublished(t *testing.T) {
	pm := newTestManager(t)
	item := func(label string) string {
		return `{"schemaVersion":2,"id":"raw","points":[],"offers":[{"id":"cost","kind":"item","label":"` + label + `","protocol":"host/status-item@1","requests":["plugin"],"order":101}],"bindings":[{"offer":"cost","target":"host/status-bar"}]}`
	}
	_, err := pm.InstallPluginFromPath(extensionPackage(t, "raw", item("Cost \xff")))
	require.NoError(t, err)

	raw := listedPlugin(t, pm, "raw")
	require.NotNil(t, raw.Extension)
	require.Empty(t, raw.Extension.Manifest)
	require.Equal(t, "extensions.v2.json could not be read.", raw.Extension.Error)

	// Nothing was pinned for the load: the file made right is read, and held to the rules of the host.
	require.NoError(t, pm.pluginsRoot.WriteFile("raw/assets/extensions.v2.json", []byte(item("Cost")), 0644))
	require.Equal(t, `Extension manifest order of offer "cost": expected a whole number from 0 to 100`, listedPlugin(t, pm, "raw").Extension.Error)
}

// A manifest that offers to the points the host declares against the rules of the catalogue is published as the sentence that says so, as one that is too large is: the
// window refuses the source with it and decodes nothing. The digest it pinned stays pinned, so other bytes under the same load are no manifest either.
func TestAManifestThatOffersWronglyToTheHostIsPublishedAsItsSentence(t *testing.T) {
	pm := newTestManager(t)
	item := func(id, more string) string {
		return `{"schemaVersion":2,"id":"` + id + `","points":[],"offers":[{"id":"cost","kind":"item","label":"Cost","protocol":"host/status-item@1","requests":["plugin"]` + more +
			`}],"bindings":[{"offer":"cost","target":"host/status-bar"}]}`
	}
	for id, manifest := range map[string]string{"good": item("good", `,"order":10`), "bad": item("bad", `,"order":101`)} {
		_, err := pm.InstallPluginFromPath(extensionPackage(t, id, manifest))
		require.NoError(t, err)
	}

	good := listedPlugin(t, pm, "good")
	require.NotNil(t, good.Extension)
	require.Empty(t, good.Extension.Error)
	require.Equal(t, item("good", `,"order":10`), good.Extension.Manifest)

	bad := listedPlugin(t, pm, "bad")
	require.NotNil(t, bad.Extension)
	require.NotEmpty(t, bad.Extension.Generation)
	require.Empty(t, bad.Extension.Manifest)
	require.Equal(t, `Extension manifest order of offer "cost": expected a whole number from 0 to 100`, bad.Extension.Error)

	require.NoError(t, pm.pluginsRoot.WriteFile("bad/assets/extensions.v2.json", []byte(item("bad", "")), 0644))
	changed := listedPlugin(t, pm, "bad")
	require.NotNil(t, changed.Extension)
	require.Empty(t, changed.Extension.Manifest)
	require.Equal(t, "extensions.v2.json changed. Reload the plugin to publish it.", changed.Extension.Error)
}

func TestExtensionAssetReadIsBoundedAndContained(t *testing.T) {
	fresh := func(t *testing.T) (*pluginManager, string) {
		t.Helper()
		pm := newTestManager(t)
		installExtension(t, pm, "flux")
		generation := extensionGeneration(t, pm, "flux")
		_, err := pm.ReadExtensionAsset("flux", generation, "views")
		require.NoError(t, err, "the unmodified module reads")
		return pm, generation
	}
	t.Run("a module over the limit", func(t *testing.T) {
		pm, generation := fresh(t)
		const views = "flux/assets/views.js"
		require.NoError(t, pm.pluginsRoot.WriteFile(views, []byte(strings.Repeat("a", extensionModuleLimit)), 0644))
		_, err := pm.ReadExtensionAsset("flux", generation, "views")
		require.NoError(t, err, "a module of exactly the limit reads")
		require.NoError(t, pm.pluginsRoot.WriteFile(views, []byte(strings.Repeat("a", extensionModuleLimit+1)), 0644))
		_, err = pm.ReadExtensionAsset("flux", generation, "views")
		require.ErrorIs(t, err, errExtensionUnavailable)
		require.NoError(t, pm.pluginsRoot.WriteFile(views, nil, 0644))
		_, err = pm.ReadExtensionAsset("flux", generation, "views")
		require.ErrorIs(t, err, errExtensionUnavailable, "an empty module is no module")
	})
	t.Run("a linked module", func(t *testing.T) {
		pm, generation := fresh(t)
		views := pm.pluginsRoot.ResolvePath("flux/assets/views.js")
		require.NoError(t, os.Remove(views))
		if err := os.Symlink("extensions.js", views); err != nil {
			t.Skipf("cannot create a symlink here: %v", err)
		}
		naive, err := os.ReadFile(views)
		require.NoError(t, err)
		require.Equal(t, extensionTestFeatures, string(naive), "the link is live: a plain read follows it")
		_, err = pm.ReadExtensionAsset("flux", generation, "views")
		require.ErrorIs(t, err, errExtensionUnavailable)
	})
	t.Run("a linked asset directory", func(t *testing.T) {
		pm, generation := fresh(t)
		assets := pm.pluginsRoot.ResolvePath("flux/assets")
		require.NoError(t, os.Rename(assets, assets+"-other"))
		if err := os.Symlink(filepath.Base(assets)+"-other", assets); err != nil {
			t.Skipf("cannot create a directory symlink here: %v", err)
		}
		naive, err := os.ReadFile(filepath.Join(assets, "views.js"))
		require.NoError(t, err)
		require.Equal(t, extensionViewsFor("flux"), string(naive), "the link is live: a plain read follows it")
		_, err = pm.ReadExtensionAsset("flux", generation, "views")
		require.ErrorIs(t, err, errExtensionUnavailable)
		require.Nil(t, listedPlugin(t, pm, "flux").Extension, "a linked tree publishes no manifest either")
	})
	t.Run("a FIFO", func(t *testing.T) {
		pm, generation := fresh(t)
		for _, name := range []string{"views.js", "extensions.v2.json"} {
			member := pm.pluginsRoot.ResolvePath("flux/assets/" + name)
			require.NoError(t, os.Remove(member))
			if err := makeFIFO(member); err != nil {
				t.Skipf("cannot create a FIFO here: %v", err)
			}
		}
		done := make(chan error, 2)
		go func() {
			_, err := pm.ReadExtensionAsset("flux", generation, "views")
			done <- err
		}()
		go func() {
			listed := pm.ListPlugins() // opening a FIFO that nobody writes would block for ever
			if len(listed) != 1 || listed[0].Extension == nil || listed[0].Extension.Error == "" {
				done <- errors.New("the listing does not say that the manifest could not be read")
				return
			}
			done <- errExtensionUnavailable
		}()
		for range 2 {
			select {
			case err := <-done:
				require.ErrorIs(t, err, errExtensionUnavailable)
			case <-time.After(10 * time.Second):
				t.Fatal("reading a FIFO blocked")
			}
		}
	})
	t.Run("a read that spans a reload", func(t *testing.T) {
		pm, generation := fresh(t)
		data, err := pm.readCurrentAsset("flux", generation, extensionViewsFile, pm.readInstallAsset)
		require.NoError(t, err, "without a reload the same read answers")
		require.Equal(t, extensionViewsFor("flux"), string(data))
		spanning := func(s *extensionInstall, name string, limit int64) ([]byte, error) {
			_, reloadErr := pm.ReloadPlugin(s.id) // the plugin is replaced while its module is being read
			require.NoError(t, reloadErr)
			return pm.readInstallAsset(s, name, limit)
		}
		data, err = pm.readCurrentAsset("flux", generation, extensionViewsFile, spanning)
		require.ErrorIs(t, err, errExtensionUnavailable)
		require.Nil(t, data, "bytes read across the reload do not escape")
	})
}

func TestExtensionAssetIsNeverAnotherPluginsAsset(t *testing.T) {
	setup := func(t *testing.T) (*pluginManager, string, string) {
		t.Helper()
		pm := newTestManager(t)
		installExtension(t, pm, "alpha")
		installExtension(t, pm, "beta")
		alpha, beta := extensionGeneration(t, pm, "alpha"), extensionGeneration(t, pm, "beta")
		got, err := pm.ReadExtensionAsset("beta", beta, "views")
		require.NoError(t, err)
		require.Equal(t, extensionViewsFor("beta"), got, "each plugin reads its own module")
		return pm, alpha, beta
	}
	t.Run("a generation names one plugin", func(t *testing.T) {
		pm, alpha, beta := setup(t)
		_, err := pm.ReadExtensionAsset("beta", alpha, "views")
		require.ErrorIs(t, err, errExtensionUnavailable)
		_, err = pm.ReadExtensionAsset("alpha", beta, "views")
		require.ErrorIs(t, err, errExtensionUnavailable)
	})
	for name, redirect := range map[string]struct{ link, target string }{
		"a linked module":          {"beta/assets/views.js", "../../alpha/assets/views.js"},
		"a linked asset directory": {"beta/assets", "../alpha/assets"},
		"a linked plugin":          {"beta", "alpha"},
	} {
		t.Run(name, func(t *testing.T) {
			pm, _, beta := setup(t)
			link := pm.pluginsRoot.ResolvePath(redirect.link)
			require.NoError(t, os.Rename(link, link+"-moved"))
			if err := os.Symlink(redirect.target, link); err != nil {
				t.Skipf("cannot create a symlink here: %v", err)
			}
			naive, err := os.ReadFile(pm.pluginsRoot.ResolvePath("beta/assets/views.js"))
			require.NoError(t, err)
			require.Equal(t, extensionViewsFor("alpha"), string(naive), "the redirect is live: a plain read of beta's module returns alpha's")
			got, err := pm.ReadExtensionAsset("beta", beta, "views")
			require.ErrorIs(t, err, errExtensionUnavailable)
			require.Empty(t, got)
		})
	}
}

func TestExtensionSourceFollowsAnArchiveUpdate(t *testing.T) {
	pm := newTestManager(t)
	installExtension(t, pm, "flux")
	old := extensionGeneration(t, pm, "flux")
	var withheld, announced int
	pm.emitter = extensionEventFunc(func(event string, data ...any) {
		switch event {
		case EventStateChange:
			if change, ok := data[0].(StateChangePayload); ok && change.To == lifecycle.PhaseRunning {
				// The candidate is Running before its commit is durable: it is not current yet. The state machine holds its lock
				// while it notifies, so this must not list the plugin, which reads the phase.
				pm.recordsMu.RLock()
				current := pm.extensionCurrentLocked("flux", pm.extensionInstalls["flux"])
				pm.recordsMu.RUnlock()
				require.False(t, current, "Running alone cannot publish an in-progress install")
				withheld++
			}
		case EventInventoryChanged:
			require.Equal(t, []any{InventoryChangedPayload{PluginID: "flux"}}, data)
			require.NotEqual(t, old, extensionGeneration(t, pm, "flux"), "the committed candidate is announced under its own generation")
			announced++
		}
	})
	_, err := pm.InstallPluginFromPath(writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: uiOnlyYaml},
		{name: "assets/extensions.v2.json", mode: 0644, body: extensionManifestFor("flux")},
		{name: "assets/extensions.js", mode: 0644, body: extensionTestFeatures},
		{name: "assets/views.js", mode: 0644, body: extensionViewsFor("flux") + "\n/* second */"},
	}))
	require.NoError(t, err)
	require.Equal(t, 1, withheld)
	require.Equal(t, 1, announced)
	fresh := extensionGeneration(t, pm, "flux")
	_, err = pm.ReadExtensionAsset("flux", old, "views")
	require.ErrorIs(t, err, errExtensionUnavailable, "the replaced load answers nothing")
	views, err := pm.ReadExtensionAsset("flux", fresh, "views")
	require.NoError(t, err)
	require.True(t, strings.HasSuffix(views, "/* second */"), "the new load reads its own module")
}

func TestExtensionSourceFollowsAnArchiveRollback(t *testing.T) {
	pm := newTestManager(t)
	installPluginFixture(t, pm, "flux", []string{"resource", "ui"}, true)
	require.NoError(t, pm.pluginsRoot.MkdirAll("flux/assets", 0755))
	require.NoError(t, pm.pluginsRoot.WriteFile("flux/assets/extensions.v2.json", []byte(extensionManifestFor("flux")), 0644))
	require.NoError(t, pm.pluginsRoot.WriteFile("flux/assets/views.js", []byte("original module"), 0644))
	pm.backendFactory = func(metadata config.PluginMeta, _ string) (plugintypes.PluginBackend, error) {
		if metadata.Version == "0.4.0" {
			return nil, errors.New("candidate RPC startup rejected")
		}
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": metadata.Version}}), nil
	}
	_, err := pm.LoadPlugin("flux", nil)
	require.NoError(t, err)
	require.NoError(t, pm.writePluginStateJSON())
	old := extensionGeneration(t, pm, "flux")
	announced := 0
	pm.emitter = extensionEventFunc(func(event string, data ...any) {
		if event == EventInventoryChanged {
			require.Equal(t, []any{InventoryChangedPayload{PluginID: "flux"}}, data)
			announced++
		}
	})
	_, err = pm.InstallPluginFromPath(writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: "id: flux\nversion: 0.4.0\ncapabilities: [resource, ui]\n"},
		{name: "assets/extensions.v2.json", mode: 0644, body: extensionManifestFor("flux")},
		{name: "assets/views.js", mode: 0644, body: "candidate module"},
		{name: "bin/", mode: 0755, dir: true},
		{name: "bin/plugin", mode: 0755, body: "candidate executable"},
	}))
	require.Error(t, err)
	require.Equal(t, 1, announced, "windows are told that the original runs again")
	restored := extensionGeneration(t, pm, "flux")
	require.NotEqual(t, old, restored, "the restored runtime is a new load")
	_, err = pm.ReadExtensionAsset("flux", old, "views")
	require.ErrorIs(t, err, errExtensionUnavailable)
	views, err := pm.ReadExtensionAsset("flux", restored, "views")
	require.NoError(t, err)
	require.Equal(t, "original module", views, "and it serves the original installation, not the rejected candidate")
}

func TestExtensionStartupOverrideWithdrawsEverySource(t *testing.T) {
	pm := newTestManager(t)
	installExtension(t, pm, "flux")
	generation := extensionGeneration(t, pm, "flux")
	t.Setenv("OMNIVIEW_DISABLE_UI_EXTENSIONS", "1")
	off := newTestManager(t)
	off.stateRoot, off.pluginsRoot = pm.stateRoot, pm.pluginsRoot
	_, err := off.LoadPlugin("flux", nil)
	require.NoError(t, err)
	row := listedPlugin(t, off, "flux")
	require.True(t, row.ExtensionsOff, "the window is told that the host started with every extension off, so the Extensions page can say why it is empty")
	require.False(t, listedPlugin(t, pm, "flux").ExtensionsOff, "and a host that started with them on says nothing of it")
	require.Nil(t, row.Extension)
	require.NotNil(t, row.HasPage, "the page is still known: a route-less package does not become a failed page")
	_, err = off.ReadExtensionAsset("flux", generation, "views")
	require.ErrorIs(t, err, errExtensionUnavailable)
	t.Setenv("OMNIVIEW_DISABLE_UI_EXTENSIONS", "")
	require.Nil(t, listedPlugin(t, off, "flux").Extension, "a startup override cannot be cleared in this process")
}

func TestUnpackPluginArchiveChecksTheVerifiedDigest(t *testing.T) {
	archive := extensionPackage(t, "flux", "")
	data, err := os.ReadFile(archive)
	require.NoError(t, err)
	sum := sha256.Sum256(data)
	require.NoError(t, unpackPluginArchive(archive, t.TempDir(), hex.EncodeToString(sum[:]), nil))
	err = unpackPluginArchive(archive, t.TempDir(), strings.Repeat("a", sha256.Size*2), nil)
	require.ErrorContains(t, err, "does not match the reviewed package")
	require.NoError(t, unpackPluginArchive(archive, t.TempDir(), "", nil), "an archive that was not downloaded has no digest to check")
}

// A package that ships only the manifest of extensions v1 offers nothing to this host: that is said of it, and its page is what it was.
func TestAPackageBuiltOnExtensionsV1IsToldToRebuild(t *testing.T) {
	pm := newTestManager(t)
	for id, entries := range map[string][]tarEntry{"paged": {{name: "assets/entry.js", mode: 0644, body: "page"}}, "route-less": nil} {
		all := append([]tarEntry{
			{name: "plugin.yaml", mode: 0644, body: strings.Replace(uiOnlyYaml, "id: flux", "id: "+id, 1)},
			{name: "assets/extensions.v1.json", mode: 0644, body: `{"schemaVersion":1}`},
		}, entries...)
		_, err := pm.InstallPluginFromPath(writeTestTarball(t, all))
		require.NoError(t, err)

		row := listedPlugin(t, pm, id)
		require.NotNil(t, row.HasPage, id)
		require.Equal(t, id == "paged", *row.HasPage, id)
		require.NotNil(t, row.Extension, id)
		require.NotEmpty(t, row.Extension.Generation, id)
		require.Empty(t, row.Extension.Manifest, id)
		require.Equal(t, "Built on extensions v1. Rebuild it for v2.", row.Extension.Error, id)
	}
}
