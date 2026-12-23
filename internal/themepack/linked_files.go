package themepack

import (
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/theme"
)

const themesDirectory = "themes"

// LinkedFiles describes the inputs to one load attempt, valid or not. Only
// plugin.yaml and family paths admitted by its parser can enter the snapshot.
// A missing family in a new declaration is tracked too, so creating it is a
// change even though the last good pack never contained it.
type LinkedFiles struct {
	files []linkedFile
}

type linkedFile struct {
	path string
	info os.FileInfo
}

// Load reads the linked pack and records the exact files opened (or attempted).
func (f *LinkedFiles) Load(root *os.Root, meta config.PluginMeta) (Pack, error) {
	f.files = f.files[:0]
	reader := bundleFiles{root: root, themes: nil, observe: func(path string, info os.FileInfo) {
		f.files = append(f.files, linkedFile{path: path, info: info})
	}}
	defer reader.close()
	return reader.loadLinked(meta)
}

// Changed uses identity as well as metadata: an editor can atomically replace
// a file with one of the same size and mtime. A fresh confined root also lets
// the caller follow a replaced source directory without trusting symlinks.
func (f *LinkedFiles) Changed(root *os.Root) bool {
	var themes *os.Root
	for i, before := range f.files {
		current, name := root, before.path
		if family, ok := strings.CutPrefix(name, themesDirectory+"/"); ok {
			current, name = themes, family
		}
		now, _ := current.Lstat(name)
		if !sameFile(before.info, now) {
			return true
		}
		if name == themesDirectory {
			// Ignore directory mtime, which also changes for unlisted files.
			// A family is always preceded by the directory that held it.
			if i+1 < len(f.files) {
				var err error
				themes, err = openThemeDirectory(root, now)
				if err != nil {
					return true
				}
				defer themes.Close()
			}
		} else if now != nil && (before.info.Size() != now.Size() || !before.info.ModTime().Equal(now.ModTime())) {
			return true
		}
	}
	return false
}

func sameFile(before, after os.FileInfo) bool {
	if before == nil || after == nil {
		return before == after
	}
	return os.SameFile(before, after) && before.Mode() == after.Mode()
}

// bundleFiles follows neither file nor directory links. Containment alone is
// not enough: an unlisted asset inside the bundle is not a theme input.
type bundleFiles struct {
	root, themes *os.Root
	observe      func(string, os.FileInfo)
}

func (b *bundleFiles) close() {
	if b.themes != nil {
		b.themes.Close()
	}
}

func (b *bundleFiles) loadLinked(meta config.PluginMeta) (Pack, error) {
	info, err := b.stat(b.root, manifestName, manifestName)
	if err != nil {
		return Pack{}, err
	}
	manifest, err := readStatedMetadata(b.root, info, DecodeManifest)
	if err != nil {
		return Pack{}, err
	}
	source := manifest.Meta
	if source.ID != meta.ID || !slices.Equal(source.Capabilities, meta.Capabilities) {
		return Pack{}, errors.New("linked theme source changed identity or capabilities; relink the plugin")
	}
	return Validate(source, b.readFamily)
}

func (b *bundleFiles) readFamily(path string) ([]byte, error) {
	root, name := b.root, path
	if family, ok := strings.CutPrefix(path, themesDirectory+"/"); ok {
		themes, err := b.themeRoot()
		if err != nil {
			return nil, err
		}
		root, name = themes, family
	}
	info, err := b.stat(root, name, path)
	if err != nil {
		return nil, err
	}
	return readStatedFile(root, name, info, theme.MaxFileSize)
}

func (b *bundleFiles) themeRoot() (*os.Root, error) {
	if b.themes != nil {
		return b.themes, nil
	}
	dir, err := b.stat(b.root, themesDirectory, themesDirectory)
	if err != nil {
		return nil, err
	}
	b.themes, err = openThemeDirectory(b.root, dir)
	return b.themes, err
}

func (b *bundleFiles) stat(root *os.Root, name, path string) (os.FileInfo, error) {
	info, err := root.Lstat(name)
	if b.observe != nil {
		b.observe(path, info)
	}
	return info, err
}

func openThemeDirectory(root *os.Root, before os.FileInfo) (*os.Root, error) {
	if !before.IsDir() {
		return nil, errors.New("themes must be a directory, not a link")
	}
	themes, err := root.OpenRoot(themesDirectory)
	if err != nil {
		return nil, err
	}
	opened, err := themes.Stat(".")
	if err != nil || !os.SameFile(before, opened) {
		themes.Close()
		return nil, errors.New("themes directory changed while opening")
	}
	return themes, nil
}
