package resource

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// parityGate says that the history is on for every connection and was never cleared.
type parityGate struct{}

func (parityGate) Active() bool                                              { return true }
func (parityGate) Enabled(string, string) bool                               { return true }
func (parityGate) ClearedIn([]graphhistory.Environment) graphhistory.Instant { return "" }
func (parityGate) ClearingIn(graphhistory.Environment) bool                  { return false }

// parityReporter tells nobody: a test of what two ways answer reads the answers.
type parityReporter struct{}

func (parityReporter) Failed(context.Context, string, error) {}
func (parityReporter) Broke(context.Context, string, error)  {}

// The live graph and the history are two ways to answer one question, and they are asked of the same members: a connection of two types, whose members declare relationships
// that the extractor turns into edges. The members go through the real ingest into the history of the kit, and are read again by the live walk from the same sources, and every
// read is answered by both. A difference is a bug in one of the two.

func parityString(text string) resourcev2.Value {
	return resourcev2.Value{Kind: "string", String: text}
}

func parityObject(members map[string]resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "map", Map: members}
}

func parityList(items ...resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "list", List: items}
}

// parityMember is a member of a type: its body, its labels and the derived links it carries.
type parityMember struct {
	id     string
	body   map[string]resourcev2.Value
	labels map[string]string
	links  []paritylink
}

// paritylink is a derived link of a member: a relation it holds in a direction, to a member of a type.
type paritylink struct {
	relation  string
	direction resourcev2.EdgeDirection
	typ, id   string
}

// spec is the body of a member that has the fields of a spec.
func spec(fields map[string]resourcev2.Value) map[string]resourcev2.Value {
	return map[string]resourcev2.Value{"spec": parityObject(fields)}
}

// parityRead is a neighbourhood a case asks of both.
type parityRead struct {
	typ, id       string
	up, down      int
	relationships []string
}

type parityCase struct {
	name         string
	declarations map[string][]resourcev2.RelationshipDescriptor
	links        map[string][]string
	nodes, pods  []parityMember
	reads        []parityRead
}

func paritySelector(relationship resourcev2.RelationshipType, target, field string, method resourcev2.ExtractorMethod) resourcev2.RelationshipDescriptor {
	return ingestDeclared(relationship, target, resourcev2.EdgeOutgoing, &resourcev2.RelationshipExtractor{Method: method, FieldPath: field, LabelSelector: nil})
}

func parityCases() []parityCase {
	runsOn := ingestRunsOn()
	return []parityCase{
		{
			name: "incoming owner edges",
			declarations: map[string][]resourcev2.RelationshipDescriptor{
				"pods": {ingestDeclared(resourcev2.RelOwns, "nodes", resourcev2.EdgeIncoming, ingestFieldPath("spec.nodeName"))},
			},
			nodes: []parityMember{{id: "node-1"}, {id: "node-2"}},
			pods: []parityMember{
				{id: "pod-1", body: ingestNodeName("node-1")}, {id: "pod-2", body: ingestNodeName("node-1")}, {id: "pod-3", body: ingestNodeName("node-2")},
			},
			reads: []parityRead{{typ: "nodes", id: "node-1", down: 1}, {typ: "pods", id: "pod-1", up: 1}, {typ: "nodes", id: "node-1", up: 1, down: 1}},
		},
		{
			name: "an array that is flattened",
			declarations: map[string][]resourcev2.RelationshipDescriptor{
				"pods": {ingestDeclared(resourcev2.RelUses, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.groups.#.names|@flatten"))},
			},
			nodes: []parityMember{{id: "node-1"}, {id: "node-2"}, {id: "node-3"}},
			pods: []parityMember{{id: "pod-1", body: spec(map[string]resourcev2.Value{"groups": parityList(
				parityObject(map[string]resourcev2.Value{"names": parityList(parityString("node-1"), parityString("node-2"))}),
				parityObject(map[string]resourcev2.Value{"names": parityList(parityString("node-3"))}),
			)})}},
			reads: []parityRead{{typ: "pods", id: "pod-1", down: 1}, {typ: "nodes", id: "node-2", up: 1}},
		},
		{
			name: "a label selector",
			declarations: map[string][]resourcev2.RelationshipDescriptor{
				"nodes": {paritySelector(resourcev2.RelExposes, "pods", "selector", resourcev2.MethodLabelSelector)},
			},
			nodes: []parityMember{
				{id: "node-1", body: map[string]resourcev2.Value{"selector": parityObject(map[string]resourcev2.Value{"app": parityString("web")})}},
				{id: "node-2", body: map[string]resourcev2.Value{"selector": parityObject(map[string]resourcev2.Value{"app": parityString("db")})}},
			},
			pods: []parityMember{
				{id: "pod-1", labels: map[string]string{"app": "web"}}, {id: "pod-2", labels: map[string]string{"app": "web"}}, {id: "pod-3", labels: map[string]string{"app": "db"}},
			},
			reads: []parityRead{{typ: "nodes", id: "node-1", down: 1}, {typ: "pods", id: "pod-1", up: 1}, {typ: "pods", id: "pod-3", up: 1}},
		},
		{
			name: "a label selector object with expressions",
			declarations: map[string][]resourcev2.RelationshipDescriptor{
				"nodes": {paritySelector(resourcev2.RelSelects, "pods", "podSelector", resourcev2.MethodLabelSelectorObject)},
			},
			nodes: []parityMember{
				{id: "node-1", body: map[string]resourcev2.Value{"podSelector": parityObject(map[string]resourcev2.Value{
					"matchLabels": parityObject(map[string]resourcev2.Value{"tier": parityString("web")}),
					"matchExpressions": parityList(parityObject(map[string]resourcev2.Value{
						"key": parityString("env"), "operator": parityString("In"), "values": parityList(parityString("prod"), parityString("stage")),
					})),
				})}},
				{id: "node-2", body: map[string]resourcev2.Value{"podSelector": parityObject(map[string]resourcev2.Value{})}},
			},
			pods: []parityMember{
				{id: "pod-1", labels: map[string]string{"tier": "web", "env": "prod"}}, {id: "pod-2", labels: map[string]string{"tier": "web", "env": "dev"}},
				{id: "pod-3", labels: map[string]string{"tier": "db", "env": "prod"}},
			},
			reads: []parityRead{{typ: "nodes", id: "node-1", down: 1}, {typ: "nodes", id: "node-2", down: 1}, {typ: "pods", id: "pod-1", up: 1}},
		},
		{
			name: "a selector of a member that was first read only as a holder",
			declarations: map[string][]resourcev2.RelationshipDescriptor{
				"pods": {
					ingestDeclared(resourcev2.RelOwns, "nodes", resourcev2.EdgeIncoming, ingestFieldPath("spec.nodeName")),
					paritySelector(resourcev2.RelExposes, "nodes", "selector", resourcev2.MethodLabelSelector),
				},
			},
			nodes: []parityMember{{id: "node-1"}, {id: "node-2", labels: map[string]string{"app": "web"}}},
			pods: []parityMember{{id: "pod-1", body: map[string]resourcev2.Value{
				"spec":     parityObject(map[string]resourcev2.Value{"nodeName": parityString("node-1")}),
				"selector": parityObject(map[string]resourcev2.Value{"app": parityString("web")}),
			}}},
			reads: []parityRead{{typ: "nodes", id: "node-1", down: 2}},
		},
		{
			name:         "a derived owns link",
			declarations: map[string][]resourcev2.RelationshipDescriptor{"pods": {runsOn}},
			links:        map[string][]string{"pods": {resourcev2.LinkRelationOwns}},
			nodes:        []parityMember{{id: "node-1"}, {id: "node-2"}},
			pods: []parityMember{
				{id: "pod-1", body: ingestNodeName("node-1"), links: []paritylink{{relation: resourcev2.LinkRelationOwns, direction: resourcev2.EdgeIncoming, typ: "nodes", id: "node-2"}}},
				{id: "pod-2", body: ingestNodeName("node-1")},
			},
			reads: []parityRead{{typ: "pods", id: "pod-1", up: 1, down: 1}, {typ: "nodes", id: "node-2", down: 1}, {typ: "nodes", id: "node-2", up: 1}},
		},
		{
			name:         "a member_of link held by the group",
			declarations: map[string][]resourcev2.RelationshipDescriptor{"pods": {runsOn}},
			links:        map[string][]string{"nodes": {resourcev2.LinkRelationMemberOf}},
			nodes: []parityMember{
				{id: "node-1", links: []paritylink{{relation: resourcev2.LinkRelationMemberOf, direction: resourcev2.EdgeIncoming, typ: "pods", id: "pod-1"}}},
				{id: "node-2"},
			},
			pods:  []parityMember{{id: "pod-1", body: ingestNodeName("node-2")}},
			reads: []parityRead{{typ: "nodes", id: "node-1", up: 1, down: 1}, {typ: "pods", id: "pod-1", up: 1, down: 1}},
		},
		{
			name:         "an unresolved target",
			declarations: map[string][]resourcev2.RelationshipDescriptor{"pods": {runsOn}},
			nodes:        []parityMember{{id: "node-1"}},
			pods:         []parityMember{{id: "pod-1", body: ingestNodeName("ghost")}, {id: "pod-2", body: ingestNodeName("node-1")}},
			reads:        []parityRead{{typ: "pods", id: "pod-1", down: 1}, {typ: "pods", id: "pod-1", up: 1, down: 1}},
		},
		{
			name: "a symmetric relation",
			declarations: map[string][]resourcev2.RelationshipDescriptor{
				"pods": {runsOn, ingestDeclared(resourcev2.RelSameResource, "pods", resourcev2.EdgeSymmetric, ingestFieldPath("spec.twin"))},
			},
			nodes: []parityMember{{id: "node-1"}},
			pods: []parityMember{
				{id: "pod-1", body: spec(map[string]resourcev2.Value{"nodeName": parityString("node-1"), "twin": parityString("pod-2")})},
				{id: "pod-2", body: ingestNodeName("node-1")},
			},
			reads: []parityRead{{typ: "pods", id: "pod-1", down: 1}, {typ: "pods", id: "pod-1", up: 1}, {typ: "pods", id: "pod-2", down: 1}, {typ: "pods", id: "pod-2", up: 1}},
		},
	}
}

// observations are the records of the members of a type, as the sessions of both the ingest and the walk are sent them.
func (c *parityCase) observations(open scriptedSourceOpen, members []parityMember) []resourcev2.SourceObservation {
	observations := make([]resourcev2.SourceObservation, 0, len(members))
	for _, member := range members {
		body := member.body
		if body == nil {
			body = map[string]resourcev2.Value{}
		}
		observation := ingestObservation(open, member.id, "uid-"+member.id, body, member.labels)
		for _, link := range member.links {
			observation.Derived.Links = append(observation.Derived.Links, resourcev2.DerivedLink{
				Relation: link.relation, Direction: link.direction, UID: "", Facts: nil,
				Target: resourcev2.ResourceReference{
					Address: resourcev2.ResourceAddress{Provider: open.request.Target.Provider, Authority: open.request.Target.Authority, Type: link.typ, Scope: nil, ID: link.id}, Incarnation: nil,
				},
			})
		}
		observations = append(observations, observation)
	}
	return observations
}

// parityShape is a neighbourhood as the two ways compare it: what the nodes are and how far, and what the edges say.
type parityShape struct {
	depths     map[string]int
	unresolved map[string]bool
	edges      []string
	causes     []graphquery.Cause
}

func shapeOf(nodes []graphquery.Node, edges []graphquery.Edge, truncation graphquery.Truncation) parityShape {
	shape := parityShape{depths: make(map[string]int), unresolved: make(map[string]bool), causes: truncation.Causes}
	name := func(position int) string {
		address := nodes[position].Resource.Reference.Address
		return address.Type + "/" + address.ID
	}
	for i := range nodes {
		shape.depths[name(i)] = nodes[i].Depth
		shape.unresolved[name(i)] = nodes[i].Unresolved
	}
	for _, edge := range edges {
		shape.edges = append(shape.edges, fmt.Sprintf("%s>%s|%s|%s|%s", name(edge.Source), name(edge.Target), edge.Type, edge.Label, edge.Sense))
	}
	slices.Sort(shape.edges)
	return shape
}

// agrees says whether two ways answered alike. The live walk resolves a resource it read, and names one that a relationship only cites without reading its type, which it
// does not list for a name: such a resource is unresolved to it, and the history, which listed the type, may resolve it. What the history calls unresolved is unresolved to
// both.
func (s parityShape) agrees(recorded parityShape) bool {
	if len(s.depths) != len(recorded.depths) || !slices.Equal(s.edges, recorded.edges) || !slices.Equal(s.causes, recorded.causes) {
		return false
	}
	for name, depth := range s.depths {
		if held, found := recorded.depths[name]; !found || held != depth || (recorded.unresolved[name] && !s.unresolved[name]) {
			return false
		}
	}
	return true
}

func TestGraphLiveParityWithTheHistoryOfTheSameMembers(t *testing.T) {
	for _, c := range parityCases() {
		t.Run(c.name, func(t *testing.T) {
			rig := newIngestRig(t, resourcev2.QueryScope{})
			rig.provider.set("r1", c.declarations)
			for typ, relations := range c.links {
				rig.provider.declareLinks(typ, relations...)
			}
			rig.ingest.connectionReady("p1", reachFull)
			nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
			ingestSnapshot(nodes, resourcev2.EnumerationExhausted, c.observations(nodes, c.nodes)...)
			ingestSnapshot(pods, resourcev2.EnumerationExhausted, c.observations(pods, c.pods)...)
			rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
				return len(sink.of("end", "nodes")) >= 1 && len(sink.of("end", "pods")) >= 1
			})
			live := NewGraphLive(rig.ctrl, nil)

			// What the ingest sent is replayed, in the order it was sent, into the history of the kit, which answers through the hub as it answers a window.
			kit := graphhistorytest.NewReference()
			t.Cleanup(func() { assert.NoError(t, kit.Close(context.Background())) })
			environment := replayEnvironment(t, kit, rig)
			replayed := 0
			catchUp := func() {
				frames := rig.sink.all()
				replayFrames(t, kit, environment, frames[replayed:])
				replayed = len(frames)
			}
			hub, _ := graphquery.New(graphquery.Config{
				Reader: kit, Policy: access.New(accesstest.NewSources(accesstest.Observing("p1", reachFull, environment, "nodes", "pods"))),
				Admit: func(context.Context, string, access.Location) error { return nil }, Gate: parityGate{}, Depth: func() int { return 2 }, Report: parityReporter{},
			})
			scope := invocation.NewScope(invocation.KindWindow)
			asked, err := invocation.NewBoundary(nil).Admit(scope.Context(context.Background()), graphquery.OperationNeighbourhood, invocation.Target{Provider: "p1", Connection: reachFull})
			require.NoError(t, err)
			for _, read := range c.reads {
				t.Run(fmt.Sprintf("%s %s up %d down %d", read.typ, read.id, read.up, read.down), func(t *testing.T) {
					target := admittedReadTarget(t, rig.ctrl, "p1", reachFull, read.typ)
					root := sourceTestRecord(target.Target, read.id, "").Reference
					walked, walkErr := live.Neighbourhood(testInvocationContext(), graphquery.LiveRequest{
						Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: target.Target.Route, Reference: &root},
						Up: read.up, Down: read.down, Relationships: read.relationships, MaxNodes: graphquery.MaxNeighbourhoodNodes,
					})
					require.NoError(t, walkErr)
					require.NotEmpty(t, walked.Nodes)
					assert.Equal(t, read.id, walked.Nodes[0].Resource.Reference.Address.ID, "the resource comes first")
					assert.Empty(t, walked.Unread)
					expected := shapeOf(walked.Nodes, walked.Edges, walked.Truncation)

					var recorded parityShape
					request := graphquery.NeighbourhoodRequest{
						Target: graphquery.Target{PluginID: "p1", Route: target.Target.Route, Reference: &root}, Up: read.up, Down: read.down, Relationships: read.relationships,
					}
					// The history records a selector again when what it selects changes, after the listings that the walk does not wait for.
					settled := assert.Eventually(t, func() bool {
						catchUp()
						answered, readErr := hub.Neighbourhood(asked, scope.Principal(), request)
						if readErr != nil || len(answered.Nodes) == 0 {
							return false
						}
						recorded = shapeOf(answered.Nodes, answered.Edges, answered.Truncation)
						return expected.agrees(recorded)
					}, 10*time.Second, 5*time.Millisecond)
					if !settled {
						assert.Equal(t, strings.Join(expected.edges, "\n"), strings.Join(recorded.edges, "\n"), "the edges of the live walk, and of the history")
						assert.Equal(t, expected.depths, recorded.depths, "the nodes of the live walk, and of the history")
						assert.Equal(t, expected.causes, recorded.causes, "the bounds that cut the walk's answer, and the history's")
					}
				})
			}
		})
	}
}
