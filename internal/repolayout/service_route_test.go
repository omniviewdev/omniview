package repolayout

import (
	"go/ast"
	"testing"

	"github.com/stretchr/testify/require"
)

// Wails mounts a registered service that implements http.Handler at
// ServiceOptions.Route, outside /wails/runtime where the gateway filters. The
// host must never set a Route.
func TestHostSetsNoServiceRoute(t *testing.T) {
	var found []string
	HostSources(t, repositoryRoot(), func(path string, source []byte) {
		ast.Inspect(ParseSource(t, path, source), func(node ast.Node) bool {
			if route := serviceRoute(node); route != "" {
				found = append(found, path+": "+route)
			}
			return true
		})
	})
	require.Empty(t, found, "the audit gateway does not filter service routes")
}

// serviceRoute says how the node gives a service a route, or is empty.
func serviceRoute(node ast.Node) string {
	switch n := node.(type) {
	case *ast.CallExpr:
		if selector, ok := n.Fun.(*ast.SelectorExpr); ok && selector.Sel.Name == "NewServiceWithOptions" {
			return "NewServiceWithOptions"
		}
	case *ast.CompositeLit:
		if isServiceOptionsType(n.Type) && setsKey(n, "Route") {
			return "ServiceOptions.Route"
		}
	}
	return ""
}

// setsKey says whether the composite literal gives the field of that name.
func setsKey(literal *ast.CompositeLit, name string) bool {
	for _, element := range literal.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			if key, isIdent := pair.Key.(*ast.Ident); isIdent && key.Name == name {
				return true
			}
		}
	}
	return false
}

// isServiceOptionsType matches application.ServiceOptions.
func isServiceOptionsType(expr ast.Expr) bool {
	selector, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := selector.X.(*ast.Ident)
	return ok && pkg.Name == "application" && selector.Sel.Name == "ServiceOptions"
}
