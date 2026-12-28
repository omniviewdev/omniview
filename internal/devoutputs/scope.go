// Package devoutputs owns explicitly selected repository producer outputs. It is
// native-independent and shared by workspace builders and actual process owners.
package devoutputs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

type Producer string

const (
	Distribution Producer = "distribution"
	Bindings     Producer = "bindings"
	modules      Producer = "modules"
	// Shims and YAMLWorker are tracked outputs of checkouts from before their
	// generators were removed. Their records stay in force whatever is checked
	// out: only a record says that a changed tracked file is a build's, and lets a
	// restore put the committed bytes back.
	Shims       Producer = "shims"
	YAMLWorker  Producer = "yaml-worker"
	viteCache   Producer = "vite-cache"
	loaderCache Producer = "vite-loader-cache"
	typeCache   Producer = "typescript-cache"
	loaderFiles Producer = "vite-loader-files"
)

const modulesDirectory = "node_modules"
const filteredOutputMode = "filter"

type scope struct {
	workspace         devcontract.ResolvedWorkspace
	repos, identities map[string]string
	rootIdentity      string
	directory, path   string
}
type specification struct {
	Kind       Producer `json:"Kind"`
	Consumer   string   `json:"Consumer"`
	Target     string   `json:"Target"`
	Repository string   `json:"Repository"`
	Relative   string   `json:"Relative"`
	Mode       string   `json:"Mode"`
}

func contains(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}
func cleanPath(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("producer path must be absolute")
	}
	canonical, err := devcontract.CanonicalPath(path)
	if err != nil {
		return "", err
	}
	if canonical != filepath.Clean(path) {
		return "", &pathConflict{Path: path, ActualKind: "redirected", ExpectedKind: "canonical-path", Reason: "producer path or parent was redirected through a symlink"}
	}
	return canonical, nil
}
func newScope(w devcontract.ResolvedWorkspace) (scope, error) {
	s := scope{workspace: w, repos: map[string]string{}, identities: map[string]string{}}
	id, err := uuid.Parse(w.Manifest.WorkspaceID)
	if err != nil || id == uuid.Nil || id.String() != w.Manifest.WorkspaceID {
		return s, errors.New("repository outputs require exact workspace UUID")
	}
	root, err := cleanPath(w.Root)
	if err != nil {
		return s, err
	}
	collection := filepath.Dir(filepath.Dir(root))
	if filepath.Dir(root) != filepath.Join(collection, "workspaces") {
		return s, errors.New("repository outputs require registered workspaces collection")
	}
	defer observeVolumes()()
	s.rootIdentity, err = directoryIdentity(root)
	if err != nil {
		return s, err
	}
	for _, repo := range w.Manifest.Repositories {
		path := filepath.Join(root, repo.Directory)
		if !contains(root, path) || path == root {
			return s, errors.New("selected repository escapes workspace")
		}
		path, err = cleanPath(path)
		if err != nil {
			return s, err
		}
		s.repos[repo.ID] = path
		identity, e := directoryIdentity(path)
		if os.IsNotExist(e) {
			identity = absentKind
		} else if e != nil {
			return s, e
		}
		s.identities[repo.ID] = identity
	}
	s.directory = filepath.Join(collection, ".omniview-dev", "repository-outputs", w.Manifest.WorkspaceID)
	if _, err = cleanPath(s.directory); err != nil {
		return s, err
	}
	s.path = filepath.Join(s.directory, "journal.json")
	if w.StateRoot != "" {
		state, err := cleanPath(w.StateRoot)
		if err != nil {
			return s, err
		}
		if contains(state, s.directory) || contains(s.directory, state) {
			return s, errors.New("output metadata overlaps selected state boundary")
		}
	}
	return s, nil
}
func (s scope) repository(path string) (string, string, error) {
	path, err := cleanPath(path)
	if err != nil {
		return "", "", err
	}
	return s.canonicalRepository(path)
}

// canonicalRepository only checks the selected boundary. Callers must have
// just validated this path with cleanPath, without an intervening mutation.
func (s scope) canonicalRepository(path string) (string, string, error) {
	for _, root := range s.repos {
		if contains(root, path) {
			relative, _ := filepath.Rel(root, path)
			for _, part := range strings.Split(filepath.ToSlash(relative), "/") {
				if part == ".git" || part == ".local" {
					return "", "", errors.New("producer target overlaps repository metadata")
				}
			}
			if s.workspace.StateRoot != "" && (contains(s.workspace.StateRoot, path) || contains(path, s.workspace.StateRoot)) {
				return "", "", errors.New("producer target overlaps selected state")
			}
			return root, relative, nil
		}
	}
	return "", "", errors.New("producer target is not in a selected repository")
}
func (s scope) spec(consumer string, kind Producer) (specification, error) {
	var spec specification
	consumer, err := cleanPath(consumer)
	if err != nil {
		return spec, err
	}
	// Only composition installation may introduce this fixed aggregate scope.
	// It is not a selected repository, and carries no Git source authority.
	if consumer == s.workspace.Root && kind == modules {
		target := filepath.Join(consumer, modulesDirectory)
		spec = specification{Kind: modules, Consumer: consumer, Target: target, Repository: "", Relative: modulesDirectory, Mode: treeMode}
		if _, err = cleanPath(target); err != nil {
			return spec, err
		}
		if s.workspace.StateRoot != "" && (contains(s.workspace.StateRoot, target) || contains(target, s.workspace.StateRoot)) {
			return spec, errors.New("aggregate modules overlap selected state")
		}
		return spec, nil
	}
	repo, _, err := s.canonicalRepository(consumer)
	if err != nil {
		return spec, err
	}
	// A removed package keeps its records, so that a restore still deletes the
	// trees they own.
	if _, err = os.Stat(filepath.Join(consumer, "package.json")); err != nil && !s.retiredConsumer(consumer) {
		return spec, fmt.Errorf("producer consumer has no package manifest: %w", err)
	}
	var target string
	mode := treeMode
	switch kind {
	case Distribution:
		target = filepath.Join(consumer, "dist")
	case Bindings:
		if consumer != s.repos["omniview"] {
			return spec, errors.New("bindings producer must target selected host")
		}
		target = filepath.Join(consumer, "packages/omniviewdev-runtime/src/bindings")
	case Shims:
		if consumer != filepath.Join(s.repos["omniview"], "packages/omniviewdev-vite-plugin") {
			return spec, errors.New("shim producer must target selected host package")
		}
		target = filepath.Join(consumer, "shims")
	case YAMLWorker:
		if consumer != s.repos["omniview"] {
			return spec, errors.New("worker producer must target selected host")
		}
		target = filepath.Join(consumer, "ui/providers/monaco/yaml.worker.bundle.js")
		mode = fileKindName
	case modules:
		target = filepath.Join(consumer, modulesDirectory)
	case loaderCache:
		target = filepath.Join(consumer, "node_modules/.vite-temp")
	case typeCache:
		target = filepath.Join(consumer, "node_modules/.tmp")
	case loaderFiles:
		target = consumer
		mode = filteredOutputMode
	case viteCache:
		sum := sha256.Sum256([]byte(consumer))
		target = filepath.Join(s.directory, "cache", hex.EncodeToString(sum[:16]))
	default:
		return spec, errors.New("unknown repository producer")
	}
	relative := ""
	if kind != viteCache {
		relative, err = filepath.Rel(repo, target)
		if err != nil {
			return spec, err
		}
	}
	// Describe the exact static boundary before observing its filesystem shape.
	// Read-only inspection can then retain a typed root conflict without granting
	// mutation authority or inventing a second target convention.
	spec = specification{Kind: kind, Consumer: consumer, Target: target, Repository: repo, Relative: relative, Mode: mode}
	if _, err = cleanPath(target); err != nil {
		return spec, err
	}
	if kind != viteCache {
		if _, _, err = s.canonicalRepository(target); err != nil {
			return spec, err
		}
	}
	return spec, nil
}
func runGit(ctx context.Context, repo string, args ...string) ([]byte, error) {
	return runGitInput(ctx, repo, nil, args...)
}

func runGitInput(ctx context.Context, repo string, input io.Reader, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repo
	cmd.Stdin = input
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "GOWORK", "GOFLAGS", "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES":
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	cmd.Env = append(cmd.Env, "GOWORK=off", "GOFLAGS=")
	raw, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("selected source Git %s failed: %w", args[0], err)
	}
	return raw, nil
}
func head(ctx context.Context, repo string) (string, error) {
	raw, err := runGit(ctx, repo, "rev-parse", "HEAD")
	return strings.TrimSpace(string(raw)), err
}

func specHead(ctx context.Context, spec specification) (string, error) {
	if spec.Repository == "" && spec.Kind == modules && spec.Relative == modulesDirectory && spec.Mode == treeMode && spec.Target == filepath.Join(spec.Consumer, modulesDirectory) {
		return "", nil
	}
	return head(ctx, spec.Repository)
}

type committedFile struct {
	Data []byte
	Mode os.FileMode
}

func tracked(ctx context.Context, spec specification) (map[string]committedFile, error) {
	result := map[string]committedFile{}
	if spec.Kind == modules || spec.Kind == viteCache || spec.Kind == loaderCache || spec.Kind == typeCache {
		return result, nil
	}
	raw, err := runGit(ctx, spec.Repository, "ls-tree", "-r", "-z", "HEAD", "--", filepath.ToSlash(spec.Relative))
	if err != nil {
		return nil, err
	}
	type requestedBlob struct {
		relative, oid string
		mode          os.FileMode
	}
	var blobs []requestedBlob
	var requests strings.Builder
	for _, record := range bytes.Split(raw, []byte{0}) {
		if len(record) == 0 {
			continue
		}
		metadata, path, ok := bytes.Cut(record, []byte{'\t'})
		if !ok {
			return nil, errors.New("invalid committed source inventory")
		}
		relative, err := filepath.Rel(spec.Target, filepath.Join(spec.Repository, filepath.FromSlash(string(path))))
		if err != nil {
			return nil, err
		}
		if spec.Mode == filteredOutputMode &&
			(filepath.Dir(relative) != "." || !IsViteConfigTemporaryFile(filepath.Base(relative))) {
			continue
		}
		fields := strings.Fields(string(metadata))
		if len(fields) != 3 || fields[1] != "blob" || (fields[0] != "100644" && fields[0] != "100755") {
			return nil, errors.New("producer baseline contains a non-regular tracked source file")
		}
		mode := os.FileMode(0644)
		if fields[0] == "100755" {
			mode = 0755
		}
		blobs = append(blobs, requestedBlob{relative: relative, oid: fields[2], mode: mode})
		requests.WriteString(fields[2])
		requests.WriteByte('\n')
	}
	if len(blobs) == 0 {
		return result, nil
	}
	// One fresh batch replaces one cat-file process per committed file.
	raw, err = runGitInput(ctx, spec.Repository, strings.NewReader(requests.String()), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	for _, blob := range blobs {
		header, rest, ok := bytes.Cut(raw, []byte{'\n'})
		fields := strings.Fields(string(header))
		if !ok || len(fields) != 3 || fields[0] != blob.oid || fields[1] != "blob" {
			return nil, errors.New("invalid committed source blob response")
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil || size < 0 || size >= len(rest) || rest[size] != '\n' {
			return nil, errors.New("invalid committed source blob size")
		}
		result[blob.relative] = committedFile{Data: rest[:size:size], Mode: blob.mode}
		raw = rest[size+1:]
	}
	if len(raw) != 0 {
		return nil, errors.New("unexpected committed source blob data")
	}
	return result, nil
}

// IsViteConfigTemporaryFile identifies only Vite's exact source-root loader
// stamp names. Watchers and ownership snapshots share this one convention.
func IsViteConfigTemporaryFile(name string) bool {
	for _, base := range []string{"vite.config.ts", "vite.config.mts", "vite.config.js", "vite.config.mjs", "vite.config.cts", "vite.config.cjs"} {
		if strings.HasPrefix(name, base+".timestamp-") && strings.HasSuffix(name, ".mjs") {
			middle := strings.TrimSuffix(strings.TrimPrefix(name, base+".timestamp-"), ".mjs")
			parts := strings.Split(middle, "-")
			if len(parts) != 2 {
				return false
			}
			for i, part := range parts {
				if part == "" {
					return false
				}
				for _, c := range part {
					if c < '0' || c > '9' {
						if i == 0 || c < 'a' || c > 'f' {
							return false
						}
					}
				}
			}
			return true
		}
	}
	return false
}

func packageRoots(consumer string) ([]string, error) {
	roots := []string{consumer}
	raw, err := os.ReadFile(filepath.Join(consumer, "pnpm-workspace.yaml"))
	if os.IsNotExist(err) {
		return roots, nil
	}
	if err != nil {
		return nil, err
	}
	var doc struct {
		Packages []string `yaml:"packages"`
	}
	if err = yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	for i, pattern := range doc.Packages {
		negative := strings.HasPrefix(pattern, "!")
		plain := strings.TrimPrefix(pattern, "!")
		if filepath.IsAbs(plain) || strings.Contains(plain, "\\") {
			return nil, errors.New("workspace package pattern escapes selected install root")
		}
		for _, part := range strings.Split(plain, "/") {
			if part == ".." {
				return nil, errors.New("workspace package pattern escapes selected install root")
			}
		}
		plain = strings.TrimPrefix(plain, "./")
		if negative {
			plain = "!" + plain
		}
		doc.Packages[i] = plain
	}
	err = filepath.WalkDir(consumer, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == consumer {
			return nil
		}
		if entry.IsDir() && (entry.Name() == modulesDirectory || entry.Name() == ".git" || entry.Name() == ".local") {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(consumer, path)
		parts := strings.Split(filepath.ToSlash(rel), "/")
		possible := false
		for _, pattern := range doc.Packages {
			plain := strings.TrimPrefix(pattern, "!")
			if strings.HasPrefix(pattern, "!") {
				if strings.HasSuffix(plain, "/**") && matchPackage(strings.Split(plain, "/"), parts) {
					if entry.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
			} else if packagePrefix(strings.Split(plain, "/"), parts) {
				possible = true
			}
		}
		if !possible {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			info, e := os.Stat(path)
			if e == nil && info.IsDir() {
				return fmt.Errorf("workspace package discovery rejects directory symlinks: %s", path)
			}
			return nil
		}
		if !entry.IsDir() {
			return nil
		}
		if _, e := os.Stat(filepath.Join(path, "package.json")); os.IsNotExist(e) {
			return nil
		} else if e != nil {
			return e
		}
		selected := false
		for _, pattern := range doc.Packages {
			negative := strings.HasPrefix(pattern, "!")
			if matchPackage(strings.Split(strings.TrimPrefix(pattern, "!"), "/"), strings.Split(filepath.ToSlash(rel), "/")) {
				selected = !negative
			}
		}
		if selected {
			roots = append(roots, path)
		}
		return nil
	})
	sort.Strings(roots)
	return roots, err
}
func matchPackage(pattern, parts []string) bool {
	if len(pattern) == 0 {
		return len(parts) == 0
	}
	if pattern[0] == "**" {
		if matchPackage(pattern[1:], parts) {
			return true
		}
		return len(parts) > 0 && matchPackage(pattern, parts[1:])
	}
	if len(parts) == 0 {
		return false
	}
	matched, err := filepath.Match(pattern[0], parts[0])
	return err == nil && matched && matchPackage(pattern[1:], parts[1:])
}

func packagePrefix(pattern, parts []string) bool {
	if len(parts) == 0 {
		return true
	}
	if len(pattern) == 0 {
		return false
	}
	if pattern[0] == "**" {
		return packagePrefix(pattern[1:], parts) || packagePrefix(pattern, parts[1:])
	}
	matched, err := filepath.Match(pattern[0], parts[0])
	return err == nil && matched && packagePrefix(pattern[1:], parts[1:])
}
func readJournal(s scope) (journal, error) {
	raw, err := readJournalBytes(s.path)
	if os.IsNotExist(err) {
		return emptyJournal(s), nil
	}
	if err != nil {
		return emptyJournal(s), err
	}
	return decodeJournal(s, raw, false)
}

func emptyJournal(s scope) journal {
	return journal{Version: journalVersion, WorkspaceID: s.workspace.Manifest.WorkspaceID, Root: s.workspace.Root, RootIdentity: s.rootIdentity, Repositories: s.repos, RepositoryIdentities: s.identities, Entries: map[string]*outputEntry{}, Restoring: false}
}

// retiredConsumer is whether a consumer is a package that the host has removed
// (its end-to-end suite, the providers) and this checkout no longer holds.
func (s scope) retiredConsumer(consumer string) bool {
	host := s.repos["omniview"]
	if host == "" || !contains(filepath.Join(host, "e2e"), consumer) && consumer != filepath.Join(host, "packages/omniviewdev-providers") {
		return false
	}
	_, err := os.Stat(filepath.Join(consumer, "package.json"))
	return errors.Is(err, os.ErrNotExist)
}

func decodeJournal(s scope, raw []byte, inspection bool) (journal, error) {
	// Never decode into scope maps: encoding/json merges map keys, which could
	// replace our independent observations with the journal's own claims.
	var j journal
	if err := unmarshalJournal(raw, &j); err != nil {
		return j, err
	}
	if j.Version < 1 || j.Version > journalVersion || j.WorkspaceID != s.workspace.Manifest.WorkspaceID || j.Entries == nil {
		return j, errors.New("repository output journal identity differs")
	}
	if len(j.Entries) == 0 && !j.Restoring {
		return emptyJournal(s), nil
	}
	if j.Root != s.workspace.Root {
		return j, fmt.Errorf("unfinished repository outputs belong to another workspace location: journal %q, recorded %q, observed %q; reopen the original workspace or create a fresh workspace", s.path, j.Root, s.workspace.Root)
	}
	if !maps.Equal(j.Repositories, s.repos) {
		return j, fmt.Errorf("selected repositories changed before repository outputs were restored: %s", s.path)
	}
	if len(j.RepositoryIdentities) != len(s.identities) {
		return j, fmt.Errorf("selected repository directory identity set changed: %s", s.path)
	}
	if j.Version != journalVersion {
		if err := upgradeIdentities(s, &j); err != nil {
			return j, err
		}
	}
	if j.RootIdentity != "" || j.Version > 1 {
		if j.RootIdentity != s.rootIdentity {
			return j, identityMismatch(s, s.workspace.Root, j.RootIdentity, s.rootIdentity)
		}
	}
	for id, path := range s.repos {
		if j.RepositoryIdentities[id] != s.identities[id] {
			return j, identityMismatch(s, path, j.RepositoryIdentities[id], s.identities[id])
		}
	}
	var packedEntry *outputEntry
	if bytes.HasPrefix(raw, []byte(journalMagic)) {
		packedEntry = j.Entries[aggregateKey(j.Root)]
	}
	for key, entry := range j.Entries {
		// Only the packed aggregate's Expected paths were validated by the
		// decoder. Validate every other field, including recovery snapshots.
		record := entry
		if packedEntry != nil && entry == packedEntry {
			metadata := *entry
			metadata.Expected = nil
			record = &metadata
		}
		if err := validateEntryRecord(record); err != nil {
			return j, err
		}
		expected, e := s.spec(entry.Spec.Consumer, entry.Spec.Kind)
		var substitution *pathConflict
		if e != nil && !errors.As(e, &substitution) || expected != entry.Spec || key != entry.Spec.Target+"|"+string(entry.Spec.Kind) {
			return j, errors.New("repository output journal target is not the selected producer")
		}
		if e != nil && !inspection {
			return j, conflict(entry.Spec, "owned", "journal", nil, nil, e)
		}
		if entry.Spec.Consumer == s.workspace.Root && (j.RootIdentity == "" || entry.Spec.Kind != modules || len(entry.Exclude) != 0) {
			return j, errors.New("aggregate modules require exact feature identity and immutable store ownership")
		}
		for _, excluded := range entry.Exclude {
			if entry.Spec.Kind != modules || (excluded != ".vite-temp" && excluded != ".tmp") {
				return j, errors.New("journal contains an unowned cache exclusion")
			}
			kind := cacheKind(excluded)
			child, exists := j.Entries[filepath.Join(entry.Spec.Target, excluded)+"|"+string(kind)]
			if !exists || child == nil || child.Spec.Consumer != entry.Spec.Consumer || child.Spec.Kind != kind {
				return j, errors.New("cache exclusion has no independent writer ownership")
			}
		}
	}
	return j, nil
}
