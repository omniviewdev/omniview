package mcprelay

import (
	"encoding/json"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// querySchema is the arguments of a query with a rule of each kind that the tools of a catalog have.
func querySchema() map[string]any {
	return map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"connection_id", "query"},
		"properties": map[string]any{
			"connection_id": map[string]any{"type": "string"},
			"query": actions.MCPTaggedSchema(&sdkaction.Schema{
				Properties: map[string]sdkaction.SchemaProperty{
					"labelSelector": {Type: sdkaction.SchemaString, MinLength: new(uint64(3))},
					"mode":          {Type: sdkaction.SchemaString, Enum: []string{"fast", "slow"}},
					"limit":         {Type: sdkaction.SchemaInteger},
					"names":         {Type: sdkaction.SchemaArray, Items: &sdkaction.SchemaProperty{Type: sdkaction.SchemaString}},
				},
				Required: []string{"labelSelector"}, AdditionalProperties: new(false),
			}),
			"scope": map[string]any{"type": "array", "minItems": 1, "maxItems": 2, "items": map[string]any{"type": "string"}},
			"tags":  map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
		},
	}
}

const sentMark = "SENT-VALUE"

// A refusal says where the arguments differ from the schema and what is expected there, for each kind of rule, and never what was sent.
func TestARefusalNamesThePlaceAndNotWhatWasSent(t *testing.T) {
	text := func(value string) string { return `{"kind":"string","value":"` + value + `"}` }
	query := func(members string) string { return `{"query":{"kind":"map","value":{` + members + `}}}` }
	for name, tc := range map[string]struct{ arguments, says string }{
		"nothing at all":            {`{}`, "arguments: missing query"},
		"an unknown name":           {`{"query":{"kind":"map","value":{"labelSelector":` + text("abc") + `}},"SENT-VALUE":1}`, "arguments: a name that is not known, expected of query, scope, tags"},
		"a text for an object":      {`{"query":"SENT-VALUE"}`, "arguments.query: expected object"},
		"no kind":                   {`{"query":{"labelSelector":"SENT-VALUE"}}`, "arguments.query: missing kind, value"},
		"another kind":              {`{"query":{"kind":"SENT-VALUE","value":{}}}`, `arguments.query.kind: expected "map"`},
		"a member that is missing":  {query(`"mode":` + text("fast")), "arguments.query.value: missing labelSelector"},
		"a member not in an object": {query(`"labelSelector":"SENT-VALUE"`), "arguments.query.value.labelSelector: expected object"},
		"not of the values":         {query(`"labelSelector":` + text("abc") + `,"mode":` + text(sentMark)), `arguments.query.value.mode.value: expected one of "fast", "slow"`},
		"too short":                 {query(`"labelSelector":` + text("a")), "arguments.query.value.labelSelector.value: expected at least 3 characters"},
		"no kind of a number":       {query(`"labelSelector":` + text("abc") + `,"limit":` + text(sentMark)), `arguments.query.value.limit.kind: expected one of "int64", "uint64", "double"`},
		"not a number":              {query(`"labelSelector":` + text("abc") + `,"limit":{"kind":"uint64","value":"SENT-VALUE"}`), "arguments.query.value.limit.value: expected text of the form ^(0|[1-9][0-9]*)$"},
		"a number of another type":  {query(`"labelSelector":` + text("abc") + `,"limit":{"kind":"int64","value":7}`), "arguments.query.value.limit.value: expected string"},
		"in a list":                 {query(`"labelSelector":` + text("abc") + `,"names":{"kind":"list","value":[` + text("a") + `,"SENT-VALUE"]}`), "arguments.query.value.names.value[1]: expected object"},
		"too few":                   {`{"query":{"kind":"map","value":{"labelSelector":` + text("abc") + `}},"scope":[]}`, "arguments.scope: expected at least 1 entries"},
		"too many":                  {`{"query":{"kind":"map","value":{"labelSelector":` + text("abc") + `}},"scope":["a","b","SENT-VALUE"]}`, "arguments.scope: expected at most 2 entries"},
		"under a name of its own":   {`{"query":{"kind":"map","value":{"labelSelector":` + text("abc") + `}},"tags":{"SENT-VALUE":1}}`, "arguments.tags.*: expected string"},
	} {
		t.Run(name, func(t *testing.T) {
			tool := ToolInfo{
				MCPName: "native", PluginID: "alpha", Status: StatusOK, InputSchema: querySchema(),
				Resource: &ResourceBinding{PluginID: "alpha", Type: "pods", Operation: "resource.NativeQuery", Language: "labels", Route: resourcev2.AccessRoute{Connection: "one"}},
			}
			raw := []byte(`{"operation":"native_query","resource_type":"pods","language":"labels","arguments":` + tc.arguments + `}`)
			op, err := resourceGroupSelectedOperation("read", raw)
			require.NoError(t, err)
			_, _, err = resolveResourceGroupTool(op, "alpha", "one", raw, []ToolInfo{tool})
			require.EqualError(t, err, "arguments do not match live resource schema: "+echoed("alpha", tc.says))
			require.NotContains(t, err.Error(), sentMark)
		})
	}
}

// What the walk finds nothing in is refused all the same, with the sentence alone: the schema decides, and not the walk.
func TestAShapeThatTheWalkCannotNameIsRefused(t *testing.T) {
	encoded, err := json.Marshal(map[string]any{"type": "object", "not": map[string]any{"required": []string{"a"}}})
	require.NoError(t, err)
	var schema jsonschema.Schema
	require.NoError(t, json.Unmarshal(encoded, &schema))
	require.EqualError(t, shapeRefusal("alpha", resourceShapeRefused, &schema, map[string]any{"a": sentMark}), "arguments do not match live resource schema")
}

// A language that the type does not have is refused with those that it has.
func TestAnUnknownLanguageIsRefusedWithTheKnownOnes(t *testing.T) {
	tool := func(connection, typ, language string) ToolInfo {
		return ToolInfo{PluginID: "alpha", Status: StatusOK, InputSchema: querySchema(), Resource: &ResourceBinding{
			PluginID: "alpha", Type: typ, Operation: "resource.NativeQuery", Language: language, Route: resourcev2.AccessRoute{Connection: connection},
		}}
	}
	catalog := []ToolInfo{tool("one", "pods", "labels"), tool("one", "pods", "fields"), tool("one", "nodes", "other"), tool("two", "pods", "elsewhere")}
	raw := []byte(`{"operation":"native_query","resource_type":"pods","language":"SENT-VALUE","arguments":{}}`)
	op, err := resourceGroupSelectedOperation("read", raw)
	require.NoError(t, err)
	_, _, err = resolveResourceGroupTool(op, "alpha", "one", raw, catalog)
	require.EqualError(t, err, "language must be one of: "+echoed("alpha", "labels, fields"))
}

// The catalogue answers each operation of a type in full, at the least size too, where the list of the type has no schemas.
func TestTheCatalogAnswersEachOperationInFull(t *testing.T) {
	ctx := sizedContext(agentout.MinPersonBytes)
	descriptors := someDescriptors(3000, "d")
	operations := []catalogRequest{
		{resourceType: "type-7", operation: "get"}, {resourceType: "type-7", operation: "enumerate"}, {resourceType: "type-7", operation: "create"},
		{resourceType: "type-7", operation: "native_query", language: "labels"}, {resourceType: "type-7", operation: "native_query", language: "fields"},
	}
	for _, want := range operations {
		for _, typ := range []string{"type-7", "type-8"} {
			descriptors = append(descriptors, resourceGroupDescriptor{Name: "fixture-plugin_resource_read", ResourceType: typ, Operation: want.operation, Language: want.language, InputSchema: querySchema()})
		}
	}
	answers := func(want catalogRequest) catalogAnswer {
		result, err := catalogResult(ctx, fixtureName, "conn-1", want, descriptors)
		require.NoError(t, err)
		require.LessOrEqual(t, wireSize(t, result), agentout.MinPersonBytes)
		return catalogAnswerOf(t, result)
	}
	for _, want := range operations {
		answer := answers(want)
		require.Len(t, answer.Tools, 1, "%s %s", want.operation, want.language)
		require.Equal(t, "type-7", answer.Tools[0].ResourceType)
		require.NotNil(t, answer.Tools[0].InputSchema)
		require.Empty(t, answer.Compact)
	}
	require.Len(t, answers(catalogRequest{resourceType: "type-7", operation: "native_query"}).Tools, 2, "each language of it")

	// One that is of no type is answered without one.
	descriptors = append(descriptors, resourceGroupDescriptor{Name: "fixture-plugin_resource_discover", Operation: "scope_values", InputSchema: querySchema()})
	require.Len(t, answers(catalogRequest{operation: "scope_values"}).Tools, 1)
	require.NotEmpty(t, answers(catalogRequest{operation: "get"}).Cut, "more than one type has it")

	// The actions of a type are too many: they are listed without schemas, and go on.
	first := answers(catalogRequest{resourceType: "type-7", operation: "action"})
	require.NotEmpty(t, first.Next)
	require.Equal(t, askOneTool, first.Compact)
	require.NotEqual(t, first.Tools[0].Action, answers(catalogRequest{resourceType: "type-7", operation: "action", after: first.Next}).Tools[0].Action)

	for _, refused := range []struct {
		want catalogRequest
		says string
	}{
		{catalogRequest{resourceType: "type-7", operation: sentMark}, "Unknown operation. There are: action, create, enumerate, get, native_query."},
		{catalogRequest{operation: sentMark}, "Unknown operation. There are: action, create, enumerate, get, native_query, scope_values."},
		{catalogRequest{resourceType: "type-7", operation: "native_query", language: sentMark}, "Unknown language. There are: " + echoed(fixtureName, "fields, labels")},
		{catalogRequest{resourceType: "type-7", operation: "get", language: "labels"}, "The operation get takes no language."},
	} {
		result, err := catalogResult(ctx, fixtureName, "conn-1", refused.want, descriptors)
		require.NoError(t, err)
		require.True(t, result.IsError)
		require.Equal(t, refused.says, blockText(t, result.Content[0]))
	}
}

// What the short list says to pass is what the catalogue reads.
func TestTheCatalogReadsWhatItSaysToPass(t *testing.T) {
	require.Equal(t, catalogRequest{action: "restart", after: "k", operation: "native_query", language: "labels"},
		catalogArguments([]byte(`{"action":"restart","after":"k","operation":"native_query","language":"labels"}`)))
	require.Equal(t, catalogRequest{}, catalogArguments([]byte(`{"operation":7}`)))
	for _, argument := range []string{`{"operation":"<operation>"}`, `{"action":"<action id>"}`, `{"after":"<next>"}`} {
		require.Contains(t, askOneTool, argument)
	}
}
