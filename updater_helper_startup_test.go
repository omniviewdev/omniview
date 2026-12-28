package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUpdaterHelperRunsBeforeProfileResolution(t *testing.T) {
	if os.Getenv("OMNIVIEW_TEST_UPDATER_HELPER") == "1" {
		main()
		return
	}

	ready := filepath.Join(t.TempDir(), "helper-status")
	cmd := exec.Command(os.Args[0], "-test.run=^TestUpdaterHelperRunsBeforeProfileResolution$")
	cmd.Env = append(os.Environ(),
		"OMNIVIEW_TEST_UPDATER_HELPER=1",
		"OMNIVIEW_CHANNEL=invalid-channel",
		"WAILS_UPDATER_HELPER=1",
		"WAILS_UPDATER_HELPER_TARGET=",
		"WAILS_UPDATER_HELPER_NEW=",
		"WAILS_UPDATER_HELPER_READY="+ready,
	)
	output, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 {
		t.Fatalf("helper exit = %v, output = %s", err, output)
	}
	status, err := os.ReadFile(ready)
	if err != nil || !strings.Contains(string(status), "missing helper target") {
		t.Fatalf("helper status = %q, error = %v", status, err)
	}
}

// A service that nothing was wired into refuses every restart, so no update would ever be restarted into.
func TestMainWiresTheUpdateService(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	require.NoError(t, err)
	var wired []string
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Recv != nil || function.Name.Name != "main" {
			continue
		}
		for _, statement := range function.Body.List {
			expression, isExpression := statement.(*ast.ExprStmt)
			if !isExpression {
				continue
			}
			if call, isCall := expression.X.(*ast.CallExpr); isCall && types.ExprString(call.Fun) == "update.Wire" {
				wired = append(wired, types.ExprString(call.Args[0]))
			}
		}
	}
	require.Equal(t, []string{"updateService"}, wired, "main must call update.Wire once, on the service it registers")
}
