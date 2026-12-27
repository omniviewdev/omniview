package resource

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestHostReadWrapperJSONAdmission(t *testing.T) {
	target := resource.ReadTarget{Route: resource.AccessRoute{Connection: "conn-1"}, Provider: "native", Authority: "host-issued", Type: "objects", Representation: "native"}
	get := resource.GetRequest{Route: target.Route, Reference: canonicalTestRecord(target.Provider, target.Authority, target.Type, "opaque").Reference, Representation: target.Representation}
	wrappers := []struct {
		name     string
		request  any
		allocate func() any
	}{
		{"get", get, func() any { return &HostGetRequest{} }},
		{"enumerate", resource.EnumerateRequest{Target: target}, func() any { return &HostEnumerateRequest{} }},
		{"nativeQuery", resource.NativeQueryRequest{Target: target, Language: "native", Query: resource.Value{Kind: "null"}}, func() any { return &HostNativeQueryRequest{} }},
	}
	for _, wrapper := range wrappers {
		t.Run(wrapper.name, func(t *testing.T) {
			request, err := json.Marshal(wrapper.request)
			require.NoError(t, err)
			valid := `{"targetId":"label","request":` + string(request) + `}`
			require.NoError(t, json.Unmarshal([]byte(valid), wrapper.allocate()))
			cases := map[string]string{
				"duplicate targetId":     `{"targetId":"label","targetId":"other","request":` + string(request) + `}`,
				"duplicate request":      `{"targetId":"label","request":` + string(request) + `,"request":` + string(request) + `}`,
				"unknown wrapper member": strings.TrimSuffix(valid, "}") + `,"unknown":true}`,
				"unknown nested member":  strings.Replace(valid, `"route":{`, `"route":{"unknown":true,`, 1),
				"unpaired surrogate":     strings.Replace(valid, `"conn-1"`, `"\ud800"`, 1),
				"invalid UTF8":           strings.Replace(valid, "conn-1", string([]byte{0xff}), 1),
				"empty label":            strings.Replace(valid, `"targetId":"label"`, `"targetId":""`, 1),
			}
			for name, raw := range cases {
				t.Run(name, func(t *testing.T) {
					err := json.Unmarshal([]byte(raw), wrapper.allocate())
					require.Error(t, err)
					assert.Equal(t, "INVALID_REQUEST", resource.ErrorCode(err))
				})
			}
		})
	}
}

func TestHostGetJSONRejectsDuplicateReference(t *testing.T) {
	request := grpcGetRequest()
	encoded, err := json.Marshal(request)
	require.NoError(t, err)
	reference, err := json.Marshal(request.Reference)
	require.NoError(t, err)
	raw := strings.Replace(string(encoded), `"reference":`+string(reference), `"reference":`+string(reference)+`,"reference":`+string(reference), 1)
	var decoded HostGetRequest
	err = json.Unmarshal([]byte(`{"targetId":"label","request":`+raw+`}`), &decoded)
	require.Error(t, err)
	assert.Equal(t, "INVALID_REQUEST", resource.ErrorCode(err))
}

func TestResolveReferenceJSONRejectsAmbiguousInput(t *testing.T) {
	valid := `{"route":{"connection":"conn-1"},"type":"objects","scope":[],"id":"opaque/雪","representation":"native"}`
	var request ResolveReferenceRequest
	require.NoError(t, json.Unmarshal([]byte(valid), &request))
	assert.Equal(t, "opaque/雪", request.ID)
	for name, raw := range map[string]string{
		"duplicate id":       strings.Replace(valid, `"id":"opaque/雪"`, `"id":"opaque/雪","id":"other"`, 1),
		"unknown member":     strings.TrimSuffix(valid, "}") + `,"unknown":true}`,
		"unpaired surrogate": strings.Replace(valid, "opaque/雪", `\ud800`, 1),
		"invalid UTF8":       strings.Replace(valid, "opaque/雪", string([]byte{0xff}), 1),
	} {
		t.Run(name, func(t *testing.T) {
			var decoded ResolveReferenceRequest
			err := json.Unmarshal([]byte(raw), &decoded)
			require.Error(t, err)
			assert.Equal(t, "INVALID_REQUEST", resource.ErrorCode(err))
		})
	}
}

func actionJSONBinding(t *testing.T, ctrl *controller) (*actions.Service, context.Context) {
	t.Helper()
	windows, open := newActionTestWindows(t.Context(), t, ctrl.RetireSourceOwner)
	return actions.NewService(ctrl, windows, nil, actions.NewHostCatalog()), open(1)
}

func TestActionListReturnsLosslessCatalogJSON(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	const minimum = "9007199254740993"
	catalogs := map[string][]sdkaction.Descriptor{
		"undeclared": nil,
		"empty":      {},
		"declared": {{
			ID: "inspect", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead,
			ParamsSchema: &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{
				"revision": {Type: sdkaction.SchemaInteger, Minimum: sdkaction.Number(minimum)},
			}},
		}},
		"invalid": {{ID: "inspect", Scope: sdkaction.ScopeInstance}},
	}
	changed := catalogs["declared"][0]
	changed.ParamsSchema = &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{
		"revision": {Type: sdkaction.SchemaInteger, Minimum: sdkaction.Number("9007199254740992")},
	}}
	catalogs["changed"] = []sdkaction.Descriptor{changed}
	registerActionTestPlugin(ctrl, "p1", &mockProvider{
		GetActionsFunc: func(_ context.Context, route resource.AccessRoute, _ string) ([]sdkaction.Descriptor, error) {
			return catalogs[route.Connection], nil
		},
	})
	binding, ctx := actionJSONBinding(t, ctrl)
	getActions := func(connection string) (string, error) {
		return binding.List(ctx, "p1", actions.CatalogRoute{Connection: connection}, "pods")
	}
	encoded, err := getActions("undeclared")
	require.NoError(t, err)
	require.Equal(t, "null", encoded)
	encoded, err = getActions("empty")
	require.NoError(t, err)
	require.Equal(t, "[]", encoded)

	encoded, err = getActions("declared")
	require.NoError(t, err)
	var decoded []sdkaction.Descriptor
	require.NoError(t, json.Unmarshal([]byte(encoded), &decoded))
	require.Len(t, decoded, 1)
	require.NotNil(t, decoded[0].ParamsSchema)
	bound := decoded[0].ParamsSchema.Properties["revision"].Minimum
	require.NotNil(t, bound)
	require.Equal(t, minimum, bound.String())

	selected, err := binding.Get(ctx, "p1", actions.CatalogRoute{Connection: "declared"}, "pods", "inspect")
	require.NoError(t, err)
	require.Contains(t, selected, `"minimum":`+minimum)
	var descriptor sdkaction.Descriptor
	require.NoError(t, json.Unmarshal([]byte(selected), &descriptor))
	require.Equal(t, decoded[0], descriptor)

	type pinnedDescriptor struct {
		Descriptor sdkaction.Descriptor `json:"descriptor"`
		Digest     string               `json:"digest"`
	}
	listPinned := func(connection string) ([]pinnedDescriptor, string) {
		t.Helper()
		wire, pinErr := binding.ListPinned(ctx, "p1", actions.CatalogRoute{Connection: connection}, "pods")
		require.NoError(t, pinErr)
		var pinned []pinnedDescriptor
		require.NoError(t, json.Unmarshal([]byte(wire), &pinned))
		return pinned, wire
	}
	pinned, wire := listPinned("declared")
	require.Contains(t, wire, `"minimum":`+minimum)
	require.Len(t, pinned, 1)
	require.Equal(t, decoded[0], pinned[0].Descriptor)
	digest, err := sdkaction.DescriptorDigest(descriptor)
	require.NoError(t, err)
	require.Equal(t, digest, pinned[0].Digest)

	changedPin, _ := listPinned("changed")
	require.Len(t, changedPin, 1)
	require.NotEqual(t, pinned[0].Digest, changedPin[0].Digest, "a schema-only edit invalidates the pin")
	_, empty := listPinned("undeclared")
	require.Equal(t, "[]", empty)

	encoded, err = getActions("invalid")
	require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)
	require.Empty(t, encoded)
}

func TestActionDiscoveryRejectsOverdeepDescriptorJSON(t *testing.T) {
	catalogAtDepth := func(arrays int) []sdkaction.Descriptor {
		item := sdkaction.SchemaProperty{Type: sdkaction.SchemaString}
		for range arrays {
			item = sdkaction.SchemaProperty{Type: sdkaction.SchemaArray, Items: new(item)}
		}
		return []sdkaction.Descriptor{{
			ID: "inspect", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead,
			ParamsSchema: &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{"nested": item}},
		}}
	}
	// The catalog, descriptor, schema, properties and string assertion use
	// the remainder of the depth budget beyond the nested array assertions.
	atLimit := append(catalogAtDepth(resource.MaxValueDepth-5), sdkaction.Descriptor{
		ID: "inspect-other", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead,
	})
	overLimit := catalogAtDepth(resource.MaxValueDepth)
	ctrl, _ := newTestControllerWithEmitter(t)
	registerActionTestPlugin(ctrl, "p1", &mockProvider{
		GetActionsFunc: func(_ context.Context, route resource.AccessRoute, _ string) ([]sdkaction.Descriptor, error) {
			if route.Connection == "at-limit" {
				return atLimit, nil
			}
			return overLimit, nil
		},
	})
	binding, ctx := actionJSONBinding(t, ctrl)
	limitedRoute := actions.CatalogRoute{Connection: "at-limit"}
	original, err := binding.List(ctx, "p1", limitedRoute, "pods")
	require.NoError(t, err)
	projected, err := binding.ListPinned(ctx, "p1", limitedRoute, "pods")
	require.NoError(t, err, "host projection metadata must not consume the descriptor's depth budget")
	var pins []struct {
		Descriptor json.RawMessage `json:"descriptor"`
	}
	require.NoError(t, json.Unmarshal([]byte(projected), &pins))
	var descriptors []json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(original), &descriptors))
	require.Len(t, pins, 2)
	require.Len(t, descriptors, len(pins))
	for i, pin := range pins {
		require.JSONEq(t, string(descriptors[i]), string(pin.Descriptor))
	}

	route := resource.AccessRoute{Connection: "conn-1"}
	_, err = ctrl.GetActions(testInvocationContext(), "p1", route, "pods")
	require.NoError(t, err, "fixture must pass typed catalog admission")

	catalogRoute := actions.CatalogRoute{Connection: route.Connection, Owner: ""}
	encoded, err := binding.List(ctx, "p1", catalogRoute, "pods")
	require.Equal(t, "RESOURCE_LIMIT", requireAppError(t, err).Code)
	require.Empty(t, encoded)
	encoded, err = binding.ListPinned(ctx, "p1", catalogRoute, "pods")
	require.Equal(t, "RESOURCE_LIMIT", requireAppError(t, err).Code)
	require.Empty(t, encoded)
	encoded, err = binding.Get(ctx, "p1", catalogRoute, "pods", "inspect")
	require.Equal(t, "RESOURCE_LIMIT", requireAppError(t, err).Code)
	require.Empty(t, encoded)
}

func TestActionRunRejectsLegacyAndAmbiguousMetadata(t *testing.T) {
	const descriptorJSON = `{"id":"restart","label":"Restart","scope":"instance","streaming":false,"effect":"write","paramsSchema":{"type":"object","properties":{"revision":{"type":"integer","minimum":9007199254740993}},"required":["revision"],"additionalProperties":false}}`
	var descriptor sdkaction.Descriptor
	require.NoError(t, json.Unmarshal([]byte(descriptorJSON), &descriptor))
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	dispatches := 0
	registerActionTestPlugin(ctrl, "p1", &mockProvider{
		GetActionsFunc: func(context.Context, resource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
			return []sdkaction.Descriptor{descriptor}, nil
		},
		ActionFunc: func(_ context.Context, request resource.ActionRequest) (resource.Value, error) {
			dispatches++
			return request.Input.Map["revision"], nil
		},
	})
	binding, ctx := actionJSONBinding(t, ctrl)
	request := admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "restart")
	request.Input = resource.Value{Kind: "map", Map: map[string]resource.Value{
		"revision": {Kind: "int64", Int: "9007199254740993"},
	}}
	encoded, err := json.Marshal(request)
	require.NoError(t, err)
	base := strings.TrimSuffix(string(encoded), "}") + `,"expectedDescriptor":`
	result, err := binding.Run(ctx, "p1", "unary", base+descriptorJSON+"}")
	require.NoError(t, err)
	require.NotNil(t, result.Value)
	require.Equal(t, "9007199254740993", result.Value.Int)

	for _, test := range []struct{ name, encoded string }{
		{"legacy dangerous flag", base + strings.Replace(descriptorJSON, `"effect":"write",`, `"effect":"write","dangerous":false,`, 1)},
		{"missing effect", base + strings.Replace(descriptorJSON, `"effect":"write",`, "", 1)},
		{"implicit object root", base + strings.Replace(descriptorJSON, `"type":"object",`, "", 1)},
		{"nested default", base + strings.Replace(descriptorJSON, `"type":"integer",`, `"type":"integer","default":0,`, 1)},
		{"duplicate nested assertion", base + strings.Replace(descriptorJSON, `"type":"integer",`, `"type":"integer","type":"integer",`, 1)},
		{"below exact minimum", strings.Replace(base, "9007199254740993", "9007199254740992", 1) + descriptorJSON},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, actionErr := binding.Run(ctx, "p1", "unary", test.encoded+"}")
			require.Equal(t, "INVALID_REQUEST", requireAppError(t, actionErr).Code)
			require.Equal(t, 1, dispatches, "rejected requests must not reach the provider")
		})
	}
}

func TestMutationBindingRequiresExactWindowDespiteReadFallback(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := finiteTestProvider("native")
	dispatches := 0
	mutate := provider.MutateFunc
	provider.MutateFunc = func(ctx context.Context, request resource.MutationRequest) (resource.Record, error) {
		dispatches++
		return mutate(ctx, request)
	}
	registerMockPlugin(ctrl, "p1", provider)
	windows, open := newActionTestWindows(t.Context(), t, ctrl.RetireSourceOwner)
	exact := open(1)
	fallback := invocation.HostContext(context.WithValue(t.Context(), application.WindowKey, exact.Value(application.WindowKey)))
	wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: windows.WindowRealm, MutationWindows: windows}

	get := admittedGetRequest(t, ctrl, "p1", "conn-1", "pods", "pod-1")
	result, err := wrapper.Get(fallback, "p1", get)
	require.NoError(t, err)
	require.Equal(t, get.Request.Reference, result.Record.Reference)

	encoded := encodeActionBaselineWails(t, resource.MutationRequest{
		Route: get.Request.Route, Reference: get.Request.Reference, Operation: "update", Input: resource.Value{Kind: "null"},
	})
	_, err = wrapper.Mutate(fallback, "p1", encoded)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	require.Zero(t, dispatches)

	record, err := wrapper.Mutate(exact, "p1", encoded)
	require.NoError(t, err)
	require.Equal(t, get.Request.Reference, record.Reference)
	require.Equal(t, 1, dispatches)
}
