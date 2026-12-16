package graphhistory_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// A frame is within the bounds when every text is valid and at most as long as its bound, and one byte more, or one
// piece of text the history cannot hold, is refused. The tests hold each bound at its edge.

func validEdge() graphhistory.Edge {
	return graphhistory.Edge{
		Relationship: "owns", Sense: graphhistory.SenseInverse, Label: "owned by",
		Target: graphhistory.Ref{Environment: "env", Type: "deployments", Scope: "namespace=shop", Name: "web"}, Origin: "owns:abc",
	}
}

func validUpsert() graphhistory.Upsert {
	return graphhistory.Upsert{
		Scope: "namespace=shop", Name: "web-0", Incarnation: "uid-1", Labels: map[string]string{"app": "web"}, Attributes: []byte(`{"phase":"Running"}`),
		SourceRevision: "42", EventTime: "1700000000000000", Edges: []graphhistory.Edge{validEdge()}, EdgeOrigins: []string{"owns:abc"},
	}
}

func TestAnEdgeIsWithinTheBoundsAtTheLongestLabel(t *testing.T) {
	edge := validEdge()
	require.NoError(t, edge.Validate())

	edge.Label = strings.Repeat("l", graphhistory.MaxEdgeLabelBytes)
	require.NoError(t, edge.Validate(), "the longest label is within the bound")
	edge.Label = strings.Repeat("l", graphhistory.MaxEdgeLabelBytes+1)
	require.ErrorIs(t, edge.Validate(), graphhistory.ErrInvalid, "one byte more is refused")
	edge.Label = strings.Repeat("\u00e9", graphhistory.MaxEdgeLabelBytes/2)
	require.NoError(t, edge.Validate(), "bytes are counted, not characters: 128 two-byte characters are 256 bytes")
	edge.Label += "x"
	require.ErrorIs(t, edge.Validate(), graphhistory.ErrInvalid)
}

func TestAnEdgeNeedsARelationshipATargetAndAnOrigin(t *testing.T) {
	for name, damage := range map[string]func(*graphhistory.Edge){
		"no relationship":           func(e *graphhistory.Edge) { e.Relationship = "" },
		"no sense":                  func(e *graphhistory.Edge) { e.Sense = "" },
		"a sense that is none":      func(e *graphhistory.Edge) { e.Sense = "sideways" },
		"a relationship over bound": func(e *graphhistory.Edge) { e.Relationship = strings.Repeat("r", graphhistory.MaxNameBytes+1) },
		"a label with a NUL":        func(e *graphhistory.Edge) { e.Label = "a\x00b" },
		"a label not UTF-8":         func(e *graphhistory.Edge) { e.Label = string([]byte{0xff}) },
		"a label with a tab":        func(e *graphhistory.Edge) { e.Label = "a\tb" },
		"a label with U+0001":       func(e *graphhistory.Edge) { e.Label = "a\x01b" },
		"a label with a newline":    func(e *graphhistory.Edge) { e.Label = "owned\nby" },
		"a label with DEL":          func(e *graphhistory.Edge) { e.Label = "a\x7fb" },
		"no target name":            func(e *graphhistory.Edge) { e.Target.Name = "" },
		"a target over bound":       func(e *graphhistory.Edge) { e.Target.Scope = strings.Repeat("s", graphhistory.MaxNameBytes+1) },
		"no origin":                 func(e *graphhistory.Edge) { e.Origin = "" },
		"an origin over bound":      func(e *graphhistory.Edge) { e.Origin = strings.Repeat("o", graphhistory.MaxNameBytes+1) },
	} {
		edge := validEdge()
		damage(&edge)
		require.ErrorIs(t, edge.Validate(), graphhistory.ErrInvalid, name)
	}
	edge := validEdge()
	edge.Relationship, edge.Origin = strings.Repeat("r", graphhistory.MaxNameBytes), strings.Repeat("o", graphhistory.MaxNameBytes)
	assert.NoError(t, edge.Validate(), "a relationship and an origin of the bound of a name are held")
	for _, sense := range []graphhistory.Sense{graphhistory.SenseForward, graphhistory.SenseInverse, graphhistory.SenseSymmetric} {
		edge.Sense = sense
		assert.NoError(t, edge.Validate(), "the sense %s is one of the three", sense)
	}
}

// The attributes of an edge are one object of from one to eight facts, each named once, in at most 512 bytes, or none.
func TestAnEdgeHoldsFromOneToEightFactsInFiveHundredAndTwelveBytesAndNoOtherAttributes(t *testing.T) {
	facts := func(count int) string {
		parts := make([]string, count)
		for i := range parts {
			parts[i] = fmt.Sprintf(`"f%d":%d`, i, i)
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
	// ofLength is the attributes of two facts whose texts make them the given number of bytes long, each text within the bound of a text.
	ofLength := func(length int) string {
		rest := length - len(`{"f":"","g":""}`)
		first := min(rest, graphhistory.MaxEdgeFactTextBytes)
		return `{"f":"` + strings.Repeat("x", first) + `","g":"` + strings.Repeat("y", rest-first) + `"}`
	}
	for name, attributes := range map[string]string{
		"none":                  "",
		"one fact":              `{"mountPath":"/etc/a"}`,
		"the most facts":        facts(graphhistory.MaxEdgeAttributeFacts),
		"the most bytes":        ofLength(graphhistory.MaxEdgeAttributesBytes),
		"facts of every kind":   `{"a":"s","b":["x"],"c":{"k":"v"},"d":true,"e":1.5}`,
		"dots and capitals":     `{"state.rank":1,"a1B2":2}`,
		"a name of the longest": `{"` + strings.Repeat("a", graphhistory.MaxAttributeNameBytes) + `":1}`,
	} {
		edge := validEdge()
		edge.Attributes = []byte(attributes)
		require.NoError(t, edge.Validate(), name)
		require.NoError(t, graphhistory.ValidateEdgeAttributes([]byte(attributes)), name)
	}
	for name, attributes := range map[string]string{
		"one fact more":              facts(graphhistory.MaxEdgeAttributeFacts + 1),
		"one byte more":              ofLength(graphhistory.MaxEdgeAttributesBytes + 1),
		"an object of no fact":       `{}`,
		"text after the object":      `{"a":1} x`,
		"a list":                     `[{"a":1}]`,
		"a text":                     `"a"`,
		"null":                       `null`,
		"a number":                   `1`,
		"an object that is cut":      `{"a":1`,
		"a name of a capital":        `{"A":1}`,
		"a name of a digit":          `{"1a":1}`,
		"a name with a space":        `{"a b":1}`,
		"a name with a dash":         `{"a-b":1}`,
		"no name":                    `{"":1}`,
		"a name over bound":          `{"` + strings.Repeat("a", graphhistory.MaxAttributeNameBytes+1) + `":1}`,
		"a name that is named twice": `{"a":1,"a":2}`,
		"a text that is not UTF-8":   "{\"a\":\"\xff\"}",
	} {
		edge := validEdge()
		edge.Attributes = []byte(attributes)
		require.ErrorIs(t, edge.Validate(), graphhistory.ErrInvalid, name)
		require.ErrorIs(t, graphhistory.ValidateEdgeAttributes([]byte(attributes)), graphhistory.ErrInvalid, name)
	}

	entries := make([]string, graphhistory.MaxEdgeFactItems+1)
	for i := range entries {
		entries[i] = fmt.Sprintf(`"k%d":"v"`, i)
	}
	for _, good := range []struct{ name, attributes string }{
		{"a list of the most items", `{"a":[` + strings.Repeat(`"x",`, graphhistory.MaxEdgeFactItems-1) + `"x"]}`},
		{"a map of the most entries", `{"a":{` + strings.Join(entries[:graphhistory.MaxEdgeFactItems], ",") + `}}`},
		{"a list that holds no item", `{"a":[]}`},
		{"a map that holds no entry", `{"a":{}}`},
		{"a text of the longest", `{"a":"` + strings.Repeat("x", graphhistory.MaxEdgeFactTextBytes) + `"}`},
		{"a text with an accent and a symbol", "{\"a\":\"é→\"}"},
		{"a number in an exponent", `{"a":1e3,"b":-0.5}`},
	} {
		require.NoError(t, graphhistory.ValidateEdgeAttributes([]byte(good.attributes)), good.name)
	}
	for _, bad := range []struct{ name, attributes string }{
		{"a fact that is null", `{"a":null}`},
		{"a fact that is an object that holds an object", `{"a":{"k":{"x":"y"}}}`},
		{"a fact that is a list of numbers", `{"a":[1,2]}`},
		{"a fact that is a list that holds a list", `{"a":[["x"]]}`},
		{"a fact that is a list that holds null", `{"a":[null]}`},
		{"a fact that is a map of numbers", `{"a":{"k":1}}`},
		{"a fact that is a map that names a key twice", `{"a":{"k":"v","k":"w"}}`},
		{"a fact that is a list of more items than a fact holds", `{"a":[` + strings.Repeat(`"x",`, graphhistory.MaxEdgeFactItems) + `"x"]}`},
		{"a fact that is a map of more entries than a fact holds", `{"a":{` + strings.Join(entries, ",") + `}}`},
		{"a text with a control character", `{"a":"\u0007"}`},
		{"a text with a delete", `{"a":"\u007f"}`},
		{"a text with a line feed", `{"a":"x\ny"}`},
		{"a text with a bidirectional override", `{"a":"\u202e"}`},
		{"a text with a bidirectional isolate", `{"a":"\u2066"}`},
		{"a text with a mark that sets the direction", `{"a":"\u200f"}`},
		{"a text over its bound", `{"a":"` + strings.Repeat("x", graphhistory.MaxEdgeFactTextBytes+1) + `"}`},
		{"a key of a map that holds a control character", `{"a":{"\u0007":"v"}}`},
	} {
		require.ErrorIs(t, graphhistory.ValidateEdgeAttributes([]byte(bad.attributes)), graphhistory.ErrInvalid, bad.name)
	}
}

func TestAResourceIsWithinTheBoundsAtEachLimit(t *testing.T) {
	require.NoError(t, validUpsert().Validate())

	labels := make(map[string]string, graphhistory.MaxLabels)
	for i := range graphhistory.MaxLabels {
		labels[strings.Repeat("k", graphhistory.MaxNameBytes-3)+string(rune('a'+i%26))+string(rune('a'+i/26%26))+string(rune('a'+i/676))] = strings.Repeat("v", graphhistory.MaxNameBytes)
	}
	maximal := validUpsert()
	maximal.Name, maximal.Scope = strings.Repeat("n", graphhistory.MaxNameBytes), strings.Repeat("s", graphhistory.MaxNameBytes)
	maximal.Incarnation, maximal.SourceRevision = strings.Repeat("i", graphhistory.MaxNameBytes), strings.Repeat("r", graphhistory.MaxNameBytes)
	maximal.Labels = labels
	require.Len(t, maximal.Labels, graphhistory.MaxLabels)
	require.NoError(t, maximal.Validate(), "every text at the bound of a name, and as many labels as are held")

	maximal.Labels["one more"] = "label"
	assert.ErrorIs(t, maximal.Validate(), graphhistory.ErrInvalid, "one label more is refused")
}

func TestAResourceIsRefusedForWhatTheHistoryCannotHold(t *testing.T) {
	for name, damage := range map[string]func(*graphhistory.Upsert){
		"no name":                     func(u *graphhistory.Upsert) { u.Name = "" },
		"a name over bound":           func(u *graphhistory.Upsert) { u.Name = strings.Repeat("n", graphhistory.MaxNameBytes+1) },
		"a scope with a NUL":          func(u *graphhistory.Upsert) { u.Scope = "a\x00" },
		"an incarnation over bound":   func(u *graphhistory.Upsert) { u.Incarnation = strings.Repeat("i", graphhistory.MaxNameBytes+1) },
		"a source revision not UTF-8": func(u *graphhistory.Upsert) { u.SourceRevision = string([]byte{0xc3}) },
		"an event time not canonical": func(u *graphhistory.Upsert) { u.EventTime = "01" },
		"a label with no key":         func(u *graphhistory.Upsert) { u.Labels = map[string]string{"": "v"} },
		"a label key over bound": func(u *graphhistory.Upsert) {
			u.Labels = map[string]string{strings.Repeat("k", graphhistory.MaxNameBytes+1): "v"}
		},
		"a label value with a NUL":      func(u *graphhistory.Upsert) { u.Labels = map[string]string{"k": "v\x00"} },
		"an edge with no origin":        func(u *graphhistory.Upsert) { u.Edges[0].Origin = "" },
		"an edge of an unlisted origin": func(u *graphhistory.Upsert) { u.EdgeOrigins = []string{"another"} },
		"an origin over bound": func(u *graphhistory.Upsert) {
			u.EdgeOrigins = append(u.EdgeOrigins, strings.Repeat("o", graphhistory.MaxNameBytes+1))
		},
		"an empty origin":               func(u *graphhistory.Upsert) { u.EdgeOrigins = append(u.EdgeOrigins, "") },
		"a label of an edge over bound": func(u *graphhistory.Upsert) { u.Edges[0].Label = strings.Repeat("l", graphhistory.MaxEdgeLabelBytes+1) },
	} {
		upsert := validUpsert()
		upsert.Edges = []graphhistory.Edge{validEdge()}
		damage(&upsert)
		require.ErrorIs(t, upsert.Validate(), graphhistory.ErrInvalid, name)
	}

	listed := validUpsert()
	listed.EdgeOrigins = append(listed.EdgeOrigins, "declares:nothing now")
	require.NoError(t, listed.Validate(), "an origin that declares no edge now is listed so that its edges close")
	none := validUpsert()
	none.Edges, none.EdgeOrigins, none.Labels, none.Attributes, none.EventTime = nil, nil, nil, nil, ""
	assert.NoError(t, none.Validate(), "a resource with a name and nothing else is held")
}

func TestAResourceHoldsLabelsAndTheKeysOfWithheldLabelsWithinOneBoundAndNeverAKeyInBoth(t *testing.T) {
	keys := func(prefix string, count int) []string {
		list := make([]string, 0, count)
		for i := range count {
			list = append(list, fmt.Sprintf("%s%03d", prefix, i))
		}
		return list
	}
	labelsOf := func(count int) map[string]string {
		labels := make(map[string]string, count)
		for _, key := range keys("l", count) {
			labels[key] = "v"
		}
		return labels
	}

	carried := validUpsert()
	carried.WithheldLabels = []string{"owner", "api-token"}
	require.NoError(t, carried.Validate(), "labels the resource carries whose values are withheld, beside the ones recorded")
	carried.Labels, carried.WithheldLabels = map[string]string{"empty": ""}, []string{"owner"}
	require.NoError(t, carried.Validate(), "a label with an empty value is a label, and a withheld key is another")
	carried.WithheldLabels = []string{}
	require.NoError(t, carried.Validate(), "no withheld key is none, however it is written")

	// The bound is on the labels together: the ones whose values are held and the ones whose values are withheld.
	split := validUpsert()
	split.Labels, split.WithheldLabels = labelsOf(graphhistory.MaxLabels-10), keys("w", 10)
	require.NoError(t, split.Validate(), "as many labels as are held, some of them withheld")
	split.WithheldLabels = keys("w", 11)
	require.ErrorIs(t, split.Validate(), graphhistory.ErrInvalid, "one label more is refused, whichever kind it is")
	only := validUpsert()
	only.Labels, only.WithheldLabels = nil, keys("w", graphhistory.MaxLabels)
	require.NoError(t, only.Validate(), "a resource all of whose labels are withheld")
	only.WithheldLabels = keys("w", graphhistory.MaxLabels+1)
	require.ErrorIs(t, only.Validate(), graphhistory.ErrInvalid)

	for name, damage := range map[string]func(*graphhistory.Upsert){
		"a key that is withheld and recorded": func(u *graphhistory.Upsert) { u.WithheldLabels = []string{"app"} },
		"a key named twice":                   func(u *graphhistory.Upsert) { u.WithheldLabels = []string{"owner", "api-token", "owner"} },
		"no key":                              func(u *graphhistory.Upsert) { u.WithheldLabels = []string{"owner", ""} },
		"a key over bound": func(u *graphhistory.Upsert) {
			u.WithheldLabels = []string{strings.Repeat("k", graphhistory.MaxNameBytes+1)}
		},
		"a key with a NUL":        func(u *graphhistory.Upsert) { u.WithheldLabels = []string{"a\x00b"} },
		"a key that is not UTF-8": func(u *graphhistory.Upsert) { u.WithheldLabels = []string{string([]byte{0xff})} },
	} {
		upsert := validUpsert()
		damage(&upsert)
		require.ErrorIs(t, upsert.Validate(), graphhistory.ErrInvalid, name)
	}
	atBound := validUpsert()
	atBound.WithheldLabels = []string{strings.Repeat("k", graphhistory.MaxNameBytes)}
	assert.NoError(t, atBound.Validate(), "a key of the bound of a name is held")
}

func TestAttributesAreOneObjectWithinTheBounds(t *testing.T) {
	nested := func(depth int) []byte {
		return []byte(strings.Repeat(`{"a":`, depth) + `1` + strings.Repeat(`}`, depth))
	}
	// An object that holds arrays nested deep: the object is at depth 1 and each array adds one.
	inArrays := func(arrays int) []byte {
		return []byte(`{"a":` + strings.Repeat(`[`, arrays) + strings.Repeat(`]`, arrays) + `}`)
	}
	for name, attributes := range map[string][]byte{
		"an object":                     []byte(`{"phase":"Running"}`),
		"an object after white space":   []byte(" \n\t{\"a\":[1,{\"b\":\"]\"}]}"),
		"the deepest object":            nested(graphhistory.MaxAttributesDepth),
		"the deepest arrays":            inArrays(graphhistory.MaxAttributesDepth - 1),
		"the longest object":            []byte(`{"a":"` + strings.Repeat("x", graphhistory.MaxAttributesBytes-8) + `"}`),
		"an escaped quote and brackets": []byte(`{"a":"\"{{[[","b":{}}`),
	} {
		upsert := validUpsert()
		upsert.Attributes = attributes
		require.NoError(t, upsert.Validate(), name)
	}
	for name, attributes := range map[string][]byte{
		"an array":                      []byte(`[1]`),
		"a string":                      []byte(`"a"`),
		"not JSON":                      []byte(`{"a":`),
		"objects nested one deeper":     nested(graphhistory.MaxAttributesDepth + 1),
		"arrays nested one deeper":      inArrays(graphhistory.MaxAttributesDepth),
		"one byte over":                 []byte(`{"a":"` + strings.Repeat("x", graphhistory.MaxAttributesBytes-7) + `"}`),
		"a string that is not UTF-8":    append([]byte(`{"a":"`), 0xff, '"', '}'),
		"white space and then an array": []byte(" [{}]"),
		"two objects":                   []byte(`{}{}`),
	} {
		upsert := validUpsert()
		upsert.Attributes = attributes
		assert.ErrorIs(t, upsert.Validate(), graphhistory.ErrInvalid, name)
	}
}

func TestARemovalNeedsANameTheHistoryCanHold(t *testing.T) {
	assert.NoError(t, graphhistory.Remove{Scope: "namespace=shop", Name: "web-0", Incarnation: "uid-1", EventTime: "1700000000000000"}.Validate())
	assert.NoError(t, graphhistory.Remove{Name: strings.Repeat("n", graphhistory.MaxNameBytes), Scope: strings.Repeat("s", graphhistory.MaxNameBytes)}.Validate())
	for name, remove := range map[string]graphhistory.Remove{
		"no name":                     {Scope: "a"},
		"a name over bound":           {Name: strings.Repeat("n", graphhistory.MaxNameBytes+1)},
		"an incarnation with a NUL":   {Name: "a", Incarnation: "\x00"},
		"an event time not canonical": {Name: "a", EventTime: "x"},
	} {
		assert.ErrorIs(t, remove.Validate(), graphhistory.ErrInvalid, name)
	}
}

func TestAnEnvironmentSpecNeedsAStrongFingerprintAndHoldsAFewConsistentOnes(t *testing.T) {
	strong := graphhistory.Fingerprint{Scheme: "kubernetes:cluster-uid", Value: "uid-1", Strong: true, Exclusive: true}
	weak := graphhistory.Fingerprint{Scheme: "kubernetes:context", Value: "dev", Strong: false, Exclusive: false}
	spec := graphhistory.EnvironmentSpec{Fingerprints: []graphhistory.Fingerprint{strong, weak}, DisplayName: "Development"}
	require.NoError(t, spec.Validate())

	many := make([]graphhistory.Fingerprint, 0, graphhistory.MaxFingerprints)
	for i := range graphhistory.MaxFingerprints {
		many = append(many, graphhistory.Fingerprint{Scheme: "s" + string(rune('a'+i)), Value: "v", Strong: i == 0, Exclusive: false})
	}
	require.NoError(t, graphhistory.EnvironmentSpec{Fingerprints: many}.Validate(), "as many fingerprints as are held, and no name")
	require.ErrorIs(t, graphhistory.EnvironmentSpec{Fingerprints: append(many, graphhistory.Fingerprint{Scheme: "x", Value: "y"})}.Validate(), graphhistory.ErrInvalid, "one more is refused")

	for name, damaged := range map[string]graphhistory.EnvironmentSpec{
		"no fingerprint":                 {},
		"no strong fingerprint":          {Fingerprints: []graphhistory.Fingerprint{weak}},
		"a name over bound":              {Fingerprints: []graphhistory.Fingerprint{strong}, DisplayName: strings.Repeat("d", graphhistory.MaxNameBytes+1)},
		"a name with a NUL":              {Fingerprints: []graphhistory.Fingerprint{strong}, DisplayName: "a\x00"},
		"no scheme":                      {Fingerprints: []graphhistory.Fingerprint{{Value: "v", Strong: true}}},
		"no value":                       {Fingerprints: []graphhistory.Fingerprint{{Scheme: "s", Strong: true}}},
		"a value over bound":             {Fingerprints: []graphhistory.Fingerprint{{Scheme: "s", Value: strings.Repeat("v", graphhistory.MaxNameBytes+1), Strong: true}}},
		"an exclusive weak fingerprint":  {Fingerprints: []graphhistory.Fingerprint{strong, {Scheme: "w", Value: "1", Exclusive: true}}},
		"one fingerprint twice":          {Fingerprints: []graphhistory.Fingerprint{strong, strong}},
		"two values of an exclusive one": {Fingerprints: []graphhistory.Fingerprint{strong, {Scheme: strong.Scheme, Value: "uid-2"}}},
		"two values when the other is":   {Fingerprints: []graphhistory.Fingerprint{{Scheme: "s", Value: "1"}, {Scheme: "s", Value: "2", Strong: true, Exclusive: true}}},
	} {
		require.ErrorIs(t, damaged.Validate(), graphhistory.ErrInvalid, name)
	}
	twoWeak := graphhistory.EnvironmentSpec{Fingerprints: []graphhistory.Fingerprint{strong, {Scheme: "w", Value: "1"}, {Scheme: "w", Value: "2"}}}
	assert.NoError(t, twoWeak.Validate(), "two values of a scheme are held when neither is exclusive")
}

func TestTextIsHeldAtTheBoundOfAName(t *testing.T) {
	assert.True(t, graphhistory.ValidText(""))
	assert.True(t, graphhistory.ValidText(strings.Repeat("n", graphhistory.MaxNameBytes)))
	assert.False(t, graphhistory.ValidText(strings.Repeat("n", graphhistory.MaxNameBytes+1)))
	assert.False(t, graphhistory.ValidText("a\x00b"))
	assert.False(t, graphhistory.ValidText(string([]byte{0xe2, 0x82})), "half a character is not valid UTF-8")
}
