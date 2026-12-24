package plugin

import (
	"encoding/binary"
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
)

// The record of a connection's bindings with a pin (credential_binding_records.go), and what a host that is older than the pin makes of it.

// legacyEncodeBindingSecret is the secret that a host that is older than the pin wrote for a connection's bindings, as that host wrote it.
func legacyEncodeBindingSecret(connection string, slots map[string]credentialhost.CredentialID) []byte {
	out := []byte{1}
	out = binary.BigEndian.AppendUint16(out, uint16(len(connection)))
	out = append(out, connection...)
	names := slices.Sorted(maps.Keys(slots))
	out = append(out, byte(len(names)))
	for _, name := range names {
		out = append(out, byte(len(name)))
		out = append(out, name...)
		out = append(out, byte(len(slots[name])))
		out = append(out, slots[name]...)
	}
	return out
}

// legacyDecodeBindingSecret is what that host made of a secret: layout 1, strictly, and no other layout.
func legacyDecodeBindingSecret(secret []byte) (string, map[string]credentialhost.CredentialID, bool) {
	cur := storedCursor{b: secret, bad: false}
	if cur.u8() != 1 {
		return "", nil, false
	}
	connection := string(cur.take(bindingU16(&cur)))
	count := cur.u8()
	if cur.bad || !validBindingConnection(connection) || count == 0 || count > maxCredentialSources {
		return "", nil, false
	}
	slots := make(map[string]credentialhost.CredentialID, count)
	previous := ""
	for range count {
		name := string(cur.take(cur.u8()))
		id := credentialhost.CredentialID(cur.take(cur.u8()))
		if cur.bad || name == "" || id == "" || (len(slots) > 0 && name <= previous) {
			return "", nil, false
		}
		previous = name
		slots[name] = id
	}
	if cur.bad || len(cur.b) != 0 {
		return "", nil, false
	}
	return connection, slots, true
}

// legacyReadBinding is how that host read a record: the meta says format 1 and nothing else, and the secret is of layout 1. A record that
// it cannot read is one of a connection whose start it refuses, which it leaves as it is, and the records of the others are read.
func legacyReadBinding(record credentialstore.Record) (string, map[string]credentialhost.CredentialID, bool) {
	if record.Kind != credentialstore.KindBinding || len(record.Meta) != 1 || record.Meta["format"] != "1" {
		return "", nil, false
	}
	return legacyDecodeBindingSecret(record.Secret())
}

func TestABindingSecretWithNoPinIsTheBytesAHostBeforeThePinWroteAndOneWithPinsIsReadBackAsWritten(t *testing.T) {
	slots := map[string]credentialhost.CredentialID{"api": "cred-a", "narrow": "cred-b"}
	one, two := "https://one.example.test:6443", "https://two.example.test:6443"

	require.Equal(t, legacyEncodeBindingSecret("conn-1", slots), encodeBindingSecret("conn-1", slots, nil), "no pin, the same bytes")
	got, ok := decodeBindingSecret(legacyEncodeBindingSecret("conn-1", slots))
	require.True(t, ok, "and a record that such a host wrote is read")
	require.Equal(t, connectionBindings{connection: "conn-1", slots: slots, pins: nil}, got)

	pins := bindingPins{"api": {one, two}}
	pinned := encodeBindingSecret("conn-1", slots, pins)
	got, ok = decodeBindingSecret(pinned)
	require.True(t, ok)
	require.Equal(t, connectionBindings{connection: "conn-1", slots: slots, pins: pins}, got)
	_, _, ok = legacyDecodeBindingSecret(pinned)
	require.False(t, ok, "a host before the pin does not read it")
}

func TestABindingSecretThatNoEncoderOfTheHostCouldHaveMadeIsNotRead(t *testing.T) {
	slots := map[string]credentialhost.CredentialID{"api": "cred-a"}
	one, two := "https://one.example.test:6443", "https://two.example.test:6443"
	valid := encodeBindingSecret("conn-1", slots, bindingPins{"api": {one, two}})

	for name, secret := range map[string][]byte{
		"origins out of order":                    encodeBindingSecret("conn-1", slots, bindingPins{"api": {two, one}}),
		"an origin twice":                         encodeBindingSecret("conn-1", slots, bindingPins{"api": {one, one}}),
		"an origin that is not in canonical form": encodeBindingSecret("conn-1", slots, bindingPins{"api": {"https://ONE.example.test:6443"}}),
		"an origin that is a url with a path":     encodeBindingSecret("conn-1", slots, bindingPins{"api": {"https://one.example.test:6443/path"}}),
		"a pin of a slot that is not bound":       encodeBindingSecret("conn-1", slots, bindingPins{"other": {one}}),
		"a byte more":                             append(slices.Clone(valid), 0),
		"a byte less":                             valid[:len(valid)-1],
	} {
		_, ok := decodeBindingSecret(secret)
		require.False(t, ok, name)
	}
}

// A host that is older than the pin reads the record of a connection that is bound and not pinned as it always did, and the record of
// one that is pinned as a record that it cannot read: it refuses the start of that connection, leaves the record as it is, and reads the
// others.
func TestAHostBeforeThePinReadsTheRecordOfAPinnedConnectionAsUnreadableAndTheRecordsOfTheOthersAsBefore(t *testing.T) {
	f, pinned, id := pinnedFixture(t)
	plain := bindingConnection("two")
	f.set(bindingPluginA, plain, pinnedSlot, id)
	require.NoError(t, f.attach(bindingPluginA, plain, 0))
	ctx := t.Context()
	require.NoError(t, f.pm.credentialBinds.admitTarget(ctx, f.use(pinned, pinOrigins(t, "https://one.example.test:6443")), id, nil, true))
	view, err := f.records.OwnerView(ctx, bindingPluginA)
	require.NoError(t, err)

	record, err := view.Get(ctx, bindingRecordID(bindingPluginA, pinned))
	require.NoError(t, err)
	defer record.Wipe()
	require.Equal(t, "2", record.Meta["format"])
	_, _, readable := legacyReadBinding(record)
	require.False(t, readable, "the record of the connection that is pinned")
	_, _, readable = legacyDecodeBindingSecret(record.Secret())
	require.False(t, readable, "and its secret is refused whatever the meta says")

	other, err := view.Get(ctx, bindingRecordID(bindingPluginA, plain))
	require.NoError(t, err)
	defer other.Wipe()
	require.Equal(t, "1", other.Meta["format"])
	connection, slots, readable := legacyReadBinding(other)
	require.True(t, readable, "the record of the connection that is not")
	require.Equal(t, plain, connection)
	require.Equal(t, map[string]credentialhost.CredentialID{pinnedSlot: id}, slots)
}
