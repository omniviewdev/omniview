package extmanifest

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// schemaFile is the path of the one data file the tables are generated from, as the tests of this package read it.
const schemaFile = "../../../../packages/omniviewdev-runtime/src/ui/extensions/extensions.v2.schema.json"

// schemaNode is a node of the schema, as much of JSON Schema as the tables can hold.
type schemaNode struct {
	Ref                  string                 `json:"$ref"`
	Description          string                 `json:"description"`
	Type                 json.RawMessage        `json:"type"`
	Const                *float64               `json:"const"`
	MaxLength            int                    `json:"maxLength"`
	MaxItems             int                    `json:"maxItems"`
	MaxProperties        int                    `json:"maxProperties"`
	PropertyNames        *schemaNode            `json:"propertyNames"`
	Items                *schemaNode            `json:"items"`
	Required             []string               `json:"required"`
	Properties           map[string]*schemaNode `json:"properties"`
	AdditionalProperties json.RawMessage        `json:"additionalProperties"`
}

type schemaDocument struct {
	Schema  string `json:"$schema"`
	Title   string `json:"title"`
	Grammar struct {
		MaxBytes   int `json:"maxBytes"`
		MaxDepth   int `json:"maxDepth"`
		MaxItems   int `json:"maxItems"`
		MaxMembers int `json:"maxMembers"`
	} `json:"x-grammar"`
	Definitions map[string]*schemaNode `json:"$defs"`
	schemaNode
}

// shapeOf is the shape the decoder must hold a value of this node to.
func (d *schemaDocument) shapeOf(t *testing.T, node *schemaNode) *shape {
	t.Helper()
	if node.Ref != "" {
		name := strings.TrimPrefix(node.Ref, "#/$defs/")
		require.Contains(t, d.Definitions, name)
		return d.shapeOf(t, d.Definitions[name])
	}
	switch string(node.Type) {
	case `"object"`:
		if string(node.AdditionalProperties) == "false" {
			members := make(map[string]*shape, len(node.Properties))
			for name, member := range node.Properties {
				members[name] = d.shapeOf(t, member)
			}
			return objectShape(members)
		}
		var values schemaNode
		require.NoError(t, json.Unmarshal(node.AdditionalProperties, &values))
		return mapShape(node.MaxProperties, node.PropertyNames.MaxLength, d.shapeOf(t, &values))
	case `"array"`:
		return listShape(node.MaxItems, d.shapeOf(t, node.Items))
	case `"string"`:
		return stringShape(kindString, node.MaxLength)
	case `["string", "number"]`:
		return stringShape(kindScalar, node.MaxLength)
	case `"number"`:
		if node.Const != nil {
			return constantShape(*node.Const)
		}
		return plainShape(kindNumber)
	case `"boolean"`:
		return plainShape(kindBoolean)
	default:
		require.Empty(t, node.Type, "a type the tables do not hold")
		return plainShape(kindAny)
	}
}

// The schema is the one source of the shape: manifest_gen.go is written from it by scripts/gen-extension-manifest.mjs. A bound or a member changed in one and not
// in the other fails here, on a change that touches only Go.
func TestTheGeneratedTableIsTheSchema(t *testing.T) {
	data, err := os.ReadFile(schemaFile)
	require.NoError(t, err)
	var document schemaDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	require.NoError(t, decoder.Decode(&document))

	require.Equal(t, [4]int{MaxBytes, MaxDepth, MaxItems, MaxMembers}, [4]int{document.Grammar.MaxBytes, document.Grammar.MaxDepth, document.Grammar.MaxItems, document.Grammar.MaxMembers})
	require.Equal(t, document.shapeOf(t, &document.schemaNode), manifestShape)
}
