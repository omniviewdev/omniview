package graphhistory

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// decodedNames are the names that encoding/json reads the members of a struct under, those of the structs embedded in it included: the names of the members that the host reads
// of the object it decodes into the struct.
func decodedNames(decoded reflect.Type) []string {
	var names []string
	for i := range decoded.NumField() {
		field := decoded.Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		switch {
		case name == "" && field.Anonymous:
			names = append(names, decodedNames(field.Type)...)
		case name != "" && name != "-":
			names = append(names, name)
		}
	}
	return names
}

// The names that the scan holds exact are the names that the host decodes the envelope under, no more and no fewer: a name the host reads that the table lacks is read in another
// case than the window reads it, and a name the table holds that the host does not read refuses an envelope for nothing it checks. The table is written out, and the host's own
// structs are where it is held to.
func TestTheNamesThatAreHeldExactAreTheNamesTheHostDecodesTheEnvelopeUnder(t *testing.T) {
	var envelope statementEnvelope
	decoded := map[EnvelopeObject]reflect.Type{
		EnvelopeRoot:   reflect.TypeOf(envelope),
		EnvelopeColumn: reflect.TypeOf(statementColumn{}),
		EnvelopeGraph:  reflect.TypeOf(envelope.Graph),
		EnvelopeMeta:   reflect.TypeOf(envelope.Meta),
		EnvelopeNode:   reflect.TypeOf(statementNode{}),
		EnvelopeEdge:   reflect.TypeOf(statementEdge{}),
		EnvelopeRef:    reflect.TypeOf(statementRef{}),
		EnvelopeVia:    reflect.TypeOf(statementVia{}),
		EnvelopeKey:    reflect.TypeOf(statementKey{}),
	}

	require.Len(t, decoded, len(readNames), "every object of the envelope has the struct it is decoded into here")
	for object, structure := range decoded {
		assert.ElementsMatch(t, decodedNames(structure), readNames[object], "the members of %s that the host reads", structure)
	}
}

// A name is misspelt when encoding/json would match it to a field of the host without its being the name of the field: the same name under Unicode folding, which is what the
// table is for. A name that is the member, one that is none of the host's, and one that only looks like it, are not.
func TestAMemberIsMisspeltWhenTheHostWouldMatchItToAFieldInAnotherCase(t *testing.T) {
	for name, test := range map[string]struct {
		object   EnvelopeObject
		member   string
		misspelt bool
	}{
		"the name itself":                          {EnvelopeRoot, "graph", false},
		"a capital":                                {EnvelopeRoot, "Graph", true},
		"every letter a capital":                   {EnvelopeRoot, "GRAPH", true},
		"a capital in the middle":                  {EnvelopeRoot, "grAph", true},
		"the long s for an s":                      {EnvelopeGraph, "edgeſ", true},
		"the sign of the kelvin for a k":           {EnvelopeRef, "\u212aind", true},
		"the long s for the s of a member with it": {EnvelopeRef, "ſcope", true},
		"an underscore is no letter":               {EnvelopeNode, "VALID_TO", true},
		"a name of the host's in another object":   {EnvelopeNode, "Nodes", false},
		"a name of the host's, spelt as it is":     {EnvelopeEdge, "via", false},
		"a name of another object":                 {EnvelopeEdge, "ref", false},
		"a name the host does not read":            {EnvelopeNode, "ID", false},
		"a name the host does not read, as it is":  {EnvelopeNode, "id", false},
		"a longer name":                            {EnvelopeRoot, "graphs", false},
		"a shorter name":                           {EnvelopeRoot, "grap", false},
		"a letter that is no fold of an ASCII one": {EnvelopeNode, "valıd_from", false},
		"a name that is not text":                  {EnvelopeRoot, "\xff", false},
		"an empty name":                            {EnvelopeRoot, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, test.misspelt, test.object.MisspellsMember([]byte(test.member)))
		})
	}
}
