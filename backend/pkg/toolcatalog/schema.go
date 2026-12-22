package toolcatalog

import (
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// CleanSchema cleans, in place, what a plugin wrote to describe each node of a schema that [ObjectSchema] projected. The
// names of the properties and their values are what a caller sends back, and stay.
func CleanSchema(node any) {
	switch node := node.(type) {
	case map[string]any:
		for key, child := range node {
			if text, ok := child.(string); ok && key == "description" {
				node[key] = agentout.Clean(text, agentout.DescriptionBytes)
				continue
			}
			CleanSchema(child)
		}
	case []any:
		for _, child := range node {
			CleanSchema(child)
		}
	}
}

// ShowableSchema says whether every name and value that a caller sends back, as the input that a schema declares, can be
// shown as it is (see [agentout.ShownAsIs]). One that has a name or a value that cannot is not offered: nothing of it is
// rewritten.
func ShowableSchema(schema *sdkaction.Schema) bool {
	return schema == nil || showableObject(schema.Properties, schema.Required)
}

func unshowableIdentifier(id string) bool { return !agentout.ShownAsIs(id, agentout.IdentifierBytes) }

func showableObject(properties map[string]sdkaction.SchemaProperty, required []string) bool {
	for name := range properties {
		property := properties[name]
		if unshowableIdentifier(name) || !showableProperty(&property) {
			return false
		}
	}
	return !slices.ContainsFunc(required, unshowableIdentifier)
}

func showableProperty(property *sdkaction.SchemaProperty) bool {
	return !slices.ContainsFunc(property.Enum, unshowableIdentifier) && showableObject(property.Properties, property.Required) &&
		(property.Items == nil || showableProperty(property.Items))
}
