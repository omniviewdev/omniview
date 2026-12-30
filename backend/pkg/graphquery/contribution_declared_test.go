package graphquery

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a contributor is linked to by the relationships that the page's plugin declares: one hop from the subject, both ways, those alone that name their other end.

// lender lends every type that is asked of it, but those that a test takes away.
// cluster is the key of the one connection of the declared world.
func cluster() access.Key { return access.Key{Plugin: ofCluster, Connection: "c-k"} }

type lender struct {
	never, unread map[string]bool
	gone          bool
}

func (l *lender) Terms(_ context.Context, _ string, _ access.Key, _ string, types []string) ([]access.Terms, error) {
	terms := make([]access.Terms, len(types))
	for i, typ := range types {
		terms[i] = access.Terms{Running: true, Asked: !l.gone, Exported: true, Granted: true, Listed: !l.unread[typ], NeverLent: l.never[typ]}
	}
	return terms, nil
}

// declaredWorld is a node with its pods, its claim and the pool of the node. A pod declares the node it runs on, a node the claim that owns it, a claim its pool and its class, and a service
// selects pods by their labels. Nothing carries a key but the node's own.
type declaredWorld struct {
	*hubWorld
	lends *lender
}

const ofCluster = "kubernetes"

func clusterResource(typ, name string, live bool, keys ...linktest.Key) linktest.Resource {
	return linktest.Resource{ID: typ + "/" + name, Plugin: ofCluster, Environment: "k", Type: typ, Scope: "", Name: name, Keys: keys, Live: live, RecordedFrom: 0, Outside: false}
}

func clusterTypes() []ConnectionDeclarations {
	declares := func(typ string, relations ...TypeRelation) TypeDeclaration {
		return TypeDeclaration{Type: typ, Holds: nil, Refers: nil, Targets: nil, Relations: relations}
	}
	names := func(target, relationship, label string) TypeRelation {
		return TypeRelation{Target: target, Relationship: relationship, Label: label, Selects: false}
	}
	return []ConnectionDeclarations{{Plugin: ofCluster, Connection: "c-k", Planned: true, Types: []TypeDeclaration{
		declares("classes"),
		declares("claims", names("pools", "owns", "owned by"), names("classes", "uses", "uses")),
		declares("nodes", names("claims", "owns", "owned by"), names("pools", "member_of", "member of")),
		declares("pods", names("nodes", "runs_on", "runs on")),
		declares("pools"),
		declares("services", TypeRelation{Target: "pods", Relationship: "selects", Label: "selects", Selects: true}),
		declares("volumes", names("nodes", "uses", "uses")),
	}}}
}

func newDeclaredWorld(t *testing.T, pods int, recorded bool) declaredWorld {
	t.Helper()
	resources := []linktest.Resource{
		clusterResource("nodes", "n1", !recorded, linktest.Key{Key: link.Key{Kind: "arn", Value: "i-1", Relationship: ""}, From: 0, Until: 0}),
		clusterResource("claims", "c1", !recorded), clusterResource("pools", "pool1", !recorded), clusterResource("classes", "class1", !recorded),
		clusterResource("services", "web", !recorded), clusterResource("volumes", "v1", !recorded),
	}
	for i := range pods {
		resources = append(resources, clusterResource("pods", fmt.Sprintf("p%04d", i), !recorded))
	}
	lends := &lender{never: map[string]bool{}, unread: map[string]bool{}, gone: false}
	w := declaredWorld{hubWorld: newHubWorld(t, nil, nil, resources, 0, access.WithLending(lends)), lends: lends}
	w.wholly()
	w.src.declared = clusterTypes()
	if recorded {
		for i := range pods {
			w.edge(t, "pods", fmt.Sprintf("p%04d", i), graphhistory.SenseForward, "runs_on", "runs on", "nodes", "n1")
		}
		w.edge(t, "nodes", "n1", graphhistory.SenseInverse, "owns", "owned by", "claims", "c1")
		w.edge(t, "claims", "c1", graphhistory.SenseInverse, "owns", "owned by", "pools", "pool1")
		w.edge(t, "services", "web", graphhistory.SenseForward, "selects", "selects", "pods", "p0000")
	}
	return w
}

// edge records that a resource holds an edge, beside those it was recorded with.
func (w declaredWorld) edge(t *testing.T, typ, name string, sense graphhistory.Sense, relationship, label, target, targetName string) {
	t.Helper()
	held := w.byName(typ, name)
	env := w.envs[held.Environment]
	origin := relationship + "/" + target
	var upsert graphhistory.Upsert
	upsert.Scope, upsert.Name, upsert.Keys = scopeKeyOf(held.Scope), held.Name, w.keysOf(held)
	upsert.Edges = []graphhistory.Edge{{Relationship: relationship, Sense: sense, Label: label, Target: graphhistory.Ref{Environment: env, Type: target, Scope: "", Name: targetName}, Origin: origin, Attributes: nil}}
	upsert.EdgeOrigins = []string{origin}
	require.NoError(t, w.ref.Update(graphhistory.Population{Environment: env, Type: typ, Scope: ""}, []graphhistory.Upsert{upsert}, nil))
}

// of asks, as karpenter, a plugin that owns no type, what the node is linked to of types of the page's plugin, an ask for each.
func (w declaredWorld) of(t *testing.T, subject string, kinds ...string) []AskAnswer {
	t.Helper()
	asks := make([]LinkedAsk, len(kinds))
	for i, kind := range kinds {
		asks[i] = LinkedAsk{ID: kind, Of: ofCluster, Kinds: []string{kind}, Relationships: nil, Weak: false}
	}
	return w.asked(t, "karpenter", subject, asks...).Asks
}

// saidOf is what a row says of its edge: the relationship, whether it reads from the subject, and whether a key made it.
func saidOf(answer AskAnswer) []string {
	said := []string{}
	for i, edge := range answer.Edges {
		way := "from"
		if edge.Source != 0 {
			way = "to"
		}
		via := ""
		if edge.Via != nil {
			via = " via " + edge.Via.Kind
		}
		said = append(said, fmt.Sprintf("%s %s %s%s", answer.Nodes[i].Resource.Reference.Address.ID, way, edge.Type, via))
	}
	return said
}

func TestALentAskFollowsTheDeclaredRelationshipsBothWaysAndOneHop(t *testing.T) {
	w := newDeclaredWorld(t, 36, true)

	got := w.of(t, "nodes/n1", "pods", "claims", "pools", "classes")

	assert.Equal(t, LinkedYes, got[0].Linked)
	assert.Len(t, got[0].Nodes, DefaultLinkedPerRoot)
	assert.True(t, got[0].Truncated, "36 pods run on the node")
	assert.Contains(t, saidOf(got[0]), "p0000 to runs_on")
	// The owner of the node, which the node declares itself.
	assert.Equal(t, []string{"c1 to owns"}, saidOf(got[1]))
	assert.False(t, got[1].Truncated)
	// The pool is two hops away: the node owns no edge to it here, and the claim does.
	assert.Equal(t, LinkedNo, got[2].Linked, "a second hop gives nothing")
	assert.Equal(t, LinkedNo, got[3].Linked, "a second hop gives nothing")
	for _, answer := range got {
		assert.False(t, answer.Coverage.Partial, answer.ID)
		for _, node := range answer.Nodes {
			assert.NotEmpty(t, node.Resource.Handle)
			assert.Empty(t, node.Attributes)
		}
	}
	// A relationship that is a value of a label is a reference as any other.
	w.edge(t, "nodes", "n1", graphhistory.SenseForward, "member_of", "member of", "pools", "pool1")
	assert.Equal(t, []string{"pool1 from member_of"}, saidOf(w.of(t, "nodes/n1", "pools")[0]))
}

func TestASelectorMatchIsNoRow(t *testing.T) {
	w := newDeclaredWorld(t, 3, true)

	asks := w.of(t, "pods/p0000", "services", "nodes")

	assert.Equal(t, LinkedNo, asks[0].Linked)
	assert.Empty(t, asks[0].Nodes)
	assert.Equal(t, []string{"n1 from runs_on"}, saidOf(asks[1]))
	assert.Equal(t, LinkedNo, w.of(t, "services/web", "pods")[0].Linked, "nor from the end that selects")
}

func TestADeclaredRelationshipNamesOnlyWhatIsThere(t *testing.T) {
	w := newDeclaredWorld(t, 0, true)
	w.edge(t, "nodes", "n1", graphhistory.SenseForward, "member_of", "member of", "pools", "gone")

	answer := w.of(t, "nodes/n1", "pools")[0]

	assert.Equal(t, LinkedNo, answer.Linked)
	assert.Empty(t, answer.Nodes)
}

// The reference goes while the page is open: the next read gives no row.
func TestAReferenceThatGoesTakesItsRow(t *testing.T) {
	w := newDeclaredWorld(t, 0, true)
	require.Equal(t, []string{"c1 to owns"}, saidOf(w.of(t, "nodes/n1", "claims")[0]))

	held := w.byName("nodes", "n1")
	var upsert graphhistory.Upsert
	upsert.Name, upsert.Keys, upsert.EdgeOrigins = held.Name, w.keysOf(held), []string{"owns/claims"}
	require.NoError(t, w.ref.Update(graphhistory.Population{Environment: w.envs["k"], Type: "nodes", Scope: ""}, []graphhistory.Upsert{upsert}, nil))

	assert.Equal(t, LinkedNo, w.of(t, "nodes/n1", "claims")[0].Linked)
}

// One pair by a key and by a declaration is one row, and it is the declaration's: no key is said of it.
func TestAPairJoinedByAKeyAndByADeclarationIsOneRow(t *testing.T) {
	key := func(relationship string) linktest.Key {
		return linktest.Key{Key: link.Key{Kind: "arn", Value: "one", Relationship: relationship}, From: 0, Until: 0}
	}
	rules := []linktest.Rule{{Name: "uses-arn", Join: linktest.RuleReference, Kind: "arn", With: "", Agree: nil, Relationship: "uses", Sense: linktest.SenseForward, Strength: link.Strong}}
	lends := &lender{never: map[string]bool{}, unread: map[string]bool{}, gone: false}
	w := declaredWorld{hubWorld: newHubWorld(t, rules, nil, []linktest.Resource{
		clusterResource("pods", "p1", false, key("uses")), clusterResource("volumes", "v1", false, key("")), clusterResource("volumes", "v2", false, key("")),
	}, 0, access.WithLending(lends)), lends: lends}
	w.wholly()
	w.src.declared = []ConnectionDeclarations{{Plugin: ofCluster, Connection: "c-k", Planned: true, Types: []TypeDeclaration{
		{Type: "pods", Holds: nil, Refers: nil, Targets: nil, Relations: []TypeRelation{{Target: "volumes", Relationship: "mounts", Label: "", Selects: false}}},
		{Type: "volumes", Holds: nil, Refers: nil, Targets: nil, Relations: nil},
	}}}
	w.edge(t, "pods", "p1", graphhistory.SenseForward, "mounts", "", "volumes", "v1")

	answer := w.of(t, "pods/p1", "volumes")[0]

	assert.Equal(t, []string{"v1 from mounts", "v2 from uses via arn"}, saidOf(answer))
	// An ask of one relationship is answered by it alone, whichever joins by it.
	only := w.asked(t, "karpenter", "pods/p1", LinkedAsk{ID: "a", Of: ofCluster, Kinds: []string{"volumes"}, Relationships: []string{"uses"}, Weak: false}).Asks[0]
	assert.Equal(t, []string{"v1 from uses via arn", "v2 from uses via arn"}, saidOf(only))
}

// A type that is not lent leaves no trace: not in the rows, not in the cut mark, not in the verdict, and the answer of a lent kind beside it is the same with or without its resources.
func TestADeclaredEndThatIsNotLentLeavesNoTrace(t *testing.T) {
	shown := func(t *testing.T, pods int, never bool) string {
		t.Helper()
		w := newDeclaredWorld(t, pods, true)
		w.lends.never["pods"] = never
		answer := w.asked(t, "karpenter", "nodes/n1", LinkedAsk{ID: "a", Of: ofCluster, Kinds: []string{"pods", "claims"}, Relationships: nil, Weak: false}).Asks[0]
		for i := range answer.Nodes {
			answer.Nodes[i].Resource.Handle = ""
		}
		out, err := json.Marshal(answer)
		require.NoError(t, err)
		return string(out)
	}

	many := shown(t, 200, true)

	assert.Equal(t, shown(t, 0, true), many)
	assert.Contains(t, many, `"notLent":["pods"]`)
	assert.Contains(t, many, `"c1"`)
	assert.Contains(t, many, `"truncated":false`)
}

// Not known is never no: a type that is not listed, a plan that the host has not made, and a catalog that is not read.
func TestADeclaredRelationshipThatCannotBeReadIsNotKnown(t *testing.T) {
	for name, arrange := range map[string]func(*testing.T, declaredWorld){
		"the type is being listed": func(t *testing.T, w declaredWorld) {
			w.hide(t, ofCluster, "claims")
			w.awaits(t, ofCluster, "claims")
			w.hub.policy = linkPolicy(accesstest.NewSources(w.sources...), access.WithLending(w.lends))
		},
		"the host has no plan":    func(_ *testing.T, w declaredWorld) { w.src.declared[0].Planned = false },
		"the catalog is not read": func(_ *testing.T, w declaredWorld) { w.lends.unread["claims"] = true },
	} {
		t.Run(name, func(t *testing.T) {
			w := newDeclaredWorld(t, 1, true)
			arrange(t, w)

			answer := w.of(t, "nodes/n1", "claims")[0]

			assert.Equal(t, LinkedUnknown, answer.Linked)
			assert.Empty(t, answer.Nodes)
			assert.True(t, answer.Coverage.Partial)
			for _, pending := range answer.Coverage.Indexing {
				assert.Equal(t, "claims", pending.Type)
				assert.Empty(t, pending.Connection, "a lent answer names no connection")
			}
		})
	}
}

func TestAGrantThatEndsTakesTheDeclaredRows(t *testing.T) {
	w := newDeclaredWorld(t, 1, true)
	require.Equal(t, LinkedYes, w.of(t, "nodes/n1", "pods")[0].Linked)
	answer := w.asked(t, "karpenter", "nodes/n1", LinkedAsk{ID: "a", Of: ofCluster, Kinds: []string{"pods"}, Relationships: nil, Weak: false})
	contributor := invocation.ForPluginUI("karpenter", invocation.ForWindow(nil, "", nil).Principal()).Principal()
	require.True(t, w.hub.Stands(t.Context(), contributor, &answer))

	w.lends.gone = true

	assert.False(t, w.hub.Stands(t.Context(), contributor, &answer), "the answer on its way does not stand")
	gone := w.of(t, "nodes/n1", "pods")[0]
	assert.Equal(t, []string{"pods"}, gone.NotLent)
	assert.Empty(t, gone.Nodes)
}

// The page's own plugin, asking with no `of`, is told what the declarations say too.
func TestAnOwnAskOfThePagesPluginFollowsTheDeclaredRelationships(t *testing.T) {
	w := newDeclaredWorld(t, 2, true)

	answer := w.asked(t, ofCluster, "nodes/n1", LinkedAsk{ID: "a", Of: "", Kinds: []string{"pods"}, Relationships: nil, Weak: false}).Asks[0]

	assert.Equal(t, []string{"p0000 to runs_on", "p0001 to runs_on"}, saidOf(answer))
}

// Where recording is off, what the walk of the connection finds is the same rows.
func TestWithRecordingOffADeclaredRelationshipIsReadLive(t *testing.T) {
	w := newDeclaredWorld(t, 0, false)
	w.hub.live = typedLive{worldLive{w: w.hubWorld, declared: map[string][]string{"nodes/n1": {"claims/c1"}}, asked: nil}}

	answer := w.of(t, "nodes/n1", "claims")[0]

	assert.Equal(t, LinkedYes, answer.Linked)
	require.Len(t, answer.Nodes, 1)
	assert.Equal(t, "c1", answer.Nodes[0].Resource.Reference.Address.ID)
	assert.Nil(t, answer.Edges[0].Via)
}

// typedLive is a walk that lists the neighbours of the asked types alone, as the walk of a connection does.
type typedLive struct{ worldLive }

func (l typedLive) Linked(ctx context.Context, request LiveRequest, roots []resourcev2.ResourceReference, types []string) (LiveLinked, error) {
	out, err := l.worldLive.Linked(ctx, request, roots, types)
	for i := range out.Roots {
		root := &out.Roots[i]
		nodes, edges := []Node{}, []Edge{}
		for k := range root.Nodes {
			if slices.Contains(types, root.Nodes[k].Resource.Reference.Address.Type) {
				edge := root.Edges[k]
				edge.Target = len(nodes) + 1
				nodes, edges = append(nodes, root.Nodes[k]), append(edges, edge)
			}
		}
		root.Nodes, root.Edges, root.Count.N = nodes, edges, len(nodes)
	}
	return out, err
}

// What a read costs does not grow with what is linked: one read for each ask, and no more rows looked at than one list holds.
func TestADeclaredReadLooksAtNoMoreThanOneListOfFiveThousand(t *testing.T) {
	w := newDeclaredWorld(t, 5000, true)
	counted := &countedReader{Reader: w.hub.reader}
	w.hub.reader = counted
	w.admitted = nil

	got := w.of(t, "nodes/n1", "pods", "claims")

	assert.Len(t, got[0].Nodes, DefaultLinkedPerRoot)
	assert.True(t, got[0].Truncated)
	assert.Equal(t, []string{"c1 to owns"}, saidOf(got[1]), "5,000 pods take no place of the claim")
	// The subject's own presence, and one list for each ask.
	assert.Equal(t, 3, counted.linked)
	assert.LessOrEqual(t, counted.listed, MaxLinkedPerRoot+1)
	pods := slices.DeleteFunc(slices.Clone(w.admitted), func(id string) bool { return id[0] != 'p' })
	assert.LessOrEqual(t, len(pods), 3*MaxLinkedPerRoot)
	t.Logf("reads %d, rows listed %d, ends admitted %d", counted.linked, counted.listed, len(w.admitted))
}

type countedReader struct {
	Reader
	linked, listed int
}

func (r *countedReader) Linked(ctx context.Context, query graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
	out, err := r.Reader.Linked(ctx, query)
	r.linked++
	for i := range out.Roots {
		r.listed += len(out.Roots[i].Nodes)
	}
	return out, err
}

// A type that the person can no longer list is not one that is on its way: the answer names it in nothing that keeps a row of it.
func TestARefusedTypeIsNotKnownAndNotSaidToBeListing(t *testing.T) {
	w := newDeclaredWorld(t, 1, true)
	w.hide(t, ofCluster, "claims")
	w.sourcesWith(t, ofCluster, func(one *accesstest.Connection) {
		one.Unobserved = append(one.Unobserved, access.Unobserved{Type: "claims", Reason: access.Refused})
	})
	w.hub.policy = linkPolicy(accesstest.NewSources(w.sources...), access.WithLending(w.lends))

	answer := w.of(t, "nodes/n1", "claims")[0]

	assert.Equal(t, LinkedUnknown, answer.Linked)
	assert.True(t, answer.Coverage.Partial)
	assert.Empty(t, answer.Coverage.Indexing)
}

// A list that was cut and whose every row is refused to the window says nothing of what is past it.
func TestACutListWhoseRowsAreAllRefusedIsNotAnsweredNo(t *testing.T) {
	w := newDeclaredWorld(t, MaxLinkedPerRoot+50, true)
	for i := range MaxLinkedPerRoot {
		w.denied[fmt.Sprintf("pods/p%04d", i)] = true
	}

	answer := w.of(t, "nodes/n1", "pods")[0]

	assert.Equal(t, LinkedUnknown, answer.Linked)
	assert.Empty(t, answer.Nodes)
}

// failingLive is a walk that cannot list one type.
type failingLive struct {
	typedLive
	broken string
}

func (l failingLive) Linked(ctx context.Context, request LiveRequest, roots []resourcev2.ResourceReference, types []string) (LiveLinked, error) {
	if slices.Contains(types, l.broken) {
		return LiveLinked{}, resourcev2.NewError("INTERNAL", "the list failed")
	}
	return l.typedLive.Linked(ctx, request, roots, types)
}

// One lent type that cannot be listed is not known, and takes nothing from another ask of the same read.
func TestAListThatFailsIsNotKnownAndTakesNoOtherAskWithIt(t *testing.T) {
	key := func(relationship string) linktest.Key {
		return linktest.Key{Key: link.Key{Kind: "arn", Value: "one", Relationship: relationship}, From: 0, Until: 0}
	}
	rules := []linktest.Rule{{Name: "uses-arn", Join: linktest.RuleReference, Kind: "arn", With: "", Agree: nil, Relationship: "uses", Sense: linktest.SenseForward, Strength: link.Strong}}
	lends := &lender{never: map[string]bool{}, unread: map[string]bool{}, gone: false}
	certificate := clusterResource("certificates", "z1", true, key(""))
	certificate.ID, certificate.Plugin, certificate.Environment = "certificates/z1", "aws", "a"
	w := newHubWorld(t, rules, nil, []linktest.Resource{clusterResource("nodes", "n1", true, key("uses")), clusterResource("claims", "c1", true), certificate}, 0, access.WithLending(lends))
	w.wholly()
	w.src.declared = clusterTypes()
	w.hub.live = failingLive{typedLive: typedLive{worldLive{w: w, declared: nil, asked: nil}}, broken: "claims"}

	got := w.asked(t, "aws", "nodes/n1",
		LinkedAsk{ID: "own", Of: "", Kinds: []string{"certificates"}, Relationships: nil, Weak: false},
		LinkedAsk{ID: "lent", Of: ofCluster, Kinds: []string{"claims"}, Relationships: nil, Weak: false})

	assert.Equal(t, []string{"z1"}, namesIn(got.Asks[0]))
	assert.Equal(t, LinkedUnknown, got.Asks[1].Linked)
	assert.True(t, got.Asks[1].Coverage.Partial)
}

// declares gives a type of the declared world more relations.
func (w declaredWorld) declares(typ string, relations ...TypeRelation) {
	types := w.src.declared[0].Types
	for i := range types {
		if types[i].Type == typ {
			types[i].Relations = append(types[i].Relations, relations...)
			return
		}
	}
	w.src.declared[0].Types = append(w.src.declared[0].Types, TypeDeclaration{Type: typ, Holds: nil, Refers: nil, Targets: nil, Relations: relations})
}

// A relation that the links of a member carry names no type: it joins a type that the history follows, and makes no type that it does not follow one that is still to be listed.
func TestARelationOfALinkDoesNotMakeATypeThatIsNotFollowedPending(t *testing.T) {
	w := newDeclaredWorld(t, 0, true)
	w.declares("namespaces")
	w.declares("nodes", TypeRelation{Target: "", Relationship: "owns", Label: "", Selects: false})

	answer := w.of(t, "nodes/n1", "namespaces")[0]

	assert.Equal(t, LinkedNo, answer.Linked)
	assert.False(t, answer.Coverage.Partial)
	assert.Empty(t, answer.Coverage.Indexing)

	// One that it follows and is still to list is not known.
	w.awaits(t, ofCluster, "namespaces")
	w.hub.policy = linkPolicy(accesstest.NewSources(w.sources...), access.WithLending(w.lends))
	assert.Equal(t, LinkedUnknown, w.of(t, "nodes/n1", "namespaces")[0].Linked)
}

// Only the page's own plugin is told its declarations by an ask with no `of`: another one's asks of its own types, whatever they are named.
func TestAnOwnTypeAskOfAnotherPluginFollowsNoDeclaration(t *testing.T) {
	w := newDeclaredWorld(t, 2, true)

	answer := w.asked(t, "karpenter", "nodes/n1", LinkedAsk{ID: "a", Of: "", Kinds: []string{"pods"}, Relationships: nil, Weak: false}).Asks[0]

	assert.Empty(t, answer.Nodes)
}

// An edge does not say which declaration made it: where a selector and a reference say the same words, or the edge says the words of a selector alone, it is no row.
func TestAnEdgeThatMayBeASelectorsIsNoRow(t *testing.T) {
	for name, named := range map[string]TypeRelation{
		"the same words":  {Target: "pods", Relationship: "selects", Label: "selects", Selects: false},
		"other words too": {Target: "pods", Relationship: "selects", Label: "mounts", Selects: false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newDeclaredWorld(t, 1, true)
			w.declares("services", named)

			answer := w.of(t, "pods/p0000", "services")[0]

			assert.Empty(t, answer.Nodes)
		})
	}
}

// gappedLive is a walk that could not read a type, and says so.
type gappedLive struct{ typedLive }

func (l gappedLive) Linked(ctx context.Context, request LiveRequest, roots []resourcev2.ResourceReference, types []string) (LiveLinked, error) {
	out, err := l.typedLive.Linked(ctx, request, roots, types)
	if slices.Contains(types, "claims") {
		out.Coverage.Unread = []Unread{{Connection: request.Target.Route.Connection, Type: "claims", Reason: UnreadRefused}}
	}
	return out, err
}

func TestATypeThatTheWalkCouldNotReadIsNotKnown(t *testing.T) {
	w := newDeclaredWorld(t, 0, false)
	w.hub.live = gappedLive{typedLive{worldLive{w: w.hubWorld, declared: nil, asked: nil}}}

	answer := w.of(t, "nodes/n1", "claims")[0]

	assert.Equal(t, LinkedUnknown, answer.Linked)
	assert.True(t, answer.Coverage.Partial)
}

// A declared row is held to the grant and to the person's access again before the answer goes out.
func TestADeclaredRowIsAskedForAgainBeforeItGoesOut(t *testing.T) {
	for name, end := range map[string]func(declaredWorld){
		"the grant goes":              func(w declaredWorld) { w.lends.gone = true },
		"the person loses the access": func(w declaredWorld) { w.denied["claims/c1"] = true },
	} {
		t.Run(name, func(t *testing.T) {
			w := newDeclaredWorld(t, 0, true)
			window := invocation.ForWindow(nil, "", nil)
			principal, ctx := w.callerFor(OperationLinked, window, w.byID("nodes/n1"))
			contributor := invocation.ForPluginUI("karpenter", principal).Principal()
			answer, err := w.hub.Contributed(ctx, principal, contributor, w.target(w.byID("nodes/n1")),
				ContributionRequest{Links: "", Asks: []LinkedAsk{{ID: "a", Of: ofCluster, Kinds: []string{"claims"}, Relationships: nil, Weak: false}}})
			require.NoError(t, err)
			require.Len(t, answer.Asks[0].Nodes, 1)
			held, err := w.hub.Readmit(ctx, contributor, &answer)
			require.NoError(t, err)
			require.True(t, held)

			end(w)

			held, err = w.hub.Readmit(ctx, contributor, &answer)
			require.NoError(t, err)
			assert.False(t, held)
		})
	}
}

// offGate is the gate of a host whose person records no resource history.
type offGate struct{ worldGate }

func (offGate) Active() bool { return false }

// With the history off the keys join nothing, and what is declared is read live.
func TestWithTheHistoryOffTheDeclaredRowsAreReadAndNoKeyIsFollowed(t *testing.T) {
	key := func(relationship string) linktest.Key {
		return linktest.Key{Key: link.Key{Kind: "arn", Value: "one", Relationship: relationship}, From: 0, Until: 0}
	}
	rules := []linktest.Rule{{Name: "uses-arn", Join: linktest.RuleReference, Kind: "arn", With: "", Agree: nil, Relationship: "uses", Sense: linktest.SenseForward, Strength: link.Strong}}
	lends := &lender{never: map[string]bool{}, unread: map[string]bool{}, gone: false}
	w := newHubWorld(t, rules, nil, []linktest.Resource{
		clusterResource("nodes", "n1", true, key("uses")), clusterResource("claims", "c1", true), clusterResource("volumes", "v1", true, key("")),
	}, 0, access.WithLending(lends))
	w.wholly()
	w.hub.gate = offGate{w.gate}
	w.hub.live = typedLive{worldLive{w: w, declared: map[string][]string{"nodes/n1": {"claims/c1"}}, asked: nil}}
	window := invocation.ForWindow(nil, "", nil)
	principal, ctx := w.callerFor(OperationLinked, window, w.byID("nodes/n1"))
	contributor := invocation.ForPluginUI("karpenter", principal).Principal()

	got, err := w.hub.Contributed(ctx, principal, contributor, w.target(w.byID("nodes/n1")), ContributionRequest{Links: "", Asks: []LinkedAsk{
		{ID: "claims", Of: ofCluster, Kinds: []string{"claims"}, Relationships: nil, Weak: false},
		{ID: "volumes", Of: ofCluster, Kinds: []string{"volumes"}, Relationships: nil, Weak: false},
	}})

	require.NoError(t, err)
	assert.Equal(t, []string{"c1"}, namesIn(got.Asks[0]))
	assert.Equal(t, LinkedUnknown, got.Asks[1].Linked, "a key is followed by nothing, and so says nothing")
	assert.Empty(t, got.Asks[1].Nodes)
	assert.True(t, w.hub.Stands(ctx, contributor, &got))
}

// A lent type whose catalog the host does not hold just now is named as one that is on its way, so that a card keeps the rows it shows of it.
func TestALentTypeWhoseCatalogIsNotHeldIsNamedAsOnItsWay(t *testing.T) {
	w := newDeclaredWorld(t, 1, true)
	w.lends.unread["claims"] = true

	answer := w.of(t, "nodes/n1", "claims")[0]

	require.Len(t, answer.Coverage.Indexing, 1)
	assert.Equal(t, "claims", answer.Coverage.Indexing[0].Type)
	assert.Equal(t, ofCluster, answer.Coverage.Indexing[0].Plugin)
	assert.Empty(t, answer.Coverage.Indexing[0].Connection)
}

// historyOffWorld is a node that declares its claim and refers by a key to a volume, with the person's resource history off and the host planning nothing.
func historyOffWorld(t *testing.T) (*hubWorld, *lender) {
	t.Helper()
	key := func(relationship string) []linktest.Key {
		return []linktest.Key{{Key: link.Key{Kind: "arn", Value: "one", Relationship: relationship}, From: 0, Until: 0}}
	}
	rules := []linktest.Rule{{Name: "uses-arn", Join: linktest.RuleReference, Kind: "arn", With: "", Agree: nil, Relationship: "uses", Sense: linktest.SenseForward, Strength: link.Strong}}
	lends := &lender{never: map[string]bool{"secrets": true}, unread: map[string]bool{}, gone: false}
	w := newHubWorld(t, rules, nil, []linktest.Resource{
		clusterResource("nodes", "n1", true, key("uses")...), clusterResource("claims", "c1", true), clusterResource("volumes", "v1", true, key("")...),
	}, 0, access.WithLending(lends))
	w.wholly()
	w.hub.gate = offGate{w.gate}
	w.src.unplanned[cluster()] = true
	w.hub.live = typedLive{worldLive{w: w, declared: map[string][]string{"nodes/n1": {"claims/c1"}}, asked: nil}}
	return w, lends
}

func offAnswer(t *testing.T, contributor string, asks ...LinkedAsk) Contribution {
	t.Helper()
	w, _ := historyOffWorld(t)
	return askedOff(t, w, contributor, asks...)
}

func askedOff(t *testing.T, w *hubWorld, contributor string, asks ...LinkedAsk) Contribution {
	t.Helper()
	window := invocation.ForWindow(nil, "", nil)
	principal, ctx := w.callerFor(OperationLinked, window, w.byID("nodes/n1"))
	got, err := w.hub.Contributed(ctx, principal, invocation.ForPluginUI(contributor, principal).Principal(), w.target(w.byID("nodes/n1")), ContributionRequest{Links: "", Asks: asks})
	require.NoError(t, err)
	return got
}

// Keys that are not followed leave nothing out that will come: the answer skips no connection, so that a row that a key made before leaves, and it says why it is partial.
func TestWithTheHistoryOffNoConnectionIsSaidToBeSkipped(t *testing.T) {
	ask := func(id, of, kind string) LinkedAsk {
		return LinkedAsk{ID: id, Of: of, Kinds: []string{kind}, Relationships: nil, Weak: false}
	}
	lent := offAnswer(t, "karpenter", ask("claims", ofCluster, "claims"), ask("volumes", ofCluster, "volumes"))
	own := offAnswer(t, ofCluster, ask("claims", "", "claims"), ask("volumes", "", "volumes"))

	for _, got := range []Contribution{lent, own} {
		assert.False(t, got.Unrecorded, "an ask has a row")
		for _, answer := range got.Asks {
			assert.Empty(t, answer.Coverage.Skipped, answer.ID)
			assert.Empty(t, answer.Coverage.Indexing, answer.ID)
			assert.True(t, answer.Coverage.HistoryOff, answer.ID)
		}
		assert.True(t, got.Asks[1].Coverage.Partial)
	}
}

// With no declared row for any ask nothing is known of the subject, and that is what is said. A type that is not lent is said so in both cases.
func TestWithTheHistoryOffAndNoDeclaredRowNothingIsRecorded(t *testing.T) {
	volumes := LinkedAsk{ID: "volumes", Of: ofCluster, Kinds: []string{"volumes"}, Relationships: nil, Weak: false}
	secrets := LinkedAsk{ID: "secrets", Of: ofCluster, Kinds: []string{"secrets"}, Relationships: nil, Weak: false}

	got := offAnswer(t, "karpenter", volumes)

	assert.True(t, got.Unrecorded)

	// The window shows nothing of the asks of an answer that says so, and a condition on a type that is not lent must not hold.
	got = offAnswer(t, "karpenter", volumes, secrets)

	assert.False(t, got.Unrecorded)
	assert.Equal(t, []string{"secrets"}, got.Asks[1].NotLent)
	assert.Equal(t, LinkedNo, got.Asks[1].Linked)
	assert.True(t, got.Asks[0].Coverage.HistoryOff)
}

// What could not be read, or is on its way, may be linked: nothing is then said to be without a record.
func TestWithTheHistoryOffWhatIsNotReadYetIsNotSaidToBeUnrecorded(t *testing.T) {
	claims := LinkedAsk{ID: "claims", Of: ofCluster, Kinds: []string{"claims"}, Relationships: nil, Weak: false}
	for name, hold := range map[string]func(w *hubWorld, lends *lender){
		"the list of a declared read fails": func(w *hubWorld, _ *lender) {
			w.hub.live = failingLive{typedLive: typedLive{worldLive{w: w, declared: nil, asked: nil}}, broken: "claims"}
		},
		"the catalog of a lent type is not held": func(_ *hubWorld, lends *lender) { lends.unread["claims"] = true },
	} {
		t.Run(name, func(t *testing.T) {
			w, lends := historyOffWorld(t)
			hold(w, lends)

			got := askedOff(t, w, "karpenter", claims)

			assert.False(t, got.Unrecorded)
			assert.Equal(t, LinkedUnknown, got.Asks[0].Linked)
		})
	}
}

// A list that the connection fails with "not found" is a type that could not be listed, and not a subject that is gone.
func TestAListThatIsNotFoundIsNotASubjectThatIsGone(t *testing.T) {
	w := newDeclaredWorld(t, 0, false)
	w.hub.live = missingLive{typedLive{worldLive{w: w.hubWorld, declared: nil, asked: nil}}}

	answer := w.of(t, "nodes/n1", "claims")[0]

	assert.Equal(t, LinkedUnknown, answer.Linked)
}

// missingLive is a walk whose list of the claims is answered "not found".
type missingLive struct{ typedLive }

func (l missingLive) Linked(ctx context.Context, request LiveRequest, roots []resourcev2.ResourceReference, types []string) (LiveLinked, error) {
	if slices.Contains(types, "claims") {
		return LiveLinked{}, ReadPopulationIncomplete.Wrap(resourcev2.NewError("NOT_FOUND", "no such list"))
	}
	return l.typedLive.Linked(ctx, request, roots, types)
}

// The cut of a list is known before the reach narrows what is said of it.
func TestACutListOfANarrowedReachIsNotAnsweredNo(t *testing.T) {
	w := newDeclaredWorld(t, MaxLinkedPerRoot+50, true)
	w.hub.wholePopulation = func(context.Context, string, access.Location) bool { return false }
	for i := range MaxLinkedPerRoot {
		w.denied[fmt.Sprintf("pods/p%04d", i)] = true
	}

	answer := w.of(t, "nodes/n1", "pods")[0]

	assert.Equal(t, LinkedUnknown, answer.Linked)
}
