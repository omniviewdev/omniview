package links

import (
	"bytes"
	"cmp"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The kinds and the values of the tests are made up: the index knows no plugin, and a kind is a name.
const (
	kindSerial = "acme.serial"
	kindToken  = "acme.token"
	kindHost   = "acme.host"
	relUses    = "uses"
)

// open is a limit that no test of the contents reaches.
func open() Limits {
	return Limits{ConnectionResources: 1 << 20, ConnectionBytes: 1 << 40, TotalResources: 1 << 20, TotalBytes: 1 << 40}
}

// newOpen returns an index that has no limit a test reaches, and that is checked for the agreement of its tables when the test ends.
func newOpen(t *testing.T) *Index {
	t.Helper()
	x := New(open())
	t.Cleanup(func() { checkInvariants(t, x) })
	return x
}

// from is the source of a type of a connection of a plugin, numbered as the ingest numbers a source.
func from(connection, typ string, session uint64) graphextract.KeySource {
	return graphextract.KeySource{Plugin: "acme", Connection: connection, Type: typ, Session: session, Polled: false}
}

// polled is a source of a type that has no source of updates.
func polled(connection, typ string, session uint64) graphextract.KeySource {
	source := from(connection, typ, session)
	source.Polled = true
	return source
}

// holds is a key that a resource holds.
func holds(kind, value string) graphhistory.Key {
	return graphhistory.Key{Kind: kind, Value: value, Relationship: ""}
}

// refers is a key that a resource refers to under a relationship.
func refers(kind, value, relationship string) graphhistory.Key {
	return graphhistory.Key{Kind: kind, Value: value, Relationship: relationship}
}

func member(name string, keys ...graphhistory.Key) graphextract.KeyMember {
	return graphextract.KeyMember{Scope: "", Name: name, Keys: keys}
}

func scoped(scope, name string, keys ...graphhistory.Key) graphextract.KeyMember {
	return graphextract.KeyMember{Scope: scope, Name: name, Keys: keys}
}

// epoch is the time the lists of the tests were made, the first of March at noon.
func epoch() time.Time { return time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC) }

// list tells the index a complete list of a whole type, as the ingest tells one: the type is followed, then listed in one part.
func list(x *Index, source graphextract.KeySource, listed time.Time, members ...graphextract.KeyMember) {
	x.Follow(source, nil)
	x.Begin(source, "")
	x.Part(source, "", members)
	x.End(source, true, listed)
}

func resourceOf(connection, typ, name string) Resource {
	return Resource{Plugin: "acme", Connection: connection, Type: typ, Scope: "", Name: name}
}

// keysOf returns the keys a resource carries, sorted, and whether the index holds it.
func keysOf(x *Index, resource Resource) ([]Key, bool) {
	keys, held := x.Keys(resource, nil)
	slices.SortFunc(keys, compareKeys)
	return keys, held
}

func compareKeys(a, b Key) int {
	return cmp.Or(strings.Compare(a.Kind, b.Kind), bytes.Compare(a.Digest[:], b.Digest[:]), strings.Compare(a.Relationship, b.Relationship))
}

// sortedKeys returns keys in the order keysOf returns them in.
func sortedKeys(keys ...Key) []Key {
	slices.SortFunc(keys, compareKeys)
	return keys
}

// key is the key of a kind and a value that a resource holds, as the index returns it.
func key(kind, value, relationship string) Key {
	return Key{Kind: kind, Digest: DigestOf(kind, value), Relationship: relationship}
}

// hits returns the resources that carry a key, sorted by connection, type, scope, name and relationship.
func hits(x *Index, kind, value string) []Hit {
	found := x.Lookup(DigestOf(kind, value), nil)
	slices.SortFunc(found, compareHits)
	return found
}

func compareHits(a, b Hit) int {
	return cmp.Or(strings.Compare(a.Connection, b.Connection), strings.Compare(a.Type, b.Type), strings.Compare(a.Scope, b.Scope), strings.Compare(a.Name, b.Name), strings.Compare(a.Relationship, b.Relationship))
}

func hit(connection, typ, name, relationship string) Hit {
	return Hit{Resource: Resource{Plugin: "acme", Connection: connection, Type: typ, Scope: "", Name: name}, Relationship: relationship}
}

// stateOf returns what the index says of a type of a connection.
func stateOf(t *testing.T, x *Index, connection, typ string) TypeState {
	t.Helper()
	state, known := x.State("acme", connection, typ)
	require.True(t, known, "the index was told to follow %s of %s", typ, connection)
	return state
}

// memoryText is every text that an index holds in its memory, found by walking what it points to: the strings and the bytes of every table, map and record, and nothing of the values of
// its words. It is what a test searches for a text that must not be there.
func memoryText(root any) string {
	var found strings.Builder
	collect(reflect.ValueOf(root), &found, make(map[uintptr]bool))
	return found.String()
}

// collect writes the strings and the bytes that v holds, and what it points to, to out.
func collect(v reflect.Value, out *strings.Builder, seen map[uintptr]bool) {
	kind := v.Kind()
	if kind == reflect.String {
		out.WriteString(v.String())
		out.WriteByte(0)
		return
	}
	if kind == reflect.Pointer {
		if !v.IsNil() && !seen[v.Pointer()] {
			seen[v.Pointer()] = true
			collect(v.Elem(), out, seen)
		}
		return
	}
	if kind == reflect.Struct {
		for i := range v.NumField() {
			collect(v.Field(i), out, seen)
		}
		return
	}
	if kind == reflect.Slice || kind == reflect.Array {
		collectItems(v, out, seen)
		return
	}
	if kind == reflect.Map {
		for iterator := v.MapRange(); iterator.Next(); {
			collect(iterator.Key(), out, seen)
			collect(iterator.Value(), out, seen)
		}
	}
}

// collectItems writes the bytes of a slice or an array of bytes, and the items of any other.
func collectItems(v reflect.Value, out *strings.Builder, seen map[uintptr]bool) {
	if v.Type().Elem().Kind() == reflect.Uint8 {
		for i := range v.Len() {
			out.WriteByte(byte(v.Index(i).Uint()))
		}
		out.WriteByte(0)
		return
	}
	for i := range v.Len() {
		collect(v.Index(i), out, seen)
	}
}
