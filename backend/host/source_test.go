package host

import (
	"go/ast"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/repolayout"
)

// The composition is one function that only a running app executes, so what it hands to whom is checked in its source:
// every file of this package that is not a test, wherever in it a thing is written.

// hostFiles are those files, by name.
func hostFiles(t testing.TB) map[string]*ast.File {
	t.Helper()
	names, err := filepath.Glob("*.go")
	require.NoError(t, err)
	files := map[string]*ast.File{}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, readErr := os.ReadFile(name)
		require.NoError(t, readErr)
		files[name] = repolayout.ParseSource(t, name, source)
	}
	require.NotEmpty(t, files, "the composition has source files")
	return files
}

// inspectHost visits every node of the composition.
func inspectHost(t testing.TB, visit func(ast.Node)) {
	t.Helper()
	for _, file := range hostFiles(t) {
		ast.Inspect(file, func(node ast.Node) bool {
			if node != nil {
				visit(node)
			}
			return true
		})
	}
}

// hostCalls are the arguments of each call of function that the composition writes, as source text.
func hostCalls(t testing.TB, function string) [][]string {
	t.Helper()
	var calls [][]string
	inspectHost(t, func(node ast.Node) {
		if call, ok := node.(*ast.CallExpr); ok && types.ExprString(call.Fun) == function {
			arguments := make([]string, len(call.Args))
			for i, argument := range call.Args {
				arguments[i] = types.ExprString(argument)
			}
			calls = append(calls, arguments)
		}
	})
	return calls
}
