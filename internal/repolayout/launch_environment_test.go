package repolayout

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A terminal's shell starts from the environment the host was LAUNCHED with, and fails closed when none was recorded
// (shellenv.ErrLaunchEnvironmentUnrecorded). So main records it before anything of the host can add to the process
// environment or start a shell: the first statement of main, and no init function ahead of it.

// environmentCalls are the calls of package os that change the process environment: what runs before main must not, or
// the environment main records is not the one the host was launched with. A read changes nothing.
var environmentCalls = map[string]bool{ //nolint:gochecknoglobals // Fixed names, read only.
	"Setenv": true, "Unsetenv": true, "Clearenv": true,
}

// touchesEnvironment says whether node changes the process environment through package os.
func touchesEnvironment(node ast.Node) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if selector, ok := n.(*ast.SelectorExpr); ok {
			if pkg, isIdent := selector.X.(*ast.Ident); isIdent && pkg.Name == "os" && environmentCalls[selector.Sel.Name] {
				found = true
			}
		}
		return !found
	})
	return found
}

// launchRecordedFirst checks the sources of package main (file name to text, every build tag): func main begins with
// shellenv.RememberLaunchEnvironment(), and nothing that runs before main (an init function, a package-level variable
// initializer) touches the process environment.
func launchRecordedFirst(sources map[string]string) error {
	var mainFunc *ast.FuncDecl
	for name, source := range sources {
		file, err := parser.ParseFile(token.NewFileSet(), name, source, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		found, err := scanBeforeMain(name, file)
		if err != nil {
			return err
		}
		if found != nil {
			mainFunc = found
		}
	}
	if mainFunc == nil || mainFunc.Body == nil || len(mainFunc.Body.List) == 0 {
		return errors.New("main has no body")
	}
	return firstStatementRecords(mainFunc)
}

// scanBeforeMain returns the func main of file, if it has one, and refuses what runs before main and changes the environment.
func scanBeforeMain(name string, file *ast.File) (*ast.FuncDecl, error) {
	var mainFunc *ast.FuncDecl
	for _, declaration := range file.Decls {
		switch declared := declaration.(type) {
		case *ast.FuncDecl:
			if declared.Recv != nil {
				continue
			}
			if declared.Name.Name == "init" && touchesEnvironment(declared) {
				return nil, fmt.Errorf("%s: an init function changes the environment before main records the launch environment", name)
			}
			if declared.Name.Name == "main" {
				mainFunc = declared
			}
		case *ast.GenDecl:
			if declared.Tok == token.VAR && touchesEnvironment(declared) {
				return nil, fmt.Errorf("%s: a package variable initializer changes the environment before main records the launch environment", name)
			}
		}
	}
	return mainFunc, nil
}

// firstStatementRecords says whether the body of main begins with shellenv.RememberLaunchEnvironment().
func firstStatementRecords(mainFunc *ast.FuncDecl) error {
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
	var files []string
	// The host's packages that were once files of package main are held to the same rule as the root.
	for _, directory := range []string{".", "backend/host", "backend/pkg/credentials", "backend/pkg/opener", "backend/pkg/quit", "backend/pkg/signalshost", "backend/pkg/update", "backend/window", "internal/instance", "internal/ownservers", "internal/telemetry", "internal/telemetry/reportwindow", "backend/pkg/plugin", "backend/pkg/checks/desktop", "internal/wkperf"} {
		found, err := filepath.Glob(filepath.Join(repositoryRoot(), directory, "*.go"))
		require.NoError(t, err)
		require.NotEmpty(t, found, directory)
		files = append(files, found...)
	}
	sources := map[string]string{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, readErr := os.ReadFile(name)
		require.NoError(t, readErr)
		relative, relErr := filepath.Rel(repositoryRoot(), name)
		require.NoError(t, relErr)
		sources[filepath.ToSlash(relative)] = string(source)
	}
	require.Contains(t, sources, "main.go")
	require.Contains(t, sources, "backend/host/host.go")
	require.NoError(t, launchRecordedFirst(sources))

	// Controls, the other half: each faulty copy turns the check red.
	const record = "shellenv.RememberLaunchEnvironment()"
	one := func(body string) map[string]string { return map[string]string{"main.go": body} }
	for name, faulty := range map[string]map[string]string{
		"recorded after another call": one("package main\nfunc main() {\n\tupdater.HandleHelperMode()\n\t" + record + "\n}\n"),
		"never recorded":              one("package main\nfunc main() {\n\tupdater.HandleHelperMode()\n}\n"),
		"recorded in a goroutine":     one("package main\nfunc main() {\n\tgo " + record + "\n}\n"),
		"another package's call":      one("package main\nfunc main() {\n\tother.RememberLaunchEnvironment()\n}\n"),
		"an init in main.go":          one("package main\nfunc init() { os.Setenv(\"A\", \"b\") }\nfunc main() {\n\t" + record + "\n}\n"),
		"an init in another file": {
			"main.go":  "package main\nfunc main() {\n\t" + record + "\n}\n",
			"other.go": "package main\nfunc init() { os.Unsetenv(\"WAILS_MCP_TOKEN\") }\n",
		},
		"a variable initializer in another file": {
			"main.go":  "package main\nfunc main() {\n\t" + record + "\n}\n",
			"other.go": "package main\nvar token = os.Setenv(\"A\", \"b\")\n",
		},
	} {
		require.Error(t, launchRecordedFirst(faulty), name)
	}
	require.NoError(t, launchRecordedFirst(map[string]string{
		"main.go":  "package main\nfunc main() {\n\t" + record + "\n\tother()\n}\n",
		"other.go": "package main\nfunc init() { _ = os.Environ() }\n",
	}), "an init that only reads the environment is allowed")
}
