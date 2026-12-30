package mcprelay

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// requireUnasked waits for the reply of a call and fails if a person is asked about it first.
func requireUnasked(t *testing.T, h *harness, done <-chan relayToolReply) (string, bool) {
	t.Helper()
	select {
	case shown := <-h.presenter.shown:
		shown.decide <- false
		t.Fatalf("a person was asked about %q", shown.request.Target.Action)
		return "", false
	case reply := <-done:
		return toolText(t, reply.result, reply.err)
	}
}

func wantHiddenRefusal(path string) string {
	return "INVALID_REQUEST: " + path + ` holds "[REDACTED]", which stands for a value the host does not show. Nothing was sent. ` +
		"An update replaces the whole object, so a field left out is removed. Ask the person for the value. " +
		"If the text really holds this word, the person writes it in their own window."
}

// An action is read or written only once it is known which it is: only one that writes is refused, before anyone is asked
// about it. The question about the group, which a person can waive, comes before the action is known.
func TestAnActionIsRefusedForThePlaceholderOnlyWhenItWrites(t *testing.T) {
	const group = "fixture_resource_action"
	for _, effect := range []sdkaction.Effect{sdkaction.EffectRead, sdkaction.EffectDestructive} {
		t.Run(string(effect), func(t *testing.T) {
			h := newHarness(t)
			controller, source := generatedController(t)
			source.actions = true
			descriptor := groupChangeDescriptor()
			descriptor.Effect = effect
			if effect == sdkaction.EffectRead {
				descriptor.Confirmation = nil
			}
			source.actionDescriptors = []sdkaction.Descriptor{descriptor}
			service := &recordingService{laneService: newLaneService(t, controller), body: resourcev2.Value{Kind: "string", String: "done"}, sent: nil}
			serveResources(h, service, service)
			require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, group, ToolOverride{Enabled: new(true), Confirm: new(false)}))
			action := findGenerated(t, laneTools(t, service, ResourceReaders{}), "route-a", opResourceAction)
			session := h.connect(t, nil)
			done := asyncRelayTool(t.Context(), session, &mcp.CallToolParams{Name: group, Arguments: map[string]any{
				"connection_id": "route-a", "operation": "action", "resource_type": action.Resource.Type, "action": "clean",
				"arguments": map[string]any{"input": map[string]any{"kind": "map", "value": map[string]any{"label": map[string]any{"kind": "string", "value": "[REDACTED]"}}}},
			}})
			reply, failed := requireUnasked(t, h, done)
			if effect == sdkaction.EffectRead {
				require.False(t, failed, reply)
				return
			}
			require.True(t, failed)
			require.Equal(t, wantHiddenRefusal("/arguments/input/label"), reply)
		})
	}
}

// Text that only starts like a document is text.
func TestATextThatStartsLikeADocumentIsNotReadAsOne(t *testing.T) {
	h := newHarness(t)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, changeToolName, ToolOverride{Enabled: new(true)}))
	session := h.connect(t, nil)
	call := changeToolCall("prod", `["REDACTED"] is how YAML reads it`)
	result, err := h.presenter.call(t.Context(), t, session, call, true)
	reply, failed := toolText(t, result, err)
	require.False(t, failed, reply)
	require.Equal(t, 1, h.hub.callCount())
}

// serveResources makes the relay serve the resources of one connection from service.
func serveResources(h *harness, service resource.Service, observer catalogObserver) {
	h.relay.Catalog().Wait() // The fill reads the connections of a relay that listens.
	h.relay.connections = &laneHTTPConnections{
		fakeConnections: &fakeConnections{Service: service, connections: map[string][]sdktypes.Connection{"fixture": {{ID: "route-a", Name: "Fixture"}}}},
		observer:        observer,
	}
	h.relay.resync()
}

// An agent reads an object with its credentials hidden. Sending that back would store the placeholder over the value.
func TestAResourceWriteThatHoldsThePlaceholderIsRefusedBeforeAnyoneIsAsked(t *testing.T) {
	tagged := func(kind string, value any) map[string]any { return map[string]any{"kind": kind, "value": value} }
	mapOf := func(members map[string]any) map[string]any { return tagged("map", members) }
	text := func(value string) map[string]any { return tagged("string", value) }
	for _, tc := range []struct {
		name, operation, path string
		input                 map[string]any
	}{
		{
			name: "a value under a list", operation: "update", path: "/arguments/input/spec/volumes/0/source/secretName",
			input: mapOf(map[string]any{"spec": mapOf(map[string]any{"volumes": tagged("list", []any{
				mapOf(map[string]any{"source": mapOf(map[string]any{"secretName": text("[REDACTED]")})}),
			})})}),
		},
		{
			name: "a part of a text", operation: "create", path: "/arguments/input/url",
			input: mapOf(map[string]any{"url": text("https://[REDACTED]@example.test")}),
		},
		{
			name: "a key", operation: "update", path: "/arguments/input/data/[REDACTED]",
			input: mapOf(map[string]any{"data": mapOf(map[string]any{"[REDACTED]": text("x")})}),
		},
		{
			name: "a key that cannot be shown", operation: "update", path: "a field",
			input: mapOf(map[string]any{"a\u202eb": text("[REDACTED]")}),
		},
		{
			name: "the base64 of it", operation: "update", path: "/arguments/input/data/dsn",
			input: mapOf(map[string]any{"data": mapOf(map[string]any{"dsn": text("W1JFREFDVEVEXQ==")})}),
		},
		{
			name: "what YAML makes of it unquoted", operation: "update", path: "/arguments/input/data/dsn",
			input: mapOf(map[string]any{"data": mapOf(map[string]any{"dsn": tagged("list", []any{text("REDACTED")})})}),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			controller, source := generatedController(t)
			source.writes = true
			service := &mutationReplyService{laneService: newLaneService(t, controller), err: nil, requests: make(chan resourcev2.MutationRequest, 1)}
			serveResources(h, service, service)
			const group = "fixture_resource_write"
			require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, group, ToolOverride{Enabled: new(true), Confirm: new(true)}))
			mutation := findGenerated(t, laneTools(t, service, ResourceReaders{}), "route-a", opResourceMutate)
			session := h.connect(t, nil)
			done := asyncRelayTool(t.Context(), session, &mcp.CallToolParams{Name: group, Arguments: map[string]any{
				"connection_id": "route-a", "operation": tc.operation, "resource_type": mutation.Resource.Type,
				"arguments": map[string]any{"reference": laneReference(mutation, mutation.Resource.Type), "input": tc.input},
			}})
			reply, failed := requireUnasked(t, h, done)
			require.True(t, failed)
			require.Equal(t, wantHiddenRefusal(tc.path), reply)
			require.Empty(t, service.requests, "nothing reaches the plugin")
		})
	}
}

func TestAPluginActionThatHoldsThePlaceholderIsRefusedBeforeAnyoneIsAsked(t *testing.T) {
	h := newHarness(t)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, changeToolName, ToolOverride{Enabled: new(true), Confirm: new(true)}))
	session := h.connect(t, nil)
	for name, value := range map[string]string{
		"a text":               "keep [REDACTED]",
		"a document of JSON":   `{"data":{"dsn":"\u005bREDACTED]"}}`,
		"a document of YAML":   "data:\n  dsn: [REDACTED]\n",
		"a document in one":    `{"manifest":"{\"token\":\"\\u005bREDACTED]\"}"}`,
		"an escape of the key": `{"\u005bREDACTED]":1}`,
		"the base64 of it":     "W1JFREFDVEVEXQ==",
		"YAML read as a list":  `{"dsn":["REDACTED"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			reply, failed := requireUnasked(t, h, asyncRelayTool(t.Context(), session, changeToolCall("prod", value)))
			require.True(t, failed)
			require.Equal(t, wantHiddenRefusal("/name"), reply)
		})
	}
	require.Zero(t, h.hub.callCount())
}

const (
	hiddenKeyValue   = "c2VjcmV0LWtleQ=="
	hiddenDSNValue   = "cG9zdGdyZXM="
	hiddenPlainValue = "plain-value-two"
	hiddenLabelValue = "label-value-one"
	// A number that is looked for in whole replies has to be one that no random id or hash holds by chance: "4711" is a group
	// of a UUID, and four characters of a row's hash, often enough to fail a test that says it is withheld.
	hiddenNumber = "4711471147114711"
)

const (
	hiddenExtraValue = "extra-value-three"
	identityArea     = "area-of-the-item"
)

const sensitiveObject = `{
	"apiVersion": "v1", "kind": "Item", "type": "Opaque",
	"metadata": {"name": "item", "generateName": "item-", "uid": "uid-of-item", "resourceVersion": "812",
		"creationTimestamp": "2026-12-01T00:00:00Z", "area": "` + identityArea + `", "selfLink": "` + hiddenExtraValue + `",
		"labels": {"team": "` + hiddenLabelValue + `"},
		"annotations": {"copy": "{\"data\":{\"tls.key\":\"` + hiddenKeyValue + `\"}}"}},
	"data": {"tls.key": "` + hiddenKeyValue + `", "dsn": "` + hiddenDSNValue + `", "config.json": "e30="},
	"stringData": {"plain": "` + hiddenPlainValue + `"},
	"parts": [{"value": ` + hiddenNumber + `}, null]
}`

// recordingService answers every read and write of a resource with one object.
type recordingService struct {
	*laneService
	body resourcev2.Value
	// sent, when set, receives the writes.
	sent chan resourcev2.MutationRequest
}

func (s *recordingService) record() resourcev2.Record {
	record := generatedRecord(resourcev2.ReadTarget{Route: resourcev2.AccessRoute{Connection: "route-a"}, Provider: "fixture-native", Authority: "a", Type: "opaque/items"}, "item")
	record.Body = s.body
	record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "area", Value: identityArea}}
	return record
}

func (s *recordingService) hosted() viewdata.HostRecord {
	record := s.record()
	return viewdata.NewHostRecord("key", "address", "target", record, resourcev2.AccessRoute{Connection: "route-a"}, nil)
}

func (s *recordingService) Get(context.Context, string, resource.HostGetRequest) (viewdata.HostRecord, error) {
	return s.hosted(), nil
}

func (s *recordingService) Enumerate(context.Context, string, resource.HostEnumerateRequest) (resource.HostSourcePage, error) {
	var page resource.HostSourcePage
	page.Records = []viewdata.HostRecord{s.hosted()}
	page.SourcePage.Coverage, page.SourcePage.Count = s.record().Coverage, resourcev2.Count{Kind: "unknown", Value: nil}
	return page, nil
}

func (s *recordingService) NativeQuery(ctx context.Context, pluginID string, _ resource.HostNativeQueryRequest) (resource.HostSourcePage, error) {
	return s.Enumerate(ctx, pluginID, resource.HostEnumerateRequest{})
}

func (s *recordingService) Mutate(_ context.Context, _ string, request resourcev2.MutationRequest) (resourcev2.Record, error) {
	if s.sent != nil {
		s.sent <- request
	}
	return s.record(), nil
}

func (s *recordingService) Action(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error) {
	return s.body, nil
}

// requireSensitiveReply requires every name of sensitiveObject in the reply, and its values exactly when they are not withheld.
func requireSensitiveReply(t *testing.T, value any, withheld bool, call string) {
	t.Helper()
	const withheldSentence = "Agents may not read the values of this type: they are withheld."
	if operation, answered := value.(ResourceOperationResult); answered && operation.Value != nil {
		encoded, err := json.Marshal(value)
		require.NoError(t, err)
		require.Equal(t, withheld, strings.Contains(string(encoded), withheldSentence), "%s: an answer says that it is withheld", call)
	}
	requireSensitiveValues(t, value, withheld, call)
}

func requireSensitiveValues(t *testing.T, value any, withheld bool, call string) {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	reply := string(encoded)
	// An answer of an action is a value with no reference: of metadata it shows the fixed members only.
	operation, answered := value.(ResourceOperationResult)
	names := []string{"tls.key", "dsn", "config.json", "plain", "team", "copy", "Opaque", `"name":{"kind":"string","value":"item"}`, "uid-of-item", "812", "2026-12-01T00:00:00Z"}
	if !answered || operation.Record != nil {
		names = append(names, `"area":{"kind":"string","value":"`+identityArea+`"}`)
	}
	for _, name := range names {
		require.Contains(t, reply, name, call)
	}
	for _, held := range []string{hiddenKeyValue, hiddenDSNValue, hiddenPlainValue, hiddenLabelValue, hiddenNumber, hiddenExtraValue} {
		if withheld {
			require.NotContains(t, reply, held, call)
		} else {
			require.Contains(t, reply, held, "a type that agents may read is sent as it is: %s", call)
		}
	}
}

// A type that agents may not read leaves for an agent with its names and no value, whatever a value is called.
func TestAnObjectOfASensitiveTypeLeavesForAnAgentWithoutItsValues(t *testing.T) {
	body, err := resourcev2.JSONToValue([]byte(sensitiveObject))
	require.NoError(t, err)
	for _, declared := range agentValueCases() {
		controller, source := generatedController(t)
		source.gets, source.writes, source.actions = true, true, true
		source.actionDescriptors = append(source.actionDescriptors, groupChangeDescriptor())
		source.history, source.agentValues = declared.history, declared.values
		service := &recordingService{laneService: newLaneService(t, controller), body: body, sent: nil}
		tools := laneTools(t, service, ResourceReaders{})
		for _, tc := range []struct {
			operation string
			args      func(ToolInfo) map[string]any
		}{
			{operation: opGet, args: func(tool ToolInfo) map[string]any {
				return map[string]any{"reference": laneReference(tool, tool.Resource.Type)}
			}},
			{operation: "resource.Enumerate", args: func(ToolInfo) map[string]any { return map[string]any{"limit": 1} }},
			{operation: opResourceMutate, args: func(tool ToolInfo) map[string]any {
				return map[string]any{"reference": laneReference(tool, tool.Resource.Type), "input": map[string]any{"kind": "map", "value": map[string]any{}}}
			}},
			{operation: opResourceAction, args: func(ToolInfo) map[string]any {
				return map[string]any{"input": map[string]any{"kind": "map", "value": map[string]any{"label": map[string]any{"kind": "string", "value": "x"}}}}
			}},
		} {
			tool := findGenerated(t, tools, "route-a", tc.operation)
			value, callErr := laneCall(t, service, tool, tc.args(tool))
			require.NoError(t, callErr, tc.operation)
			requireSensitiveReply(t, value, declared.withheld, declared.name+": "+tc.operation)
		}
		if !declared.withheld {
			continue
		}
		// A tool of several types reads the declaration of the type that the call names.
		tool := findGenerated(t, tools, "route-a", opGet)
		binding := *tool.Resource
		binding.Types = map[string]RouteType{binding.Type: {Descriptor: binding.Descriptor, Target: binding.Target}}
		binding.Descriptor.History, binding.Descriptor.AgentValues = nil, resourcev2.AgentValuesUnset
		tool.Resource = &binding
		value, callErr := laneCall(t, service, tool, map[string]any{"reference": laneReference(tool, binding.Type)})
		require.NoError(t, callErr)
		requireSensitiveReply(t, value, true, declared.name+": a tool of several types")
	}
}
