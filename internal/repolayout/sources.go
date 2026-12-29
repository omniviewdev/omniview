package repolayout

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// fewestHostSources is far below the number of Go files of the host: a walk that found fewer looked somewhere else.
const fewestHostSources = 100

// HostSources calls visit for every non-test Go file of the host module at root, with its path from root with slashes.
// Nested modules, vendored code and test data are not part of the host. It fails a test whose walk did not find the
// sources, so that a rule about what is absent cannot pass on the wrong directory.
func HostSources(t testing.TB, root string, visit func(path string, source []byte)) {
	t.Helper()
	scanned, sawMain := 0, false
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return hostDirectory(root, path, entry)
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		source, err := os.ReadFile(path) //nolint:gosec // reads the sources of this checkout
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		scanned++
		sawMain = sawMain || relative == "main.go"
		visit(relative, source)
		return nil
	})
	require.NoError(t, err)
	require.Greater(t, scanned, fewestHostSources, "the scan must cover the host sources")
	require.True(t, sawMain, "the scan must start at the root of the module")
}

// hostDirectory decides whether the walk descends into a directory.
func hostDirectory(root, path string, entry fs.DirEntry) error {
	if path == root {
		return nil
	}
	switch entry.Name() {
	case ".git", "node_modules", "dist", "testdata", "vendor":
		return fs.SkipDir
	}
	if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
		return fs.SkipDir // a nested module is not part of the host
	}
	return nil
}

// ParseSource parses one Go file that a rule reads.
func ParseSource(t testing.TB, path string, source []byte) *ast.File {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, source, parser.SkipObjectResolution)
	require.NoError(t, err, path)
	return file
}

// IsNewServiceCall matches application.NewService and application.NewServiceWithOptions.
func IsNewServiceCall(call *ast.CallExpr) bool {
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := selector.X.(*ast.Ident)
	return ok && pkg.Name == "application" &&
		(selector.Sel.Name == "NewService" || selector.Sel.Name == "NewServiceWithOptions")
}
