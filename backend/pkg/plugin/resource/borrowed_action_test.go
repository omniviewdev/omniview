package resource

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	grpcplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

type allowedLoan struct{}

func (allowedLoan) MayBorrow(string, sdkaction.Descriptor) error { return nil }

func (allowedLoan) Borrow(ctx context.Context, _ string, _ sdkaction.Descriptor, _ string, _ *sdkresource.ResourceReference) (actions.Loan, error) {
	return actions.Loan{Context: ctx, PluginName: "Guest", OwnerName: "Widgets", ChosenKind: "Nodes", Check: func() error { return nil }}, nil
}

// answeringPlugin is the plugin over its real transport, but for the prepared run: the SDK's server binds a token to its own
// broker of host connections, which this pair has none of.
type answeringPlugin struct {
	*grpcplugin.Client
	ran chan sdkresource.ActionRequest
}

func (p answeringPlugin) ActionPrepared(_ context.Context, request sdkresource.ActionRequest, _ sdkresource.ResourceType) (sdkresource.Value, error) {
	p.ran <- request
	return sdkresource.Value{Kind: "null"}, nil
}

// The controller holds no connection of the owner's for the plugin that borrows it: a window's run is listed, asked about,
// rechecked after the yes and recorded all the same, in the unary lane and in the tracked one.
func TestAWindowRunsABorrowedActionThroughTheController(t *testing.T) {
	descriptor := sdkaction.Descriptor{
		ID: "mark", Label: "Mark", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectWrite, ConnectionOwner: "widgets",
	}
	f := newActionBaselineWailsFixture(t.Context(), t, makeActionBaselineCatalog(), descriptor)
	ctrl, ok := f.resource.Ctrl.(*controller)
	require.True(t, ok)
	client, ok := ctrl.plugins[actionBaselinePlugin].provider.(*grpcplugin.Client)
	require.True(t, ok)
	plugin := answeringPlugin{Client: client, ran: make(chan sdkresource.ActionRequest, 2)}
	registerMockPlugin(ctrl, actionBaselinePlugin, plugin)
	// The connection is the owner's: the question says the name it has for it.
	ctrl.connections["widgets"] = []types.Connection{{ID: "owner-cluster", Name: "Production"}}
	var asked []access.Confirmation
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(_ context.Context, confirmation access.Confirmation) (bool, error) {
		asked = append(asked, confirmation)
		return true, nil
	})))
	var granted []string
	ctrl.SetBorrowing(allowedLoan{})
	ctrl.SetDelegator(func(_ context.Context, consumer string, d sdkaction.Descriptor, connection string) ([]byte, func(), error) {
		granted = append(granted, consumer+" on "+d.ConnectionOwner+" "+connection)
		return make([]byte, 32), func() {}, nil
	})

	listed, err := f.actions.ListPinned(f.owner, actionBaselinePlugin, actions.CatalogRoute{Connection: "owner-cluster", Owner: "widgets"}, "")
	require.NoError(t, err)
	var options []struct {
		Descriptor sdkaction.Descriptor `json:"descriptor"`
	}
	require.NoError(t, json.Unmarshal([]byte(listed), &options))
	require.Len(t, options, 1)

	request := sdkresource.ActionRequest{
		Route: sdkresource.AccessRoute{Connection: "owner-cluster"}, Action: "mark", ExpectedDescriptor: &options[0].Descriptor,
		Input: sdkresource.Value{Kind: "map", Map: map[string]sdkresource.Value{
			"node": {Kind: "string", String: "ip-10-0-1-7"},
			"also": {Kind: "map", Map: map[string]sdkresource.Value{"list": {Kind: "list", List: []sdkresource.Value{{Kind: "int64", Int: "9007199254740993"}, {Kind: "string", String: "<a>"}, {Kind: "null"}}}}},
			"none": {Kind: "string"},
		}},
	}
	_, err = f.actions.Run(f.owner, actionBaselinePlugin, "unary", encodeActionBaselineWails(t, request))
	require.NoError(t, err)
	// The tracked run is chosen on an object: the host fills the node from it.
	filled := request
	filled.Input = sdkresource.Value{Kind: "map", Map: map[string]sdkresource.Value{}}
	accepted, err := f.actions.Run(f.owner, actionBaselinePlugin, "tracked", encodeActionBaselineWails(t, map[string]any{
		"pluginID": actionBaselinePlugin, "request": filled, "presentation": sdkresource.ActivityPresentation{Title: "Mark"},
		"chosen": actions.Chosen{
			Reference: sdkresource.ResourceReference{Address: sdkresource.ResourceAddress{Provider: "p", Authority: "a", Type: "nodes", ID: "ip-10-0-1-7"}},
			Fill:      map[string]string{"node": "id"},
		},
	}))
	require.NoError(t, err)
	var nodes []string
	for range 2 {
		ran := <-plugin.ran
		require.Equal(t, request.Route, ran.Route)
		require.NotEmpty(t, ran.DelegationToken)
		nodes = append(nodes, ran.Input.Map["node"].String)
	}
	require.Equal(t, []string{"ip-10-0-1-7", "ip-10-0-1-7"}, nodes)
	require.Contains(t, asked[1].Borrowed.Given, access.Given{Name: "node", Value: "ip-10-0-1-7", Filled: true})
	require.Equal(t, &access.BorrowedObject{Kind: "Nodes", ID: "ip-10-0-1-7", Scope: []string{}}, asked[1].Borrowed.Object)
	require.Len(t, asked, 2, "each run is asked about")
	require.Equal(t, "Widgets", asked[0].Borrowed.Owner)
	require.Equal(t, "widgets", asked[0].Borrowed.OwnerID)
	require.Equal(t, "Production", asked[0].Subject.Name, "the person knows the connection by its name")
	require.Equal(t, "Production", asked[0].Subject.Meta)
	require.False(t, asked[0].ShowConnectionID)
	require.Equal(t, "owner-cluster", asked[0].Target.Connection)
	require.Equal(t, []access.Given{
		{Name: "also", Value: `{"list":[9007199254740993,"<a>",null]}`}, {Name: "node", Value: "ip-10-0-1-7"}, {Name: "none", Value: `""`},
	}, asked[0].Borrowed.Given)
	require.Len(t, granted, 2)
	require.Equal(t, actionBaselinePlugin+" on widgets owner-cluster", granted[1])
	require.Equal(t, actionBaselinePlugin, accepted.Record.Source.PluginID)
	require.Empty(t, accepted.Record.Source.ConnectionID)
	require.Equal(t, "Mark via widgets/Production", accepted.Record.Presentation.Title)
}
