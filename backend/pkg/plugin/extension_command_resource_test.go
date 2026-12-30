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
	named   []string
}

func (h *heldResources) ReadShown(_ context.Context, plugin, connection, key string, tests []resource.LabelTest, facts []string) (resource.ShownAnswers, error) {
	h.asked = append(h.asked, plugin+" "+connection+" "+key)
	h.named = append(h.named, facts...)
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

// A command whose offer names a set of facts is held to the facts the host reads, to the set's types and to the plugin
// that the set is of.
func TestACommandWithFactsOfATypeIsHeldToWhatTheHostReads(t *testing.T) {
	entry, ok := extplace.Lookup("resource-item")
	require.True(t, ok)
	uid := "uid-1"
	for name, c := range map[string]struct {
		owner, types, typ, said string
		facts                   map[string]any
		resolves                bool
	}{
		"the host reads what the window said": {owner: "owner", types: "v1/*", typ: "v1/widgets", said: `"Running"`, facts: map[string]any{"phase": "Running"}, resolves: true},
		"the fact is another one now":         {owner: "owner", types: "v1/*", typ: "v1/widgets", said: `"Running"`, facts: map[string]any{"phase": "Failed"}},
		"the object has no such fact":         {owner: "owner", types: "v1/*", typ: "v1/widgets", said: `"Running"`},
		"a type that the set is not of":       {owner: "owner", types: "v2/*", typ: "v1/widgets", said: `"Running"`, facts: map[string]any{"phase": "Running"}},
		"a set of another plugin":             {owner: "other", types: "v1/*", typ: "v1/widgets", said: `"Running"`, facts: map[string]any{"phase": "Running"}},
	} {
		t.Run(name, func(t *testing.T) {
			pm, request, _ := hostCommandPlugin(t, entry, func(offer map[string]any) {
				offer["requests"] = []string{"id", "phase"}
				offer["facts"] = map[string]any{
					"protocol": c.owner + "/widget-facts@1", "types": []any{map[string]any{"provider": "acme", "type": c.types}},
					"fields": map[string]any{"phase": "string"},
				}
			}, map[string]any{"field": "phase", "equals": "Running"})
			request.Input = map[string]json.RawMessage{"id": json.RawMessage(`"w1"`), "phase": json.RawMessage(c.said)}
			request.Target = actions.CommandTarget{
				Subject: "owner", ScopeKey: uid, Connection: "west", Label: "Wheel",
				Resource: &actions.CommandResource{Plugin: "owner", Key: "the key"},
			}
			held := &heldResources{labels: resource.LabelYes, answers: resource.ShownAnswers{Resource: &resource.ShownResource{
				Reference: resourcev2.ResourceReference{
					Address:     resourcev2.ResourceAddress{Provider: "acme", Authority: "a1", Type: c.typ, ID: "w1"},
					Incarnation: &uid,
				},
				Name: "Wheel", Scope: []string{}, Version: "v1", Facts: c.facts,
			}}}
			pm.resources = held
			_, resolved := pm.ResolveExtensionCommand(t.Context(), request)
			require.Equal(t, c.resolves, resolved)
			if c.resolves {
				require.Equal(t, []string{"phase"}, held.named, "only the named facts of the set are asked")
			}
		})
	}
}
