package plugin

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// A plugin names its icon in `icon_url` of plugin.yaml: an image file of its package, as a path relative to the package root
// ("assets/icon.svg"). The host resolves it, so that a plugin shows its own mark whether or not its process or its dev server
// runs: it reads the file from the installed package, or from the source tree of a development link, and describes it to the
// window as an address on the host's own origin that the asset handler answers (PluginIcon). `icon` keeps the glyph name the
// older shell reads; `icon_url` was never read for an installed plugin before, and a value that is not a path of the package (an
// address on the web) names no icon here: the host loads nothing a manifest points at off the machine.

const (
	// iconLimit bounds an icon file. A brand mark is a few kilobytes and every window draws it in every frame that shows the plugin.
	iconLimit = 256 << 10
	// iconDigestBytes is how much of the digest of an icon's bytes the address carries: sixteen hexadecimal digits.
	iconDigestBytes = 8
	// iconAssetPrefix and iconRouteSuffix surround the plugin ID in the path of its icon on the asset handler's `/_/` route.
	iconAssetPrefix = "plugins/"
	iconRouteSuffix = "/icon"
	iconRoutePrefix = "/_/" + iconAssetPrefix
	// webpHeaderLength is how many bytes of a WebP file say what it is: "RIFF", the size, "WEBP".
	webpHeaderLength = 12
	// svgType is the type of the one icon format that has text to answer a colour scheme with.
	svgType = "image/svg+xml"
)

var errIconUnavailable = errors.New("plugin icon unavailable")

// schemeFeature is the media feature by which an SVG has other colours for a dark scheme or a light one.
var schemeFeature = regexp.MustCompile(`(?i)\(\s*prefers-color-scheme\s*:\s*(dark|light)\s*\)`)

// An image of an SVG answers `prefers-color-scheme` with the system's scheme (WebKit does, whatever the element says), and the app's theme may be the
// other one. The address of such an icon ends `scheme=auto`; the window asks for `scheme=light` or `scheme=dark` in its place, and is answered with the
// file in which the feature is true or false by the scheme asked for. A window keeps an answer for good, and the version names the bytes of the file and not
// what is made of them: `r` numbers the rewrite, and is raised when IconForScheme answers otherwise for the same bytes.
const schemeAuto = "&r=1&scheme=auto"

// IconForScheme is the icon as a window with a light or a dark theme draws it. An icon that asks nothing of the scheme, and a scheme that is neither, are the bytes of the file.
func IconForScheme(icon IconImage, scheme string) []byte {
	if icon.ContentType != svgType || (scheme != "light" && scheme != "dark") {
		return icon.Data
	}

	return schemeFeature.ReplaceAllFunc(icon.Data, func(feature []byte) []byte {
		// A width is at least 0 and more than 0 where an image is drawn: the first holds always, the second never. Both stand wherever a feature does.
		if strings.EqualFold(string(schemeFeature.FindSubmatch(feature)[1]), scheme) {
			return []byte("(min-width:0px)")
		}

		return []byte("(max-width:0px)")
	})
}

// IconImage is a plugin's icon as the asset handler serves it.
type IconImage struct {
	Data        []byte
	ContentType string
	// Version names these bytes: the `v` of the address that describes the icon (IconAddress). A request that names another version
	// asks for bytes that are gone, and is answered with the bytes of now, which no cache may keep.
	Version string
}

// IconAddress is where the host serves a plugin's icon, on its own origin: what `PluginInfo.IconURL` holds (followed by `scheme=auto` for an icon with
// colours for both schemes). The version is the one of the bytes the address was made for, so a changed file is a new address and an unchanged one may
// be cached for good.
func IconAddress(id, version string) string {
	return iconRoutePrefix + url.PathEscape(id) + iconRouteSuffix + "?v=" + version
}

// IconRoute reads the plugin an asset path asks the icon of: `plugins/<id>/icon`, as the asset handler has it once the `/_/` is off and the path is clean.
func IconRoute(assetPath string) (string, bool) {
	rest, found := strings.CutPrefix(assetPath, iconAssetPrefix)
	if !found {
		return "", false
	}
	id, found := strings.CutSuffix(rest, iconRouteSuffix)
	return id, found && id != "" && !strings.Contains(id, "/")
}

// iconType answers the type a file name declares, and nothing for a type the host does not serve as an icon.
func iconType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".svg":
		return svgType
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	default:
		return ""
	}
}

// iconPath reads what a manifest declares as its icon: a clean path inside the package and the type its extension names. A value that is
// anything else (an address, an absolute path, a path that climbs out of the package, a glyph name, a type the host does not serve) names no icon.
func iconPath(declared string) (string, string, bool) {
	name := strings.TrimSpace(declared)
	if name == "" || strings.ContainsAny(name, "\\:?#\x00") || path.IsAbs(name) {
		return "", "", false
	}
	clean := path.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", "", false
	}
	contentType := iconType(clean)
	return clean, contentType, contentType != ""
}

// doctypeEnd is where the doctype that data begins with closes: the index of the first `>` outside a quoted literal. It is -1 for one that does not close, and
// for one with an internal subset (a `[` outside a literal), which may define entities.
func doctypeEnd(data []byte) int {
	var quote byte
	for at, c := range data {
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '[':
			return -1
		case c == '>':
			return at
		}
	}

	return -1
}

// svgDocument reports whether data begins as an SVG document: an optional byte order mark, an XML declaration, comments and a doctype with no
// internal subset, then the `svg` element. A page that is not that is not an icon, whatever its file is called.
func svgDocument(data []byte) bool {
	rest := bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	for {
		rest = bytes.TrimLeft(rest, " \t\r\n")
		var end string
		switch {
		case bytes.HasPrefix(rest, []byte("<?")):
			end = "?>"
		case bytes.HasPrefix(rest, []byte("<!--")):
			end = "-->"
		case bytes.HasPrefix(rest, []byte("<!DOCTYPE")):
			closing := doctypeEnd(rest)
			if closing < 0 {
				return false
			}
			rest = rest[closing+1:]
			continue
		default:
			const tag = "<svg"
			return len(rest) > len(tag) && string(rest[:len(tag)]) == tag && strings.IndexByte(" \t\r\n>/", rest[len(tag)]) >= 0
		}
		at := bytes.Index(rest, []byte(end))
		if at < 0 {
			return false
		}
		rest = rest[at+len(end):]
	}
}

// iconMatches reports whether the bytes are of the type the file name declared.
func iconMatches(contentType string, data []byte) bool {
	switch contentType {
	case svgType:
		return svgDocument(data)
	case "image/png":
		return bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n"))
	case "image/jpeg":
		return bytes.HasPrefix(data, []byte("\xFF\xD8\xFF"))
	case "image/webp":
		return len(data) >= webpHeaderLength && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:webpHeaderLength], []byte("WEBP"))
	default:
		return false
	}
}

func iconVersion(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:iconDigestBytes])
}

// iconSource is where a plugin's package is and what its manifest says of its icon.
type iconSource struct {
	id string
	// devPath is the source tree of a development link, which is where its package is read from. Empty: the plugin is installed.
	devPath  string
	declared string
}

// iconRef is what the host last read of a plugin's icon: enough to see that the file is the one it has described, and to serve it while
// the plugin has no record (a reload deletes it for the whole of the load).
type iconRef struct {
	source      iconSource
	contentType string
	size        int64
	modified    int64
	version     string
	// schemed: the image has colours of its own for a dark scheme or a light one (IconForScheme).
	schemed bool
}

// iconCache is the icons the host has described. Nothing is held for a plugin that declares none.
type iconCache struct {
	mu   sync.Mutex
	refs map[string]*iconRef
}

func (c *iconCache) get(id string) *iconRef {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.refs[id]
}

func (c *iconCache) set(id string, ref *iconRef) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case ref != nil:
		if c.refs == nil {
			c.refs = make(map[string]*iconRef)
		}
		c.refs[id] = ref
	case c.refs != nil:
		delete(c.refs, id)
	}
}

// openIconBundle opens the package of a plugin for reading its icon: an installed one one directory at a time, no component a link (as the assets
// are: assetsRoot), and a development link's source tree through a root that no path or link can leave.
func (pm *pluginManager) openIconBundle(src iconSource) (*os.Root, error) {
	if src.devPath != "" {
		return os.OpenRoot(src.devPath)
	}
	root, err := pm.pluginsRoot.OpenRoot(".")
	if err != nil {
		return nil, errIconUnavailable
	}
	defer root.Close()
	return openDirectDirectory(root, src.id)
}

// describeIcon says what the plugin's icon is now, and nothing when it declares none or the file cannot serve as one. The file is
// read only when it is not the one already described (the same size and the same modification time).
func (pm *pluginManager) describeIcon(src iconSource) *iconRef {
	name, contentType, ok := iconPath(src.declared)
	if !ok {
		pm.icons.set(src.id, nil)
		return nil
	}
	ref := pm.readIcon(src, filepath.FromSlash(name), contentType)
	pm.icons.set(src.id, ref)
	return ref
}

func (pm *pluginManager) readIcon(src iconSource, name, contentType string) *iconRef {
	root, err := pm.openIconBundle(src)
	if err != nil {
		return nil
	}
	defer root.Close()
	before, err := root.Lstat(name)
	if err != nil {
		return nil
	}
	if known := pm.icons.get(src.id); known != nil && known.source == src && known.size == before.Size() && known.modified == before.ModTime().UnixNano() {
		return known
	}
	data, err := readDescribedFile(root, name, before, iconLimit)
	if err != nil || !iconMatches(contentType, data) {
		return nil
	}
	return &iconRef{source: src, contentType: contentType, size: before.Size(), modified: before.ModTime().UnixNano(), version: iconVersion(data),
		schemed: contentType == svgType && schemeFeature.Match(data)}
}

// addIcon gives a descriptor the address of its plugin's icon. It reads the file system, so it runs where addExtensionManifest does: off the records' lock.
func (pm *pluginManager) addIcon(info *plugintypes.PluginInfo) {
	if ref := pm.describeIcon(iconSource{id: info.ID, devPath: info.DevPath, declared: info.Metadata.IconURL}); ref != nil {
		info.IconURL = IconAddress(info.ID, ref.version)
		if ref.schemed {
			info.IconURL += schemeAuto
		}
	}
}

// iconSourceOf is where the plugin's icon is read from: its record, and while it has none (a reload deletes it) what was last described of it.
func (pm *pluginManager) iconSourceOf(id string) (iconSource, bool) {
	pm.recordsMu.RLock()
	record := pm.records[id]
	if record != nil {
		src := iconSource{id: id, devPath: record.DevPath, declared: record.Metadata.IconURL}
		pm.recordsMu.RUnlock()
		return src, true
	}
	pm.recordsMu.RUnlock()
	if ref := pm.icons.get(id); ref != nil {
		return ref.source, true
	}
	return iconSource{id: id, devPath: "", declared: ""}, false
}

// PluginIcon answers the icon a plugin declares: the bytes of the one file its manifest names, as the type that file's extension names and the
// bytes confirm. Nothing else of the package is read. It is the asset handler's, never a Wails method.
func (pm *pluginManager) PluginIcon(id string) (IconImage, error) {
	src, ok := pm.iconSourceOf(id)
	if !ok {
		return IconImage{}, errIconUnavailable
	}
	name, contentType, ok := iconPath(src.declared)
	if !ok {
		return IconImage{}, errIconUnavailable
	}
	root, err := pm.openIconBundle(src)
	if err != nil {
		return IconImage{}, errIconUnavailable
	}
	defer root.Close()
	data, err := readRegularFile(root, filepath.FromSlash(name), iconLimit)
	if err != nil || !iconMatches(contentType, data) {
		return IconImage{}, errIconUnavailable
	}
	return IconImage{Data: data, ContentType: contentType, Version: iconVersion(data)}, nil
}
