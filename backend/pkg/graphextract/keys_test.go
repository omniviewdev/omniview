package graphextract

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	groupOne = "sg-0123456789abcdef0"
	groupTwo = "sg-0fedcba9876543210"
	serialOf = "acme.serial"
)

// acmeTable is the kinds a plugin named acme reads: the core kinds and one kind of its own.
func acmeTable(t testing.TB) *link.Table {
	t.Helper()
	table, err := link.Declarations{Owner: "acme", Kinds: []link.KindSpec{
		{Name: serialOf, Form: link.FormExact, Prefix: "", Cardinality: link.Exclusive, Strength: link.Strong},
	}}.Table()
	require.NoError(t, err)
	return table
}

func readerOf(t testing.TB, sensitive []string, hasher KeyHasher, fields ...link.KeyField) *KeyReader {
	t.Helper()
	reader, err := NewKeyReader(acmeTable(t), fields, sensitive, hasher)
	require.NoError(t, err)
	return reader
}

// recordingHasher hashes a value as the string a test can tell from the value, and notes what it was asked.
type recordingHasher struct {
	mu    sync.Mutex
	asked []string
	none  bool
}

func (h *recordingHasher) Hash(kind, value string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked = append(h.asked, kind)
	if h.none {
		return "", false
	}
	return "h1:" + kind + ":" + fmt.Sprintf("%x", len(value)), true
}

func TestKeysReadAListInOneFieldAndAListPathInTheOrderOfTheFields(t *testing.T) {
	reader := readerOf(t, nil, nil,
		link.KeyField{Kind: link.KindAWSVPCID, Path: `meta.annotations.example\.test/groups`, Split: ",", Relationship: "uses"},
		link.KeyField{Kind: link.KindAWSARN, Path: "status.certificates", Split: "", Relationship: "uses"},
		link.KeyField{Kind: link.KindAWSELBDNS, Path: "status.addresses.#.hostname", Split: "", Relationship: "uses"},
		link.KeyField{Kind: serialOf, Path: "spec.serial", Split: "", Relationship: ""},
	)
	body := `{"meta":{"annotations":{"example.test/groups":"` + groupOne + ", " + groupTwo + `"}},` +
		`"status":{"certificates":["arn:aws:acm:eu-west-1:111122223333:certificate/one","arn:aws:acm:eu-west-1:111122223333:certificate/two"],` +
		`"addresses":[{"hostname":"k8s-shared-0a1b2c3d4e-1234567890.eu-west-1.elb.amazonaws.com"},{"hostname":""},{"ip":"10.0.0.1"}]},"spec":{"serial":"sn-0001"}}`

	var marks KeyMarks
	keys := reader.Read([]byte(body), nil, &marks)

	assert.Equal(t, []graphhistory.Key{
		{Kind: link.KindAWSVPCID, Value: groupOne, Relationship: "uses"},
		{Kind: link.KindAWSVPCID, Value: groupTwo, Relationship: "uses"},
		{Kind: link.KindAWSARN, Value: "arn:aws:acm:eu-west-1:111122223333:certificate/one", Relationship: "uses"},
		{Kind: link.KindAWSARN, Value: "arn:aws:acm:eu-west-1:111122223333:certificate/two", Relationship: "uses"},
		{Kind: link.KindAWSELBDNS, Value: "k8s-shared-0a1b2c3d4e-1234567890.eu-west-1.elb.amazonaws.com", Relationship: "uses"},
		{Kind: serialOf, Value: "sn-0001", Relationship: ""},
	}, keys, "a reference names its relationship and a key that the resource holds names none")
	assert.Empty(t, marks, "every value was a key")
	for _, key := range keys {
		assert.NoError(t, key.Validate(), "a key the reader makes is one the history takes")
	}
}

func TestKeysAppendToWhatTheCallerHoldsAndCapTheMemberNotTheCaller(t *testing.T) {
	reader := readerOf(t, nil, nil, link.KeyField{Kind: serialOf, Path: "serials", Split: "", Relationship: ""})
	var serials []string
	for i := range graphhistory.MaxKeys + 8 {
		serials = append(serials, fmt.Sprintf(`"sn-%04d"`, i))
	}
	body := []byte(`{"serials":[` + strings.Join(serials, ",") + `]}`)

	var marks KeyMarks
	keys := reader.Read(body, []graphhistory.Key{{Kind: "kept", Value: "earlier", Relationship: ""}}, &marks)

	require.Len(t, keys, 1+graphhistory.MaxKeys, "the caller's keys stay and the member holds at most the bound of the history")
	assert.Equal(t, graphhistory.Key{Kind: "kept", Value: "earlier", Relationship: ""}, keys[0])
	assert.Equal(t, KeyMarks{{Kind: serialOf, Reason: KeyOverCap}: 8}, marks, "the values over the bound are counted, by kind")
}

func TestKeysCountWhatIsNoKeyByKindAndReasonAndNameNoValue(t *testing.T) {
	reader := readerOf(t, nil, nil,
		link.KeyField{Kind: link.KindAWSVPCID, Path: "groups", Split: ",", Relationship: "uses"},
		link.KeyField{Kind: serialOf, Path: "serial", Split: "", Relationship: ""},
		link.KeyField{Kind: link.KindAWSARN, Path: "arn", Split: "", Relationship: ""},
	)
	tooLong := strings.Repeat("x", graphhistory.MaxKeyValueBytes+1)
	body := `{"groups":"` + groupOne + `, a-name-not-an-identifier, ` + groupTwo + `","serial":"` + tooLong + `","arn":7}`

	var marks KeyMarks
	keys := reader.Read([]byte(body), nil, &marks)

	assert.Equal(t, []graphhistory.Key{
		{Kind: link.KindAWSVPCID, Value: groupOne, Relationship: "uses"},
		{Kind: link.KindAWSVPCID, Value: groupTwo, Relationship: "uses"},
	}, keys)
	assert.Equal(t, KeyMarks{
		{Kind: link.KindAWSVPCID, Reason: KeyUnresolved}: 1,
		{Kind: serialOf, Reason: KeyTooLong}:             1,
		{Kind: link.KindAWSARN, Reason: KeyNotText}:      1,
	}, marks)
	assert.Equal(t, 3, marks.Total())
	counts := marks.Counts()
	require.Len(t, counts, 3)
	assert.Equal(t, serialOf, counts[0].Kind, "the counts come in the order of kind")
	assert.Equal(t, link.KindAWSARN, counts[1].Kind)
	for _, count := range counts {
		assert.NotContains(t, fmt.Sprint(count), "a-name-not-an-identifier", "a mark carries no part of a value")
		assert.NotContains(t, fmt.Sprint(count), tooLong)
	}
}

func TestKeysStoreASensitiveKindAsTheHashAndNeverAsThePlainValue(t *testing.T) {
	hasher := new(recordingHasher)
	reader := readerOf(t, []string{serialOf}, hasher,
		link.KeyField{Kind: serialOf, Path: "serial", Split: "", Relationship: ""},
		link.KeyField{Kind: link.KindAWSVPCID, Path: "group", Split: "", Relationship: "uses"},
	)
	body := []byte(`{"serial":"sn-secret-0001","group":"` + groupOne + `"}`)

	keys := reader.Read(body, nil, nil)

	require.Len(t, keys, 2)
	assert.Equal(t, graphhistory.Key{Kind: serialOf, Value: "h1:" + serialOf + ":" + fmt.Sprintf("%x", len("sn-secret-0001")), Relationship: ""}, keys[0], "the value of a sensitive kind is the hash")
	assert.Equal(t, graphhistory.Key{Kind: link.KindAWSVPCID, Value: groupOne, Relationship: "uses"}, keys[1], "a kind that is not sensitive is as it was")
	assert.Equal(t, []string{serialOf}, hasher.asked, "only a sensitive kind is hashed")
	assert.True(t, reader.Sensitive(serialOf))
	assert.False(t, reader.Sensitive(link.KindAWSVPCID))
	for _, key := range keys {
		assert.NotContains(t, fmt.Sprint(key), "sn-secret-0001")
	}
}

func TestKeysPublicMemoDoesNotBypassAnotherReadersPolicy(t *testing.T) {
	field := link.KeyField{Kind: serialOf, Path: "serial", Split: ",", Relationship: ""}
	public := readerOf(t, nil, nil, field)
	hasher := new(recordingHasher)
	private := readerOf(t, []string{serialOf}, hasher, field)
	var edges Reader
	edges.Compile([]link.KeyField{field})
	var doc Doc
	edges.ScanValid(&doc, []byte(`{"serial":"sn-1, sn-2"}`))
	first := public.ReadDoc(&doc, nil, nil)
	require.Len(t, first, 2)
	first[1].Value = "changed by caller"

	body := []byte(`{"serial":"sn-2"}`)
	edges.ScanValid(&doc, body)
	again := public.ReadDoc(&doc, nil, nil)
	secret := private.ReadDoc(&doc, nil, nil)
	hasher.none = true
	var marks KeyMarks
	assert.Empty(t, private.ReadDoc(&doc, nil, &marks))
	doc.Clear()
	clear(body)
	assert.Equal(t, []graphhistory.Key{{Kind: serialOf, Value: "sn-2", Relationship: ""}}, again)
	assert.Equal(t, []graphhistory.Key{{Kind: serialOf, Value: "h1:" + serialOf + ":4", Relationship: ""}}, secret)
	assert.Equal(t, KeyMarks{{Kind: serialOf, Reason: KeyWithheld}: 1}, marks)
}

func TestKeysLeaveASensitiveKindOutAndSayWhenThereIsNoKeyToHashWith(t *testing.T) {
	fields := []link.KeyField{
		{Kind: serialOf, Path: "serial", Split: "", Relationship: ""},
		{Kind: link.KindAWSVPCID, Path: "group", Split: "", Relationship: "uses"},
	}
	body := []byte(`{"serial":"sn-secret-0001","group":"` + groupOne + `"}`)

	for name, hasher := range map[string]KeyHasher{"no hasher": nil, "a custody that has no key": &recordingHasher{none: true}} {
		t.Run(name, func(t *testing.T) {
			var marks KeyMarks
			keys := readerOf(t, []string{serialOf}, hasher, fields...).Read(body, nil, &marks)

			assert.Equal(t, []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupOne, Relationship: "uses"}}, keys, "no plain value is sent in its place")
			assert.Equal(t, KeyMarks{{Kind: serialOf, Reason: KeyWithheld}: 1}, marks, "the coverage says the kind was withheld")
			assert.NotContains(t, fmt.Sprint(keys, marks), "sn-secret-0001")
		})
	}
}

// A field with a condition is read only for a member that meets it. A member that does not gives no key of the field and leaves nothing out: the values the field names are not read, so none is one that its kind
// refuses. The values here are one that no key is made of, one that is not text and one that is too long, and each is counted when the condition is met.
func TestKeysAFieldWhoseConditionIsNotMetReadsNothingAndLeavesNothingOut(t *testing.T) {
	reader := readerOf(t, nil, nil, link.KeyField{
		Kind: link.KindAWSVPCID, Path: "spec.groups", Split: "", Relationship: "uses", When: &link.KeyCondition{Path: "spec.type", Values: []string{"balanced"}, Prefix: false},
	})
	tooLong := strings.Repeat("x", graphhistory.MaxKeyValueBytes+1)
	groups := `"groups":["` + groupOne + `","web",7,"` + tooLong + `"]`
	counted := KeyMarks{
		{Kind: link.KindAWSVPCID, Reason: KeyUnresolved}: 1, {Kind: link.KindAWSVPCID, Reason: KeyNotText}: 1, {Kind: link.KindAWSVPCID, Reason: KeyTooLong}: 1,
	}
	for name, test := range map[string]struct {
		spec string
		met  bool
	}{
		"a text that is one of the values":          {spec: `"type":"balanced"`, met: true},
		"a text with an escape that is one of them": {spec: `"type":"bal\u0061nced"`, met: true},
		"another text":                {spec: `"type":"plain"`, met: false},
		"a text of another case":      {spec: `"type":"Balanced"`, met: false},
		"a text that begins with one": {spec: `"type":"balanced-2"`, met: false},
		"nothing":                     {spec: `"other":"balanced"`, met: false},
		"null":                        {spec: `"type":null`, met: false},
		"a number":                    {spec: `"type":7`, met: false},
		"a flag":                      {spec: `"type":true`, met: false},
		"a list":                      {spec: `"type":["balanced"]`, met: false},
		"an object":                   {spec: `"type":{"name":"balanced"}`, met: false},
	} {
		t.Run(name, func(t *testing.T) {
			var marks KeyMarks
			keys := reader.Read([]byte(`{"spec":{`+test.spec+`,`+groups+`}}`), nil, &marks)

			if test.met {
				assert.Equal(t, []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: groupOne, Relationship: "uses"}}, keys)
				assert.Equal(t, counted, marks, "what the field names is read, and what is no key is counted")
				return
			}
			assert.Empty(t, keys)
			assert.Empty(t, marks, "a field that is not read counts nothing")
		})
	}
}

// A condition with a prefix is met by a text that begins with a value, and a condition with none by a text that is one: two fields that differ only in the comparison, or in the values, or in the path of their
// condition, do not share what a member says of one of them.
func TestKeysFieldsWhoseConditionsDifferAreNotReadAsOneCondition(t *testing.T) {
	field := func(relationship string, when link.KeyCondition) link.KeyField {
		return link.KeyField{Kind: link.KindDNSName, Path: "handle", Split: "", Relationship: relationship, When: &when}
	}
	reader := readerOf(t, nil, nil,
		field("uses", link.KeyCondition{Path: "driver", Values: []string{"ebs"}, Prefix: false}),
		field("exposes", link.KeyCondition{Path: "driver", Values: []string{"ebs"}, Prefix: true}),
		field("runs_on", link.KeyCondition{Path: "driver", Values: []string{"ebs", "efs"}, Prefix: false}),
		field("backed_by", link.KeyCondition{Path: "kind", Values: []string{"ebs"}, Prefix: false}),
		field("manages", link.KeyCondition{Path: "driver", Values: []string{"ebs"}, Prefix: false}),
	)
	read := func(body string) []string {
		var relationships []string
		for _, key := range reader.Read([]byte(body), nil, nil) {
			relationships = append(relationships, key.Relationship)
		}
		return relationships
	}

	assert.Equal(t, []string{"uses", "exposes", "runs_on", "manages"}, read(`{"handle":"db.example.test","driver":"ebs"}`),
		"a text that is a value meets every condition of that path that lists it, and the one that has the first's condition is met as it is")
	assert.Equal(t, []string{"exposes"}, read(`{"handle":"db.example.test","driver":"ebs-gp3"}`), "only the condition with a prefix is met by a text that begins with the value")
	assert.Equal(t, []string{"runs_on"}, read(`{"handle":"db.example.test","driver":"efs"}`), "a condition that lists a value the other does not is met alone")
	assert.Equal(t, []string{"backed_by"}, read(`{"handle":"db.example.test","kind":"ebs"}`), "a condition of another path is met by that path alone")
	assert.Empty(t, read(`{"handle":"db.example.test","driver":"other"}`))
}

// The path of a condition is one of the paths that a member is scanned for, with the paths of its fields: the Doc that the edges of the member are read through is scanned for it too, and no condition is read by
// a lookup of its own, which would scan the member a second time.
func TestKeysAConditionIsReadInTheScanOfTheMemberAndNotInASecondOne(t *testing.T) {
	fields := []link.KeyField{
		{Kind: link.KindAWSEBSVolume, Path: "spec.csi.volumeHandle", Split: "", Relationship: "backed_by", When: &link.KeyCondition{Path: "spec.csi.driver", Values: []string{"ebs.csi.example.test"}, Prefix: false}},
		{Kind: link.KindAWSEC2Instance, Path: "spec.providerID", Split: "", Relationship: "runs_on", When: &link.KeyCondition{Path: "spec.providerID", Values: []string{"aws://"}, Prefix: true}},
	}
	body := []byte(`{"spec":{"providerID":"aws:///eu-west-1a/i-0a1b2c3d4e5f60718","csi":{"volumeHandle":"vol-0a1b2c3d4e5f60718","driver":"ebs.csi.example.test"}}}`)
	want := []graphhistory.Key{
		{Kind: link.KindAWSEBSVolume, Value: "vol-0a1b2c3d4e5f60718", Relationship: "backed_by"},
		{Kind: link.KindAWSEC2Instance, Value: "i-0a1b2c3d4e5f60718", Relationship: "runs_on"},
	}
	reader := readerOf(t, nil, nil, fields...)

	t.Run("a Doc of the keys alone", func(t *testing.T) {
		doc := NewDoc(body)

		assert.Equal(t, want, reader.ReadDoc(&doc, nil, nil))
		assert.Empty(t, doc.extras, "every path was looked up in the scan of the member")
	})
	t.Run("the Doc of the edges", func(t *testing.T) {
		var edges Reader
		edges.Rules = []Rule{NewRule(resourcev2.RelationshipDescriptor{
			Type: resourcev2.RelUses, TargetType: "target", Direction: resourcev2.EdgeOutgoing,
			Extractor: &resourcev2.RelationshipExtractor{Method: resourcev2.MethodFieldPath, FieldPath: "spec.nodeName"}, ScopeExtractors: nil,
		}, nil)}
		edges.Compile(fields)
		var doc Doc
		edges.ScanValid(&doc, body)

		assert.Equal(t, want, reader.ReadDoc(&doc, nil, nil))
		assert.Empty(t, doc.extras, "the Doc of the edges was scanned for the paths of the conditions as well")
	})
}

// A walk reuses one Doc for the members it reads, and the Doc keeps a memo of the values it made keys of. A member says what it says of a condition for itself: a member that does not meet it reads nothing,
// whatever an earlier member read from the same path.
func TestKeysAMemberOfAReusedDocSaysWhatItSaysOfAConditionForItself(t *testing.T) {
	fields := []link.KeyField{{Kind: link.KindDNSName, Path: "spec.name", Split: "", Relationship: "exposes", When: &link.KeyCondition{Path: "spec.type", Values: []string{"alias"}, Prefix: false}}}
	var edges Reader
	edges.Compile(fields)
	reader := readerOf(t, nil, nil, fields...)
	var doc Doc
	want := []graphhistory.Key{{Kind: link.KindDNSName, Value: "db.example.test", Relationship: "exposes"}}
	for i, test := range []struct {
		spec string
		keys []graphhistory.Key
	}{
		{spec: `"type":"alias","name":"db.example.test"`, keys: want},
		{spec: `"type":"plain","name":"db.example.test"`, keys: nil},
		{spec: `"name":"db.example.test"`, keys: nil},
		{spec: `"type":"alias","name":"db.example.test"`, keys: want},
		{spec: `"type":"alias","name":"db.example.test"`, keys: want},
	} {
		edges.ScanValid(&doc, []byte(`{"spec":{`+test.spec+`}}`))
		assert.Equal(t, test.keys, reader.ReadDoc(&doc, nil, nil), "member %d", i)
		doc.Clear()
	}
}

// A reader keeps its own copy of the conditions of the fields it was made from: the declarations belong to the catalog that a plan holds, and a reader that read a condition through them would change with them.
func TestKeysAReaderKeepsItsOwnCopyOfTheConditionsOfItsFields(t *testing.T) {
	when := &link.KeyCondition{Path: "spec.type", Values: []string{"balanced"}, Prefix: false}
	reader := readerOf(t, nil, nil, link.KeyField{Kind: serialOf, Path: "serial", Split: "", Relationship: "", When: when})

	when.Values[0] = "plain"

	assert.Len(t, reader.Read([]byte(`{"spec":{"type":"balanced"},"serial":"sn-0001"}`), nil, nil), 1)
	assert.Empty(t, reader.Read([]byte(`{"spec":{"type":"plain"},"serial":"sn-0001"}`), nil, nil))
}

func TestKeysMergeTheMarksOfManyReads(t *testing.T) {
	var total KeyMarks
	total.Merge(nil)
	assert.Nil(t, total, "nothing merged allocates nothing")
	total.Merge(KeyMarks{{Kind: serialOf, Reason: KeyUnresolved}: 2})
	total.Merge(KeyMarks{{Kind: serialOf, Reason: KeyUnresolved}: 3, {Kind: "", Reason: KeyUnread}: 1})
	assert.Equal(t, KeyMarks{{Kind: serialOf, Reason: KeyUnresolved}: 5, {Kind: "", Reason: KeyUnread}: 1}, total)
}

func TestKeysRefuseAFieldTheSDKRefuses(t *testing.T) {
	_, err := NewKeyReader(acmeTable(t), []link.KeyField{{Kind: "other.serial", Path: "serial", Split: "", Relationship: ""}}, nil, nil)
	require.ErrorIs(t, err, link.ErrInvalid, "a kind that nobody declared is no key")
	_, err = NewKeyReader(acmeTable(t), []link.KeyField{{Kind: serialOf, Path: "a.*", Split: "", Relationship: ""}}, nil, nil)
	require.ErrorIs(t, err, link.ErrInvalid, "a path that reads more than a place is no key")
}

func TestKeysReadAreTheSameWhenManyReadersReadAtOnce(t *testing.T) {
	reader := readerOf(t, nil, nil, link.KeyField{Kind: link.KindAWSVPCID, Path: "groups", Split: ",", Relationship: "uses"})
	body := []byte(`{"groups":"` + groupOne + "," + groupTwo + `,not-an-id"}`)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				var marks KeyMarks
				assert.Len(t, reader.Read(body, nil, &marks), 2)
				assert.Equal(t, 1, marks.Total())
			}
		}()
	}
	wg.Wait()
}

func catalogOf(provider string, kinds []link.KindSpec, fields ...link.KeyField) resourcev2.Catalog {
	return resourcev2.Catalog{Provider: provider, KeyKinds: kinds, Types: []resourcev2.ResourceType{{Type: "widgets", Keys: fields}}}
}

// A catalog whose key declares a condition is admitted: the host reads it, so it takes a catalog of a plugin that declares one. What is no condition is refused when the catalog is admitted, and not when the first
// member is read, and the refusal names the type.
func TestAdmitKeysTakesAConditionAndTheSDKRefusesWhatIsNoCondition(t *testing.T) {
	field := func(when link.KeyCondition) link.KeyField {
		return link.KeyField{Kind: link.KindAWSVPCID, Path: "spec.groups", Split: ",", Relationship: "uses", When: &when}
	}
	met := link.KeyCondition{Path: "spec.type", Values: []string{"balanced"}, Prefix: false}

	valid := catalogOf("acme", nil, field(met))
	require.NoError(t, resourcev2.ValidateKeys(valid))
	assert.NoError(t, AdmitKeys("acme", valid), "a condition says nothing of the kinds and relations that AdmitKeys holds to the name of a plugin")
	_, err := NewKeyReader(link.Core(), valid.Types[0].Keys, nil, nil)
	require.NoError(t, err, "and the reader of the type can be made from it")

	for name, bad := range map[string]link.KeyCondition{
		"a path that reads every element": {Path: "spec.items.#.type", Values: []string{"balanced"}, Prefix: false},
		"a path that is a query":          {Path: `spec.items.#(type=="a").name`, Values: []string{"balanced"}, Prefix: false},
		"no path":                         {Path: "", Values: []string{"balanced"}, Prefix: false},
		"no value":                        {Path: "spec.type", Values: nil, Prefix: false},
		"a value that is empty":           {Path: "spec.type", Values: []string{""}, Prefix: false},
		"too many values":                 {Path: "spec.type", Values: []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"}, Prefix: false},
		"a value that is too long":        {Path: "spec.type", Values: []string{strings.Repeat("v", link.MaxConditionValueBytes+1)}, Prefix: false},
	} {
		refused := catalogOf("acme", nil, field(bad))
		err = resourcev2.ValidateKeys(refused)
		require.Error(t, err, name)
		assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), name)
		assert.Contains(t, err.Error(), "widgets", "%s: the refusal names the type", name)
		_, err = NewKeyReader(link.Core(), refused.Types[0].Keys, nil, nil)
		require.ErrorIs(t, err, link.ErrInvalid, "%s: no reader is made of it", name)
	}
}

func TestAdmitKeysHoldsAPluginsKindsAndRelationsToTheNameTheHostKnowsItBy(t *testing.T) {
	own := link.KindSpec{Name: serialOf, Form: link.FormExact, Prefix: "", Cardinality: link.Exclusive, Strength: link.Strong}
	foreign := link.KindSpec{Name: "victim.serial", Form: link.FormExact, Prefix: "", Cardinality: link.Exclusive, Strength: link.Strong}
	reference := func(relationship string) link.KeyField {
		return link.KeyField{Kind: link.KindAWSVPCID, Path: "group", Split: "", Relationship: relationship}
	}

	assert.NoError(t, AdmitKeys("acme", catalogOf("acme", []link.KindSpec{own}, reference("uses"), reference("acme.guards"))), "its own kind and its own relation")
	assert.NoError(t, AdmitKeys("acme", resourcev2.Catalog{Provider: "acme"}), "a catalog with no declaration of keys")

	// The SDK holds the kinds a catalog adds to the name the catalog says. A plugin that says it is another is held to the name the host knows it by.
	assert.NoError(t, resourcev2.ValidateKeys(catalogOf("victim", []link.KindSpec{foreign})), "the SDK takes a kind under the name the catalog says")
	require.Error(t, AdmitKeys("acme", catalogOf("victim", []link.KindSpec{foreign})), "the host does not")

	require.Error(t, AdmitKeys("acme", catalogOf("acme", []link.KindSpec{own}, reference("victim.guards"))), "a relation that another plugin names is none of this plugin's to give meaning to")
	err := AdmitKeys("acme", catalogOf("acme", nil, reference("victim.guards")))
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "victim", "the refusal names no part of what the catalog said")
}
