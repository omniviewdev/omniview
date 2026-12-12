package actions

import (
	"bytes"
	"encoding/json"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	mcpSchemaType                 = "type"
	mcpSchemaObject               = string(sdkaction.SchemaObject)
	mcpSchemaProperties           = "properties"
	mcpSchemaRequired             = "required"
	mcpSchemaAdditionalProperties = "additionalProperties"
	mcpSchemaItems                = "items"
	mcpSchemaDescription          = "description"
	mcpSchemaOneOf                = "oneOf"
	mcpSchemaEnum                 = "enum"
	mcpSchemaConst                = "const"
	mcpSchemaMinLength            = "minLength"
	mcpSchemaString               = string(sdkaction.SchemaString)
	mcpSchemaArray                = string(sdkaction.SchemaArray)
	mcpKindField                  = "kind"
	mcpValueField                 = "value"
	mcpDimensionField             = "dimension"
)

// MCPObjectSchema projects an admitted plain-JSON SDK tool schema. It retains
// exact numbers while refusing values that MCP's registration decoder cannot read.
func MCPObjectSchema(schema *sdkaction.Schema) (map[string]any, bool) {
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil, false
	}
	var projected map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&projected) != nil || !mcpSchemaNumbersSupported(projected) {
		return nil, false
	}
	return projected, true
}

func mcpSchemaNumbersSupported(value any) bool {
	switch value := value.(type) {
	case json.Number:
		_, err := value.Float64()
		return err == nil
	case map[string]any:
		for _, child := range value {
			if !mcpSchemaNumbersSupported(child) {
				return false
			}
		}
	case []any:
		for _, child := range value {
			if !mcpSchemaNumbersSupported(child) {
				return false
			}
		}
	}
	return true
}

// MCPTaggedSchema describes canonical resource Values, not a lossy projection
// to JSON numbers. Native validation still enforces exact numeric bounds.
func MCPTaggedSchema(schema *sdkaction.Schema) map[string]any {
	result := mcpTaggedObject(schema.Properties, schema.Required, schema.AdditionalProperties)
	if schema.Description != "" {
		result[mcpSchemaDescription] = schema.Description
	}
	return result
}

// MCPTaggedValueSchema describes a canonical Value with no declared constraint.
func MCPTaggedValueSchema() map[string]any {
	return map[string]any{
		mcpSchemaType: mcpSchemaObject,
		mcpSchemaProperties: map[string]any{
			mcpKindField:  map[string]any{mcpSchemaType: mcpSchemaString, mcpSchemaEnum: []string{"null", "bool", "string", "int64", "uint64", "double", "timestamp", "list", "map"}},
			mcpValueField: map[string]any{},
		},
		mcpSchemaRequired: []string{mcpKindField}, mcpSchemaAdditionalProperties: false,
		mcpSchemaDescription: "Canonical tagged resource Value. Int64/uint64 payloads are decimal strings; timestamps retain nanoseconds and double payloads retain negative zero.",
	}
}

func mcpTaggedObject(properties map[string]sdkaction.SchemaProperty, required []string, additionalProperties *bool) map[string]any {
	payload := map[string]any{mcpSchemaType: mcpSchemaObject}
	if len(properties) > 0 {
		projected := make(map[string]any, len(properties))
		for name, property := range properties {
			projected[name] = mcpTaggedProperty(&property)
		}
		payload[mcpSchemaProperties] = projected
	}
	if len(required) > 0 {
		payload[mcpSchemaRequired] = required
	}
	if additionalProperties != nil {
		payload[mcpSchemaAdditionalProperties] = *additionalProperties
	}
	return mcpTaggedBranch("map", payload)
}

func mcpTaggedBranch(kind string, payload map[string]any) map[string]any {
	return map[string]any{
		mcpSchemaType:       mcpSchemaObject,
		mcpSchemaProperties: map[string]any{mcpKindField: map[string]any{mcpSchemaConst: kind}, mcpValueField: payload},
		mcpSchemaRequired:   []string{mcpKindField, mcpValueField}, mcpSchemaAdditionalProperties: false,
	}
}

func mcpTaggedProperty(property *sdkaction.SchemaProperty) map[string]any {
	var result map[string]any
	switch property.Type {
	case sdkaction.SchemaString:
		payload := map[string]any{mcpSchemaType: mcpSchemaString}
		if len(property.Enum) > 0 {
			payload[mcpSchemaEnum] = property.Enum
		}
		if property.MinLength != nil {
			payload[mcpSchemaMinLength] = *property.MinLength
		}
		result = mcpTaggedBranch("string", payload)
	case sdkaction.SchemaBoolean:
		result = mcpTaggedBranch("bool", map[string]any{mcpSchemaType: string(sdkaction.SchemaBoolean)})
	case sdkaction.SchemaInteger, sdkaction.SchemaNumber:
		result = map[string]any{mcpSchemaOneOf: []any{
			mcpTaggedBranch("int64", map[string]any{mcpSchemaType: mcpSchemaString, "pattern": "^-?(0|[1-9][0-9]*)$"}),
			mcpTaggedBranch("uint64", map[string]any{mcpSchemaType: mcpSchemaString, "pattern": "^(0|[1-9][0-9]*)$"}),
			mcpTaggedBranch("double", map[string]any{mcpSchemaType: string(property.Type)}),
		}}
	case sdkaction.SchemaObject:
		result = mcpTaggedObject(property.Properties, property.Required, property.AdditionalProperties)
	case sdkaction.SchemaArray:
		var items map[string]any
		if property.Items == nil {
			items = MCPTaggedValueSchema()
		} else {
			items = mcpTaggedProperty(property.Items)
		}
		result = mcpTaggedBranch("list", map[string]any{mcpSchemaType: mcpSchemaArray, mcpSchemaItems: items})
	default:
		// Only admitted D4 schemas reach this projection.
		panic("unsupported action schema property type")
	}
	if description := mcpTaggedDescription(property); description != "" {
		result[mcpSchemaDescription] = description
	}
	return result
}

func mcpTaggedDescription(property *sdkaction.SchemaProperty) string {
	description := property.Description
	// JSON Schema cannot compare integer strings to numeric bounds.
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
	return description
}

func mcpDimensionSchema(dimensions []resourcev2.Dimension) map[string]any {
	schema := map[string]any{mcpSchemaType: mcpSchemaString}
	if len(dimensions) > 0 {
		names := make([]string, len(dimensions))
		for i := range dimensions {
			names[i] = dimensions[i].Name
		}
		schema[mcpSchemaEnum] = names
	}
	return schema
}

// MCPResourceScopeSchema describes the route's declared query dimensions.
func MCPResourceScopeSchema(dimensions []resourcev2.Dimension) map[string]any {
	return map[string]any{
		mcpSchemaType: mcpSchemaArray, "minItems": len(dimensions), "maxItems": len(dimensions),
		mcpSchemaItems: map[string]any{
			mcpSchemaType: mcpSchemaObject,
			mcpSchemaProperties: map[string]any{
				mcpDimensionField: mcpDimensionSchema(dimensions),
				"match":           map[string]any{mcpSchemaType: mcpSchemaString, mcpSchemaEnum: []string{"any", "oneOf"}},
				"values":          map[string]any{mcpSchemaType: mcpSchemaArray, mcpSchemaItems: map[string]any{mcpSchemaType: mcpSchemaString}},
			},
			mcpSchemaRequired: []string{mcpDimensionField, "match"}, mcpSchemaAdditionalProperties: false,
		},
	}
}

// MCPResourceReferenceSchema binds an instance reference to its observed type and authority.
func MCPResourceReferenceSchema(target *resourcev2.ReadTarget, dimensions []resourcev2.Dimension) map[string]any {
	scope := map[string]any{
		mcpSchemaType: mcpSchemaArray, "minItems": len(dimensions), "maxItems": len(dimensions),
		mcpSchemaItems: map[string]any{
			mcpSchemaType: mcpSchemaObject,
			mcpSchemaProperties: map[string]any{
				mcpDimensionField: mcpDimensionSchema(dimensions), mcpValueField: map[string]any{mcpSchemaType: mcpSchemaString},
			},
			mcpSchemaRequired: []string{mcpDimensionField, mcpValueField}, mcpSchemaAdditionalProperties: false,
		},
	}
	address := map[string]any{
		mcpSchemaType: mcpSchemaObject,
		mcpSchemaProperties: map[string]any{
			"provider":    map[string]any{mcpSchemaConst: target.Provider},
			"authority":   map[string]any{mcpSchemaConst: target.Authority},
			mcpSchemaType: map[string]any{mcpSchemaConst: target.Type},
			"scope":       scope,
			"id":          map[string]any{mcpSchemaType: mcpSchemaString, mcpSchemaMinLength: 1},
		},
		mcpSchemaRequired: []string{"provider", "authority", mcpSchemaType, "scope", "id"}, mcpSchemaAdditionalProperties: false,
	}
	return map[string]any{
		mcpSchemaType: mcpSchemaObject,
		mcpSchemaProperties: map[string]any{
			"address": address, "incarnation": map[string]any{mcpSchemaType: mcpSchemaString},
		},
		mcpSchemaRequired: []string{"address"}, mcpSchemaAdditionalProperties: false,
	}
}
