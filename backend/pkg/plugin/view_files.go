package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/views"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
	"github.com/omniviewdev/plugin-sdk/pkg/view"
)

// viewFiles loads the view files of running plugins into the store, on the queue of the declarative packs. As with check
// packs, an owner is one runtime, not a plugin ID.
type viewFiles struct {
	store *views.Store
	// changed is told the revision after each change of the store. It may be nil, and does not block.
	changed func(revision uint64)
	owners  map[string]*viewOwner // recordsMu
}

type viewOwner struct {
	machine *lifecycle.PluginStateMachine
	// watch sees the edits of the files of a linked folder. It is nil for an installed plugin.
	watch *fsnotify.Watcher
}

func (o *viewOwner) close() {
	if o != nil && o.watch != nil {
		_ = o.watch.Close()
	}
}

// viewRead is what one read of a runtime's view files found.
type viewRead struct {
	machine *lifecycle.PluginStateMachine
	set     views.Set
	watch   *fsnotify.Watcher
}

// An editor writes a file in more than one step: the files are read once no step followed for this long.
const viewSettle = 150 * time.Millisecond

const bytesPerKiB = 1 << 10

// SetViewFiles connects declared view files to the store before plugin operations begin. Native composition only.
func (pm *pluginManager) SetViewFiles(store *views.Store, changed func(revision uint64)) {
	pm.viewFiles = &viewFiles{store: store, changed: changed, owners: make(map[string]*viewOwner)}
}

func (v *viewFiles) tell(revision uint64, changed bool) {
	if changed && v.changed != nil {
		v.changed(revision)
	}
}

func declaresViews(record *plugintypes.PluginRecord) bool {
	return record != nil && record.Enabled && record.Origin != builtinPluginOrigin &&
		record.Metadata.Views != nil && slices.Contains(record.Metadata.Capabilities, capability.Views.String())
}

func runningViewSource(record *plugintypes.PluginRecord) bool {
	return declaresViews(record) &&
		record.Phase == lifecycle.PhaseRunning && record.StateMachine != nil && record.StateMachine.Phase() == lifecycle.PhaseRunning
}

// awaitViewFiles names a runtime that declares views, from the moment it runs until its files are published or it is
// retired: the reader takes its turn, and waits for an install that is under way, while a window already hears that the
// plugin runs.
func (pm *pluginManager) awaitViewFiles(id string, machine *lifecycle.PluginStateMachine) {
	if pm.viewFiles == nil {
		return
	}
	pm.recordsMu.Lock()
	record := pm.records[id]
	previous := pm.viewFiles.owners[id]
	if !declaresViews(record) || record.StateMachine != machine || previous != nil && previous.machine == machine {
		pm.recordsMu.Unlock()
		return
	}
	pm.viewFiles.owners[id] = &viewOwner{machine: machine, watch: nil}
	revision, changed := pm.viewFiles.store.Await(id)
	pm.recordsMu.Unlock()
	previous.close()
	pm.viewFiles.tell(revision, changed)
}

// readViewFiles reads the files that the installed declaration names, as readCheckPacks does: a development link reads
// them from its source, and no install, rollback or rebind replaces the bundle meanwhile. A nil result publishes nothing.
func (pm *pluginManager) readViewFiles(id string) *viewRead {
	install := pm.installOpsLock(id)
	install.Lock()
	defer install.Unlock()

	pm.recordsMu.RLock()
	record := pm.records[id]
	if !runningViewSource(record) || len(record.Metadata.Views.Files) > config.MaxViewFiles {
		pm.recordsMu.RUnlock()
		return nil
	}
	machine := record.StateMachine
	declared := slices.Clone(record.Metadata.Views.Files)
	source, linked := record.DevPath, devLinked(record.DevMode, record.DevPath)
	pm.recordsMu.RUnlock()

	read := &viewRead{machine: machine, set: views.Set{Views: nil, Refused: nil}, watch: nil}
	if linked {
		// Watched before the files are read, so that no edit falls between the two.
		read.watch = pm.watchViewFiles(id, source, declared)
	}
	root, err := pm.openPluginBundleRoot(id, source, linked)
	if err == nil {
		defer root.Close()
	}
	files := make([]views.File, len(declared))
	for i, name := range declared {
		if err != nil {
			files[i] = views.File{Name: name, Data: nil, Unread: "The folder of the plugin could not be opened."}
			continue
		}
		files[i] = readViewFile(root, name)
	}
	read.set = views.Admit(id, files)
	if refused := len(read.set.Refused); refused != 0 {
		pm.warnViewFiles(id, refused)
	}
	return read
}

// readViewFile reads one declared file of a bundle: a regular file of at most view.MaxFileBytes, through no link.
func readViewFile(bundle *os.Root, name string) views.File {
	file := views.File{Name: name, Data: nil, Unread: ""}
	if !config.ValidCheckPackPath(name) {
		file.Unread = "The path of the file is not one of a file in the plugin."
		return file
	}
	data, err := readRegularFile(bundle, filepath.FromSlash(name), view.MaxFileBytes)
	switch {
	case errors.Is(err, errExtensionTooLarge):
		file.Unread = "A view file is at most " + strconv.Itoa(view.MaxFileBytes/bytesPerKiB) + " KiB."
	case err != nil:
		file.Unread = "The file could not be read: it is missing, empty or not a regular file."
	default:
		file.Data = data
	}
	return file
}

// publishViewFiles puts what was read into the store, unless the runtime it was read of has stopped. Claiming it under the
// operations lock makes a stop that runs wait, and then finds the runtime gone.
func (pm *pluginManager) publishViewFiles(id string, read *viewRead) {
	if read == nil {
		return
	}
	owner := &viewOwner{machine: read.machine, watch: read.watch}
	ops := pm.pluginOpsLock(id)
	ops.Lock()
	defer ops.Unlock()
	pm.recordsMu.Lock()
	record := pm.records[id]
	if !runningViewSource(record) || record.StateMachine != read.machine {
		pm.recordsMu.Unlock()
		owner.close()
		return
	}
	previous := pm.viewFiles.owners[id]
	pm.viewFiles.owners[id] = owner
	revision, changed := pm.viewFiles.store.Put(id, read.set)
	pm.recordsMu.Unlock()
	previous.close()
	pm.viewFiles.tell(revision, changed)
}

// retireViewFiles withdraws the views of a runtime. As with retireCheckPacks, a nil machine withdraws those of any.
func (pm *pluginManager) retireViewFiles(id string, machine *lifecycle.PluginStateMachine) {
	if pm.viewFiles == nil {
		return
	}
	pm.recordsMu.Lock()
	owner := pm.viewFiles.owners[id]
	if owner == nil || (machine != nil && owner.machine != machine) {
		pm.recordsMu.Unlock()
		return
	}
	delete(pm.viewFiles.owners, id)
	revision, changed := pm.viewFiles.store.Remove(id)
	pm.recordsMu.Unlock()
	owner.close()
	pm.viewFiles.tell(revision, changed)
}

// watchViewFiles has the files of a linked folder read again after one was written, replaced or removed. It watches the
// folders from the source down to each file, so that a file which an editor replaces is seen, and a folder which is
// removed and made again. It returns nil where nothing can be watched; a reload of the plugin reads the files then.
func (pm *pluginManager) watchViewFiles(id, source string, declared []string) *fsnotify.Watcher {
	watch, err := fsnotify.NewWatcher()
	if err != nil {
		pm.warnViewWatch(id, err)
		return nil
	}
	source = filepath.Clean(source)
	// named holds the files and the folders between them and the source: a change of one is read again.
	named := make(map[string]bool, len(declared))
	folders := []string{source}
	for _, name := range declared {
		if !config.ValidCheckPackPath(name) {
			continue
		}
		file := filepath.Join(source, filepath.FromSlash(name))
		named[file] = true
		for folder := filepath.Dir(file); folder != source && !named[folder]; folder = filepath.Dir(folder) {
			named[folder] = true
			folders = append(folders, folder)
		}
	}
	// A folder sorts before what it holds: one made after its watch failed is then seen by the one around it.
	slices.Sort(folders)
	for _, folder := range folders {
		if addErr := watch.Add(folder); addErr != nil {
			pm.warnViewWatch(id, addErr)
		}
	}
	go pm.followViewFiles(id, watch, named)
	return watch
}

// followViewFiles queues a read once the edits of the named files have settled, until the watch is closed.
func (pm *pluginManager) followViewFiles(id string, watch *fsnotify.Watcher, named map[string]bool) {
	var settled <-chan time.Time
	for {
		select {
		case event, open := <-watch.Events:
			if !open {
				return
			}
			if named[filepath.Clean(event.Name)] && event.Op != fsnotify.Chmod {
				settled = time.After(viewSettle)
			}
		case watchErr, open := <-watch.Errors:
			if !open {
				return
			}
			pm.warnViewWatch(id, watchErr)
		case <-settled:
			settled = nil
			pm.queuePacks(id)
		}
	}
}

// Neither bundle paths nor what a file says are safe log fields.
func (pm *pluginManager) warnViewFiles(id string, problems int) {
	if pm.logger != nil {
		pm.logger.Warnw(pm.installBaseContext(), "view file admission rejected declarations",
			"pluginID", id, "problems", problems)
	}
}

func (pm *pluginManager) warnViewWatch(id string, err error) {
	if pm.logger != nil {
		pm.logger.Warnw(pm.installBaseContext(), "the view files of a linked plugin are not watched",
			"pluginID", id, "errorClass", telemetryutil.ErrorClass(err))
	}
}
