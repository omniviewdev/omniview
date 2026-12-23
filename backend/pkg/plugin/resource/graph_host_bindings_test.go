package resource

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// holdersOf lists the connections that authenticate with a credential, as "connection slot".
func (r *hostRig) holdersOf(t *testing.T, credential string) []string {
	t.Helper()
	environment := r.environment(t)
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
		if link.Relationship == "authenticates_with" && link.Target.Name == credential {
			holders = append(holders, link.Source.Name+" "+link.Label)
		}
	}
	slices.Sort(holders)
	return holders
}

func TestAChangedBindingListsTheConnectionOfItsPluginAgain(t *testing.T) {
	rig := startHostRig(t, true)
	rig.settings.set(true, "p1/east")
	facts := func(credential string) CredentialFacts {
		return CredentialFacts{
			Known: true, Credentials: []CredentialFact{{ID: "crd-one"}, {ID: "crd-two"}},
			Bindings: []CredentialBindingFact{
				{Plugin: "p1", Connection: "east", Slot: "admin", Credential: credential},
				{Plugin: "p1", Connection: "unrecorded", Slot: "admin", Credential: credential},
			},
		}
	}
	rig.connections("p1", types.Connection{ID: "east"}, types.Connection{ID: "unrecorded"})
	rig.ingest.connectionsListed("p1")
	source := newFactsSource(facts("crd-one"))
	rig.ingest.SetCredentialFacts(source)
	source.passRead(t, rig)
	require.Equal(t, []string{"p1/east admin"}, rig.holdersOf(t, "crd-one"), "a connection that is not recorded is not named")

	rig.dropFrames()
	source.changed(facts("crd-two"))
	source.passRead(t, rig)
	rig.listedAgain(t, hostgraph.ConnectionType)

	assert.Empty(t, rig.holdersOf(t, "crd-one"))
	assert.Equal(t, []string{"p1/east admin"}, rig.holdersOf(t, "crd-two"))
}
