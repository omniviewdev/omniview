package repolayout

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each of these types is nearly its whole package (row S3 of docs/codebase/violations.md). Their methods and fields may only get fewer;
// taking them apart is a project of its own.
func TestCoreTypesDoNotGrow(t *testing.T) {
	for _, core := range []struct {
		dir, name       string
		methods, fields int
	}{
		{dir: "backend/pkg/plugin/resource", name: "controller", methods: 642, fields: 84},
		{dir: "backend/pkg/plugin", name: "pluginManager", methods: 523, fields: 83},
	} {
		methods, fields := sizeOfType(t, filepath.Join("..", "..", core.dir), core.name)
		// Nothing found is a test that no longer looks at the type, not a type that shrank.
		if methods == 0 || fields == 0 {
			t.Errorf("%s in %s: found %d methods and %d fields. Was it renamed, moved or declared another way? Point "+
				"internal/repolayout/core_types_test.go at the type; never lower a number to 0.", core.name, core.dir, methods, fields)
			continue
		}
		for _, size := range []struct {
			what       string
			have, want int
		}{{"methods", methods, core.methods}, {"fields", fields, core.fields}} {
			switch {
			case size.have > size.want:
				t.Errorf("%s in %s has %d %s, %d are allowed. Do not add to it: give the new state a type of its own, with its methods, and "+
					"hold it as a field of the type that uses it. A method that needs no state is a plain function (row S3 of docs/codebase/violations.md). A pull request that must add one raises "+
					"the number in internal/repolayout/core_types_test.go and says why in its description.",
					core.name, core.dir, size.have, size.what, size.want)
			case size.have < size.want:
				t.Errorf("%s in %s has %d %s, fewer than %d: lower the number in internal/repolayout/core_types_test.go to %d.",
					core.name, core.dir, size.have, size.what, size.want, size.have)
			}
		}
	}
}

// sizeOfType counts the method and field names that the non-test files of dir declare for the struct type name, under every build tag and
// system. A name that two files declare for two builds counts once. Not seen: a method declared on an alias of the type, and what an
// embedded type brings with it.
func sizeOfType(t *testing.T, dir, name string) (int, int) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	methods, fields := map[string]bool{}, map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, entry.Name()), nil, parser.SkipObjectResolution)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		for _, decl := range file.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Recv != nil && typeName(decl.Recv.List[0].Type) == name {
					methods[decl.Name.Name] = true
				}
			case *ast.GenDecl:
				addFields(fields, decl, name)
			}
		}
	}
	return len(methods), len(fields)
}

// addFields adds the field names of the struct type name, where decl declares it.
func addFields(fields map[string]bool, decl *ast.GenDecl, name string) {
	for _, spec := range decl.Specs {
		declared, isType := spec.(*ast.TypeSpec)
		if !isType || declared.Name.Name != name {
			continue
		}
		structure, isStruct := declared.Type.(*ast.StructType)
		if !isStruct {
			continue
		}
		for _, field := range structure.Fields.List {
			if len(field.Names) == 0 {
				fields[typeName(field.Type)] = true
			}
			for _, fieldName := range field.Names {
				fields[fieldName.Name] = true
			}
		}
	}
}

// typeName is the name of a receiver or an embedded field, without its pointer, parentheses, type arguments and package.
func typeName(expr ast.Expr) string {
	switch expr := expr.(type) {
	case *ast.StarExpr:
		return typeName(expr.X)
	case *ast.ParenExpr:
		return typeName(expr.X)
	case *ast.IndexExpr:
		return typeName(expr.X)
	case *ast.IndexListExpr:
		return typeName(expr.X)
	case *ast.Ident:
		return expr.Name
	case *ast.SelectorExpr:
		return expr.Sel.Name
	}
	return ""
}
