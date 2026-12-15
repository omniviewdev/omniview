package graphextract

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Invented types: gizmos select widgets, and parts belong to gizmos. The names say what the extractor has to do, not what a real
// plugin calls its resources.

func declared(relationship resourcev2.RelationshipType, target string, direction resourcev2.EdgeDirection, method resourcev2.ExtractorMethod, path string) resourcev2.RelationshipDescriptor {
	return resourcev2.RelationshipDescriptor{
		Type: relationship, TargetType: target, Label: "label of " + string(relationship), InverseLabel: "", Cardinality: "", Direction: direction,
		Extractor: &resourcev2.RelationshipExtractor{Method: method, FieldPath: path, LabelSelector: nil}, TargetScope: nil, ScopeExtractors: nil,
	}
}

func TestReadNamesTheTargetsOfAFieldPath(t *testing.T) {
	tests := map[string]struct {
		body    string
		path    string
		names   []string
		notText int
		absent  bool
	}{
		"a text":             {`{"owner":"g1"}`, "owner", []string{"g1"}, 0, false},
		"an array of texts":  {`{"owners":["g1","","g2"]}`, "owners", []string{"g1", "g2"}, 0, false},
		"nested arrays":      {`{"rules":[{"paths":[{"to":"a"},{"to":"b"}]},{"paths":[{"to":"c"}]}]}`, "rules.#.paths.#.to|@flatten", []string{"a", "b", "c"}, 0, false},
		"a key with a dot":   {`{"labels":{"acme.test/owner":"g1"}}`, `labels.acme\.test/owner`, []string{"g1"}, 0, false},
		"no field":           {`{}`, "owner", nil, 0, true},
		"an empty text":      {`{"owner":""}`, "owner", nil, 0, true},
		"an empty array":     {`{"owners":[]}`, "owners", nil, 0, true},
		"a number":           {`{"owner":7}`, "owner", nil, 1, false},
		"an object":          {`{"owner":{"name":"g1"}}`, "owner", nil, 1, false},
		"values of any kind": {`{"owners":["g1",2,{"k":1},null]}`, "owners", []string{"g1"}, 3, false},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			reading := Read(declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, test.path), []byte(test.body))

			assert.Equal(t, test.names, reading.Names)
			assert.Equal(t, test.notText, reading.NotText)
			assert.Equal(t, test.absent, reading.Absent)
			assert.False(t, reading.Selecting)
		})
	}
}

func TestReadSelectsByALabelMap(t *testing.T) {
	d := declared(resourcev2.RelSelects, "widgets", resourcev2.EdgeOutgoing, resourcev2.MethodLabelSelector, "spec.selector")

	reading := Read(d, []byte(`{"spec":{"selector":{"role":"web"}}}`))
	require.True(t, reading.Selecting)
	assert.False(t, reading.Absent)
	assert.True(t, reading.Selector.Matches(LabelMap{"role": "web", "tier": "front"}))
	assert.False(t, reading.Selector.Matches(LabelMap{"role": "db"}))

	for name, body := range map[string]string{
		"an empty map selects nothing":      `{"spec":{"selector":{}}}`,
		"no map selects nothing":            `{"spec":{}}`,
		"a text is no map":                  `{"spec":{"selector":"role=web"}}`,
		"an unreadable body selects nobody": `not json`,
	} {
		reading = Read(d, []byte(body))
		assert.True(t, reading.Absent, name)
		assert.False(t, reading.Selecting, name)
	}
}

func TestReadSelectsByALabelSelectorObject(t *testing.T) {
	d := declared(resourcev2.RelSelects, "widgets", resourcev2.EdgeOutgoing, resourcev2.MethodLabelSelectorObject, "spec.podSelector")

	reading := Read(d, []byte(`{"spec":{"podSelector":{"matchLabels":{"role":"web"},"matchExpressions":[{"key":"env","operator":"NotIn","values":["prod"]}]}}}`))
	require.True(t, reading.Selecting)
	assert.True(t, reading.Selector.Matches(LabelMap{"role": "web", "env": "dev"}))
	assert.False(t, reading.Selector.Matches(LabelMap{"role": "web", "env": "prod"}), "an expression must hold as well")

	reading = Read(d, []byte(`{"spec":{"podSelector":{}}}`))
	assert.True(t, reading.Selecting, "an empty object is a selector, and selects every member of the scope")
	assert.True(t, reading.Selector.Empty())
	assert.True(t, reading.Selector.Matches(LabelMap{}))

	reading = Read(d, []byte(`{"spec":{}}`))
	assert.True(t, reading.Absent, "an absent one selects nothing")
	assert.False(t, reading.Selecting)

	for name, body := range map[string]string{
		"an unknown operator":   `{"spec":{"podSelector":{"matchExpressions":[{"key":"env","operator":"Equals","values":["a"]}]}}}`,
		"In without values":     `{"spec":{"podSelector":{"matchExpressions":[{"key":"env","operator":"In"}]}}}`,
		"a text, not an object": `{"spec":{"podSelector":"role=web"}}`,
	} {
		reading = Read(d, []byte(body))
		assert.True(t, reading.Invalid, name)
		assert.False(t, reading.Selecting, "an invalid selector selects nothing, and never everything: "+name)
	}
}

func TestReadLeavesWhatTheExtractorDoesNotReadAbsent(t *testing.T) {
	body := []byte(`{"owner":"g1"}`)
	none := declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, "owner")
	none.Extractor = nil
	emptyPath := declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, "")
	unknown := declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, "computed", "owner")

	for name, d := range map[string]resourcev2.RelationshipDescriptor{"no extractor": none, "no path": emptyPath, "a method that is none of the three": unknown} {
		assert.False(t, Reads(d), name)
		assert.True(t, Read(d, body).Absent, name)
	}
}

func TestTargetScopeIsTheLiteralEntriesThenTheOnesTheBodyGives(t *testing.T) {
	d := declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, "owner")
	d.TargetScope = []resourcev2.ScopeEntry{{Dimension: "account", Value: "acct-1"}}
	d.ScopeExtractors = []resourcev2.ScopeExtractor{{Dimension: "zone", FieldPath: "meta.zone"}}

	scope, ok := TargetScope(d, []byte(`{"meta":{"zone":"a"}}`))
	require.True(t, ok)
	assert.Equal(t, []graphhistory.ScopeEntry{{Dimension: "account", Value: "acct-1"}, {Dimension: "zone", Value: "a"}}, scope)

	_, ok = TargetScope(d, []byte(`{"meta":{}}`))
	assert.False(t, ok, "a scope the body does not give names no target")
	_, ok = TargetScope(d, []byte(`{"meta":{"zone":7}}`))
	assert.False(t, ok, "a scope that is not text names no target")

	d.ScopeExtractors = []resourcev2.ScopeExtractor{{Dimension: "account", FieldPath: "meta.zone"}}
	_, ok = TargetScope(d, []byte(`{"meta":{"zone":"a"}}`))
	assert.False(t, ok, "a dimension named twice names no target")
}

func TestRecordsDeclarationsOfTheEndThatHoldsTheRelationship(t *testing.T) {
	for name, test := range map[string]struct {
		relationship resourcev2.RelationshipType
		direction    resourcev2.EdgeDirection
		method       resourcev2.ExtractorMethod
		want         bool
	}{
		"owns is held by the owned resource":        {resourcev2.RelOwns, resourcev2.EdgeIncoming, resourcev2.MethodFieldPath, true},
		"the owner holds nothing":                   {resourcev2.RelOwns, resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, false},
		"uses is held by the user":                  {resourcev2.RelUses, resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, true},
		"the used holds nothing":                    {resourcev2.RelUses, resourcev2.EdgeIncoming, resourcev2.MethodFieldPath, false},
		"a selector holds what it selects":          {resourcev2.RelSelects, resourcev2.EdgeOutgoing, resourcev2.MethodLabelSelector, true},
		"a selector object holds what it selects":   {resourcev2.RelSelects, resourcev2.EdgeOutgoing, resourcev2.MethodLabelSelectorObject, true},
		"the selected holds nothing":                {resourcev2.RelSelects, resourcev2.EdgeIncoming, resourcev2.MethodLabelSelector, false},
		"same_resource is held by either":           {resourcev2.RelSameResource, resourcev2.EdgeSymmetric, resourcev2.MethodFieldPath, true},
		"a plugin relation is held by its declarer": {"acme.grants", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, true},
		"and by the declarer of its other end":      {"acme.grants", resourcev2.EdgeIncoming, resourcev2.MethodFieldPath, true},
	} {
		assert.Equal(t, test.want, Records(declared(test.relationship, "gizmos", test.direction, test.method, "ref")), name)
	}
}

func TestSenseOfADirection(t *testing.T) {
	assert.Equal(t, graphhistory.SenseForward, SenseOf(resourcev2.EdgeOutgoing))
	assert.Equal(t, graphhistory.SenseInverse, SenseOf(resourcev2.EdgeIncoming))
	assert.Equal(t, graphhistory.SenseSymmetric, SenseOf(resourcev2.EdgeSymmetric))
}

func TestOriginsNameADeclarationAndNothingElse(t *testing.T) {
	first := declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, "spec.configs")
	same := declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, "spec.configs")
	other := declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, "spec.envFrom")
	otherType := declared(resourcev2.RelExposes, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodFieldPath, "spec.configs")
	scoped := first
	scoped.ScopeExtractors = []resourcev2.ScopeExtractor{{Dimension: "zone", FieldPath: "meta.zone"}}
	selecting := declared(resourcev2.RelUses, "gizmos", resourcev2.EdgeOutgoing, resourcev2.MethodLabelSelector, "spec.configs")

	assert.Equal(t, Origin(first), Origin(same), "the origin of a declaration is the same every time it is read")
	for name, d := range map[string]resourcev2.RelationshipDescriptor{"another path": other, "another relationship": otherType, "another scope": scoped, "another method": selecting} {
		assert.NotEqual(t, Origin(first), Origin(d), name)
	}
	assert.LessOrEqual(t, len(Origin(first)), graphhistory.MaxNameBytes)
	assert.Equal(t, "uses:9e9301da4193", Origin(first), "the text of an origin is recorded in a history, and a declaration that has one keeps it")
}

func TestLinkOriginsNameTheRelation(t *testing.T) {
	assert.Equal(t, "link:owns", LinkOrigin("owns"))
	assert.NotEqual(t, LinkOrigin("owns"), LinkOrigin("member_of"))
}

func TestLabelsAreCutAtACharacterNeverPastTheirBoundAndHoldNoControlCharacter(t *testing.T) {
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
		got := Label(test.label)
		assert.Equal(t, test.want, got, name)
		assert.True(t, utf8.ValidString(got), name)
		assert.LessOrEqual(t, len(got), graphhistory.MaxEdgeLabelBytes, name)
	}
}
