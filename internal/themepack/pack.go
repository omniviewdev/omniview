// Package themepack confines bundle reads and admits declarative theme families.
package themepack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"

	theme "github.com/omniviewdev/omniview/internal/themecontract"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

const (
	MaxFamilies     = theme.MaxFamilies
	MaxFileSize     = theme.MaxFileSize
	maxManifestSize = 1 << 20
)

// Variant is a structurally validated variant with resolved overrides.
type Variant = theme.Variant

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
	Paint     Variant `json:"-"`
}

// Pack is the validated contribution of one owner. Only marks a theme-only
// bundle, which must not contain undeclared archive members.
type Pack struct {
	Manifest  Manifest
	Families  []string
	Documents []Family
	Only      bool
}

// Load reads the theme subprojection of plugin.yaml and its declared families.
// The pinned SDK does not expose Themes yet. Development themes read the
// live source manifest and keep the installed binding's identity and capabilities.
func Load(location, linkedSource string, meta config.PluginMeta) (Pack, error) {
	fromSource := linkedSource != "" && DeclaresThemes(meta)
	if fromSource {
		location = linkedSource
	}
	root, err := os.OpenRoot(location)
	if err != nil {
		return Pack{}, err
	}
	defer root.Close()
	return LoadRoot(root, meta, fromSource)
}

// ReadManifest captures the bounded, confined metadata of a bundle.
func ReadManifest(root *os.Root) ([]byte, error) {
	return readFile(root, "plugin.yaml", maxManifestSize)
}

// LoadRoot reads a held bundle directory. If its files are from a linked
// source, verify the source still names the installed binding.
func LoadRoot(root *os.Root, meta config.PluginMeta, fromSource bool) (Pack, error) {
	reader := bundleFiles{root: root, themes: nil, observe: nil}
	defer reader.close()
	return loadRoot(meta, fromSource, reader.read)
}

func loadRoot(meta config.PluginMeta, fromSource bool, read func(string, int64) ([]byte, error)) (Pack, error) {
	data, err := read("plugin.yaml", maxManifestSize)
	if err != nil {
		return Pack{}, err
	}
	if fromSource {
		var source config.PluginMeta
		if err = source.Load(bytes.NewReader(data)); err != nil {
			return Pack{}, fmt.Errorf("plugin.yaml: %w", err)
		}
		if source.ID != meta.ID || !slices.Equal(source.Capabilities, meta.Capabilities) {
			return Pack{}, errors.New("linked theme source changed identity or capabilities; relink the plugin")
		}
		meta = source
	}
	return Validate(meta, data, func(path string) ([]byte, error) {
		return read(path, MaxFileSize)
	})
}

// Validate checks a captured manifest and reads only its admitted family
// paths. readFamily must confine and bound reads to the originating bundle.
func Validate(meta config.PluginMeta, pluginYAML []byte, readFamily func(path string) ([]byte, error)) (Pack, error) {
	manifest, err := DecodeManifest(pluginYAML, meta)
	if err != nil {
		return Pack{}, fmt.Errorf("plugin.yaml: %w", err)
	}
	pack := Pack{Manifest: manifest, Families: nil, Documents: nil, Only: IsDataOnly(meta)}
	if pack.Only && meta.Requires != nil && len(meta.Requires.Connections) > 0 {
		return Pack{}, errors.New("data-only themes cannot declare requires.connections")
	}
	if manifest.Themes == nil {
		return pack, nil
	}
	pack.Families = manifest.Themes.Families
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

// DeclaresThemes reports whether the pinned metadata includes the raw capability.
func DeclaresThemes(meta config.PluginMeta) bool {
	return slices.Contains(meta.Capabilities, theme.Capability)
}

// IsDataOnly reports whether a theme manifest declares only data capabilities.
func IsDataOnly(meta config.PluginMeta) bool {
	return DeclaresThemes(meta) && !slices.ContainsFunc(meta.Capabilities, func(name string) bool {
		return name != theme.Capability && name != "visuals"
	})
}

// ValidFamilyPath admits only flat, canonical theme paths.
func ValidFamilyPath(path string) bool {
	return theme.ValidFamilyPath(path)
}

func readFile(root *os.Root, path string, limit int64) ([]byte, error) {
	info, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	return readStatedFile(root, path, info, limit)
}

func readStatedFile(root *os.Root, path string, info os.FileInfo, limit int64) ([]byte, error) {
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("%s must be a regular file no larger than %d bytes", path, limit)
	}
	// A linked source can swap a regular file for a FIFO after Stat.
	file, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Size() > limit {
		return nil, fmt.Errorf("%s changed while opening", path)
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, limit)
	}
	return data, err
}
