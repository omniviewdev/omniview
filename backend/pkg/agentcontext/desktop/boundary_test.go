package desktop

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

// The window service reaches the store and the window realm. It reaches no view, no plugin and nothing of the relay,
// so that it cannot answer a window anything of another.
func TestThePackageUsesOnlyAllowedDirectImports(t *testing.T) {
	const backend = "github.com/omniviewdev/omniview/backend/pkg/"
	allowed := []string{
		"github.com/wailsapp/wails/v3/pkg/application",
		"github.com/omniviewdev/plugin-sdk/pkg/resource/v2",
		backend + "agentcontext", backend + "apperror", backend + "invocation",
	}
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	checked := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, parseErr := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		require.NoError(t, parseErr)
		for _, spec := range parsed.Imports {
			path, unquoteErr := strconv.Unquote(spec.Path.Value)
			require.NoError(t, unquoteErr)
			if strings.Contains(strings.SplitN(path, "/", 2)[0], ".") {
				require.True(t, slices.Contains(allowed, path), "%s imports %s", file, path)
			}
		}
		checked++
	}
	require.NotZero(t, checked)
}
