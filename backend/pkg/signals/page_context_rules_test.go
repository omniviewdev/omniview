package signals_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const backend = "github.com/omniviewdev/omniview/backend/pkg/"

// A request's rules take the place of the hub's policy, so that only what has gated what it reads may set them: the reader of
// signals for page context, and the logs tools of the relay, whose authority admits each call for its one connection.
func TestOnlyGatedReadersSetRulesOfTheirOwn(t *testing.T) {
	const root = "../../.."
	var setters []string
	err := filepath.WalkDir(root, func(file string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name := entry.Name()
		if entry.IsDir() {
			if file != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "worktrees") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || filepath.Dir(file) == filepath.Join(root, "backend/pkg/signals") {
			return nil
		}
		source, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if strings.Contains(string(source), strconv.Quote(backend+"signals")) && setsRules(t, file, source) {
			setters = append(setters, strings.TrimPrefix(filepath.ToSlash(file), root+"/"))
		}
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, []string{"backend/pkg/signals/contextsource/source.go", "internal/mcprelay/signal_logs.go"}, setters)
}

// setsRules says whether source gives a request of the hub rules of its own, in a literal or by assignment.
func setsRules(t *testing.T, name string, source []byte) bool {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), name, source, 0)
	require.NoError(t, err)
	sets := false
	ast.Inspect(file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			sets = sets || slices.ContainsFunc(node.Lhs, isRulesMember)
		case *ast.CompositeLit:
			if typ, ok := node.Type.(*ast.SelectorExpr); ok && strings.HasSuffix(typ.Sel.Name, "Request") {
				sets = sets || slices.ContainsFunc(node.Elts, isRulesElement)
			}
		}
		return true
	})
	return sets
}

func isRulesMember(expr ast.Expr) bool {
	selector, ok := expr.(*ast.SelectorExpr)
	return ok && selector.Sel.Name == "Rules"
}

func isRulesElement(expr ast.Expr) bool {
	member, ok := expr.(*ast.KeyValueExpr)
	if !ok {
		return false
	}
	key, ok := member.Key.(*ast.Ident)
	return ok && key.Name == "Rules"
}
