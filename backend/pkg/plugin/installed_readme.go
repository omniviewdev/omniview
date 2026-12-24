package plugin

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const installedReadmeLimit = 256 << 10

var (
	errReadmeUnavailable = errors.New("the installed README could not be read")
	errReadmeStale       = errors.New("the selected plugin installation changed")
)

// GetInstalledPluginReadme reads the README of the selected package or linked source.
// A missing README is empty; it does not authorize looking up another package by ID.
func (pm *pluginManager) GetInstalledPluginReadme(id string, revision string) (string, error) {
	if revision == "" || !pm.holds(id) {
		return "", errReadmeStale
	}

	lock := pm.installOpsLock(id)
	lock.Lock()
	defer lock.Unlock()

	pm.recordsMu.RLock()
	record := pm.records[id]
	if record == nil || record.Revision != revision {
		pm.recordsMu.RUnlock()
		return "", errReadmeStale
	}
	devPath, linked, builtin := record.DevPath, devLinked(record.DevMode, record.DevPath), record.Origin == builtinPluginOrigin
	pm.recordsMu.RUnlock()
	if builtin {
		return "", nil // Built-in records do not point to an external package directory.
	}

	root, err := pm.openPluginBundleRoot(id, devPath, linked)
	if err != nil {
		return "", errReadmeUnavailable
	}
	defer root.Close()

	const name = "README.md"
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && info.Mode().IsRegular() && info.Size() == 0) {
		return "", nil
	}
	if err != nil {
		return "", errReadmeUnavailable
	}
	data, err := readDescribedFile(root, name, info, installedReadmeLimit)
	if err != nil || !utf8.Valid(data) {
		return "", errReadmeUnavailable
	}
	return string(data), nil
}

func (pm *pluginManager) openPluginBundleRoot(id string, source string, linked bool) (*os.Root, error) {
	if !linked {
		plugins, err := pm.pluginsRoot.OpenRoot(".")
		if err != nil {
			return nil, err
		}
		defer plugins.Close()
		return openDirectDirectory(plugins, id)
	}

	// Links store an absolute, canonical source path. Open each component without following
	// links: replacing a parent of the source must not let another folder supply its README.
	if !filepath.IsAbs(source) {
		return nil, fs.ErrInvalid
	}
	volume := filepath.VolumeName(source)
	separator := string(os.PathSeparator)
	root, err := os.OpenRoot(volume + separator)
	relative := strings.TrimPrefix(source[len(volume):], separator)
	if err != nil || relative == "" {
		return root, err
	}
	for part := range strings.SplitSeq(relative, separator) {
		if part == "." || part == ".." || part == "" {
			root.Close()
			return nil, fs.ErrInvalid
		}
		child, openErr := openDirectDirectory(root, part)
		root.Close()
		if openErr != nil {
			return nil, openErr
		}
		root = child
	}
	return root, nil
}
