package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/omniview/internal/themecontract"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
	"gopkg.in/yaml.v3"
)

const (
	manifestName    = "plugin.yaml"
	maxManifestSize = 1 << 20
)

type source struct {
	owner    string
	families []SourceFamily
	findings []LintFinding
	archive  []archiveMember
}

type pluginManifest struct {
	ID           string            `yaml:"id"`
	Version      string            `yaml:"version"`
	Name         string            `yaml:"name,omitempty"`
	Description  string            `yaml:"description,omitempty"`
	Category     string            `yaml:"category,omitempty"`
	Capabilities []string          `yaml:"capabilities"`
	Themes       *theme.ThemesSpec `yaml:"themes,omitempty"`
}

func schemaFinding(file string, err error) LintFinding {
	return LintFinding{File: file, Rule: "schema", Severity: "error", Message: err.Error()}
}

func (input *source) addError(file string, err error) {
	input.findings = append(input.findings, schemaFinding(file, err))
}

func readSource(path string, packing bool) source {
	var input source
	info, err := os.Lstat(path)
	switch {
	case err != nil:
	case info.IsDir():
		return readBundle(path, info, packing)
	case packing:
		err = errors.New("select a theme plugin directory")
	case !info.Mode().IsRegular():
		err = errors.New("select a plugin directory or a regular family file")
	default:
		var family []byte
		family, err = readFamilyFile(path, info)
		if err == nil {
			return source{owner: "theme-lint", families: []SourceFamily{{File: path, Family: family}}}
		}
	}
	input.addError(path, err)
	return input
}

func readFamilyFile(path string, info os.FileInfo) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return readStatedFile(root, filepath.Base(path), info, theme.MaxFileSize)
}

func readBundle(path string, info os.FileInfo, packing bool) source {
	var input source
	root, err := os.OpenRoot(path)
	if err != nil {
		input.addError(path, err)
		return input
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		input.addError(path, errors.New("plugin directory changed while opening"))
		return input
	}
	manifestPath := filepath.Join(path, manifestName)
	limit := int64(maxManifestSize)
	if packing {
		limit = theme.MaxFileSize
	}
	manifest, err := readBundleMember(root, manifestName, limit)
	if err != nil {
		input.addError(manifestPath, err)
		return input
	}
	owner, families, err := readManifest(manifest, packing)
	if err != nil {
		input.addError(manifestPath, err)
		return input
	}
	input.owner = owner
	themesPath := filepath.Join(path, "themes")
	themes, err := openSubdirectory(root, "themes")
	if err != nil {
		input.addError(themesPath, err)
		return input
	}
	defer themes.Close()
	if packing {
		input.archive = append(input.archive, archiveMember{name: manifestName, data: manifest})
		for _, name := range []string{"README.md", "LICENSE"} {
			data, err := readBundleMember(root, name, theme.MaxFileSize)
			switch {
			case errors.Is(err, fs.ErrNotExist):
			case err != nil:
				input.addError(filepath.Join(path, name), err)
			default:
				if err := theme.ValidateArchiveText(data); err != nil {
					input.addError(filepath.Join(path, name), err)
					continue
				}
				input.archive = append(input.archive, archiveMember{name: name, data: data})
			}
		}
	}
	for _, name := range families {
		location := filepath.Join(path, filepath.FromSlash(name))
		data, err := readBundleMember(themes, strings.TrimPrefix(name, "themes/"), theme.MaxFileSize)
		if err != nil {
			input.addError(location, err)
			continue
		}
		input.families = append(input.families, SourceFamily{File: location, Family: data})
		if packing {
			input.archive = append(input.archive, archiveMember{name: name, data: data})
		}
	}
	return input
}

func readManifest(data []byte, packing bool) (owner string, families []string, err error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document, extra yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return "", nil, err
	}
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			err = errors.New("unexpected second YAML document")
		}
		return "", nil, err
	}
	var declarations theme.Declarations
	if err := document.Decode(&declarations); err != nil {
		return "", nil, err
	}
	// The host's SDK pin names only the legacy branding key. Check both
	// spellings before decoding the rest of the metadata in either binary.
	var branding struct {
		Accent *config.PluginTheme `yaml:"accent"`
		Theme  *config.PluginTheme `yaml:"theme"`
	}
	if err := document.Decode(&branding); err != nil {
		return "", nil, err
	}
	var manifest config.PluginMeta
	if err := document.Decode(&manifest); err != nil {
		return "", nil, err
	}
	if manifest.ID == "" || strings.TrimSpace(manifest.ID) != manifest.ID {
		return "", nil, errors.New("plugin manifest must name its ID")
	}
	if err := declarations.Validate(manifest.ID, manifest.Capabilities); err != nil {
		return "", nil, err
	}
	if declarations.Themes == nil {
		return "", nil, errors.New("plugin manifest does not declare theme families")
	}
	for i, capability := range manifest.Capabilities {
		if slices.Contains(manifest.Capabilities[:i], capability) {
			return "", nil, fmt.Errorf("duplicate capability %q", capability)
		}
		if _, ok := types.ParseCapability(capability); !ok && capability != theme.Capability {
			return "", nil, fmt.Errorf("unknown capability %q", capability)
		}
	}
	onlyData := !slices.ContainsFunc(manifest.Capabilities, func(capability string) bool {
		return capability != theme.Capability && capability != "visuals"
	})
	if onlyData && manifest.Requires != nil && len(manifest.Requires.Connections) > 0 {
		return "", nil, errors.New("data-only themes cannot declare requires.connections")
	}
	if err := manifest.Validate(); err != nil {
		return "", nil, err
	}
	if packing {
		if len(manifest.Capabilities) != 1 || manifest.Visuals != nil {
			return "", nil, errors.New("theme pack requires a theme-only plugin")
		}
		if strings.TrimSpace(manifest.Version) == "" {
			return "", nil, errors.New("theme pack requires a plugin version")
		}
		if !portableFileName(manifest.ID) {
			return "", nil, fmt.Errorf("plugin ID %q is not a portable file name", manifest.ID)
		}
		for _, name := range declarations.Themes.Families {
			if !portableFileName(strings.TrimPrefix(name, "themes/")) {
				return "", nil, fmt.Errorf("theme family path %q is not portable", name)
			}
		}
	}
	return manifest.ID, declarations.Themes.Families, nil
}

// Check the output name on every OS. Theme archives can be extracted on Windows.
func portableFileName(name string) bool {
	if !filepath.IsLocal(name) || strings.ContainsAny(name, `/\:*?"<>|`) ||
		strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") ||
		strings.IndexFunc(name, func(r rune) bool { return r < ' ' }) >= 0 {
		return false
	}
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToLower(strings.TrimRight(base, " "))
	switch base {
	case "con", "prn", "aux", "nul", "conin$", "conout$":
		return false
	}
	if strings.HasPrefix(base, "com") || strings.HasPrefix(base, "lpt") {
		switch base[3:] {
		case "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
			return false
		}
	}
	return true
}

func openSubdirectory(root *os.Root, name string) (*os.Root, error) {
	stated, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !stated.IsDir() {
		return nil, fmt.Errorf("%s must be a directory, not a link", name)
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := dir.Stat(".")
	if err != nil || !os.SameFile(stated, opened) {
		dir.Close()
		return nil, fmt.Errorf("%s changed while opening", name)
	}
	return dir, nil
}

func readBundleMember(root *os.Root, name string, max int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	return readStatedFile(root, name, info, max)
}

func readStatedFile(root *os.Root, name string, info os.FileInfo, max int64) ([]byte, error) {
	if !info.Mode().IsRegular() || info.Size() > max {
		return nil, fmt.Errorf("%s must be a regular file no larger than %d bytes", name, max)
	}
	// A file replaced with a FIFO must not block before the identity check.
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Size() > max {
		return nil, fmt.Errorf("%s changed while opening", name)
	}
	data, err := io.ReadAll(io.LimitReader(file, max+1))
	if err == nil && int64(len(data)) > max {
		return nil, fmt.Errorf("%s exceeds %d bytes", name, max)
	}
	return data, err
}
