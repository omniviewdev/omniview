package graphextract

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	environment = graphhistory.Environment("env-1")
	edgeLimit   = 256
)

func inZone(d resourcev2.RelationshipDescriptor) resourcev2.RelationshipDescriptor {
	d.ScopeExtractors = []resourcev2.ScopeExtractor{{Dimension: "zone", FieldPath: "meta.zone"}}
	return d
}

func target(typ, zone, name string) graphhistory.Ref {
	return graphhistory.Ref{Environment: environment, Type: typ, Scope: "zone=" + zone, Name: name}
}

func TestReadMakesTheEdgesOfAnOwnedResourceFromItsOwnBody(t *testing.T) {
	owned := inZone(declared(resourcev2.RelOwns, "gizmos", resourcev2.EdgeIncoming, resourcev2.MethodFieldPath, "spec.owner"))
	reader := Reader{Rules: []Rule{NewRule(owned, []string{"zone"})}}

	result := reader.Read(environment, Member{Body: []byte(`{"meta":{"zone":"a"},"spec":{"owner":"g1"}}`)}, nil, edgeLimit)

	assert.Equal(t, []graphhistory.Edge{{
		Relationship: "owns", Sense: graphhistory.SenseInverse, Label: "label of owns", Target: target("gizmos", "a", "g1"), Origin: reader.Rules[0].Origin,
	}}, result.Edges, "the owned resource holds the edge, and it reads from its owner")
	assert.Zero(t, result.Cut)
	assert.Empty(t, result.Unclaimed)
}

func TestReadFollowsNestedArraysAndKeysWithDots(t *testing.T) {
	routes := inZone(declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, "spec.rules.#.paths.#.to|@flatten"))
	labelled := inZone(declared(resourcev2.RelMemberOf, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, `meta.labels.acme\.test/group`))
	reader := Reader{Rules: []Rule{NewRule(routes, []string{"zone"}), NewRule(labelled, []string{"zone"})}}

	result := reader.Read(environment, Member{Body: []byte(
		`{"meta":{"zone":"a","labels":{"acme.test/group":"g9"}},"spec":{"rules":[{"paths":[{"to":"g2"},{"to":"g1"}]},{"paths":[{"to":"g1"}]}]}}`,
	)}, nil, edgeLimit)

	names := make([]string, 0, len(result.Edges))
	for _, edge := range result.Edges {
		names = append(names, edge.Relationship+":"+edge.Target.Name)
	}
	assert.ElementsMatch(t, []string{"uses:g1", "uses:g2", "member_of:g9"}, names, "the same target named twice is one edge")
}

func TestReadMakesNoEdgeForATargetItCannotNameInTheScopeOfItsType(t *testing.T) {
	reader := Reader{Rules: []Rule{NewRule(inZone(declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, "spec.to")), []string{"zone"})}}

	for name, body := range map[string]string{
		"a scope the body does not give": `{"spec":{"to":"g1"}}`,
		"no field":                       `{"meta":{"zone":"a"},"spec":{}}`,
		"a target that is not text":      `{"meta":{"zone":"a"},"spec":{"to":7}}`,
	} {
		assert.Empty(t, reader.Read(environment, Member{Body: []byte(body)}, nil, edgeLimit).Edges, name)
	}

	byAccount := Reader{Rules: []Rule{NewRule(inZone(declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, "spec.to")), []string{"account", "zone"})}}
	assert.Empty(t, byAccount.Read(environment, Member{Body: []byte(`{"meta":{"zone":"a"},"spec":{"to":"g1"}}`)}, nil, edgeLimit).Edges,
		"a scope that does not name every dimension of the identity of the target type names no target")
}

func selectorRule(method resourcev2.ExtractorMethod) Rule {
	return NewRule(inZone(declared(resourcev2.RelSelects, "widgets", resourcev2.EdgeOutgoing, method, "spec.selector")), []string{"zone"})
}

// widgets puts widgets into an index that covers them: two roles in zone a, and one in zone b.
func widgets(t *testing.T) *Index {
	t.Helper()
	index := NewIndex()
	for _, widget := range []struct {
		zone, name string
		labels     map[string]string
	}{
		{"a", "w1", map[string]string{"role": "web", "tier": "front"}},
		{"a", "w2", map[string]string{"role": "web"}},
		{"a", "w3", map[string]string{"role": "db"}},
		{"a", "w4", nil},
		{"b", "w5", map[string]string{"role": "web"}},
	} {
		index.Put(Candidate{Type: "widgets", Scope: "zone=" + widget.zone, Name: widget.name, Labels: widget.labels})
	}
	index.Cover("widgets", Coverage{All: true, Scopes: nil})
	return index
}

func selected(result Result) []string {
	names := make([]string, 0, len(result.Edges))
	for _, edge := range result.Edges {
		names = append(names, edge.Target.Scope+"/"+edge.Target.Name)
	}
	return names
}

func TestReadMakesTheEdgesOfASelectorFromTheLabelsOfTheMembersOfItsScope(t *testing.T) {
	index := widgets(t)
	holder := Holder{Type: "gizmos", Key: "g1"}

	plain := Reader{Rules: []Rule{selectorRule(resourcev2.MethodLabelSelector)}}
	result := plain.Read(environment, Member{Holder: holder, Body: []byte(`{"meta":{"zone":"a"},"spec":{"selector":{"role":"web"}}}`)}, index, edgeLimit)
	assert.Equal(t, []string{"zone=a/w1", "zone=a/w2"}, selected(result), "the members of the scope that carry the labels, and none of another scope")
	assert.Equal(t, graphhistory.SenseForward, result.Edges[0].Sense, "the selector holds the edge, and it reads from the selector")
	assert.Equal(t, "selects", result.Edges[0].Relationship)
	assert.Equal(t, plain.Rules[0].Origin, result.Edges[0].Origin)

	empty := plain.Read(environment, Member{Holder: holder, Body: []byte(`{"meta":{"zone":"a"},"spec":{"selector":{}}}`)}, index, edgeLimit)
	assert.Empty(t, empty.Edges, "an empty map selects nothing")
	assert.Empty(t, empty.Unclaimed, "and the selector is the member's to claim: it says that it selects nothing")

	object := Reader{Rules: []Rule{selectorRule(resourcev2.MethodLabelSelectorObject)}}
	result = object.Read(environment, Member{Holder: holder, Body: []byte(
		`{"meta":{"zone":"a"},"spec":{"selector":{"matchExpressions":[{"key":"role","operator":"NotIn","values":["db"]}]}}}`,
	)}, index, edgeLimit)
	assert.Equal(t, []string{"zone=a/w1", "zone=a/w2", "zone=a/w4"}, selected(result), "an expression that no label of a member contradicts selects it, one that has no labels at all included")

	result = object.Read(environment, Member{Holder: holder, Body: []byte(`{"meta":{"zone":"b"},"spec":{"selector":{}}}`)}, index, edgeLimit)
	assert.Equal(t, []string{"zone=b/w5"}, selected(result), "an empty selector object selects every member of its scope")

	for name, body := range map[string]string{
		"no selector":                          `{"meta":{"zone":"a"},"spec":{}}`,
		"an invalid one":                       `{"meta":{"zone":"a"},"spec":{"selector":{"matchExpressions":[{"key":"role","operator":"Equals"}]}}}`,
		"no scope":                             `{"spec":{"selector":{}}}`,
		"a scope that is none of the identity": `{"meta":{"zone":"a"},"spec":{"selector":"role=web"}}`,
	} {
		assert.Empty(t, object.Read(environment, Member{Holder: holder, Body: []byte(body)}, index, edgeLimit).Edges, name)
	}
}

func TestReadDoesNotClaimASelectorItCannotAnswerYet(t *testing.T) {
	index := NewIndex()
	index.Put(Candidate{Type: "widgets", Scope: "zone=a", Name: "w1", Labels: map[string]string{"role": "web"}})
	reader := Reader{Rules: []Rule{selectorRule(resourcev2.MethodLabelSelector)}}
	holder := Holder{Type: "gizmos", Key: "g1"}
	body := []byte(`{"meta":{"zone":"a"},"spec":{"selector":{"role":"web"}}}`)

	result := reader.Read(environment, Member{Holder: holder, Body: body}, index, edgeLimit)
	assert.Empty(t, result.Edges, "the index holds a member and is not known to hold every one: no answer is one to record")
	assert.Equal(t, []string{reader.Rules[0].Origin}, result.Unclaimed)

	assert.Equal(t, []string{reader.Rules[0].Origin}, reader.Read(environment, Member{Holder: holder, Body: body}, nil, edgeLimit).Unclaimed, "and no index answers nothing")

	index.Cover("widgets", Coverage{All: false, Scopes: []string{"zone=a"}})
	assert.Equal(t, []Holder{holder}, index.Drain(), "the holder is marked when the scope it selects in is covered")
	result = reader.Read(environment, Member{Holder: holder, Body: body}, index, edgeLimit)
	assert.Equal(t, []string{"zone=a/w1"}, selected(result))
	assert.Empty(t, result.Unclaimed)
}

func TestReadKeepsTheFirstEdgesByNameAndSaysHowManyItCut(t *testing.T) {
	index := NewIndex()
	for i := range 5 {
		index.Put(Candidate{Type: "widgets", Scope: "zone=a", Name: fmt.Sprintf("w%d", i), Labels: map[string]string{"role": "web"}})
	}
	index.Cover("widgets", Coverage{All: true, Scopes: nil})
	reader := Reader{Rules: []Rule{selectorRule(resourcev2.MethodLabelSelector)}}

	result := reader.Read(environment, Member{Holder: Holder{Type: "gizmos", Key: "g1"}, Body: []byte(`{"meta":{"zone":"a"},"spec":{"selector":{"role":"web"}}}`)}, index, 3)

	assert.Equal(t, []string{"zone=a/w0", "zone=a/w1", "zone=a/w2"}, selected(result))
	assert.Equal(t, 2, result.Cut)
}

// What the reader of a member is not to be shown is left out before the limit counts it: a field that names more resources of a hidden type than a member may hold neither fills the limit
// of the member nor makes the cut that says there were more, and the edges of the other rules are kept whole.
func TestReadLeavesOutWhatTheCallerMayNotBeShownBeforeTheLimitCountsIt(t *testing.T) {
	hidden := inZone(declared(resourcev2.RelUses, "secrets", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, "spec.hidden"))
	shown := inZone(declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, "spec.shown"))
	reader := Reader{Rules: []Rule{NewRule(hidden, []string{"zone"}), NewRule(shown, []string{"zone"})}}
	names := make([]string, edgeLimit+1)
	for i := range names {
		names[i] = fmt.Sprintf("s%03d", i)
	}
	encoded, err := json.Marshal(names)
	require.NoError(t, err)
	body := []byte(`{"meta":{"zone":"a"},"spec":{"hidden":` + string(encoded) + `,"shown":["g1"]}}`)

	every := reader.Read(environment, Member{Body: body}, nil, edgeLimit)
	assert.Positive(t, every.Cut, "left alone, the names of the hidden type fill the limit and are cut")

	var asked []string
	kept := reader.Read(environment, Member{Body: body, Keep: func(typ, scope string) bool {
		asked = append(asked, typ+" "+scope)
		return typ != "secrets"
	}}, nil, edgeLimit)

	assert.Zero(t, kept.Cut, "what is not shown is not counted, so nothing is cut")
	assert.Equal(t, []string{"gizmos/g1"}, []string{kept.Edges[0].Target.Type + "/" + kept.Edges[0].Target.Name})
	assert.Len(t, kept.Edges, 1)
	assert.ElementsMatch(t, []string{"secrets zone=a", "gizmos zone=a"}, asked, "the rule is asked once for its type and its scope, not once for each name")
}

func linksOf(t *testing.T, links ...resourcev2.DerivedLink) []derived.Link {
	t.Helper()
	set, err := derived.NewFactSet(&resourcev2.DerivedFacts{Facts: nil, Parts: nil, Links: links}, nil)
	require.NoError(t, err)
	return set.Links()
}

func linkTo(relation string, direction resourcev2.EdgeDirection, typ, zone, id string) resourcev2.DerivedLink {
	return resourcev2.DerivedLink{
		Relation: relation, Direction: direction, UID: "", Facts: nil,
		Target: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "acme", Authority: "main", Type: typ, Scope: []resourcev2.ScopeEntry{{Dimension: "zone", Value: zone}}, ID: id}, Incarnation: nil},
	}
}

func linkReader(relations ...string) Reader {
	return Reader{Rules: nil, Links: Links{Relations: relations, Targets: map[string]LinkTarget{"gizmos": {Identity: []string{"zone"}}, "parts": {Identity: []string{"zone"}}}}}
}

func TestReadMakesEdgesOfTheLinksAMemberCarriesAsTheyAreStated(t *testing.T) {
	reader := linkReader("member_of", "owns")
	member := Member{Provider: "acme", Links: linksOf(t,
		linkTo(resourcev2.LinkRelationOwns, resourcev2.EdgeIncoming, "gizmos", "a", "g1"),
		linkTo(resourcev2.LinkRelationMemberOf, resourcev2.EdgeIncoming, "parts", "a", "p2"),
		linkTo(resourcev2.LinkRelationMemberOf, resourcev2.EdgeIncoming, "parts", "a", "p1"),
	)}

	result := reader.Read(environment, member, nil, edgeLimit)

	assert.Equal(t, []graphhistory.Edge{
		{Relationship: "member_of", Sense: graphhistory.SenseInverse, Label: "", Target: target("parts", "a", "p1"), Origin: "link:member_of"},
		{Relationship: "member_of", Sense: graphhistory.SenseInverse, Label: "", Target: target("parts", "a", "p2"), Origin: "link:member_of"},
		{Relationship: "owns", Sense: graphhistory.SenseInverse, Label: "", Target: target("gizmos", "a", "g1"), Origin: "link:owns"},
	}, result.Edges, "the carrier holds each link, a group the members it rendered and an owned resource its owner, and each reads against its direction")

	outgoing := linkReader("uses").Read(environment, Member{Provider: "acme", Links: linksOf(t, linkTo("uses", resourcev2.EdgeOutgoing, "gizmos", "a", "g1"))}, nil, edgeLimit)
	require.Len(t, outgoing.Edges, 1)
	assert.Equal(t, graphhistory.SenseForward, outgoing.Edges[0].Sense)

	symmetric := linkReader("same_resource").Read(environment, Member{Provider: "acme", Links: linksOf(t, linkTo("same_resource", resourcev2.EdgeSymmetric, "gizmos", "a", "g1"))}, nil, edgeLimit)
	require.Len(t, symmetric.Edges, 1)
	assert.Equal(t, graphhistory.SenseSymmetric, symmetric.Edges[0].Sense)
}

func TestReadMakesNoEdgeOfALinkThatPointsAtAnythingItDoesNotRecord(t *testing.T) {
	reader := linkReader("owns")
	elsewhere := linkTo("owns", resourcev2.EdgeIncoming, "gizmos", "a", "g1")
	elsewhere.Target.Address.Provider = "other"
	noScope := linkTo("owns", resourcev2.EdgeIncoming, "gizmos", "a", "g1")
	noScope.Target.Address.Scope = nil
	moreScope := linkTo("owns", resourcev2.EdgeIncoming, "gizmos", "a", "g1")
	moreScope.Target.Address.Scope = append(moreScope.Target.Address.Scope, resourcev2.ScopeEntry{Dimension: "account", Value: "acct-1"})

	for name, link := range map[string]resourcev2.DerivedLink{
		"a type that is not recorded":               linkTo("owns", resourcev2.EdgeIncoming, "bolts", "a", "b1"),
		"a relation the type did not declare":       linkTo("uses", resourcev2.EdgeOutgoing, "gizmos", "a", "g1"),
		"a resource of another provider":            elsewhere,
		"a scope that names none of the identity":   noScope,
		"a scope that names more than the identity": moreScope,
	} {
		assert.Empty(t, reader.Read(environment, Member{Provider: "acme", Links: linksOf(t, link)}, nil, edgeLimit).Edges, name)
	}
}

func TestReadRecordsALinkThatRepeatsAnEdgeOfADeclarationOnce(t *testing.T) {
	owner := inZone(declared(resourcev2.RelOwns, "gizmos", resourcev2.EdgeIncoming, resourcev2.MethodFieldPath, "spec.owner"))
	reader := Reader{Rules: []Rule{NewRule(owner, []string{"zone"})}, Links: linkReader("owns").Links}
	member := Member{
		Provider: "acme", Body: []byte(`{"meta":{"zone":"a"},"spec":{"owner":"g1"}}`),
		Links: linksOf(t, linkTo("owns", resourcev2.EdgeIncoming, "gizmos", "a", "g1"), linkTo("owns", resourcev2.EdgeIncoming, "gizmos", "a", "g2")),
	}

	result := reader.Read(environment, member, nil, edgeLimit)

	require.Len(t, result.Edges, 2)
	assert.Equal(t, "label of owns", result.Edges[1].Label, "the edge both make is the declaration's, which sorts by its origin")
	assert.Equal(t, reader.Rules[0].Origin, result.Edges[1].Origin)
	assert.Equal(t, "g2", result.Edges[0].Target.Name, "and a link the declaration does not repeat is its own")
	assert.Equal(t, "link:owns", result.Edges[0].Origin)
}

func TestReadCutsAReleaseThatCarriesMoreLinksThanTheHistoryKeepsAndSaysSo(t *testing.T) {
	reader := linkReader("member_of")
	links := make([]resourcev2.DerivedLink, 0, 300)
	for i := range 300 {
		links = append(links, linkTo(resourcev2.LinkRelationMemberOf, resourcev2.EdgeIncoming, "parts", "a", fmt.Sprintf("p%03d", i)))
	}

	result := reader.Read(environment, Member{Provider: "acme", Links: linksOf(t, links...)}, nil, edgeLimit)

	require.Len(t, result.Edges, edgeLimit)
	assert.Equal(t, 44, result.Cut)
	assert.Equal(t, "p000", result.Edges[0].Target.Name, "the first by the order of the names are kept")
	assert.Equal(t, "p255", result.Edges[edgeLimit-1].Target.Name)
	for i := range result.Edges {
		require.NoError(t, result.Edges[i].Validate())
	}
}

func TestReadSaysNothingOfAMemberWithNoBodyButItsLinks(t *testing.T) {
	owner := inZone(declared(resourcev2.RelOwns, "gizmos", resourcev2.EdgeIncoming, resourcev2.MethodFieldPath, "spec.owner"))
	reader := Reader{Rules: []Rule{NewRule(owner, []string{"zone"})}, Links: linkReader("owns").Links}

	result := reader.Read(environment, Member{Provider: "acme", Links: linksOf(t, linkTo("owns", resourcev2.EdgeIncoming, "gizmos", "a", "g1"))}, nil, edgeLimit)

	require.Len(t, result.Edges, 1)
	assert.Equal(t, "link:owns", result.Edges[0].Origin)
	assert.Equal(t, []string{"link:owns", reader.Rules[0].Origin}, reader.Origins(), "the origins of a type are those of its declarations and of its relations of links, sorted")
}
