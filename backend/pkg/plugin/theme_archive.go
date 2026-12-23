package plugin

import (
	"archive/tar"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/contract"
	"github.com/omniviewdev/plugin-sdk/pkg/theme"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

const (
	archiveReadmeFile      = "README.md"
	archiveLicenseFile     = "LICENSE"
	archiveFactsFile       = "contract.json" // what the plugin uses, written by its packager
	archiveDataPermissions = 0o666
	// Root and theme directories plus the manifest, README and license.
	themeArchiveEnvelopeEntries = 5
)

// Audit the stream that is actually extracted. A filesystem walk would miss
// duplicate entries and special files skipped by the general extractor.
// Retain only a bounded set of names until we know the staged capabilities.
type themeArchiveEntries struct {
	members       map[string]bool // true for directories
	folded        map[string]bool
	err           error
	executableErr error
	size          int64
	strict        bool
	visuals       bool
	facts         bool // the root holds contract.json
}

func (entries *themeArchiveEntries) observe(header *tar.Header) {
	// Only the extracted manifest decides which policy applies. A valid check
	// pack can fail the theme allowlist before a later executable is seen.
	if !entries.strict && entries.executableErr == nil {
		entries.executableErr = executableMemberError(header)
	}
	if entries.err != nil {
		return
	}
	name := strings.TrimPrefix(header.Name, "./")
	if name == archiveFactsFile && header.Typeflag == tar.TypeReg {
		entries.err = entries.observeFacts(header)
		return
	}
	switch header.Typeflag {
	case tar.TypeReg:
		if entries.err = entries.validateFile(header, name); entries.err != nil {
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
	maxEntries := theme.MaxFamilies + themeArchiveEnvelopeEntries
	if entries.visuals {
		maxEntries = derived.MaxDataPackArchiveEntries
		if entries.err = entries.observeCompoundMember(header, name); entries.err != nil {
			return
		}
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

// observeFacts admits the plugin's facts, which the host does not read: one regular file of at most a facts file's
// size, not executable. It is no member of the bundle, so it counts against none of the bundle's caps.
func (entries *themeArchiveEntries) observeFacts(header *tar.Header) error {
	if entries.facts || header.Mode&^archiveDataPermissions != 0 || header.Size > contract.MaxIndexBytes {
		return fmt.Errorf("data-only archive disallows %q (expected one non-executable file of at most %d bytes)",
			header.Name, contract.MaxIndexBytes)
	}
	entries.facts = true
	return nil
}

func executableMemberError(header *tar.Header) error {
	name := filepath.ToSlash(filepath.Clean(header.Name))
	top, rest, _ := strings.Cut(strings.TrimLeft(name, "/"), "/")
	sub, _, _ := strings.Cut(rest, "/")
	if strings.EqualFold(top, "bin") || (strings.EqualFold(top, "backend") && strings.EqualFold(sub, "bin")) ||
		(header.Typeflag == tar.TypeReg && (header.Mode&^archiveDataPermissions != 0 ||
			strings.EqualFold(path.Base(name), plugintypes.BinaryName()))) {
		return fmt.Errorf("data-only archive disallows executable member %q", header.Name)
	}
	return nil
}

func (entries *themeArchiveEntries) validateFile(header *tar.Header, name string) error {
	var limit int
	switch {
	case name == pluginMetaFile || name == archiveReadmeFile || name == archiveLicenseFile || theme.ValidFamilyPath(name):
		limit = theme.MaxFileSize
	case entries.visuals:
		limit = visuals.MemberLimit(name)
	}
	if limit == 0 || header.Mode&^archiveDataPermissions != 0 {
		return fmt.Errorf("data-only archive disallows file %q (expected declared, non-executable data)", header.Name)
	}
	if header.Size > int64(limit) {
		return fmt.Errorf("data-only archive file %q exceeds %d bytes", header.Name, limit)
	}
	return nil
}

func (entries *themeArchiveEntries) observeCompoundMember(header *tar.Header, name string) error {
	entries.size += header.Size
	if entries.size > derived.MaxDataPackArchiveBytes {
		return fmt.Errorf("compound data archive exceeds %d bytes", derived.MaxDataPackArchiveBytes)
	}
	folded := strings.ToLower(name)
	if entries.folded[folded] {
		return fmt.Errorf("compound data archive has a duplicate entry %q", header.Name)
	}
	if entries.folded == nil {
		entries.folded = make(map[string]bool)
	}
	entries.folded[folded] = true
	return nil
}

func (entries *themeArchiveEntries) validate(meta config.PluginMeta, families []string, readMember func(string, int) ([]byte, error)) error {
	if entries.err != nil {
		return entries.err
	}
	allowed := map[string]bool{".": true, "themes": true, pluginMetaFile: false, archiveReadmeFile: false, archiveLicenseFile: false}
	for _, family := range families {
		allowed[family] = false
	}
	if _, err := visuals.ValidateDeclared(meta, func(name string, limit int) ([]byte, error) {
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
	return entries.validateDocuments(readMember)
}

func (entries *themeArchiveEntries) validateDocuments(readMember func(string, int) ([]byte, error)) error {
	for _, name := range [...]string{archiveReadmeFile, archiveLicenseFile} {
		if _, exists := entries.members[name]; !exists {
			continue
		}
		data, err := readMember(name, theme.MaxFileSize)
		if err != nil {
			return err
		}
		if err = theme.ValidateArchiveText(data); err != nil {
			return fmt.Errorf("invalid data archive document %q: %w", name, err)
		}
	}
	return nil
}
