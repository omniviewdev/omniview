package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// pluginIcons answers the image a plugin declares for itself: the plugin manager, which knows whether a plugin is installed or linked to its source tree.
type pluginIcons interface {
	PluginIcon(id string) (plugin.IconImage, error)
}

// PluginAssetHandler serves plugin assets from the local filesystem.
// It is used as middleware in the Wails v3 AssetOptions to handle
// requests for plugin-specific static files (JS, CSS, images, fonts),
// and for the icon each plugin declares (`/_/plugins/<id>/icon`).
type PluginAssetHandler struct {
	logger    logging.Logger
	stateRoot *appstate.ScopedRoot
	icons     pluginIcons
}

// NewPluginAssetHandler creates a new PluginAssetHandler.
func NewPluginAssetHandler(logger logging.Logger, stateRoot *appstate.ScopedRoot, icons pluginIcons) *PluginAssetHandler {
	return &PluginAssetHandler{
		logger:    logger,
		stateRoot: stateRoot,
		icons:     icons,
	}
}

// allowedPathRegex is compiled once at init — regexp.MustCompile is expensive
// and should not be called on every HTTP request.
var allowedPathRegex = regexp.MustCompile(
	`^/plugins/[^/]+/(assets|dist)/.*\.(js|css|png|jpg|jpeg|gif|svg|ico|woff|woff2|ttf|html|js\.map)$`,
)

func isAllowed(path string) bool {
	return allowedPathRegex.MatchString(path)
}

func forceMimeType(path string) string {
	switch {
	case strings.HasSuffix(path, ".js.map"):
		return "application/javascript"
	case strings.HasSuffix(path, ".js"):
		return "application/javascript"
	case strings.HasSuffix(path, ".css"):
		return "text/css"
	case strings.HasSuffix(path, ".png"):
		return "image/png"
	case strings.HasSuffix(path, ".jpg"), strings.HasSuffix(path, ".jpeg"):
		return "image/jpeg"
	case strings.HasSuffix(path, ".gif"):
		return "image/gif"
	case strings.HasSuffix(path, ".svg"):
		return "image/svg+xml"
	case strings.HasSuffix(path, ".ico"):
		return "image/x-icon"
	case strings.HasSuffix(path, ".woff"):
		return "font/woff"
	case strings.HasSuffix(path, ".woff2"):
		return "font/woff2"
	case strings.HasSuffix(path, ".ttf"):
		return "font/ttf"
	case strings.HasSuffix(path, ".html"):
		return "text/html"
	default:
		return "text/plain"
	}
}

// ServeHTTP handles HTTP requests for plugin assets.
func (h *PluginAssetHandler) ServeHTTP(res http.ResponseWriter, req *http.Request) {
	var err error
	ctx := req.Context()
	respondUnauthorized := func() {
		res.WriteHeader(http.StatusUnauthorized)
		if _, err = res.Write([]byte("Unauthorized")); err != nil {
			telemetryutil.LogError(ctx, h.logger, logging.LevelError, "error writing unauthorized response", err)
		}
	}

	requestedFilename := req.URL.Path

	// must start with /_/
	if !strings.HasPrefix(requestedFilename, "/_/") {
		respondUnauthorized()
		return
	}
	requestedFilename = strings.TrimPrefix(requestedFilename, "/_/")

	// Normalize the path to prevent traversal via sequences like "foo/../bar".
	requestedFilename = path.Clean(requestedFilename)

	h.logger.Debugw(ctx, "requested file", "path", requestedFilename)

	if id, ok := plugin.IconRoute(requestedFilename); ok {
		h.serveIcon(res, req, id)
		return
	}
	if !isAllowed("/" + requestedFilename) {
		respondUnauthorized()
		return
	}
	// plugins/<id>/…: the host runs no plugin whose id the rule refuses, so it serves none of its code. And it serves a plugin's code only from the directory that is named the id byte for byte: on a file
	// system that ignores case, plugins/acme would otherwise open the directory of a refused plugin Acme.
	if rest, found := strings.CutPrefix(requestedFilename, "plugins/"); found {
		if id, _, _ := strings.Cut(rest, "/"); plugin.IDRefused(id) || !h.pluginDirectoryNamed(id) {
			http.NotFound(res, req)
			return
		}
	}

	// ScopedRoot enforces containment — no manual checks needed.
	fileData, err := h.stateRoot.ReadFile(requestedFilename)
	if err != nil {
		res.WriteHeader(http.StatusBadRequest)
		if _, err = fmt.Fprintf(res, "Could not load file %s", requestedFilename); err != nil {
			telemetryutil.LogError(ctx, h.logger, logging.LevelError, "error serving file", err)
		}
		return
	}

	h.writeAsset(res, req, requestedFilename, fileData)
}

// pluginDirectoryNamed says whether the plugins directory holds an entry whose name is id exactly, as the directory lists it, not as a file system that ignores case would match it.
func (h *PluginAssetHandler) pluginDirectoryNamed(id string) bool {
	entries, err := h.stateRoot.ReadDir("plugins")
	if err != nil {
		return false
	}
	return slices.ContainsFunc(entries, func(entry fs.DirEntry) bool { return entry.Name() == id })
}

// serveIcon answers the icon of a plugin. The plugin manager reads the one file the plugin's manifest names, so no other file of a package is
// reachable by this route. An address that carries the version of the bytes it answers with may be kept for good: another file is another address.
func (h *PluginAssetHandler) serveIcon(res http.ResponseWriter, req *http.Request, id string) {
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		res.Header().Set("Allow", "GET, HEAD")
		res.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var icon plugin.IconImage
	var err error
	if h.icons != nil {
		icon, err = h.icons.PluginIcon(id)
	}
	if h.icons == nil || err != nil {
		http.NotFound(res, req)
		return
	}

	header := res.Header()
	header.Set("Content-Type", icon.ContentType)
	header.Set("X-Content-Type-Options", "nosniff")
	// A picture opened by itself is a document of this origin: no script runs in it and it loads nothing.
	header.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	if req.URL.Query().Get("v") == icon.Version {
		header.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		header.Set("Cache-Control", "no-store")
	}

	http.ServeContent(res, req, "icon", time.Time{}, bytes.NewReader(plugin.IconForScheme(icon, req.URL.Query().Get("scheme"))))
}

func (h *PluginAssetHandler) writeAsset(res http.ResponseWriter, req *http.Request, requestedFilename string, fileData []byte) {
	// Only allowlisted paths reach here. Serve bytes as the declared asset type:
	// content inside a script or stylesheet must not turn it into an HTML document.
	contentType := forceMimeType(requestedFilename)
	h.logger.Infow(req.Context(), "content type", "type", contentType)
	res.Header().Set("Content-Type", contentType)
	res.Header().Set("X-Content-Type-Options", "nosniff")

	// Plugin updates replace stable chunk and stylesheet filenames in place.
	// Every asset must bypass persistent caches, not just the entry module.
	res.Header().Set("Cache-Control", "no-store")

	http.ServeContent(res, req, requestedFilename, time.Time{}, bytes.NewReader(fileData))
}

// Middleware returns an application.Middleware that intercepts plugin asset
// requests (those prefixed with /_/) and delegates them to the
// PluginAssetHandler. All other requests pass through to the next handler.
func (h *PluginAssetHandler) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/_/") {
			h.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
