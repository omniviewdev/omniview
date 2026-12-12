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

	"gopkg.in/yaml.v3"

	theme "github.com/omniviewdev/omniview/internal/themecontract"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	manifestName    = "plugin.yaml"
	maxManifestSize = 1 << 20
	publicFileMode  = 0o644
	publicDirMode   = 0o755
)

type source struct {
	owner    string
	families []SourceFamily
	findings []LintFinding
	archive  []archiveMember
}

func singleFamilySource(owner, file string, data []byte) source {
	return source{
		owner: owner, families: []SourceFamily{{File: file, Family: data}},
		findings: nil, archive: nil,
	}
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
	return LintFinding{File: file, Variant: "", Role: "", Rule: "schema", Severity: severityError, Message: err.Error()}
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
			return singleFamilySource("theme-lint", path, family)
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
		input.addArchiveText(root, path)
	}
	for _, name := range families {
		location := filepath.Join(path, filepath.FromSlash(name))
		data, readErr := readBundleMember(themes, strings.TrimPrefix(name, "themes/"), theme.MaxFileSize)
		if readErr != nil {
			input.addError(location, readErr)
			continue
		}
		input.families = append(input.families, SourceFamily{File: location, Family: data})
		if packing {
			input.archive = append(input.archive, archiveMember{name: name, data: data})
		}
	}
	return input
}

func (input *source) addArchiveText(root *os.Root, path string) {
	for _, name := range []string{"README.md", "LICENSE"} {
		data, err := readBundleMember(root, name, theme.MaxFileSize)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			input.addError(filepath.Join(path, name), err)
		default:
			if textErr := theme.ValidateArchiveText(data); textErr != nil {
				input.addError(filepath.Join(path, name), textErr)
				continue
			}
			input.archive = append(input.archive, archiveMember{name: name, data: data})
		}
	}
}

func readManifest(data []byte, packing bool) (string, []string, error) {
	document, err := decodeManifestDocument(data)
	if err != nil {
		return "", nil, err
	}
	var declarations theme.Declarations
	if decodeErr := document.Decode(&declarations); decodeErr != nil {
		return "", nil, decodeErr
	}
	// The host's SDK pin names only the legacy branding key. Check both
	// spellings before decoding the rest of the metadata in either binary.
	var branding struct {
		Accent *config.PluginTheme `yaml:"accent"`
		Theme  *config.PluginTheme `yaml:"theme"`
	}
	if decodeErr := document.Decode(&branding); decodeErr != nil {
		return "", nil, decodeErr
	}
	var manifest config.PluginMeta
	if decodeErr := document.Decode(&manifest); decodeErr != nil {
		return "", nil, decodeErr
	}
	if manifest.ID == "" || strings.TrimSpace(manifest.ID) != manifest.ID {
		return "", nil, errors.New("plugin manifest must name its ID")
	}
	if validationErr := declarations.Validate(manifest.ID, manifest.Capabilities); validationErr != nil {
		return "", nil, validationErr
	}
	if declarations.Themes == nil {
		return "", nil, errors.New("plugin manifest does not declare theme families")
	}
	if validationErr := validateManifestCapabilities(&manifest); validationErr != nil {
		return "", nil, validationErr
	}
	if validationErr := manifest.Validate(); validationErr != nil {
		return "", nil, validationErr
	}
	families := declarations.Themes.Families
	if packing {
		if packErr := validatePackManifest(&manifest, families); packErr != nil {
			return "", nil, packErr
		}
	}
	return manifest.ID, families, nil
}

func decodeManifestDocument(data []byte) (yaml.Node, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document, extra yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return yaml.Node{}, err
	}
	err := decoder.Decode(&extra)
	switch {
	case errors.Is(err, io.EOF):
		return document, nil
	case err != nil:
		return yaml.Node{}, err
	default:
		return yaml.Node{}, errors.New("unexpected second YAML document")
	}
}

func validateManifestCapabilities(manifest *config.PluginMeta) error {
	for i, capability := range manifest.Capabilities {
		if slices.Contains(manifest.Capabilities[:i], capability) {
			return fmt.Errorf("duplicate capability %q", capability)
		}
		if _, ok := types.ParseCapability(capability); !ok && capability != theme.Capability {
			return fmt.Errorf("unknown capability %q", capability)
		}
	}
	onlyData := !slices.ContainsFunc(manifest.Capabilities, func(capability string) bool {
		return capability != theme.Capability && capability != "visuals"
	})
	if onlyData && manifest.Requires != nil && len(manifest.Requires.Connections) > 0 {
		return errors.New("data-only themes cannot declare requires.connections")
	}
	return nil
}

func validatePackManifest(manifest *config.PluginMeta, families []string) error {
	if len(manifest.Capabilities) != 1 || manifest.Visuals != nil {
		return errors.New("theme pack requires a theme-only plugin")
	}
	if strings.TrimSpace(manifest.Version) == "" {
		return errors.New("theme pack requires a plugin version")
	}
	if !portableFileName(manifest.ID) {
		return fmt.Errorf("plugin ID %q is not a portable file name", manifest.ID)
	}
	for _, name := range families {
		if !portableFileName(strings.TrimPrefix(name, "themes/")) {
			return fmt.Errorf("theme family path %q is not portable", name)
		}
	}
	return nil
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

func readBundleMember(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	return readStatedFile(root, name, info, limit)
}

func readStatedFile(root *os.Root, name string, info os.FileInfo, limit int64) ([]byte, error) {
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("%s must be a regular file no larger than %d bytes", name, limit)
	}
	// A file replaced with a FIFO must not block before the identity check.
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Size() > limit {
		return nil, fmt.Errorf("%s changed while opening", name)
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", name, limit)
	}
	return data, err
}
