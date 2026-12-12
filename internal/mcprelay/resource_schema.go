package mcprelay

import sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"

const (
	schemaType                 = "type"
	schemaObjectType           = string(sdkaction.SchemaObject)
	schemaProperties           = "properties"
	schemaRequired             = "required"
	schemaAdditionalProperties = "additionalProperties"
	schemaItems                = "items"
	schemaDescription          = "description"
	schemaOneOf                = "oneOf"
)

// Tagged schemas describe canonical transport, not a lossy projection to JSON
// numbers. Numeric bounds remain enforced by the native schema validator.
func taggedSchema(schema sdkaction.Schema) map[string]any {
	result := taggedObject(schema.Properties, schema.Required, schema.AdditionalProperties)
	if schema.Description != "" {
		result[schemaDescription] = schema.Description
	}
	return result
}

func taggedObject(properties map[string]sdkaction.SchemaProperty, required []string, additionalProperties *bool) map[string]any {
	payload := map[string]any{schemaType: schemaObjectType}
	if len(properties) > 0 {
		projected := make(map[string]any, len(properties))
		for name, property := range properties {
			projected[name] = taggedProperty(property)
		}
		payload[schemaProperties] = projected
	}
	if len(required) > 0 {
		payload[schemaRequired] = required
	}
	if additionalProperties != nil {
		payload[schemaAdditionalProperties] = *additionalProperties
	}
	return taggedBranch("map", payload)
}

func taggedBranch(kind string, payload map[string]any) map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{"kind": map[string]any{"const": kind}, "value": payload}, "required": []string{"kind", "value"}, "additionalProperties": false}
}

func taggedProperty(property sdkaction.SchemaProperty) map[string]any {
	var result map[string]any
	switch property.Type {
	case sdkaction.SchemaString:
		payload := map[string]any{"type": "string"}
		if len(property.Enum) > 0 {
			payload["enum"] = property.Enum
		}
		if property.MinLength != nil {
			payload["minLength"] = *property.MinLength
		}
		result = taggedBranch("string", payload)
	case sdkaction.SchemaBoolean:
		result = taggedBranch("bool", map[string]any{"type": "boolean"})
	case sdkaction.SchemaInteger, sdkaction.SchemaNumber:
		result = map[string]any{schemaOneOf: []any{
			taggedBranch("int64", map[string]any{"type": "string", "pattern": "^-?(0|[1-9][0-9]*)$"}),
			taggedBranch("uint64", map[string]any{"type": "string", "pattern": "^(0|[1-9][0-9]*)$"}),
			taggedBranch("double", map[string]any{"type": string(property.Type)}),
		}}
	case sdkaction.SchemaObject:
		result = taggedObject(property.Properties, property.Required, property.AdditionalProperties)
	case sdkaction.SchemaArray:
		var items map[string]any
		if property.Items == nil {
			items = taggedValueSchema()
		} else {
			items = taggedProperty(*property.Items)
		}
		result = taggedBranch("list", map[string]any{schemaType: string(sdkaction.SchemaArray), schemaItems: items})
	default:
		// Only admitted D4 schemas reach this projection.
		panic("unsupported action schema property type")
	}
	description := property.Description
	// JSON Schema cannot compare tagged integer strings to numeric bounds.
	// Publish the exact bounds as text and check all numeric tags natively.
	if property.Minimum != nil {
		if description != "" {
			description += " "
		}
		description += "Native numeric minimum: " + property.Minimum.String() + "."
	}
	if property.Maximum != nil {
		if description != "" {
			description += " "
		}
		description += "Native numeric maximum: " + property.Maximum.String() + "."
	}
	if description != "" {
		result[schemaDescription] = description
	}
	return result
}
