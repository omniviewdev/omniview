// Package hostmodtest supplies real offline Go module graphs for tooling tests.
package hostmodtest

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"golang.org/x/mod/sumdb/dirhash"
)

const WailsModule = "github.com/wailsapp/wails/v3"
const WailsVersion = "v3.1.0"

// Root supplies a checksum-trusted stock module through a private file proxy.
// The fixture module is intentionally tiny, with one package a host can import
// so that `go mod tidy` keeps the requirement; cmd/go still performs real module
// graph selection, downloads and checksum verification.
func Root(t testing.TB, root string) (requirement, sums string) {
	t.Helper()
	proxy := t.TempDir()
	proxyPath := filepath.ToSlash(proxy)
	if !strings.HasPrefix(proxyPath, "/") {
		proxyPath = "/" + proxyPath
	}
	t.Setenv("GOPROXY", (&url.URL{Scheme: "file", Path: proxyPath}).String())
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GONOSUMDB", "*")
	t.Setenv("GONOPROXY", "none")
	cache, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.Lstat(cache)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOMODCACHE", cache)
	t.Cleanup(func() {
		current, err := os.Lstat(cache)
		if err != nil || !os.SameFile(original, current) {
			t.Errorf("private module cache identity changed before cleanup: %v", err)
			return
		}
		if err := writableCacheDirectories(cache); err != nil {
			t.Errorf("private module cache cleanup: %v", err)
		}
	})
	sum, modSum := ModuleFiles(t, proxy, WailsModule, WailsVersion, map[string]string{
		goModFile:                        "module " + WailsModule + "\n\ngo 1.20\n",
		"pkg/application/application.go": "package application\n",
	})
	requirement = "require " + WailsModule + " " + WailsVersion + "\n"
	sums = fmt.Sprintf("%s %s %s\n%s %s/go.mod %s\n", WailsModule, WailsVersion, sum, WailsModule, WailsVersion, modSum)
	Write(t, filepath.Join(root, "go.mod"), "module github.com/omniviewdev/omniview\n\ngo 1.20\n"+requirement)
	Write(t, filepath.Join(root, "go.sum"), sums)
	return requirement, sums
}

// Module publishes a real module archive and returns cmd/go-compatible hashes.
func Module(t testing.TB, proxy, module, version, mod string) (sum, modSum string) {
	t.Helper()
	return ModuleFiles(t, proxy, module, version, map[string]string{goModFile: mod})
}

// goModFile is the name of the module file in a module archive.
const goModFile = "go.mod"

// ModuleFiles publishes a real module archive of the given files, a go.mod among them, and returns cmd/go-compatible hashes.
func ModuleFiles(t testing.TB, proxy, module, version string, files map[string]string) (string, string) {
	t.Helper()
	mod, ok := files[goModFile]
	if !ok {
		t.Fatal("a module needs a go.mod")
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for _, name := range names {
		entry, err := writer.Create(module + "@" + version + "/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(entry, files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(proxy, filepath.FromSlash(module), "@v", version)
	Write(t, base+".mod", mod)
	Write(t, base+".info", fmt.Sprintf("{\"Version\":%q,\"Time\":\"2026-10-22T00:00:00Z\"}\n", version))
	Write(t, base+".zip", archive.String())
	sum, err := dirhash.HashZip(base+".zip", dirhash.Hash1)
	if err != nil {
		t.Fatal(err)
	}
	modSum, err := dirhash.Hash1([]string{goModFile}, func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewBufferString(mod)), nil })
	if err != nil {
		t.Fatal(err)
	}
	return sum, modSum
}
func Write(t testing.TB, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

// Only restore owner directory permissions inside this fixture's captured
// private cache. Module files and symlinks (including their targets) are untouched.
func writableCacheDirectories(path string) error {
	before, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if before.Mode()&os.ModeSymlink != 0 || !before.IsDir() {
		return nil
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if canonical != path {
		return fmt.Errorf("private cache directory is redirected: %s", path)
	}
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	opened, err := directory.Stat()
	if err != nil {
		return err
	}
	if !opened.IsDir() || !os.SameFile(before, opened) {
		return fmt.Errorf("private cache directory changed while opening: %s", path)
	}
	if opened.Mode().Perm()&0700 != 0700 {
		if err := directory.Chmod(opened.Mode().Perm() | 0700); err != nil {
			return err
		}
	}
	entries, err := directory.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			if err := writableCacheDirectories(filepath.Join(path, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
