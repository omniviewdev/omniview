package plugin

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"sync"
	"syscall"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

const (
	extensionManifestFile  = "extensions.v1.json"
	extensionFeaturesFile  = "extensions.js"
	extensionViewsFile     = "views.js"
	extensionPageEntry     = "entry.js"
	extensionManifestLimit = 256 << 10
	extensionModuleLimit   = 1 << 20
	extensionSegmentLimit  = 128
	builtinPluginOrigin    = "builtin"
)

var (
	errExtensionUnavailable = errors.New("extension asset unavailable")
	errExtensionTooLarge    = errors.New("extension asset too large")
)

// extensionInstall is one load of one plugin. Everything that was bound to it, a read of its module, a related read
// that names it, an answer on its way back, is fenced by it: replacing or removing it under recordsMu cancels life, and
// no later check finds it current, even when the plugin is loaded again from exactly the same files.
type extensionInstall struct {
	machine    *lifecycle.PluginStateMachine
	generation string
	life       context.Context
	cancel     context.CancelFunc

	readsOnce sync.Once
	reads     map[string]declaredRead // local point ID -> declared read; decoded once per generation
	readsErr  error
}

func extensionStartupDisabled() bool { return os.Getenv("OMNIVIEW_DISABLE_UI_EXTENSIONS") == "1" }

func extensionSegment(id string) bool {
	if len(id) == 0 || len(id) > extensionSegmentLimit || id == "constructor" || id == "prototype" || id == "__proto__" {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || i > 0 && (c == '.' || c == '-' || c == '_') {
			continue
		}
		return false
	}
	return true
}

// extensionOwnerID reports whether an ID can name an extension source: a segment that is none of the identities the host reserves.
func extensionOwnerID(id string) bool {
	return id != "host" && id != "visuals" && id != "navigation" && extensionSegment(id)
}

// publishesExtensions reports whether a plugin can have extension points and offers: a user-installed plugin with a UI
// whose ID can name a source, loaded from the files of its installation. Which installer put them there does not matter:
// the registry, a local archive and the development workspace's archive runtime all leave the same files. A development
// link does not qualify: it serves its interface from its dev server and keeps only plugin.yaml and bin under
// plugins/<id>, so whatever sits in plugins/<id>/assets is the build of an install that came before it.
func publishesExtensions(id, origin string, devSource bool, meta config.PluginMeta) bool {
	return !devSource && origin != builtinPluginOrigin && meta.HasUICapabilities() && extensionOwnerID(id)
}

// setExtensionLocked issues the generation of this load of rec, a random token nobody can reuse, and fences the
// previous load of the plugin. A plugin that publishes no extensions, or any plugin under the startup override, gets none.
func (pm *pluginManager) setExtensionLocked(rec *plugintypes.PluginRecord) {
	if pm.extensionsOff || !publishesExtensions(rec.ID, rec.Origin, rec.DevMode || rec.DevPath != "", rec.Metadata) {
		pm.replaceExtensionLocked(rec.ID, nil)
		return
	}
	life, cancel := context.WithCancel(context.Background())
	pm.replaceExtensionLocked(rec.ID, &extensionInstall{
		machine: rec.StateMachine, generation: rand.Text(), life: life, cancel: cancel,
		readsOnce: sync.Once{}, reads: nil, readsErr: nil,
	})
}

// replaceExtensionLocked fences both dispatch and blocked native reads of the old load before another can occupy the slot.
func (pm *pluginManager) replaceExtensionLocked(id string, next *extensionInstall) {
	if old := pm.extensionInstalls[id]; old != nil {
		old.cancel()
	}
	if next == nil {
		delete(pm.extensionInstalls, id)
		return
	}
	if pm.extensionInstalls == nil {
		pm.extensionInstalls = make(map[string]*extensionInstall)
	}
	pm.extensionInstalls[id] = next
}

func (pm *pluginManager) retireExtension(id string) {
	pm.recordsMu.Lock()
	pm.retireExtensionLocked(id)
	pm.recordsMu.Unlock()
}

func (pm *pluginManager) retireExtensionLocked(id string) { pm.replaceExtensionLocked(id, nil) }

// extensionCurrentLocked reports whether s is the load of id that is running now: its slot, its state machine, no
// archive publication in progress and a live process.
func (pm *pluginManager) extensionCurrentLocked(id string, s *extensionInstall) bool {
	if s == nil || pm.extensionInstalls[id] != s {
		return false
	}
	if _, pending := pm.pendingArchiveState[id]; pending {
		return false
	}
	r := pm.records[id]
	if r == nil || !r.Enabled || r.Incompatible != nil || r.Phase != lifecycle.PhaseRunning ||
		r.StateMachine != s.machine || s.machine == nil || s.machine.Phase() != lifecycle.PhaseRunning {
		return false
	}
	if !r.Metadata.HasBackendCapabilities() {
		return true
	}
	// Read only the process flag. Never ping or start a backend for discovery.
	return r.Backend != nil && !processBackendExited(r.Backend)
}

func (pm *pluginManager) extensionCurrent(id string, s *extensionInstall) bool {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	return pm.extensionCurrentLocked(id, s)
}

// currentInstall answers the load of id that issued generation, if it is still the running one.
func (pm *pluginManager) currentInstall(id, generation string) *extensionInstall {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	s := pm.extensionInstalls[id]
	if s == nil || s.generation != generation || !pm.extensionCurrentLocked(id, s) {
		return nil
	}
	return s
}

// extensionInfoLocked describes a record and answers its current load, if it has one. A plugin whose archive
// publication is pending shows no page and no source: its candidate can be Running before the commit is durable.
func (pm *pluginManager) extensionInfoLocked(r *plugintypes.PluginRecord) (plugintypes.PluginInfo, *extensionInstall) {
	info := r.ToInfo()
	if _, pending := pm.pendingArchiveState[r.ID]; pending {
		info.HasPage = new(false)
		return info, nil
	}
	if s := pm.extensionInstalls[r.ID]; pm.extensionCurrentLocked(r.ID, s) {
		return info, s
	}
	return info, nil
}

// addExtensionManifest adds what a window reads of a package's extension files: whether it also ships an ordinary page
// (a route-less contributor does not) and, for the current load s, its source. A package without a manifest has
// neither, and behaves as it did before extension points. The bytes are read after the lock is released.
func (pm *pluginManager) addExtensionManifest(info *plugintypes.PluginInfo, s *extensionInstall) {
	if info.HasPage != nil || !publishesExtensions(info.ID, info.Origin, info.DevMode || info.DevPath != "", info.Metadata) {
		return
	}
	assets, err := pm.assetsRoot(info.ID)
	if err != nil {
		return
	}
	defer assets.Close()
	if _, err = assets.Lstat(extensionManifestFile); errors.Is(err, fs.ErrNotExist) {
		return
	}
	entry, entryErr := assets.Lstat(extensionPageEntry)
	info.HasPage = new(entryErr == nil && entry.Mode().IsRegular())
	if s == nil {
		return
	}
	data, err := readRegularFile(assets, extensionManifestFile, extensionManifestLimit)
	if !pm.extensionCurrent(info.ID, s) {
		return
	}
	source := &plugintypes.ExtensionSource{Generation: s.generation, Manifest: "", Error: ""}
	switch {
	case err == nil:
		source.Manifest = string(data)
	case errors.Is(err, errExtensionTooLarge):
		source.Error = "extensions.v1.json is larger than 256 KiB."
	default:
		source.Error = "extensions.v1.json could not be read."
	}
	info.Extension = source
}

// ReadExtensionAsset returns the module of one role, "features" or "views", of the load that issued generation. It
// answers only a load that is still the running one, before and after the read.
func (pm *pluginManager) ReadExtensionAsset(id, generation, role string) (string, error) {
	var name string
	switch role {
	case "features":
		name = extensionFeaturesFile
	case "views":
		name = extensionViewsFile
	default:
		return "", errExtensionUnavailable
	}
	data, err := pm.readCurrentAsset(id, generation, name, extensionModuleLimit, pm.readAsset)
	if err != nil {
		return "", errExtensionUnavailable
	}
	return string(data), nil
}

// readCurrentAsset reads one member of the load that issued generation. A read that spans a reload, an update or a
// retirement gets nothing: the bytes may belong to the load that replaced it.
func (pm *pluginManager) readCurrentAsset(
	id, generation, name string, limit int64, read func(id, name string, limit int64) ([]byte, error),
) ([]byte, error) {
	s := pm.currentInstall(id, generation)
	if s == nil {
		return nil, errExtensionUnavailable
	}
	data, err := read(id, name, limit)
	if err != nil || !pm.extensionCurrent(id, s) {
		return nil, errExtensionUnavailable
	}
	return data, nil
}

// readAsset reads one regular file of plugins/<id>/assets. A name that is absent answers fs.ErrNotExist and one over
// the limit errExtensionTooLarge; anything else that is not exactly that plugin's own file answers errExtensionUnavailable.
func (pm *pluginManager) readAsset(id, name string, limit int64) ([]byte, error) {
	assets, err := pm.assetsRoot(id)
	if err != nil {
		return nil, err
	}
	defer assets.Close()
	return readRegularFile(assets, name, limit)
}

// assetsRoot opens plugins/<id>/assets one directory at a time through held os.Root handles. No component may be
// a link: even one that stays inside the plugins directory would pass another plugin's files off as this one's.
func (pm *pluginManager) assetsRoot(id string) (*os.Root, error) {
	root, err := pm.pluginsRoot.OpenRoot(".")
	if err != nil {
		return nil, errExtensionUnavailable
	}
	defer root.Close()
	pkg, err := openDirectDirectory(root, id)
	if err != nil {
		return nil, err
	}
	defer pkg.Close()
	return openDirectDirectory(pkg, "assets")
}

func openDirectDirectory(root *os.Root, name string) (*os.Root, error) {
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	return openDescribedDirectory(root, name, before)
}

// openDescribedDirectory opens name only if it is still the directory that before, an Lstat of it, described. os.Root
// follows a link that stays inside its root, and the name can become one between the Lstat and the open: the directory
// that was opened is compared with the one that was looked at.
func openDescribedDirectory(root *os.Root, name string, before fs.FileInfo) (*os.Root, error) {
	if !before.IsDir() {
		return nil, errExtensionUnavailable
	}
	child, err := root.OpenRoot(name)
	if err != nil {
		return nil, errExtensionUnavailable
	}
	info, err := child.Stat(".")
	if err != nil || !os.SameFile(before, info) {
		child.Close()
		return nil, errExtensionUnavailable
	}
	return child, nil
}

func readRegularFile(assets *os.Root, name string, limit int64) ([]byte, error) {
	before, err := assets.Lstat(name)
	if err != nil {
		return nil, err
	}
	return readDescribedFile(assets, name, before, limit)
}

// readDescribedFile reads name only if it is still the regular file that before, an Lstat of it, described: between the
// Lstat and the open the name can become a link or another file.
func readDescribedFile(assets *os.Root, name string, before fs.FileInfo, limit int64) ([]byte, error) {
	if !before.Mode().IsRegular() || before.Size() < 1 {
		return nil, errExtensionUnavailable
	}
	if before.Size() > limit {
		return nil, errExtensionTooLarge
	}
	// Do not block opening a FIFO swapped in after the Lstat on Unix.
	file, err := assets.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errExtensionUnavailable
	}
	defer file.Close()
	if info, statErr := file.Stat(); statErr != nil || !os.SameFile(before, info) {
		return nil, errExtensionUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	switch {
	case err != nil || len(data) == 0:
		return nil, errExtensionUnavailable
	case int64(len(data)) > limit:
		return nil, errExtensionTooLarge
	}
	return data, nil
}
