package organization

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/systemdigest"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

// fullRig has something in every table.
func fullRig(t *testing.T) *rig {
	t.Helper()
	r := newRig(t)
	r.Listed("acme", []Listed{
		{Connection: "a", Name: "prod", Former: []string{"old-a"}, Target: "t-a", Keys: []link.ConnectionKey{{Kind: link.KindHTTPOrigin, Value: "https://a.example.com"}}},
		{Connection: "b", Target: "t-b"},
	})
	r.SystemSeen("acme", "a", []link.ConnectionKey{{Kind: link.KindK8sCluster, Value: "uid-a"}})
	r.must("ann", word("prod", "Production", true))
	r.must("ann", r.sets("a", "name", "prod-eu"), r.sets("a", "colour", "red"), r.sets("a", "icon", "server"), r.sets("a", "owner", "Ann"),
		r.sets("a", "note", "call Ann"), r.sets("a", "environment", "prod"), r.sets("a", "criticality", "critical"), r.sets("a", "favourite", true),
		Step{Do: AddTag, At: at("a"), Value: raw("Team Red")},
		Step{Do: PutLink, At: at("a"), Field: "wiki", Value: raw(map[string]string{"title": "Wiki", "address": "https://wiki.example.com"})})
	r.must("ann", Step{Do: CreateGroup, Group: "eu", Value: raw(map[string]any{"name": "Europe", "folder": true})},
		Step{Do: AddMember, Group: "eu", At: at("a")}, Step{Do: KeepOut, Group: "eu", At: at("b")})
	r.must("ann", Step{Do: PutView, View: "v", Was: new(uint64(0)), Value: raw(ViewValue{
		Name: "Mine", Tests: []Test{{Key: "tag", Op: "is", Values: []string{"red"}}}, Words: []string{"x"}, Group: "eu",
	})})
	return r
}

// recoveredRig has a stored recovery besides, and has ended.
func recoveredRig(t *testing.T) *rig {
	t.Helper()
	r := fullRig(t)
	r.Close()
	require.NoError(t, os.Remove(r.path(FileName)))
	require.NoError(t, os.WriteFile(r.path(previousName), []byte(asRead(t, r.doc())), 0o600))
	r.start()
	r.Close()
	require.Len(t, r.doc().Recoveries, 1)
	return r
}

// TestADocumentIsReadAsItWasWritten also pins that a full document validates.
func TestADocumentIsReadAsItWasWritten(t *testing.T) {
	r := fullRig(t)
	before := asRead(t, r.doc())
	r.restart()
	assert.Equal(t, StateSound, r.Opening().State)
	assert.Equal(t, before, asRead(t, r.doc()))
	marks := r.marks("a")
	assert.Equal(t, "Team Red", marks.Tags["team red"].Text)
	assert.Equal(t, Actor("ann"), marks.Name.Stamp.By)
	assert.Equal(t, r.thing("a"), r.doc().Things[r.thing("a")].ID)
}

// Each object of the stored document gets a member that this build does not know, and every kind of change is made over it. What a later build wrote must
// still be there, in every type.
func TestUnknownMembersSurviveEveryEdit(t *testing.T) {
	r := recoveredRig(t)
	body, sound := bodyOf(r.read(FileName))
	require.True(t, sound)
	var tree any
	require.NoError(t, jsonv2.Unmarshal(body, &tree))
	plant(reflect.TypeFor[document](), tree, "")
	changed, err := jsonv2.Marshal(tree)
	require.NoError(t, err)
	r.put(FileName, summed(changed))
	r.start()
	require.Equal(t, StateSound, r.Opening().State)
	before := marked(t, r.doc())
	require.Greater(t, len(before), 40)
	for _, kind := range persisted(reflect.TypeFor[document](), map[reflect.Type]bool{}) {
		if kind == nameOf(reflect.TypeFor[KeyDigest]()) {
			continue
		}
		assert.Contains(t, strings.Join(before, "\n"), "later:"+kind+"\n", "no object of the type %s is in the document of the test", kind)
	}

	group := r.doc().Groups[rowKey[string]{ID: "eu", Source: Person}]
	r.must("bob", r.sets("a", "name", "n"), r.sets("a", "colour", "c"), r.sets("a", "icon", "i"), r.sets("a", "owner", "o"), r.sets("a", "note", "t"),
		r.sets("a", "environment", "prod"), r.sets("a", "criticality", "critical"), r.sets("a", "favourite", true),
		Step{Do: AddTag, At: at("a"), Value: raw("TEAM red")},
		Step{Do: PutLink, At: at("a"), Field: "wiki", Was: new(r.marks("a").Links["wiki"].Stamp.Rev), Value: raw(map[string]string{"title": "W", "address": "https://w.example.com"})},
		Step{Do: Set, Group: "eu", Field: "name", Value: raw("EU"), Was: new(group.Name.Stamp.Rev)},
		Step{Do: AddMember, Group: "eu", At: at("b")},
		Step{Do: PutWord, Field: "prod", Value: raw(map[string]any{"label": "PROD", "production": true}), Was: new(r.doc().Words[rowKey[WordID]{ID: "prod", Source: Person}].Stamp.Rev)},
	)
	edited := r.must("bob", Step{Do: Clear, At: at("a"), Field: "colour", Was: r.was("a", "colour")})
	require.NoError(t, r.undoes("bob", edited.Revision))
	require.NoError(t, r.Removed("acme", "a")())
	r.Listed("acme", []Listed{{Connection: "a", Name: "other", Target: "t-2"}, {Connection: "b", Target: "t-b"}})
	r.restart()
	after := strings.Join(marked(t, r.doc()), "\n")
	for _, member := range before {
		assert.Contains(t, after, strings.TrimSuffix(member, "\n"), "a member of a later build is gone")
	}
}

// plant puts a member into each object of a decoded document that is one of a stored type.
func plant(kind reflect.Type, node any, path string) {
	if kind.Kind() == reflect.Map {
		for key, child := range members(node) {
			plant(kind.Elem(), child, path+"/"+key)
		}
	}
	if kind.Kind() == reflect.Slice {
		list, _ := node.([]any)
		for i, child := range list {
			plant(kind.Elem(), child, fmt.Sprint(path, "/", i))
		}
	}
	if kind.Kind() == reflect.Struct {
		object := members(node)
		if object == nil || !stored(kind) {
			return
		}
		for i := range kind.NumField() {
			name, _, _ := strings.Cut(kind.Field(i).Tag.Get("json"), ",")
			if child, there := object[name]; there && name != "" {
				plant(kind.Field(i).Type, child, path+"/"+name)
			}
		}
		object["later"] = fmt.Sprintf("later:%s\n%s", nameOf(kind), path)
	}
}

func members(node any) map[string]any {
	object, _ := node.(map[string]any)
	return object
}

// stored says that a type is one of the document's own, and not a time or a digest.
func stored(kind reflect.Type) bool {
	return kind.Kind() == reflect.Struct && kind.PkgPath() == reflect.TypeFor[document]().PkgPath()
}

func nameOf(kind reflect.Type) string {
	name, _, _ := strings.Cut(kind.Name(), "[")
	return name
}

// persisted are the types of the document that are objects in the file. Each has to hold unknown members.
func persisted(kind reflect.Type, seen map[reflect.Type]bool) []string {
	if slices.Contains([]reflect.Kind{reflect.Map, reflect.Slice, reflect.Pointer}, kind.Kind()) {
		return persisted(kind.Elem(), seen)
	}
	if !stored(kind) || seen[kind] || kind == reflect.TypeFor[place]() {
		return nil
	}
	seen[kind] = true
	names := []string{nameOf(kind)}
	for i := range kind.NumField() {
		if kind.Field(i).IsExported() || kind.Field(i).Anonymous {
			names = append(names, persisted(kind.Field(i).Type, seen)...)
		}
	}
	return names
}

func TestEveryStoredTypeHoldsUnknownMembers(t *testing.T) {
	seen := map[reflect.Type]bool{}
	persisted(reflect.TypeFor[document](), seen)
	require.Greater(t, len(seen), 12)
	for kind := range seen {
		if kind == reflect.TypeFor[KeyDigest]() {
			continue // A pair that is compared whole: a member more would make another key.
		}
		field, has := kind.FieldByName("Unknown")
		require.True(t, has, "%s loses what a later build writes", kind)
		assert.Equal(t, reflect.TypeFor[Unknown](), field.Type)
		assert.Equal(t, ",embed", field.Tag.Get("json"))
	}
}

// marked are the planted members that a document holds.
func marked(t *testing.T, d *document) []string {
	t.Helper()
	body, _ := bodyOf([]byte(asRead(t, d)))
	var out []string
	in := jsontext.NewDecoder(strings.NewReader(string(body)))
	for {
		token, err := in.ReadToken()
		if err != nil {
			return out
		}
		if token.Kind() == '"' && strings.HasPrefix(token.String(), "later:") {
			out = append(out, token.String())
		}
	}
}

func TestEvidenceIsMarshalledByNobodyElse(t *testing.T) {
	r := fullRig(t)
	address := r.doc().Addresses[*at("a")]
	require.NotEmpty(t, address.Seen)
	sighting := address.Seen[0]
	require.False(t, sighting.Target.IsZero())
	for name, held := range map[string]any{
		"an address": address, "a sighting": sighting, "a digest": sighting.Target, "a key": sighting.Keys[0],
		"a pointer": &address, "in a struct": struct{ Held Sighting }{sighting}, "in a map": map[string]any{"a": address},
	} {
		_, err := json.Marshal(held)
		require.Error(t, err, name)
		_, err = jsonv2.Marshal(held)
		require.Error(t, err, name)
		for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
			text := fmt.Sprintf(verb, held)
			assert.NotContains(t, text, sighting.Target.Hex(), name)
			assert.NotContains(t, text, "old-a", name)
			assert.Contains(t, text, "[private]", name)
		}
	}
}

// What is damaged is told in one sentence: an error of the decoder names the place, and a place is a name that a person typed.
func TestADamagedDocumentSaysNothingOfItsContent(t *testing.T) {
	for name, body := range map[string]string{
		"no object":        `[]`,
		"no format":        `{}`,
		"a wrong type":     `{"format":1,"groups":{"secret-name/person":7}}`,
		"a name twice":     `{"format":1,"groups":{"secret-name/person":{},"secret-name/person":{}}}`,
		"a dangling row":   `{"format":1,"marks":{"secret-name/person":{}}}`,
		"a key of no form": `{"format":1,"groups":{"secret-name":{}}}`,
	} {
		_, err := decode(summed([]byte(body)))
		require.ErrorIs(t, err, errDamaged, name)
		assert.Equal(t, errDamaged.Error(), err.Error(), name)
	}
}

func TestANewerDocumentIsShownAndNeverWrittenOver(t *testing.T) {
	for name, understood := range map[string]bool{"one that this build understands": true, "one that it does not": false} {
		t.Run(name, func(t *testing.T) {
			r := fullRig(t)
			r.Close()
			body, _ := bodyOf(r.read(FileName))
			text := strings.Replace(string(body), `"format":1`, `"format":2`, 1)
			if !understood {
				text = `{"format":2,"revision":77,"things":["of another shape"]}`
			}
			r.put(FileName, summed([]byte(text)))
			names := r.names()
			r.start()
			require.Equal(t, StateNewer, r.Opening().State)
			_, there := r.Snapshot().At("acme", "a")
			assert.Equal(t, understood, there)
			_, err := r.change("ann", Step{Do: AddTag, At: at("a"), Value: raw("x")})
			require.ErrorIs(t, err, ErrNewer)
			r.Listed("acme", []Listed{{Connection: "z", Target: "t-z"}})
			require.NoError(t, r.Removed("acme", "a")())
			r.Close()
			assert.Equal(t, summed([]byte(text)), r.read(FileName))
			assert.Equal(t, names, r.names())
		})
	}
}

func TestTheFormOfADigestIsInTheFile(t *testing.T) {
	r := fullRig(t)
	r.Close()
	body, _ := bodyOf(r.read(FileName))
	var read struct {
		Addresses map[string]struct {
			Given []string         `json:"given"`
			Seen  []map[string]any `json:"seen"`
		} `json:"addresses"`
	}
	require.NoError(t, jsonv2.Unmarshal(body, &read))
	a := read.Addresses["acme/a"]
	assert.Equal(t, []string{"old-a", "prod"}, a.Given)
	require.Len(t, a.Seen, 2)
	at, _ := a.Seen[1]["at"].(string)
	_, err := time.Parse(time.RFC3339Nano, at)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"first": 2.0, "at": at, "form": 1.0, "pluginVersion": "1.0.0",
		"target":    systemdigest.Of("t-a").Hex(),
		"keys":      []any{map[string]any{"kind": "http.origin", "digest": systemdigest.Of("https://a.example.com").Hex()}},
		"exclusive": []any{map[string]any{"kind": "k8s.cluster", "digest": systemdigest.Of("uid-a").Hex()}},
	}, a.Seen[1])
	assert.InDelta(t, 2, a.Seen[0]["last"], 0)
	assert.NotContains(t, string(body), "t-a", "the target itself is never stored")
	assert.NotContains(t, string(body), "a.example.com")
	assert.NotContains(t, string(body), "uid-a")
}
