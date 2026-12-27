package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

func TestPluginAssetUpgradeDoesNotCacheStableChunkNames(t *testing.T) {
	state := appstate.NewTestService(t)
	root := state.RootDir()
	require.NoError(t, root.MkdirAll("plugins/kubernetes/assets", 0755))
	handler := NewPluginAssetHandler(logging.NewNop(), root, nil)
	for _, asset := range []string{"entry.js", "entry2.js", "ResourceView.js", "styles.css"} {
		t.Run(asset, func(t *testing.T) {
			filename := "plugins/kubernetes/assets/" + asset
			for _, generation := range []string{"old generation", "new generation"} {
				require.NoError(t, root.WriteFile(filename, []byte(generation), 0644))
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/_/"+filename, nil))
				require.Equal(t, http.StatusOK, response.Code)
				require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
				require.Equal(t, generation, response.Body.String())
			}
		})
	}
}

// The JavaScript of a plugin whose id the rule refuses is not served, whatever the plugin's directory holds: the host never loads what it does not run.
func TestAssetsOfAPluginWhoseIDIsRefusedAreNotServed(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	handler := NewPluginAssetHandler(logging.NewNop(), root, nil)
	for _, id := range []string{"acme_widgets", "Acme", "omniview", "acme..widgets", "-acme", strings.Repeat("a", 64)} {
		require.NoError(t, root.MkdirAll("plugins/"+id+"/assets", 0755))
		require.NoError(t, root.WriteFile("plugins/"+id+"/assets/entry.js", []byte("export default 1"), 0644))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/_/plugins/"+id+"/assets/entry.js", nil))
		require.Equal(t, http.StatusNotFound, response.Code, id)
		require.NotContains(t, response.Body.String(), "export default", id)
	}
	require.NoError(t, root.MkdirAll("plugins/acme-widgets/assets", 0755))
	require.NoError(t, root.WriteFile("plugins/acme-widgets/assets/entry.js", []byte("export default 1"), 0644))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/_/plugins/acme-widgets/assets/entry.js", nil))
	require.Equal(t, http.StatusOK, response.Code)
}

// On a file system that ignores case, plugins/acme also names the directory of a refused plugin Acme. A plugin's assets are served only from the directory whose name is the requested id byte for byte.
func TestAssetsAreServedOnlyFromTheDirectoryOfTheExactID(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	handler := NewPluginAssetHandler(logging.NewNop(), root, nil)
	require.NoError(t, root.MkdirAll("plugins/Acme/assets", 0755))
	require.NoError(t, root.WriteFile("plugins/Acme/assets/entry.js", []byte("export default 1"), 0644))

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/_/plugins/acme/assets/entry.js", nil))

	require.Equal(t, http.StatusNotFound, response.Code)
	require.NotContains(t, response.Body.String(), "export default")
}

func TestPluginAssetIsServedAsItsDeclaredType(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	require.NoError(t, root.MkdirAll("plugins/owner/assets", 0755))
	require.NoError(t, root.WriteFile("plugins/owner/assets/chunk.js", []byte("<!doctype html><script>alert(1)</script>"), 0644))
	handler := NewPluginAssetHandler(logging.NewNop(), root, nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/_/plugins/owner/assets/chunk.js", nil))
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, "application/javascript", response.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", response.Header().Get("X-Content-Type-Options"))
}

type fakePluginIcons map[string]plugin.IconImage

func (f fakePluginIcons) PluginIcon(id string) (plugin.IconImage, error) {
	image, ok := f[id]
	if !ok {
		return plugin.IconImage{}, errors.New("no icon")
	}
	return image, nil
}

func iconRequest(handler *PluginAssetHandler, method, target string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(method, target, nil))
	return response
}

func TestPluginIconIsServedAsTheTypeThePluginManagerSays(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	image := plugin.IconImage{Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), ContentType: "image/svg+xml", Version: "0123456789abcdef"}
	handler := NewPluginAssetHandler(logging.NewNop(), root, fakePluginIcons{"flux": image})

	response := iconRequest(handler, http.MethodGet, plugin.IconAddress("flux", image.Version))
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, "image/svg+xml", response.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", response.Header().Get("X-Content-Type-Options"))
	require.Contains(t, response.Header().Get("Content-Security-Policy"), "sandbox", "a picture opened by itself runs no script of this origin")
	require.Equal(t, string(image.Data), response.Body.String())
	require.Equal(t, "private, max-age=31536000, immutable", response.Header().Get("Cache-Control"), "an address that names these bytes may be kept for good")

	// The bytes of now answer an address made for other bytes, and no cache keeps them.
	stale := iconRequest(handler, http.MethodGet, plugin.IconAddress("flux", "ffffffffffffffff"))
	require.Equal(t, http.StatusOK, stale.Code)
	require.Equal(t, string(image.Data), stale.Body.String())
	require.Equal(t, "no-store", stale.Header().Get("Cache-Control"))
	require.Equal(t, "no-store", iconRequest(handler, http.MethodGet, "/_/plugins/flux/icon").Header().Get("Cache-Control"))

	head := iconRequest(handler, http.MethodHead, plugin.IconAddress("flux", image.Version))
	require.Equal(t, http.StatusOK, head.Code)
	require.Empty(t, head.Body.String())
}

// The scheme the address asks for is the one the file answers, and each address of the same bytes may be kept for good.
func TestPluginIconIsServedForTheSchemeAskedFor(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	image := plugin.IconImage{Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><style media="(prefers-color-scheme: dark)"/></svg>`), ContentType: "image/svg+xml", Version: "0123456789abcdef"}
	handler := NewPluginAssetHandler(logging.NewNop(), root, fakePluginIcons{"flux": image})

	dark := iconRequest(handler, http.MethodGet, plugin.IconAddress("flux", image.Version)+"&scheme=dark")
	require.Contains(t, dark.Body.String(), `media="(min-width:0px)"`)
	require.Equal(t, "private, max-age=31536000, immutable", dark.Header().Get("Cache-Control"))
	require.Contains(t, iconRequest(handler, http.MethodGet, plugin.IconAddress("flux", image.Version)+"&scheme=light").Body.String(), `media="(max-width:0px)"`)
}

func TestPluginIconRouteAnswersOnlyTheIconOfAPluginThatHasOne(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	require.NoError(t, root.MkdirAll("plugins/flux/assets", 0755))
	require.NoError(t, root.WriteFile("plugins/flux/assets/icon.svg", []byte("<svg/>"), 0644))
	icons := fakePluginIcons{"flux": {Data: []byte("<svg/>"), ContentType: "image/svg+xml", Version: "v"}}
	handler := NewPluginAssetHandler(logging.NewNop(), root, icons)

	require.Equal(t, http.StatusNotFound, iconRequest(handler, http.MethodGet, "/_/plugins/other/icon").Code, "a plugin with no icon")
	require.Equal(t, http.StatusMethodNotAllowed, iconRequest(handler, http.MethodPost, "/_/plugins/flux/icon").Code)
	require.Equal(t, http.StatusUnauthorized, iconRequest(handler, http.MethodGet, "/_/plugins/flux/icon/extra").Code, "a path that is not the route is not allowed")
	require.Equal(t, http.StatusUnauthorized, iconRequest(handler, http.MethodGet, "/_/plugins/../flux/icon").Code, "a path is cleaned before it is read as a route")
	require.Equal(t, http.StatusOK, iconRequest(handler, http.MethodGet, "/_/plugins/flux/assets/icon.svg").Code, "the asset route is as it was")

	none := NewPluginAssetHandler(logging.NewNop(), root, nil)
	require.Equal(t, http.StatusNotFound, iconRequest(none, http.MethodGet, "/_/plugins/flux/icon").Code, "a host with no plugin manager has no icons")
}
