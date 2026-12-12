package themepack

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	theme "github.com/omniviewdev/omniview/internal/themecontract"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

const (
	exportDirectoryMode = 0o700
	exportFileMode      = 0o600
)

// ExportBundle owns a validated, data-only plugin layout. No path or manifest
// supplied by the renderer is used when writing it.
type ExportBundle struct {
	pluginID   string
	familyPath string
	manifest   []byte
	family     []byte
}

type exportFamilyIdentity struct {
	ID          string                  `json:"id"`
	Name        string                  `json:"name"`
	Description string                  `json:"description"`
	Author      *exportAuthorIdentity   `json:"author"`
	Contract    int                     `json:"contract"`
	Variants    []exportVariantIdentity `json:"variants"`
}

type exportAuthorIdentity struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type exportVariantIdentity struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Scheme   string `json:"scheme"`
	Contrast string `json:"contrast"`
	Extends  string `json:"extends"`
}

// PrepareExportBundle admits the portable document before a destination is
// picked. Its identity and variant inventory must match the stored user family.
func PrepareExportBundle(familyID string, source, portable []byte) (ExportBundle, error) {
	pluginID := "theme-" + familyID
	family, err := theme.ParseFamily(pluginID, portable)
	if err != nil {
		return ExportBundle{}, fmt.Errorf("invalid portable theme: %w", err)
	}
	var from, to exportFamilyIdentity
	if err = json.Unmarshal(source, &from); err != nil {
		return ExportBundle{}, err
	}
	if err = json.Unmarshal(portable, &to); err != nil {
		return ExportBundle{}, err
	}
	contract, _ := PaintContract()
	if family.ID != familyID || to.Contract != contract || !matchesExportIdentity(from, to) {
		return ExportBundle{}, errors.New("portable theme must match the saved family and contain all its variants without parents")
	}
	familyPath := themesDirectory + "/" + family.ID + ".theme.json"
	manifest, err := EncodeManifest(config.PluginMeta{
		ID: pluginID, Name: to.Name, Version: "1.0.0", Description: to.Description,
		Category: theme.Capability, Capabilities: []string{theme.Capability},
	}, Manifest{
		Declarations: theme.Declarations{Themes: &theme.ThemesSpec{Families: []string{familyPath}}, Roles: nil},
		Accent:       nil,
	})
	if err != nil {
		return ExportBundle{}, err
	}
	return ExportBundle{pluginID: pluginID, familyPath: filepath.FromSlash(familyPath), manifest: manifest, family: portable}, nil
}

func matchesExportIdentity(from, to exportFamilyIdentity) bool {
	if from.ID != to.ID || from.Name != to.Name || from.Description != to.Description || len(from.Variants) != len(to.Variants) {
		return false
	}
	if (from.Author == nil) != (to.Author == nil) || from.Author != nil && *from.Author != *to.Author {
		return false
	}
	for i, want := range from.Variants {
		got := to.Variants[i]
		if want.Contrast == "" {
			want.Contrast = "normal"
		}
		want.Extends = ""
		if got != want {
			return false
		}
	}
	return true
}

// WriteDirectory creates a new plugin folder below the directory selected by
// the native chooser. Existing paths, including links, are never overwritten.
func (bundle ExportBundle) WriteDirectory(directory string) (string, error) {
	if !filepath.IsAbs(directory) {
		return "", errors.New("export destination must be an absolute directory")
	}
	info, err := os.Lstat(directory)
	if err != nil {
		return "", err
	}
	parent, err := openExportDirectory(info, func() (*os.Root, error) { return os.OpenRoot(directory) })
	if err != nil {
		return "", err
	}
	defer parent.Close()

	if err = parent.Mkdir(bundle.pluginID, exportDirectoryMode); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("%s already exists; choose a different export location", bundle.pluginID)
		}
		return "", err
	}
	info, err = parent.Lstat(bundle.pluginID)
	if err != nil {
		return "", err
	}
	folder, err := openExportDirectory(info, func() (*os.Root, error) { return parent.OpenRoot(bundle.pluginID) })
	if err != nil {
		return "", err
	}
	defer folder.Close()
	if err = bundle.writeFiles(folder); err != nil {
		// Only remove the still-owned, empty directory. Never roll back by
		// recursively deleting whatever later appears at the destination.
		if named, statErr := parent.Lstat(bundle.pluginID); statErr == nil && os.SameFile(info, named) {
			_ = parent.Remove(bundle.pluginID)
		}
		return "", err
	}
	return filepath.Join(directory, bundle.pluginID), nil
}

func openExportDirectory(info os.FileInfo, open func() (*os.Root, error)) (*os.Root, error) {
	if !info.IsDir() {
		return nil, errors.New("export destination must be a directory, not a link or file")
	}
	root, err := open()
	if err != nil {
		return nil, err
	}
	stat, err := root.Stat(".")
	if err != nil || !os.SameFile(info, stat) {
		root.Close()
		return nil, errors.New("export destination changed while opening")
	}
	return root, nil
}

func (bundle ExportBundle) writeFiles(root *os.Root) error {
	if err := root.Mkdir(themesDirectory, exportDirectoryMode); err != nil {
		return err
	}
	if err := writeExportFile(root, bundle.familyPath, bundle.family); err != nil {
		_ = root.Remove(themesDirectory)
		return err
	}
	// Publish the manifest last so a partial folder is never installable.
	if err := writeExportFile(root, "plugin.yaml", bundle.manifest); err != nil {
		_ = root.Remove(bundle.familyPath)
		_ = root.Remove(themesDirectory)
		return err
	}
	return nil
}

func writeExportFile(root *os.Root, name string, data []byte) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, exportFileMode)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	if err = errors.Join(writeErr, file.Close()); err != nil {
		_ = root.Remove(name)
		return err
	}
	return nil
}
