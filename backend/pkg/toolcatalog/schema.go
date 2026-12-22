package toolcatalog

import (
	"maps"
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

// boundedSchema is schema with every description that is too long to be read replaced by the sentence that says so, before
// it is written out. It is schema itself when there is none; a declaration is never changed.
func boundedSchema(schema *sdkaction.Schema) *sdkaction.Schema {
	if schema == nil {
		return nil
	}
	properties, changed := boundedProperties(schema.Properties)
	if !changed && len(schema.Description) <= agentout.TextBytes {
		return schema
	}
	bounded := *schema
	bounded.Properties = properties
	if len(bounded.Description) > agentout.TextBytes {
		bounded.Description = agentout.TooLong
	}
	return &bounded
}

// boundedProperties is [boundedSchema] for the properties of a node, and whether any was changed.
func boundedProperties(properties map[string]sdkaction.SchemaProperty) (map[string]sdkaction.SchemaProperty, bool) {
	var out map[string]sdkaction.SchemaProperty
	for name := range properties {
		property := properties[name]
		if !boundProperty(&property) {
			continue
		}
		if out == nil {
			out = maps.Clone(properties)
		}
		out[name] = property
	}
	if out == nil {
		return properties, false
	}
	return out, true
}

// boundProperty bounds the descriptions of a copy of a property and of what is below it, and says whether any was too long.
func boundProperty(property *sdkaction.SchemaProperty) bool {
	changed := false
	if len(property.Description) > agentout.TextBytes {
		property.Description, changed = agentout.TooLong, true
	}
	if nested, ok := boundedProperties(property.Properties); ok {
		property.Properties, changed = nested, true
	}
	if property.Items != nil {
		if items := *property.Items; boundProperty(&items) {
			property.Items, changed = &items, true
		}
	}
	return changed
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
