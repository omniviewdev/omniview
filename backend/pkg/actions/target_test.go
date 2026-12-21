package actions

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// referenceInvocation is the invocation target of a resource with no action named.
func referenceInvocation(plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) invocation.Target {
	return Target{PluginID: plugin, Subject: resourcev2.Subject{Route: route, Reference: &reference, Part: nil}, TypeTarget: nil}.Invocation("")
}

func targetTestReference() resourcev2.ResourceReference {
	incarnation := "uid-1"
	return resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{
			Provider: "widgets", Authority: "acme", Type: "gadgets", ID: "g-1",
			Scope: []resourcev2.ScopeEntry{{Dimension: "zone", Value: "north"}, {Dimension: "bay", Value: "3"}},
		},
		Incarnation: &incarnation,
	}
}

func targetTestType() *resourcev2.TypeActionTarget {
	values := []string{"north"}
	return &resourcev2.TypeActionTarget{
		Provider: "widgets", Authority: "acme", Type: "gadgets",
		Scope: resourcev2.QueryScope{{Dimension: "zone", Match: resourcev2.ScopeOneOf, Values: &values}},
	}
}

func stringInput(text string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: text} }

// The expectations below are the invocation targets that the functions the target
// replaced built, written out: the policy and the audit key on these words.
func TestTargetBuildsWhatTheRunNeededForEachScope(t *testing.T) {
	reference := targetTestReference()
	route := resourcev2.AccessRoute{Connection: "c1"}
	typeTarget := targetTestType()
	cases := []struct {
		name       string
		request    resourcev2.ActionRequest
		scope      sdkaction.Scope
		invocation invocation.Target
	}{
		{
			name:    "instance",
			request: resourcev2.ActionRequest{Route: route, Reference: reference, Action: "restart", Input: stringInput("now")},
			scope:   sdkaction.ScopeInstance,
			invocation: invocation.Target{
				Provider: "widgets", Connection: "c1", ResourceType: "gadgets", Object: "g-1", Action: "restart",
				Scope: map[string]string{"resource-scope": `[{"dimension":"zone","value":"north"},{"dimension":"bay","value":"3"}]`, "authority": "acme"},
			},
		},
		{
			name:    "type",
			request: resourcev2.ActionRequest{Route: route, TypeTarget: typeTarget, Action: "sweep", Input: stringInput("now")},
			scope:   sdkaction.ScopeType,
			invocation: invocation.Target{
				Provider: "widgets", Connection: "c1", ResourceType: "gadgets", Object: "", Action: "sweep",
				Scope: map[string]string{"query-scope": `[{"dimension":"zone","match":"oneOf","values":["north"]}]`, "authority": "acme"},
			},
		},
		{
			name:       "connection",
			request:    resourcev2.ActionRequest{Route: route, Action: "reindex", Input: stringInput("now")},
			scope:      sdkaction.ScopeConnection,
			invocation: invocation.Target{Provider: "widgets", Connection: "c1", Action: "reindex"},
		},
		{
			name:       "plugin",
			request:    resourcev2.ActionRequest{Action: "refresh", Input: stringInput("now")},
			scope:      sdkaction.ScopePlugin,
			invocation: invocation.Target{Provider: "widgets", Action: "refresh"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := TargetOfRequest("widgets", tc.request)
			require.Equal(t, tc.scope, target.Scope())
			require.Equal(t, tc.request.Scope(), target.Scope())
			require.NoError(t, target.Validate())
			require.Equal(t, tc.request, target.Request(tc.request.Action, tc.request.Input))
			require.Equal(t, tc.invocation, target.Invocation(tc.request.Action))
			require.Equal(t, tc.invocation, RunTarget("widgets", tc.request))
		})
	}
}

func TestTargetOfARequestWithAZeroReferenceIsNotAnInstance(t *testing.T) {
	request := resourcev2.ActionRequest{Route: resourcev2.AccessRoute{Connection: "c1"}, Action: "reindex"}
	target := TargetOfRequest("widgets", request)
	require.Nil(t, target.Reference)
	require.Equal(t, sdkaction.ScopeConnection, target.Scope())
}

func TestTargetRefusesBothAResourceAndAType(t *testing.T) {
	reference := targetTestReference()
	target := Target{
		PluginID:   "widgets",
		Subject:    resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: &reference, Part: nil},
		TypeTarget: targetTestType(),
	}
	require.Equal(t, sdkaction.ScopeType, target.Scope(), "the request of such a target is a type action, as the SDK reads it")
	err := target.Validate()
	require.Error(t, err)
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
}

func TestTargetValidatesWhatNoRequestCouldName(t *testing.T) {
	reference := targetTestReference()
	route := resourcev2.AccessRoute{Connection: "c1"}
	part := &resourcev2.Part{Kind: "container", Name: "main"}
	noType := targetTestType()
	noType.Type = ""
	cases := []struct {
		name   string
		target Target
		code   string
	}{
		{"instance", Target{PluginID: "widgets", Subject: resourcev2.Subject{Route: route, Reference: &reference}}, ""},
		{"instance with a part", Target{PluginID: "widgets", Subject: resourcev2.Subject{Route: route, Reference: &reference, Part: part}}, ""},
		{"connection", Target{PluginID: "widgets", Subject: resourcev2.Subject{Route: route}}, ""},
		{"plugin", pluginTarget("widgets"), ""},
		{"type", Target{PluginID: "widgets", Subject: resourcev2.Subject{Route: route}, TypeTarget: targetTestType()}, ""},
		{"type with no type", Target{PluginID: "widgets", Subject: resourcev2.Subject{Route: route}, TypeTarget: noType}, "INVALID_REQUEST"},
		{"connection with a part", Target{PluginID: "widgets", Subject: resourcev2.Subject{Route: route, Part: part}}, "INVALID_REQUEST"},
		{"plugin with a part", Target{PluginID: "widgets", Subject: resourcev2.Subject{Part: part}}, "INVALID_REQUEST"},
		{"part with no kind", Target{PluginID: "widgets", Subject: resourcev2.Subject{Route: route, Reference: &reference, Part: &resourcev2.Part{Name: "main"}}}, "INVALID_REQUEST"},
		{
			"part over the bound",
			Target{PluginID: "widgets", Subject: resourcev2.Subject{Route: route, Reference: &reference, Part: &resourcev2.Part{Kind: "container", Name: strings.Repeat("n", resourcev2.MaxPartTextBytes+1)}}},
			"RESOURCE_LIMIT",
		},
		{
			"part at the bound",
			Target{PluginID: "widgets", Subject: resourcev2.Subject{Route: route, Reference: &reference, Part: &resourcev2.Part{Kind: "container", Name: strings.Repeat("n", resourcev2.MaxPartTextBytes)}}},
			"",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.target.Validate()
			if tc.code == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Equal(t, tc.code, resourcev2.ErrorCode(err))
		})
	}
}

// A part is for the caller's display. The plugin is sent none and no run records one:
// the request and the invocation target are the same words with and without it.
func TestTargetPartReachesNeitherTheRequestNorTheInvocation(t *testing.T) {
	reference := targetTestReference()
	route := resourcev2.AccessRoute{Connection: "c1"}
	plain := Target{PluginID: "widgets", Subject: resourcev2.Subject{Route: route, Reference: &reference}}
	parted := plain
	parted.Part = &resourcev2.Part{Kind: "container", Name: "secret-part-name"}
	require.NoError(t, parted.Validate())

	plainRequest, partedRequest := plain.Request("restart", stringInput("now")), parted.Request("restart", stringInput("now"))
	require.Equal(t, plainRequest, partedRequest)
	require.Equal(t, plain.Invocation("restart"), parted.Invocation("restart"))
	encoded, err := json.Marshal(partedRequest)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "secret-part-name")
	require.NotContains(t, string(encoded), "part")
	require.Equal(t, plain.Scope(), parted.Scope())
}
