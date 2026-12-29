// Package devcompose plans the one native pnpm workspace owned by a feature.
// Planning and receipt validation never write to selected sources or outputs.
package devcompose

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"
	"gopkg.in/yaml.v3"

	"github.com/omniviewdev/omniview/internal/devcontract"
	sdkconfig "github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/theme"
)

const Version = "12.14.0"
const RootEnvironment = "PNPM_CONFIG_WORKSPACE_DIR"

type Root struct {
	Path    string            `json:"path"`
	Version string            `json:"version"`
	Targets map[string]string `json:"targets"`
}
type Package struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Private bool   `json:"private"`
}
type File struct {
	Path string
	Data []byte
}

// LockConvergence describes a seed reconciliation, not the final native graph.
// Sources and field names contain no registry URLs or resolution values.
type LockConvergence struct {
	Section         string   `json:"section"`
	PackageKey      string   `json:"packageKey"`
	PreferredSource string   `json:"preferredSource"`
	OtherSource     string   `json:"otherSource"`
	ChangedFields   []string `json:"changedFields"`
}
type Plan struct {
	SchemaVersion int               `json:"schemaVersion"`
	WorkspaceID   string            `json:"workspaceID"`
	Root          string            `json:"root"`
	Version       string            `json:"version"`
	Roots         []Root            `json:"roots"`
	Packages      []Package         `json:"packages"`
	Targets       map[string]string `json:"targets"`
	SourceHashes  map[string]string `json:"sourceHashes"`
	Files         []File            `json:"-"`
	Convergence   []LockConvergence `json:"convergence,omitempty"`
	// Vendored lists the tarballs the composition accepted (vendored.go). Their files are inputs: SourceHashes holds their fingerprints.
	Vendored []VendoredTarball `json:"vendored,omitempty"`
}

type sourceSet struct {
	packages  []Package
	manifests map[string]map[string]any
	configs   map[string]map[string]any
	roots     []Root
	hashes    map[string]string
	locks     []string
	// documents holds each source lock once decoded; dropped holds, for a lock, the record keys of its vendored tarballs, which the aggregate does not take over.
	documents map[string][]map[string]any
	dropped   map[string]map[string]bool
	// vendored is the accepted tarballs, for the policy merge.
	vendored []VendoredTarball
	// publishedHost is the importers that take a host package from the registry, for the policy merge.
	publishedHost map[string]bool
	// scan reads a vendored tarball: the name its package.json gives it, or what is wrong with it (scanTarball; a test may stand in for it).
	scan func(raw []byte) (string, string)
}

func refusal(format string, args ...any) error {
	return fmt.Errorf("pnpm composition: "+format, args...)
}
func within(root, path string) bool {
	r, e := filepath.Rel(root, path)
	return e == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) && !filepath.IsAbs(r)
}
func exactPath(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return refusal("path must be absolute and canonical")
	}
	c, e := devcontract.CanonicalPath(path)
	if e != nil {
		return refusal("cannot resolve selected path")
	}
	if c != path {
		return refusal("selected path was redirected through a symlink")
	}
	return nil
}
func repository(w devcontract.ResolvedWorkspace, path string) (string, error) {
	if err := exactPath(path); err != nil {
		return "", err
	}
	for _, r := range w.Manifest.Repositories {
		root := filepath.Join(w.Root, r.Directory)
		if within(root, path) {
			if err := exactPath(root); err != nil {
				return "", err
			}
			rel, _ := filepath.Rel(root, path)
			for _, part := range strings.Split(rel, string(filepath.Separator)) {
				if strings.EqualFold(part, ".git") || strings.EqualFold(part, ".local") || strings.EqualFold(part, "node_modules") {
					return "", refusal("selected path overlaps repository metadata or output")
				}
			}
			if w.StateRoot != "" && (within(w.StateRoot, path) || within(path, w.StateRoot)) {
				return "", refusal("selected path overlaps workspace state")
			}
			return root, nil
		}
	}
	return "", refusal("path is not inside an exact selected repository")
}
func workspace(w devcontract.ResolvedWorkspace) error {
	if err := w.Manifest.Validate(); err != nil {
		return err
	}
	if err := exactPath(w.Root); err != nil {
		return err
	}
	if w.ManifestPath != filepath.Join(w.Root, "workspace.json") {
		return refusal("feature root is not the registered workspace root")
	}
	if err := exactPath(w.ManifestPath); err != nil {
		return err
	}
	raw, e := os.ReadFile(w.ManifestPath)
	if e != nil {
		return refusal("cannot read registered workspace manifest")
	}
	var m devcontract.WorkspaceManifest
	if json.Unmarshal(raw, &m) != nil || !reflect.DeepEqual(m, w.Manifest) {
		return refusal("registered workspace manifest changed")
	}
	for _, r := range w.Manifest.Repositories {
		if _, e := repository(w, filepath.Join(w.Root, r.Directory)); e != nil {
			return e
		}
	}
	return nil
}
func hash(data []byte) string { d := sha256.Sum256(data); return hex.EncodeToString(d[:]) }
func readInput(w devcontract.ResolvedWorkspace, s *sourceSet, path string) ([]byte, error) {
	return readInputUpTo(w, s, path, -1)
}

// errTooLarge is what readInputUpTo says of a file that holds more than its limit.
var errTooLarge = errors.New("larger than its limit")

// readInputUpTo is readInput for a file of at most limit bytes (of any size when limit is negative), and errTooLarge for a larger one. It reads one byte more
// than the limit from the file that it opened, so a file that grew since it was looked at is refused, not read whole, and no fingerprint is recorded for it.
func readInputUpTo(w devcontract.ResolvedWorkspace, s *sourceSet, path string, limit int64) ([]byte, error) {
	if err := exactPath(path); err != nil {
		return nil, err
	}
	if !within(w.Root, path) {
		return nil, refusal("source input escapes feature root")
	}
	rel, _ := filepath.Rel(w.Root, path)
	raw, e := readUpTo(path, limit)
	if errors.Is(e, errTooLarge) {
		return nil, e
	}
	if e != nil && !os.IsNotExist(e) {
		return nil, refusal("cannot read source input %s", filepath.ToSlash(rel))
	}
	if s == nil {
		return raw, nil
	}
	fingerprint := "absent"
	if e == nil {
		fingerprint = hash(raw)
	}
	key := filepath.ToSlash(rel)
	if prior, read := s.hashes[key]; read && prior != fingerprint {
		return nil, refusal("source input %s changed during planning", key)
	}
	s.hashes[key] = fingerprint
	return raw, nil
}

// readUpTo reads a file, or says errTooLarge when it holds more than limit bytes (any when limit is negative).
func readUpTo(path string, limit int64) ([]byte, error) {
	if limit < 0 {
		return os.ReadFile(path)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(raw)) > limit {
		return nil, errTooLarge
	}
	return raw, err
}

// lockDocuments decodes a source lock once: the vendored-tarball pass and the seed read the same documents.
func (s *sourceSet) lockDocuments(w devcontract.ResolvedWorkspace, path string) ([]map[string]any, error) {
	if docs, read := s.documents[path]; read {
		return docs, nil
	}
	raw, err := readInput(w, s, path)
	if err != nil {
		return nil, err
	}
	docs, err := decodeDocuments(raw)
	if err != nil {
		return nil, refusal("invalid source lock in %s", relative(w.Root, path))
	}
	s.documents[path] = docs
	return docs, nil
}

// Merge independently read policy inputs without losing discovery's evidence
// when the same path was consumed by both phases.
func mergeInputHashes(hashes, additional map[string]string) error {
	for path, fingerprint := range additional {
		if prior, read := hashes[path]; read && prior != fingerprint {
			return refusal("source input %s changed during planning", path)
		}
		hashes[path] = fingerprint
	}
	return nil
}
func readManifest(raw []byte, path string) (map[string]any, error) {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, refusal("invalid package manifest at %s", path)
	}
	if pin, ok := m["packageManager"]; ok {
		v, ok := pin.(string)
		if !ok || strings.Split(v, "+")[0] != "pnpm@"+Version {
			return nil, refusal("incompatible packageManager at %s; managed workspaces require pnpm@%s", path, Version)
		}
	}
	return m, nil
}
func excludedDirectory(name string) bool {
	return strings.HasPrefix(name, ".") || name == "node_modules" || name == "dist" || name == "build" || name == "coverage" || name == "vendor" || name == "target"
}

// workspaceMatch implements pnpm's ordinary path segments and recursive **.
// Unsupported syntax is refused instead of accidentally selecting fewer packages.
func workspaceMatch(pattern, rel string) (bool, error) {
	if strings.ContainsAny(pattern, "{}\\") || strings.HasPrefix(pattern, "/") || strings.Contains(pattern, "..") {
		return false, refusal("unsupported workspace package pattern")
	}
	var match func([]string, []string) (bool, error)
	match = func(p, r []string) (bool, error) {
		if len(p) == 0 {
			return len(r) == 0, nil
		}
		if p[0] == "**" {
			for i := 0; i <= len(r); i++ {
				ok, e := match(p[1:], r[i:])
				if e != nil || ok {
					return ok, e
				}
			}
			return false, nil
		}
		if len(r) == 0 {
			return false, nil
		}
		ok, e := filepath.Match(p[0], r[0])
		if e != nil {
			return false, refusal("invalid workspace package pattern")
		}
		if !ok {
			return false, nil
		}
		return match(p[1:], r[1:])
	}
	return match(strings.Split(strings.TrimSuffix(pattern, "/"), "/"), strings.Split(filepath.ToSlash(rel), "/"))
}
func included(path, repo string, configs map[string]map[string]any, plugin bool) (bool, error) {
	target := path
	configured := false
	for dir := path; ; dir = filepath.Dir(dir) {
		if config, ok := configs[dir]; ok {
			configured = true
			if target != dir {
				patterns, ok := config["packages"].([]any)
				if !ok {
					if _, present := config["packages"]; present {
						return false, refusal("packages must be a list at selected workspace config")
					}
					return false, nil
				}
				relativePath, _ := filepath.Rel(dir, target)
				included := false
				for _, value := range patterns {
					pattern, ok := value.(string)
					if !ok {
						return false, refusal("workspace package pattern must be a string")
					}
					excluded := strings.HasPrefix(pattern, "!")
					matches, err := workspaceMatch(strings.TrimPrefix(pattern, "!"), relativePath)
					if err != nil {
						return false, err
					}
					if matches {
						if excluded {
							return false, nil
						}
						included = true
					}
				}
				if !included {
					return false, nil
				}
			}
			// Nested workspace membership is resolved from its own root; an enclosing
			// workspace can still explicitly exclude that whole source subtree.
			target = dir
		}
		if dir == repo {
			break
		}
	}
	return configured || plugin || path == repo, nil
}

func workspaceOwner(dir string, configs map[string]map[string]any) string {
	for {
		if _, declared := configs[dir]; declared {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// PluginParticipation keeps directory discovery for legacy manifests without
// capabilities. An explicit list, even an empty one, is authoritative.
// It returns whether the plugin is data-only and whether to include its UI.
func PluginParticipation(meta *sdkconfig.PluginMeta) (bool, bool) {
	if meta.IsDataOnly() {
		return true, false
	}
	return false, meta.Capabilities == nil || meta.HasUICapabilities()
}

func skipPluginRepository(w devcontract.ResolvedWorkspace, sources *sourceSet, repo string) (bool, error) {
	path := filepath.Join(repo, "plugin.yaml")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil // A selected source may still be a planning skeleton.
	}
	if err != nil {
		return false, refusal("cannot inspect plugin manifest at %s: %v", relative(w.Root, path), err)
	}
	if !info.Mode().IsRegular() {
		return false, refusal("plugin manifest must be a regular file at %s", relative(w.Root, path))
	}
	data, err := readInputUpTo(w, nil, path, theme.MaxFileSize)
	if err != nil {
		return false, refusal("cannot read plugin manifest at %s: %v", relative(w.Root, path), err)
	}
	var projection sdkconfig.PluginMeta
	if decodeErr := projection.Load(bytes.NewReader(data)); decodeErr != nil {
		return false, refusal("cannot decode plugin manifest at %s: %v", relative(w.Root, path), decodeErr)
	}
	// Participation is the input, not branding. UI and skeletons retain
	// their existing implicit fingerprint; entering or leaving either
	// excluded class changes the hash map.
	dataOnly, includeUI := PluginParticipation(&projection)
	if dataOnly {
		sources.hashes[relative(w.Root, path)] = "data-only"
	} else if !includeUI {
		sources.hashes[relative(w.Root, path)] = "no-ui"
	}
	return !includeUI, nil
}

func discover(w devcontract.ResolvedWorkspace, roots []Root) (sourceSet, error) {
	return discoverSources(w, roots, nil)
}

type packageScanner struct {
	group              errgroup.Group
	mu                 sync.Mutex
	manifests, configs []string
}

func (s *packageScanner) scan(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return refusal("cannot discover selected repository")
	}
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case entry.IsDir():
			if excludedDirectory(name) {
				continue
			}
			child := filepath.Join(dir, name)
			if !s.group.TryGo(func() error { return s.scan(child) }) {
				if childErr := s.scan(child); childErr != nil {
					return childErr
				}
			}
		case entry.Type()&os.ModeSymlink != 0:
			if redirectedSource(dir, name) {
				return refusal("source package/config directory was redirected through a symlink")
			}
		case name == manifestFile, name == workspaceFile:
			s.record(dir, name)
		}
	}
	return nil
}

func redirectedSource(dir, name string) bool {
	if excludedDirectory(name) {
		return false
	}
	if name == manifestFile || name == workspaceFile {
		return true
	}
	info, err := os.Stat(filepath.Join(dir, name))
	return err == nil && info.IsDir()
}

func (s *packageScanner) record(dir, name string) {
	path := filepath.Join(dir, name)
	s.mu.Lock()
	if name == manifestFile {
		s.manifests = append(s.manifests, path)
	} else {
		s.configs = append(s.configs, path)
	}
	s.mu.Unlock()
}

// Scan every directory on each freshness barrier, including new package trees.
// Bound concurrent directory reads across all repositories. When busy, descend
// inline rather than blocking a worker on its children. Only candidate files
// need paths; read their contents serially in stable order after discovery.
func discoverPackageFiles(repos []string) ([]string, []string, error) {
	const maxReaders = 8
	var s packageScanner
	s.group.SetLimit(maxReaders)
	for _, repo := range repos {
		s.group.Go(func() error {
			if info, err := os.Lstat(repo); err != nil || !info.IsDir() {
				return refusal("cannot discover selected repository")
			}
			return s.scan(repo)
		})
	}
	if err := s.group.Wait(); err != nil {
		return nil, nil, err
	}
	sort.Strings(s.manifests)
	sort.Strings(s.configs)
	return s.manifests, s.configs, nil
}

func discoverSources(w devcontract.ResolvedWorkspace, roots []Root, previous *Plan) (sourceSet, error) {
	sources := sourceSet{
		manifests: map[string]map[string]any{},
		configs:   map[string]map[string]any{},
		hashes:    map[string]string{},
		documents: map[string][]map[string]any{},
		dropped:   map[string]map[string]bool{},
		scan:      scanTarball,
	}
	if err := workspace(w); err != nil {
		return sources, err
	}
	if len(roots) == 0 {
		return sources, refusal("no selected JavaScript roots")
	}
	if err := sources.checkFeaturePolicy(w); err != nil {
		return sources, err
	}
	selected := map[string]bool{}
	pluginRepos := map[string]bool{}
	excludedRepos := map[string]bool{}
	rootMap := map[string]Root{}
	if err := sources.selectPlugins(w, selected, pluginRepos, excludedRepos); err != nil {
		return sources, err
	}
	if err := selectRoots(w, roots, previous, selected, excludedRepos, rootMap); err != nil {
		return sources, err
	}
	manifestPaths, configPaths, err := discoverPackageFiles(sortedKeys(selected))
	if err != nil {
		return sources, err
	}
	if err = sources.loadConfigs(w, configPaths); err != nil {
		return sources, err
	}
	usedDirs := map[string]bool{}
	for _, path := range manifestPaths {
		if err = sources.loadPackage(w, path, pluginRepos, rootMap, usedDirs); err != nil {
			return sources, err
		}
	}
	if err = sources.requireManifests(w.Root, rootMap); err != nil {
		return sources, err
	}
	if _, err = readInput(w, &sources, w.ManifestPath); err != nil {
		return sources, err
	}
	for _, dir := range sortedKeys(usedDirs) {
		if err = sources.loadPolicyFiles(w, dir, rootMap); err != nil {
			return sources, err
		}
	}
	// Configs outside selected package ancestry do not govern this composition.
	for dir := range sources.configs {
		if !usedDirs[dir] {
			delete(sources.configs, dir)
			delete(sources.hashes, relative(w.Root, filepath.Join(dir, workspaceFile)))
		}
	}
	for _, path := range sortedKeys(rootMap) {
		sources.roots = append(sources.roots, rootMap[path])
	}
	return sources, nil
}

func (s *sourceSet) checkFeaturePolicy(w devcontract.ResolvedWorkspace) error {
	for _, name := range []string{".npmrc", ".pnpmfile.cjs", "pnpmfile.cjs", ".pnpmfile.mjs"} {
		raw, err := readInput(w, s, filepath.Join(w.Root, name))
		if err != nil {
			return err
		}
		if raw != nil {
			return refusal("unmanaged feature-root policy %s conflicts with the generated composition; keep authentication external and reconcile source policies", name)
		}
	}
	return nil
}

func (s *sourceSet) requireManifests(root string, rootMap map[string]Root) error {
	for path := range rootMap {
		if _, exists := s.manifests[path]; !exists {
			return refusal("selected JavaScript root has no actual package manifest at %s", relative(root, path))
		}
	}
	return nil
}

func (s *sourceSet) selectPlugins(w devcontract.ResolvedWorkspace, selected, pluginRepos, excludedRepos map[string]bool) error {
	for _, plugin := range w.Manifest.Plugins {
		repo, err := w.RepositoryPath(plugin.RepositoryID)
		if err != nil {
			return err
		}
		skip, err := skipPluginRepository(w, s, repo)
		if err != nil {
			return err
		}
		if skip {
			excludedRepos[repo] = true
		} else {
			selected[repo] = true
			pluginRepos[repo] = true
		}
	}
	return nil
}

func selectRoots(w devcontract.ResolvedWorkspace, roots []Root, previous *Plan, selected, excludedRepos map[string]bool, rootMap map[string]Root) error {
	for _, root := range roots {
		repo, err := repository(w, root.Path)
		if err != nil {
			return err
		}
		if excludedRepos[repo] {
			return excludedRoot(w, repo, root.Path, previous)
		}
		if root.Version != Version {
			return refusal("selected roots require exact pnpm@%s", Version)
		}
		if _, exists := rootMap[root.Path]; exists {
			return refusal("duplicate selected JavaScript root")
		}
		rootMap[root.Path] = root
		selected[repo] = true
	}
	host, _ := w.RepositoryPath("omniview")
	if _, exists := rootMap[host]; !exists {
		return refusal("selected host JavaScript root is required")
	}
	return nil
}

func excludedRoot(w devcontract.ResolvedWorkspace, repo, path string, previous *Plan) error {
	manifest := relative(w.Root, filepath.Join(repo, "plugin.yaml"))
	if previous != nil {
		drift := new(InputDriftError)
		drift.WorkspaceID = previous.WorkspaceID
		drift.Changed = []string{manifest}
		for _, pkg := range previous.Packages {
			if within(repo, pkg.Path) {
				drift.PackagesRemoved = append(drift.PackagesRemoved, relative(w.Root, pkg.Path))
			}
		}
		sort.Strings(drift.PackagesRemoved)
		return drift
	}
	return refusal("selected JavaScript root %q conflicts with non-UI capabilities in %q", relative(w.Root, path), manifest)
}

func (s *sourceSet) loadConfigs(w devcontract.ResolvedWorkspace, configPaths []string) error {
	for _, path := range configPaths {
		raw, err := readInput(w, s, path)
		if err != nil {
			return err
		}
		docs, err := decodeDocuments(raw)
		if err != nil || len(docs) != 1 {
			return refusal("invalid workspace config at %s", relative(w.Root, path))
		}
		s.configs[filepath.Dir(path)] = docs[0]
	}
	return nil
}

func (s *sourceSet) loadPackage(w devcontract.ResolvedWorkspace, path string, pluginRepos map[string]bool, rootMap map[string]Root, usedDirs map[string]bool) error {
	dir := filepath.Dir(path)
	repo, err := repository(w, dir)
	if err != nil {
		return err
	}
	selected, err := included(dir, repo, s.configs, pluginRepos[repo])
	if err != nil {
		return err
	}
	if _, explicit := rootMap[dir]; explicit {
		selected = true
	}
	if !selected {
		return nil
	}
	raw, err := readInput(w, s, path)
	if err != nil {
		return err
	}
	manifest, err := readManifest(raw, relative(w.Root, path))
	if err != nil {
		return err
	}
	name, _ := manifest["name"].(string)
	if name == "" {
		return refusal("selected package has no name at %s", relative(w.Root, dir))
	}
	version, _ := manifest["version"].(string)
	private, _ := manifest["private"].(bool)
	s.packages = append(s.packages, Package{Path: dir, Name: name, Version: version, Private: private})
	s.manifests[dir] = manifest
	for ancestor := dir; ; ancestor = filepath.Dir(ancestor) {
		usedDirs[ancestor] = true
		if ancestor == repo {
			break
		}
	}
	return nil
}

func (s *sourceSet) loadPolicyFiles(w devcontract.ResolvedWorkspace, dir string, rootMap map[string]Root) error {
	for _, name := range []string{workspaceFile, lockFilename, ".npmrc", ".pnpmfile.cjs", "pnpmfile.cjs", ".pnpmfile.mjs"} {
		if name == lockFilename && !s.ownsLock(dir, rootMap) {
			continue
		}
		path := filepath.Join(dir, name)
		raw, err := readInput(w, s, path)
		if err != nil {
			return err
		}
		if raw == nil {
			continue
		}
		switch name {
		case lockFilename:
			s.locks = append(s.locks, path)
		case workspaceFile:
			if _, discovered := s.configs[dir]; !discovered {
				return refusal("workspace declaration at %s appeared during planning", relative(w.Root, path))
			}
			if _, actual := s.manifests[dir]; actual {
				if _, exists := rootMap[dir]; !exists {
					rootMap[dir] = Root{Path: dir, Version: Version, Targets: nil}
				}
			}
		case ".pnpmfile.cjs", "pnpmfile.cjs", ".pnpmfile.mjs":
			return refusal("repository-local pnpm hook at %s cannot be represented; remove it or use standalone installation", relative(w.Root, path))
		}
	}
	return nil
}

// A package member's old standalone lock is inert under its
// source workspace. Do not seed or freshness-track it.
func (s *sourceSet) ownsLock(dir string, rootMap map[string]Root) bool {
	if owner := workspaceOwner(dir, s.configs); owner != "" {
		return owner == dir
	}
	_, explicit := rootMap[dir]
	return explicit
}
func relative(root, path string) string { r, _ := filepath.Rel(root, path); return filepath.ToSlash(r) }
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func New(w devcontract.ResolvedWorkspace, roots []Root, targets map[string]string) (Plan, error) {
	sources, err := discover(w, roots)
	if err != nil {
		return Plan{}, err
	}
	return compose(w, roots, targets, sources)
}

func compose(w devcontract.ResolvedWorkspace, roots []Root, targets map[string]string, sources sourceSet) (Plan, error) {
	for _, name := range []string{manifestFile, workspaceFile, lockFilename} {
		if err := exactPath(filepath.Join(w.Root, name)); err != nil {
			return Plan{}, err
		}
	}
	plan := Plan{
		SchemaVersion: 1,
		WorkspaceID:   w.Manifest.WorkspaceID,
		Root:          w.Root,
		Version:       Version,
		Roots:         sources.roots,
		Packages:      sources.packages,
		Targets:       map[string]string{},
		SourceHashes:  sources.hashes,
	}
	if err := plan.mergeTargets(roots, targets); err != nil {
		return Plan{}, err
	}
	if err := validateTargets(plan); err != nil {
		return Plan{}, err
	}
	vendored, err := vendoredTarballs(w, &sources, &plan)
	if err != nil {
		return Plan{}, err
	}
	plan.Vendored, sources.vendored = vendored, vendored
	sources.publishedHost = publishedHostRoots(plan, sources.manifests)
	if err := validateManifestDependencies(w, plan, sources.manifests); err != nil {
		return Plan{}, err
	}
	reconciled, err := reconcile(w, sources)
	if err != nil {
		return Plan{}, err
	}
	if err := mergeInputHashes(plan.SourceHashes, reconciled.inputHashes); err != nil {
		return Plan{}, err
	}
	policy := reconciled.settings
	lock, providers, err := seedLock(w, sources, &plan, policy, reconciled.sourcePatches)
	if err != nil {
		return Plan{}, err
	}
	if err = plan.applyOverrides(policy, providers); err != nil {
		return Plan{}, err
	}
	paths := make([]string, 0, len(plan.Packages))
	for _, pkg := range plan.Packages {
		paths = append(paths, relative(plan.Root, pkg.Path))
	}
	policy["packages"] = paths
	dependencies := map[string]string{}
	for name := range plan.Targets {
		dependencies[name] = "workspace:*"
	}
	for name, version := range providers {
		dependencies[name] = version
	}
	manifest := map[string]any{
		"name":                "omniview-feature-" + plan.WorkspaceID,
		"private":             true,
		"packageManager":      "pnpm@" + Version,
		"omniviewWorkspaceID": plan.WorkspaceID,
		"dependencies":        dependencies,
	}
	rawManifest, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Plan{}, err
	}
	config, err := yaml.Marshal(policy)
	if err != nil {
		return Plan{}, err
	}
	seedRootImporter(w, &plan, lock[len(lock)-1], mapping(policy[overridesKey]), dependencies)
	lockBytes, err := encodeDocuments(lock)
	if err != nil {
		return Plan{}, err
	}
	plan.Files = []File{
		{Path: filepath.Join(plan.Root, manifestFile), Data: append(rawManifest, '\n')},
		{Path: filepath.Join(plan.Root, workspaceFile), Data: config},
		{Path: filepath.Join(plan.Root, lockFilename), Data: lockBytes},
	}
	return plan, nil
}

func (plan *Plan) mergeTargets(roots []Root, targets map[string]string) error {
	for name, path := range targets {
		plan.Targets[name] = path
	}
	for _, root := range roots {
		for name, path := range root.Targets {
			if previous, exists := plan.Targets[name]; exists && previous != path {
				return refusal("ambiguous managed target %s", name)
			}
			plan.Targets[name] = path
		}
	}
	for i := range plan.Roots {
		plan.Roots[i].Targets = make(map[string]string, len(plan.Targets))
		for name, path := range plan.Targets {
			plan.Roots[i].Targets[name] = path
		}
	}
	return nil
}

func (plan *Plan) applyOverrides(policy map[string]any, providers map[string]string) error {
	overrides := mapping(policy[overridesKey])
	if overrides == nil {
		overrides = map[string]any{}
	}
	dropHostPairs(overrides, plan.Targets)
	for name := range plan.Targets {
		if err := managedOverride(overrides, name, "workspace:*"); err != nil {
			return err
		}
	}
	// Registry providers are singleton resolution policy, not peer evidence.
	// The install transaction must still audit original on-disk peer manifests.
	for name, version := range providers {
		if err := managedOverride(overrides, name, version); err != nil {
			return err
		}
	}
	policy[overridesKey] = overrides
	return nil
}

func seedRootImporter(w devcontract.ResolvedWorkspace, plan *Plan, main, overrides map[string]any, dependencies map[string]string) {
	// The seed describes the generated root, not any one source root.
	main[overridesKey] = overrides
	aggregate := map[string]any{}
	host, _ := w.RepositoryPath("omniview")
	importers := mapping(main["importers"])
	hostImporter := mapping(importers[relative(plan.Root, host)])
	for name, specifier := range dependencies {
		version := ""
		if path, local := plan.Targets[name]; local {
			version = "link:" + relative(plan.Root, path)
		} else {
			// A range (even an exact-looking one) without its source lock is
			// first-resolution input, not fabricated frozen dependency evidence.
			for _, section := range []string{"dependencies", "devDependencies", "optionalDependencies"} {
				if value, ok := mapping(mapping(hostImporter[section])[name])["version"].(string); ok {
					version = value
					break
				}
			}
			if version == "" {
				continue
			}
		}
		aggregate[name] = map[string]any{"specifier": specifier, "version": version}
	}
	importers["."] = map[string]any{"dependencies": aggregate}
	main["importers"] = importers
}
func validateTargets(plan Plan) error {
	names := map[string][]Package{}
	byPath := map[string]Package{}
	for _, pkg := range plan.Packages {
		names[pkg.Name] = append(names[pkg.Name], pkg)
		byPath[pkg.Path] = pkg
	}
	for name, path := range plan.Targets {
		pkg, selected := byPath[path]
		if !selected || pkg.Name != name {
			return refusal("managed target %s is not an actual selected package", name)
		}
		if len(names[name]) != 1 {
			return refusal("ambiguous exported managed-target name %s", name)
		}
		if name == "react" || name == "react-dom" {
			return refusal("React providers must use the selected host registry lock, not path links")
		}
	}
	for name, packages := range names {
		if len(packages) > 1 {
			for _, pkg := range packages {
				if !pkg.Private {
					return refusal("ambiguous public package name %s", name)
				}
			}
		}
	}
	return nil
}

// Validate checks topology, not freshness, so stopped unlink/recovery can
// preserve source edits. CheckInputs is a separate mandatory installation and
// runtime gate; generated bytes are attested by the canonical link journal.
func Validate(w devcontract.ResolvedWorkspace, plan Plan) error {
	if err := workspace(w); err != nil {
		return err
	}
	if plan.SchemaVersion != 1 || plan.Version != Version || plan.Root != w.Root || plan.WorkspaceID != w.Manifest.WorkspaceID {
		return refusal("composition does not match the registered workspace")
	}
	if len(plan.Roots) == 0 || len(plan.Packages) == 0 {
		return refusal("composition has no selected roots/packages")
	}
	rootPaths := map[string]bool{}
	host, _ := w.RepositoryPath("omniview")
	for _, root := range plan.Roots {
		if root.Version != Version {
			return refusal("incompatible selected root pin")
		}
		if _, err := repository(w, root.Path); err != nil {
			return err
		}
		if rootPaths[root.Path] {
			return refusal("duplicate composition root")
		}
		rootPaths[root.Path] = true
		for name, path := range root.Targets {
			if plan.Targets[name] != path {
				return refusal("root target does not match selected composition target %s", name)
			}
		}
	}
	if !rootPaths[host] {
		return refusal("composition does not select the host root")
	}
	seen := map[string]bool{}
	for _, pkg := range plan.Packages {
		if _, err := repository(w, pkg.Path); err != nil {
			return err
		}
		if seen[pkg.Path] {
			return refusal("duplicate selected package")
		}
		seen[pkg.Path] = true
	}
	if err := validateTargets(plan); err != nil {
		return err
	}
	if len(plan.Files) != 0 {
		if len(plan.Files) != 3 {
			return refusal("unexpected generated file set")
		}
		seen := map[string]bool{}
		for _, file := range plan.Files {
			name := filepath.Base(file.Path)
			if file.Path != filepath.Join(w.Root, name) || (name != manifestFile && name != workspaceFile && name != lockFilename) || seen[name] {
				return refusal("unexpected generated file path")
			}
			if err := exactPath(file.Path); err != nil {
				return err
			}
			seen[name] = true
		}
	}
	return nil
}

func CheckInputs(plan Plan) error {
	if plan.SchemaVersion != 1 || plan.Version != Version || len(plan.SourceHashes) == 0 {
		return refusal("missing or incompatible composition inputs")
	}
	if err := validateTargets(plan); err != nil {
		return err
	}
	if err := exactPath(plan.Root); err != nil {
		return err
	}
	raw, err := os.ReadFile(filepath.Join(plan.Root, "workspace.json"))
	if err != nil {
		return refusal("registered workspace manifest is unavailable")
	}
	var manifest devcontract.WorkspaceManifest
	if json.Unmarshal(raw, &manifest) != nil {
		return refusal("invalid registered workspace manifest")
	}
	workspace := devcontract.ResolvedWorkspace{Root: plan.Root, ManifestPath: filepath.Join(plan.Root, "workspace.json"), Manifest: manifest}
	if manifest.WorkspaceID != plan.WorkspaceID {
		return refusal("workspace identity changed")
	}
	current, err := discoverSources(workspace, plan.Roots, &plan)
	if err != nil {
		return err
	}
	for _, v := range plan.Vendored {
		// The same guards as when the tarball was checked: a file swapped for a symlink, a FIFO or a huge file is refused, not read.
		unusable := func(why string) error { return refusal("vendored tarball %q of %q %s", v.Tarball, v.Name, why) }
		if _, readErr := readTarball(workspace, &current, filepath.Join(plan.Root, filepath.FromSlash(v.Tarball)), unusable); readErr != nil {
			return readErr
		}
	}
	current.vendored = plan.Vendored
	current.publishedHost = publishedHostRoots(plan, current.manifests)
	reconciled, err := reconcile(workspace, current)
	if err != nil {
		return err
	}
	if err := mergeInputHashes(current.hashes, reconciled.inputHashes); err != nil {
		return err
	}
	for key := range plan.SourceHashes {
		if filepath.IsAbs(key) || filepath.ToSlash(filepath.Clean(key)) != key || !within(plan.Root, filepath.Join(plan.Root, key)) {
			return refusal("invalid source fingerprint path")
		}
	}
	return compareInputs(plan, current)
}

func decodeDocuments(raw []byte) ([]map[string]any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var docs []map[string]any
	for {
		var m map[string]any
		e := dec.Decode(&m)
		if e != nil {
			if errors.Is(e, io.EOF) {
				break
			}
			return nil, refusal("invalid YAML source document")
		}
		if m == nil {
			return nil, refusal("empty YAML source document")
		}
		docs = append(docs, m)
	}
	return docs, nil
}
func encodeDocuments(docs []map[string]any) ([]byte, error) {
	var out bytes.Buffer
	// Native pnpm recognizes its metadata/application stream only when the
	// first document is explicit; otherwise it parses as single-document YAML
	// and discards the entire seed as a broken lockfile.
	if len(docs) > 1 {
		out.WriteString("---\n")
	}
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	for _, doc := range docs {
		if e := enc.Encode(doc); e != nil {
			return nil, e
		}
	}
	if e := enc.Close(); e != nil {
		return nil, e
	}
	return out.Bytes(), nil
}
func mapping(value any) map[string]any { m, _ := value.(map[string]any); return m }
