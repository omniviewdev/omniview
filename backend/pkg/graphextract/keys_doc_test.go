package graphextract_test

import (
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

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
		{Kind: link.KindOCIRepository, Path: "spec.containers.#.image", Split: "", Relationship: "uses"},
		// The fields with a condition: a provider id read when it begins as an instance's does, a handle read as the kind of the driver that serves it (two fields that share a condition, and one that does not), a
		// list read for one type of member, an alternative among several values, a condition at an index of an array and one at an escaped name with a prefix.
		{Kind: link.KindAWSEC2Instance, Path: "spec.providerID", Split: "", Relationship: "runs_on", When: &link.KeyCondition{Path: "spec.providerID", Values: []string{"aws://"}, Prefix: true}},
		{Kind: link.KindAWSEBSVolume, Path: "spec.csi.volumeHandle", Split: "", Relationship: "backed_by", When: &link.KeyCondition{Path: "spec.csi.driver", Values: []string{"ebs.csi.example.test"}}},
		{Kind: link.KindAWSEFSFileSystem, Path: "spec.csi.volumeHandle", Split: "", Relationship: "backed_by", When: &link.KeyCondition{Path: "spec.csi.driver", Values: []string{"efs.csi.example.test"}}},
		{Kind: link.KindAWSEFSAccessPoint, Path: "spec.csi.volumeHandle", Split: "", Relationship: "backed_by", When: &link.KeyCondition{Path: "spec.csi.driver", Values: []string{"efs.csi.example.test"}}},
		{Kind: link.KindAWSVPCID, Path: `metadata.annotations.example\.test/groups`, Split: ",", Relationship: "uses", When: &link.KeyCondition{Path: "spec.type", Values: []string{"LoadBalancer"}}},
		{Kind: link.KindDNSName, Path: "spec.externalName", Split: "", Relationship: "exposes", When: &link.KeyCondition{Path: "spec.type", Values: []string{"ExternalName", "Alias"}}},
		{Kind: link.KindOCIRepository, Path: "spec.initContainers.#.image", Split: "", Relationship: "uses", When: &link.KeyCondition{Path: "spec.containers.0.name", Values: []string{"web"}}},
		{Kind: link.KindDNSName, Path: "spec.rules.#.host", Split: "", Relationship: "exposes", When: &link.KeyCondition{Path: `metadata.annotations.example\.test/class`, Values: []string{"web"}, Prefix: true}},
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
		"images":           `{"spec":{"containers":[{"image":"r.example/repo/team:tag"},{"image":"r.example/repo/team:new"},{"image":"r.example/repo/team@bad"},{"image":"other.example/repo:latest"},{"image":"index.docker.io/user/image"},{"image":"docker.io/library/web"},{"image":"NGINX"},{"image":"docker.io/user//bad"}]}}`,
		"dns labels":       `{"spec":{"host":"*.example.net;a.123;www.example.com.;-a.test;a.test-;www.example..;a._tcp;bücher.example"}}`,
		"escapes":          `{"spec":{"host":"sh\u006fp.example.test"},"metadata":{"annotations":{"role":"arn:aws:iam::111122223333:role\/shop"}}}`,

		"provider of an instance":              `{"spec":{"providerID":"aws:///eu-west-1a/i-0a1b2c3d4e5f60718"}}`,
		"provider of an instance, short form":  `{"spec":{"providerID":"aws://eu-west-1a/i-0a1b2c3d4e5f60718"}}`,
		"provider of another cloud":            `{"spec":{"providerID":"gce://project/europe-west1-b/node-1"}}`,
		"provider that is no instance":         `{"spec":{"providerID":"aws:///eu-west-1a/fargate-ip-10-0-1-1.eu-west-1.compute.internal"}}`,
		"provider in capitals":                 `{"spec":{"providerID":"aws:///eu-west-1a/I-0A1B2C3D4E5F60718"}}`,
		"provider with an escape":              `{"spec":{"providerID":"aw\u0073:///eu-west-1a/i-0a1b2c3d4e5f60718"}}`,
		"provider that is not text":            `{"spec":{"providerID":7}}`,
		"provider that is a list":              `{"spec":{"providerID":["aws:///eu-west-1a/i-0a1b2c3d4e5f60718"]}}`,
		"volume of the first driver":           `{"spec":{"csi":{"driver":"ebs.csi.example.test","volumeHandle":"vol-0a1b2c3d4e5f60718"}}}`,
		"volume whose handle comes first":      `{"spec":{"csi":{"volumeHandle":"vol-0a1b2c3d4e5f60718","driver":"ebs.csi.example.test"}}}`,
		"volume of the second driver":          `{"spec":{"csi":{"driver":"efs.csi.example.test","volumeHandle":"fs-0a1b2c3d::fsap-0a1b2c3d4e5f60718"}}}`,
		"volume of the second driver, no ap":   `{"spec":{"csi":{"driver":"efs.csi.example.test","volumeHandle":"fs-0a1b2c3d"}}}`,
		"volume of a driver that is none":      `{"spec":{"csi":{"driver":"other.csi.example.test","volumeHandle":"vol-0a1b2c3d4e5f60718"}}}`,
		"volume with no driver":                `{"spec":{"csi":{"volumeHandle":"vol-0a1b2c3d4e5f60718"}}}`,
		"volume whose driver is not text":      `{"spec":{"csi":{"driver":7,"volumeHandle":"vol-0a1b2c3d4e5f60718"}}}`,
		"volume whose driver is a list":        `{"spec":{"csi":{"driver":["ebs.csi.example.test"],"volumeHandle":"vol-0a1b2c3d4e5f60718"}}}`,
		"volume whose driver is an object":     `{"spec":{"csi":{"driver":{"name":"ebs.csi.example.test"},"volumeHandle":"vol-0a1b2c3d4e5f60718"}}}`,
		"volume whose driver is null":          `{"spec":{"csi":{"driver":null,"volumeHandle":"vol-0a1b2c3d4e5f60718"}}}`,
		"volume whose driver is in capitals":   `{"spec":{"csi":{"driver":"EBS.CSI.EXAMPLE.TEST","volumeHandle":"vol-0a1b2c3d4e5f60718"}}}`,
		"volume whose driver has an escape":    `{"spec":{"csi":{"driver":"ebs.csi.exampl\u0065.test","volumeHandle":"vol-0a1b2c3d4e5f60718"}}}`,
		"volume whose driver is named twice":   `{"spec":{"csi":{"driver":"other.csi.example.test","driver":"ebs.csi.example.test","volumeHandle":"vol-0a1b2c3d4e5f60718"}}}`,
		"volume of a driver that is too long":  `{"spec":{"csi":{"driver":"` + strings.Repeat("d", 3000) + `","volumeHandle":"vol-0a1b2c3d4e5f60718"}}}`,
		"service with a load balancer":         `{"spec":{"type":"LoadBalancer"},"metadata":{"annotations":{"example.test/groups":"sg-0123456789abcdef0, web, sg-0fedcba9876543210"}}}`,
		"service of another type":              `{"spec":{"type":"ClusterIP"},"metadata":{"annotations":{"example.test/groups":"sg-0123456789abcdef0, web"}}}`,
		"service whose type has another case":  `{"spec":{"type":"loadbalancer"},"metadata":{"annotations":{"example.test/groups":"sg-0123456789abcdef0"}}}`,
		"service with no type":                 `{"metadata":{"annotations":{"example.test/groups":"sg-0123456789abcdef0"}}}`,
		"service whose type is a list":         `{"spec":{"type":["LoadBalancer"]},"metadata":{"annotations":{"example.test/groups":"sg-0123456789abcdef0"}}}`,
		"service whose type is named twice":    `{"spec":{"type":"ClusterIP","type":"LoadBalancer"},"metadata":{"annotations":{"example.test/groups":"sg-0123456789abcdef0"}}}`,
		"service that is an external name":     `{"spec":{"type":"ExternalName","externalName":"Db.Example.Test"}}`,
		"service that is the other value":      `{"spec":{"type":"Alias","externalName":"db.example.test"}}`,
		"service with a name and a type none":  `{"spec":{"type":"ClusterIP","externalName":"db.example.test"}}`,
		"service whose name is not text":       `{"spec":{"type":"ExternalName","externalName":5}}`,
		"service of one type and the other":    `{"spec":{"type":"LoadBalancer","externalName":"db.example.test"},"metadata":{"annotations":{"example.test/groups":"sg-0123456789abcdef0"}}}`,
		"pod whose first container is web":     `{"spec":{"containers":[{"name":"web","image":"r.example/repo/team:tag"}],"initContainers":[{"image":"r.example/repo/init:tag"},{"image":"r.example/repo/init:other"}]}}`,
		"pod whose first container is other":   `{"spec":{"containers":[{"name":"other","image":"r.example/repo/team:tag"},{"name":"web"}],"initContainers":[{"image":"r.example/repo/init:tag"}]}}`,
		"pod whose container has no name":      `{"spec":{"containers":[{"image":"r.example/repo/team:tag"}],"initContainers":[{"image":"r.example/repo/init:tag"}]}}`,
		"ingress of the web class":             `{"metadata":{"annotations":{"example.test/class":"web-tier"}},"spec":{"rules":[{"host":"a.example.test"},{"host":"b.example.test"}]}}`,
		"ingress of the class itself":          `{"metadata":{"annotations":{"example.test/class":"web"}},"spec":{"rules":[{"host":"a.example.test"}]}}`,
		"ingress of another class":             `{"metadata":{"annotations":{"example.test/class":"batch-web"}},"spec":{"rules":[{"host":"a.example.test"}]}}`,
		"ingress of a class that is too short": `{"metadata":{"annotations":{"example.test/class":"we"}},"spec":{"rules":[{"host":"a.example.test"}]}}`,
		"ingress of a class that is a number":  `{"metadata":{"annotations":{"example.test/class":5}},"spec":{"rules":[{"host":"a.example.test"}]}}`,
		"conditions that are all met":          `{"spec":{"providerID":"aws:///eu-west-1a/i-0a1b2c3d4e5f60718","type":"LoadBalancer","externalName":"db.example.test","csi":{"driver":"efs.csi.example.test","volumeHandle":"fs-0a1b2c3d:/data:fsap-0a1b2c3d4e5f60718"},"containers":[{"name":"web"}],"initContainers":[{"image":"r.example/repo/init:tag"}],"rules":[{"host":"a.example.test"}]},"metadata":{"annotations":{"example.test/groups":"sg-0123456789abcdef0","example.test/class":"web"}}}`,
		"conditions that fill the member":      `{"many":[` + strings.Join(many, ",") + `],"spec":{"providerID":"aws:///eu-west-1a/i-0a1b2c3d4e5f60718","type":"ExternalName","externalName":"db.example.test"}}`,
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

// The reader of the host and the extractor of the SDK read any body, whatever its shape, as one: the same keys in the same order, and the same values left out. The conditions of the fields are among what
// they read, and the seeds are the bodies of the table above, so that a run of the tests holds them to it and a run of the fuzzer goes on from them.
func FuzzKeysReadAsTheExtractorOfTheSDKReadsThem(f *testing.F) {
	table := link.Core()
	fields := equivalenceFields()
	sdk, err := link.NewExtractor(table, fields)
	require.NoError(f, err)
	reader, err := graphextract.NewKeyReader(table, fields, nil, nil)
	require.NoError(f, err)
	for _, body := range equivalenceBodies() {
		f.Add([]byte(body))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		if len(body) > 1<<18 {
			t.Skip()
		}
		drops := make(map[string]int)
		want := sdk.Extract(body, nil, func(drop link.Drop) { drops[drop.Kind+"|"+string(drop.Reason)]++ })

		var marks graphextract.KeyMarks
		got := reader.Read(body, nil, &marks)

		require.Len(t, got, len(want))
		for i := range want {
			require.Equal(t, graphhistory.Key{Kind: want[i].Kind, Value: want[i].Value, Relationship: want[i].Relationship}, got[i], "key %d of %s", i, body)
		}
		require.Equal(t, marksOf(drops).Counts(), marks.Counts(), "the values that were left out of %s", body)
	})
}

// The keys of a member are read through the Doc that its edges are read through, in the order the ingest reads them in or in the other, and the Doc is scanned for the paths of the conditions of the keys with
// the others. A condition is read there as the extractor of the SDK reads it, whether the path was already looked up for an edge or not.
func TestKeysWithConditionsReadThroughTheDocOfTheEdgesAsTheExtractorOfTheSDKReadsThem(t *testing.T) {
	table := link.Core()
	fields := equivalenceFields()
	sdk, err := link.NewExtractor(table, fields)
	require.NoError(t, err)
	keys, err := graphextract.NewKeyReader(table, fields, nil, nil)
	require.NoError(t, err)
	// The declarations of the edges read a path that a condition reads and a path that a key reads, so that what a lookup for an edge found is what the condition is read from.
	var reader graphextract.Reader
	for _, path := range []string{"spec.providerID", "spec.csi.driver", "spec.type", "spec.csi.volumeHandle"} {
		reader.Rules = append(reader.Rules, graphextract.NewRule(resourcev2.RelationshipDescriptor{
			Type: resourcev2.RelUses, TargetType: "target", Direction: resourcev2.EdgeOutgoing,
			Extractor: &resourcev2.RelationshipExtractor{Method: resourcev2.MethodFieldPath, FieldPath: path}, ScopeExtractors: nil,
		}, nil))
	}
	reader.Compile(fields)
	edgeOf := func(doc *graphextract.Doc) {
		for _, rule := range reader.Rules {
			graphextract.ReadDoc(rule.Descriptor, doc)
		}
	}
	var doc graphextract.Doc
	for name, body := range equivalenceBodies() {
		for _, edgesFirst := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, edges first %t", name, edgesFirst), func(t *testing.T) {
				drops := make(map[string]int)
				want := sdk.Extract([]byte(body), nil, func(drop link.Drop) { drops[drop.Kind+"|"+string(drop.Reason)]++ })

				reader.Scan(&doc, []byte(body))
				defer doc.Clear()
				if edgesFirst {
					edgeOf(&doc)
				}
				var marks graphextract.KeyMarks
				got := keys.ReadDoc(&doc, nil, &marks)
				if !edgesFirst {
					edgeOf(&doc)
				}

				require.Len(t, got, len(want))
				for i := range want {
					assert.Equal(t, graphhistory.Key{Kind: want[i].Kind, Value: want[i].Value, Relationship: want[i].Relationship}, got[i], "key %d", i)
				}
				assert.Equal(t, marksOf(drops).Counts(), marks.Counts(), "the values that were left out, by kind and reason")
			})
		}
	}
}

func TestKeysDetachArrayItemsAndPreserveMalformedInput(t *testing.T) {
	fields := []link.KeyField{{Kind: link.KindDNSName, Path: "a"}}
	keys, err := graphextract.NewKeyReader(link.Core(), fields, nil, nil)
	require.NoError(t, err)
	var reader graphextract.Reader
	reader.Compile(fields)
	var doc graphextract.Doc
	want := []graphhistory.Key{{Kind: link.KindDNSName, Value: "ok.test"}}
	for _, materialized := range []bool{false, true} {
		body := []byte(largeKeyArray(1 << 18))
		reader.Scan(&doc, body)
		var raw string
		if materialized {
			raw = doc.Get("a").Raw
		}
		var marks graphextract.KeyMarks
		got := keys.ReadDoc(&doc, nil, &marks)
		doc.Clear()
		clear(body)
		require.Equal(t, want, got)
		assert.Equal(t, 1, marks[graphextract.KeyMark{Kind: link.KindDNSName, Reason: graphextract.KeyTooLong}])
		if materialized {
			assert.NotSame(t, unsafe.StringData(raw[2:]), unsafe.StringData(got[0].Value), "one small accepted key must not pin the entire array")
		}
	}
	assert.Equal(t, want, keys.Read([]byte(`{"a":x"ok.test"}`), nil, nil))
}

func largeKeyArray(size int) string {
	return `{"a":["ok.test","` + strings.Repeat("x", size) + `"]}`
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

// docCase combines the paths from the edge, scope and key fixtures. Extra
// sets exercise paths sharing a prefix or a value, and # and a numeric
// index selecting the same element. Compare whole results, including the
// raw JSON, type, offsets and the distinction between missing and null.
type docCase struct {
	reader graphextract.Reader
	paths  []string
}

func docCases() []docCase {
	groups := [][]string{
		{"spec.owner", "spec.to", "spec.selector", "spec.podSelector", "spec.configs", "spec.envFrom", `meta.labels.acme\.test/group`, "spec.rules.#.paths.#.to|@flatten"},
		{"owner", "owners", "rules.#.paths.#.to|@flatten", `labels.acme\.test/owner`, "meta.zone", "placement.account", "account", "ref"},
		{"spec.nodeName", "spec.serviceAccountName", "spec.containers.#.image", "metadata.namespace", "metadata.ownerName", "metadata.ownerReferences.0.name"},
		{"spec.defaultBackend.service.name", "metadata.namespace", `metadata.annotations.alb\.ingress\.kubernetes\.io/security-groups`, `metadata.annotations.alb\.ingress\.kubernetes\.io/certificate-arn`, "status.loadBalancer.ingress.#.hostname", "spec.rules.#.host"},
		{`meta.annotations.example\.test/groups`, "status.certificates", "status.addresses.#.hostname", "spec.serial", "serials", "groups", "serial", "arn", "group", "token"},
		{"spec.groups.#.names|@flatten", "spec.groups.#.names", "spec.groups.0.names", "spec.groups", "spec.config", "spec.pod", "spec.twin", "spec.other", "status.pods", "status.podNames"},
		{"spec.volumes.0.configMap.name", "spec.template.spec.volumes.#.configMap.name", "spec.pods", "spec.nodeSelector", "spec.services", "spec.instance", "spec.token", "metadata.name", `metadata.annotations.eks\.amazonaws\.com/role-arn`},
		{"name", "link", "target", "targetNamespace", "candidateNamespace", "selector", "uses", "a", "b", "id", "refs", "index"},
		{"a.#.v", "a.0.v", "a.01.v", "a.#.v.#.x", "a.#.v.#.x|@flatten", "a.#.v.0.x", "a.0.v.#.x", `a.\#.v`, `a.\0.v`, `a.#.a\.b`, `a.\*.q\?`, `a.x\\y`, `a.\"`, "a.\U0001D11E"},
		{"#.v", "0.v", "#.v.#.x", "0.v.0.x", "1.v.#.x", "#", "#.#", "a.#.#", "a.#.0"},
		{`a.#(kind=="ReplicaSet").name`, `a.#(kind=="Deployment").name`, "a.0.name", "a.#.name", "a.#.kind", "a.#"},
	}
	var cases []docCase
	for _, paths := range groups {
		cases = append(cases, compileCase(paths...))
	}
	return cases
}

func compileCase(paths ...string) docCase {
	var reader graphextract.Reader
	for _, path := range paths {
		d := resourcev2.RelationshipDescriptor{
			Type: resourcev2.RelUses, TargetType: "target", Direction: resourcev2.EdgeOutgoing,
			Extractor:       &resourcev2.RelationshipExtractor{Method: resourcev2.MethodFieldPath, FieldPath: path},
			ScopeExtractors: []resourcev2.ScopeExtractor{{Dimension: "zone", FieldPath: "meta.zone"}},
		}
		reader.Rules = append(reader.Rules, graphextract.NewRule(d, []string{"zone"}))
	}
	keys := equivalenceFields()
	reader.Compile(keys)
	paths = append(paths, "meta.zone")
	for _, field := range keys {
		paths = append(paths, field.Path)
		if field.When != nil {
			paths = append(paths, field.When.Path)
		}
	}
	return docCase{reader: reader, paths: paths}
}

func compareDoc(t *testing.T, doc *graphextract.Doc, cases []docCase, body []byte) {
	t.Helper()
	for _, tc := range cases {
		tc.reader.Scan(doc, body)
		for _, path := range tc.paths {
			want := gjson.GetBytes(body, path)
			for range 2 {
				got := doc.Get(path)
				// gjson accepts NaN on malformed inputs. NaN != NaN.
				if math.IsNaN(want.Num) && math.IsNaN(got.Num) {
					got.Num = 0
					check := want
					check.Num = 0
					require.Equal(t, check, got)
				} else if !reflect.DeepEqual(want, got) {
					t.Fatalf("path %q in %s: got %#v; want %#v", path, body, got, want)
				}
			}
		}
	}
}

func docSamples() []string {
	return []string{
		`{"meta":{"zone":"a","labels":{"acme.test/group":"g9"}},"spec":{"rules":[{"paths":[{"to":"g2"},{"to":"g1"}]},{"paths":[{"to":"g1"}]}]}}`,
		`{"rules":[{"paths":[{"to":"a"},{"to":"b"}]},{"paths":[{"to":"c"}]}],"labels":{"acme.test/owner":"g1"}}`,
		`{"spec":{"groups":[{"names":[ "a",  "b" ]},{"names":[]},{},{"names":null},{"names":["c",["d"]]}]}}`,
		`{"spec":{"nodeName":null,"nodeName":"wrong"},"spec":{"nodeName":"wrong","serviceAccountName":"ok"},"metadata":{"namespace":"a"}}`,
		`{"\u0061":[{"v":null,"v":3},{"v":[ {"x":1.1e+10}, {"x":true}, {"x":{"a":1}} ]},{"v":false},{"v":[]},{"a\u002eb":"foo\"bar"}]}`,
		`{"a":{"#":{"v":1},"0":{"v":2},"*":{"q?":3},"x\\y":4,"\"":5,"\ud834\udd1e":6}}`,
		`{"a":[],"a":[{"v":"wrong"}],"b":{"inside":"\\","noise":"\"}]," }}`,
		`[{"v":[{"x":"first"},{"x":7}]},{"v":[{"x":null}]},null]`,
		`{"a":[{"name":"first","kind":"Repl\u0069caSet","kind":"Deployment"},{"kind":"Deployment","name":null},{"kind":"ReplicaSet","name":"second"}]}`,
		`{"a":[{"kind":"Deployment"},{"name":"second","kind":"Deployment"},{"kind":0,"name":42}]}`,
		`{"a":["[]","[null]","[{}]",{"v":"[]"}],"spec":{"groups":[{"names":[[["nested"]]]}]}}`,
	}
}

func pathSeeds(siblingBytes int) []struct{ path, body string } {
	return []struct{ path, body string }{
		{`a.#(0=="foo").1`, `{"a":[["foo","bar"]]}`},
		{`a.#(kind=="ReplicaSet").name.x`, `{"a":[{"kind":"ReplicaSet"}],"a":[{"kind":"ReplicaSet","name":{"x":"bad"}}]}`},
		{`a.#.*`, `{"a":"[]","a":[{"v":"good"}]}`},
		{`a...b`, `{"a":{"":{"":{"b":"ok"}}}}`},
		{`a.!true`, `{"a":{"!true":"ok"}}`},
		{`a.#.v.#|@flatten`, `{"a":[{"v":{"#":["x"]}}]}`},
		{`a`, `{"a":x"ok.test"}`},
		{`a`, `{"a":"ok.test","b":not-json}`},
		{`a.@dig:x`, `{"a":` + strings.Repeat(`{"b":`, 128) + `{"x":1}` + strings.Repeat("}", 129)},
		{`a.#.v.#`, `{"a":[{"v":[]}]}`},
		{`a.#.v.#`, `{"a":[ {"v":[0]}, {"v":[]}, {"v":{"#":2}}]}`},
		{`a`, largeKeyArray(siblingBytes)},
	}
}

// Keep both a literal (so the fuzzer can discover syntax we didn't
// anticipate) and a composition of steps from inside and outside the
// compiled grammar, biased towards the duplicated fields in our bodies.
func generatedCase(literal string) docCase {
	steps := [...]string{"v", "x", "name", "0", "#", `a\.b`, `\#`, `\0`, `\*`, "kind", "01", "", "!true", "*", "@this", `#(kind=="ReplicaSet")`}
	var suffix strings.Builder
	for i := 0; i < min(len(literal), 6); i++ {
		if i > 0 {
			suffix.WriteByte('.')
		}
		suffix.WriteString(steps[int(literal[i])%len(steps)])
	}
	path := suffix.String()
	return compileCase(literal, path, "a."+path, "a.#."+path, "a.0."+path, "a.#."+path+"|@flatten")
}

func TestExtractDocMatchesGJSON(t *testing.T) {
	cases := docCases()
	var doc graphextract.Doc
	for _, body := range equivalenceBodies() {
		compareDoc(t, &doc, cases, []byte(body))
	}
	for _, body := range docSamples() {
		compareDoc(t, &doc, cases, []byte(body))
	}
	for _, seed := range pathSeeds(1 << 18) {
		compareDoc(t, &doc, []docCase{generatedCase(seed.path)}, []byte(seed.body))
	}
	// Write JSON directly to preserve duplicate keys, escapes and whitespace.
	random := rand.New(rand.NewPCG(1234, 5678))
	values := []string{`null`, `true`, `false`, `-3.5e2`, `"a"`, `"s\u0067"`, `""`, `{"x":"foo"}`, `[]`, `[{"x":"y"}]`, `[null, 3]`, `[[[["z"]]]]`}
	value := func() string { return values[random.IntN(len(values))] }
	cases = append(cases, docCase{})
	for range 250 {
		var items []string
		for range random.IntN(8) {
			items = append(items, fmt.Sprintf(`{"v":%s, "v":%s, "names":%s, "a.b":%s, "name":%s}`, value(), value(), value(), value(), value()))
		}
		array := "[ " + strings.Join(items, ", ") + " ]"
		body := fmt.Sprintf(`{"a":%s,"a":%s,"spec":{"groups":%s,"host":%s},"status":{"hosts":%s},"meta":{"zone":%s}}`, value(), array, array, value(), array, value())
		var bits [6]byte
		for i := range bits {
			bits[i] = byte(random.IntN(256))
		}
		cases[len(cases)-1] = generatedCase(string(bits[:1+random.IntN(len(bits))]))
		compareDoc(t, &doc, cases, []byte(body))
		compareDoc(t, &doc, cases, []byte(array))
	}
}

func TestExtractCanonicalKeysAcrossMembers(t *testing.T) {
	fields := equivalenceFields()
	sdk, err := link.NewExtractor(link.Core(), fields)
	require.NoError(t, err)
	keys, err := graphextract.NewKeyReader(link.Core(), fields, nil, nil)
	require.NoError(t, err)
	var reader graphextract.Reader
	reader.Compile(fields)
	var doc graphextract.Doc
	for _, text := range []string{
		"r.test/shop/web", "r.test/shop/web:tag", "r.test/shop/web:new", "r.test/shop/web:tag/other",
		"r.test/shop/web:tag@bad", "r.test/shop/web:tag:other", "r.test/shop/web:" + strings.Repeat("x", 1024),
		"localhost:5000/web", "localhost:5000/web:tag", "r.test//bad", "quay.io/ab/_.12", "nginx",
		"example.test", "example.test", "a.-web.test", "a.test-", "www.ü.test", "a..test", "a.123",
	} {
		body := []byte(fmt.Sprintf(`{"spec":{"containers":[{"image":%q}],"host":%q}}`, text, text))
		reader.ScanValid(&doc, body)
		drops := make(map[string]int)
		want := sdk.Extract(body, nil, func(drop link.Drop) { drops[drop.Kind+"|"+string(drop.Reason)]++ })
		var marks graphextract.KeyMarks
		got := keys.ReadDoc(&doc, nil, &marks)
		doc.Clear()
		clear(body)
		require.Len(t, got, len(want), text)
		for i, key := range want {
			require.Equal(t, graphhistory.Key{Kind: key.Kind, Value: key.Value, Relationship: key.Relationship}, got[i], text)
		}
		require.Equal(t, marksOf(drops).Counts(), marks.Counts(), text)
	}
}

func FuzzExtractDoc(f *testing.F) {
	for _, sample := range docSamples() {
		f.Add("a.#.v", []byte(sample))
	}
	// The full 256 KiB sibling is exercised in the differential and key
	// retention tests. Keep the mutation/minimization corpus small.
	for _, seed := range pathSeeds(64) {
		f.Add(seed.path, []byte(seed.body))
	}
	cases := docCases()
	f.Fuzz(func(t *testing.T, path string, body []byte) {
		// Keep the reference evaluator bounded, including on nested
		// expressions that a plugin could not admit.
		if len(path) > 256 || len(body) > 1<<20 || strings.Count(path, "@") > 1 || strings.Count(path, "#") > 8 {
			t.Skip()
		}
		var doc graphextract.Doc
		compareDoc(t, &doc, cases, body)
		compareDoc(t, &doc, []docCase{generatedCase(path)}, body)
	})
}
