package actions

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestTheQuestionSaysWhatTheActionUsesForWhatWasNotSent(t *testing.T) {
	ask := func(input map[string]resourcev2.Value) access.Confirmation {
		f := newRegistryFixture(t, 1, 1)
		requireActionConsent(f, false, sdkaction.EffectWrite)
		descriptor := f.list[0]
		descriptor.ParamsSchema = &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{
			"force": {Type: "boolean", Default: json.RawMessage(`false`)},
			"grace": {Type: "integer", Default: json.RawMessage(`30`)},
			"note":  {Type: "string"},
		}}
		request := pipelineGuardRequest(f)
		request.ExpectedDescriptor, request.Input = &descriptor, resourcev2.Value{Kind: "map", Map: input}
		require.NoError(t, sdkaction.ValidateCatalog([]sdkaction.Descriptor{descriptor}))
		action := preparedAction{Request: request, Type: f.catalog.Resource.Types[0]}
		action.source = f.source(t.Context())
		question, err := actionConfirmation(&action, TargetOfRequest("alpha", request).Invocation(request.Action), 1)
		require.NoError(t, err)
		// The input that runs is the one the person approved, without what the action fills in.
		return question
	}

	question := ask(map[string]resourcev2.Value{"note": {Kind: "string", String: "rollback"}})
	require.NotContains(t, question.ArgumentsJSON, "grace")
	require.Equal(t, []access.Given{
		{Name: "note", Value: "rollback"},
		{Name: "force", Value: "false", Default: true},
		{Name: "grace", Value: "30", Default: true},
	}, question.Parameters)

	// Where nothing is filled in, the question is what it was.
	require.Nil(t, ask(map[string]resourcev2.Value{"force": {Kind: "bool", Bool: true}, "grace": {Kind: "int64", Int: "1"}}).Parameters)
}
