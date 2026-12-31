package mcprelay

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A create that its plugin declares has facts that a person must read, and it can go on after the call. An agent has neither of the two yet, also where the
// declaration is of a later plugin.
func TestATypeWithWritesHasNoCreateYet(t *testing.T) {
	facts, err := json.Marshal(resourcev2.CreateFacts{Naming: resourcev2.NamedByEither, Overwrites: resourcev2.No, AnswersOnce: resourcev2.No})
	require.NoError(t, err)
	raw, err := json.Marshal(map[string]any{
		"reference": map[string]any{"address": map[string]any{"provider": "alpha", "authority": "one", "type": "widget", "scope": []any{}, "id": "db-1"}},
		"input":     resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}},
	})
	require.NoError(t, err)
	binding := func(verb string, writes ...resourcev2.WriteDeclaration) *ResourceBinding {
		return &ResourceBinding{PluginID: "alpha", Operation: opResourceMutate, Verb: verb, Types: map[string]RouteType{"widget": {
			Descriptor: resourcev2.ResourceType{Type: "widget", Writes: writes},
			Target:     resourcev2.ReadTarget{Provider: "alpha", Authority: "one", Type: "widget"},
		}}}
	}
	declared := resourcev2.WriteDeclaration{Verb: resourcev2.VerbCreate, Consent: facts}
	for name, one := range map[string]*ResourceBinding{
		"declared":       binding(resourcev2.VerbCreate, declared),
		"a later plugin": binding(resourcev2.VerbCreate, resourcev2.WriteDeclaration{Verb: resourcev2.VerbCreate, Consent: []byte(`{"later":"yes"}`)}),
	} {
		_, _, err = one.arguments(raw)
		require.EqualError(t, err, resourcev2.NewError(codeUnsupported, createInWindow).Error(), name)
	}
	_, _, err = binding(resourcev2.VerbCreate).arguments(raw)
	require.NoError(t, err, "a type that declares nothing keeps the create that agents have")
	_, _, err = binding("update", declared).arguments(raw)
	require.NoError(t, err, "only the create is taken away")
}

// Through the whole relay: an agent reads why, and nobody is asked.
func TestAnAgentReadsThatADeclaredCreateIsForTheWindow(t *testing.T) {
	facts, err := json.Marshal(resourcev2.CreateFacts{Naming: resourcev2.NamedByEither, Overwrites: resourcev2.No, AnswersOnce: resourcev2.No})
	require.NoError(t, err)
	_, object, write := newPinnedHarnessOf(t, "", resourcev2.WriteDeclaration{Verb: resourcev2.VerbCreate, Consent: facts})
	done := write("create", map[string]any{"input": resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}})
	require.Equal(t, "Agents cannot create this yet. Create it in the window.", refused(t, object, receiveRelay(t, done)))
}

func TestTheQuestionOfAnAgentsCreateIsOfACreate(t *testing.T) {
	h, _, write := newPinnedHarness(t)
	question := exactQuestion(t, h, write("create", map[string]any{"input": resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}}))
	asked := question.request
	question.decide <- false
	require.Equal(t, "write", asked.Effect, "nobody types a word for it")
	require.Equal(t, `Create Items "`+asked.Target.Object+`"?`, asked.Title)
	require.Contains(t, asked.TitleParts, access.TitlePart{Text: asked.Target.Object, Value: true})
	require.Equal(t, "Create", asked.Label)
	require.Empty(t, asked.Message)
	require.Equal(t, []access.Fact{{Label: "Not told", Values: []access.FactValue{{Text: "Not told by alpha: account, side effects, preview"}}}}, asked.Facts)
}
