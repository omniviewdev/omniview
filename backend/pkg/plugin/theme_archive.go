package plugin

import (
	"archive/tar"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/internal/themecontract"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// Audit the stream that is actually extracted. A filesystem walk would miss
// duplicate entries and special files skipped by the general extractor.
// Retain only a bounded set of names until we know the staged capabilities.
type themeArchiveEntries struct {
	members map[string]bool // true for directories
	folded  map[string]bool
	err     error
	size    int64
	strict  bool
	visuals bool
}

func (entries *themeArchiveEntries) observe(header *tar.Header) {
	if entries.err != nil {
		return
	}
	name := strings.TrimPrefix(header.Name, "./")
	switch header.Typeflag {
	case tar.TypeReg:
		var limit int
		if name == pluginMetaFile || name == "README.md" || name == "LICENSE" || themepack.ValidFamilyPath(name) {
			limit = themepack.MaxFileSize
		} else if entries.visuals {
			limit = derived.DataPackMemberLimit(name)
		}
		if limit == 0 || header.Mode&^int64(0666) != 0 {
			entries.err = fmt.Errorf("data-only archive disallows file %q (expected declared, non-executable data)", header.Name)
			return
		}
		if header.Size > int64(limit) {
			entries.err = fmt.Errorf("data-only archive file %q exceeds %d bytes", header.Name, limit)
			return
		}
	case tar.TypeDir:
		name = strings.TrimSuffix(name, "/")
		if name == "" {
			name = "."
		}
		visualDir := entries.visuals && (name == "visuals" || strings.HasPrefix(name, "visuals/") && fs.ValidPath(name))
		if name != "." && name != "themes" && !visualDir {
			entries.err = fmt.Errorf("data-only archive disallows directory %q", header.Name)
			return
		}
	default:
		entries.err = fmt.Errorf("data-only archive disallows non-regular entry %q", header.Name)
		return
	}
	maxEntries := themepack.MaxFamilies + 5
	if entries.visuals {
		maxEntries = derived.MaxDataPackArchiveEntries
		entries.size += header.Size
		if entries.size > derived.MaxDataPackArchiveBytes {
			entries.err = fmt.Errorf("compound data archive exceeds %d bytes", derived.MaxDataPackArchiveBytes)
			return
		}
		if entries.folded == nil {
			entries.folded = make(map[string]bool)
		}
		folded := strings.ToLower(name)
		if entries.folded[folded] {
			entries.err = fmt.Errorf("compound data archive has a duplicate entry %q", header.Name)
			return
		}
		entries.folded[folded] = true
	}
	if _, exists := entries.members[name]; exists || len(entries.members) >= maxEntries {
		entries.err = fmt.Errorf("data-only archive has duplicate entries or too many files: %q", header.Name)
		return
	}
	if entries.members == nil {
		entries.members = make(map[string]bool)
	}
	entries.members[name] = header.Typeflag == tar.TypeDir
}

func (entries *themeArchiveEntries) validate(meta config.PluginMeta, families []string, readMember func(string, int) ([]byte, error)) error {
	if entries.err != nil {
		return entries.err
	}
	allowed := map[string]bool{".": true, "themes": true, pluginMetaFile: false, "README.md": false, "LICENSE": false}
	for _, family := range families {
		allowed[family] = false
	}
	if err := derived.ValidateDataPacks(meta, func(name string, limit int) ([]byte, error) {
		if dir, found := entries.members[name]; !found || dir {
			return nil, fmt.Errorf("missing declared visual file %q", name)
		}
		allowed[name] = false
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			allowed[parent] = true
		}
		return readMember(name, limit)
	}); err != nil {
		return err
	}
	for name, dir := range entries.members {
		wantDir, declared := allowed[name]
		if !declared || dir != wantDir {
			return fmt.Errorf("data-only archive contains undeclared member %q", name)
		}
	}
	for _, name := range [...]string{"README.md", "LICENSE"} {
		if _, exists := entries.members[name]; exists {
			data, err := readMember(name, themepack.MaxFileSize)
			if err != nil {
				return err
			}
			if err := theme.ValidateArchiveText(data); err != nil {
				return fmt.Errorf("invalid data archive document %q: %w", name, err)
			}
		}
	}
	return nil
}
