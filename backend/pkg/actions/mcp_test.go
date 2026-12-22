package actions

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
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

// The description an agent reads is the provider's own, cleaned, and then on a line of its own the host's one sentence on
// how to write the input. The host writes no id, type, route or destructive notice into it: those are members of the
// catalog entry.
func TestMCPResourceActionDescriptionIsTheProvidersWords(t *testing.T) {
	const encoding = "Values use canonical tagged resource Value encoding."
	typ := resourcev2.ResourceType{Type: "widgets", DisplayName: "Widgets"}
	target := resourcev2.ReadTarget{Route: resourcev2.AccessRoute{Connection: "route-a"}, Type: typ.Type, Provider: "native", Authority: "authority-a"}
	for name, c := range map[string]struct{ provider, want string }{
		"with words":        {provider: "  Restart every widget. ", want: "Restart every widget.\n" + encoding},
		"no final period":   {provider: "Add a mark to the widget", want: "Add a mark to the widget\n" + encoding},
		"ends in a scheme":  {provider: "Sends the Bearer", want: "Sends the Bearer\n" + encoding},
		"hidden characters": {provider: "Re\u200bstart\u202e every\x1b[31m widget\x00.", want: "Restart every widget.\n" + encoding},
		"split credential":  {provider: "Uses Bear\u200ber abc123secretvalue", want: "Uses Bearer [REDACTED]\n" + encoding},
		"over the bound":    {provider: strings.Repeat("w", 6<<10), want: strings.Repeat("w", 2<<10) + "\n" + encoding},
		"only hidden":       {provider: "\u200b\u2060", want: encoding},
		"without words":     {provider: "  ", want: encoding},
	} {
		t.Run(name, func(t *testing.T) {
			descriptor := sdkaction.Descriptor{
				ID: "restart", Scope: sdkaction.ScopeType, Description: c.provider, Effect: sdkaction.EffectDestructive,
				ParamsSchema: &sdkaction.Schema{AdditionalProperties: new(false)},
			}
			projected, ok := ProjectMCPResourceAction(&descriptor, &typ, &target)
			require.True(t, ok)
			require.Equal(t, c.want, projected.Description)
			require.True(t, projected.Destructive)
			require.Equal(t, c.provider, projected.Descriptor.Description, "consent reads the pinned descriptor, which is unchanged")
		})
	}
}

// A resource action's title holds names the provider wrote, and its input schema describes each input in the provider's
// words. All are cleaned; a bound that the host states after them is on a line of its own, and plain words are unchanged.
func TestMCPResourceActionTitleAndParameterDescriptionsAreCleaned(t *testing.T) {
	target := resourcev2.ReadTarget{Route: resourcev2.AccessRoute{Connection: "route-a"}, Type: "widgets", Provider: "native", Authority: "authority-a"}
	for name, c := range map[string]struct{ display, label, words, title, described, bounded string }{
		"plain": {
			display: "Big  Widgets", label: "Restart (all)", words: "First line.\nSecond  line. ",
			title: "Big  Widgets: Restart (all)", described: "First line.\nSecond  line. ", bounded: "First line.\nSecond  line. \nNative numeric minimum: 1.",
		},
		"hidden": {
			display: "Wid\u200bgets", label: "Re\u202estart\x1b[31m\nnow", words: "Sends the Bear\u200ber",
			title: "Widgets: Restart now", described: "Sends the Bearer", bounded: "Sends the Bearer\nNative numeric minimum: 1.",
		},
		"over the bound": {
			display: strings.Repeat("d", 1<<10), label: strings.Repeat("l", 1<<10), words: strings.Repeat("w", 6<<10),
			title: strings.Repeat("d", 256) + ": " + strings.Repeat("l", 256), described: strings.Repeat("w", 2<<10),
			bounded: strings.Repeat("w", 2<<10) + "\nNative numeric minimum: 1.",
		},
		"only hidden": {display: "Widgets", label: "\u200b", words: "\u2060", title: "Widgets action_restart", bounded: "Native numeric minimum: 1."},
	} {
		t.Run(name, func(t *testing.T) {
			descriptor := sdkaction.Descriptor{
				ID: "restart", Scope: sdkaction.ScopeType, Label: c.label, Effect: sdkaction.EffectWrite,
				ParamsSchema: &sdkaction.Schema{
					Description: c.words, AdditionalProperties: new(false),
					Properties: map[string]sdkaction.SchemaProperty{"count": {Type: sdkaction.SchemaInteger, Description: c.words, Minimum: sdkaction.Number("1")}},
				},
			}
			projected, ok := ProjectMCPResourceAction(&descriptor, &resourcev2.ResourceType{Type: "widgets", DisplayName: c.display}, &target)
			require.True(t, ok)
			require.Equal(t, c.title, projected.Title)
			encoded, err := json.Marshal(projected.InputSchema)
			require.NoError(t, err)
			var schema struct {
				Properties struct {
					Input struct {
						Description string `json:"description"`
						Properties  struct {
							Value struct {
								Properties struct {
									Count struct {
										Description string `json:"description"`
									} `json:"count"`
								} `json:"properties"`
							} `json:"value"`
						} `json:"properties"`
					} `json:"input"`
				} `json:"properties"`
			}
			require.NoError(t, json.Unmarshal(encoded, &schema))
			require.Equal(t, c.described, schema.Properties.Input.Description)
			require.Equal(t, c.bounded, schema.Properties.Input.Properties.Value.Properties.Count.Description)
			require.Equal(t, descriptor, *projected.Descriptor, "the pinned declaration is the provider's own")
		})
	}
}

// No text of a provider's that is in a resource action shows a credential that a line break or another character splits
// from its name.
func TestMCPResourceActionShowsNoSplitCredential(t *testing.T) {
	const token = "abcdef0123456789abcdef"
	target := resourcev2.ReadTarget{Route: resourcev2.AccessRoute{Connection: "route-a"}, Type: "widgets", Provider: "native", Authority: "authority-a"}
	for _, between := range []string{"\n", "\r\n", "\u2028", "\v"} {
		words := "Send Bearer" + between + token
		descriptor := sdkaction.Descriptor{
			ID: "restart", Scope: sdkaction.ScopeType, Label: words, Description: words, Effect: sdkaction.EffectWrite,
			ParamsSchema: &sdkaction.Schema{
				Description: words, AdditionalProperties: new(false),
				Properties: map[string]sdkaction.SchemaProperty{"name": {Type: sdkaction.SchemaString, Description: words}},
			},
		}
		projected, ok := ProjectMCPResourceAction(&descriptor, &resourcev2.ResourceType{Type: "widgets", DisplayName: words}, &target)
		require.True(t, ok)
		shown, err := json.Marshal([]any{projected.Title, projected.Description, projected.InputSchema})
		require.NoError(t, err)
		require.NotContains(t, string(shown), token, "%q", between)

		cleaned, valid := toolcatalog.ObjectSchema(descriptor.ParamsSchema)
		require.True(t, valid)
		toolcatalog.CleanSchema(cleaned)
		shown, err = json.Marshal(cleaned)
		require.NoError(t, err)
		require.NotContains(t, string(shown), token, "%q", between)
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

func TestMCPInstanceActionSchemaRequiresObservedIncarnationForChanges(t *testing.T) {
	typ := resourcev2.ResourceType{Type: "items", DisplayName: "Items"}
	target := resourcev2.ReadTarget{Route: resourcev2.AccessRoute{Connection: "cluster"}, Type: typ.Type, Provider: "native", Authority: "cluster-a"}
	for _, effect := range []sdkaction.Effect{sdkaction.EffectRead, sdkaction.EffectWrite, sdkaction.EffectDestructive} {
		t.Run(string(effect), func(t *testing.T) {
			descriptor := sdkaction.Descriptor{
				ID: "inspect", Scope: sdkaction.ScopeInstance, Effect: effect, ParamsSchema: &sdkaction.Schema{AdditionalProperties: new(false)},
				Confirmation: &sdkaction.Confirmation{Title: "Run action", Message: "Review the resource.", Label: "Run"},
			}
			projected, ok := ProjectMCPResourceAction(&descriptor, &typ, &target)
			require.True(t, ok)
			encoded, err := json.Marshal(projected.InputSchema)
			require.NoError(t, err)
			var schema jsonschema.Schema
			require.NoError(t, json.Unmarshal(encoded, &schema))
			resolved, err := schema.Resolve(nil)
			require.NoError(t, err)

			reference := map[string]any{"address": map[string]any{
				"provider": target.Provider, "authority": target.Authority, "type": typ.Type, "id": "item", "scope": []any{},
			}}
			args := map[string]any{
				MCPConnectionID: target.Route.Connection, "reference": reference,
				"input": map[string]any{"kind": "map", "value": map[string]any{}},
			}
			if effect == sdkaction.EffectRead {
				require.NoError(t, resolved.Validate(args), "address-only reads stay available")
			} else {
				require.Error(t, resolved.Validate(args), "an omitted incarnation cannot authorize a change")
				for _, token := range []any{"", nil, "before\x00after", strings.Repeat("x", graphhistory.MaxNameBytes+1)} {
					reference["incarnation"] = token
					require.Error(t, resolved.Validate(args))
				}
			}
			reference["incarnation"] = "observed-uid"
			require.NoError(t, resolved.Validate(args))
		})
	}
}

func TestDispatchMCPInstanceWriteRequiresObservedIncarnation(t *testing.T) {
	descriptor := sdkaction.Descriptor{
		ID: "cordon", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, ParamsSchema: &sdkaction.Schema{AdditionalProperties: new(false)},
	}
	request := resourcev2.ActionRequest{
		Route: resourcev2.AccessRoute{Connection: "cluster"}, Action: descriptor.ID, ExpectedDescriptor: &descriptor,
		Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
			Provider: "native", Authority: "cluster-a", Type: "items", ID: "item", Scope: []resourcev2.ScopeEntry{},
		}},
		Input: resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}},
	}
	calls := 0
	provider := mcpActionFunc(func(_ context.Context, _ string, actual resourcev2.ActionRequest) (resourcev2.Value, error) {
		calls++
		require.Equal(t, request.Reference, actual.Reference)
		return resourcev2.Value{Kind: "null"}, nil
	})

	maxMultibyteChars := graphhistory.MaxNameBytes / len("é")
	for _, token := range []*string{nil, new(""), new("\xff"), new("before\x00after"), new(strings.Repeat("é", maxMultibyteChars+1))} {
		request.Reference.Incarnation = token
		_, err := DispatchMCPResourceAction(t.Context(), provider, "fixture", request)
		require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
		var refused *apperror.AppError
		require.ErrorAs(t, err, &refused)
		require.True(t, refused.NotDispatched)
		require.Zero(t, calls)
	}

	request.Reference.Incarnation = new(strings.Repeat("é", maxMultibyteChars))
	_, err := DispatchMCPResourceAction(t.Context(), provider, "fixture", request)
	require.NoError(t, err)
	require.Equal(t, 1, calls)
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
