package resource

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Invented types: a cluster of acme things. The names say what the plan has to do, not what a real plugin calls them.

func ingestTestEnvironment(id string) []resourcev2.EnvironmentIdentity {
	return []resourcev2.EnvironmentIdentity{{Scheme: "cluster", ID: id, Strength: resourcev2.EnvironmentStrong, Exclusive: false}}
}

// ingestTestType is a type with one list of its members, whose dimensions are listed by every value.
func ingestTestType(typ string, dimensions ...string) resourcev2.ResourceType {
	identity := make([]resourcev2.Dimension, 0, len(dimensions))
	scope := make(resourcev2.QueryScope, 0, len(dimensions))
	for _, name := range dimensions {
		identity = append(identity, resourcev2.Dimension{Name: name, AllowEmpty: false})
		scope = append(scope, resourcev2.ScopeConstraint{Dimension: name, Match: resourcev2.ScopeAny, Values: nil})
	}
	return resourcev2.ResourceType{
		Type: typ, IdentityDimensions: identity, QueryDimensions: identity, DefaultRepresentation: "native",
		Environment:  ingestTestEnvironment("uid-1"),
		Capabilities: []resourcev2.Capability{{Operation: resourcev2.OperationSourceUpdates, Scope: scope, Guarantee: ""}},
		Facts:        []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString, Description: ""}},
	}
}

func ingestFieldPath(path string) *resourcev2.RelationshipExtractor {
	return &resourcev2.RelationshipExtractor{Method: "fieldPath", FieldPath: path, LabelSelector: nil}
}

func ingestDeclared(relationship resourcev2.RelationshipType, target string, direction resourcev2.EdgeDirection, extractor *resourcev2.RelationshipExtractor) resourcev2.RelationshipDescriptor {
	return resourcev2.RelationshipDescriptor{
		Type: relationship, TargetType: target, Label: "label of " + string(relationship), Direction: direction, Extractor: extractor,
		TargetScope: nil, ScopeExtractors: nil,
	}
}

func ingestTypeTokens(plan ingestPlan) []string {
	tokens := make([]string, 0, len(plan.types))
	for _, t := range plan.types {
		tokens = append(tokens, t.typ)
	}
	return tokens
}

func TestIngestPlanRecordsTheTypesOfARecordedRelationshipAndNoOthers(t *testing.T) {
	catalog := resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{
		ingestTestType("pods", "namespace"), ingestTestType("nodes"), ingestTestType("configmaps", "namespace"),
		ingestTestType("events", "namespace"), ingestTestType("leases", "namespace"),
	}}
	declared := map[string][]resourcev2.RelationshipDescriptor{
		"pods": {
			ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName")),
			ingestDeclared(resourcev2.RelUses, "configmaps", resourcev2.EdgeOutgoing, ingestFieldPath("spec.config")),
		},
	}

	plan := planIngest(catalog, declared, maxGraphIngestTypes)

	assert.Equal(t, []string{"configmaps", "nodes", "pods"}, ingestTypeTokens(plan), "events and leases declare facts too, and take part in nothing")
	assert.Empty(t, plan.skipped)
	assert.Empty(t, plan.unrecorded)
	assert.Equal(t, "r1", plan.revision)
	for _, t2 := range plan.types {
		if t2.typ == "pods" {
			assert.Len(t, t2.declarations, 2)
			assert.Equal(t, []string{"phase"}, t2.facts, "the facts a type declares are the only ones recorded")
		}
	}
}

func TestIngestPlanStoresEachRelationshipFromTheEndThatHoldsIt(t *testing.T) {
	catalog := resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{
		ingestTestType("replicasets", "namespace"), ingestTestType("pods", "namespace"), ingestTestType("nodes"),
	}}
	declared := map[string][]resourcev2.RelationshipDescriptor{
		// The owned resource names its owner, so it holds "owns", and the relationship reads against the stored direction.
		"pods": {ingestDeclared(resourcev2.RelOwns, "replicasets", resourcev2.EdgeIncoming, ingestFieldPath("metadata.ownerName"))},
		// The owner declares the same relationship from its end: the edge is already held, and is not held twice.
		"replicasets": {ingestDeclared(resourcev2.RelOwns, "pods", resourcev2.EdgeOutgoing, ingestFieldPath("status.podNames"))},
		// A node that declares what runs on it holds nothing: the pod that runs on it does.
		"nodes": {ingestDeclared(resourcev2.RelRunsOn, "pods", resourcev2.EdgeIncoming, ingestFieldPath("status.pods"))},
	}

	plan := planIngest(catalog, declared, maxGraphIngestTypes)

	assert.Equal(t, []string{"pods", "replicasets"}, ingestTypeTokens(plan), "the node holds no recorded edge and no recorded edge points at it")
	for _, recorded := range plan.types {
		switch recorded.typ {
		case "pods":
			require.Len(t, recorded.declarations, 1)
			assert.True(t, recorded.declarations[0].inverse, "owns reads from the owner to the owned, and is stored on the owned")
			assert.Equal(t, resourcev2.RelOwns, recorded.declarations[0].descriptor.Type)
		case "replicasets":
			assert.Empty(t, recorded.declarations, "the owner's own declaration is not recorded")
		}
	}
	assert.Equal(t, []string{"runs_on"}, plan.unrecorded, "a relationship nothing records is said so")
}

func TestIngestPlanLeavesSelectorsOutAndSaysSo(t *testing.T) {
	catalog := resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{ingestTestType("services", "namespace"), ingestTestType("pods", "namespace")}}
	selector := &resourcev2.RelationshipExtractor{Method: "labelSelector", FieldPath: "spec.selector", LabelSelector: nil}
	declared := map[string][]resourcev2.RelationshipDescriptor{
		"services": {ingestDeclared(resourcev2.RelSelects, "pods", resourcev2.EdgeOutgoing, selector), ingestDeclared(resourcev2.RelExposes, "pods", resourcev2.EdgeOutgoing, nil)},
	}

	plan := planIngest(catalog, declared, maxGraphIngestTypes)

	assert.Empty(t, plan.types, "no type takes part in a relationship that is recorded")
	assert.Equal(t, []string{"exposes", "selects"}, plan.unrecorded)
}

func TestIngestPlanSkipsTypesItCannotNameAndReportsThem(t *testing.T) {
	bare := ingestTestType("pods", "namespace")
	bare.Environment = nil
	ambiguous := ingestTestType("nodes")
	ambiguous.Capabilities = append(ambiguous.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: nil, Guarantee: ""})
	catalog := resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{bare, ambiguous, ingestTestType("configmaps", "namespace")}}
	declared := map[string][]resourcev2.RelationshipDescriptor{
		"pods":  {ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))},
		"nodes": {ingestDeclared(resourcev2.RelUses, "configmaps", resourcev2.EdgeOutgoing, ingestFieldPath("spec.config"))},
	}

	plan := planIngest(catalog, declared, maxGraphIngestTypes)

	assert.Empty(t, plan.types, "no type that holds an edge can be recorded, so nothing they point at is either")
	assert.Equal(t, []ingestSkip{{typ: "nodes", state: GraphHistoryTypeUnsupportedScope}, {typ: "pods", state: GraphHistoryTypeNoEnvironment}}, plan.skipped)
}

func TestIngestPlanRecordsEdgesOnlyWithinOneEnvironment(t *testing.T) {
	elsewhere := ingestTestType("nodes")
	elsewhere.Environment = ingestTestEnvironment("uid-other")
	catalog := resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{ingestTestType("pods", "namespace"), elsewhere}}
	declared := map[string][]resourcev2.RelationshipDescriptor{
		"pods": {ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))},
	}

	plan := planIngest(catalog, declared, maxGraphIngestTypes)

	assert.Empty(t, plan.types)
	assert.Equal(t, []string{"runs_on"}, plan.unrecorded)
}

func TestIngestPlanCapsTheTypesAndKeepsDeclarersFirst(t *testing.T) {
	catalog := resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{
		ingestTestType("alpha"), ingestTestType("beta"), ingestTestType("gamma"), ingestTestType("zeta"),
	}}
	declared := map[string][]resourcev2.RelationshipDescriptor{
		"zeta":  {ingestDeclared(resourcev2.RelUses, "alpha", resourcev2.EdgeOutgoing, ingestFieldPath("a"))},
		"gamma": {ingestDeclared(resourcev2.RelUses, "beta", resourcev2.EdgeOutgoing, ingestFieldPath("b"))},
	}

	plan := planIngest(catalog, declared, 2)

	assert.Equal(t, []string{"gamma", "zeta"}, ingestTypeTokens(plan), "the types that hold an edge come before the ones it points at")
	assert.Equal(t, []ingestSkip{{typ: "alpha", state: GraphHistoryTypeOverLimit}, {typ: "beta", state: GraphHistoryTypeOverLimit}}, plan.skipped)
	for _, recorded := range plan.types {
		assert.Empty(t, recorded.declarations, "an edge to a type that is not recorded is not recorded")
	}
}

func TestIngestScopesFollowWhatTheSessionLists(t *testing.T) {
	descriptor := ingestTestType("pods", "namespace", "zone")
	oneOf := func(dimension string, values ...string) resourcev2.ScopeConstraint {
		return resourcev2.ScopeConstraint{Dimension: dimension, Match: resourcev2.ScopeOneOf, Values: &values}
	}
	anyOf := func(dimension string) resourcev2.ScopeConstraint {
		return resourcev2.ScopeConstraint{Dimension: dimension, Match: resourcev2.ScopeAny, Values: nil}
	}
	empty := []string{}

	whole, ok := ingestScopesOf(descriptor, resourcev2.QueryScope{anyOf("namespace"), anyOf("zone")})
	require.True(t, ok)
	assert.Equal(t, ingestScopeWhole, whole.mode)

	finite, ok := ingestScopesOf(descriptor, resourcev2.QueryScope{oneOf("namespace", "b", "a"), oneOf("zone", "z1")})
	require.True(t, ok)
	assert.Equal(t, ingestScopeFinite, finite.mode)
	assert.Equal(t, []string{"namespace=a&zone=z1", "namespace=b&zone=z1"}, finite.keys, "a population for each combination, in order")

	partial, ok := ingestScopesOf(descriptor, resourcev2.QueryScope{oneOf("namespace", "a"), anyOf("zone")})
	require.True(t, ok)
	assert.Equal(t, ingestScopeMember, partial.mode, "the scopes are the ones the members name")

	_, ok = ingestScopesOf(descriptor, resourcev2.QueryScope{oneOf("namespace"), anyOf("zone")})
	assert.False(t, ok, "a selection of nothing is not a list of anything")
	_, ok = ingestScopesOf(descriptor, resourcev2.QueryScope{oneOf("namespace", empty...), anyOf("zone")})
	assert.False(t, ok)
	_, ok = ingestScopesOf(descriptor, resourcev2.QueryScope{anyOf("namespace")})
	assert.False(t, ok, "a dimension of the identity that the scope leaves out")

	many := make([]string, 0, maxGraphIngestUnits+1)
	for i := range maxGraphIngestUnits + 1 {
		many = append(many, strings.Repeat("n", i+1))
	}
	tooMany, ok := ingestScopesOf(ingestTestType("pods", "namespace"), resourcev2.QueryScope{oneOf("namespace", many...)})
	require.True(t, ok)
	assert.Equal(t, ingestScopeMember, tooMany.mode, "more scopes than populations are written as their members name them")
}

func TestIngestLabelsAreClampedToWhatTheHistoryHolds(t *testing.T) {
	labels := map[string]string{"": "no key", "bad\x00key": "x", "a-ok": "fine", "bad-value": "a\x00b", "invalid": string([]byte{0xff, 0xfe}), "long": strings.Repeat("v", graphhistory.MaxNameBytes+1)}
	for i := range 300 {
		labels[fmt.Sprintf("k%03d", i)] = "v"
	}

	kept := clampGraphLabels(labels)

	assert.Len(t, kept, graphhistory.MaxLabels, "no more than the history keeps")
	assert.Equal(t, "fine", kept["a-ok"])
	for key, value := range kept {
		assert.True(t, graphhistory.ValidText(key) && graphhistory.ValidText(value) && key != "", key)
	}
	assert.Contains(t, kept, "k000", "the first by key order are kept")
	assert.NotContains(t, kept, "k299")
	assert.Nil(t, clampGraphLabels(map[string]string{"": "x"}))
}

func TestIngestAttributesAreOnlyTheFactsATypeDeclares(t *testing.T) {
	facts, err := derived.NewFactSet(&resourcev2.DerivedFacts{
		Facts: map[string]resourcev2.FactValue{"phase": resourcev2.StringFact("Running"), "token": resourcev2.StringFact("do-not-record"), "ready": {Bool: new(true)}},
		Parts: nil, Links: nil,
	}, nil)
	require.NoError(t, err)

	attributes := graphAttributes(facts, []string{"phase", "ready", "absent"})

	assert.JSONEq(t, `{"phase":"Running","ready":true}`, string(attributes), "a fact the type does not declare is never recorded, and an absent one is left out")
	assert.Nil(t, graphAttributes(facts, []string{"absent"}))
	assert.Nil(t, graphAttributes(nil, []string{"phase"}))
	big, err := derived.NewFactSet(&resourcev2.DerivedFacts{Facts: map[string]resourcev2.FactValue{"phase": resourcev2.StringFact(strings.Repeat("x", maxGraphIngestFactBytes))}, Parts: nil, Links: nil}, nil)
	require.NoError(t, err)
	assert.Nil(t, graphAttributes(big, []string{"phase"}), "a fact that does not fit is left out, and the attributes are never a body")
}

func TestIngestEdgesAreReadFromTheBodyOfTheDeclaringResource(t *testing.T) {
	declaration := ingestDeclared(resourcev2.RelUses, "configmaps", resourcev2.EdgeOutgoing, ingestFieldPath("spec.configs"))
	declaration.ScopeExtractors = []resourcev2.ScopeExtractor{{Dimension: "namespace", FieldPath: "metadata.namespace"}}
	plan := planIngest(
		resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{ingestTestType("pods", "namespace"), ingestTestType("configmaps", "namespace")}},
		map[string][]resourcev2.RelationshipDescriptor{"pods": {declaration}}, maxGraphIngestTypes)
	var pods ingestType
	for _, recorded := range plan.types {
		if recorded.typ == "pods" {
			pods = recorded
		}
	}
	require.Len(t, pods.declarations, 1)

	edges := pods.edgesOf("env-1", []byte(`{"metadata":{"namespace":"shop"},"spec":{"configs":["cfg-b","cfg-a","cfg-a",""]}}`))

	require.Len(t, edges, 2, "the same target named twice is one edge")
	assert.Equal(t, graphhistory.Ref{Environment: "env-1", Type: "configmaps", Scope: "namespace=shop", Name: "cfg-a"}, edges[0].Target)
	assert.Equal(t, graphhistory.Ref{Environment: "env-1", Type: "configmaps", Scope: "namespace=shop", Name: "cfg-b"}, edges[1].Target)
	assert.Equal(t, "uses", edges[0].Relationship)
	assert.False(t, edges[0].Inverse)
	assert.Equal(t, pods.declarations[0].origin, edges[0].Origin)
	assert.Equal(t, "label of uses", edges[0].Label)

	assert.Empty(t, pods.edgesOf("env-1", []byte(`{"spec":{"configs":["cfg-a"]}}`)), "a scope the body does not give names no target")
	assert.Empty(t, pods.edgesOf("env-1", []byte(`{"metadata":{"namespace":"shop"},"spec":{}}`)), "a body without the field has no edge")
	assert.Empty(t, pods.edgesOf("env-1", []byte(`{"metadata":{"namespace":"shop"},"spec":{"configs":[1,2]}}`)), "a target that is not text is not a target")
}

func TestIngestOriginsNameADeclarationAndNothingElse(t *testing.T) {
	first := ingestDeclared(resourcev2.RelUses, "configmaps", resourcev2.EdgeOutgoing, ingestFieldPath("spec.configs"))
	same := ingestDeclared(resourcev2.RelUses, "configmaps", resourcev2.EdgeOutgoing, ingestFieldPath("spec.configs"))
	other := ingestDeclared(resourcev2.RelUses, "configmaps", resourcev2.EdgeOutgoing, ingestFieldPath("spec.envFrom"))
	otherType := ingestDeclared(resourcev2.RelExposes, "configmaps", resourcev2.EdgeOutgoing, ingestFieldPath("spec.configs"))

	assert.Equal(t, ingestOrigin(first), ingestOrigin(same), "the origin of a declaration is the same every time it is read")
	assert.NotEqual(t, ingestOrigin(first), ingestOrigin(other), "two declarations of one type to one target are two origins")
	assert.NotEqual(t, ingestOrigin(first), ingestOrigin(otherType))
	assert.LessOrEqual(t, len(ingestOrigin(first)), graphhistory.MaxNameBytes)
}
