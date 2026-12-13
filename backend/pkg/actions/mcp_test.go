package actions

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type mcpActionFunc func(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error)

func (f mcpActionFunc) Action(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	return f(ctx, pluginID, request)
}

func TestMCPResourceActionRejectsIneligibleDirectCalls(t *testing.T) {
	typ := resourcev2.ResourceType{Type: "workloads", DisplayName: "Workloads"}
	target := resourcev2.ReadTarget{Route: resourcev2.AccessRoute{Connection: "cluster"}, Type: typ.Type, Provider: "native", Authority: "cluster-a"}
	base := sdkaction.Descriptor{ID: "check", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectRead, ParamsSchema: &sdkaction.Schema{AdditionalProperties: new(false)}}
	stream, hidden, optedOut, local, undeclared, connection := base, base, base, base, base, base
	stream.Streaming = true
	hidden.Hidden = true
	optedOut.Presentation = &sdkaction.Presentation{Agent: new(false)}
	local.Effect = sdkaction.EffectOpenUI
	undeclared.ParamsSchema = nil
	connection.Scope = sdkaction.ScopeConnection

	for name, descriptor := range map[string]*sdkaction.Descriptor{
		"stream": &stream, "hidden": &hidden, "opted out": &optedOut, "local presentation": &local,
		"no input declaration": &undeclared, "unsupported scope": &connection, "unavailable": nil,
	} {
		t.Run(name, func(t *testing.T) {
			_, advertised := ProjectMCPResourceAction(descriptor, &typ, &target)
			require.False(t, advertised)
			request := mcpTypeRequest(target, base.ID, descriptor, resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}})
			if descriptor == &connection {
				request.TypeTarget = nil
			}
			calls := 0
			provider := mcpActionFunc(func(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error) {
				calls++
				return resourcev2.Value{Kind: "null"}, nil
			})
			_, err := DispatchMCPResourceAction(t.Context(), provider, "fixture", request)
			require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err))
			var refused *apperror.AppError
			require.ErrorAs(t, err, &refused)
			require.True(t, refused.NotDispatched)
			require.Zero(t, calls)
		})
	}
}

func TestMCPResourceBindingSchemaWireShape(t *testing.T) {
	dimensions := []resourcev2.Dimension{{Name: "namespace"}, {Name: "workspace"}}
	target := resourcev2.ReadTarget{Provider: "native", Authority: "cluster-a", Type: "items"}
	reference, err := json.Marshal(MCPResourceReferenceSchema(&target, dimensions))
	require.NoError(t, err)
	require.JSONEq(t, `{
		"additionalProperties":false,
		"properties":{
			"address":{
				"additionalProperties":false,
				"properties":{
					"authority":{"const":"cluster-a"},
					"id":{"minLength":1,"type":"string"},
					"provider":{"const":"native"},
					"scope":{
						"items":{
							"additionalProperties":false,
							"properties":{"dimension":{"enum":["namespace","workspace"],"type":"string"},"value":{"type":"string"}},
							"required":["dimension","value"],
							"type":"object"
						},
						"maxItems":2,"minItems":2,"type":"array"
					},
					"type":{"const":"items"}
				},
				"required":["provider","authority","type","scope","id"],
				"type":"object"
			},
			"incarnation":{"type":"string"}
		},
		"required":["address"],
		"type":"object"
	}`, string(reference))

	scope, err := json.Marshal(MCPResourceScopeSchema(dimensions))
	require.NoError(t, err)
	require.JSONEq(t, `{
		"items":{
			"additionalProperties":false,
			"properties":{
				"dimension":{"enum":["namespace","workspace"],"type":"string"},
				"match":{"enum":["any","oneOf"],"type":"string"},
				"values":{"items":{"type":"string"},"type":"array"}
			},
			"required":["dimension","match"],
			"type":"object"
		},
		"maxItems":2,"minItems":2,"type":"array"
	}`, string(scope))
}

func mcpTypeRequest(target resourcev2.ReadTarget, id string, descriptor *sdkaction.Descriptor, input resourcev2.Value) resourcev2.ActionRequest {
	return resourcev2.ActionRequest{
		Route: target.Route, TypeTarget: &resourcev2.TypeActionTarget{
			Provider: target.Provider, Authority: target.Authority, Type: target.Type, Scope: target.Scope,
		}, Action: id, ExpectedDescriptor: descriptor, Input: input,
	}
}

func TestTaggedD4ProjectionAndDispatchPreserveNestedAssertions(t *testing.T) {
	const minimum, maximum = "9007199254740993", "18446744073709551615"
	schema := &sdkaction.Schema{
		Description: "One rule per check", AdditionalProperties: new(false), Required: []string{"checks"},
		Properties: map[string]sdkaction.SchemaProperty{
			"checks": {Type: sdkaction.SchemaArray, Items: &sdkaction.SchemaProperty{
				Type: sdkaction.SchemaObject, AdditionalProperties: new(false), Required: []string{"name", "size"},
				Properties: map[string]sdkaction.SchemaProperty{
					"name": {Type: sdkaction.SchemaString, Enum: []string{"ok", "x"}, MinLength: new(uint64(2))},
					"size": {Type: sdkaction.SchemaInteger, Minimum: sdkaction.Number(minimum), Maximum: sdkaction.Number(maximum)},
				},
			}},
		},
	}
	descriptor := sdkaction.Descriptor{ID: "check", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectRead, ParamsSchema: schema}
	typ := resourcev2.ResourceType{Type: "items", DisplayName: "Items"}
	target := resourcev2.ReadTarget{Route: resourcev2.AccessRoute{Connection: "cluster"}, Provider: "native", Authority: "cluster-a", Type: typ.Type}
	projected, ok := ProjectMCPResourceAction(&descriptor, &typ, &target)
	require.True(t, ok)
	encoded, err := json.Marshal(projected.InputSchema)
	require.NoError(t, err)
	require.Contains(t, string(encoded), "One rule per check")
	require.Contains(t, string(encoded), "Native numeric minimum: "+minimum+".")
	require.Contains(t, string(encoded), "Native numeric maximum: "+maximum+".")

	var advertised jsonschema.Schema
	require.NoError(t, json.Unmarshal(encoded, &advertised))
	resolved, err := advertised.Resolve(nil)
	require.NoError(t, err)
	validate := func(raw string) error {
		var input any
		require.NoError(t, json.Unmarshal([]byte(raw), &input))
		return resolved.Validate(map[string]any{MCPConnectionID: target.Route.Connection, "input": input})
	}
	valid := `{"kind":"map","value":{"checks":{"kind":"list","value":[{"kind":"map","value":{"name":{"kind":"string","value":"ok"},"size":{"kind":"uint64","value":"9007199254740993"}}}]}}}`
	for _, invalid := range []string{
		strings.Replace(valid, `"ok"`, `"x"`, 1),
		strings.Replace(valid, `"ok"`, `"invalid"`, 1),
		strings.Replace(valid, `,"size":{"kind":"uint64","value":"9007199254740993"}`, "", 1),
		strings.Replace(valid, `"name":`, `"extra":{"kind":"string","value":"ok"},"name":`, 1),
		strings.Replace(valid, `"checks":`, `"extra":{"kind":"string","value":"ok"},"checks":`, 1),
	} {
		require.Error(t, validate(invalid))
	}
	below := strings.Replace(valid, minimum, "9007199254740992", 1)
	require.NoError(t, validate(below), "MCP describes native bounds; dispatch enforces them")
	require.NoError(t, validate(valid))

	calls := 0
	provider := mcpActionFunc(func(_ context.Context, pluginID string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
		calls++
		require.Equal(t, "fixture", pluginID)
		require.Equal(t, target.Route, request.Route)
		require.Equal(t, target.Authority, request.TypeTarget.Authority)
		require.Equal(t, projected.Descriptor, request.ExpectedDescriptor)
		return request.Input, nil
	})
	dispatch := func(raw string) (resourcev2.Value, error) {
		var input resourcev2.Value
		require.NoError(t, json.Unmarshal([]byte(raw), &input))
		request := mcpTypeRequest(target, descriptor.ID, projected.Descriptor, input)
		return DispatchMCPResourceAction(t.Context(), provider, "fixture", request)
	}
	// Changing the provider's copy cannot loosen the retained dispatch schema.
	schema.Properties["checks"].Items.Properties["size"] = sdkaction.SchemaProperty{Type: sdkaction.SchemaInteger}
	_, err = dispatch(below)
	var refused *apperror.AppError
	require.ErrorAs(t, err, &refused)
	require.True(t, refused.NotDispatched)
	require.Zero(t, calls)
	value, err := dispatch(valid)
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	size := value.Map["checks"].List[0].Map["size"]
	require.Equal(t, "uint64", size.Kind)
	require.Equal(t, minimum, size.Uint)
}
