package resource

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a plugin that owns no type is told by the relationships that the page's plugin declares, through the real ingest, history and live walk.

// declaredMember is a resource of the busy connection as its plugin lists it.
type declaredMember struct {
	id     string
	body   map[string]resourcev2.Value
	labels map[string]string
}

// declaredCluster is the lent page over a connection whose members a test says, listed to whoever asks for them.
type declaredCluster struct {
	lentPage
	members map[string][]declaredMember
}

func (c declaredCluster) observations(open scriptedSourceOpen) []resourcev2.SourceObservation {
	var out []resourcev2.SourceObservation
	for _, member := range c.members[open.request.Target.Type] {
		out = append(out, ingestObservation(open, member.id, "uid-"+member.id, member.body, member.labels))
	}
	return out
}

// serve lists to every session of busy that is opened what the connection holds, until done is closed or nothing more is asked for.
func (c declaredCluster) serve(done <-chan struct{}) {
	for {
		synctest.Wait()
		select {
		case <-done:
			return
		case open := <-c.rig.provider.opens:
			c.rig.sessions[open.request.Target.Route.Connection+"/"+open.request.Target.Type] = open
			if open.request.Target.Route.Connection == "busy" {
				ingestSnapshot(open, resourcev2.EnumerationExhausted, c.observations(open)...)
			}
		default:
			return
		}
	}
}

// declare has the plugin of the page declare these relationships over these types, has the ingest plan from them and lists the members of each type.
func (c declaredCluster) declare(t *testing.T, declarations map[string][]resourcev2.RelationshipDescriptor, types ...string) {
	t.Helper()
	old := make(map[string]scriptedSourceOpen, len(c.rig.sessions))
	for key, open := range c.rig.sessions {
		old[key] = open
	}
	c.rig.provider.set("r1", declarations)
	c.recatalog(t, "r2", func(catalog *resourcev2.Catalog) {
		for _, name := range types {
			addType(name)(catalog)
		}
	})
	c.replan()
	c.serve(nil)
	// A session that the new plan kept is told what the connection holds now.
	for typ := range c.members {
		open, held := c.rig.sessions["busy/"+typ]
		if !held || open.stream != old["busy/"+typ].stream {
			continue
		}
		for _, observation := range c.observations(open) {
			sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &observation}}}})
		}
	}
	synctest.Wait()
	require.True(t, c.rig.history.Drain(0), "the history told the hub of every commit")
}

// on is what p2, on the page of one resource of busy, is told of each of some types of p1, an ask for each.
func (c declaredCluster) on(t *testing.T, typ, name string, kinds ...string) []graphquery.AskAnswer {
	t.Helper()
	subject := c.reads.busy
	binding, err := c.rig.ingest.ctrl.bindingOf(c.ctx, "p1", subject.Route)
	require.NoError(t, err)
	reference := *subject.Reference
	reference.Address.Authority = binding.types[typ].authority
	reference.Address.Type, reference.Address.ID, reference.Incarnation = typ, name, nil
	subject.Reference = &reference
	asks := make([]graphquery.LinkedAsk, len(kinds))
	for i, kind := range kinds {
		asks[i] = graphquery.LinkedAsk{ID: kind, Of: "p1", Kinds: []string{kind}}
	}
	var got graphquery.Contribution
	done := make(chan struct{})
	go func() {
		defer close(done)
		got, err = c.reads.service.Contribution(c.ctx, PluginGraphCaller{Plugin: "p2", Subject: &subject}, graphquery.ContributionRequest{Asks: asks})
	}()
	c.serve(done)
	<-done
	require.NoError(t, err)
	require.False(t, got.Unrecorded)
	require.Len(t, got.Asks, len(kinds))
	return got.Asks
}

func (c declaredCluster) recordingOff() {
	c.rig.settings.silence("p1", "busy", true)
	c.rig.ingest.SettingsChanged()
	c.serve(nil)
	c.rig.settleState()
}

func ownedBy(kind, name string) map[string]resourcev2.Value {
	return map[string]resourcev2.Value{"ownerReferences": parityList(parityObject(map[string]resourcev2.Value{"kind": parityString(kind), "name": parityString(name)}))}
}

// karpenterShape is a node with 36 pods, the claim that owns it, the pool of both and the class of the claim.
func karpenterShape(t *testing.T) declaredCluster {
	t.Helper()
	cluster := declaredCluster{lentPage: newLentPage(t), members: map[string][]declaredMember{
		"nodes":   {{id: "node-1", body: map[string]resourcev2.Value{"metadata": parityObject(ownedBy("NodeClaim", "claim-1"))}, labels: nil}},
		"claims":  {{id: "claim-1", body: map[string]resourcev2.Value{"metadata": parityObject(ownedBy("NodePool", "pool-1")), "spec": parityObject(map[string]resourcev2.Value{"nodeClass": parityString("class-1")})}, labels: nil}},
		"pools":   {{id: "pool-1", body: map[string]resourcev2.Value{}, labels: nil}},
		"classes": {{id: "class-1", body: map[string]resourcev2.Value{}, labels: nil}},
	}}
	for i := range 36 {
		cluster.members["pods"] = append(cluster.members["pods"], declaredMember{id: fmt.Sprintf("web-%02d", i), body: ingestNodeName("node-1"), labels: nil})
	}
	cluster.manifests.exports("pods", "claims", "pools", "classes")
	cluster.manifests.asks([]string{"get"}, "pods", "claims", "pools", "classes")
	return cluster
}

func karpenterDeclarations() map[string][]resourcev2.RelationshipDescriptor {
	owner := func(target, kind string) resourcev2.RelationshipDescriptor {
		return ingestDeclared(resourcev2.RelOwns, target, resourcev2.EdgeIncoming, ingestFieldPath(`metadata.ownerReferences.#(kind=="`+kind+`").name`))
	}
	return map[string][]resourcev2.RelationshipDescriptor{
		"pods":   {ingestRunsOn()},
		"nodes":  {owner("claims", "NodeClaim")},
		"claims": {owner("pools", "NodePool"), ingestDeclared(resourcev2.RelUses, "classes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeClass"))},
	}
}

// onNode holds the answers of a node's page to what the person's Relationships section shows of it: its pods, ten of them and more, its claim, and nothing that is two hops away.
func onNode(t *testing.T, answers []graphquery.AskAnswer) {
	t.Helper()
	pods, claims, pools, classes := answers[0], answers[1], answers[2], answers[3]
	require.Equal(t, graphquery.LinkedYes, pods.Linked)
	assert.Len(t, pods.Nodes, graphquery.DefaultLinkedPerRoot)
	assert.True(t, pods.Truncated, "36 pods run on the node")
	assert.Equal(t, graphquery.LinkedYes, claims.Linked)
	assert.Equal(t, []string{"claim-1"}, rowNames(claims))
	assert.False(t, claims.Truncated)
	for _, answer := range []graphquery.AskAnswer{pools, classes} {
		assert.Equal(t, graphquery.LinkedNo, answer.Linked, "%s is a second hop", answer.ID)
		assert.Empty(t, answer.Nodes, answer.ID)
	}
	for _, answer := range answers {
		assert.False(t, answer.Coverage.Partial, answer.ID)
		assert.Empty(t, answer.NotLent, answer.ID)
		for i, node := range answer.Nodes {
			assert.Nil(t, answer.Edges[i].Via, "the owner declared it")
			assert.Empty(t, node.Attributes)
			assert.NotEmpty(t, node.Resource.Handle)
		}
	}
}

func TestANodeOfAClusterWithKarpenterIsLinkedToItsPodsItsClaimAndThePoolOfTheClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := karpenterShape(t)
		cluster.declare(t, karpenterDeclarations(), "claims", "pools", "classes")

		recorded := cluster.on(t, "nodes", "node-1", "pods", "claims", "pools", "classes")
		onNode(t, recorded)
		claim := cluster.on(t, "claims", "claim-1", "nodes", "pools", "classes", "pods")
		assert.Equal(t, []string{"pool-1"}, rowNames(claim[1]))
		assert.Equal(t, []string{"class-1"}, rowNames(claim[2]))
		assert.Equal(t, graphquery.LinkedNo, claim[3].Linked, "the pods of its node are a second hop")
		opened, err := cluster.reads.service.Open(cluster.ctx, PluginGraphCaller{Plugin: "p2"}, recorded[1].Nodes[0].Resource.Handle)
		require.NoError(t, err, "the person opens the claim")
		assert.Equal(t, "claim-1", opened.Reference.Address.ID)

		// Where nothing is recorded, the walk of the connection finds the same rows.
		cluster.recordingOff()
		live := cluster.on(t, "nodes", "node-1", "pods", "claims", "pools", "classes")
		onNode(t, live)
		assert.Equal(t, rowNames(recorded[0]), rowNames(live[0]))

		cluster.manifests.edit(func(m *lentManifests) { m.borrower.Requires = nil })
		for _, answer := range cluster.on(t, "nodes", "node-1", "pods", "claims") {
			notLent(t, answer, answer.ID)
		}
		_, err = cluster.reads.service.Open(cluster.ctx, PluginGraphCaller{Plugin: "p2"}, recorded[1].Nodes[0].Resource.Handle)
		assert.Equal(t, "NOT_FOUND", classOf(err), "%v", err)
	})
}

// A type that the catalog gains while the connection is open is not known until the ingest has planned from it and listed it, and then it is linked.
func TestALinkedTypeThatAppearsIsNotKnownUntilItIsListed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := karpenterShape(t)
		require.Equal(t, graphquery.LinkedNo, cluster.on(t, "nodes", "node-1", "claims")[0].Linked, "the connection serves none")
		planning := make(chan struct{})
		declared := cluster.rig.provider.GetRelationshipsFunc
		cluster.rig.provider.GetRelationshipsFunc = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
			<-planning
			return declared(ctx, route, typ)
		}
		cluster.rig.provider.set("r1", karpenterDeclarations())
		cluster.recatalog(t, "r2", addType("claims"))

		unplanned := cluster.on(t, "nodes", "node-1", "claims")[0]
		assert.Equal(t, graphquery.LinkedUnknown, unplanned.Linked)

		close(planning)
		synctest.Wait()
		unlisted := cluster.on(t, "nodes", "node-1", "claims")
		if unlisted[0].Linked != graphquery.LinkedYes {
			assert.Equal(t, graphquery.LinkedUnknown, unlisted[0].Linked, "planned and not listed")
		}
	})
}

// A selector chooses by labels and names no resource: what it matches is no row, recorded or live.
func TestALentReadTakesNoMatchOfASelector(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		zone := map[string]string{"zone": "a"}
		cluster := declaredCluster{lentPage: newLentPage(t), members: map[string][]declaredMember{
			"pods":  {{id: "pod-busy", body: ingestSelectingPod("node-1", zone), labels: nil}},
			"nodes": {{id: "node-1", body: map[string]resourcev2.Value{}, labels: zone}, {id: "node-2", body: map[string]resourcev2.Value{}, labels: zone}},
		}}
		cluster.manifests.exports("pods", "nodes")
		cluster.manifests.asks([]string{"get"}, "pods", "nodes")
		cluster.declare(t, map[string][]resourcev2.RelationshipDescriptor{"pods": {ingestRunsOn(), ingestNodeSelector()}})

		for _, mode := range []string{"recorded", "live"} {
			if mode == "live" {
				cluster.recordingOff()
			}
			nodes := cluster.on(t, "pods", "pod-busy", "nodes")[0]
			assert.True(t, slices.Contains(rowNames(nodes), "node-1"), "%s: %v", mode, rowNames(nodes))
			assert.NotContains(t, rowNames(nodes), "node-2", mode)
			assert.Equal(t, graphquery.LinkedNo, cluster.on(t, "nodes", "node-2", "pods")[0].Linked, mode)
		}
	})
}

// What a card was not told is asked again when the host says that what a linked read rests on changed: a plan of what the types declare, and the end of a listing. Neither changes anything of the
// neighbourhood of the page's resource, so the watch of it says nothing.
func TestTheWindowIsToldWhenWhatAnUnknownAnswerRestsOnSettles(t *testing.T) {
	neighbours := func(t *testing.T, c declaredCluster) []string {
		t.Helper()
		subject := c.reads.busy
		subject.Reference.Incarnation = nil
		got, err := c.rig.a.service.Neighbourhood(c.rig.a.ctx, graphquery.NeighbourhoodRequest{Target: subject, Up: 1, Down: 1})
		require.NoError(t, err)
		var names []string
		for _, node := range got.Nodes {
			names = append(names, node.Resource.Reference.Address.Type+"/"+node.Resource.Reference.Address.ID)
		}
		slices.Sort(names)
		return names
	}
	declarations := map[string][]resourcev2.RelationshipDescriptor{"pods": {ingestRunsOn(), ingestDeclared(resourcev2.RelUses, "claims", resourcev2.EdgeOutgoing, ingestFieldPath("spec.claim"))}}
	arrange := func(t *testing.T) declaredCluster {
		t.Helper()
		cluster := declaredCluster{lentPage: newLentPage(t), members: map[string][]declaredMember{}}
		cluster.manifests.exports("claims")
		cluster.manifests.asks([]string{"get"}, "claims")
		return cluster
	}

	t.Run("a plan", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cluster := arrange(t)
			planning := make(chan struct{})
			declared := cluster.rig.provider.GetRelationshipsFunc
			cluster.rig.provider.GetRelationshipsFunc = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
				<-planning
				return declared(ctx, route, typ)
			}
			// A type that nothing declares a relationship to: the new plan follows what the old one did.
			cluster.recatalog(t, "r2", addType("claims"))
			synctest.Wait()
			require.Equal(t, graphquery.LinkedUnknown, cluster.on(t, "pods", "pod-busy", "claims")[0].Linked)
			before, shown := linkedNoticesOf(t, cluster), neighbours(t, cluster)

			close(planning)
			cluster.serve(nil)
			time.Sleep(time.Second)
			synctest.Wait()

			assert.Greater(t, linkedNoticesOf(t, cluster), before)
			assert.Equal(t, shown, neighbours(t, cluster))
			assert.Equal(t, graphquery.LinkedNo, cluster.on(t, "pods", "pod-busy", "claims")[0].Linked)
		})
	})

	t.Run("a listing", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cluster := arrange(t)
			cluster.rig.provider.set("r1", declarations)
			cluster.recatalog(t, "r2", addType("claims"))
			cluster.replan()
			var claims scriptedSourceOpen
			for claims.stream == nil {
				synctest.Wait()
				open := <-cluster.rig.provider.opens
				cluster.rig.sessions[open.request.Target.Route.Connection+"/"+open.request.Target.Type] = open
				if open.request.Target.Route.Connection == "busy" && open.request.Target.Type == "claims" {
					claims = open
				}
			}
			cluster.serve(nil)
			require.Equal(t, graphquery.LinkedUnknown, cluster.on(t, "pods", "pod-busy", "claims")[0].Linked, "being listed")
			before, shown := linkedNoticesOf(t, cluster), neighbours(t, cluster)

			ingestSnapshot(claims, resourcev2.EnumerationExhausted)
			time.Sleep(time.Second)
			synctest.Wait()
			require.True(t, cluster.rig.history.Drain(0))

			assert.Greater(t, linkedNoticesOf(t, cluster), before)
			assert.Equal(t, shown, neighbours(t, cluster))
			assert.Equal(t, graphquery.LinkedNo, cluster.on(t, "pods", "pod-busy", "claims")[0].Linked)
		})
	})
}

// Where nothing is recorded each ask is a walk, and the walks of one contribution ask the plugin what each type declares once.
func TestTheWalksOfOneContributionReadTheDeclarationsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := karpenterShape(t)
		cluster.declare(t, karpenterDeclarations(), "claims", "pools", "classes")
		cluster.recordingOff()
		var asked atomic.Int32
		declared := cluster.rig.provider.GetRelationshipsFunc
		cluster.rig.provider.GetRelationshipsFunc = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
			asked.Add(1)
			return declared(ctx, route, typ)
		}

		onNode(t, cluster.on(t, "nodes", "node-1", "pods", "claims", "pools", "classes"))

		// The catalog holds pods, nodes, claims, pools and classes.
		assert.EqualValues(t, 5, asked.Load())
	})
}

// The person records no resource history at all, or the host holds no index of keys, as in a build without a history: what the page's plugin declares is read live, as the Relationships section of the page reads it.
func TestWithoutAResourceHistoryTheDeclaredRowsAreStillRead(t *testing.T) {
	for name, without := range map[string]func(cluster *declaredCluster){
		"switched off": func(cluster *declaredCluster) {
			cluster.rig.settings.inactive.Store(true)
			cluster.rig.ingest.SettingsChanged()
		},
		"no index of keys": func(cluster *declaredCluster) { cluster.rig.ingest.keys.feed.Store(nil) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := karpenterShape(t)
				cluster.declare(t, karpenterDeclarations(), "claims", "pools", "classes")
				without(&cluster)
				cluster.serve(nil)
				cluster.rig.settleState()

				answers := cluster.on(t, "nodes", "node-1", "pods", "claims", "pools")

				assert.Len(t, answers[0].Nodes, graphquery.DefaultLinkedPerRoot)
				assert.True(t, answers[0].Truncated)
				assert.Equal(t, []string{"claim-1"}, rowNames(answers[1]))
				// Nothing is known of what keys would join, so an ask with no row is not a no.
				assert.Equal(t, graphquery.LinkedUnknown, answers[2].Linked)
				assert.Empty(t, answers[2].Nodes)
				for _, answer := range answers {
					assert.True(t, answer.Coverage.HistoryOff, "an answer that lacks what keys join says why")
				}
			})
		})
	}
}

// A type that the history does not follow, on a connection whose types carry links, has nothing linked: it is not one that is still to be listed.
func TestATypeThatTheHistoryDoesNotFollowIsNotKeptPendingByTheLinksOfAnother(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := declaredCluster{lentPage: newLentPage(t), members: map[string][]declaredMember{}}
		cluster.manifests.exports("cogs")
		cluster.manifests.asks([]string{"get"}, "cogs")
		cluster.rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{"pods": {ingestRunsOn()}})
		cluster.recatalog(t, "r2", func(catalog *resourcev2.Catalog) {
			addType("cogs")(catalog)
			catalog.Types[0].Links = []string{string(resourcev2.RelOwns)}
		})
		cluster.replan()
		cluster.serve(nil)

		answer := cluster.on(t, "pods", "pod-busy", "cogs")[0]

		assert.Equal(t, graphquery.LinkedNo, answer.Linked)
		assert.False(t, answer.Coverage.Partial)
		assert.Empty(t, answer.Coverage.Indexing)
	})
}

// The catalog of a connection changes, and for a moment the host holds none that lends: a card is told that its type is on its way, and is asked to read again once the host holds the catalog.
func TestACatalogThatIsNotHeldForAMomentIsAskedAgainOnceItIs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := declaredCluster{lentPage: newLentPage(t), members: map[string][]declaredMember{}}
		cluster.manifests.exports("pods")
		cluster.manifests.asks([]string{"get"}, "pods")
		require.Equal(t, []string{"held"}, rowNames(cluster.on(t, "pods", "pod-busy", "pods")[0]))
		planning := make(chan struct{})
		defer close(planning)
		declared := cluster.rig.provider.GetRelationshipsFunc
		cluster.rig.provider.GetRelationshipsFunc = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
			<-planning
			return declared(ctx, route, typ)
		}
		ctrl := cluster.rig.ingest.ctrl
		read := cluster.rig.provider.currentCatalog()
		cluster.rig.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := read(ctx, request)
			addType("cogs")(&catalog)
			return catalog, err
		})
		cluster.rig.provider.set("r2", nil)
		route := cluster.reads.busy.Route
		ctx := invocation.HostContext(t.Context())
		// The host keeps the catalog, and has not bound the connection to it yet: it holds none that says what a type is.
		admission, catalog, err := ctrl.routeCatalog(ctx, "p1", route)
		require.NoError(t, err)
		synctest.Wait()

		between := cluster.on(t, "pods", "pod-busy", "pods")[0]

		assert.Equal(t, graphquery.LinkedUnknown, between.Linked)
		if assert.Len(t, between.Coverage.Indexing, 1) {
			assert.Equal(t, "pods", between.Coverage.Indexing[0].Type)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		before := linkedNoticesOf(t, cluster)

		_, err = ctrl.resolveCatalogAuthorities(ctx, "p1", route, catalog, admission)
		require.NoError(t, err)
		time.Sleep(time.Second)
		synctest.Wait()

		assert.Greater(t, linkedNoticesOf(t, cluster), before)
		assert.Equal(t, []string{"held"}, rowNames(cluster.on(t, "pods", "pod-busy", "pods")[0]))
	})
}

// The changes of a connection that is being listed are told together.
func TestTheChangesOfAConnectionWithinAMomentAreToldOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := declaredCluster{lentPage: newLentPage(t), members: map[string][]declaredMember{}}
		cluster.on(t, "pods", "pod-busy", "pods")
		time.Sleep(time.Second)
		synctest.Wait()
		before := linkedNoticesOf(t, cluster)

		for range 5 {
			cluster.rig.ingest.stateChangedOf(ingestConnectionKey{pluginID: "p1", connection: "busy"})
			synctest.Wait()
		}
		time.Sleep(time.Second)
		synctest.Wait()

		assert.Equal(t, before+1, linkedNoticesOf(t, cluster))
	})
}

// linkedNoticesOf counts what was told of the linked reads of busy.
func linkedNoticesOf(t *testing.T, c declaredCluster) int {
	t.Helper()
	window, recorded := c.window.(*estatePerfWindow)
	require.True(t, recorded)
	window.mu.Lock()
	defer window.mu.Unlock()
	count := 0
	for _, event := range window.told {
		if payload, linked := event.Data.(LinkedChangedPayload); linked && event.Name == EventLinkedChanged && payload.ConnectionID == "busy" {
			count++
		}
	}
	return count
}
