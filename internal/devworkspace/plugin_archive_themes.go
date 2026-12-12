package devworkspace

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/themepack"
	sdkconfig "github.com/omniviewdev/plugin-sdk/pkg/config"
)

type archiveThemePack struct {
	only     bool
	raw      []byte
	manifest themepack.Manifest
	entries  []archiveEntry
}

func archiveSource(w Workspace, plugin devcontract.Plugin) (string, sdkconfig.PluginMeta, archiveThemePack, error) {
	source, err := w.RepositoryPath(plugin.RepositoryID)
	if err != nil {
		return "", sdkconfig.PluginMeta{}, archiveThemePack{}, err
	}
	meta, pack, err := readArchiveSource(source, plugin.ID)
	if err != nil {
		return "", sdkconfig.PluginMeta{}, archiveThemePack{}, fmt.Errorf("archive plugin %s source: %w", plugin.ID, err)
	}
	return source, meta, pack, nil
}

func readArchiveSource(source, pluginID string) (sdkconfig.PluginMeta, archiveThemePack, error) {
	var meta sdkconfig.PluginMeta
	var pack archiveThemePack
	root, err := openArchiveRoot(source)
	if err != nil {
		return meta, pack, err
	}
	defer root.Close()
	meta, raw, err := readArchiveManifest(root)
	if err != nil {
		return meta, pack, err
	}
	if meta.ID != pluginID {
		return meta, pack, fmt.Errorf("source metadata declares %q", meta.ID)
	}
	only := themepack.IsDataOnly(meta)
	validated, err := themepack.Validate(meta, raw, func(name string) ([]byte, error) {
		data, readErr := readArchiveThemeFile(root, name, only)
		if readErr != nil {
			return nil, readErr
		}
		pack.entries = append(pack.entries, archiveEntry{name: name, path: "", mode: pluginArchiveFileMode, contents: data})
		return data, nil
	})
	if err != nil {
		return meta, archiveThemePack{}, err
	}
	pack.only = validated.Only
	pack.manifest = validated.Manifest
	if pack.only {
		pack.raw = raw
		if collectErr := pack.collectVisualData(root, meta); collectErr != nil {
			return meta, archiveThemePack{}, collectErr
		}
	}
	return meta, pack, nil
}

func (pack *archiveThemePack) collectVisualData(root *os.Root, meta sdkconfig.PluginMeta) error {
	total := len(pack.raw)
	for _, entry := range pack.entries {
		total += len(entry.contents)
	}
	var seen map[string]int
	return derived.ValidateDataPacks(meta, func(name string, limit int) ([]byte, error) {
		key := strings.ToLower(name)
		if index, ok := seen[key]; ok {
			entry := pack.entries[index]
			if entry.name != name {
				return nil, fmt.Errorf("visual file %q aliases %q", name, entry.name)
			}
			return entry.contents, nil
		}
		if len(pack.entries) >= derived.MaxDataPackArchiveEntries-1 {
			return nil, errors.New("compound data archive contains too many entries")
		}
		data, err := derived.ReadDataPackMember(root, name, min(limit, derived.MaxDataPackArchiveBytes-total))
		if err != nil {
			return nil, err
		}
		total += len(data)
		if seen == nil {
			seen = make(map[string]int)
		}
		seen[key] = len(pack.entries)
		pack.entries = append(pack.entries, archiveEntry{name: name, path: "", mode: pluginArchiveFileMode, contents: data})
		return data, nil
	})
}

func readArchiveManifest(root *os.Root) (sdkconfig.PluginMeta, []byte, error) {
	var meta sdkconfig.PluginMeta
	file, err := openArchiveSourceFile(root, "plugin.yaml", false)
	if err != nil {
		return meta, nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, themepack.MaxFileSize+1))
	if err != nil {
		return meta, nil, err
	}
	if len(raw) > themepack.MaxFileSize {
		return meta, nil, fmt.Errorf("plugin.yaml exceeds %d bytes", themepack.MaxFileSize)
	}
	if decodeErr := yaml.NewDecoder(bytes.NewReader(raw)).Decode(&meta); decodeErr != nil {
		return meta, nil, fmt.Errorf("decode plugin.yaml: %w", decodeErr)
	}
	return meta, raw, nil
}

func archiveSourceThemeOnly(source string) (bool, error) {
	root, err := openArchiveRoot(source)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer root.Close()
	meta, _, err := readArchiveManifest(root)
	if os.IsNotExist(err) {
		// Planning also supports source skeletons without plugin.yaml.
		return false, nil
	}
	return themepack.IsDataOnly(meta), err
}

func openArchiveRoot(source string) (*os.Root, error) {
	parent, err := os.OpenRoot(filepath.Dir(source))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	name := filepath.Base(source)
	before, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() {
		return nil, fmt.Errorf("archive source %s is not a checkout directory", source)
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err != nil {
		root.Close()
		return nil, err
	}
	if !os.SameFile(before, opened) {
		root.Close()
		return nil, fmt.Errorf("archive source %s changed while opening", source)
	}
	return root, nil
}

func openArchiveSourceFile(root *os.Root, name string, nonExecutable bool) (*os.File, error) {
	name = filepath.FromSlash(name)
	linked, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !linked.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(linked, opened) {
		file.Close()
		return nil, fmt.Errorf("%s is not a stable regular file", name)
	}
	if nonExecutable && opened.Mode().Perm()&0o111 != 0 {
		file.Close()
		return nil, fmt.Errorf("%s is executable", name)
	}
	return file, nil
}

func readArchiveThemeFile(root *os.Root, name string, dataOnly bool) ([]byte, error) {
	file, err := openArchiveSourceFile(root, name, dataOnly)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, themepack.MaxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > themepack.MaxFileSize {
		return nil, fmt.Errorf("file exceeds %d bytes", themepack.MaxFileSize)
	}
	return data, nil
}

func (g *BuildGraph) publishThemeArchive(plugin devcontract.Plugin, metadata sdkconfig.PluginMeta, pack archiveThemePack) (string, ArchivePluginStatus, error) {
	var receipt ArchivePluginStatus
	receipt.Capabilities = metadata.Capabilities
	return g.publishArchive(plugin.ID, receipt, pack.raw, pack.entries, "", nil)
}
