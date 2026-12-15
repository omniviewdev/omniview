package graphextract_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The host reads the keys of a member through the Doc that its edges are read through, and so reads them itself and not through the extractor of the SDK. What it reads is what the SDK's extractor reads, and
// the tests of this file hold it to that over bodies of every shape that the SDK bounds: the keys, in the order they come in, and the values left out, by kind and reason.

func equivalenceFields() []link.KeyField {
	return []link.KeyField{
		{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses"},
		{Kind: link.KindAWSARN, Path: "metadata.annotations.role", Split: "", Relationship: ""},
		{Kind: link.KindDNSName, Path: "status.hosts.#.name", Split: "", Relationship: "exposes"},
		{Kind: link.KindAWSARN, Path: "a.#.#.#.#.#.v", Split: "", Relationship: ""},
		{Kind: link.KindAWSVPCID, Path: "many", Split: " ", Relationship: "uses"},
		{Kind: link.KindDNSName, Path: "spec.host", Split: ";", Relationship: ""},
	}
}

func equivalenceBodies() map[string]string {
	many := make([]string, 0, 40)
	for i := range 40 {
		many = append(many, fmt.Sprintf(`"sg-%017x"`, i+1))
	}
	return map[string]string{
		"empty":            `{}`,
		"null":             `{"spec":{"groups":null,"host":null},"metadata":null}`,
		"not text":         `{"spec":{"groups":5,"host":{"a":1}},"metadata":{"annotations":{"role":true}}}`,
		"list and spaces":  `{"spec":{"groups":" sg-0123456789abcdef0 , sg-0fedcba9876543210 ,, web ","host":"Shop.Example.Test; other.example.test ;;"}}`,
		"duplicates":       `{"spec":{"groups":"sg-0123456789abcdef0,sg-0123456789abcdef0","host":"a.example.test;A.EXAMPLE.TEST"}}`,
		"too long":         `{"spec":{"host":"` + strings.Repeat("x", 2049) + `"},"metadata":{"annotations":{"role":"` + strings.Repeat("y", 3000) + `"}}}`,
		"arrays":           `{"status":{"hosts":[{"name":"a.example.test"},{"name":"b.example.test"},{"name":5},{"other":"c.example.test"},{"name":["d.example.test","e.example.test"]}]}}`,
		"arrays of arrays": `{"a":[[[[{"v":"arn:aws:iam::111122223333:role/a"}]]]]}`,
		"too deep":         `{"a":[[[[[{"v":"arn:aws:iam::111122223333:role/a"}]]]]]}`,
		"mixed":            `{"many":["sg-0123456789abcdef0 sg-0fedcba9876543210",3,null,"bad one",["nested"]],"metadata":{"annotations":{"role":"arn:aws:iam::111122223333:role/shop"}}}`,
		"over the cap":     `{"many":[` + strings.Join(many, ",") + `],"spec":{"groups":"sg-0123456789abcdef0"}}`,
		"not json":         `{"spec":`,
		"escapes":          `{"spec":{"host":"sh\u006fp.example.test"},"metadata":{"annotations":{"role":"arn:aws:iam::111122223333:role\/shop"}}}`,
	}
}

func marksOf(drops map[string]int) graphextract.KeyMarks {
	marks := graphextract.KeyMarks{}
	for name, count := range drops {
		kind, reason, _ := strings.Cut(name, "|")
		marks[graphextract.KeyMark{Kind: kind, Reason: graphextract.KeyLeft(reason)}] = count
	}
	return marks
}

func TestKeysReadAsTheExtractorOfTheSDKReadsThem(t *testing.T) {
	table := link.Core()
	sdk, err := link.NewExtractor(table, equivalenceFields())
	require.NoError(t, err)
	reader, err := graphextract.NewKeyReader(table, equivalenceFields(), nil, nil)
	require.NoError(t, err)
	for name, body := range equivalenceBodies() {
		for _, held := range []int{0, 2} {
			t.Run(fmt.Sprintf("%s with %d held", name, held), func(t *testing.T) {
				var before []graphhistory.Key
				var wantBefore []link.Key
				for i := range held {
					key := graphhistory.Key{Kind: link.KindAWSARN, Value: fmt.Sprintf("arn:aws:iam::111122223333:role/held-%d", i), Relationship: ""}
					before = append(before, key)
					wantBefore = append(wantBefore, link.Key{Kind: key.Kind, Value: key.Value, Relationship: key.Relationship})
				}
				drops := make(map[string]int)
				want := sdk.Extract([]byte(body), wantBefore, func(drop link.Drop) { drops[drop.Kind+"|"+string(drop.Reason)]++ })

				var marks graphextract.KeyMarks
				got := reader.Read([]byte(body), before, &marks)

				require.Len(t, got, len(want))
				for i := range want {
					assert.Equal(t, graphhistory.Key{Kind: want[i].Kind, Value: want[i].Value, Relationship: want[i].Relationship}, got[i], "key %d", i)
				}
				assert.Equal(t, marksOf(drops).Counts(), marks.Counts(), "the values that were left out, by kind and reason")
			})
		}
	}
}

func TestKeysReadWithNoMarksLeaveTheSameKeys(t *testing.T) {
	reader, err := graphextract.NewKeyReader(link.Core(), equivalenceFields(), nil, nil)
	require.NoError(t, err)
	for name, body := range equivalenceBodies() {
		var marks graphextract.KeyMarks
		assert.Equal(t, reader.Read([]byte(body), nil, &marks), reader.Read([]byte(body), nil, nil), name)
	}
}

func TestKeysAreReadFromTheDocThatTheEdgesAreReadFromAndThePathIsLookedUpOnce(t *testing.T) {
	body := []byte(`{"spec":{"nodeName":"Node-1.example.test"}}`)
	doc := graphextract.NewDoc(body)
	declaration := resourcev2.RelationshipDescriptor{
		Type: resourcev2.RelRunsOn, TargetType: "nodes", Direction: resourcev2.EdgeOutgoing,
		Extractor: &resourcev2.RelationshipExtractor{Method: resourcev2.MethodFieldPath, FieldPath: "spec.nodeName", LabelSelector: nil},
	}
	reader, err := graphextract.NewKeyReader(link.Core(), []link.KeyField{{Kind: link.KindDNSName, Path: "spec.nodeName", Split: "", Relationship: "uses"}}, nil, nil)
	require.NoError(t, err)

	reading := graphextract.ReadDoc(declaration, &doc)
	// The body is gone when the keys are read: what the Doc found for the path is what both read, and the body is scanned for it once.
	for i := range body {
		body[i] = 'x'
	}
	keys := reader.ReadDoc(&doc, nil, nil)

	assert.Equal(t, []string{"Node-1.example.test"}, reading.Names)
	assert.Equal(t, []graphhistory.Key{{Kind: link.KindDNSName, Value: "node-1.example.test", Relationship: "uses"}}, keys)
	assert.Equal(t, []string{"Node-1.example.test"}, graphextract.ReadDoc(declaration, &doc).Names, "and asked again, it says what it said")
}

func TestKeysThatAreSensitiveAreHashedOrLeftOutThroughTheDocAsThroughTheBody(t *testing.T) {
	spec := link.KindSpec{Name: "p1.token", Form: link.FormExact, Prefix: "", Cardinality: link.Exclusive, Strength: link.Strong}
	table, err := link.Declarations{Owner: "p1", Kinds: []link.KindSpec{spec}, Types: nil, Connection: nil}.Table()
	require.NoError(t, err)
	fields := []link.KeyField{{Kind: "p1.token", Path: "token", Split: "", Relationship: ""}, {Kind: link.KindAWSVPCID, Path: "group", Split: "", Relationship: "uses"}}
	body := []byte(`{"token":"tk-secret-0001","group":"sg-0123456789abcdef0"}`)

	hashed, err := graphextract.NewKeyReader(table, fields, []string{"p1.token"}, upperHasher{})
	require.NoError(t, err)
	withheld, err := graphextract.NewKeyReader(table, fields, []string{"p1.token"}, nil)
	require.NoError(t, err)
	var marks graphextract.KeyMarks
	doc := graphextract.NewDoc(body)

	assert.Equal(t, []graphhistory.Key{{Kind: "p1.token", Value: "h1:TK-SECRET-0001", Relationship: ""}, {Kind: link.KindAWSVPCID, Value: "sg-0123456789abcdef0", Relationship: "uses"}}, hashed.ReadDoc(&doc, nil, &marks))
	assert.Empty(t, marks)
	assert.Equal(t, []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: "sg-0123456789abcdef0", Relationship: "uses"}}, withheld.ReadDoc(&doc, nil, &marks))
	assert.Equal(t, []graphextract.KeyCount{{KeyMark: graphextract.KeyMark{Kind: "p1.token", Reason: graphextract.KeyWithheld}, Count: 1}}, marks.Counts())
}

// upperHasher is a hasher whose hash a test can tell from the value.
type upperHasher struct{}

func (upperHasher) Hash(_, value string) (string, bool) { return "h1:" + strings.ToUpper(value), true }
