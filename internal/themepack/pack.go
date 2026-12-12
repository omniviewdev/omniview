// Package themepack confines bundle reads and admits declarative theme families.
package themepack

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/theme"
)

// Family preserves the admitted author document for the window compiler.
type Family struct {
	Path     string
	JSON     json.RawMessage
	Variants []VariantPolicy
}

// VariantPolicy contains the host-owned facts about one admitted variant.
type VariantPolicy struct {
	ID        string
	VariantID string
	Contrast  string
	Material  string
	Paint     theme.Variant `json:"-"`
}

// Pack is the validated contribution of one owner. Only marks a theme-only
// bundle, which must not contain undeclared archive members.
type Pack struct {
	Families  []string
	Documents []Family
	Only      bool
}

// LoadLinked checks a live source against its installed binding and admits
// only the families declared in the source manifest.
func LoadLinked(source string, meta config.PluginMeta) (Pack, error) {
	root, err := os.OpenRoot(source)
	if err != nil {
		return Pack{}, err
	}
	defer root.Close()
	reader := bundleFiles{root: root, themes: nil, observe: nil}
	defer reader.close()
	return reader.loadLinked(meta)
}

// LoadRoot reads family files declared by the admitted metadata from a held bundle.
func LoadRoot(root *os.Root, meta config.PluginMeta) (Pack, error) {
	reader := bundleFiles{root: root, themes: nil, observe: nil}
	defer reader.close()
	return Validate(meta, reader.readFamily)
}

// Validate admits the families named by metadata already validated by the SDK.
// readFamily must confine and bound reads to the originating bundle.
func Validate(meta config.PluginMeta, readFamily func(path string) ([]byte, error)) (Pack, error) {
	pack := Pack{Families: nil, Documents: nil, Only: IsDataOnly(meta)}
	if meta.Themes == nil {
		return pack, nil
	}
	pack.Families = meta.Themes.Families
	pack.Documents = make([]Family, 0, len(pack.Families))
	seen := make(map[string]bool, len(pack.Families))
	for _, path := range pack.Families {
		data, familyErr := readFamily(path)
		if familyErr != nil {
			return Pack{}, fmt.Errorf("%s: %w", path, familyErr)
		}
		family, familyErr := theme.ParseFamily(meta.ID, data)
		if familyErr != nil {
			return Pack{}, fmt.Errorf("%s: %w", path, familyErr)
		}
		if seen[family.ID] {
			return Pack{}, fmt.Errorf("%s: duplicate theme family ID %q", path, family.ID)
		}
		seen[family.ID] = true
		pack.Documents = append(pack.Documents, familySource(path, data, family))
	}
	return pack, nil
}

// ParseUserFamily keeps the admitted user file and its qualified variant policies.
func ParseUserFamily(data []byte) (string, Family, error) {
	family, err := theme.ParseUserFamily(data)
	if err != nil {
		return "", Family{}, err
	}
	return family.ID, familySource(family.ID+".theme.json", data, family), nil
}

func familySource(path string, data []byte, family theme.Family) Family {
	document := Family{Path: path, JSON: data, Variants: make([]VariantPolicy, len(family.Variants))}
	for i, variant := range family.Variants {
		contrast, material := variant.Contrast, variant.Material
		if contrast == "" {
			contrast = "normal"
		}
		if material == "" {
			material = "any"
		}
		document.Variants[i] = VariantPolicy{
			ID: variant.ID, VariantID: variant.ID[strings.LastIndexByte(variant.ID, '/')+1:],
			Contrast: contrast, Material: material, Paint: variant,
		}
	}
	return document
}

// DeclaresThemes reports whether metadata includes the themes capability.
func DeclaresThemes(meta config.PluginMeta) bool {
	return slices.Contains(meta.Capabilities, theme.Capability)
}

// IsDataOnly reports whether a theme manifest declares only data capabilities.
func IsDataOnly(meta config.PluginMeta) bool {
	return DeclaresThemes(meta) && !slices.ContainsFunc(meta.Capabilities, func(name string) bool {
		return name != theme.Capability && name != "visuals"
	})
}

func readFile(root *os.Root, path string, limit int64) ([]byte, error) {
	info, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	return readStatedFile(root, path, info, limit)
}

func readStatedFile(root *os.Root, path string, info os.FileInfo, limit int64) ([]byte, error) {
	file, err := openStatedFile(root, path, info, limit)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, limit)
	}
	return data, err
}

func openStatedFile(root *os.Root, path string, info os.FileInfo, limit int64) (*os.File, error) {
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("%s must be a regular file no larger than %d bytes", path, limit)
	}
	// A linked source can swap a regular file for a FIFO after Stat.
	file, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Size() > limit {
		file.Close()
		return nil, fmt.Errorf("%s changed while opening", path)
	}
	return file, nil
}
