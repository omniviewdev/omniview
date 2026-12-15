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
