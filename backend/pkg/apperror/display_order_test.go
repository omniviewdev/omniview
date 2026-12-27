package apperror

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Cleaning joins lines and drops what is not seen, and redaction reads lines: in either order alone a credential stays. The
// three steps are [RedactedDisplayText], and this test holds that no function of the host takes two of them itself.
func TestNoCallerCleansAndRedactsForItself(t *testing.T) {
	// The function itself, and the gate that refuses a text rather than changing it.
	allowed := map[string]bool{"RedactedDisplayText": true, "PublicText": true}
	root := filepath.Join("..", "..", "..")
	var parsed int
	var found []string
	require.NoError(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		parsed++
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if ok && !allowed[function.Name.Name] && cleansAndRedacts(function) {
				found = append(found, path+": "+function.Name.Name)
			}
		}
		return nil
	}))
	require.Positive(t, parsed)
	require.Empty(t, found, "use apperror.RedactedDisplayText, and cut what it answers")
}

// cleansAndRedacts says whether function calls CleanDisplayText and a redactor.
func cleansAndRedacts(function *ast.FuncDecl) bool {
	var cleans, redacts bool
	ast.Inspect(function, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch called := call.Fun.(type) {
		case *ast.Ident:
			cleans = cleans || called.Name == "CleanDisplayText"
		case *ast.SelectorExpr:
			cleans = cleans || called.Sel.Name == "CleanDisplayText"
			from, named := called.X.(*ast.Ident)
			redacts = redacts || named && (from.Name == "agentout" || from.Name == "devdiag") && strings.HasPrefix(called.Sel.Name, "Redact")
		}
		return true
	})
	return cleans && redacts
}
