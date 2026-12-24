package plugin

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extplace"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// heldResources answers as the resource controller does: its reading of the resource at a key of a connection, and each
// label test of it.
type heldResources struct {
	answers resource.ShownAnswers
	labels  resource.LabelAnswer
	asked   []string
}

func (h *heldResources) ReadShown(_ context.Context, plugin, connection, key string, tests []resource.LabelTest) (resource.ShownAnswers, error) {
	h.asked = append(h.asked, plugin+" "+connection+" "+key)
	answers := h.answers
	for range tests {
		answers.Labels = append(answers.Labels, h.labels)
	}
	return answers, nil
}

func (h *heldResources) HeldType(_, _, typ string) (resourcev2.ResourceType, bool) {
	if typ != "v1/widgets" {
		return resourcev2.ResourceType{}, false
	}
	return resourcev2.ResourceType{Type: typ, DisplayName: "Widget"}, true
}

// A command of a resource's menu is asked for what the host itself reads of the resource: the facts are held to that
// reading, the type and label tests of the offer are tested again, and the question names it by the host's name.
func TestACommandOfAResourceIsHeldToWhatTheHostReadsOfIt(t *testing.T) {
	entry, ok := extplace.Lookup("resource-item")
	require.True(t, ok)
	uid := "uid-1"
	shown := func() *resource.ShownResource {
		return &resource.ShownResource{
			Reference: resourcev2.ResourceReference{
				Address:     resourcev2.ResourceAddress{Provider: "acme", Authority: "a1", Type: "v1/widgets", ID: "w1"},
				Incarnation: &uid,
			},
			Name: "Wheel", Scope: []string{"region=north"}, Version: "v1",
		}
	}
	pm, request, _ := hostCommandPlugin(t, entry, func(offer map[string]any) {
		offer["requests"] = []string{"plugin", "connection", "resourceType", "resourceKey", "provider", "type", "id", "name", "scope", "version"}
	},
		map[string]any{"type": []any{map[string]any{"provider": "acme", "type": "v1/*"}}},
		map[string]any{"label": "app", "equals": "web"},
	)
	input := map[string]string{
		"plugin": `"owner"`, "connection": `"west"`, "resourceType": `"type:acme/v1/widgets"`, "resourceKey": `"the key"`,
		"provider": `"acme"`, "type": `"v1/widgets"`, "id": `"w1"`, "name": `"Wheel"`, "scope": `["region=north"]`, "version": `"v1"`,
	}
	request.Input = map[string]json.RawMessage{}
	for field, value := range input {
		request.Input[field] = json.RawMessage(value)
	}
	request.Target = actions.CommandTarget{
		Subject: "owner", ScopeKey: uid, Connection: "west", Label: "another name",
		Resource: &actions.CommandResource{Plugin: "owner", Key: "the key"},
	}
	held := &heldResources{answers: resource.ShownAnswers{Resource: shown()}, labels: resource.LabelYes}
	pm.resources = held

	contract, ok := pm.ResolveExtensionCommand(t.Context(), request)
	require.True(t, ok)
	require.Equal(t, "Wheel", contract.TargetLabel)
	require.Equal(t, []string{"owner west the key"}, held.asked)

	for name, change := range map[string]func(*actions.CommandRequest, *heldResources){
		"no resource is named":             func(r *actions.CommandRequest, _ *heldResources) { r.Target.Resource = nil },
		"no connection":                    func(r *actions.CommandRequest, _ *heldResources) { r.Target.Connection = "" },
		"the host holds nothing of it":     func(_ *actions.CommandRequest, h *heldResources) { h.answers.Resource = nil },
		"another object stands at the key": func(r *actions.CommandRequest, _ *heldResources) { r.Target.ScopeKey = "uid-0" },
		"a fact of another object":         func(r *actions.CommandRequest, _ *heldResources) { r.Input["id"] = json.RawMessage(`"w2"`) },
		"a name of the window's":           func(r *actions.CommandRequest, _ *heldResources) { r.Input["name"] = json.RawMessage(`"Gear"`) },
		"a scope of the window's":          func(r *actions.CommandRequest, _ *heldResources) { r.Input["scope"] = json.RawMessage(`[]`) },
		"another plugin in the facts":      func(r *actions.CommandRequest, _ *heldResources) { r.Input["plugin"] = json.RawMessage(`"other"`) },
		"a type that the offer does not test": func(_ *actions.CommandRequest, h *heldResources) {
			h.answers.Resource.Reference.Address.Type = "v2/widgets"
		},
		"a label that is not there": func(_ *actions.CommandRequest, h *heldResources) { h.labels = resource.LabelNo },
		"a label that is not known": func(_ *actions.CommandRequest, h *heldResources) { h.labels = resource.LabelUnknown },
	} {
		t.Run(name, func(t *testing.T) {
			changed := request
			changed.Input = map[string]json.RawMessage{}
			for field, value := range request.Input {
				changed.Input[field] = value
			}
			reading := &heldResources{answers: resource.ShownAnswers{Resource: shown()}, labels: resource.LabelYes}
			change(&changed, reading)
			pm.resources = reading
			_, resolved := pm.ResolveExtensionCommand(t.Context(), changed)
			require.False(t, resolved)
		})
	}
}

// The question names the resource: by its id where the host has no name of it that a fact can carry, and never by the
// window's words. The type test is made again in Go also where the offer is told no type.
func TestTheQuestionsNameAndTypeAreTheHostsOwn(t *testing.T) {
	entry, ok := extplace.Lookup("resource-item")
	require.True(t, ok)
	uid := "uid-1"
	pm, request, _ := hostCommandPlugin(t, entry, func(offer map[string]any) { offer["requests"] = []string{} },
		map[string]any{"type": []any{map[string]any{"provider": "acme", "type": "v1/*"}}})
	request.Input = map[string]json.RawMessage{}
	request.Target = actions.CommandTarget{
		Subject: "owner", ScopeKey: uid, Connection: "west", Label: "the window's words",
		Resource: &actions.CommandResource{Plugin: "owner", Key: "the key"},
	}
	held := func(typ string) *heldResources {
		return &heldResources{labels: resource.LabelYes, answers: resource.ShownAnswers{Resource: &resource.ShownResource{
			Reference: resourcev2.ResourceReference{
				Address:     resourcev2.ResourceAddress{Provider: "acme", Authority: "a1", Type: typ, ID: "w1"},
				Incarnation: &uid,
			},
			Name: "", Scope: []string{}, Version: "v1",
		}}}
	}

	pm.resources = held("v1/widgets")
	contract, ok := pm.ResolveExtensionCommand(t.Context(), request)
	require.True(t, ok)
	require.Equal(t, "w1", contract.TargetLabel)
	require.Equal(t, "Widget", contract.TargetKind, "the type is said by the name the catalog held gives it")

	pm.resources = held("v2/widgets")
	_, ok = pm.ResolveExtensionCommand(t.Context(), request)
	require.False(t, ok, "a type that the offer does not test")
}
