package checks_test

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestChecksImportBoundary keeps the engine free of a window, a plugin manager
// and the host's services, so that another process can run it with other
// adapters. checks imports the standard library, cel-go, the plugin SDK packages
// that hold the data it runs (the resource values, the check contract, the
// severity scale and the action schema), the schema catalog with its CEL types,
// and the CEL profile. It does not import the query package, the derived engine,
// the graph hub, the invocation package or anything under internal/.
func TestChecksImportBoundary(t *testing.T) {
	const (
		sdk  = "github.com/omniviewdev/plugin-sdk/pkg/"
		host = "github.com/omniviewdev/omniview/backend/pkg/"
	)
	allowed := map[string]bool{
		sdk + "resource/v2":               true,
		sdk + "check":                     true,
		sdk + "severity":                  true,
		sdk + "action":                    true,
		host + "resourcecatalog":          true,
		host + "resourcecatalog/celtypes": true,
		sdk + "celprofile":                true,
	}
	checked := 0
	for file, imports := range sourceImports(t) {
		checked++
		for _, path := range imports {
			if !allowed[path] && !strings.HasPrefix(path, "cel.dev/cel-go/") {
				t.Errorf("%s imports %q, which is outside the checks boundary", file, path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no non-test sources")
	}
}

// sourceImports returns the imports of every non-test source of the package that
// are not of the standard library, by file.
func sourceImports(t *testing.T) map[string][]string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no sources: %v", err)
	}
	imports := make(map[string][]string)
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, parseErr := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", file, parseErr)
		}
		imports[file] = nil
		for _, spec := range parsed.Imports {
			path, unquoteErr := strconv.Unquote(spec.Path.Value)
			if unquoteErr != nil {
				t.Fatalf("%s: import %s: %v", file, spec.Path.Value, unquoteErr)
			}
			if strings.Contains(strings.SplitN(path, "/", 2)[0], ".") {
				imports[file] = append(imports[file], path)
			}
		}
	}
	return imports
}
