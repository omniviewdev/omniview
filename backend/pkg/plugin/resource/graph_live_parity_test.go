package resource

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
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
	// holds is every member the answer holds, where a case says it.
	holds []string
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
			reads: []parityRead{{typ: "nodes", id: "node-1", down: 2}, {typ: "nodes", id: "node-1", down: 2, relationships: []string{string(resourcev2.RelOwns)}, holds: []string{"node-1", "pod-1"}}},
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

const (
	k8sServices       = "k8s:/services"
	k8sAccounts       = "k8s:/serviceaccounts"
	k8sSecrets        = "k8s:/secrets"
	k8sRevisions      = "k8s:apps/controllerrevisions"
	k8sCustomOwners   = "k8s:example.io/operators"
	k8sCustomChildren = "k8s:example.io/auxiliaries"
)

// The Kubernetes plugin's facts.Links advertises owns on every native kind, even kinds with no relationship declarations. With a namespaced root, the old walk
// planned one scoped population plus one whole population per kind: exactly 64 kinds sufficed to refuse the walk, even before listing a single object.
func liveKubernetesOwners(t *testing.T, rig *ingestRig, namespaced, clusterScoped int, stall string) ([]string, map[string]resourcev2.ResourceReference) {
	t.Helper()
	kinds := []string{k8sDeployments, k8sReplicaSets, k8sPods, k8sConfigMaps, k8sServices, k8sAccounts, k8sDaemonSets}
	all := append(slices.Clone(kinds), k8sRevisions, k8sCustomOwners, k8sCustomChildren)
	catalog := canonicalTestCatalog("p1", k8sDeployments)
	catalog.Types = make([]resourcev2.ResourceType, namespaced+clusterScoped)
	for i := range catalog.Types {
		typ := fmt.Sprintf("k8s:example.io/unrelated%d", i)
		if i < len(all) {
			typ = all[i]
		}
		d := canonicalTestCatalog("p1", typ).Types[0]
		d.DefaultRepresentation, d.Environment = "native", ingestTestEnvironment("uid-1")
		d.Links = []string{resourcev2.LinkRelationOwns}
		d.Capabilities = append(d.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: resourcev2.QueryScope{}, Guarantee: resourcev2.ContinuityBestEffort})
		if i < namespaced {
			d.IdentityDimensions = ingestDimensions([]string{"namespace"})
			d.QueryDimensions = d.IdentityDimensions
			for j := range d.Capabilities {
				d.Capabilities[j].Scope = resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
			}
		}
		catalog.Types[i] = d
	}
	// Native discovery also assigns owns to create-only request types. These have no stored objects to list.
	binding := catalog.Types[0]
	binding.Type = "k8s:/bindings"
	binding.Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationCreate, Scope: catalog.Types[0].Capabilities[0].Scope}}
	catalog.Types = append(catalog.Types, binding)
	rig.provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
	rig.provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		return batchDeleteRecord(request), nil
	}
	// The ownership, selector, volume and service account rows of resourcers.RelationshipTable and podSpecReferences.
	uses := func(target, label, path string) resourcev2.RelationshipDescriptor {
		return resourcev2.RelationshipDescriptor{
			Type: resourcev2.RelUses, TargetType: target, ScopeExtractors: k8sNamespaceScope(), Label: label,
			Extractor: &resourcev2.RelationshipExtractor{Method: resourcev2.MethodFieldPath, FieldPath: path},
		}
	}
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{
		k8sPods: {
			k8sOwnedBy(k8sReplicaSets, "ReplicaSet"), k8sOwnedBy(k8sDaemonSets, "DaemonSet"),
			uses(k8sConfigMaps, "mounts", "spec.volumes.#.configMap.name"), uses(k8sAccounts, "runs as", "spec.serviceAccountName"),
		},
		k8sReplicaSets: {k8sOwnedBy(k8sDeployments, "Deployment")},
		k8sDeployments: {uses(k8sConfigMaps, "mounts", "spec.template.spec.volumes.#.configMap.name")},
		k8sServices: {{
			Type: resourcev2.RelSelects, TargetType: k8sPods, ScopeExtractors: k8sNamespaceScope(), Label: "selects",
			Extractor: &resourcev2.RelationshipExtractor{Method: resourcev2.MethodLabelSelector, FieldPath: "spec.selector"},
		}},
	})
	refs, rows := liveKubernetesRows(t, rig, all)
	go func() {
		for {
			select {
			case <-t.Context().Done():
				return
			case open := <-rig.provider.opens:
				switch {
				case open.request.Target.Type == stall:
					continue // no snapshot boundary; the reviewer has to stop waiting
				case open.request.Mode == resourcev2.SourceModeSnapshot:
					namespace := []string{k8sNamespace}
					assert.Equal(t, resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &namespace}}, open.request.Target.Scope)
					polledSnapshot(open, resourcev2.EnumerationExhausted, rows[open.request.Target.Type]...)
				default:
					ingestSnapshot(open, resourcev2.EnumerationExhausted, rows[open.request.Target.Type]...)
				}
			}
		}
	}()
	return kinds, refs
}

func liveKubernetesRows(t *testing.T, rig *ingestRig, kinds []string) (map[string]resourcev2.ResourceReference, map[string][]resourcev2.SourceObservation) {
	t.Helper()
	cluster := k8sFixtureCluster()
	cluster[k8sConfigMaps] = []k8sObject{k8sNamespacedObject("web-config", nil, nil)}
	cluster[k8sAccounts] = []k8sObject{k8sNamespacedObject("web-sa", nil, nil)}
	cluster[k8sServices] = []k8sObject{k8sNamespacedObject("web-svc", nil, map[string]any{"selector": map[string]string{"app": "web"}})}
	cluster[k8sRevisions] = []k8sObject{k8sNamespacedObject("agent-revision", k8sOwnerReference("DaemonSet", "agent"), nil)}
	cluster[k8sCustomOwners] = []k8sObject{k8sNamespacedObject("operator", nil, nil)}
	cluster[k8sCustomChildren] = []k8sObject{k8sNamespacedObject("web-extra", k8sOwnerReference("Deployment", "web"), nil)}
	spec := map[string]any{"serviceAccountName": "web-sa", "volumes": []any{map[string]any{"configMap": map[string]any{"name": "web-config"}}}}
	cluster[k8sPods] = []k8sObject{
		k8sNamespacedObject("web-a", k8sOwnerReference("ReplicaSet", "web-5d"), spec),
		k8sNamespacedObject("web-b", k8sOwnerReference("ReplicaSet", "web-5d"), nil),
		k8sNamespacedObject("managed", k8sOwnerReference("Operator", "operator"), nil),
	}
	owners := map[string]string{"web-5d": "web", "web-a": "web-5d", "web-b": "web-5d", "managed": "operator", "web-extra": "web", "agent-revision": "agent"}
	refs := make(map[string]resourcev2.ResourceReference)
	rows := make(map[string][]resourcev2.SourceObservation)
	for _, typ := range kinds {
		target := reachScopedTarget(t, rig.ctrl, typ).Target
		for _, object := range cluster[typ] {
			record := sourceTestRecord(target, object.name, "uid-"+object.name)
			record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: k8sNamespace}}
			body, err := json.Marshal(object.body)
			require.NoError(t, err)
			record.Body, err = resourcev2.JSONToValue(body)
			require.NoError(t, err)
			refs[object.name] = record.Reference
			row := resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)}
			if typ == k8sPods && object.name != "managed" {
				row.Metadata = &resourcev2.ResourceMetadata{Labels: map[string]string{"app": "web"}}
			}
			rows[typ] = append(rows[typ], row)
		}
	}
	for _, population := range rows {
		for i := range population {
			row := &population[i]
			if owner := owners[row.Record.Reference.Address.ID]; owner != "" {
				row.Derived = &resourcev2.DerivedFacts{Links: []resourcev2.DerivedLink{{
					Relation: resourcev2.LinkRelationOwns, Direction: resourcev2.EdgeIncoming, UID: "uid-" + owner, Target: resourcev2.ResourceReference{Address: refs[owner].Address},
				}}}
			}
		}
	}
	return refs, rows
}

func TestGraphLiveKubernetesOwners(t *testing.T) {
	t.Parallel()
	rig := newIngestRig(t, resourcev2.QueryScope{})
	// Stock Kubernetes v1.34: twelve listable namespaced core resources and nineteen grouped, plus cluster-scoped and request-only kinds.
	const namespaced = 31
	kinds, refs := liveKubernetesOwners(t, rig, namespaced, maxGraphPopulations-namespaced-1, "")
	rig.ingest.connectionReady("p1", reachFull)
	// If the Service is listed before the Pods, its selector edges arrive in an update
	// after both snapshots end. Wait for those edges before replaying the frames once.
	rig.waitFrames(t, "every declared endpoint listed and web-svc's selector recorded", func(sink *ingestSink) bool {
		listed := make(map[string]bool, len(kinds))
		var selected []string
		for _, frame := range sink.all() {
			if frame.kind == "end" {
				listed[frame.population.Type] = true
			}
			if frame.population.Type != k8sServices {
				continue
			}
			for _, service := range frame.upserts {
				if service.Name == "web-svc" {
					selected = selectedOf(service)
				}
			}
		}
		return len(selected) > 0 && !slices.ContainsFunc(kinds, func(typ string) bool { return !listed[typ] })
	})
	kit := graphhistorytest.NewReference()
	t.Cleanup(func() { assert.NoError(t, kit.Close(context.Background())) })
	env := replayInto(t, kit, rig)
	settings := &historySettings{enabled: true, depth: 2}
	live := NewGraphLive(rig.ctrl, rig.ctrl.boundary)
	hub, _ := graphquery.New(graphquery.Config{
		Reader: kit, Policy: access.New(accesstest.NewSources(accesstest.Observing("p1", reachFull, env, kinds...))),
		Admit: func(context.Context, string, access.Location) error { return nil }, Gate: graphQueryGate{settings: settings}, Report: parityReporter{}, Live: live,
	})
	scope := invocation.NewScope(invocation.KindWindow)
	route := resourcev2.AccessRoute{Connection: reachFull}
	ctx, admitErr := invocation.NewBoundary(nil).Admit(scope.Context(t.Context()), graphquery.OperationNeighbourhood, invocation.Target{Provider: "p1", Connection: reachFull})
	require.NoError(t, admitErr)
	for _, test := range []struct {
		name, id string
		up, down int
		edges    int
		want     map[string]int
	}{
		{"Deployment detail", "web", 1, 1, 2, map[string]int{"web": 0, "web-5d": 1, "web-config": 1}},
		{"Deployment descendants", "web", 0, 2, 5, map[string]int{"web": 0, "web-5d": 1, "web-config": 1, "web-a": 2, "web-b": 2}},
		{"Pod owners", "web-a", 2, 0, 3, map[string]int{"web-a": 0, "web-5d": -1, "web": -2, "web-svc": -1}},
		{"Pod references", "web-a", 0, 1, 2, map[string]int{"web-a": 0, "web-config": 1, "web-sa": 1}},
		{"Service selector", "web-svc", 0, 1, 2, map[string]int{"web-svc": 0, "web-a": 1, "web-b": 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := refs[test.id]
			request := graphquery.NeighbourhoodRequest{Target: graphquery.Target{PluginID: "p1", Route: route, Reference: &root}, Up: test.up, Down: test.down}
			settings.inactive = false
			recorded, err := hub.Neighbourhood(ctx, scope.Principal(), request)
			require.NoError(t, err)
			settings.inactive = true
			walked, err := hub.Neighbourhood(ctx, scope.Principal(), request)
			require.NoError(t, err)
			assert.False(t, walked.Coverage.Partial)
			depths := make(map[string]int)
			for _, node := range walked.Nodes {
				depths[node.Resource.Reference.Address.ID] = node.Depth
			}
			assert.Equal(t, test.want, depths)
			require.Len(t, walked.Edges, test.edges)
			require.Equal(t, shapeOf(recorded.Nodes, recorded.Edges, recorded.Truncation), shapeOf(walked.Nodes, walked.Edges, walked.Truncation))
			for i, edge := range walked.Edges {
				assert.Equal(t, graphquery.OriginStored, recorded.Edges[i].Origin)
				assert.Equal(t, graphquery.OriginLive, edge.Origin)
			}
		})
	}
	settings.inactive = false
	t.Run("Review bound", func(t *testing.T) {
		walk, err := live.ownership(ctx, ctx, "p1", route, refs["web"], 1)
		require.NoError(t, err)
		defer walk.close()
		owned, complete := walk.owned(ctx, refs["web"])
		assert.Equal(t, []resourcev2.ResourceReference{refs["web-5d"]}, owned)
		assert.False(t, complete, "the additional child and the two Pods did not fit")
	})
	newTestActionRecorder(t, rig.ctrl)
	for _, test := range []struct {
		id, fail string
		want     []resourcev2.ResourceReference
	}{
		{"web", "", []resourcev2.ResourceReference{refs["web-5d"], refs["web-extra"], refs["web-a"], refs["web-b"]}},
		{"web-5d", "", []resourcev2.ResourceReference{refs["web-a"], refs["web-b"]}},
		{"web-a", "", nil},
		{"agent", "", []resourcev2.ResourceReference{refs["agent-revision"]}},
		{"operator", "", []resourcev2.ResourceReference{refs["managed"]}},
		{"web", k8sCustomChildren, []resourcev2.ResourceReference{refs["web-5d"], refs["web-a"], refs["web-b"]}},
		{"web", k8sPods, []resourcev2.ResourceReference{refs["web-5d"], refs["web-extra"]}},
	} {
		t.Run("Delete "+test.id+" "+test.fail, func(t *testing.T) {
			var listed atomic.Int32
			rig.provider.refusing(func(req resourcev2.SourceOpenRequest) error {
				if req.Mode != resourcev2.SourceModeSnapshot {
					return nil // the recording and any views of the graph keep their own watches
				}
				listed.Add(1)
				if req.Target.Type == test.fail {
					return resourcev2.NewError("UNAVAILABLE", "The list failed.")
				}
				return nil
			})
			defer rig.provider.refusing(nil)
			var arguments string
			rig.ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(_ context.Context, confirmation access.Confirmation) (bool, error) {
				arguments = confirmation.ArgumentsJSON
				return false, nil
			})))
			_, err := rig.ctrl.RunDeleteBatch(scope.Context(t.Context()), "p1", actions.DeleteBatchRequest{
				Route: route, Token: nativeDeleteBatchToken(), Targets: []actions.DeleteBatchTarget{{Reference: refs[test.id]}},
			})
			require.Equal(t, "DECLINED", requireAppError(t, err).Code)
			var shown struct {
				Targets []struct {
					Evidence actions.DeleteEvidence `json:"evidence"`
				} `json:"targets"`
			}
			require.NoError(t, json.Unmarshal([]byte(arguments), &shown))
			require.Len(t, shown.Targets, 1)
			evidence := shown.Targets[0].Evidence
			if test.fail == "" {
				assert.Empty(t, evidence.Warnings)
			} else {
				assert.Equal(t, []string{deleteEvidenceLimited}, evidence.Warnings)
			}
			assert.Equal(t, test.want, evidence.Dependents)
			assert.Equal(t, int32(namespaced), listed.Load(), "one list per stored kind in the namespace, including for a leaf")
		})
	}
}

// The native populations and verbs from Kubernetes v1.34 api/discovery (core and preferred stable versions).
// As in buildNativeTypes, every native kind declares owns; name selects within a scope but is not part of identity.
func kubernetesReviewCatalog() resourcev2.Catalog {
	catalog := canonicalTestCatalog("p1", k8sPods)
	catalog.Types = nil
	add := func(resources string, namespaced, createOnly bool) {
		scope := resourcev2.QueryScope{{Dimension: "name", Match: resourcev2.ScopeAny}}
		identity := []resourcev2.Dimension{}
		if namespaced {
			scope = append(resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}, scope...)
			identity = ingestDimensions([]string{"namespace"})
		}
		for _, resource := range strings.Fields(resources) {
			group, _, _ := strings.Cut(resource, "/")
			version := "v1"
			if group == "autoscaling" {
				version = "v2"
			}
			if group != "" {
				version = group + "/" + version
			}
			rep := "kubernetes.object.v1/" + version
			d := resourcev2.ResourceType{
				Type: "k8s:" + resource, DisplayName: resource, Environment: ingestTestEnvironment("uid-1"),
				IdentityDimensions: identity, QueryDimensions: append(slices.Clone(identity), resourcev2.Dimension{Name: "name"}),
				DefaultRepresentation: rep, Representations: []resourcev2.Representation{{ID: rep, Revision: rep}},
				Links: []string{resourcev2.LinkRelationOwns},
			}
			if d.Type == k8sSecrets || d.Type == k8sConfigMaps {
				d.History = &resourcev2.HistoryPolicy{Sensitive: true}
			}
			if createOnly {
				d.Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationCreate, Scope: scope}}
				catalog.Types = append(catalog.Types, d)
				continue
			}
			d.Capabilities = []resourcev2.Capability{
				{Operation: resourcev2.OperationGet, Scope: scope}, {Operation: resourcev2.OperationEnumerate, Scope: scope},
				{Operation: resourcev2.OperationNativeQuery, Scope: scope},
			}
			if resource != "/componentstatuses" {
				d.Capabilities = append(d.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationCreate, Scope: scope},
					resourcev2.Capability{Operation: resourcev2.OperationMutationUpdate, Scope: scope}, resourcev2.Capability{Operation: resourcev2.OperationDelete, Scope: scope},
					resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: scope, Guarantee: resourcev2.ContinuityBestEffort})
			}
			catalog.Types = append(catalog.Types, d)
		}
	}
	add(`/configmaps /endpoints /events /limitranges /persistentvolumeclaims /pods /podtemplates /replicationcontrollers /resourcequotas /secrets /serviceaccounts /services
		apps/controllerrevisions apps/daemonsets apps/deployments apps/replicasets apps/statefulsets events.k8s.io/events autoscaling/horizontalpodautoscalers batch/cronjobs batch/jobs
		networking.k8s.io/ingresses networking.k8s.io/networkpolicies policy/poddisruptionbudgets rbac.authorization.k8s.io/rolebindings rbac.authorization.k8s.io/roles
		storage.k8s.io/csistoragecapacities coordination.k8s.io/leases discovery.k8s.io/endpointslices resource.k8s.io/resourceclaims resource.k8s.io/resourceclaimtemplates`, true, false)
	add(`/bindings authorization.k8s.io/localsubjectaccessreviews`, true, true)
	add(`/componentstatuses /namespaces /nodes /persistentvolumes apiregistration.k8s.io/apiservices certificates.k8s.io/certificatesigningrequests
		networking.k8s.io/ingressclasses networking.k8s.io/ipaddresses networking.k8s.io/servicecidrs rbac.authorization.k8s.io/clusterrolebindings rbac.authorization.k8s.io/clusterroles
		storage.k8s.io/csidrivers storage.k8s.io/csinodes storage.k8s.io/storageclasses storage.k8s.io/volumeattachments storage.k8s.io/volumeattributesclasses
		admissionregistration.k8s.io/mutatingwebhookconfigurations admissionregistration.k8s.io/validatingadmissionpolicies admissionregistration.k8s.io/validatingadmissionpolicybindings
		admissionregistration.k8s.io/validatingwebhookconfigurations apiextensions.k8s.io/customresourcedefinitions scheduling.k8s.io/priorityclasses node.k8s.io/runtimeclasses
		resource.k8s.io/deviceclasses resource.k8s.io/resourceslices flowcontrol.apiserver.k8s.io/flowschemas flowcontrol.apiserver.k8s.io/prioritylevelconfigurations`, false, false)
	add(`authentication.k8s.io/selfsubjectreviews authentication.k8s.io/tokenreviews authorization.k8s.io/selfsubjectaccessreviews
		authorization.k8s.io/selfsubjectrulesreviews authorization.k8s.io/subjectaccessreviews`, false, true)
	return catalog
}

func serveReviewSnapshots(t *testing.T, rig *ingestRig, scope resourcev2.QueryScope, secretEnumeration string, rows map[string][]resourcev2.SourceObservation) *atomic.Int32 {
	t.Helper()
	listed := new(atomic.Int32)
	go func() {
		for {
			select {
			case <-t.Context().Done():
				return
			case open := <-rig.provider.opens:
				assert.Equal(t, scope, open.request.Target.Scope)
				listed.Add(1)
				typ := open.request.Target.Type
				enumeration := resourcev2.EnumerationExhausted
				if typ == k8sSecrets {
					enumeration = secretEnumeration
				}
				polledSnapshot(open, enumeration, rows[typ]...)
			}
		}
	}()
	return listed
}

func TestDeleteReviewSecretProjection(t *testing.T) {
	for _, enumeration := range []string{resourcev2.EnumerationPartial, resourcev2.EnumerationExhausted} {
		t.Run(enumeration, func(t *testing.T) {
			t.Parallel()
			rig := newIngestRig(t, resourcev2.QueryScope{})
			logTo(rig.ctrl, logging.New(logging.Config{Backend: logging.NewSinkBackend(rig.logs), Level: logging.NewLevelController(logging.LevelDebug)}))
			catalog := kubernetesReviewCatalog()
			rig.provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
			rig.provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
				record := batchDeleteRecord(req)
				record.Representation = resourcev2.Representation{ID: req.Representation, Revision: req.Representation}
				return record, nil
			}
			rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{k8sPods: {k8sOwnedBy(k8sReplicaSets, "ReplicaSet")}})
			NewGraphLive(rig.ctrl, rig.ctrl.boundary)
			newTestActionRecorder(t, rig.ctrl)
			namespace := []string{k8sNamespace}
			scope := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &namespace}, {Dimension: "name", Match: resourcev2.ScopeAny}}
			pods := reachResolve(t, rig.ctrl, k8sPods, scope).Target
			secrets := reachResolve(t, rig.ctrl, k8sSecrets, scope).Target
			row := func(target resourcev2.ReadTarget, id string) resourcev2.SourceObservation {
				record := sourceTestRecord(target, id, "uid-"+id)
				record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: k8sNamespace}}
				record.Representation = resourcev2.Representation{ID: target.Representation, Revision: target.Representation}
				return resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)}
			}
			owner, leaf, secret := row(pods, "private-owner"), row(pods, "private-leaf"), row(secrets, "private-secret")
			secret.Record.Coverage = resourcev2.Coverage{Kind: "partial", Paths: []string{"/data", "/stringData", "/metadata/annotations/kubectl.kubernetes.io~1last-applied-configuration"}, Reason: "Secret values are not sent"}
			secret.Derived = &resourcev2.DerivedFacts{Links: []resourcev2.DerivedLink{{
				Relation: resourcev2.LinkRelationOwns, Direction: resourcev2.EdgeIncoming, UID: *owner.Record.Reference.Incarnation,
				Target: resourcev2.ResourceReference{Address: owner.Record.Reference.Address},
			}}}
			listed := serveReviewSnapshots(t, rig, scope, enumeration, map[string][]resourcev2.SourceObservation{
				k8sPods: {owner, leaf}, k8sSecrets: {secret},
			})
			var arguments string
			rig.ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(_ context.Context, confirmation access.Confirmation) (bool, error) {
				arguments = confirmation.ArgumentsJSON
				return false, nil
			})))
			_, err := rig.ctrl.RunDeleteBatch(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", actions.DeleteBatchRequest{
				Route: pods.Route, Token: nativeDeleteBatchToken(), Targets: []actions.DeleteBatchTarget{
					{Reference: owner.Record.Reference},
					{Reference: leaf.Record.Reference},
				},
			})
			require.Equal(t, "DECLINED", requireAppError(t, err).Code)
			var shown struct {
				Targets []struct {
					Evidence actions.DeleteEvidence `json:"evidence"`
				} `json:"targets"`
			}
			require.NoError(t, json.Unmarshal([]byte(arguments), &shown))
			require.Len(t, shown.Targets, 2)
			assert.Equal(t, int32(31), listed.Load(), "only stored namespaced populations, once for both roots")
			assert.Empty(t, shown.Targets[1].Evidence.Dependents)
			gaps := slices.DeleteFunc(loggedLines(rig.logs), func(line string) bool { return !strings.HasPrefix(line, "delete review incomplete") })
			if enumeration == resourcev2.EnumerationPartial {
				for _, target := range shown.Targets {
					assert.Equal(t, []string{deleteEvidenceLimited}, target.Evidence.Warnings)
					assert.Empty(t, target.Evidence.Dependents, "an incomplete listing cannot prove ownership")
				}
				require.Len(t, gaps, 1, "one diagnostic for both roots")
				assert.Contains(t, gaps[0], "resourceType=k8s:/secrets")
				assert.Contains(t, gaps[0], "reason=partial enumeration")
				assert.NotContains(t, gaps[0], "private-")
			} else {
				assert.Empty(t, shown.Targets[0].Evidence.Warnings)
				assert.Empty(t, shown.Targets[1].Evidence.Warnings)
				assert.Equal(t, []resourcev2.ResourceReference{secret.Record.Reference}, shown.Targets[0].Evidence.Dependents)
				assert.Empty(t, gaps)
			}
		})
	}
}

func TestDeleteReviewOfManyKinds(t *testing.T) {
	t.Parallel()
	rig := newIngestRig(t, resourcev2.QueryScope{})
	_, refs := liveKubernetesOwners(t, rig, 65, 0, "")
	live := NewGraphLive(rig.ctrl, rig.ctrl.boundary)
	var listed atomic.Int32
	rig.provider.refusing(func(req resourcev2.SourceOpenRequest) error {
		assert.Equal(t, resourcev2.SourceModeSnapshot, req.Mode, "reviewing a deletion must not open watches for visuals")
		listed.Add(1)
		return nil
	})
	ctx := testInvocationContext()
	walk, err := live.ownership(ctx, ctx, "p1", resourcev2.AccessRoute{Connection: reachFull}, refs["web-a"], deleteEvidenceItems)
	require.NoError(t, err)
	defer walk.close()
	owned, complete := walk.owned(ctx, refs["web-a"])
	assert.Empty(t, owned)
	assert.True(t, complete)
	assert.Equal(t, int32(65), listed.Load())
}

func TestDeleteReviewSharesThePodListWithoutTakingItsVisuals(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	const kinds = 10
	_, refs := liveKubernetesOwners(t, rig, kinds, 0, "")
	var listed, watches atomic.Int32
	rig.provider.refusing(func(req resourcev2.SourceOpenRequest) error {
		if req.Mode == resourcev2.SourceModeSnapshot {
			listed.Add(1)
		} else {
			watches.Add(1)
		}
		return nil
	})
	scope := invocation.NewScope(invocation.KindWindow)
	ctx := scope.Context(t.Context())
	namespace := []string{k8sNamespace}
	target := reachResolve(t, rig.ctrl, k8sPods, resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &namespace}})
	view, err := rig.ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "none"})
	require.NoError(t, err)
	defer func() { assert.NoError(t, rig.ctrl.closeView(ctx, "p1", view.ViewID)) }()
	require.NoError(t, rig.ctrl.syncView(ctx, "p1", view.ViewID))
	require.Eventually(t, func() bool { return watches.Load() == 3 }, 5*time.Second, time.Millisecond, "the Pod list follows its owners for visuals")

	live := NewGraphLive(rig.ctrl, rig.ctrl.boundary)
	walk, err := live.ownership(ctx, ctx, "p1", target.Target.Route, refs["web-a"], deleteEvidenceItems)
	require.NoError(t, err)
	defer walk.close()
	owned, complete := walk.owned(ctx, refs["web-a"])
	assert.True(t, complete)
	assert.Empty(t, owned)
	assert.Equal(t, int32(kinds), listed.Load(), "the open Pod list serves the review too")
	assert.Equal(t, int32(3), watches.Load(), "the review must not open other watches")
	assert.Equal(t, 1, keptOpenFor(rig.ctrl, scope, k8sReplicaSets))
	assert.Equal(t, 1, keptOpenFor(rig.ctrl, scope, k8sDeployments))
	assert.Equal(t, 1, keptOpenFor(rig.ctrl, scope, k8sCustomOwners))
}

func deploymentBatch(web resourcev2.ResourceReference) actions.DeleteBatchRequest {
	targets := make([]actions.DeleteBatchTarget, 50)
	for i := range targets {
		ref := web
		if i > 0 {
			ref.Address.ID = fmt.Sprintf("other-%d", i)
			ref.Incarnation = new("uid-" + ref.Address.ID)
		}
		targets[i] = actions.DeleteBatchTarget{Reference: ref}
	}
	return actions.DeleteBatchRequest{Route: resourcev2.AccessRoute{Connection: reachFull}, Token: nativeDeleteBatchToken(), Targets: targets}
}

func TestDeleteReviewBatchSharesListingsAndStillPromptsAtTheDeadline(t *testing.T) {
	for _, stall := range []string{"", k8sDeployments} {
		t.Run("stall "+stall, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newIngestRig(t, resourcev2.QueryScope{})
				rig.ctrl.sources.maxIdle = maxIdleBytes
				rig.ctrl.ownershipWait = 0 // The wait itself is what is checked.
				const kinds = 10
				_, refs := liveKubernetesOwners(t, rig, kinds, 0, stall)
				NewGraphLive(rig.ctrl, rig.ctrl.boundary)
				newTestActionRecorder(t, rig.ctrl)
				var listed atomic.Int32
				rig.provider.refusing(func(req resourcev2.SourceOpenRequest) error {
					assert.Equal(t, resourcev2.SourceModeSnapshot, req.Mode)
					listed.Add(1)
					return nil
				})
				rig.provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
					assert.Equal(t, k8sNamespace, req.Reference.Address.Scope[0].Value)
					return batchDeleteRecord(req), nil
				}
				var arguments string
				rig.ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(_ context.Context, confirmation access.Confirmation) (bool, error) {
					arguments = confirmation.ArgumentsJSON
					return false, nil
				})))
				input := deploymentBatch(refs["web"])
				start := time.Now()
				_, err := rig.ctrl.RunDeleteBatch(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", input)
				require.Equal(t, "DECLINED", requireAppError(t, err).Code)
				require.Less(t, time.Since(start), 2*time.Second, "a stalled walk takes a moment, not the review's time")
				var shown struct {
					Targets []struct {
						Evidence actions.DeleteEvidence `json:"evidence"`
					} `json:"targets"`
				}
				require.NoError(t, json.Unmarshal([]byte(arguments), &shown))
				require.Len(t, shown.Targets, len(input.Targets))
				var warnings []string
				if stall == "" {
					assert.Equal(t, int32(kinds), listed.Load(), "one list per kind for the whole namespace")
					assert.Equal(t, []resourcev2.ResourceReference{refs["web-5d"], refs["web-extra"], refs["web-a"], refs["web-b"]}, shown.Targets[0].Evidence.Dependents)
				} else {
					warnings = []string{deleteEvidenceLimited}
					assert.Equal(t, int32(deleteSnapshotBatch), listed.Load(), "no second batch after the stalled first kind")
					assert.Equal(t, []resourcev2.ResourceReference{refs["web-5d"], refs["web-a"], refs["web-b"]}, shown.Targets[0].Evidence.Dependents)
				}
				for i, target := range shown.Targets {
					require.Equal(t, warnings, target.Evidence.Warnings, "target %d", i)
					if i != 0 {
						require.Empty(t, target.Evidence.Dependents)
					}
				}
				synctest.Wait()
				rig.ctrl.sources.mu.Lock()
				defer rig.ctrl.sources.mu.Unlock()
				assert.Empty(t, rig.ctrl.sources.sessions, "one-off review sessions do not linger")
			})
		})
	}
}

func TestGraphLiveHubPopulationLimits(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: "native::Pod"}
	catalog, err := provider.currentCatalog()(t.Context(), resourcev2.CatalogRequest{})
	require.NoError(t, err)
	for i := range maxGraphPopulations {
		carrier := catalog.Types[0]
		carrier.Type = fmt.Sprintf("native::Child%d", i)
		catalog.Types = append(catalog.Types, carrier)
	}
	bystander := catalog.Types[0]
	bystander.Type, bystander.Links = "native::Bystander", []string{resourcev2.LinkRelationOwns}
	catalog.Types = append(catalog.Types, bystander)
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
	provider.GetRelationshipsFunc = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
		if strings.HasPrefix(typ, "native::Child") {
			return []resourcev2.RelationshipDescriptor{reachField(resourcev2.RelUses, "native::Peer", "name")}, nil
		}
		return ownedByName(ctx, route, typ)
	}
	registerMockPlugin(ctrl, "p1", provider)
	hub, _ := graphquery.New(graphquery.Config{
		Policy: access.New(accesstest.NewSources(accesstest.Observing("p1", "conn-1", ""))), Gate: graphQueryGate{settings: &historySettings{inactive: true}},
		Admit: func(context.Context, string, access.Location) error { return nil }, Report: parityReporter{}, Live: NewGraphLive(ctrl, ctrl.boundary),
	})
	scope := invocation.NewScope(invocation.KindWindow)
	ctx, err := invocation.NewBoundary(nil).Admit(scope.Context(t.Context()), graphquery.OperationNeighbourhood, invocation.Target{Provider: "p1", Connection: "conn-1"})
	require.NoError(t, err)
	peer := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Peer")
	root := sourceTestRecord(peer.Target, "holder", "").Reference
	request := graphquery.NeighbourhoodRequest{Target: graphquery.Target{PluginID: "p1", Route: peer.Target.Route, Reference: &root}, Up: 1, Down: 1}
	_, err = hub.Neighbourhood(ctx, scope.Principal(), request)
	require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
	require.ErrorContains(t, err, "The connection is too large to read as it is now.")

	request.Relationships = []string{string(resourcev2.RelOwns)}
	hood, err := hub.Neighbourhood(ctx, scope.Principal(), request)
	require.NoError(t, err)
	assert.True(t, hood.Coverage.Partial)
	assert.Equal(t, []graphquery.Unread{{Connection: "conn-1", Type: "native::Pod", Reason: graphquery.UnreadRefused}}, hood.Coverage.Unread)

	root.Address.Type = bystander.Type
	_, err = hub.Neighbourhood(ctx, scope.Principal(), request)
	assert.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err), "a type with only link facts is outside the graph, not a complete empty answer")
	require.ErrorContains(t, err, "The connection does not support a live graph for this resource.")
	// A window tells this apart from a read that failed: the kind has nothing for a walk to read.
	assert.Equal(t, graphquery.ReadReason("outside_graph"), graphquery.ReadReasonOf(err))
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
					if read.holds != nil {
						// What a relationship left out leads to is not walked, and not only not drawn: the history is held to the same below.
						held := make([]string, len(walked.Nodes))
						for i, node := range walked.Nodes {
							held[i] = node.Resource.Reference.Address.ID
						}
						assert.ElementsMatch(t, read.holds, held)
					}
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
