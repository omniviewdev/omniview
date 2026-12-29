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

const (
	backend = "github.com/omniviewdev/omniview/backend/pkg/"
	sdkPkg  = "github.com/omniviewdev/plugin-sdk/pkg/"
)

// hubAllowed lists direct imports beyond the standard library. The gRPC code and status packages carry the hub's error classes.
func hubAllowed() []string {
	return []string{
		sdkPkg + "signals",
		sdkPkg + "resource/v2",
		// Only for credential.Origin: the hub compares a destination with a slot's pins by the SDK's own canonical spelling before it asks a person.
		sdkPkg + "credential",
		// Only for recipe.ReservedInput: the hub refuses a person's value that a filled recipe would read as one of its own words.
		sdkPkg + "signals/promql/recipe",
		// Only for CheckPins: the SDK runs it in the plugin's process, so the hub runs it again before it lets a sign-in be sent.
		sdkPkg + "signals/plugin",
		backend + "access",
		backend + "invocation",
		backend + "telemetryutil",
		"github.com/omniviewdev/omniview/internal/textcut",
		"go.opentelemetry.io/otel",
		"go.opentelemetry.io/otel/attribute",
		"go.opentelemetry.io/otel/trace",
		"google.golang.org/grpc/codes",
		"google.golang.org/grpc/status",
	}
}

// hubtestAllowed is what the test double imports: the same, and the fake host of access and the graph history's environment type that it names.
func hubtestAllowed() []string {
	return []string{
		sdkPkg + "signals",
		sdkPkg + "resource/v2",
		backend + "access",
		backend + "access/accesstest",
		backend + "graphhistory",
	}
}

// desktopAllowed is what the window service imports: the hub and its frames, the identity of a window, the strict decoder of a request and the host's error. It reaches the resource
// controller and the plugins only through the ports the host gives it, so it imports no Wails package and no plugin.
func desktopAllowed() []string {
	return []string{
		sdkPkg + "signals",
		sdkPkg + "resource/v2",
		backend + "access",
		backend + "apperror",
		backend + "invocation",
		backend + "signals",
		backend + "transportjson",
	}
}

// contextSourceAllowed is what the reader of signals for page context imports: the hub and its frames, the port that it
// implements, and the identity of a caller, of a connection and of the resource whose reads it keeps.
func contextSourceAllowed() []string {
	return []string{
		sdkPkg + "signals",
		sdkPkg + "resource/v2",
		sdkPkg + "severity",
		backend + "access",
		backend + "agentcontext",
		backend + "invocation",
		backend + "signals",
	}
}

// outsideTheBoundary returns the imports of source that are neither the standard library nor in allowed.
func outsideTheBoundary(t *testing.T, name string, source any, allowed []string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), name, source, parser.ImportsOnly)
	require.NoError(t, err)
	var outside []string
	for _, spec := range file.Imports {
		path, unquoteErr := strconv.Unquote(spec.Path.Value)
		require.NoError(t, unquoteErr)
		if !strings.Contains(strings.SplitN(path, "/", 2)[0], ".") {
			continue // The standard library.
		}
		if !slices.Contains(allowed, path) {
			outside = append(outside, path)
		}
	}
	return outside
}

func outsideDirectory(t *testing.T, dir string) []string {
	t.Helper()
	hub, doubles, desktop := hubAllowed(), hubtestAllowed(), desktopAllowed()
	checked := 0
	var outside []string
	err := filepath.WalkDir(dir, func(file string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return nil
		}
		checked++
		allowed := hub
		switch filepath.Dir(file) {
		case filepath.Join(dir, "hubtest"):
			allowed = doubles
		case filepath.Join(dir, "desktop"):
			allowed = desktop
		case filepath.Join(dir, "contextsource"):
			allowed = contextSourceAllowed()
		}
		if imports := outsideTheBoundary(t, file, nil, allowed); len(imports) != 0 {
			t.Logf("%s imports %q outside the boundary", file, imports)
			outside = append(outside, imports...)
		}
		return nil
	})
	require.NoError(t, err)
	require.NotZero(t, checked, "no sources in %s", dir)
	return outside
}

// This checks direct imports in every package here, not the transitive graph. The host's invocation package includes Wails
// for window principals. Both invocation and telemetryutil use apperror, which uses internal/devdiag for diagnostics.
// Access needs graphhistory for its observation rules. None of those paths permits a direct import by the hub.
func TestHubAndSubpackagesUseOnlyAllowedDirectImports(t *testing.T) {
	require.Empty(t, outsideDirectory(t, "."))
}

func TestBoundaryFindsForbiddenImportsInNewSubpackages(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "query", "reader")
	require.NoError(t, os.MkdirAll(nested, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "hub.go"), []byte("package signals\n"), 0o600))
	source := "package reader\nimport _ " + strconv.Quote(backend+"plugin") + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(nested, "reader.go"), []byte(source), 0o600))

	require.Equal(t, []string{backend + "plugin"}, outsideDirectory(t, root))
}

// The check is a list of what is allowed, so each of the imports below, which the plan names, fails it.
func TestTheBoundaryFailsOnWhatItForbids(t *testing.T) {
	for _, path := range []string{
		"github.com/wailsapp/wails/v3/pkg/application",
		backend + "plugin",
		backend + "plugin/exec",
		"github.com/omniviewdev/omniview/internal/telemetry",
		backend + "graphquery",
		backend + "graphhistory",
		backend + "plugin/telemetryutil",
	} {
		source := "package x\n\nimport _ " + strconv.Quote(path) + "\n"
		require.Equal(t, []string{path}, outsideTheBoundary(t, "x.go", source, hubAllowed()), path)
	}
	allowed := "package x\n\nimport (\n\t_ \"fmt\"\n\t_ " + strconv.Quote(backend+"access") + "\n)\n"
	require.Empty(t, outsideTheBoundary(t, "x.go", allowed, hubAllowed()))
	for _, path := range []string{
		"github.com/wailsapp/wails/v3/pkg/application",
		backend + "plugin/resource",
		backend + "plugin/signalsprovider",
		"github.com/omniviewdev/omniview/internal/telemetry",
	} {
		source := "package x\n\nimport _ " + strconv.Quote(path) + "\n"
		require.Equal(t, []string{path}, outsideTheBoundary(t, "x.go", source, desktopAllowed()), path)
	}
}

// A request's rules take the place of the hub's policy, so that only the reader of signals for page context, which has
// gated what it reads, may set them.
func TestOnlyPageContextSetsItsOwnRules(t *testing.T) {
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
			setters = append(setters, filepath.ToSlash(strings.TrimPrefix(file, root+"/")))
		}
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, []string{"backend/pkg/signals/contextsource/source.go"}, setters)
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
