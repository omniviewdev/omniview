package resource

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ingestEdgesOf reads the edges that the declarations of a type find in the body of a member.
func ingestEdgesOf(typ *ingestType, body string) []graphhistory.Edge {
	return typ.reader.Read("env-1", graphextract.Member{Body: []byte(body)}, nil, maxGraphIngestEdges).Edges
}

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

// ingestTestSelectable is ingestTestType with a dimension that only selects what a read lists and is no part of the
// identity, as a name a read can select by is: the session lists every name.
func ingestTestSelectable(typ string, dimensions ...string) resourcev2.ResourceType {
	descriptor := ingestTestType(typ, dimensions...)
	descriptor.QueryDimensions = append(slices.Clone(descriptor.QueryDimensions), resourcev2.Dimension{Name: "name", AllowEmpty: false})
	descriptor.Capabilities = []resourcev2.Capability{{
		Operation: resourcev2.OperationSourceUpdates,
		Scope:     append(slices.Clone(descriptor.Capabilities[0].Scope), resourcev2.ScopeConstraint{Dimension: "name", Match: resourcev2.ScopeAny, Values: nil}),
		Guarantee: "",
	}}
	return descriptor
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
			assert.Len(t, t2.reader.Rules, 2)
			assert.Equal(t, []ingestFact{{name: "phase", changes: false}}, t2.facts, "the facts a type declares are the only ones recorded, and one whose plugin declares no tracking is kept as last known")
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
			require.Len(t, recorded.reader.Rules, 1)
			assert.Equal(t, graphhistory.SenseInverse, recorded.reader.Rules[0].Sense, "owns reads from the owner to the owned, and is stored on the owned")
			assert.Equal(t, resourcev2.RelOwns, recorded.reader.Rules[0].Descriptor.Type)
		case "replicasets":
			assert.Empty(t, recorded.reader.Rules, "the owner's own declaration is not recorded")
		}
	}
	assert.Equal(t, []string{"runs_on"}, plan.unrecorded, "a relationship nothing records is said so")
}

func TestIngestPlanRecordsSelectorsAndLeavesOutWhatThePluginResolves(t *testing.T) {
	catalog := resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{ingestTestType("services", "namespace"), ingestTestType("pods", "namespace")}}
	selector := &resourcev2.RelationshipExtractor{Method: resourcev2.MethodLabelSelector, FieldPath: "spec.selector", LabelSelector: nil}
	declared := map[string][]resourcev2.RelationshipDescriptor{
		"services": {ingestDeclared(resourcev2.RelSelects, "pods", resourcev2.EdgeOutgoing, selector), ingestDeclared(resourcev2.RelExposes, "pods", resourcev2.EdgeOutgoing, nil)},
	}

	plan := planIngest(catalog, declared, maxGraphIngestTypes)

	assert.Equal(t, []string{"pods", "services"}, ingestTypeTokens(plan), "the type that holds a selector is recorded, and so is the type it selects")
	for _, recorded := range plan.types {
		switch recorded.typ {
		case "services":
			assert.True(t, recorded.selector, "the service holds a selector")
			assert.False(t, recorded.candidate)
			require.Len(t, recorded.reader.Rules, 1)
			assert.Equal(t, "selects", string(recorded.reader.Rules[0].Descriptor.Type))
		case "pods":
			assert.True(t, recorded.candidate, "the pods keep their labels for the selector")
			assert.False(t, recorded.selector)
		}
	}
	assert.Equal(t, []string{"exposes"}, plan.unrecorded, "a declaration that leaves resolution to its plugin is not recorded, and is said so")
}

func TestIngestPlanSaysARelationshipIsUnrecordedWhenTheTypeItPointsAtIsNot(t *testing.T) {
	bare := ingestTestType("pods", "namespace")
	bare.Environment = nil
	catalog := resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{ingestTestType("services", "namespace"), bare}}
	selector := &resourcev2.RelationshipExtractor{Method: resourcev2.MethodLabelSelector, FieldPath: "spec.selector", LabelSelector: nil}
	declared := map[string][]resourcev2.RelationshipDescriptor{
		"services": {
			ingestDeclared(resourcev2.RelSelects, "pods", resourcev2.EdgeOutgoing, selector),
			ingestDeclared(resourcev2.RelUses, "pods", resourcev2.EdgeOutgoing, ingestFieldPath("spec.pod")),
		},
	}

	plan := planIngest(catalog, declared, maxGraphIngestTypes)

	assert.Equal(t, []string{"services"}, ingestTypeTokens(plan), "the service is recorded: it holds declarations that could be read")
	assert.Equal(t, []ingestSkip{{typ: "pods", state: GraphHistoryTypeNoEnvironment}}, plan.skipped)
	assert.Empty(t, plan.types[0].reader.Rules, "and it reads no edge, because the type they point at is not recorded")
	assert.Equal(t, []string{"selects", "uses"}, plan.unrecorded, "so the plan says that no edge of either is recorded, and not only the state of the type")
}

func TestIngestPlanRecordsLinksForTheTypesItRecordsAndAddsNoType(t *testing.T) {
	carrier := ingestTestType("alpha", "namespace")
	carrier.Links = []string{"owns", "member_of"}
	bystander := ingestTestType("gamma", "namespace")
	bystander.Links = []string{"owns", "acme.grants"}
	elsewhere := ingestTestType("delta", "namespace")
	elsewhere.Environment = ingestTestEnvironment("uid-other")
	catalog := resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{carrier, ingestTestType("beta", "namespace"), bystander, elsewhere}}
	declared := map[string][]resourcev2.RelationshipDescriptor{
		"alpha": {ingestDeclared(resourcev2.RelUses, "beta", resourcev2.EdgeOutgoing, ingestFieldPath("spec.to"))},
		"delta": {ingestDeclared(resourcev2.RelUses, "delta", resourcev2.EdgeOutgoing, ingestFieldPath("spec.to"))},
	}

	plan := planIngest(catalog, declared, maxGraphIngestTypes)

	assert.Equal(t, []string{"alpha", "beta", "delta"}, ingestTypeTokens(plan), "a type that only carries links is not recorded: links select no type")
	for _, recorded := range plan.types {
		switch recorded.typ {
		case "alpha":
			assert.Equal(t, []string{"member_of", "owns"}, recorded.reader.Links.Relations)
			assert.Equal(t, map[string]graphextract.LinkTarget{"alpha": {Identity: []string{"namespace"}}, "beta": {Identity: []string{"namespace"}}}, recorded.reader.Links.Targets,
				"a link may point at the types the plan records in the environment of the carrier, and at no other")
			assert.True(t, recorded.reads())
		case "beta":
			assert.Empty(t, recorded.reader.Links.Relations)
			assert.Empty(t, recorded.reader.Links.Targets, "a type that declares no relation for its links records none")
		case "delta":
			assert.Empty(t, recorded.reader.Links.Relations)
		}
	}
	assert.Equal(t, []string{"acme.grants"}, plan.unrecorded, "a relation that only an unrecorded type carries is said to be unrecorded, and one that a recorded type carries is not")
}

func TestIngestPlanSaysWhichRelationsOfAPluginItRefuses(t *testing.T) {
	catalog := resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{ingestTestType("alpha", "namespace"), ingestTestType("beta", "namespace")}}
	declared := map[string][]resourcev2.RelationshipDescriptor{
		"alpha": {
			ingestDeclared("acme.grants", "beta", resourcev2.EdgeOutgoing, ingestFieldPath("spec.to")),
			ingestDeclared("other.grants", "beta", resourcev2.EdgeOutgoing, ingestFieldPath("spec.other")),
		},
	}
	admitted, refused := graphextract.Admit("acme", declared)

	plan := planIngest(catalog, admitted, maxGraphIngestTypes)
	plan.refuse(refused)

	require.Len(t, plan.types, 2)
	require.Len(t, plan.types[0].reader.Rules, 1, "the relation of the plugin's own is recorded")
	assert.Equal(t, "acme.grants", string(plan.types[0].reader.Rules[0].Descriptor.Type))
	assert.Equal(t, []string{"other.grants"}, plan.unrecorded, "the relation of another plugin is refused, and the window is told so")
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
		assert.Empty(t, recorded.reader.Rules, "an edge to a type that is not recorded is not recorded")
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

func TestIngestScopesIgnoreADimensionThatOnlySelects(t *testing.T) {
	oneOf := func(dimension string, values ...string) resourcev2.ScopeConstraint {
		return resourcev2.ScopeConstraint{Dimension: dimension, Match: resourcev2.ScopeOneOf, Values: &values}
	}
	anyOf := func(dimension string) resourcev2.ScopeConstraint {
		return resourcev2.ScopeConstraint{Dimension: dimension, Match: resourcev2.ScopeAny, Values: nil}
	}
	namespaced := ingestTestSelectable("pods", "namespace")

	whole, ok := ingestScopesOf(namespaced, resourcev2.QueryScope{anyOf("name"), anyOf("namespace")})
	require.True(t, ok, "every name of every namespace is the whole of the type, as it is with no dimension that only selects")
	assert.Equal(t, ingestScopeWhole, whole.mode)

	finite, ok := ingestScopesOf(namespaced, resourcev2.QueryScope{anyOf("name"), oneOf("namespace", "b", "a")})
	require.True(t, ok, "every name of some namespaces is a whole population for each of them")
	assert.Equal(t, ingestScopeFinite, finite.mode)
	assert.Equal(t, []string{"namespace=a", "namespace=b"}, finite.keys)

	clusterWide, ok := ingestScopesOf(ingestTestSelectable("nodes"), resourcev2.QueryScope{anyOf("name")})
	require.True(t, ok)
	assert.Equal(t, ingestScopeWhole, clusterWide.mode)

	_, ok = ingestScopesOf(namespaced, resourcev2.QueryScope{oneOf("name", "web"), anyOf("namespace")})
	assert.False(t, ok, "some names of a population is part of it, and no list of members can say what else is there")
	_, ok = ingestScopesOf(namespaced, resourcev2.QueryScope{anyOf("namespace")})
	assert.False(t, ok, "the scope leaves out a dimension the type queries")
	_, ok = ingestScopesOf(namespaced, resourcev2.QueryScope{anyOf("zone"), anyOf("namespace")})
	assert.False(t, ok, "a dimension the type does not query")
}

func TestIngestPlanRecordsTypesWhoseQueryHasADimensionThatOnlySelects(t *testing.T) {
	catalog := resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{ingestTestSelectable("pods", "namespace"), ingestTestSelectable("nodes")}}
	declared := map[string][]resourcev2.RelationshipDescriptor{
		"pods": {ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))},
	}

	plan := planIngest(catalog, declared, maxGraphIngestTypes)

	assert.Equal(t, []string{"nodes", "pods"}, ingestTypeTokens(plan), "the name that a read can select by is no reason not to record a type")
	assert.Empty(t, plan.skipped)
}

func TestIngestAttributesAreOnlyTheFactsATypeRecords(t *testing.T) {
	facts, err := derived.NewFactSet(&resourcev2.DerivedFacts{
		Facts: map[string]resourcev2.FactValue{"phase": resourcev2.StringFact("Running"), "token": resourcev2.StringFact("do-not-record"), "ready": {Bool: new(true)}},
		Parts: nil, Links: nil,
	}, nil)
	require.NoError(t, err)
	recorded := []ingestFact{{name: "phase", changes: true}, {name: "ready", changes: false}, {name: "absent", changes: true}}

	changing, latest := graphAttributes(facts, recorded)

	assert.JSONEq(t, `{"phase":"Running"}`, "{"+string(changing)+"}", "the facts whose change makes a version, and not one the type does not record, whatever the plugin derived")
	assert.JSONEq(t, `{"ready":true}`, "{"+string(latest)+"}", "the facts kept as last known, apart from them")
	assert.JSONEq(t, `{"phase":"Running","ready":true}`, string(joinAttributes(changing, string(latest))), "and an absent fact is left out")
	assert.JSONEq(t, `{"ready":true}`, string(joinAttributes(nil, string(latest))))
	assert.Nil(t, joinAttributes(nil, ""), "no fact is no attributes")
	none, noneLatest := graphAttributes(facts, []ingestFact{{name: "absent", changes: true}})
	assert.Nil(t, none)
	assert.Nil(t, noneLatest)
	none, noneLatest = graphAttributes(nil, recorded)
	assert.Nil(t, none)
	assert.Nil(t, noneLatest)
	big, err := derived.NewFactSet(&resourcev2.DerivedFacts{Facts: map[string]resourcev2.FactValue{"phase": resourcev2.StringFact(strings.Repeat("x", maxGraphIngestFactBytes))}, Parts: nil, Links: nil}, nil)
	require.NoError(t, err)
	bigChanging, bigLatest := graphAttributes(big, recorded)
	assert.Nil(t, bigChanging, "a fact that does not fit is left out, and the attributes are never a body")
	assert.Nil(t, bigLatest)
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
	require.Len(t, pods.reader.Rules, 1)

	edges := ingestEdgesOf(&pods, `{"metadata":{"namespace":"shop"},"spec":{"configs":["cfg-b","cfg-a","cfg-a",""]}}`)

	require.Len(t, edges, 2, "the same target named twice is one edge")
	assert.Equal(t, graphhistory.Ref{Environment: "env-1", Type: "configmaps", Scope: "namespace=shop", Name: "cfg-a"}, edges[0].Target)
	assert.Equal(t, graphhistory.Ref{Environment: "env-1", Type: "configmaps", Scope: "namespace=shop", Name: "cfg-b"}, edges[1].Target)
	assert.Equal(t, "uses", edges[0].Relationship)
	assert.Equal(t, graphhistory.SenseForward, edges[0].Sense)
	assert.Equal(t, pods.reader.Rules[0].Origin, edges[0].Origin)
	assert.Equal(t, "label of uses", edges[0].Label)

	assert.Empty(t, ingestEdgesOf(&pods, `{"spec":{"configs":["cfg-a"]}}`), "a scope the body does not give names no target")
	assert.Empty(t, ingestEdgesOf(&pods, `{"metadata":{"namespace":"shop"},"spec":{}}`), "a body without the field has no edge")
	assert.Empty(t, ingestEdgesOf(&pods, `{"metadata":{"namespace":"shop"},"spec":{"configs":[1,2]}}`), "a target that is not text is not a target")
}

func TestIngestOriginsNameADeclarationAndNothingElse(t *testing.T) {
	first := ingestDeclared(resourcev2.RelUses, "configmaps", resourcev2.EdgeOutgoing, ingestFieldPath("spec.configs"))
	same := ingestDeclared(resourcev2.RelUses, "configmaps", resourcev2.EdgeOutgoing, ingestFieldPath("spec.configs"))
	other := ingestDeclared(resourcev2.RelUses, "configmaps", resourcev2.EdgeOutgoing, ingestFieldPath("spec.envFrom"))
	otherType := ingestDeclared(resourcev2.RelExposes, "configmaps", resourcev2.EdgeOutgoing, ingestFieldPath("spec.configs"))

	assert.Equal(t, graphextract.Origin(first), graphextract.Origin(same), "the origin of a declaration is the same every time it is read")
	assert.NotEqual(t, graphextract.Origin(first), graphextract.Origin(other), "two declarations of one type to one target are two origins")
	assert.NotEqual(t, graphextract.Origin(first), graphextract.Origin(otherType))
	assert.LessOrEqual(t, len(graphextract.Origin(first)), graphhistory.MaxNameBytes)
}
