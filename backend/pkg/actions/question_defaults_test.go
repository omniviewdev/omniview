package actions

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The question is what a person approves: it lists every parameter that runs, set by hand or filled from a default, and names each that
// is neither, for one object and for a batch. It lists nothing only for an action that takes no parameters.
func TestTheQuestionListsEveryParameterThatRuns(t *testing.T) {
	properties := map[string]sdkaction.SchemaProperty{
		"force": {Type: "boolean", Title: "Force deletion", Default: json.RawMessage(`false`)},
		"grace": {Type: "integer", Default: json.RawMessage(`30`)},
		"note":  {Type: "string"},
	}
	forced := resourcev2.Value{Kind: "bool", Bool: true}
	zero := resourcev2.Value{Kind: "int64", Int: "0"}
	rollback := resourcev2.Value{Kind: "string", String: "rollback"}
	defaults := []access.Given{{Name: "force", Value: "false", Default: true, Label: "Force deletion"}, {Name: "grace", Value: "30", Default: true}}
	unset := access.Given{Name: "note", Unset: true}
	for _, tc := range []struct {
		name       string
		properties map[string]sdkaction.SchemaProperty
		input      map[string]resourcev2.Value
		want       []access.Given
	}{
		{"none set", properties, map[string]resourcev2.Value{}, []access.Given{defaults[0], defaults[1], unset}},
		{"some set", properties, map[string]resourcev2.Value{"grace": zero, "note": rollback}, []access.Given{
			{Name: "grace", Value: "0"}, {Name: "note", Value: "rollback"}, defaults[0],
		}},
		{"all set", properties, map[string]resourcev2.Value{"force": forced, "grace": zero, "note": rollback}, []access.Given{
			{Name: "force", Value: "true", Label: "Force deletion"}, {Name: "grace", Value: "0"}, {Name: "note", Value: "rollback"},
		}},
		// The plugin picks its own value: that is not "none".
		{"parameters and nothing for any", map[string]sdkaction.SchemaProperty{"note": {Type: "string"}}, map[string]resourcev2.Value{}, []access.Given{unset}},
		{"no parameters", map[string]sdkaction.SchemaProperty{}, map[string]resourcev2.Value{}, nil},
	} {
		f := newRegistryFixture(t, 1, 1)
		requireActionConsent(f, false, sdkaction.EffectWrite)
		descriptor := f.list[0]
		descriptor.ParamsSchema = &sdkaction.Schema{Properties: tc.properties, AdditionalProperties: new(false)}
		request := pipelineGuardRequest(f)
		request.ExpectedDescriptor, request.Input = &descriptor, resourcev2.Value{Kind: "map", Map: tc.input}
		require.NoError(t, sdkaction.ValidateCatalog([]sdkaction.Descriptor{descriptor}), tc.name)

		action := preparedAction{Request: request, Type: f.catalog.Resource.Types[0]}
		action.source = f.source(t.Context())
		single, err := actionConfirmation(&action, TargetOfRequest("alpha", request).Invocation(request.Action), 1)
		require.NoError(t, err, tc.name)
		require.Equal(t, tc.want, single.Parameters, "one object: %s", tc.name)
		// What runs is what was sent: nothing is filled into it.
		require.NotContains(t, single.ArgumentsJSON, `"grace":{"kind":"int64","value":"30"}`, tc.name)

		requests := newBulkTestFixture(t, 2, false, nil).input.Requests
		for i := range requests {
			requests[i].ExpectedDescriptor, requests[i].Input = &descriptor, request.Input
		}
		batch, err := bulkConfirmation(TargetOfRequest("alpha", requests[0]).Invocation(requests[0].Action), Stamp{Generation: t.Context()}, "", "Widget", requests, nil)
		require.NoError(t, err, tc.name)
		require.Equal(t, tc.want, batch.Parameters, "a batch: %s", tc.name)

		// An action that takes none is told apart on the wire from one whose parameters are listed.
		encoded, err := json.Marshal(single)
		require.NoError(t, err)
		require.Equal(t, tc.want != nil, jsonHas(t, encoded, "parameters"), tc.name)
	}
}

func jsonHas(t *testing.T, encoded []byte, member string) bool {
	t.Helper()
	var members map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(encoded, &members))
	_, ok := members[member]
	return ok
}

// Each entry names one parameter and no other, and a default under an object is called by its own schema's title.
func TestTheQuestionNamesEachNestedParameterApart(t *testing.T) {
	stated := func(title, value string) sdkaction.SchemaProperty {
		return sdkaction.SchemaProperty{Type: "string", Title: title, Default: json.RawMessage(value)}
	}
	descriptor := &sdkaction.Descriptor{ParamsSchema: &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{
		"config":      {Type: "object", Properties: map[string]sdkaction.SchemaProperty{"mode": stated("Mode", `"fast"`), "a.b": stated("", `"x"`), "retries": {Type: "integer", Title: "Retries"}}},
		"timeout":     {Type: "integer"},
		"config.mode": stated("Literal", `"slow"`),
		"list":        {Type: "array", Items: &sdkaction.SchemaProperty{Type: "object", Properties: map[string]sdkaction.SchemaProperty{"size": stated("Size", `"big"`)}}},
		`q"[0]`:       stated("", `"y"`),
	}}}
	empty := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}
	parameters, err := QuestionParameters(descriptor, resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"config": empty, "list": {Kind: "list", List: []resourcev2.Value{empty}},
	}})
	require.NoError(t, err)
	named := map[string]string{}
	for _, parameter := range parameters {
		_, twice := named[parameter.Name]
		require.False(t, twice, parameter.Name)
		named[parameter.Name] = parameter.Label
	}
	require.Equal(t, map[string]string{
		"config": "", "config.mode": "Mode", `config["a.b"]`: "", `["config.mode"]`: "Literal", "list": "", "list[0].size": "Size", `["q\"[0]"]`: "",
		"config.retries": "Retries", "timeout": "",
	}, named)

	// An input of null sends nothing: what has no default is still named.
	parameters, err = QuestionParameters(&sdkaction.Descriptor{ParamsSchema: &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{"timeout": {Type: "integer"}}}},
		resourcev2.Value{Kind: "null"})
	require.NoError(t, err)
	require.Equal(t, []access.Given{{Name: "timeout", Unset: true}}, parameters)
}
