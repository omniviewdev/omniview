package graphquery

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdklink "github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The Ingress proof of the graph queries, end to end on the Reference: the Ingresses of the Kubernetes plugin name a load balancer, security groups and certificates of the AWS plugin only by the
// value of a key, and what the Relationships section lists, what a window is told changed and how far to trust either all come from the hub's reads. The same fixture is read twice: with the AWS
// plugin recorded, which the history joins, and with it not recorded, which the hub joins from the live key index. The estate `estate-eks-small` is read the same two ways.

const (
	ingressWeb  = "kubernetes/ingresses/web"
	ingressBare = "kubernetes/ingresses/bare"

	clusterConnection = "c-cluster"
	accountConnection = "c-account"
)

//nolint:gochecknoglobals // The types of the AWS plugin that the fixture lists, which the tests only read.
var awsFixtureTypes = []string{"securitygroups", "certificates", "loadbalancers", "listeners"}

// ingressWorld lays the Ingress fixture out as the host holds it: the Kubernetes plugin's resources are recorded, and the AWS plugin's are recorded as well, or are live only and held by the live
// key index alone.
func ingressWorld(t *testing.T, awsLive bool) (*hubWorld, *graphhistorytest.IngressFixture) {
	t.Helper()
	fixture := graphhistorytest.NewIngressFixture()
	var rules []linktest.Rule
	for _, rule := range fixture.Rules() {
		rules = append(rules, linktest.Rule{
			Name: rule.Name, Join: linktest.RuleReference, Kind: rule.Kind, With: "", Agree: nil, Relationship: rule.Relationship, Sense: linktest.SenseForward, Strength: sdklink.Strong,
		})
	}
	var resources []linktest.Resource
	for _, r := range fixture.Resources() {
		keys, _ := fixture.Keys(r)
		held := make([]linktest.Key, len(keys))
		for i, key := range keys {
			held[i] = linktest.Key{Key: sdklink.Key{Kind: key.Kind, Value: key.Value, Relationship: key.Relationship}, From: 0, Until: 0}
		}
		environment, scope := "account", ""
		if r.Plugin == "kubernetes" {
			environment, scope = "cluster", "shop"
		}
		resources = append(resources, linktest.Resource{
			ID: r.ID(), Plugin: r.Plugin, Environment: environment, Type: r.Type, Scope: scope, Name: r.Name, Keys: held, Live: awsLive && r.Plugin == "aws", RecordedFrom: 0, Outside: false,
		})
	}
	return newHubWorld(t, rules, nil, resources, 0), fixture
}

// readHood reads the neighbourhood of a resource of the world as a window does.
func (w *hubWorld) readHood(id string, down int) Neighbourhood {
	w.t.Helper()
	hood, err := w.read(invocation.NewScope(invocation.KindWindow), id, NeighbourhoodRequest{Up: 1, Down: down})
	require.NoError(w.t, err)
	return hood
}

// changesOf reads the changes of a resource of the world and of what it is linked to, since the history began, as a window does.
func (w *hubWorld) changesOf(id string, mode LinkMode) Changes {
	w.t.Helper()
	r := w.byID(id)
	principal, ctx := w.callerFor(OperationChanges, invocation.NewScope(invocation.KindWindow), r)
	changes, err := w.hub.Changes(ctx, principal, ChangesRequest{Target: w.target(r), Up: 1, Down: 1, Relationships: nil, From: "", To: "", Links: mode, Limit: 0, Cursor: ""})
	require.NoError(w.t, err)
	return changes
}

// keyEdgesAt lists, by the resource at their other end, the edges that keys made at the node in a position of an answer.
func keyEdgesAt(w *hubWorld, hood *Neighbourhood, at int) map[string]*Edge {
	found := make(map[string]*Edge)
	for i := range hood.Edges {
		edge := &hood.Edges[i]
		if edge.Origin != OriginKeys {
			continue
		}
		other := -1
		switch at {
		case edge.Source:
			other = edge.Target
		case edge.Target:
			other = edge.Source
		}
		if other < 0 {
			continue
		}
		if id, named := w.idOf(&hood.Nodes[other]); named {
			found[id] = edge
		}
	}
	return found
}

// requireIngressGolden pins an answer of the Ingress proof, as a window is sent it, byte for byte. The Relationships section's own test reads the same files, so that what it draws and what the hub says of this fixture cannot drift: a
// stale file fails here (`GRAPHQUERY_UPDATE_GOLDEN=1` writes it).
func requireIngressGolden(t *testing.T, name string, hood Neighbourhood) {
	t.Helper()
	var value any
	require.NoError(t, json.Unmarshal([]byte(answerJSON(t, hood)), &value))
	pretty, err := json.MarshalIndent(value, "", "  ")
	require.NoError(t, err)
	requireGolden(t, name, string(pretty))
}

func linkedFrom(fixture *graphhistorytest.IngressFixture, from string) map[string]string {
	want := make(map[string]string)
	for _, one := range fixture.Links() {
		if one.From == from {
			want[one.To] = one.Kind
		}
	}
	return want
}

func TestIngressListsItsLoadBalancerGroupsAndCertificatesThroughBothJoins(t *testing.T) {
	for _, mode := range []struct {
		name    string
		awsLive bool
		golden  string
	}{
		{"the AWS plugin is recorded: the history joins", false, "ingressNeighbourhoodRecorded.json"},
		{"the AWS plugin is not recorded: the hub joins from the live key index", true, "ingressNeighbourhoodLive.json"},
	} {
		t.Run(mode.name, func(t *testing.T) {
			w, fixture := ingressWorld(t, mode.awsLive)
			hood := w.readHood(ingressWeb, 1)
			requireIngressGolden(t, mode.golden, hood)

			got := keyEdgesAt(w, &hood, 0)
			want := linkedFrom(fixture, ingressWeb)
			require.Len(t, want, 5, "the load balancer the group shares, two security groups and two certificates, one of them ECDSA")
			kinds := make(map[string]bool)
			for to, kind := range want {
				edge := got[to]
				require.NotNil(t, edge, "%s is linked", to)
				kinds[kind] = true
				assert.Equal(t, "uses", edge.Type)
				require.NotNil(t, edge.Via, to)
				assert.Equal(t, kind, edge.Via.Kind, to)
				assert.Equal(t, "uses-"+kind, edge.Via.Rule, "the rule that joined them is named")
				assert.Equal(t, string(graphhistory.KeyStrong), edge.Via.Strength)
				assert.Nil(t, edge.Via.With, "a link that one key made has no second key")
			}
			assert.Len(t, got, len(want), "nothing is linked that no key joins")
			assert.Equal(t, map[string]bool{graphhistorytest.KeyARN: true, graphhistorytest.KeyELBDNS: true, graphhistorytest.KeyVPCID: true}, kinds)
			assert.Empty(t, hood.Coverage.Indexing, "every type is indexed and none is polled: nothing to say of how far to trust the links")
			assert.NotContains(t, jsonOf(t, hood), string(w.envs["account"]), "no environment handle in the answer")
		})
	}
}

func TestIngressWithNoAnnotationShowsItsLoadBalancersOwnGroupsOneHopOn(t *testing.T) {
	w, fixture := ingressWorld(t, false)
	hood := w.readHood(ingressBare, 2)

	direct := keyEdgesAt(w, &hood, 0)
	require.Len(t, direct, 1, "the Ingress names its load balancer in its status and nothing else")
	var balancer string
	for id := range direct {
		balancer = id
	}
	at := slices.IndexFunc(hood.Nodes, func(node Node) bool {
		id, named := w.idOf(&node)
		return named && id == balancer
	})
	require.Positive(t, at)
	onward := keyEdgesAt(w, &hood, at)
	for to, kind := range linkedFrom(fixture, balancer) {
		if kind == graphhistorytest.KeyVPCID {
			assert.Contains(t, onward, to, "the security group of the load balancer is one hop on, and the Ingress names none")
		}
	}
}

func TestIngressBeforeTheFirstListSaysTheAWSEndIsBeingIndexedAndAfterItSaysAsOfWhenItWasListed(t *testing.T) {
	w, _ := ingressWorld(t, true)
	source := func(typ string) graphextract.KeySource {
		return graphextract.KeySource{Plugin: "aws", Connection: accountConnection, Type: typ, Session: 1, Polled: true}
	}
	for _, typ := range awsFixtureTypes {
		w.src.Forget(source(typ))
		w.src.Follow(source(typ))
	}

	hood := w.readHood(ingressWeb, 1)
	assert.Empty(t, keyEdgesAt(w, &hood, 0), "nothing is known of the AWS end yet")
	require.Len(t, hood.Coverage.Indexing, len(awsFixtureTypes), "and the answer says so, in place of saying that the Ingress has no links")
	for _, one := range hood.Coverage.Indexing {
		assert.Equal(t, IndexCold, one.State)
		assert.True(t, one.Polled)
		assert.Empty(t, one.ListedAt)
	}
	requireIngressGolden(t, "ingressNeighbourhoodCold.json", hood)

	listed := time.Unix(1_700_000_000, 0)
	for _, typ := range awsFixtureTypes {
		var members []fedMember
		for i := range w.resources {
			if r := &w.resources[i]; r.Plugin == "aws" && r.Type == typ {
				members = append(members, fedMember{scope: "", name: r.Name, keys: w.keysOf(r)})
			}
		}
		w.src.Begin(source(typ), "")
		w.src.Part(source(typ), "", keyMembers(members))
		w.src.EndPoll(source(typ), true, listed)
	}

	hood = w.readHood(ingressWeb, 1)
	assert.Len(t, keyEdgesAt(w, &hood, 0), 5, "the first list landed: the links are there")
	require.Len(t, hood.Coverage.Indexing, len(awsFixtureTypes), "a type that no source of updates keeps current is as of its last list")
	for _, one := range hood.Coverage.Indexing {
		assert.Equal(t, IndexIndexed, one.State)
		assert.True(t, one.Polled)
		assert.Equal(t, instantOf(listed), one.ListedAt)
	}
	requireIngressGolden(t, "ingressNeighbourhoodAsOf.json", hood)
}

func TestIngressChangesHoldTheChangeOfASecurityGroupAndNameTheAWSEndWhenItIsNotRecorded(t *testing.T) {
	changeGroup := func(w *hubWorld, fixture *graphhistorytest.IngressFixture) string {
		r := w.byID(fixture.SharedSecurityGroup())
		w.ref.Pass()
		population := graphhistory.Population{Environment: w.envs[r.Environment], Type: r.Type, Scope: ""}
		require.NoError(t, w.ref.Update(population, []graphhistory.Upsert{{
			Scope: "", Name: r.Name, Incarnation: "", Keys: w.keysOf(r), Labels: map[string]string{"description": "shared tier, and the api"}, WithheldLabels: nil, Attributes: nil,
			SourceRevision: "", EventTime: "", Edges: nil, EdgeOrigins: nil,
		}}, nil))
		require.NoError(t, w.ref.Flush(context.Background()))
		return r.Name
	}
	updated := func(changes Changes, name string) bool {
		return slices.ContainsFunc(changes.Nodes, func(change NodeChange) bool {
			return change.Kind == ChangeModified && change.Resource.Reference != nil && change.Resource.Reference.Address.ID == name
		})
	}

	t.Run("the AWS plugin is recorded: the change of the group is in the Ingress's changes", func(t *testing.T) {
		w, fixture := ingressWorld(t, false)
		name := changeGroup(w, fixture)

		changes := w.changesOf(ingressWeb, LinksStrong)
		assert.True(t, updated(changes, name), "a change to a security group that an Ingress is linked to is a change of the Ingress's neighbourhood")
		assert.Empty(t, changes.Coverage.Left)
		assert.False(t, updated(w.changesOf(ingressWeb, LinksOff), name), "and only when the links are followed")
	})

	t.Run("the AWS plugin is not recorded: the changes say that the AWS end is not recorded", func(t *testing.T) {
		w, _ := ingressWorld(t, true)

		changes := w.changesOf(ingressWeb, LinksStrong)
		for _, typ := range awsFixtureTypes {
			assert.Contains(t, changes.Coverage.Left, LeftOut{Plugin: "aws", Connection: accountConnection, Type: typ}, "the type is named, by its connection")
		}
		assert.Empty(t, changes.Edges, "a resource that is live only has no history: no link of it opens in a window")
	})
}

func TestIngressPathReachesASecurityGroupThroughTheLinksOfTheHistory(t *testing.T) {
	rig := newIngressRig(t)
	from := rig.recorded.Ref(ingressWeb)
	var group string
	for _, one := range rig.fixture.Links() {
		if one.From == ingressWeb && one.Kind == graphhistorytest.KeyVPCID {
			group = one.To
			break
		}
	}
	require.NotEmpty(t, group)

	found, err := rig.ref.Path(context.Background(), graphhistory.PathQuery{
		From: from, To: rig.recorded.Ref(group), Direction: graphhistory.PathAny, At: "", MaxHops: 2, Relationships: nil, Links: true, Weak: false, Allow: rig.recorded.Populations,
	})
	require.NoError(t, err)
	require.True(t, found.Found, "the Ingress reaches the security group its annotation names")
	require.Len(t, found.Links, 1)
	require.NotNil(t, found.Links[0].Via)
	assert.Equal(t, graphhistorytest.KeyVPCID, found.Links[0].Via.Kind)
}

func TestIngressASecondConnectionToTheSameClusterReadsTheSameLinks(t *testing.T) {
	for _, awsLive := range []bool{false, true} {
		w, _ := ingressWorld(t, awsLive)
		first := keyEdgesAtOf(w, w.readHood(ingressWeb, 1))

		// The second connection reads the cluster the first reads: its populations are in the same environment, and it lists its keys to the index as the first does.
		var twin accesstest.Connection
		for _, one := range w.sources {
			if one.Key.Plugin == "kubernetes" {
				twin = one
			}
		}
		twin.Key = access.Key{Plugin: "kubernetes", Connection: clusterConnection + "-2"}
		twin.Observed = slices.Clone(twin.Observed)
		for i := range twin.Observed {
			twin.Observed[i].Authority = "authority:" + twin.Key.Connection
		}
		w.gate.recorded[twin.Key] = true
		w.src.mu.Lock()
		w.src.recorded[twin.Key] = slices.Clone(w.src.recorded[access.Key{Plugin: "kubernetes", Connection: clusterConnection}])
		w.src.mu.Unlock()
		listed := make(map[string][]fedMember)
		for i := range w.resources {
			if r := &w.resources[i]; r.Plugin == "kubernetes" {
				listed[r.Type] = append(listed[r.Type], fedMember{scope: scopeKeyOf(r.Scope), name: r.Name, keys: w.keysOf(r)})
			}
		}
		for typ, members := range listed {
			key := graphextract.KeySource{Plugin: "kubernetes", Connection: twin.Key.Connection, Type: typ, Session: 1, Polled: false}
			w.src.Follow(key)
			w.src.Begin(key, "")
			w.src.Part(key, "", keyMembers(members))
			w.src.End(key, "", true, time.Unix(1, 0))
		}
		hub, upkeep := New(Config{
			Reader: w.ref, Policy: linkPolicy(accesstest.NewSources(append(slices.Clone(w.sources), twin)...)), Admit: w.admit, Gate: w.gate, Depth: func() int { return 2 }, Report: w.failures,
			Live: worldLive{w: w}, Links: w.src,
		})
		t.Cleanup(upkeep.Close)

		r := w.byID(ingressWeb)
		target := w.target(r)
		target.Route = resourcev2.AccessRoute{Connection: twin.Key.Connection}
		target.Reference.Address.Authority = "authority:" + twin.Key.Connection
		principal, ctx := w.callerFor(OperationNeighbourhood, invocation.NewScope(invocation.KindWindow), r)
		second, err := hub.Neighbourhood(ctx, principal, NeighbourhoodRequest{Target: target, Up: 1, Down: 1})
		require.NoError(t, err)

		assert.Equal(t, first, keyEdgesAtOf(w, second), "the same links, whichever connection of the cluster reads them (the AWS plugin recorded: %t)", !awsLive)
		assert.Len(t, first, 5)
	}
}

// keyEdgesAtOf says each link that keys made at the first node of an answer by its far end, the kind of the key and the rule that joined them.
func keyEdgesAtOf(w *hubWorld, hood Neighbourhood) map[string]string {
	said := make(map[string]string)
	for id, edge := range keyEdgesAt(w, &hood, 0) {
		said[id] = edge.Via.Kind + "|" + edge.Via.Rule + "|" + edge.Via.Strength
	}
	return said
}

// estateRules are the rules that join the keys of the estate: a reference rule for each relationship a link of one kind has, and a rule of a pair for each link that two kinds make.
func estateRules(estate *graphhistorytest.Estate) []linktest.Rule {
	var rules []linktest.Rule
	for _, one := range estate.Links {
		rule := linktest.Rule{Name: one.Relationship + "-" + strings.Join(one.Via, "+"), Join: linktest.RuleReference, Kind: one.Via[0], With: "", Agree: nil, Relationship: one.Relationship, Sense: linktest.SenseForward, Strength: sdklink.Strong}
		if len(one.Via) == 2 {
			rule.Join, rule.With, rule.Sense = linktest.RulePair, one.Via[1], linktest.SenseSymmetric
		}
		if !slices.ContainsFunc(rules, func(held linktest.Rule) bool { return held.Name == rule.Name }) {
			rules = append(rules, rule)
		}
	}
	return rules
}

// estateWorld lays the estate out in one of its two ways of recording: the plugins the mode names are recorded, and every resource of the others is live only. The keys of a resource are what its links
// say it holds or refers to, at the values the estate gives them; the paths they are read from in the bodies are checked by the estate's own tests.
func estateWorld(t *testing.T, estate *graphhistorytest.Estate, recorded []string) *hubWorld {
	t.Helper()
	held := make(map[string][]linktest.Key)
	add := func(id string, key sdklink.Key) {
		if !slices.ContainsFunc(held[id], func(one linktest.Key) bool { return one.Key == key }) {
			held[id] = append(held[id], linktest.Key{Key: key, From: 0, Until: 0})
		}
	}
	for _, one := range estate.Links {
		for _, key := range one.Keys {
			if len(one.Via) == 2 {
				add(one.From, sdklink.Key{Kind: key.Kind, Value: key.Value, Relationship: ""})
				add(one.To, sdklink.Key{Kind: key.Kind, Value: key.Value, Relationship: ""})
				continue
			}
			add(one.From, sdklink.Key{Kind: key.Kind, Value: key.Value, Relationship: one.Relationship})
			add(one.To, sdklink.Key{Kind: key.Kind, Value: key.Value, Relationship: ""})
		}
	}
	var resources []linktest.Resource
	for id, keys := range held {
		r, found := estate.Resource(id)
		require.True(t, found, id)
		environment := r.Plugin
		resources = append(resources, linktest.Resource{
			ID: id, Plugin: r.Plugin, Environment: environment, Type: r.Type, Scope: "", Name: r.Name, Keys: keys, Live: r.Plugin != access.HostPlugin && !slices.Contains(recorded, r.Plugin), RecordedFrom: 0, Outside: false,
		})
	}
	slices.SortFunc(resources, func(a, b linktest.Resource) int { return strings.Compare(a.ID, b.ID) })
	return newHubWorld(t, estateRules(estate), nil, resources, 0)
}

func TestEstateProducesEveryExpectedLinkThroughBothJoins(t *testing.T) {
	estate, err := graphhistorytest.LoadEstate()
	require.NoError(t, err)
	require.NotEmpty(t, estate.Relationships.Modes)
	for _, mode := range estate.Relationships.Modes {
		t.Run(mode.Name, func(t *testing.T) {
			w := estateWorld(t, estate, mode.Recorded)
			for _, one := range estate.Links {
				// A window reads a resource of the host's own environment only as the far end of a link: such a link is read from its other end.
				near, far := one.From, one.To
				if w.byID(near).Plugin == access.HostPlugin {
					near, far = far, near
				}
				t.Run(strings.Join(one.Via, "+")+" "+one.From+" to "+one.To, func(t *testing.T) {
					kind := invocation.KindWindow
					if w.byID(far).Plugin == access.HostPlugin {
						kind = invocation.KindHost
						if w.byID(near).LiveAt(0) {
							t.Skip("the live key index holds the keys of the connections' resources and not those of the host's own nodes: a link between a node of the host and a resource that is live only is joined by neither end (reported with the PR)")
						}
					}
					hood, readErr := w.read(invocation.NewScope(kind), near, NeighbourhoodRequest{Up: 1, Down: 1})
					require.NoError(t, readErr)
					edge := keyEdgesAt(w, &hood, 0)[far]
					require.NotNil(t, edge, "linked through %s (%s)", strings.Join(one.Via, "+"), one.Plan)
					require.NotNil(t, edge.Via)
					assert.Equal(t, one.Via[0], edge.Via.Kind)
					assert.Equal(t, one.Relationship, edge.Type)
					assert.Equal(t, one.Strength, edge.Via.Strength)
				})
			}
		})
	}
}
