package main

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// A terminal's shell starts from the environment the host was LAUNCHED with, and fails closed when none was recorded
// (shellenv.ErrLaunchEnvironmentUnrecorded). So main records it before anything of the host can add to the process
// environment or start a shell: the first statement of main, and no init function ahead of it.

// launchRecordedFirst says whether source's func main begins with shellenv.RememberLaunchEnvironment() and the package
// has no init function (an init runs before main).
func launchRecordedFirst(source string) error {
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", source, parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	var mainFunc *ast.FuncDecl
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Recv != nil {
			continue
		}
		switch function.Name.Name {
		case "init":
			return errors.New("an init function runs before main records the launch environment")
		case "main":
			mainFunc = function
		}
	}
	if mainFunc == nil || mainFunc.Body == nil || len(mainFunc.Body.List) == 0 {
		return errors.New("main has no body")
	}
	statement, ok := mainFunc.Body.List[0].(*ast.ExprStmt)
	if !ok {
		return errors.New("the first statement of main is not a call")
	}
	call, ok := statement.X.(*ast.CallExpr)
	if !ok {
		return errors.New("the first statement of main is not a call")
	}
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return errors.New("the first statement of main is not shellenv.RememberLaunchEnvironment()")
	}
	pkg, ok := selector.X.(*ast.Ident)
	if !ok || pkg.Name != "shellenv" || selector.Sel.Name != "RememberLaunchEnvironment" || len(call.Args) != 0 {
		return errors.New("the first statement of main is not shellenv.RememberLaunchEnvironment()")
	}
	return nil
}

func TestMainRecordsTheLaunchEnvironmentBeforeAnythingCanStartAShell(t *testing.T) {
	source, err := os.ReadFile("main.go")
	require.NoError(t, err)
	require.NoError(t, launchRecordedFirst(string(source)))

	// Controls, the other half: each faulty copy turns the check red.
	const record = "shellenv.RememberLaunchEnvironment()"
	for name, faulty := range map[string]string{
		"recorded after another call": "package main\nfunc main() {\n\tupdater.HandleHelperMode()\n\t" + record + "\n}\n",
		"never recorded":              "package main\nfunc main() {\n\tupdater.HandleHelperMode()\n}\n",
		"recorded in a goroutine":     "package main\nfunc main() {\n\tgo " + record + "\n}\n",
		"another package's call":      "package main\nfunc main() {\n\tother.RememberLaunchEnvironment()\n}\n",
		"an init runs first":          "package main\nfunc init() { os.Setenv(\"A\", \"b\") }\nfunc main() {\n\t" + record + "\n}\n",
	} {
		require.Error(t, launchRecordedFirst(faulty), name)
	}
	require.NoError(t, launchRecordedFirst("package main\nfunc main() {\n\t"+record+"\n\tother()\n}\n"))
}
