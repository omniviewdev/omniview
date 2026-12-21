package graphquery

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The Ingress proof of the graph queries, as a watch sees it: an Ingress of the Kubernetes plugin names a security group of the AWS plugin only by the value of a key, and the
// history joins them when it reads. A watch on the Ingress is woken by a change of the security group, which no plugin tells the other plugin of.

// ingressRig is the rig with the two plugins of the Ingress fixture recorded to its history, and a caller that reads both.
type ingressRig struct {
	*watchRig
	fixture  *graphhistorytest.IngressFixture
	recorded graphhistorytest.Recorded
	ingress  string
}

func newIngressRig(t testing.TB) *ingressRig {
	t.Helper()
	rig := newWatchRig(t, true)
	rig.hub.policy = linkPolicy(rig.sources)
	fixture := graphhistorytest.NewIngressFixture()
	recorded, err := fixture.Record(context.Background(), rig.ref)
	require.NoError(t, err)
	rig.settle()
	var kube, cloud []access.Observed
	for _, population := range recorded.Populations {
		observed := access.Observed{Type: population.Type, Authority: "authority-of-" + population.Type, Environment: population.Environment, Scopes: []string{population.Scope}}
		if population.Environment == recorded.Environments["kubernetes"] {
			kube = append(kube, observed)
		} else {
			cloud = append(cloud, observed)
		}
	}
	for _, observed := range [][]access.Observed{kube, cloud} {
		slices.SortFunc(observed, func(a, b access.Observed) int { return compareText(a.Type, b.Type) })
	}
	rig.sources.set(accesstest.Connection{Key: access.Key{Plugin: "kubernetes", Connection: "k1"}, Provider: "kubernetes", Observed: kube, Unobserved: nil})
	rig.sources.set(accesstest.Connection{Key: access.Key{Plugin: "aws", Connection: "a1"}, Provider: "aws", Observed: cloud, Unobserved: nil})
	var ingress string
	for _, link := range fixture.Links() {
		if link.To == fixture.SharedSecurityGroup() && strings.HasPrefix(link.From, "kubernetes/ingresses/") {
			ingress = strings.TrimPrefix(link.From, "kubernetes/ingresses/")
			break
		}
	}
	require.NotEmpty(t, ingress, "an Ingress of the fixture uses the shared security group")
	return &ingressRig{watchRig: rig, fixture: fixture, recorded: recorded, ingress: ingress}
}

// securityGroup gives a security group of the fixture the keys it has, or none, as a new version of the resource.
func (r *ingressRig) securityGroup(id string, withKeys bool) {
	r.t.Helper()
	resource, found := r.fixture.Resource(id)
	require.True(r.t, found)
	var keys []graphhistory.Key
	if withKeys {
		keys, _ = r.fixture.Keys(resource)
	}
	population := graphhistory.Population{Environment: r.recorded.Environments["aws"], Type: resource.Type, Scope: resource.Scope}
	r.ref.Pass()
	require.NoError(r.t, r.ref.Update(population, []graphhistory.Upsert{{
		Scope: resource.Scope, Name: resource.Name, Incarnation: "", Keys: keys, Labels: resource.Labels, WithheldLabels: nil, Attributes: resource.Body,
		SourceRevision: "", EventTime: "", Edges: nil, EdgeOrigins: nil,
	}}, nil))
	require.NoError(r.t, r.ref.Flush(context.Background()))
}

func (r *ingressRig) root() *WatchChanges {
	return &WatchChanges{
		Connections: []WatchConnection{{PluginID: "aws", Connection: "a1", Types: nil}},
		Root: &WatchRoot{
			Target: Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "k1"}, Reference: &resourcev2.ResourceReference{
				Address: resourcev2.ResourceAddress{
					Provider: "kubernetes", Authority: "authority-of-ingresses", Type: "ingresses", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "shop"}}, ID: r.ingress,
				},
				Incarnation: nil,
			}},
			Up: 1, Down: 1, Relationships: nil, Links: true,
		},
	}
}

func TestWatchALinkThatOpensWhenTheFarEndChangesInAnotherPluginWakesAWatchOnTheLinkedResource(t *testing.T) {
	rig := newIngressRig(t)
	shared := rig.fixture.SharedSecurityGroup()
	rig.securityGroup(shared, false)
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchRoot(window, ctx, rig.root())
	require.NotEmpty(t, watched.Cursor)
	require.Len(t, rig.hub.watches.entries, 1)

	rig.securityGroup(shared, true)
	rig.settle()
	rig.step()
	require.Len(t, rig.log.of(watched.Token), 1, "a change of the keys of the security group, in the environment of another plugin, wakes the watch on the Ingress that uses it")
	assert.Equal(t, 1, rig.reader.calls("Changes"), "one read of the history said that the neighbourhood changed")

	delta := rig.next(window, ctx, watched, watched.Cursor)
	fromIngress := func(edge EdgeChange) bool { return edge.Source.Reference.Address.ID == rig.ingress }
	require.NotEmpty(t, delta.Edges, "the delta holds the links that opened: the one of the Ingress, and the one of the load balancer that lists the same group")
	require.Len(t, slices.DeleteFunc(slices.Clone(delta.Edges), func(edge EdgeChange) bool { return !fromIngress(edge) }), 1)
	link := delta.Edges[slices.IndexFunc(delta.Edges, fromIngress)]
	assert.Equal(t, ChangeAdded, link.Kind)
	assert.Equal(t, OriginKeys, link.Origin)
	require.NotNil(t, link.Via)
	assert.Equal(t, graphhistorytest.KeyVPCID, link.Via.Kind)
	assert.Equal(t, "uses-"+graphhistorytest.KeyVPCID, link.Via.Rule)
	assert.Empty(t, link.Via.Value, "the value of a key is not told: only the host's table of kinds says whether a window may see it")
	assert.Equal(t, rig.ingress, link.Source.Reference.Address.ID, "the link reads from the Ingress that refers to the key")
	assert.Equal(t, strings.TrimPrefix(shared, "aws/securitygroups/"), link.Target.Reference.Address.ID)
	assert.Equal(t, "a1", link.Target.Route.Connection, "the far end is named in the caller's terms: its plugin and its connection")
	require.NotEmpty(t, delta.Keys, "and the key that the security group gained")
	assert.Equal(t, ChangeAdded, delta.Keys[0].Kind)
	assert.Equal(t, graphhistorytest.KeyVPCID, delta.Keys[0].KeyKind)
	assert.NotContains(t, jsonOf(t, delta), string(rig.recorded.Environments["aws"]), "no environment handle")

	rig.securityGroup(shared, false)
	rig.settle()
	rig.advance(WatchInterval)
	require.Len(t, rig.log.of(watched.Token), 2, "and when it closes")
	closed := rig.next(window, ctx, watched, delta.Cursor)
	require.NotEmpty(t, closed.Edges)
	assert.Equal(t, ChangeRemoved, closed.Edges[slices.IndexFunc(closed.Edges, fromIngress)].Kind)

	reads := rig.reader.calls("Changes")
	rig.securityGroup("aws/securitygroups/sg-0a1b2c3d4e5f60004", false)
	rig.settle()
	rig.advance(WatchInterval)
	assert.Len(t, rig.log.of(watched.Token), 2, "a change of a security group that no resource of the neighbourhood uses wakes the read and not the window")
	assert.Equal(t, reads+1, rig.reader.calls("Changes"), "it cost one read of the history")
}

func TestWatchAChangeInAnotherPluginDoesNotWakeAWatchThatCannotReadIt(t *testing.T) {
	rig := newIngressRig(t)
	window, ctx := rig.window()
	changes := rig.root()
	changes.Connections = nil
	watched := rig.watchRoot(window, ctx, changes)
	shared := rig.fixture.SharedSecurityGroup()

	rig.securityGroup(shared, false)
	rig.settle()
	rig.step()
	require.Empty(t, rig.log.of(watched.Token), "the AWS connection is not in the reach of a watch that does not name it: the far end is not read, and its change is not told")
	assert.Zero(t, rig.reader.calls("Changes"))
}
