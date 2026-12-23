package problems

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The registry has no window and knows no source: another process can run it. It imports the standard library, the
// severity scale and resource values of the SDK, and the collation of golang.org/x/text.
func TestImportBoundary(t *testing.T) {
	allowed := map[string]bool{
		"github.com/omniviewdev/plugin-sdk/pkg/severity":       true,
		"github.com/omniviewdev/plugin-sdk/pkg/resource/v2":    true,
		"github.com/omniviewdev/plugin-sdk/pkg/ident":          true,
		"golang.org/x/text/collate":                            true,
		"golang.org/x/text/language":                           true,
		"github.com/omniviewdev/omniview/backend/pkg/textfold": true,
	}
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no sources: %v", err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, parseErr := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", file, parseErr)
		}
		for _, spec := range parsed.Imports {
			path, unquoteErr := strconv.Unquote(spec.Path.Value)
			if unquoteErr != nil {
				t.Fatalf("%s: %v", file, unquoteErr)
			}
			if strings.Contains(strings.SplitN(path, "/", 2)[0], ".") && !allowed[path] {
				t.Errorf("%s imports %q, which is outside the boundary", file, path)
			}
		}
	}
}
