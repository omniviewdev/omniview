package graphextract

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// An edge holds the facts of the link it came from that its type records, as the attributes the history keeps of an edge: the same facts are the same bytes, so that an edge whose
// facts did not change is no change.

// withFacts gives a link the facts it carries.
func withFacts(link resourcev2.DerivedLink, facts map[string]resourcev2.FactValue) resourcev2.DerivedLink {
	link.Facts = facts
	return link
}

// factReader reads the links of a type that declares the relation uses and records the facts it names.
func factReader(facts ...string) Reader {
	reader := linkReader("uses")
	reader.Links.Facts = facts
	return reader
}

func usesGizmo(id string, facts map[string]resourcev2.FactValue) resourcev2.DerivedLink {
	return withFacts(linkTo("uses", resourcev2.EdgeOutgoing, "gizmos", "a", id), facts)
}

func TestReadGivesTheEdgeOfALinkTheFactsItsTypeRecordsInTheOrderOfTheirNamesAndNoOther(t *testing.T) {
	reader := factReader("mountPath", "readOnly", "subPath")
	member := Member{Provider: "acme", Links: linksOf(t,
		usesGizmo("g1", map[string]resourcev2.FactValue{
			"readOnly": resourcev2.BoolFact(true), "mountPath": resourcev2.StringFact("/etc/a"), "weight": resourcev2.NumberFact(3), "icon": resourcev2.StringFact("x"),
		}),
		usesGizmo("g2", map[string]resourcev2.FactValue{"weight": resourcev2.NumberFact(3)}),
		usesGizmo("g3", nil),
		usesGizmo("g4", map[string]resourcev2.FactValue{"subPath": resourcev2.StringFact(`a"b`), "mountPath": resourcev2.StringFact("/é")}),
	)}

	result := reader.Read(environment, member, nil, edgeLimit)

	require.Len(t, result.Edges, 4)
	attributes := make(map[string]string, len(result.Edges))
	for i := range result.Edges {
		require.NoError(t, result.Edges[i].Validate(), "an edge the extractor makes is one the history holds")
		attributes[result.Edges[i].Target.Name] = string(result.Edges[i].Attributes)
	}
	assert.Equal(t, map[string]string{
		"g1": `{"mountPath":"/etc/a","readOnly":true}`,
		"g2": "",
		"g3": "",
		"g4": `{"mountPath":"/é","subPath":"a\"b"}`,
	}, attributes, "the facts the type records, in the order of their names; a fact it does not record, and a link with none of them, add nothing")
	assert.Zero(t, result.FactsCut)
}

func TestReadReadsNoFactOfALinkWhenItsTypeRecordsNone(t *testing.T) {
	result := factReader().Read(environment, Member{Provider: "acme", Links: linksOf(t,
		usesGizmo("g1", map[string]resourcev2.FactValue{"mountPath": resourcev2.StringFact("/etc/a")}),
	)}, nil, edgeLimit)

	require.Len(t, result.Edges, 1)
	assert.Empty(t, result.Edges[0].Attributes, "a type that records no fact of its links, as a sensitive type, has edges that hold none")
}

func TestReadCutsTheFactsOfAnEdgeAtTheBoundsOfItsAttributesAndSaysSo(t *testing.T) {
	names := make([]string, 0, graphhistory.MaxEdgeAttributeFacts+2)
	facts := make(map[string]resourcev2.FactValue, graphhistory.MaxEdgeAttributeFacts+2)
	for i := range graphhistory.MaxEdgeAttributeFacts + 2 {
		name := fmt.Sprintf("f%02d", i)
		names = append(names, name)
		facts[name] = resourcev2.NumberFact(float64(i))
	}
	result := factReader(names...).Read(environment, Member{Provider: "acme", Links: linksOf(t, usesGizmo("g1", facts))}, nil, edgeLimit)

	require.Len(t, result.Edges, 1)
	require.NoError(t, result.Edges[0].Validate())
	assert.JSONEq(t, `{"f00":0,"f01":1,"f02":2,"f03":3,"f04":4,"f05":5,"f06":6,"f07":7}`, string(result.Edges[0].Attributes), "the first eight by the order of their names are kept")
	assert.Equal(t, 2, result.FactsCut, "and the two it left out are counted")

	// The bytes of the attributes are bounded as well: a fact that does not fit is left out, and one after it that does is kept.
	big := func(length int) resourcev2.FactValue { return resourcev2.StringFact(strings.Repeat("x", length)) }
	const room = graphhistory.MaxEdgeAttributesBytes
	sized := factReader("a", "b", "c", "d").Read(environment, Member{Provider: "acme", Links: linksOf(t, usesGizmo("g1", map[string]resourcev2.FactValue{
		"a": big(room / 2), "b": big(room / 2), "c": big(1), "d": big(room),
	}))}, nil, edgeLimit)

	require.Len(t, sized.Edges, 1)
	require.NoError(t, sized.Edges[0].Validate())
	assert.LessOrEqual(t, len(sized.Edges[0].Attributes), room)
	assert.JSONEq(t, `{"a":"`+strings.Repeat("x", room/2)+`","c":"x"}`, string(sized.Edges[0].Attributes), "a fact that would take the attributes past the bound is left out and a smaller one after it is kept")
	assert.Equal(t, 2, sized.FactsCut)
}

func TestReadCutsOnlyTheLinkFactsThatExceedTheCollectionBound(t *testing.T) {
	for _, size := range []int{graphhistory.MaxEdgeFactItems, graphhistory.MaxEdgeFactItems + 1} {
		entries := make(map[string]string, size)
		for i := range size {
			entries[fmt.Sprintf("k%d", i)] = ""
		}
		member := Member{Provider: "acme", Links: linksOf(t, usesGizmo("g1", map[string]resourcev2.FactValue{
			"aGood": resourcev2.StringFact("ok"),
			"list":  resourcev2.StringsFact(make([]string, size)),
			"map":   resourcev2.StringMapFact(entries),
			"zGood": resourcev2.BoolFact(true),
		}))}
		result := factReader("aGood", "list", "map", "zGood").Read(environment, member, nil, edgeLimit)
		require.Len(t, result.Edges, 1)
		require.NoError(t, result.Edges[0].Validate())
		held := string(result.Edges[0].Attributes)
		if size == graphhistory.MaxEdgeFactItems {
			assert.Zero(t, result.FactsCut)
			assert.Contains(t, held, `"list":[`)
			assert.Contains(t, held, `"map":{`)
		} else {
			assert.Equal(t, 2, result.FactsCut)
			assert.JSONEq(t, `{"aGood":"ok","zGood":true}`, held)
		}
	}
}

func TestReadWithholdsUnsafeTextsInEveryLinkFactShape(t *testing.T) {
	const private = "Bearer private-value"
	member := Member{Provider: "acme", Links: linksOf(t, usesGizmo("g1", map[string]resourcev2.FactValue{
		"label":    resourcev2.StringFact(private),
		"list":     resourcev2.StringsFact([]string{"a", private}),
		"mapField": resourcev2.StringMapFact(map[string]string{"password": ""}),
		"mapKey":   resourcev2.StringMapFact(map[string]string{private: "visible"}),
		"mapValue": resourcev2.StringMapFact(map[string]string{"key": private}),
		"token":    resourcev2.StringFact("opaque"),
		"plain":    resourcev2.StringMapFact(map[string]string{"name": "visible"}),
	}))}
	result := factReader("label", "list", "mapField", "mapKey", "mapValue", "plain", "token").Read(environment, member, nil, edgeLimit)
	require.Len(t, result.Edges, 1)
	assert.JSONEq(t, `{"plain":{"name":"visible"}}`, string(result.Edges[0].Attributes))
	assert.Equal(t, 6, result.FactsCut)
}

func TestReadAnInvalidProjectionDropsTheAttributesAndKeepsTheRelationship(t *testing.T) {
	// The extractor's plan normally guarantees distinct names. A broken plan
	// must not cause a refused frame and a loop of failed listings.
	member := Member{Provider: "acme", Links: linksOf(t, usesGizmo("g1", map[string]resourcev2.FactValue{"path": resourcev2.StringFact("/a")}))}
	result := factReader("path", "path").Read(environment, member, nil, edgeLimit)
	require.Len(t, result.Edges, 1)
	require.NoError(t, result.Edges[0].Validate())
	assert.Empty(t, result.Edges[0].Attributes)
	assert.Equal(t, 2, result.FactsCut)
}

func TestReadMakesTwoEdgesOfTwoLinksThatDifferInTheirFactsAloneAndOneOfTwoThatAreTheSame(t *testing.T) {
	mount := func(path string) map[string]resourcev2.FactValue {
		return map[string]resourcev2.FactValue{"mountPath": resourcev2.StringFact(path)}
	}
	member := Member{Provider: "acme", Links: linksOf(t,
		usesGizmo("g1", mount("/etc/b")), usesGizmo("g1", mount("/etc/a")), usesGizmo("g1", mount("/etc/b")), usesGizmo("g2", mount("/etc/a")),
	)}

	result := factReader("mountPath").Read(environment, member, nil, edgeLimit)

	var edges []string
	for i := range result.Edges {
		edges = append(edges, result.Edges[i].Target.Name+" "+string(result.Edges[i].Attributes))
	}
	assert.Equal(t, []string{`g1 {"mountPath":"/etc/a"}`, `g1 {"mountPath":"/etc/b"}`, `g2 {"mountPath":"/etc/a"}`}, edges,
		"the links to one resource that carry other facts are two edges, in the order of their facts, and two that carry the same are one")
}

// BenchmarkReadLinkFacts reads a member that carries four links, each with four facts of which three are recorded, as a type that records no fact of its links reads it and as a type that records three: what the
// facts of links add to what the ingest spends on the edges of a member that has links.
func BenchmarkReadLinkFacts(b *testing.B) {
	links := make([]resourcev2.DerivedLink, 0, 4)
	for i := range 4 {
		links = append(links, usesGizmo(fmt.Sprintf("g%d", i), map[string]resourcev2.FactValue{
			"mountPath": resourcev2.StringFact("/etc/config"), "readOnly": resourcev2.BoolFact(true), "subPath": resourcev2.StringFact("key"), "weight": resourcev2.NumberFact(3),
		}))
	}
	set, err := derived.NewFactSet(&resourcev2.DerivedFacts{Facts: nil, Parts: nil, Links: links}, nil)
	require.NoError(b, err)
	member := Member{Provider: "acme", Links: set.Links()}
	for _, leaf := range []struct {
		name  string
		facts []string
	}{{"without", nil}, {"with", []string{"mountPath", "readOnly", "subPath"}}} {
		reader := factReader(leaf.facts...)
		b.Run(leaf.name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				if len(reader.Read(environment, member, nil, edgeLimit).Edges) != len(links) {
					b.Fatal("a link of the member made no edge")
				}
			}
		})
	}
}

func TestARepeatedNameInADeclarationDoesNotLeaveABareCopyOfTheAttributedEdge(t *testing.T) {
	uses := inZone(declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, "spec.uses"))
	reader := Reader{Rules: []Rule{NewRule(uses, []string{"zone"})}, Links: factReader("mountPath").Links}
	link := usesGizmo("g1", map[string]resourcev2.FactValue{"mountPath": resourcev2.StringFact("/etc/a")})
	result := reader.Read(environment, Member{
		Provider: "acme", Body: []byte(`{"meta":{"zone":"a"},"spec":{"uses":["g1","g2","g1"]}}`), Links: linksOf(t, link),
	}, nil, edgeLimit)
	require.Len(t, result.Edges, 2)
	require.Equal(t, "g1", result.Edges[0].Target.Name)
	require.JSONEq(t, `{"mountPath":"/etc/a"}`, string(result.Edges[0].Attributes))
	require.Equal(t, "g2", result.Edges[1].Target.Name)
	require.Empty(t, result.Edges[1].Attributes)
}

func TestOverlappingDeclarationsShareOneEdgeBeforeEnrichmentAndTheLimit(t *testing.T) {
	rule := func(path string) Rule {
		return NewRule(inZone(declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, path)), []string{"zone"})
	}
	first, second := rule("spec.primary"), rule("spec.others")
	reader := Reader{Rules: []Rule{first, second}, Links: factReader("mountPath").Links}
	member := Member{Provider: "acme", Body: []byte(`{"meta":{"zone":"a"},"spec":{"primary":"g1","others":["g2","g1"]}}`)}
	bare := reader.Read(environment, member, nil, 2)
	require.Zero(t, bare.Cut)
	require.ElementsMatch(t, []string{"zone=a/g1", "zone=a/g2"}, selected(bare))

	member.Links = linksOf(t, usesGizmo("g1", map[string]resourcev2.FactValue{"mountPath": resourcev2.StringFact("/etc/a")}))
	enriched := reader.Read(environment, member, nil, 2)
	require.Zero(t, enriched.Cut)
	require.Len(t, enriched.Edges, 2)
	for _, edge := range enriched.Edges {
		if edge.Target.Name == "g1" {
			assert.Equal(t, min(first.Origin, second.Origin), edge.Origin)
			assert.JSONEq(t, `{"mountPath":"/etc/a"}`, string(edge.Attributes))
		} else {
			assert.Equal(t, "g2", edge.Target.Name)
			assert.Empty(t, edge.Attributes)
		}
	}
	slices.Reverse(reader.Rules)
	assert.Equal(t, enriched, reader.Read(environment, member, nil, edgeLimit))

	// A label is part of the edge, even when the field path is the same.
	other := first.Descriptor
	other.Label = "another use"
	reader.Rules = append(reader.Rules, NewRule(other, first.Identity))
	distinct := reader.Read(environment, member, nil, edgeLimit)
	require.Len(t, distinct.Edges, 3)
	var labels []string
	for _, edge := range distinct.Edges {
		if edge.Target.Name == "g1" {
			labels = append(labels, edge.Label)
		}
	}
	assert.ElementsMatch(t, []string{first.Label, other.Label}, labels)
}

func TestReadGivesTheFactsOfALinkToTheEdgeOfADeclarationItRepeats(t *testing.T) {
	uses := inZone(declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, "spec.uses"))
	reader := Reader{Rules: []Rule{NewRule(uses, []string{"zone"})}, Links: factReader("mountPath").Links}
	mount := func(path string) map[string]resourcev2.FactValue {
		return map[string]resourcev2.FactValue{"mountPath": resourcev2.StringFact(path)}
	}
	read := func(links ...resourcev2.DerivedLink) []string {
		result := reader.Read(environment, Member{
			Provider: "acme", Body: []byte(`{"meta":{"zone":"a"},"spec":{"uses":"g1"}}`), Links: linksOf(t, links...),
		}, nil, edgeLimit)
		var edges []string
		for i := range result.Edges {
			require.NoError(t, result.Edges[i].Validate())
			edges = append(edges, result.Edges[i].Target.Name+" "+string(result.Edges[i].Attributes))
		}
		slices.Sort(edges)
		return edges
	}

	assert.Equal(t, []string{`g1 {"mountPath":"/etc/a"}`}, read(usesGizmo("g1", mount("/etc/a"))), "the edge that a declaration and a link make is one, and it holds the facts of the link")
	assert.Equal(t, []string{"g1 "}, read(usesGizmo("g1", nil)), "a link that carries none leaves it as the declaration made it")
	assert.Equal(t, []string{`g1 {"mountPath":"/etc/a"}`, `g1 {"mountPath":"/etc/b"}`}, read(usesGizmo("g1", mount("/etc/a")), usesGizmo("g1", mount("/etc/b"))),
		"a second link that carries other facts is an edge of its own: the declaration's edge holds the facts of the first")
}
