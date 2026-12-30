// Package sdktest builds hermetic Go module worlds for tests of published-SDK
// handling: a scratch module cache and a file:// module proxy that serve real
// plugin SDK releases. The releases are derived from the SDK this repository
// itself is pinned to, so no test needs the network or a particular
// developer-machine cache, and no test touches the shared module cache.
package sdktest

import (
	stdzip "archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/mod/module"
	"golang.org/x/mod/sumdb/dirhash"
	"golang.org/x/mod/zip"

	"github.com/omniviewdev/omniview/internal/devsdk"
)

// Release is one served module version and the checksums go.sum records for it.
type Release struct {
	Module    string
	Version   string
	ModuleSum string
	GoModSum  string
}

// Published returns the release as a published SDK tuple.
func (r Release) Published() devsdk.Published {
	return devsdk.Published{Module: r.Module, Version: r.Version, ModuleSum: r.ModuleSum, GoModSum: r.GoModSum}
}

// World is a scratch module cache plus a file:// module proxy.
type World struct {
	t        testing.TB
	Root     string
	Proxy    string
	ModCache string

	mu       sync.Mutex
	commands [][]string
}

// TempDir returns a private directory a Go command may write into. Unlike
// t.TempDir it is removed robustly: the Go command extracts module caches
// read-only, and a late writer (a flushing Go telemetry or cache writer) can
// create an entry while the removal scans, which makes a plain RemoveAll end in
// ENOTEMPTY on the top directory. Cleanup fixes permissions if needed and
// retries the removal for a bounded time; only a directory that survives every
// retry fails the test. It is registered at creation, so it runs after the
// cleanups registered later (LIFO) that still need the files.
func TempDir(t testing.TB) string {
	t.Helper()
	directory, err := os.MkdirTemp("", "sdktest-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		deadline := time.Now().Add(3 * time.Second)
		for {
			err := os.RemoveAll(directory)
			if err == nil {
				return
			}
			if errors.Is(err, fs.ErrPermission) {
				makeWritable(directory)
				if err = os.RemoveAll(directory); err == nil {
					return
				}
			}
			if time.Now().After(deadline) {
				t.Errorf("sdktest.TempDir cleanup: %v", err)
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
	return directory
}

// Home returns a TempDir to use as a Go user's HOME, with Go telemetry turned
// off for it so no telemetry writer touches the directory, in both user-config
// locations (Linux: <home>/.config, macOS: <home>/Library/Application Support).
// Callers still point HOME and USERPROFILE at it, and should also set
// XDG_CONFIG_HOME=<home>/.config and XDG_CACHE_HOME=<home>/.cache so Go's
// configuration and cache never leave the scratch directory.
func Home(t testing.TB) string {
	t.Helper()
	home := TempDir(t)
	for _, directory := range []string{
		filepath.Join(home, ".config", "go", "telemetry"),
		filepath.Join(home, "Library", "Application Support", "go", "telemetry"),
	} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "mode"), []byte("off 2024-01-01\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// New creates an empty world. Its root is a TempDir, so the read-only module
// cache the Go command extracts is made writable and removed when the test ends.
func New(t testing.TB) *World {
	t.Helper()
	root, err := filepath.EvalSymlinks(TempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	world := &World{t: t, Root: root, Proxy: filepath.Join(root, "proxy"), ModCache: filepath.Join(root, "modcache")}
	for _, directory := range []string{world.Proxy, world.ModCache} {
		if err = os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return world
}

func makeWritable(root string) {
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if entry != nil && entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if entry != nil && entry.IsDir() && err != nil {
			_ = os.Chmod(path, 0o700)
			return nil //nolint:nilerr // the directory is made writable, so the walk goes on
		}
		if err == nil {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
}

// Environment is the environment of every Go command run inside the world:
// the scratch cache and proxy, no checksum database, no private-module patterns
// and no Go environment file. GOFLAGS carries -modcacherw like the e2e harness.
func (w *World) Environment() []string {
	return []string{
		"GOENV=off", "GOMODCACHE=" + w.ModCache, "GOPROXY=file://" + w.Proxy, "GOSUMDB=off",
		"GOPRIVATE=", "GONOPROXY=", "GONOSUMDB=", "GOINSECURE=", "GOFLAGS=-modcacherw",
		"GOTOOLCHAIN=local", "GOWORK=off", "GOCACHE=" + BuildCache(),
	}
}

// Commands returns every Go command the world's runner has been asked to run.
func (w *World) Commands() [][]string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([][]string(nil), w.commands...)
}

// Runner returns a devsdk.Runner that runs go under the world's environment,
// appended after the ambient one like a production owned runner, and records
// every command. A failed command's error carries its combined output.
func (w *World) Runner() devsdk.Runner {
	return func(ctx context.Context, directory string, environment []string, args ...string) ([]byte, error) {
		w.mu.Lock()
		w.commands = append(w.commands, append([]string(nil), args...))
		w.mu.Unlock()
		cmd := exec.CommandContext(ctx, "go", args...)
		cmd.Dir = directory
		cmd.Env = append(append(os.Environ(), w.Environment()...), environment...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("go %s: %w\n%s%s", strings.Join(args, " "), err, stdout.String(), stderr.String())
		}
		return stdout.Bytes(), nil
	}
}

type fixtureCache struct {
	goTool  string
	ambient []string
	paths   func() goPaths
	mu      sync.Mutex
	pins    map[string]pin
	zips    map[module.Version]proxyRelease
}

type goPaths struct {
	Modules string `json:"GOMODCACHE"`
	Build   string `json:"GOCACHE"`
}

// The go command and the environment as they were before any test replaced HOME, PATH or GOMODCACHE. Loading the package runs
// nothing: a test starts its own binary again as a helper process with a scratch HOME, and a Go command there writes its
// telemetry below that HOME, also after the helper and the test are over. Never cache a world's files, mutated SDKs or the
// outcome of verification.
var fixtures = newFixtureCache() //nolint:gochecknoglobals // Immutable release inputs shared across worlds in one test binary.

func newFixtureCache() *fixtureCache {
	goTool, err := exec.LookPath("go")
	if err != nil {
		goTool = "go"
	}
	ambient := os.Environ()
	return &fixtureCache{
		goTool: goTool, ambient: ambient, mu: sync.Mutex{},
		paths: sync.OnceValue(func() goPaths {
			var paths goPaths
			cmd := exec.CommandContext(context.Background(), goTool, "env", "-json", "GOMODCACHE", "GOCACHE")
			cmd.Env = ambient
			if output, runErr := cmd.Output(); runErr == nil {
				_ = json.Unmarshal(output, &paths)
			}
			return paths
		}),
		pins: make(map[string]pin), zips: make(map[module.Version]proxyRelease),
	}
}

// BuildCache returns the content-addressed Go build cache shared by child
// compilers. Module downloads and extracted sources stay private to each world.
func BuildCache() string { return fixtures.paths().Build }

type pin struct {
	Dir     string `json:"Dir"`
	Version string `json:"Version"`
}

// PinnedSDK returns the extracted directory of the plugin SDK release this
// repository is pinned to, from the ambient module cache.
func PinnedSDK(t testing.TB) string { return pinnedModule(t, devsdk.Module).Dir }

// pinnedModule resolves a module of this repository's build list.
func pinnedModule(t testing.TB, path string) pin {
	t.Helper()
	fixtures.mu.Lock()
	defer fixtures.mu.Unlock()
	if cached, ok := fixtures.pins[path]; ok {
		return cached
	}
	_, source, _, _ := runtime.Caller(0)
	repository := filepath.Join(filepath.Dir(source), "..", "..", "..")
	cmd := exec.CommandContext(t.Context(), fixtures.goTool, "list", "-mod=readonly", "-m", "-json", path) //nolint:gosec // The go command found when the package loaded, and a module path that a test names.
	cmd.Dir = repository
	cmd.Env = append(slices.Clone(fixtures.ambient), "GOWORK=off", "GOFLAGS=", "GOMODCACHE="+fixtures.paths().Modules)
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("cannot resolve %s in the controller's module graph: %v", path, err)
	}
	var listed pin
	if err = json.Unmarshal(output, &listed); err != nil || listed.Dir == "" {
		t.Fatalf("the controller's module cache has no extracted %s: %v", path, err)
	}
	fixtures.pins[path] = listed
	return listed
}

// PublishSDK serves the plugin SDK at version, built from the pinned SDK tree.
// mutate, when given, edits a scratch copy of the tree first, which is how tests
// make releases that lack the isolation capability.
func (w *World) PublishSDK(version string, mutate func(tree string)) Release {
	w.t.Helper()
	source := PinnedSDK(w.t)
	if mutate == nil {
		return w.publishPin(devsdk.Module, version, source)
	}
	tree := filepath.Join(w.Root, "tree-"+strings.ReplaceAll(version, "/", "_"))
	copyTree(w.t, source, tree)
	mutate(tree)
	return w.publishTree(devsdk.Module, version, tree)
}

// PublishRequiring serves a tiny module whose go.mod requires the given
// releases: a dependency that makes the module graph select another SDK version
// than its consumer requires directly. The module declares go 1.16, whose
// unpruned module graph is loaded in full. The last element of path must be a
// valid package name.
func (w *World) PublishRequiring(path, version string, requires ...Release) Release {
	w.t.Helper()
	tree := filepath.Join(w.Root, "tree-"+strings.NewReplacer("/", "_", ".", "_").Replace(path)+"-"+version)
	var goMod strings.Builder
	fmt.Fprintf(&goMod, "module %s\n\ngo 1.16\n\nrequire (\n", path)
	for _, release := range requires {
		fmt.Fprintf(&goMod, "\t%s %s\n", release.Module, release.Version)
	}
	goMod.WriteString(")\n")
	w.Write(tree, "go.mod", goMod.String())
	w.Write(tree, "doc.go", "package "+filepath.Base(path)+"\n")
	return w.publishTree(path, version, tree)
}

// PublishPinned serves a module of this repository's build list at its pinned
// version, for the dependencies of a consumer that imports real SDK packages.
func (w *World) PublishPinned(path string) Release {
	w.t.Helper()
	listed := pinnedModule(w.t, path)
	return w.publishPin(path, listed.Version, listed.Dir)
}

// Only immutable pinned inputs qualify. Cache the actual proxy bytes, never a
// verifier result or a file that another world could modify.
type proxyRelease struct {
	release Release
	archive []byte
	goMod   []byte
}

func (w *World) publishPin(path, version, tree string) Release {
	w.t.Helper()
	key := module.Version{Path: path, Version: version}
	fixtures.mu.Lock()
	defer fixtures.mu.Unlock()
	directory := w.proxyDirectory(path)
	archive := filepath.Join(directory, version+".zip")
	if cached, ok := fixtures.zips[key]; ok {
		if err := os.WriteFile(archive, cached.archive, 0o600); err != nil {
			w.t.Fatal(err)
		}
		w.writeMetadata(directory, version, cached.goMod)
		return cached.release
	}
	// Synthetic tags of the same pinned tree differ only in their entry
	// prefixes. Reuse the compressed entries, not the version-specific sum.
	var release Release
	for previous, cached := range fixtures.zips {
		if previous.Path == path {
			if err := retagArchive(archive, key, cached); err != nil {
				w.t.Fatal(err)
			}
			release = w.publishMetadata(key, directory, cached.goMod)
			break
		}
	}
	if release.Module == "" {
		release = w.publishTree(path, version, tree)
	}
	data, err := os.ReadFile(archive)
	if err != nil {
		w.t.Fatal(err)
	}
	goMod, err := os.ReadFile(filepath.Join(directory, version+".mod"))
	if err != nil {
		w.t.Fatal(err)
	}
	fixtures.zips[key] = proxyRelease{release: release, archive: data, goMod: goMod}
	return release
}

func retagArchive(archive string, key module.Version, source proxyRelease) error {
	if err := module.Check(key.Path, key.Version); err != nil {
		return err
	}
	reader, err := stdzip.NewReader(bytes.NewReader(source.archive), int64(len(source.archive)))
	if err != nil {
		return err
	}
	file, err := os.Create(archive)
	if err != nil {
		return err
	}
	writer := stdzip.NewWriter(file)
	oldPrefix := key.Path + "@" + source.release.Version + "/"
	newPrefix := key.Path + "@" + key.Version + "/"
	for _, entry := range reader.File {
		entry.Name = newPrefix + strings.TrimPrefix(entry.Name, oldPrefix)
		if err = writer.Copy(entry); err != nil {
			break
		}
	}
	return errors.Join(err, writer.Close(), file.Close())
}

func (w *World) proxyDirectory(path string) string {
	w.t.Helper()
	directory := filepath.Join(w.Proxy, filepath.FromSlash(path), "@v")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		w.t.Fatal(err)
	}
	return directory
}

func (w *World) publishTree(path, version, tree string) Release {
	w.t.Helper()
	directory := w.proxyDirectory(path)
	archive := filepath.Join(directory, version+".zip")
	file, err := os.Create(archive)
	if err != nil {
		w.t.Fatal(err)
	}
	createErr := zip.CreateFromDir(file, module.Version{Path: path, Version: version}, tree)
	if err = errors.Join(createErr, file.Close()); err != nil {
		w.t.Fatalf("cannot zip %s@%s: %v", path, version, err)
	}
	goMod, err := os.ReadFile(filepath.Join(tree, "go.mod"))
	if err != nil {
		w.t.Fatal(err)
	}
	return w.publishMetadata(module.Version{Path: path, Version: version}, directory, goMod)
}

func (w *World) publishMetadata(key module.Version, directory string, goMod []byte) Release {
	w.t.Helper()
	moduleSum, err := dirhash.HashZip(filepath.Join(directory, key.Version+".zip"), dirhash.Hash1)
	if err != nil {
		w.t.Fatal(err)
	}
	w.writeMetadata(directory, key.Version, goMod)
	return Release{Module: key.Path, Version: key.Version, ModuleSum: moduleSum, GoModSum: goModSum(w.t, goMod)}
}

func (w *World) writeMetadata(directory, version string, goMod []byte) {
	w.t.Helper()
	root, err := os.OpenRoot(directory)
	if err != nil {
		w.t.Fatal(err)
	}
	defer root.Close()
	const privateFile = 0o600
	for name, data := range map[string][]byte{
		version + ".mod":  goMod,
		version + ".info": []byte(fmt.Sprintf("{\"Version\":%q,\"Time\":\"2026-11-08T00:00:00Z\"}\n", version)),
	} {
		if err = root.WriteFile(name, data, privateFile); err != nil {
			w.t.Fatal(err)
		}
	}
	versions, err := root.ReadFile("list")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		w.t.Fatal(err)
	}
	if err = root.WriteFile("list", append(versions, version+"\n"...), privateFile); err != nil {
		w.t.Fatal(err)
	}
}

func goModSum(t testing.TB, goMod []byte) string {
	t.Helper()
	sum, err := dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(goMod)), nil })
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

// Consumer writes a tiny consumer module that imports a dependency-light real
// SDK package, requiring the given releases, with a go.sum that records exactly
// their checksums. It returns the module root.
func (w *World) Consumer(name string, releases ...Release) string {
	w.t.Helper()
	directory := filepath.Join(w.Root, name)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		w.t.Fatal(err)
	}
	var goMod, goSum strings.Builder
	goMod.WriteString("module example.com/" + name + "\n\ngo 1.27.0\n\nrequire (\n")
	for _, release := range releases {
		fmt.Fprintf(&goMod, "\t%s %s\n", release.Module, release.Version)
		fmt.Fprintf(&goSum, "%s %s %s\n%s %s/go.mod %s\n", release.Module, release.Version, release.ModuleSum, release.Module, release.Version, release.GoModSum)
	}
	goMod.WriteString(")\n")
	w.Write(directory, "go.mod", goMod.String())
	w.Write(directory, "go.sum", goSum.String())
	w.Write(directory, "main.go", "package main\n\nimport (\n\t\"fmt\"\n\n\t\"github.com/omniviewdev/plugin-sdk/pkg/profilecontract\"\n)\n\nfunc main() { fmt.Println(profilecontract.CanonicalPath(\"/\")) }\n")
	return directory
}

// Policy is the production release policy extended with the world's served SDK
// releases as reviewed rows: the compiled-in floor and the production rules, with
// the synthetic releases a test publishes known to it. The floor release a world
// serves is the real pinned release, so it needs no row (passing it is allowed);
// every other served SDK version does. Releases of other modules are ignored. A
// release whose version is already reviewed with other checksums is a test bug:
// the controller's rows cannot be overridden, so Policy fails the test.
func (w *World) Policy(releases ...Release) devsdk.Policy {
	w.t.Helper()
	reviewed := devsdk.ReviewedReleases()
	known := make(map[string]devsdk.Published, len(reviewed))
	for _, row := range reviewed {
		known[row.Version] = row
	}
	for _, release := range releases {
		if release.Module != devsdk.Module {
			continue
		}
		published := release.Published()
		if row, ok := known[published.Version]; ok {
			if row != published {
				w.t.Fatalf("release %s differs from the controller's reviewed row of that version; a world cannot override it", published.Version)
			}
			continue
		}
		known[published.Version] = published
		reviewed = append(reviewed, published)
	}
	return devsdk.NewReleasePolicy(devsdk.FloorVersion, reviewed...)
}

// Write writes one file below directory.
func (w *World) Write(directory, name, content string) {
	w.t.Helper()
	path := filepath.Join(directory, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

// Extracted returns where the world's module cache extracts a module version.
func (w *World) Extracted(release Release) string {
	return filepath.Join(w.ModCache, filepath.FromSlash(release.Module)+"@"+release.Version)
}

// Download extracts the release into the world's module cache the way a real
// download would, so tests can tamper with the extracted bytes.
func (w *World) Download(consumer string, release Release) {
	w.t.Helper()
	cmd := exec.Command("go", "mod", "download", "-modfile="+filepath.Join(w.Root, "download.mod"), release.Module+"@"+release.Version)
	data, err := os.ReadFile(filepath.Join(consumer, "go.mod"))
	if err != nil {
		w.t.Fatal(err)
	}
	sum, _ := os.ReadFile(filepath.Join(consumer, "go.sum"))
	if err = errors.Join(os.WriteFile(filepath.Join(w.Root, "download.mod"), data, 0o600), os.WriteFile(filepath.Join(w.Root, "download.sum"), sum, 0o600)); err != nil {
		w.t.Fatal(err)
	}
	cmd.Dir = consumer
	cmd.Env = append(os.Environ(), w.Environment()...)
	if output, runErr := cmd.CombinedOutput(); runErr != nil {
		w.t.Fatalf("cannot download %s@%s into the scratch cache: %v\n%s", release.Module, release.Version, runErr, output)
	}
}

func copyTree(t testing.TB, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	if err != nil {
		t.Fatalf("cannot copy %s: %v", from, err)
	}
}
