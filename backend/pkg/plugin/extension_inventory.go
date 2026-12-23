package plugin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extplace"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

const (
	extensionManifestFile = "extensions.v2.json"
	// retiredManifestFile is the manifest of extensions v1, which this host does not read: a package that ships it and no other is told to rebuild.
	retiredManifestFile    = "extensions.v1.json"
	retiredExtensionsError = "Built on extensions v1. Rebuild it for v2."
	extensionFeaturesFile  = "extensions.js"
	extensionViewsFile     = "views.js"
	extensionPageEntry     = "entry.js"
	extensionManifestLimit = extmanifest.MaxBytes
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
	id         string
	machine    *lifecycle.PluginStateMachine
	generation string
	life       context.Context
	cancel     context.CancelFunc
	// snapshot is what the dev server of a development link compiled for this load: it stands in for plugins/<id>/assets,
	// which a link never reads. It is nil for an installed plugin, and a link always has one, empty until its dev server answers.
	snapshot  *devExtension
	devSource string // the source a link is served from, which is where its dev server is found

	// Set on the first successful inventory publication and never replaced.
	// Native consumers can check the live asset without taking ownership of
	// the digest from the renderer or pinning later bytes for an old load.
	manifestDigest atomic.Pointer[[sha256.Size]byte]

	// The rules of the points the host declares, applied to the manifest this load pinned. The pin is one manifest for the life of the load, so they are applied once.
	bindingsOnce sync.Once
	bindingsErr  error
}

func newExtensionInstall(id string, machine *lifecycle.PluginStateMachine, snapshot *devExtension, devSource string) *extensionInstall {
	life, cancel := context.WithCancel(context.Background())
	return &extensionInstall{
		id: id, machine: machine, generation: rand.Text(), life: life, cancel: cancel, snapshot: snapshot, devSource: devSource,
		manifestDigest: atomic.Pointer[[sha256.Size]byte]{}, bindingsOnce: sync.Once{}, bindingsErr: nil,
	}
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
	return !extplace.ReservedOwner(id) && extensionSegment(id)
}

// publishesExtensions reports whether a plugin can have extension points and offers: a user-installed plugin with a UI
// whose ID can name a source. Which installer put its files there does not matter: the registry, a local archive and the
// development workspace's archive runtime all leave the same assets directory, and a development link is served by its
// dev server (see devExtension).
func publishesExtensions(id, origin string, meta config.PluginMeta) bool {
	return origin != builtinPluginOrigin && meta.HasUICapabilities() && extensionOwnerID(id)
}

// setExtensionLocked issues the generation of this load of rec, a random token nobody can reuse, and fences the
// previous load of the plugin. A plugin that publishes no extensions, or any plugin under the startup override, gets none.
// linked is what the dev server of a development link compiled before the load began; a link without one starts with
// nothing compiled, and its watcher issues a new generation when the dev server answers. A link that is turned off is never
// the running load, so it has no snapshot and nothing watches it: enabling it again does not run it, a load does.
func (pm *pluginManager) setExtensionLocked(rec *plugintypes.PluginRecord, linked *devExtension) {
	if pm.extensionsOff || !publishesExtensions(rec.ID, rec.Origin, rec.Metadata) {
		pm.replaceExtensionLocked(rec.ID, nil)
		return
	}
	switch {
	case !devLinked(rec.DevMode, rec.DevPath) || !rec.Enabled:
		linked = nil
	case linked == nil:
		linked = new(devExtension)
	}
	pm.replaceExtensionLocked(rec.ID, newExtensionInstall(rec.ID, rec.StateMachine, linked, rec.DevPath))
}

// replaceExtensionLocked fences both dispatch and blocked native reads of the old load before another can occupy the slot.
// A development link's load is watched until it is replaced or retired.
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
	if next.snapshot != nil {
		go pm.watchDevExtension(next)
	}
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
	_, pending := pm.pendingArchiveState[r.ID]
	view := r
	if pending || r.Revision == "" || r.Origin == builtinPluginOrigin {
		filtered := *r
		filtered.Metadata.Roles = nil
		if pending {
			var accent config.PluginTheme
			filtered.Metadata.Accent = accent
			filtered.Metadata.Themes = nil
		}
		view = &filtered
	}
	info := view.ToInfo()
	info.ExtensionsOff = pm.extensionsOff
	if pending {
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
// neither, and behaves as it did before extension points. The bytes of an installed package are read after the lock is
// released. A development link is answered from the snapshot of its load, never from disk.
func (pm *pluginManager) addExtensionManifest(info *plugintypes.PluginInfo, s *extensionInstall) {
	if info.HasPage != nil {
		return
	}
	if s != nil && s.snapshot != nil {
		addDevExtension(info, s)
		return
	}
	if devLinked(info.DevMode, info.DevPath) || !publishesExtensions(info.ID, info.Origin, info.Metadata) {
		return
	}
	assets, err := pm.assetsRoot(info.ID)
	if err != nil {
		return
	}
	defer assets.Close()
	retired := false
	if _, err = assets.Lstat(extensionManifestFile); errors.Is(err, fs.ErrNotExist) {
		if _, err = assets.Lstat(retiredManifestFile); err != nil {
			return
		}
		retired = true
	}
	entry, entryErr := assets.Lstat(extensionPageEntry)
	info.HasPage = new(entryErr == nil && entry.Mode().IsRegular())
	if s == nil {
		return
	}
	if retired {
		info.Extension = &plugintypes.ExtensionSource{Generation: s.generation, Manifest: "", Error: retiredExtensionsError}
		return
	}
	data, err := readRegularFile(assets, extensionManifestFile, extensionManifestLimit)
	if !pm.extensionCurrent(info.ID, s) {
		return
	}
	info.Extension = s.extensionSource(data, err)
}

// addDevExtension adds what the dev server of a development link compiled: its page, and its source. A project that
// declares no extension points still has a generation, which is how its page is loaded again after an edit. Until the dev
// server has answered nothing is known of its page, so the window is told there is none: a load before the first generation
// would be one that the first generation replaces. A dev server that answered and is not the preset's is shown to the window
// as a page it can try, which is how it says why there is none.
func addDevExtension(info *plugintypes.PluginInfo, s *extensionInstall) {
	switch {
	case s.snapshot.noPreset:
		info.HasPage = new(true)
		info.Extension = &plugintypes.ExtensionSource{Generation: s.generation, Manifest: "", Error: errDevNoPreset.Error()}
		return
	case !s.snapshot.compiled():
		info.HasPage = new(false)
		return
	}
	info.HasPage = new(s.snapshot.page)
	data, err := s.snapshot.asset(extensionManifestFile)
	if errors.Is(err, fs.ErrNotExist) {
		info.Extension = &plugintypes.ExtensionSource{Generation: s.generation, Manifest: "", Error: ""}
		if _, retiredErr := s.snapshot.asset(retiredManifestFile); !errors.Is(retiredErr, fs.ErrNotExist) {
			info.Extension.Error = retiredExtensionsError
		}
		return
	}
	info.Extension = s.extensionSource(data, err)
}

// extensionSource is the source of a load from what reading its manifest answered. A manifest that offers to the points the host declares against the rules of the
// catalogue is published as its sentence, after its digest is pinned as any other is: the window refuses the source with it and does not decode the manifest.
func (s *extensionInstall) extensionSource(manifest []byte, err error) *plugintypes.ExtensionSource {
	source := &plugintypes.ExtensionSource{Generation: s.generation, Manifest: "", Error: ""}
	switch {
	case errors.Is(err, errExtensionTooLarge):
		source.Error = "extensions.v2.json is larger than 256 KiB."
	// Text that is not UTF-8 is not JSON, and no packager writes it. It would reach the window with its bytes replaced, as a manifest that nothing here had read.
	case err != nil || !utf8.Valid(manifest):
		source.Error = "extensions.v2.json could not be read."
	case s.pinManifest(sha256.Sum256(manifest)):
		s.bindingsOnce.Do(func() { s.bindingsErr = extplace.CheckHostBindings(manifest) })
		if s.bindingsErr != nil {
			source.Error = s.bindingsErr.Error()
		} else {
			source.Manifest = string(manifest)
		}
	default:
		source.Error = "extensions.v2.json changed. Reload the plugin to publish it."
	}
	return source
}

func (s *extensionInstall) pinManifest(digest [sha256.Size]byte) bool {
	if published := s.manifestDigest.Load(); published != nil {
		return *published == digest
	}
	// Two inventories can read concurrently. At most one digest can win.
	return s.manifestDigest.CompareAndSwap(nil, &digest) || *s.manifestDigest.Load() == digest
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
	data, err := pm.readCurrentAsset(id, generation, name, pm.readInstallAsset)
	if err != nil {
		return "", errExtensionUnavailable
	}
	return string(data), nil
}

// readCurrentAsset reads one module of the load that issued generation. A read that spans a reload, an update, a refresh
// of a development link or a retirement gets nothing: the bytes may belong to the load that replaced it.
func (pm *pluginManager) readCurrentAsset(
	id, generation, name string, read func(s *extensionInstall, name string, limit int64) ([]byte, error),
) ([]byte, error) {
	s := pm.currentInstall(id, generation)
	if s == nil {
		return nil, errExtensionUnavailable
	}
	data, err := read(s, name, extensionModuleLimit)
	if err != nil || !pm.extensionCurrent(id, s) {
		return nil, errExtensionUnavailable
	}
	return data, nil
}

// readInstallAsset reads one file of the package of the load s: the snapshot of a development link, or the assets
// directory of an installed plugin.
func (pm *pluginManager) readInstallAsset(s *extensionInstall, name string, limit int64) ([]byte, error) {
	if s.snapshot != nil {
		return s.snapshot.asset(name)
	}
	return pm.readAsset(s.id, name, limit)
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
