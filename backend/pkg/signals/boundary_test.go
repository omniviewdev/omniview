package signals_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	backend = "github.com/omniviewdev/omniview/backend/pkg/"
	sdkPkg  = "github.com/omniviewdev/plugin-sdk/pkg/"
)

// hubAllowed is what the hub imports beyond the standard library: the frame and the resource types of the SDK, the rules of access, the caller, the span helper and
// OpenTelemetry's API. It is a list of what is allowed, so a package that is added to the hub is one that this test is changed for.
func hubAllowed() []string {
	return []string{
		sdkPkg + "signals",
		sdkPkg + "resource/v2",
		backend + "access",
		backend + "invocation",
		backend + "telemetryutil",
		"go.opentelemetry.io/otel",
		"go.opentelemetry.io/otel/attribute",
		"go.opentelemetry.io/otel/trace",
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
		if !contains(allowed, path) {
			outside = append(outside, path)
		}
	}
	return outside
}

func contains(list []string, path string) bool {
	for _, each := range list {
		if each == path {
			return true
		}
	}
	return false
}

func checkDirectory(t *testing.T, dir string, allowed []string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	require.NoError(t, err)
	checked := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		checked++
		content, readErr := os.ReadFile(file)
		require.NoError(t, readErr)
		require.Empty(t, outsideTheBoundary(t, file, content, allowed), "%s imports a package outside the boundary", file)
	}
	require.NotZero(t, checked, "no sources in %s", dir)
}

// The hub reads a connection through the rules of access and nothing else of the host, so a headless caller can use it as a window does: it imports no window (Wails), no
// plugin, no host service of the internal tree, and not the graph's hub.
func TestTheHubImportsOnlyWhatItIsAllowedTo(t *testing.T) {
	checkDirectory(t, ".", hubAllowed())
}

func TestTheTestDoubleImportsOnlyWhatItIsAllowedTo(t *testing.T) {
	checkDirectory(t, "hubtest", hubtestAllowed())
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
}
