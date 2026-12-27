package plugin

import (
	"errors"
	"io/fs"
	"net/http"
	"path/filepath"
	"reflect"

	"gopkg.in/yaml.v3"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// A linked plugin is loaded from the manifest that its installation holds: it is written when the folder is linked, and
// again by a build of its Go code. A change of plugin.yaml alone is read by neither, so a reload reads it.

const linkedManifestTemp = "plugin.yaml.reload"

var errLinkedManifest = errors.New("the plugin.yaml of the linked folder cannot be taken")

func refusedManifest(id, detail string) error {
	return apperror.WrapWithDetail(errLinkedManifest, apperror.TypePluginLoadFailed, http.StatusConflict,
		"The plugin was not reloaded", detail).WithInstance(id)
}

// readLinkedManifestAnew puts the plugin.yaml of a linked plugin's source in place of the installation's copy, for the
// load that follows. It changes nothing of a plugin that is not linked, of a workspace's managed source, whose manifest
// its own lifecycle publishes, and where the source holds no manifest any more.
func (pm *pluginManager) readLinkedManifestAnew(id string) error {
	source := pm.linkedSource(id)
	if source == "" {
		return nil
	}
	if managed, err := pm.validateManagedSource(id, source, nil); managed || err != nil {
		return nil
	}
	// A folder that cannot be opened as a link's source leaves the installed manifest.
	root, err := pm.openPluginBundleRoot("", source, true)
	if err != nil {
		return nil
	}
	defer root.Close()
	manifest, err := themepack.ReadManifest(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var declared *config.PluginMeta
	if err == nil {
		declared, err = decodePluginManifest(manifest)
	}
	switch {
	case err != nil:
		return refusedManifest(id, "Its plugin.yaml could not be read: "+err.Error())
	case declared.ID != id:
		return refusedManifest(id, "Its plugin.yaml now names another plugin. Link the folder again.")
	}
	// What is wrong with the installation is the load's to say.
	installed, err := pm.pluginsRoot.ReadFile(filepath.Join(id, pluginMetaFile))
	if err != nil {
		return nil
	}
	held, err := decodePluginManifest(installed)
	if err != nil {
		return nil
	}
	// An edit of a source never grants a plugin of data the start of code.
	if held.IsDataOnly() && !declared.IsDataOnly() {
		return refusedManifest(id, "Its plugin.yaml now declares code. Link the folder again to allow it.")
	}
	// Nothing was built for a backend that the link had none of: the reload would stop the plugin and load none. A link of
	// themes, which its installation pins (startupMetadata), thus gets no build started by an edit either.
	if !held.HasBackendCapabilities() && declared.HasBackendCapabilities() {
		return refusedManifest(id, "Its plugin.yaml now declares a backend. Link the folder again.")
	}
	// The provenance is of the binary that was built, which a reload leaves as it is. So the source's bytes, which may
	// claim another, are never written: what is, is what was decoded.
	declared.StateIsolation = held.StateIsolation
	if reflect.DeepEqual(held, declared) {
		return nil
	}
	if manifest, err = yaml.Marshal(declared); err != nil {
		return refusedManifest(id, "Its plugin.yaml could not be written.")
	}
	temporary := filepath.Join(id, linkedManifestTemp)
	if err = pm.pluginsRoot.WriteFile(temporary, manifest, pluginManifestFileMode); err != nil {
		return apperror.Internal(err, "Failed to copy plugin metadata").WithInstance(id)
	}
	if err = pm.pluginsRoot.Rename(temporary, filepath.Join(id, pluginMetaFile)); err != nil {
		return apperror.Internal(err, "Failed to copy plugin metadata").WithInstance(id)
	}
	return nil
}

// linkedSource is the folder a plugin is linked to, or empty.
func (pm *pluginManager) linkedSource(id string) string {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	record := pm.records[id]
	if record == nil || record.Origin == builtinPluginOrigin || !devLinked(record.DevMode, record.DevPath) {
		return ""
	}
	return record.DevPath
}
