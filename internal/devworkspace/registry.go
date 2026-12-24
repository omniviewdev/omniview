// Package devworkspace manages registered sources and ownership-safe feature worktrees.
// It has no desktop, native UI, or production-profile dependency.
package devworkspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

const (
	sourceUsageExit    = 2
	sourceConflictExit = 4
	sourceFailureExit  = 5
)

type SourceSpec struct {
	ID         string `json:"id"`
	Path       string `json:"path"`
	Worktree   string `json:"worktree,omitempty"`
	DefaultRef string `json:"defaultRef,omitempty"`
	Directory  string `json:"directory,omitempty"`
}

type Source struct {
	ID         string `json:"id"`
	CommonDir  string `json:"commonDir"`
	Worktree   string `json:"worktree,omitempty"`
	DefaultRef string `json:"defaultRef"`
	Directory  string `json:"directory"`
}

type Registry struct {
	SchemaVersion int      `json:"schemaVersion"`
	Repositories  []Source `json:"repositories"`
}

type InitOptions struct {
	Root string
	// Sources replaces automatic discovery. Explicit mappings resolve duplicate
	// historical clones; no origin URLs or credentials are written to the registry.
	Sources []SourceSpec
}

func safeID(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\:\x00\r\n")
}

func git(ctx context.Context, dir string, input string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.WaitDelay = 2 * time.Second
	// Errors never expose Git stderr, so do not capture sensitive diagnostics.
	cmd.Stderr = io.Discard
	// Ambient GIT_DIR/GIT_WORK_TREE must not redirect an owned operation.
	for _, e := range os.Environ() {
		key, _, _ := strings.Cut(e, "=")
		if strings.HasPrefix(key, "GIT_") || key == "GOWORK" {
			continue
		}
		cmd.Env = append(cmd.Env, e)
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GOWORK=off")
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		// Git stderr may contain credential-bearing remote URLs. Never relay it.
		return "", devcontract.Fail(sourceFailureExit, "git_failed", fmt.Sprintf("Git %s failed in %s", args[0], dir))
	}
	// NUL-delimited inventories may begin with whitespace in a filename.
	if args[0] == "cat-file" || len(out) > 0 && out[len(out)-1] == 0 {
		return string(out), nil
	}
	return strings.TrimSpace(string(out)), nil
}

func resolveCommit(ctx context.Context, common, ref string) (string, error) {
	if strings.TrimSpace(ref) == "" || strings.ContainsAny(ref, "\x00\r\n") {
		return "", devcontract.Fail(sourceUsageExit, "invalid_ref", "source ref must be nonempty single-line text")
	}
	return git(ctx, common, "", "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
}

func sourceWorktree(ctx context.Context, root, p, worktree string) (string, error) {
	if worktree == "" {
		bare, err := git(ctx, p, "", "rev-parse", "--is-bare-repository")
		if err != nil || bare != "false" {
			return "", err
		}
		worktree, err = git(ctx, p, "", "rev-parse", "--show-toplevel")
		if err != nil || worktree == "" {
			return "", err
		}
	} else if !filepath.IsAbs(worktree) {
		worktree = filepath.Join(root, worktree)
	}
	return devcontract.CanonicalPath(worktree)
}

func sourceFromSpec(ctx context.Context, root string, spec SourceSpec) (Source, error) {
	var s Source
	if err := ctx.Err(); err != nil {
		return s, err
	}
	if !safeID(spec.ID) {
		return s, devcontract.Fail(sourceUsageExit, "invalid_repository", "source ID is invalid")
	}
	p := spec.Path
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	p, err := devcontract.CanonicalPath(p)
	if err != nil {
		return s, err
	}
	common, err := git(ctx, p, "", "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return s, sourceFailure(ctx, spec.ID, p, spec.DefaultRef, "source identity", err)
	}
	common, err = devcontract.CanonicalPath(common)
	if err != nil {
		return s, err
	}
	worktree, err := sourceWorktree(ctx, root, p, spec.Worktree)
	if err != nil {
		return s, err
	}
	s = Source{ID: spec.ID, CommonDir: common, Worktree: worktree, DefaultRef: "", Directory: ""}
	if err = verifySource(ctx, s, spec.DefaultRef); err != nil {
		return s, err
	}
	ref := spec.DefaultRef
	if ref == "" {
		ref, err = git(ctx, s.checkout(), "", "symbolic-ref", "--short", "HEAD")
		if ctx.Err() != nil {
			return s, ctx.Err()
		}
		if err != nil {
			return s, sourceFailure(ctx, spec.ID, s.checkout(), "HEAD", "default branch", devcontract.Fail(sourceUsageExit, "missing_default_ref", "detached source requires an explicit default ref"))
		}
	}
	if _, err = s.resolve(ctx, ref, true); err != nil {
		return s, err
	}
	directory := spec.Directory
	if directory == "" {
		directory = spec.ID
	}
	if !safeID(directory) || directory == ".local" || directory == "workspace.json" {
		return s, devcontract.Fail(sourceUsageExit, "invalid_repository_path", "source directory must be a safe single directory name")
	}
	if err := ctx.Err(); err != nil {
		return s, err
	}
	return Source{ID: spec.ID, CommonDir: common, Worktree: worktree, DefaultRef: ref, Directory: directory}, nil
}

func originFingerprint(ctx context.Context, common string) string {
	origin, err := git(ctx, common, "", "config", "--get", "remote.origin.url")
	if err != nil || origin == "" {
		return ""
	}
	if u, e := url.Parse(origin); e == nil && u.Scheme == "file" {
		if u.Host != "" && u.Host != "localhost" {
			return ""
		}
		origin = filepath.FromSlash(u.Path)
		if !filepath.IsAbs(origin) {
			origin = filepath.Join(common, origin)
		}
		if canonical, e := devcontract.CanonicalPath(origin); e == nil {
			origin = canonical
		}
	} else if u, e := url.Parse(origin); e == nil && u.Host != "" {
		// HTTPS/SSH spellings of the same host/path are one source identity;
		// credentials, query strings and transport do not disambiguate clones.
		origin = strings.ToLower(u.Hostname()) + "/" + strings.TrimPrefix(u.Path, "/")
	} else if host, path, ok := strings.Cut(origin, ":"); ok && !strings.ContainsAny(host, "/\\") {
		if _, h, hasUser := strings.Cut(host, "@"); hasUser {
			host = h
		}
		origin = strings.ToLower(host) + "/" + strings.TrimPrefix(path, "/")
	} else {
		if !filepath.IsAbs(origin) {
			origin = filepath.Join(common, origin)
		}
		if canonical, e := devcontract.CanonicalPath(origin); e == nil {
			origin = canonical
		}
	}
	origin = strings.TrimSuffix(strings.TrimSuffix(origin, "/"), ".git")
	sum := sha256.Sum256([]byte(origin))
	return hex.EncodeToString(sum[:])
}

func validateSources(ctx context.Context, sources []Source) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ids, commons, origins, dirs := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, s := range sources {
		if ids[s.ID] || commons[s.CommonDir] || dirs[s.Directory] {
			return devcontract.Fail(sourceConflictExit, "duplicate_source", "repository ID, common directory or workspace directory has duplicate mappings")
		}
		origin := originFingerprint(ctx, s.CommonDir)
		if err := ctx.Err(); err != nil {
			return err
		}
		if origin != "" && origins[origin] {
			return devcontract.Fail(sourceConflictExit, "ambiguous_origin", "multiple registered repositories share an origin; register only the intended source")
		}
		ids[s.ID], commons[s.CommonDir], dirs[s.Directory] = true, true, true
		if origin != "" {
			origins[origin] = true
		}
	}
	if !ids[hostRepositoryID] {
		return devcontract.Fail(sourceUsageExit, "missing_host", "source registry requires omniview")
	}
	return ctx.Err()
}

func Init(ctx context.Context, opts InitOptions) (Registry, error) {
	var reg Registry
	root, err := devcontract.CanonicalPath(opts.Root)
	if err != nil {
		return reg, err
	}
	if opts.Root == "" {
		return reg, devcontract.Fail(sourceUsageExit, "missing_root", "repository root is required")
	}
	unlock, err := lockRoot(root)
	if err != nil {
		return reg, err
	}
	defer unlock()
	specs := opts.Sources
	if len(specs) == 0 {
		defaults := []SourceSpec{{ID: "omniview", Path: "omniview"}, {ID: "plugin-sdk", Path: "plugin-sdk"}, {ID: "kubernetes", Path: "omniview-plugin-kubernetes", Directory: "omniview-plugin-kubernetes"}, {ID: "ui", Path: "ui/.bare", Worktree: "ui/main"}}
		for _, spec := range defaults {
			if _, e := os.Stat(filepath.Join(root, spec.Path)); e == nil {
				specs = append(specs, spec)
			} else if !os.IsNotExist(e) {
				return reg, e
			}
		}
	}
	reg.SchemaVersion = 1
	for _, spec := range specs {
		s, e := sourceFromSpec(ctx, root, spec)
		if e != nil {
			return Registry{}, e
		}
		reg.Repositories = append(reg.Repositories, s)
	}
	if err = validateSources(ctx, reg.Repositories); err != nil {
		return Registry{}, err
	}
	path := filepath.Join(root, ".omniview-dev", "repositories.json")
	if data, e := os.ReadFile(path); e == nil {
		var old Registry
		if json.Unmarshal(data, &old) != nil {
			return Registry{}, devcontract.Fail(sourceConflictExit, "invalid_registry", "existing registry is invalid; repair it explicitly")
		}
		previous, _ := json.Marshal(old)
		next, _ := json.Marshal(reg)
		if string(previous) != string(next) {
			return Registry{}, devcontract.Fail(sourceConflictExit, "registry_exists", "registry already exists with different sources; existing mappings are retained")
		}
		return old, nil
	} else if !os.IsNotExist(e) {
		return Registry{}, e
	}
	return reg, atomicJSON(path, reg)
}

// LoadRegistry audits all sources before catalog writes and explicit inventory.
func LoadRegistry(ctx context.Context, root string) (Registry, error) {
	if err := ctx.Err(); err != nil {
		return Registry{}, err
	}
	root, err := registryRoot(root)
	if err != nil {
		return Registry{}, err
	}
	reg, err := readRegistry(ctx, root)
	if err != nil {
		return reg, err
	}
	for _, s := range reg.Repositories {
		if err = verifySource(ctx, s, s.DefaultRef); err != nil {
			return reg, err
		}
		if _, err = s.resolve(ctx, s.DefaultRef, false); err != nil {
			return reg, err
		}
	}
	return reg, validateSources(ctx, reg.Repositories)
}

func readRegistryFile(root string) ([]byte, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.ReadFile(".omniview-dev/repositories.json")
}

// readRegistry checks persistent identities without requiring every registered
// checkout to be online. Plans verify Git identity before selecting each source.
func readRegistry(ctx context.Context, root string) (Registry, error) {
	var reg Registry
	if err := ctx.Err(); err != nil {
		return reg, err
	}
	path := filepath.Join(root, ".omniview-dev", "repositories.json")
	if canonical, err := devcontract.CanonicalPath(path); err != nil || canonical != path {
		return reg, devcontract.Fail(sourceConflictExit, "invalid_registry", "registry cannot be redirected")
	}
	data, err := readRegistryFile(root)
	if os.IsNotExist(err) {
		return reg, devcontract.Fail(3, "missing_registry", "initialize the repository root first")
	}
	if err != nil {
		return reg, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&reg); err != nil || reg.SchemaVersion != 1 || decoder.Decode(new(any)) != io.EOF {
		return reg, devcontract.Fail(sourceUsageExit, "invalid_registry", "invalid repository registry")
	}
	return reg, validateRegistryMappings(ctx, reg.Repositories)
}

func validateRegistryMappings(ctx context.Context, sources []Source) error {
	ids, commons, dirs, trees := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, s := range sources {
		if !safeID(s.ID) || !safeID(s.Directory) || s.Directory == ".local" || s.Directory == "workspace.json" ||
			strings.TrimSpace(s.DefaultRef) == "" || strings.ContainsAny(s.DefaultRef, "\x00\r\n") {
			return devcontract.Fail(sourceUsageExit, "invalid_registry", "invalid source mapping")
		}
		if ids[s.ID] || commons[s.CommonDir] || dirs[s.Directory] {
			return devcontract.Fail(sourceConflictExit, "duplicate_source", "repository ID, common directory or workspace directory has duplicate mappings")
		}
		if s.Worktree != "" && trees[s.Worktree] {
			return devcontract.Fail(sourceConflictExit, "duplicate_source", "source checkout has duplicate mappings")
		}
		trees[s.Worktree] = true
		ids[s.ID], commons[s.CommonDir], dirs[s.Directory] = true, true, true
		if err := validateRegistryPaths(s); err != nil {
			return err
		}
	}
	if !ids[hostRepositoryID] {
		return devcontract.Fail(sourceUsageExit, "missing_host", "source registry requires omniview")
	}
	return ctx.Err()
}

func validateRegistryPaths(s Source) error {
	for _, path := range []string{s.CommonDir, s.Worktree} {
		if path == "" && s.CommonDir != "" {
			continue
		}
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return devcontract.Fail(sourceUsageExit, "invalid_registry", "registry paths must be absolute and clean")
		}
		// A denied traversal is not evidence of a redirect. Selected sources
		// and catalog audits must still pass verifySource before use.
		canonical, err := devcontract.CanonicalPath(path)
		if os.IsPermission(err) {
			continue
		}
		if err != nil || canonical != path {
			return devcontract.Fail(sourceConflictExit, "source_changed", "registered source path changed: "+s.ID)
		}
	}
	return nil
}
