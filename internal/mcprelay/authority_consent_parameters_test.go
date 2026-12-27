package mcprelay

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// An agent's question about an action lists what it runs with, as the question of a person's run does.
func TestAnAgentsQuestionListsEveryParameterThatRuns(t *testing.T) {
	descriptor := &sdkaction.Descriptor{ID: "drain", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectWrite, ParamsSchema: &sdkaction.Schema{
		AdditionalProperties: new(false),
		Properties: map[string]sdkaction.SchemaProperty{
			"force":   {Type: "boolean", Title: "Force", Default: json.RawMessage(`false`)},
			"grace":   {Type: "integer"},
			"timeout": {Type: "integer"},
		},
	}}
	// What was sent, then what the schema declares and nothing was sent for.
	want := []access.Given{
		{Name: "grace", Value: "5"}, {Name: "force", Value: "false", Default: true, Label: "Force"}, {Name: "timeout", Unset: true},
	}

	t.Run("an action of the hub", func(t *testing.T) {
		a, _, tool, ctx := authorityFixture(t)
		tool.actionPin = descriptor
		a.UpdateCatalog([]ToolInfo{tool})
		bound, err := a.Bind(ctx, tool, "", []byte(`{"grace":5}`))
		require.NoError(t, err)
		require.Equal(t, want, a.confirmation(bound, true).Parameters)
	})

	t.Run("an action of a resource", func(t *testing.T) {
		a, _, _, ctx := authorityFixture(t)
		group := resourceGroupTools("alpha", "Alpha")[0]
		a.UpdateCatalog([]ToolInfo{group})
		bound, err := a.Bind(actions.WithOrigin(ctx, access.Origin{Kind: "fix"}), group, "cluster", []byte(`{}`))
		require.NoError(t, err)
		require.NoError(t, a.Approve(bound))
		require.NoError(t, a.Dispatch(bound, func(call context.Context) error {
			route := ResourceRoute{PluginID: "alpha", Route: resourcev2.AccessRoute{Connection: "cluster"}}
			binding := ResourceBinding{
				PluginID: "alpha", Route: route.Route, Type: "items", Operation: opResourceAction, Action: "drain", TypeAction: true,
				Target:           resourcev2.ReadTarget{Route: route.Route, Provider: "alpha", Authority: "acme", Type: "items", Scope: nil, Representation: ""},
				ActionDescriptor: descriptor,
			}
			_, _, resolveErr := a.resolveResourceGroup(call, actionToolInfo(route, binding, "drain"), []byte(`{"input":{"kind":"map","value":{"grace":{"kind":"int64","value":"5"}}}}`))
			require.NoError(t, resolveErr)
			require.Equal(t, want, a.confirmation(call, true).Parameters)
			return nil
		}))
	})
}
