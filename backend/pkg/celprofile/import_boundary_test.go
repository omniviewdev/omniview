package celprofile_test

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestCelprofileImportBoundary keeps the profile the one home of every
// predicate profile: celprofile imports only the standard library, cel-go and
// the SDK's resourcev2 package. A catalog, a schema, a query request or a host
// service reaching in here would make every later profile depend on it too.
func TestCelprofileImportBoundary(t *testing.T) {
	const sdk = "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no sources: %v", err)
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
			if !strings.Contains(strings.SplitN(path, "/", 2)[0], ".") {
				continue // standard library
			}
			if path != sdk && !strings.HasPrefix(path, "cel.dev/cel-go/") {
				t.Errorf("%s imports %q, which is outside the celprofile boundary", file, path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no non-test sources")
	}
}
