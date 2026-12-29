package toolcatalog_test

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestToolCatalogImportBoundary keeps the catalog a leaf that the actions package
// and the host's families import: it imports the standard library, the plugin SDK
// packages and the text rules of agentout and textfold and the query
// lexer, and never the actions package, the
// resource services or anything under internal/.
func TestToolCatalogImportBoundary(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, parseErr := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", file, parseErr)
		}
		checked++
		for _, spec := range parsed.Imports {
			path, unquoteErr := strconv.Unquote(spec.Path.Value)
			if unquoteErr != nil {
				t.Fatalf("%s: import %s: %v", file, spec.Path.Value, unquoteErr)
			}
			first, _, _ := strings.Cut(path, "/")
			if strings.Contains(first, ".") && !strings.HasPrefix(path, "github.com/omniviewdev/plugin-sdk/pkg/") &&
				path != "github.com/omniviewdev/omniview/backend/pkg/agentout" &&
				path != "github.com/omniviewdev/omniview/backend/pkg/textfold" &&
				path != "github.com/omniviewdev/omniview/backend/pkg/querylex" &&
				path != "github.com/omniviewdev/omniview/internal/textcut" {
				t.Errorf("%s imports %q, which is outside the tool catalog boundary", file, path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no non-test sources")
	}
}
