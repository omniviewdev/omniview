package actions

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The JSON Schema keywords and type words of the schemas the host writes for MCP. They are the one set: the relay builds its generated tools' schemas from them too.
const (
	SchemaKeyType                 = "type"
	SchemaKeyProperties           = "properties"
	SchemaKeyRequired             = "required"
	SchemaKeyAdditionalProperties = "additionalProperties"
	SchemaKeyItems                = "items"
	SchemaKeyDescription          = "description"
	SchemaKeyOneOf                = "oneOf"
	SchemaKeyMinLength            = "minLength"
	SchemaKeyEnum                 = "enum"
	SchemaKeyConst                = "const"
	SchemaKeyMinimum              = "minimum"
	SchemaKeyMaximum              = "maximum"

	SchemaTypeObject  = string(sdkaction.SchemaObject)
	SchemaTypeString  = string(sdkaction.SchemaString)
	SchemaTypeArray   = string(sdkaction.SchemaArray)
	SchemaTypeInteger = string(sdkaction.SchemaInteger)
)

const (
	mcpKindField        = "kind"
	mcpValueField       = "value"
	mcpDimensionField   = "dimension"
	mcpAddressField     = "address"
	mcpIncarnationField = "incarnation"
	mcpMapKind          = "map"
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

// Fixed schema nodes are JSON values inside the public maps. Keep owned slices
// for dynamic keywords and use arrays for fixed keywords.
type mcpClosedSchema[P, R any] struct {
	AdditionalProperties bool   `json:"additionalProperties"`
	Description          string `json:"description,omitempty"`
	Properties           P      `json:"properties"`
	Required             R      `json:"required"`
	Type                 string `json:"type"`
}

func mcpClosedObject[P, R any](properties P, required R) mcpClosedSchema[P, R] {
	return mcpClosedSchema[P, R]{
		AdditionalProperties: false, Description: "", Properties: properties, Required: required, Type: SchemaTypeObject,
	}
}

func mcpClosedObjectMap(properties map[string]any, required []string) map[string]any {
	return map[string]any{
		SchemaKeyType: SchemaTypeObject, SchemaKeyProperties: properties,
		SchemaKeyRequired: required, SchemaKeyAdditionalProperties: false,
	}
}

type mcpConstSchema struct {
	Const string `json:"const"`
}

type mcpTypeSchema struct {
	Type string `json:"type"`
}

type mcpStringSchema struct {
	Enum []string `json:"enum,omitempty"`
	// A nil interface omits the keyword without omitting an explicit zero.
	MinLength any    `json:"minLength,omitempty"`
	Pattern   string `json:"pattern,omitempty"`
	Type      string `json:"type"`
}

type mcpEnumSchema[E any] struct {
	Enum E      `json:"enum,omitempty"`
	Type string `json:"type"`
}

func mcpStringEnum[E any](values E) mcpEnumSchema[E] {
	return mcpEnumSchema[E]{Enum: values, Type: SchemaTypeString}
}

type mcpArraySchema[I any] struct {
	Items I      `json:"items"`
	Type  string `json:"type"`
}

type mcpTaggedFields struct {
	Kind  mcpConstSchema `json:"kind"`
	Value any            `json:"value"`
}

type mcpTaggedBranchSchema = mcpClosedSchema[mcpTaggedFields, [2]string]

type mcpTaggedNumberSchema struct {
	Description string                   `json:"description,omitempty"`
	OneOf       [3]mcpTaggedBranchSchema `json:"oneOf"`
}

// MCPTaggedSchema describes canonical resource Values, not a lossy projection
// to JSON numbers. Native validation still enforces exact numeric bounds.
func MCPTaggedSchema(schema *sdkaction.Schema) map[string]any {
	result := mcpClosedObjectMap(map[string]any{
		mcpKindField:  mcpConstSchema{Const: mcpMapKind},
		mcpValueField: mcpTaggedObject(schema.Properties, schema.Required, schema.AdditionalProperties),
	}, []string{mcpKindField, mcpValueField})
	if description := agentout.Clean(schema.Description, agentout.DescriptionBytes); description != "" {
		result[SchemaKeyDescription] = description
	}
	return result
}

// MCPCleanSchema cleans, in place, what a plugin wrote to describe each node of a schema that [MCPObjectSchema] projected.
// The names of the properties and their values are what a caller sends back, and stay.
func MCPCleanSchema(node any) {
	switch node := node.(type) {
	case map[string]any:
		for key, child := range node {
			if text, ok := child.(string); ok && key == SchemaKeyDescription {
				node[key] = agentout.Clean(text, agentout.DescriptionBytes)
				continue
			}
			MCPCleanSchema(child)
		}
	case []any:
		for _, child := range node {
			MCPCleanSchema(child)
		}
	}
}

// MCPShowableSchema says whether every name and value that a caller sends back, as the input that a schema declares, can
// be shown as it is (see [agentout.ShownAsIs]). One that has a name or a value that cannot is not offered: nothing of it is
// rewritten.
func MCPShowableSchema(schema *sdkaction.Schema) bool {
	return schema == nil || showableObject(schema.Properties, schema.Required)
}

func showableIdentifier(id string) bool { return agentout.ShownAsIs(id, agentout.IdentifierBytes) }

func unshowableIdentifier(id string) bool { return !showableIdentifier(id) }

func showableObject(properties map[string]sdkaction.SchemaProperty, required []string) bool {
	for name := range properties {
		property := properties[name]
		if !showableIdentifier(name) || !showableProperty(&property) {
			return false
		}
	}
	return !slices.ContainsFunc(required, unshowableIdentifier)
}

func showableProperty(property *sdkaction.SchemaProperty) bool {
	return !slices.ContainsFunc(property.Enum, unshowableIdentifier) && showableObject(property.Properties, property.Required) &&
		(property.Items == nil || showableProperty(property.Items))
}

// MCPTaggedValueSchema describes a canonical Value with no declared constraint.
func MCPTaggedValueSchema() map[string]any {
	result := mcpClosedObjectMap(map[string]any{
		mcpKindField:  mcpStringEnum([9]string{"null", "bool", "string", "int64", "uint64", "double", "timestamp", "list", mcpMapKind}),
		mcpValueField: struct{}{},
	}, []string{mcpKindField})
	result[SchemaKeyDescription] = "Canonical tagged resource Value. Int64/uint64 payloads are decimal strings; timestamps retain nanoseconds and double payloads retain negative zero."
	return result
}

func mcpTaggedObject(properties map[string]sdkaction.SchemaProperty, required []string, additionalProperties *bool) map[string]any {
	payload := map[string]any{SchemaKeyType: SchemaTypeObject}
	if len(properties) > 0 {
		projected := make(map[string]any, len(properties))
		for name, property := range properties {
			projected[name] = mcpTaggedProperty(&property)
		}
		payload[SchemaKeyProperties] = projected
	}
	if len(required) > 0 {
		payload[SchemaKeyRequired] = slices.Clone(required)
	}
	if additionalProperties != nil {
		payload[SchemaKeyAdditionalProperties] = *additionalProperties
	}
	return payload
}

func mcpTaggedBranch(kind string, payload any, description string) mcpTaggedBranchSchema {
	branch := mcpClosedObject(mcpTaggedFields{Kind: mcpConstSchema{Const: kind}, Value: payload}, [2]string{mcpKindField, mcpValueField})
	branch.Description = description
	return branch
}

func mcpTaggedProperty(property *sdkaction.SchemaProperty) any {
	description := mcpTaggedDescription(property)
	switch property.Type {
	case sdkaction.SchemaString:
		payload := mcpStringSchema{Enum: nil, MinLength: nil, Pattern: "", Type: SchemaTypeString}
		if len(property.Enum) > 0 {
			payload.Enum = slices.Clone(property.Enum)
		}
		if property.MinLength != nil {
			payload.MinLength = *property.MinLength
		}
		return mcpTaggedBranch("string", payload, description)
	case sdkaction.SchemaBoolean:
		return mcpTaggedBranch("bool", mcpTypeSchema{Type: string(sdkaction.SchemaBoolean)}, description)
	case sdkaction.SchemaInteger, sdkaction.SchemaNumber:
		return mcpTaggedNumberSchema{Description: description, OneOf: [3]mcpTaggedBranchSchema{
			mcpTaggedBranch("int64", mcpStringSchema{Enum: nil, MinLength: nil, Pattern: "^-?(0|[1-9][0-9]*)$", Type: SchemaTypeString}, ""),
			mcpTaggedBranch("uint64", mcpStringSchema{Enum: nil, MinLength: nil, Pattern: "^(0|[1-9][0-9]*)$", Type: SchemaTypeString}, ""),
			mcpTaggedBranch("double", mcpTypeSchema{Type: string(property.Type)}, ""),
		}}
	case sdkaction.SchemaObject:
		return mcpTaggedBranch(mcpMapKind, mcpTaggedObject(property.Properties, property.Required, property.AdditionalProperties), description)
	case sdkaction.SchemaArray:
		var items any
		if property.Items == nil {
			items = MCPTaggedValueSchema()
		} else {
			items = mcpTaggedProperty(property.Items)
		}
		return mcpTaggedBranch("list", mcpArraySchema[any]{Items: items, Type: SchemaTypeArray}, description)
	default:
		// Only admitted D4 schemas reach this projection.
		panic("unsupported action schema property type")
	}
}

// mcpTaggedDescription is the provider's words about one input, cleaned, and then on a line of their own the host's about
// its numeric bounds, which JSON Schema cannot say of integer strings.
func mcpTaggedDescription(property *sdkaction.SchemaProperty) string {
	var bounds []string
	if property.Minimum != nil {
		bounds = append(bounds, "Native numeric minimum: "+property.Minimum.String()+".")
	}
	if property.Maximum != nil {
		bounds = append(bounds, "Native numeric maximum: "+property.Maximum.String()+".")
	}
	description := agentout.Clean(property.Description, agentout.DescriptionBytes)
	if len(bounds) == 0 {
		return description
	}
	if description != "" {
		description += "\n"
	}
	return description + strings.Join(bounds, " ")
}

func mcpDimensionSchema(dimensions []resourcev2.Dimension) mcpEnumSchema[[]string] {
	names := make([]string, len(dimensions))
	for i := range dimensions {
		names[i] = dimensions[i].Name
	}
	return mcpStringEnum(names)
}

type mcpQueryScopeFields struct {
	Dimension mcpEnumSchema[[]string]       `json:"dimension"`
	Match     mcpEnumSchema[[2]string]      `json:"match"`
	Values    mcpArraySchema[mcpTypeSchema] `json:"values"`
}

// MCPResourceScopeSchema describes the route's declared query dimensions.
func MCPResourceScopeSchema(dimensions []resourcev2.Dimension) map[string]any {
	items := mcpClosedObject(mcpQueryScopeFields{
		Dimension: mcpDimensionSchema(dimensions),
		Match:     mcpStringEnum([2]string{"any", "oneOf"}),
		Values:    mcpArraySchema[mcpTypeSchema]{Items: mcpTypeSchema{Type: SchemaTypeString}, Type: SchemaTypeArray},
	}, [2]string{mcpDimensionField, "match"})
	return map[string]any{
		SchemaKeyType: SchemaTypeArray, "minItems": len(dimensions), "maxItems": len(dimensions), SchemaKeyItems: items,
	}
}

type mcpReferenceEntryFields struct {
	Dimension mcpEnumSchema[[]string] `json:"dimension"`
	Value     mcpTypeSchema           `json:"value"`
}

type mcpReferenceScopeSchema struct {
	Items    mcpClosedSchema[mcpReferenceEntryFields, [2]string] `json:"items"`
	MaxItems int                                                 `json:"maxItems"`
	MinItems int                                                 `json:"minItems"`
	Type     string                                              `json:"type"`
}

type mcpReferenceAddressFields struct {
	Authority mcpConstSchema          `json:"authority"`
	ID        mcpStringSchema         `json:"id"`
	Provider  mcpConstSchema          `json:"provider"`
	Scope     mcpReferenceScopeSchema `json:"scope"`
	Type      mcpConstSchema          `json:"type"`
}

type mcpObservedIncarnationSchema struct {
	Description string `json:"description"`
	MaxLength   int    `json:"maxLength"`
	MinLength   int    `json:"minLength"`
	Pattern     string `json:"pattern"`
	Type        string `json:"type"`
}

// MCPResourceReferenceSchema binds an instance reference to its observed type and authority.
func MCPResourceReferenceSchema(target *resourcev2.ReadTarget, dimensions []resourcev2.Dimension) map[string]any {
	return mcpResourceReferenceSchema(target, dimensions, false)
}

func mcpResourceReferenceSchema(target *resourcev2.ReadTarget, dimensions []resourcev2.Dimension, requireIncarnation bool) map[string]any {
	scope := mcpReferenceScopeSchema{
		Items: mcpClosedObject(mcpReferenceEntryFields{
			Dimension: mcpDimensionSchema(dimensions),
			Value:     mcpTypeSchema{Type: SchemaTypeString},
		}, [2]string{mcpDimensionField, mcpValueField}),
		MaxItems: len(dimensions), MinItems: len(dimensions), Type: SchemaTypeArray,
	}
	address := mcpClosedObject(mcpReferenceAddressFields{
		Authority: mcpConstSchema{Const: target.Authority},
		ID:        mcpStringSchema{Enum: nil, MinLength: 1, Pattern: "", Type: SchemaTypeString},
		Provider:  mcpConstSchema{Const: target.Provider},
		Scope:     scope,
		Type:      mcpConstSchema{Const: target.Type},
	}, [5]string{"provider", "authority", SchemaKeyType, "scope", "id"})
	properties := map[string]any{mcpAddressField: address}
	if requireIncarnation {
		properties[mcpIncarnationField] = mcpObservedIncarnationSchema{
			Description: "Copy the incarnation from the observed resource reference. At most " + strconv.Itoa(graphhistory.MaxNameBytes) + " UTF-8 bytes.",
			MaxLength:   graphhistory.MaxNameBytes,
			MinLength:   1,
			Pattern:     `^[^\x00]*$`,
			Type:        SchemaTypeString,
		}
		return mcpClosedObjectMap(properties, []string{mcpAddressField, mcpIncarnationField})
	}
	properties[mcpIncarnationField] = mcpTypeSchema{Type: SchemaTypeString}
	return mcpClosedObjectMap(properties, []string{mcpAddressField})
}
