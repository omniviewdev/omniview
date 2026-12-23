package hostgraph_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
)

// boundTo is the plugin acme with one connection, with what the host knows of the credentials of its slots.
func boundTo(known, damaged bool, bindings ...hostgraph.Binding) hostgraph.PluginConnections {
	plugin := pluginOf("acme", "east")
	plugin.Connections[0].BindingsKnown, plugin.Connections[0].DamagedBinding, plugin.Connections[0].Bindings = known, damaged, bindings
	return plugin
}

func slot(name, credential string) hostgraph.Binding {
	return hostgraph.Binding{Slot: name, Credential: credential}
}

// holders is who authenticates with a credential, as "connection slot", sorted.
func (r *credentialRig) holders(t *testing.T, credential string) []string {
	t.Helper()
	environment := r.host.Environment()
	result, err := r.sink.Neighbourhood(context.Background(), graphhistory.NeighbourhoodQuery{
		Root: graphhistory.Ref{Environment: environment, Type: hostgraph.CredentialType, Scope: hostgraph.CredentialScope(), Name: credential},
		Up:   1,
		Allow: []graphhistory.Population{
			{Environment: environment, Type: hostgraph.CredentialType, Scope: ""}, {Environment: environment, Type: hostgraph.ConnectionType, Scope: ""},
		},
	})
	require.NoError(t, err)
	var holders []string
	for _, link := range result.Links {
		// The result holds the links among all of its nodes, the root's users of other credentials included.
		if link.Relationship == "authenticates_with" && link.Target.Name == credential {
			holders = append(holders, link.Source.Name+" "+link.Label)
		}
	}
	slices.Sort(holders)
	return holders
}

func (r *credentialRig) damaged(t *testing.T) []graphhistory.Match {
	t.Helper()
	return r.read(t, graphhistory.FindQuery{Labels: map[string]string{"damagedBinding": "true"}})
}

func (r *credentialRig) connectionsChanged(t *testing.T, plugin hostgraph.PluginConnections) {
	t.Helper()
	for len(r.sink.events) > 0 {
		<-r.sink.events
	}
	r.source.set(plugin)
	r.host.WakeTopic("acme")
	r.sink.next(t)
	r.settle()
}

func newBoundRig(t *testing.T, plugin hostgraph.PluginConnections) *credentialRig {
	t.Helper()
	r := newCredentialRig(t, newRecordingSink())
	r.facts.set(chain())
	r.source.set(plugin)
	r.start(t)
	r.settle()
	return r
}

func TestAConnectionAuthenticatesWithTheCredentialOfEachBoundSlot(t *testing.T) {
	r := newBoundRig(t, boundTo(true, false, slot("admin", "one"), slot("reader", "one")))
	assert.Equal(t, []string{"acme/east admin", "acme/east reader"}, r.holders(t, "one"), "two slots are two edges")

	r.connectionsChanged(t, boundTo(true, false, slot("admin", "two"), slot("reader", "one")))
	assert.Equal(t, []string{"acme/east reader"}, r.holders(t, "one"), "bound again")
	assert.Equal(t, []string{"acme/east admin"}, r.holders(t, "two"))

	r.connectionsChanged(t, boundTo(true, false))
	assert.Empty(t, r.holders(t, "one"), "cleared")
	assert.Empty(t, r.holders(t, "two"))
}

func TestBindingsThatAreNotKnownLeaveTheEdgesThereWere(t *testing.T) {
	r := newBoundRig(t, boundTo(true, false, slot("admin", "one")))

	r.connectionsChanged(t, boundTo(false, false))

	assert.Equal(t, []string{"acme/east admin"}, r.holders(t, "one"))
	assert.Empty(t, r.damaged(t))
}

func TestADamagedRecordOfBindingsSaysSoAndLeavesTheEdges(t *testing.T) {
	r := newBoundRig(t, boundTo(true, false, slot("admin", "one")))

	r.connectionsChanged(t, boundTo(true, true))

	require.Len(t, r.damaged(t), 1)
	assert.Equal(t, []string{"acme/east admin"}, r.holders(t, "one"))

	r.connectionsChanged(t, boundTo(true, false))
	assert.Empty(t, r.damaged(t))
	assert.Empty(t, r.holders(t, "one"))
}
