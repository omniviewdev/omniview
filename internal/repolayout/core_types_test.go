package repolayout

import (
	"go/ast"
	"path/filepath"
	"testing"
)

// Each of these types is nearly its whole package (row S3 of docs/codebase/violations.md). Their methods and fields may only get fewer;
// they are being split into modules.
func TestCoreTypesDoNotGrow(t *testing.T) {
	for _, core := range []struct {
		dir, name       string
		methods, fields int
	}{
		// One of each for the creates that are followed (createRuns): the entry RunCreate, which the hub calls, and the module itself.
		{dir: "backend/pkg/plugin/resource", name: "controller", methods: 439, fields: 56},
		{dir: "backend/pkg/plugin", name: "pluginManager", methods: 523, fields: 83},
	} {
		methods, fields := readPackage(t, filepath.Join("..", "..", core.dir)).sizeOf(core.name)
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
