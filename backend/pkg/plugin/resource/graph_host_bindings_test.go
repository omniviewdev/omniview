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
	rig.dropFrames()
	rig.ingest.connectionsListed("p1")
	rig.listedAgain(t, hostgraph.ConnectionType)
	source := newFactsSource(facts("crd-one"))
	rig.dropFrames()
	rig.ingest.SetCredentialFacts(source)
	source.passRead(t, rig)
	// A change wakes the writers once for each of its topics, so the listing of the connections may be of a pass after the one that read the facts.
	rig.listedAgain(t, hostgraph.ConnectionType)
	require.Equal(t, []string{"p1/east admin"}, rig.holdersOf(t, "crd-one"), "a connection that is not recorded is not named")

	rig.dropFrames()
	source.changed(facts("crd-two"))
	source.passRead(t, rig)
	rig.listedAgain(t, hostgraph.ConnectionType)

	assert.Empty(t, rig.holdersOf(t, "crd-one"))
	assert.Equal(t, []string{"p1/east admin"}, rig.holdersOf(t, "crd-two"))
}

// frames is the number of listings the connections were given since the frames were last dropped.
func (r *hostRig) connectionFrames() int {
	count := 0
	for len(r.sink.events) > 0 {
		if frame := <-r.sink.events; frame.population.Type == hostgraph.ConnectionType {
			count++
		}
	}
	return count
}

func TestFactsThatAreNotKnownWriteNoConnectionAndItsEdgesStay(t *testing.T) {
	rig := startHostRig(t, true)
	rig.settings.set(true, "p1/east", "p2/east")
	facts := CredentialFacts{
		Known: true, Credentials: []CredentialFact{{ID: "crd-one"}, {ID: "crd-two"}},
		Bindings: []CredentialBindingFact{
			{Plugin: "p1", Connection: "east", Slot: "admin", Credential: "crd-one"},
			{Plugin: "p2", Connection: "east", Slot: "admin", Credential: "crd-two"},
		},
		Damaged: func(plugin, _ string) bool { return plugin == "p2" },
	}
	for _, plugin := range []string{"p1", "p2"} {
		rig.connections(plugin, types.Connection{ID: "east"})
		rig.ingest.connectionsListed(plugin)
	}
	source := newFactsSource(facts)
	rig.ingest.SetCredentialFacts(source)
	source.passRead(t, rig)
	assert.Equal(t, []string{"p1/east admin"}, rig.holdersOf(t, "crd-one"), "each plugin's connection holds its own bindings")
	assert.Empty(t, rig.holdersOf(t, "crd-two"), "a damaged record says nothing of its edges")
	damaged := rig.find(t, graphhistory.FindQuery{Labels: map[string]string{hostgraph.LabelDamagedBinding: "true"}})
	require.Len(t, damaged, 1)
	assert.Equal(t, "p2/east", damaged[0].Ref.Name)

	rig.dropFrames()
	source.changed(CredentialFacts{})
	source.passRead(t, rig)
	assert.Zero(t, rig.connectionFrames(), "not known")
	source.changed(facts)
	source.passRead(t, rig)
	assert.Zero(t, rig.connectionFrames(), "and known again")
	assert.Equal(t, []string{"p1/east admin"}, rig.holdersOf(t, "crd-one"))
}

// A run that has not been answered yet knows of no binding, and ends none that an earlier run recorded.
func TestFactsThatWereNeverKnownEndNoEdge(t *testing.T) {
	sink := newHostSink()
	t.Cleanup(func() { assert.NoError(t, sink.Close(context.Background())) })
	run := func(facts CredentialFacts, check func(*hostRig)) {
		rig := buildHostRigOver(t, sink, false, true, "p1")
		rig.settings.set(true, "p1/east")
		require.NoError(t, rig.ingest.attachHost())
		rig.settle()
		rig.connections("p1", types.Connection{ID: "east"})
		source := newFactsSource(facts)
		rig.ingest.SetCredentialFacts(source)
		source.passRead(t, rig)
		rig.dropFrames()
		rig.ingest.connectionsListed("p1")
		rig.listedAgain(t, hostgraph.ConnectionType)
		rig.settle()
		check(rig)
		ctx, cancel := context.WithTimeout(context.Background(), hostGuard)
		defer cancel()
		require.NoError(t, rig.ingest.Shutdown(ctx))
	}
	run(CredentialFacts{
		Known: true, Credentials: []CredentialFact{{ID: "crd-one"}},
		Bindings: []CredentialBindingFact{{Plugin: "p1", Connection: "east", Slot: "admin", Credential: "crd-one"}},
	}, func(rig *hostRig) { require.Equal(t, []string{"p1/east admin"}, rig.holdersOf(t, "crd-one")) })

	run(CredentialFacts{}, func(rig *hostRig) { assert.Equal(t, []string{"p1/east admin"}, rig.holdersOf(t, "crd-one")) })
}

// A store that cannot be read for a moment and then can again changes nothing of a connection. Writing it each time would use
// up the updates a plugin is allowed in an interval, and the next binding would wait for the next one.
func TestFactsThatComeAndGoDoNotHoldBackTheNextBinding(t *testing.T) {
	rig := startHostRig(t, true)
	rig.settings.set(true, "p1/east")
	bound := func(credential string) CredentialFacts {
		return CredentialFacts{
			Known: true, Credentials: []CredentialFact{{ID: "crd-one"}, {ID: "crd-two"}},
			Bindings: []CredentialBindingFact{{Plugin: "p1", Connection: "east", Slot: "admin", Credential: credential}},
			Damaged:  func(_, _ string) bool { return false },
		}
	}
	rig.connections("p1", types.Connection{ID: "east"})
	source := newFactsSource(bound("crd-one"))
	rig.ingest.SetCredentialFacts(source)
	source.passRead(t, rig)
	// Listed once the facts are set: a pass under way while they are set reads them once more for the change that setting them is.
	rig.dropFrames()
	rig.ingest.connectionsListed("p1")
	rig.listedAgain(t, hostgraph.ConnectionType)
	rig.settle()

	for range hostgraph.ChangesPerInterval {
		// The rig's clock tells of each wait it is asked for, and holds only so many.
		for len(rig.clock.retries) > 0 {
			<-rig.clock.retries
		}
		rig.dropFrames()
		source.changed(CredentialFacts{})
		source.passRead(t, rig)
		rig.dropFrames()
		source.changed(bound("crd-one"))
		source.passRead(t, rig)
	}
	require.Equal(t, []string{"p1/east admin"}, rig.holdersOf(t, "crd-one"))

	rig.dropFrames()
	source.changed(bound("crd-two"))
	source.passRead(t, rig)
	rig.listedAgain(t, hostgraph.ConnectionType)

	assert.Equal(t, []string{"p1/east admin"}, rig.holdersOf(t, "crd-two"))
}
