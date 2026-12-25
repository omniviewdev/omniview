package agentcontext

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const backend = "github.com/omniviewdev/omniview/backend/pkg/"

// allowedImports lists the direct imports beyond the standard library. The record and the store reach no Wails
// package, no internal package and no plugin: what they need of the host, the host gives through a port.
func allowedImports() []string {
	return []string{
		"github.com/omniviewdev/plugin-sdk/pkg/resource/v2",
		// Only for ident.HostPlugin, the source that the envelope of the resource names.
		"github.com/omniviewdev/plugin-sdk/pkg/ident",
		// The one scale of how severe a finding is.
		"github.com/omniviewdev/plugin-sdk/pkg/severity",
		backend + "agentout",
		// The principal of a call and the identity of a window.
		backend + "invocation",
	}
}

// outsideTheBoundary returns the imports of source that are neither the standard library nor allowed.
func outsideTheBoundary(t *testing.T, name string, source any) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), name, source, parser.ImportsOnly)
	require.NoError(t, err)
	var outside []string
	for _, spec := range file.Imports {
		path, unquoteErr := strconv.Unquote(spec.Path.Value)
		require.NoError(t, unquoteErr)
		if strings.Contains(strings.SplitN(path, "/", 2)[0], ".") && !slices.Contains(allowedImports(), path) {
			outside = append(outside, path)
		}
	}
	return outside
}

func TestThePackageUsesOnlyAllowedDirectImports(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	checked := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		checked++
		require.Empty(t, outsideTheBoundary(t, file, nil), file)
	}
	require.NotZero(t, checked)
}

func TestTheBoundaryFailsOnWhatItForbids(t *testing.T) {
	for _, path := range []string{
		"github.com/wailsapp/wails/v3/pkg/application",
		"github.com/omniviewdev/omniview/internal/mcprelay",
		backend + "plugin",
		backend + "plugin/resource",
	} {
		source := "package x\n\nimport _ " + strconv.Quote(path) + "\n"
		require.Equal(t, []string{path}, outsideTheBoundary(t, "x.go", source), path)
	}
}
