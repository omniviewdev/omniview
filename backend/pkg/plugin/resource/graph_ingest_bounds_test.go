package resource

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A frame that breaks a bound of the history is refused whole by an implementation, and the ingest answers a refusal by
// listing the type again, which sends the same frame. So nothing the ingest sends may break a bound, whatever a plugin
// declares and a source holds: the tests give the projection the largest inputs the bounds allow and inputs past them, and
// hold every frame to the seam's own checks.

// boundsType is a type whose declaration has a label far past its bound and reads the scope of its target from the body.
func boundsType(t *testing.T) ingestType {
	t.Helper()
	pods := ingestTestType("pods", "namespace")
	pods.Facts = []resourcev2.FactField{
		{Name: "phase", Kind: resourcev2.FactKindString, Description: ""}, {Name: "note", Kind: resourcev2.FactKindString, Description: ""},
		{Name: "tags", Kind: resourcev2.FactKindStrings, Description: ""}, {Name: "ratio", Kind: resourcev2.FactKindNumber, Description: ""},
		{Name: "ready", Kind: resourcev2.FactKindBool, Description: ""}, {Name: "owner", Kind: resourcev2.FactKindStringMap, Description: ""},
	}
	declaration := ingestDeclared(resourcev2.RelUses, "configmaps", resourcev2.EdgeOutgoing, ingestFieldPath("spec.configs"))
	declaration.Label = strings.Repeat("l", 4*graphhistory.MaxEdgeLabelBytes)
	declaration.ScopeExtractors = []resourcev2.ScopeExtractor{{Dimension: "namespace", FieldPath: "metadata.namespace"}}
	plan := planIngest(resourcev2.Catalog{Revision: "r1", Types: []resourcev2.ResourceType{pods, ingestTestType("configmaps", "namespace")}},
		map[string][]resourcev2.RelationshipDescriptor{"pods": {declaration}}, maxGraphIngestTypes)
	for _, recorded := range plan.types {
		if recorded.typ == "pods" {
			return recorded
		}
	}
	require.Fail(t, "the pods are not recorded")
	return ingestType{}
}

// boundsProfile is one member of the type: what its address, its metadata, its facts and its body hold.
type boundsProfile struct {
	name        string
	namespace   string
	incarnation *string
	revision    *string
	labels      map[string]string
	facts       map[string]resourcev2.FactValue
	body        string
}

func (p boundsProfile) member(t *testing.T) sourceMember {
	t.Helper()
	set, err := derived.NewFactSet(&resourcev2.DerivedFacts{Facts: p.facts, Parts: nil, Links: nil}, nil)
	require.NoError(t, err)
	address := resourcev2.ResourceAddress{Provider: "p1", Authority: "a", Type: "pods", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: p.namespace}}, ID: p.name}
	return sourceMember{
		header:   &sourceMemberHeader{reference: resourcev2.ResourceReference{Address: address, Incarnation: p.incarnation}, sourceRevision: p.revision},
		metadata: &resourcev2.ResourceMetadata{Labels: p.labels},
		facts:    set,
	}
}

// longestScope is the namespace whose scope key is exactly as long as a name may be.
func longestScope() string {
	return strings.Repeat("n", graphhistory.MaxNameBytes-len("namespace="))
}

func TestIngestProjectionStaysWithinTheBoundsOfTheHistoryWhateverItIsGiven(t *testing.T) {
	typ := boundsType(t)
	exact := strings.Repeat("x", graphhistory.MaxNameBytes)
	over := strings.Repeat("x", graphhistory.MaxNameBytes+1)
	manyLabels := func(valueBytes int) map[string]string {
		labels := make(map[string]string, 2*graphhistory.MaxLabels)
		for i := range 2 * graphhistory.MaxLabels {
			labels[fmt.Sprintf("label-%04d-%s", i, strings.Repeat("k", graphhistory.MaxNameBytes-len("label-0000-")))] = strings.Repeat("v", valueBytes)
		}
		return labels
	}
	allFacts := func(note string, tags []string, ratio float64) map[string]resourcev2.FactValue {
		return map[string]resourcev2.FactValue{
			"phase": resourcev2.StringFact("Running"), "note": resourcev2.StringFact(note), "tags": resourcev2.StringsFact(tags),
			"ratio": {Number: &ratio}, "ready": {Bool: new(true)}, "owner": resourcev2.StringMapFact(map[string]string{"name": "web"}),
		}
	}
	body := func(namespace string, targets ...string) string {
		quoted := make([]string, len(targets))
		for i, target := range targets {
			quoted[i] = `"` + target + `"`
		}
		return `{"metadata":{"namespace":"` + namespace + `"},"spec":{"configs":[` + strings.Join(quoted, ",") + `]}}`
	}
	manyTargets := make([]string, 0, 4*maxGraphIngestEdges)
	for i := range 4 * maxGraphIngestEdges {
		manyTargets = append(manyTargets, fmt.Sprintf("config-%04d-%s", i, exact[:graphhistory.MaxNameBytes-len("config-0000-")]))
	}

	for name, profile := range map[string]boundsProfile{
		"every text at the bound of a name": {
			name: exact, namespace: longestScope(), incarnation: &exact, revision: &exact, labels: manyLabels(graphhistory.MaxNameBytes),
			facts: allFacts(strings.Repeat("n", maxGraphIngestFactBytes-2), []string{"a", "b"}, 0.5), body: body(longestScope(), exact, "config-b"),
		},
		"evidence past the bound is dropped": {
			name: "web-0", namespace: "shop", incarnation: &over, revision: &over, labels: nil, facts: nil, body: body("shop", "config-a"),
		},
		"labels at the longest value the SDK records": {
			name: "web-0", namespace: "shop", labels: manyLabels(resourcev2.MaxHistoryLabelValueBytes), facts: nil, body: body("shop"),
		},
		"labels past every bound": {
			name: "web-0", namespace: "shop", labels: manyLabels(graphhistory.MaxNameBytes + 1), facts: nil, body: body("shop"),
		},
		"labels with keys and values the history cannot hold": {
			name: "web-0", namespace: "shop", facts: nil, body: body("shop"),
			labels: map[string]string{"": "v", "k\x00": "v", "ok": "v\x00", over: "v", "fine": over, "bad": string([]byte{0xff}), "good": "yes"},
		},
		"facts that do not fit": {
			name: "web-0", namespace: "shop", labels: nil, body: body("shop"),
			facts: allFacts(strings.Repeat("n", maxGraphIngestFactBytes), manyTargets, math.NaN()),
		},
		"more targets than an edge list holds": {
			name: "web-0", namespace: "shop", labels: nil, facts: nil, body: body("shop", manyTargets...),
		},
		"targets past the bound of a name": {
			name: "web-0", namespace: "shop", labels: nil, facts: nil, body: body("shop", over, exact, "config-ok"),
		},
		"a target scope past the bound of a name": {
			name: "web-0", namespace: "shop", labels: nil, facts: nil, body: body(longestScope()+"n", "config-a"),
		},
		"a body that names no field": {
			name: "web-0", namespace: "shop", labels: nil, facts: nil, body: `{}`,
		},
	} {
		member := profile.member(t)
		upsert, held, changing, ok := typ.upsertOf(member)
		require.True(t, ok, name)
		typ.attach(&upsert, "env-1", []byte(profile.body), typ.origins())

		require.NoError(t, upsert.Validate(), name)
		assert.Equal(t, profile.name, held.name, name)
		assert.LessOrEqual(t, len(upsert.Labels)+len(upsert.WithheldLabels), graphhistory.MaxLabels, name)
		assert.LessOrEqual(t, len(changing), maxGraphIngestAttributeBytes, name)
		assert.LessOrEqual(t, len(held.latest), maxGraphIngestAttributeBytes, "what the source remembers of the facts kept as last known is within the bound of all the attributes: "+name)
		assert.LessOrEqual(t, len(upsert.Attributes), maxGraphIngestAttributeBytes, name)
		assert.LessOrEqual(t, len(upsert.Edges), maxGraphIngestEdges, name)
		for _, edge := range upsert.Edges {
			assert.LessOrEqual(t, len(edge.Label), graphhistory.MaxEdgeLabelBytes, name)
		}
	}
}

func TestIngestLeavesOutAMemberItCannotNameAndKeepsTheRest(t *testing.T) {
	typ := boundsType(t)
	over := strings.Repeat("x", graphhistory.MaxNameBytes+1)
	for name, profile := range map[string]boundsProfile{
		"a name past the bound":  {name: over, namespace: "shop"},
		"no name":                {name: "", namespace: "shop"},
		"a name with a NUL":      {name: "web\x00", namespace: "shop"},
		"a scope past the bound": {name: "web-0", namespace: longestScope() + "n"},
	} {
		_, _, _, ok := typ.upsertOf(profile.member(t))
		assert.False(t, ok, name)
	}
	_, _, _, ok := typ.upsertOf(boundsProfile{name: strings.Repeat("x", graphhistory.MaxNameBytes), namespace: longestScope()}.member(t))
	assert.True(t, ok, "a name and a scope at the bound are held")
}

func TestIngestEdgeLabelsAreCutAtACharacterNeverPastTheirBoundAndHoldNoControlCharacter(t *testing.T) {
	euro := "\u20ac" // three bytes
	for name, test := range map[string]struct{ label, want string }{
		"a short label is kept":           {"owned by", "owned by"},
		"the longest label is kept":       {strings.Repeat("l", graphhistory.MaxEdgeLabelBytes), strings.Repeat("l", graphhistory.MaxEdgeLabelBytes)},
		"one byte more is cut":            {strings.Repeat("l", graphhistory.MaxEdgeLabelBytes+1), strings.Repeat("l", graphhistory.MaxEdgeLabelBytes)},
		"a label of 4 bounds":             {strings.Repeat("l", 4*graphhistory.MaxEdgeLabelBytes), strings.Repeat("l", graphhistory.MaxEdgeLabelBytes)},
		"a cut inside a character":        {strings.Repeat(euro, 86), strings.Repeat(euro, 85)},
		"a label of whole characters":     {strings.Repeat("\u00e9", graphhistory.MaxEdgeLabelBytes/2), strings.Repeat("\u00e9", graphhistory.MaxEdgeLabelBytes/2)},
		"a label that is not UTF-8":       {"a" + string([]byte{0xff}), ""},
		"a label with a NUL":              {"a\x00b", ""},
		"a label with a tab":              {"a\tb", ""},
		"a label with U+0001":             {"a\x01b", ""},
		"a label with an escape":          {"\x1b[0m", ""},
		"a label with DEL":                {"a\x7fb", ""},
		"a label past the bound of names": {strings.Repeat("l", graphhistory.MaxNameBytes+1), strings.Repeat("l", graphhistory.MaxEdgeLabelBytes)},
	} {
		got := edgeLabel(test.label)
		assert.Equal(t, test.want, got, name)
		assert.True(t, utf8.ValidString(got), name)
		assert.LessOrEqual(t, len(got), graphhistory.MaxEdgeLabelBytes, name)
	}
}

func TestIngestFingerprintsAreSpecsTheHistoryResolves(t *testing.T) {
	strong := func(scheme, id string, exclusive bool) resourcev2.EnvironmentIdentity {
		return resourcev2.EnvironmentIdentity{Scheme: scheme, ID: id, Strength: resourcev2.EnvironmentStrong, Exclusive: exclusive}
	}
	weak := func(scheme, id string) resourcev2.EnvironmentIdentity {
		return resourcev2.EnvironmentIdentity{Scheme: scheme, ID: id, Strength: resourcev2.EnvironmentWeak, Exclusive: false}
	}
	many := make([]resourcev2.EnvironmentIdentity, 0, 40)
	for i := range 40 {
		many = append(many, weak(fmt.Sprintf("w%02d", i), "v"))
	}
	many = append(many, strong("uid", "u-1", false))

	for name, test := range map[string]struct {
		identities []resourcev2.EnvironmentIdentity
		want       []graphhistory.Fingerprint
	}{
		"each scheme and value once, strong when any says so": {
			identities: []resourcev2.EnvironmentIdentity{weak("uid", "u-1"), strong("uid", "u-1", true), strong("uid", "u-1", false), strong("ca", "c-1", false)},
			want: []graphhistory.Fingerprint{
				{Scheme: "p1:ca", Value: "c-1", Strong: true, Exclusive: false}, {Scheme: "p1:uid", Value: "u-1", Strong: true, Exclusive: true},
			},
		},
		"a weak value that an exclusive one rules out is left out": {
			identities: []resourcev2.EnvironmentIdentity{weak("uid", "u-2"), strong("uid", "u-1", true), weak("ctx", "dev")},
			want: []graphhistory.Fingerprint{
				{Scheme: "p1:uid", Value: "u-1", Strong: true, Exclusive: true}, {Scheme: "p1:ctx", Value: "dev", Strong: false, Exclusive: false},
			},
		},
		"text the history cannot hold is left out": {
			identities: []resourcev2.EnvironmentIdentity{strong("uid", "u-1", false), strong("bad", strings.Repeat("v", graphhistory.MaxNameBytes+1), false), strong("nul", "a\x00", false), strong("", "v", false), weak("w", "")},
			want:       []graphhistory.Fingerprint{{Scheme: "p1:uid", Value: "u-1", Strong: true, Exclusive: false}},
		},
	} {
		got := ingestFingerprints("p1", test.identities)
		assert.Equal(t, test.want, got, name)
		require.NoError(t, graphhistory.EnvironmentSpec{Fingerprints: got, DisplayName: "dev"}.Validate(), name)
	}

	capped := ingestFingerprints("p1", many)
	assert.Len(t, capped, graphhistory.MaxFingerprints, "no more than the history holds")
	assert.True(t, capped[0].Strong, "and the strong ones are kept first")
	require.NoError(t, graphhistory.EnvironmentSpec{Fingerprints: capped}.Validate())
	assert.True(t, ingestStrong(many))
	assert.False(t, ingestStrong([]resourcev2.EnvironmentIdentity{weak("w", "v"), strong("", "v", false), strong("s", "", false)}), "no strong fingerprint the history can hold")
}

func TestIngestPlanLeavesOutATypeOrScopeTheHistoryCannotName(t *testing.T) {
	longToken := ingestTestType(strings.Repeat("t", graphhistory.MaxNameBytes+1))
	badToken := ingestTestType("pods\x00")
	unnamed := ingestTestType("nodes")
	unnamed.Environment = []resourcev2.EnvironmentIdentity{{Scheme: "cluster", ID: strings.Repeat("u", graphhistory.MaxNameBytes+1), Strength: resourcev2.EnvironmentStrong, Exclusive: false}}
	for name, descriptor := range map[string]resourcev2.ResourceType{"a token past the bound": longToken, "a token with a NUL": badToken} {
		_, state := ingestTypeOf(descriptor)
		assert.Equal(t, GraphHistoryTypeUnsupportedScope, state, name)
	}
	_, state := ingestTypeOf(unnamed)
	assert.Equal(t, GraphHistoryTypeNoEnvironment, state, "an environment with no strong fingerprint the history can hold")

	descriptor := ingestTestType("pods", "namespace")
	selected := []string{strings.Repeat("n", graphhistory.MaxNameBytes)}
	_, ok := ingestScopesOf(descriptor, resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &selected}})
	assert.False(t, ok, "a scope key past the bound of a name cannot be a population")
	fits := []string{longestScope()}
	scopes, ok := ingestScopesOf(descriptor, resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &fits}})
	require.True(t, ok)
	assert.Equal(t, []string{"namespace=" + longestScope()}, scopes.keys, "a scope key at the bound is held")
}

func TestIngestOriginsAreBoundedAndEachUpsertHasItsOwnList(t *testing.T) {
	typ := boundsType(t)
	retired := make([]string, 0, 3*maxGraphIngestOrigins)
	for i := range 3 * maxGraphIngestOrigins {
		retired = append(retired, fmt.Sprintf("uses:dropped-%04d", i))
	}
	conn := &ingestConnection{ctx: context.Background()}
	source := newIngestSource(conn, typ, "env-1", "r1", retired)
	defer source.cancel()

	assert.LessOrEqual(t, len(source.claimed), maxGraphIngestOrigins, "the origins of the declarations and of the ones dropped are bounded")
	for _, origin := range typ.origins() {
		assert.Contains(t, source.claimed, origin, "the declarations of the type are always claimed")
	}
	assert.LessOrEqual(t, len(ingestRetired(retired, source, typ, true)), maxGraphIngestOrigins, "and so is what a connection remembers of the dropped")

	first := graphhistory.Upsert{Name: "a"}
	second := graphhistory.Upsert{Name: "b"}
	typ.attach(&first, "env-1", []byte(`{}`), source.claimed)
	typ.attach(&second, "env-1", []byte(`{}`), source.claimed)
	require.NotEmpty(t, first.EdgeOrigins)
	first.EdgeOrigins[0] = "changed in place by a sink"
	assert.NotEqual(t, first.EdgeOrigins[0], second.EdgeOrigins[0], "a sink may repair the list it is given in place, so no two upserts share one")
	assert.NotEqual(t, first.EdgeOrigins[0], source.claimed[0], "nor does the source keep the one it sent")
}

func TestIngestSendsTheHistoryOnlyWhatItHoldsAndGoesOnWithTheRest(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	declaration := ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))
	declaration.Label = strings.Repeat("l", 4*graphhistory.MaxEdgeLabelBytes)
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{"pods": {declaration}})
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	tooLong := strings.Repeat("x", graphhistory.MaxNameBytes+1)
	labels := make(map[string]string, 2*graphhistory.MaxLabels)
	for i := range 2 * graphhistory.MaxLabels {
		labels[fmt.Sprintf("label-%04d", i)] = "v"
	}

	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted,
		ingestObservation(pods, "pod-1", tooLong, ingestNodeName("node-1"), labels),
		ingestObservation(pods, tooLong, "uid-2", ingestNodeName("node-1"), nil),
		ingestObservation(pods, "pod-3", "uid-3", ingestNodeName("node-1"), nil))
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})

	part := rig.sink.of("part", "pods")
	require.Len(t, part, 1)
	sent := make(map[string]graphhistory.Upsert, len(part[0].upserts))
	for _, upsert := range part[0].upserts {
		sent[upsert.Name] = upsert
	}
	require.Len(t, sent, 2, "the resource whose name the history cannot hold is left out, and the others are sent")
	assert.Contains(t, sent, "pod-3")
	pod := sent["pod-1"]
	assert.Len(t, pod.Labels, graphhistory.MaxLabels, "the labels past what the history keeps are not sent")
	assert.Empty(t, pod.Incarnation, "an incarnation the history cannot hold is not sent")
	require.Len(t, pod.Edges, 1)
	assert.Len(t, pod.Edges[0].Label, graphhistory.MaxEdgeLabelBytes, "the label of an edge is cut to its bound")
	assert.Empty(t, rig.sink.violations(), "and nothing that was sent breaks a bound of the history")
	assert.True(t, rig.sink.of("end", "pods")[0].complete, "the listing was not interrupted by what it left out")
}
