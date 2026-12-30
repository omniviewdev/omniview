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
			calls = append(calls, argumentsOf(call))
		}
	})
	return calls
}

// inspectAlways visits what every start of the composition runs: the statements of Run, and of the functions of this package
// that those call, leaving out what stands in a branch, a loop, a func literal, a go or a defer statement. A function
// that is called is read up to the first statement that can return from it.
func inspectAlways(t testing.TB, visit func(ast.Node)) {
	t.Helper()
	functions := map[string]*ast.FuncDecl{}
	for _, file := range hostFiles(t) {
		for _, declaration := range file.Decls {
			if function, ok := declaration.(*ast.FuncDecl); ok && function.Recv == nil {
				functions[function.Name.Name] = function
			}
		}
	}
	require.Contains(t, functions, "Run", "the composition function")
	walk := alwaysWalk{functions: functions, read: map[string]bool{}, visit: visit}
	walk.function("Run")
}

type alwaysWalk struct {
	functions map[string]*ast.FuncDecl
	read      map[string]bool
	visit     func(ast.Node)
}

func (w alwaysWalk) function(name string) {
	function := w.functions[name]
	if function == nil || w.read[name] {
		return
	}
	w.read[name] = true
	for _, statement := range function.Body.List {
		w.statement(statement)
		// Run returns early only where the process is a helper and composes nothing.
		if name != "Run" && canReturn(statement) {
			return
		}
	}
}

func (w alwaysWalk) statement(statement ast.Stmt) {
	switch s := statement.(type) {
	case *ast.BlockStmt:
		for _, inner := range s.List {
			w.statement(inner)
		}
	case *ast.IfStmt:
		if s.Init != nil {
			w.statement(s.Init)
		}
		w.expressions(s.Cond)
	case *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt, *ast.GoStmt, *ast.DeferStmt, *ast.LabeledStmt:
	default:
		w.expressions(s)
	}
}

func (w alwaysWalk) expressions(root ast.Node) {
	ast.Inspect(root, func(node ast.Node) bool {
		if _, literal := node.(*ast.FuncLit); literal || node == nil {
			return false
		}
		w.visit(node)
		if call, ok := node.(*ast.CallExpr); ok {
			if called, plain := call.Fun.(*ast.Ident); plain {
				w.function(called.Name)
			}
		}
		return true
	})
}

// canReturn says whether the statement can leave the function it stands in.
func canReturn(statement ast.Stmt) bool {
	found := false
	ast.Inspect(statement, func(node ast.Node) bool {
		if _, literal := node.(*ast.FuncLit); literal {
			return false
		}
		if _, returns := node.(*ast.ReturnStmt); returns {
			found = true
		}
		return !found
	})
	return found
}

// alwaysCalls are hostCalls of a function that every start must make: a call that a start can pass by fails.
func alwaysCalls(t testing.TB, function string) [][]string {
	t.Helper()
	var always [][]string
	inspectAlways(t, func(node ast.Node) {
		if call, ok := node.(*ast.CallExpr); ok && types.ExprString(call.Fun) == function {
			always = append(always, argumentsOf(call))
		}
	})
	all := hostCalls(t, function)
	require.ElementsMatch(t, all, always, "%s is called where a start can pass it by", function)
	return all
}

func argumentsOf(call *ast.CallExpr) []string {
	arguments := make([]string, len(call.Args))
	for i, argument := range call.Args {
		arguments[i] = types.ExprString(argument)
	}
	return arguments
}
