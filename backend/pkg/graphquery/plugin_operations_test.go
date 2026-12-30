package graphquery

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// operationsOfTheHub reads the operations out of the source that declares them, so that one added without a line in the tables below is seen by the test whether or not anybody told it.
func operationsOfTheHub(t *testing.T) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "validate.go", nil, 0)
	require.NoError(t, err)
	var operations []string
	for _, decl := range file.Decls {
		block, isDecl := decl.(*ast.GenDecl)
		if !isDecl || block.Tok != token.CONST {
			continue
		}
		for _, spec := range block.Specs {
			value, isValue := spec.(*ast.ValueSpec)
			if !isValue || len(value.Values) != len(value.Names) {
				continue
			}
			for i, name := range value.Names {
				literal, isLiteral := value.Values[i].(*ast.BasicLit)
				if isLiteral && strings.HasPrefix(name.Name, "Operation") && literal.Kind == token.STRING {
					text, unquoteErr := strconv.Unquote(literal.Value)
					require.NoError(t, unquoteErr)
					operations = append(operations, text)
				}
			}
		}
	}
	require.NotEmpty(t, operations)
	return operations
}

// The operations that the host admits for the backend of a plugin at its boundary (access.PluginOperations) are the operations that the hub admits for that kind of caller (admitsOperation): the two tables
// are one list, and an operation the hub names that neither lists is refused by both, so that the linked read, the count of dependents and the statement are refused twice.
func TestThePluginOperationsOfTheBoundaryAreTheOnesTheHubAdmitsForAPlugin(t *testing.T) {
	plugin := invocation.ForPlugin("p1").Principal()
	admitted := access.PluginOperations()
	for _, operation := range operationsOfTheHub(t) {
		hub := (&call{operation: operation, principal: plugin}).admitsOperation()
		boundary := slices.Contains(admitted, operation)
		assert.Equal(t, hub, boundary, "%s: the hub and the boundary say one thing of a plugin's backend", operation)
		if operation == OperationLinked || operation == OperationDependents || operation == OperationStatement {
			assert.False(t, hub, "%s: a plugin's backend is told no link, no count of dependents and no statement", operation)
		}
	}
	for _, operation := range admitted {
		assert.Contains(t, operationsOfTheHub(t), operation, "the boundary admits an operation the hub does not name")
	}
}
