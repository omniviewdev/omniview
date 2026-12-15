package resource

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Two plugins, each of which declares a kind in its own namespace and the same core kind, are joined by the host: it derives a rule of holders from what their catalogs declare, and the history joins the
// resources that hold one value of the core kind, whichever plugin lists them. A kind that is sensitive is joined by its hash, and its plain value is nowhere.

// secondPlugin registers a plugin that lists one polled type, whose keys it declares, and returns the provider the test feeds its sessions through.
func secondPlugin(t *testing.T, rig *ingestRig, id string, keys []link.KeyField, kinds []link.KindSpec) *scriptedSourceProvider {
	t.Helper()
	base := &mockProvider{}
	base.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog(id, "gadgets")
		listed := catalog.Types[0]
		listed.DefaultRepresentation, listed.Environment = "native", ingestTestEnvironment("uid-2")
		listed.Facts = []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString, Description: ""}}
		listed.History, listed.Keys = &resourcev2.HistoryPolicy{RecordListings: true}, keys
		catalog.Types, catalog.KeyKinds = []resourcev2.ResourceType{listed}, kinds
		return catalog, nil
	}
	provider := &scriptedSourceProvider{mockProvider: base, opens: make(chan scriptedSourceOpen, 16)}
	registerMockPlugin(rig.ctrl, id, provider)
	return provider
}

// nextOpen waits for the session the plugin is asked for.
func nextOpen(t *testing.T, provider *scriptedSourceProvider) scriptedSourceOpen {
	t.Helper()
	select {
	case open := <-provider.opens:
		return open
	case <-time.After(10 * time.Second):
		require.FailNow(t, "no session was opened")
		return scriptedSourceOpen{}
	}
}

func TestIngestKeysJoinTheResourcesOfTwoPluginsThroughACoreKindAndASensitiveKindByItsHash(t *testing.T) {
	const (
		instance = "i-0123456789abcdef0"
		plain    = "tk-secret-0001"
	)
	rig := newIngestRig(t, resourcev2.QueryScope{})
	hasher := &fakeKeyHasher{ready: true}
	feed := new(recordingFeed)
	rig.ingest.SetKeyHasher(hasher)
	rig.ingest.SetKeyFeed(feed)
	rig.ingest.keys.sensitive = func(kind string) bool { return kind == "p1.token" }
	rig.provider.declareKeys("r1", map[string][]link.KeyField{
		"pods":  {{Kind: "p1.token", Path: "spec.token", Split: "", Relationship: ""}, {Kind: link.KindAWSEC2Instance, Path: "spec.instance", Split: "", Relationship: ""}},
		"nodes": {{Kind: "p1.token", Path: "spec.token", Split: "", Relationship: ""}},
	}, []link.KindSpec{ownKind("token")}, nil)
	second := secondPlugin(t, rig, "p2", []link.KeyField{
		{Kind: link.KindAWSEC2Instance, Path: "spec.instance", Split: "", Relationship: ""}, {Kind: "p2.serial", Path: "spec.serial", Split: "", Relationship: ""},
	}, []link.KindSpec{{Name: "p2.serial", Form: link.FormExact, Prefix: "", Cardinality: link.Exclusive, Strength: link.Strong}})

	rig.ingest.connectionReady("p1", "conn-1")
	rig.ingest.connectionReady("p2", "conn-2")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	gadgets := nextOpen(t, second)
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", keyedBody(map[string]string{"token": plain}), nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-1", keyedBody(map[string]string{"token": plain, "instance": instance}), nil))
	polledSnapshot(gadgets, resourcev2.EnumerationExhausted, ingestObservation(gadgets, "gadget-1", "", keyedBody(map[string]string{"instance": instance, "serial": "S-0001"}), nil))
	rig.waitFrames(t, "all three types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1 && len(sink.of("reset", "gadgets")) == 1
	})
	require.Eventually(t, func() bool { return len(rig.sink.ruleCalls()) > 0 }, 10*time.Second, time.Millisecond)

	rules := rig.sink.ruleCalls()[len(rig.sink.ruleCalls())-1]
	assert.Equal(t, []string{"same aws.ec2.instance", "same p1.token"}, ruleNames(rules), "a rule of holders for each exclusive kind that the types of the plugins hold, and no rule for a kind that one type holds alone")
	assert.Empty(t, rig.sink.violations())

	// What the ingest sent is the history of the reference, which joins the keys with the rules the host derived.
	kit := graphhistorytest.NewReference()
	t.Cleanup(func() { assert.NoError(t, kit.Close(context.Background())) })
	environments := make(map[string]graphhistory.Environment)
	for _, spec := range rig.sink.ensured {
		handle, err := kit.EnsureEnvironment(context.Background(), spec)
		require.NoError(t, err)
		environments[spec.Fingerprints[0].Value] = handle
	}
	require.Len(t, environments, 2, "a connection of each plugin is an environment")
	environmentOf := func(typ string) graphhistory.Environment {
		if typ == "gadgets" {
			return environments["uid-2"]
		}
		return environments["uid-1"]
	}
	for _, frame := range rig.sink.all() {
		replayFrames(t, kit, environmentOf(frame.population.Type), []ingestFrame{frame})
	}
	require.NoError(t, kit.SetKeyLinkRules(context.Background(), rules))
	allow := []graphhistory.Population{
		{Environment: environmentOf("pods"), Type: "pods", Scope: ""}, {Environment: environmentOf("nodes"), Type: "nodes", Scope: ""}, {Environment: environmentOf("gadgets"), Type: "gadgets", Scope: ""},
	}

	result, err := kit.Neighbourhood(context.Background(), graphhistory.NeighbourhoodQuery{
		Root: graphhistory.Ref{Environment: environmentOf("pods"), Type: "pods", Scope: "", Name: "pod-1"}, At: "", Up: 1, Down: 1, Relationships: nil, Links: true, Weak: true, Beyond: false,
		MaxNodes: 0, Allow: allow,
	})
	require.NoError(t, err)

	hash, _ := hasher.Hash("p1.token", plain)
	var joined []string
	for _, held := range result.Links {
		if held.Via == nil {
			continue
		}
		other := held.Target
		if other.Name == "pod-1" {
			other = held.Source
		}
		joined = append(joined, fmt.Sprintf("%s %s/%s", held.Via.Kind, other.Type, other.Name))
		if held.Via.Kind == "p1.token" {
			assert.Equal(t, hash, held.Via.Value, "a sensitive kind joins by its hash")
		}
		if held.Via.Kind == link.KindAWSEC2Instance {
			assert.Equal(t, environmentOf("gadgets"), other.Environment, "a core kind joins the resources of another plugin, in another environment")
		}
	}
	slices.Sort(joined)
	assert.Equal(t, []string{"aws.ec2.instance gadgets/gadget-1", "p1.token nodes/node-1"}, joined, "the pod is joined to the gadget of the other plugin by the instance they hold, and to the node by the hash of the token they hold")

	// The plain value of the sensitive kind is nowhere: not in what the ingest sent, what it told the feed, what it logged, what it counted, and not in the answer.
	assert.NotEmpty(t, feed.of("pods"))
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), plain)
	requireNoLeak(t, plain, rig.sink.all(), feed.of("pods"), feed.of("nodes"), feed.of("gadgets"), rig.logs.Records(), rig.ingest.KeyCoverage("p1", "conn-1"), rig.ingest.KeyCoverage("p2", "conn-2"), result)
}
