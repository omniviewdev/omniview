package access_test

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestImports holds the package to the imports of the decision. access is the one place the graph decides what a caller
// may read, and the services that read through it import it: it imports the standard library, the invocation package, the
// graph history seam and the plugin SDK's resource and ident packages, and nothing of the host's services (Wails, the plugin host,
// the MCP relay, the actions) that would turn the dependency around. Its test double imports access and the same three.
func TestImports(t *testing.T) {
	const (
		backend  = "github.com/omniviewdev/omniview/backend/pkg/"
		sdk      = "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
		sdkIdent = "github.com/omniviewdev/plugin-sdk/pkg/ident"
	)
	packages := map[string]map[string]bool{
		".": {backend + "invocation": true, backend + "graphhistory": true, sdk: true, sdkIdent: true},
		"accesstest": {
			backend + "access": true, backend + "invocation": true, backend + "graphhistory": true,
		},
	}
	for dir, allowed := range packages {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		require.NoError(t, err)
		checked := 0
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			checked++
			parsed, parseErr := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			require.NoError(t, parseErr)
			for _, spec := range parsed.Imports {
				path, unquoteErr := strconv.Unquote(spec.Path.Value)
				require.NoError(t, unquoteErr)
				if !strings.Contains(strings.SplitN(path, "/", 2)[0], ".") {
					continue // The standard library.
				}
				require.True(t, allowed[path], "%s imports %q, which is outside the boundary of the package", file, path)
			}
		}
		require.NotZero(t, checked, "no sources in %s", dir)
	}
}
