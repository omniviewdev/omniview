package viewdata

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

func windowPrincipal() invocation.Principal { return invocation.ForWindow(nil, "", nil).Principal() }

func windowAudience() access.Audience { return access.AudienceOf(windowPrincipal()) }

func keyOf(t *testing.T, audience access.Audience, b Binding) Key {
	t.Helper()
	key, err := KeyOf(audience, b, graphquery.DetailTrimmed)
	require.NoError(t, err)
	return key
}

// shuffled writes the JSON value that tree holds with the members of every object in a random order. The entries of a list keep theirs.
func shuffled(rng *rand.Rand, tree any, out *bytes.Buffer) {
	switch v := tree.(type) {
	case map[string]any:
		names := make([]string, 0, len(v))
		for name := range v {
			names = append(names, name)
		}
		rng.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
		out.WriteByte('{')
		for i, name := range names {
			if i > 0 {
				out.WriteByte(',')
			}
			quoted, _ := json.Marshal(name)
			out.Write(quoted)
			out.WriteByte(':')
			shuffled(rng, v[name], out)
		}
		out.WriteByte('}')
	case []any:
		out.WriteByte('[')
		for i, entry := range v {
			if i > 0 {
				out.WriteByte(',')
			}
			shuffled(rng, entry, out)
		}
		out.WriteByte(']')
	default:
		scalar, _ := json.Marshal(v)
		out.Write(scalar)
	}
}

func reorder(t *testing.T, rng *rand.Rand, text string) string {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var tree any
	require.NoError(t, decoder.Decode(&tree))
	var out bytes.Buffer
	shuffled(rng, tree, &out)
	return out.String()
}

// Two spellings of one binding are one key: the members of every object, of the binding and of what it holds, in any order.
func TestAnyOrderOfTheMembersOfABindingGivesOneKey(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	for _, e := range examples() {
		t.Run(string(e.source), func(t *testing.T) {
			want := keyOf(t, windowAudience(), mustDecode(t, e.text))
			for range 60 {
				spelling := reorder(t, rng, e.text)
				require.Equal(t, want, keyOf(t, windowAudience(), mustDecode(t, spelling)), spelling)
			}
		})
	}
}

// The entries of a scope are in no order, and the values of a selection are a set: every arrangement of them is one key, whether the binding is read from text or is
// built in Go with the arrangement as it is.
func TestAnyOrderOfTheEntriesOfAScopeGivesOneKey(t *testing.T) {
	entries := []string{
		`{"dimension":"zone","match":"oneOf","values":["c","a","b"]}`,
		`{"dimension":"team","match":"any"}`,
		`{"dimension":"tier","match":"oneOf","values":["x"]}`,
	}
	permutations := [][]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}}
	spelled := func(order []int, values string) string {
		parts := make([]string, len(order))
		for i, at := range order {
			parts[i] = entries[at]
		}
		text := `{"binding":"omniview.binding/v1","source":"resources","plugin":"acme","connection":"prod","type":"widgets","scope":[` + strings.Join(parts, ",") + `]}`
		return strings.Replace(text, `["c","a","b"]`, values, 1)
	}
	want := keyOf(t, windowAudience(), mustDecode(t, spelled([]int{0, 1, 2}, `["a","b","c"]`)))
	for _, order := range permutations {
		for _, spelling := range []string{`["a","b","c"]`, `["c","b","a"]`, `["b","c","a","b","a"]`} {
			text := spelled(order, spelling)
			decoded := mustDecode(t, text)
			require.Equal(t, want, keyOf(t, windowAudience(), decoded), text)

			// The same binding built in Go keeps the order it is given: the key does not depend on it.
			built, ok := decoded.(ResourcesBinding)
			require.True(t, ok)
			built.Scope = append(built.Scope[:0:0], built.Scope...)
			for i := range built.Scope {
				if built.Scope[i].Values != nil {
					selected := append([]string{}, (*built.Scope[i].Values)...)
					slices.Reverse(selected)
					selected = append(selected, selected...)
					built.Scope[i].Values = &selected
				}
			}
			built.Scope[0], built.Scope[len(built.Scope)-1] = built.Scope[len(built.Scope)-1], built.Scope[0]
			require.Equal(t, want, keyOf(t, windowAudience(), built), text)
		}
	}
	// The identity dimensions of an address are in no order either.
	object := func(first, second string) string {
		return `{"binding":"omniview.binding/v1","source":"object","plugin":"acme","subject":{"route":{"connection":"prod"},"reference":{"address":{"provider":"acme",` +
			`"authority":"a","type":"widgets","scope":[` + first + `,` + second + `],"id":"w"}}}}`
	}
	zone, team := `{"dimension":"zone","value":"a"}`, `{"dimension":"team","value":"t"}`
	require.Equal(t, keyOf(t, windowAudience(), mustDecode(t, object(zone, team))), keyOf(t, windowAudience(), mustDecode(t, object(team, zone))))
}

func TestTheAudienceIsPartOfTheKey(t *testing.T) {
	b := mustDecode(t, resourcesJSON)
	window := windowPrincipal()
	audiences := map[string]access.Audience{
		"window":          access.AudienceOf(window),
		"another window":  access.AudienceOf(windowPrincipal()),
		"host":            access.AudienceOf(invocation.NewScope(invocation.KindHost).Principal()),
		"agent one":       access.AudienceOf(invocation.ForAgent("s1").Principal()),
		"agent one again": access.AudienceOf(invocation.ForAgent("s1").Principal()),
		"agent two":       access.AudienceOf(invocation.ForAgent("s2").Principal()),
		"acme ui":         access.AudienceOf(invocation.ForPluginUI("acme", window).Principal()),
		"acme backend":    access.AudienceOf(invocation.ForPlugin("acme").Principal()),
		"other ui":        access.AudienceOf(invocation.ForPluginUI("other", window).Principal()),
	}
	// The pairs that the access package puts in one audience share a key, and every other pair does not.
	together := map[[2]string]bool{
		{"window", "another window"}: true, {"window", "host"}: true, {"another window", "host"}: true,
		{"agent one", "agent one again"}: true, {"acme ui", "acme backend"}: true,
	}
	for aName, a := range audiences {
		for bName, c := range audiences {
			shared := aName == bName || together[[2]string{aName, bName}] || together[[2]string{bName, aName}]
			require.Equal(t, shared, a == c, "%s and %s: the audiences are not what this test says", aName, bName)
			require.Equal(t, shared, keyOf(t, a, b) == keyOf(t, c, b), "%s and %s", aName, bName)
		}
	}
	// Every arm is keyed by the audience: a window and an agent, two agents and the UI of two plugins never share an upstream, and two windows do.
	for _, e := range examples() {
		decoded := mustDecode(t, e.text)
		for _, apart := range [][2]string{{"window", "agent one"}, {"agent one", "agent two"}, {"acme ui", "other ui"}, {"window", "acme ui"}, {"agent one", "acme backend"}} {
			require.NotEqual(t, keyOf(t, audiences[apart[0]], decoded), keyOf(t, audiences[apart[1]], decoded), "%s: %s and %s", e.source, apart[0], apart[1])
		}
		require.Equal(t, keyOf(t, audiences["window"], decoded), keyOf(t, audiences["another window"], decoded), e.source)
		require.Equal(t, audiences["window"], keyOf(t, audiences["window"], decoded).Audience(), e.source)
	}
}

func TestAnAudienceThatNamesNobodyHasNoKey(t *testing.T) {
	_, err := KeyOf(access.Audience{}, mustDecode(t, schemaJSON), graphquery.DetailTrimmed)
	code, message := refusal(t, err)
	require.Equal(t, codeForbidden, code)
	require.Equal(t, "Bindings are not opened for this caller.", message)
	for _, invalid := range []Binding{nil, (*GraphBinding)(nil)} {
		_, err = KeyOf(windowAudience(), invalid, graphquery.DetailTrimmed)
		code, _ = refusal(t, err)
		require.Equal(t, codeInvalid, code)
	}
}

// mutations are the bindings that differ from an example in exactly one member that names the upstream. Every one of them is another upstream.
func mutations(t *testing.T) map[string]map[string]string {
	swap := func(text, from, to string) string {
		require.Contains(t, text, from)
		return strings.Replace(text, from, to, 1)
	}
	return map[string]map[string]string{
		string(SourceResources): {
			"plugin":         swap(resourcesJSON, `"plugin":"acme"`, `"plugin":"acme2"`),
			"connection":     swap(resourcesJSON, `"connection":"prod"`, `"connection":"dev"`),
			"type":           swap(resourcesJSON, `"type":"widgets"`, `"type":"gadgets"`),
			"scope values":   swap(resourcesJSON, `["b","a"]`, `["a"]`),
			"scope dimsn":    swap(resourcesJSON, `"dimension":"zone"`, `"dimension":"crew"`),
			"scope match":    swap(resourcesJSON, `{"dimension":"team","match":"any"}`, `{"dimension":"team","match":"oneOf","values":[]}`),
			"representation": swap(resourcesJSON, `"representation":"native"`, `"representation":"summary"`),
			"no repr":        swap(resourcesJSON, `"representation":"native",`, ``),
			"updates":        swap(resourcesJSON, `"updates":"none"`, `"updates":"ifSupported"`),
		},
		string(SourceObject): {
			"plugin":      swap(objectJSON, `"plugin":"acme"`, `"plugin":"acme2"`),
			"route":       swap(objectJSON, `"route":{"connection":"prod"}`, `"route":{"connection":"dev"}`),
			"provider":    swap(objectJSON, `"provider":"acme"`, `"provider":"acme2"`),
			"authority":   swap(objectJSON, `"authority":"auth-1"`, `"authority":"auth-2"`),
			"type":        swap(objectJSON, `"type":"widgets"`, `"type":"gadgets"`),
			"scope value": swap(objectJSON, `"value":"a"`, `"value":"b"`),
			"scope dimsn": swap(objectJSON, `"dimension":"team"`, `"dimension":"crew"`),
			"id":          swap(objectJSON, `"id":"w-1"`, `"id":"w-2"`),
			"incarnation": swap(objectJSON, `"incarnation":"inc-1"`, `"incarnation":"inc-2"`),
			"no incarn":   swap(objectJSON, `,"incarnation":"inc-1"`, ``),
			"part kind":   swap(objectJSON, `"kind":"gear"`, `"kind":"cog"`),
			"part name":   swap(objectJSON, `"name":"g1"`, `"name":"g2"`),
			"no part":     swap(objectJSON, `,"part":{"kind":"gear","name":"g1"}`, ``),
			"repr":        swap(objectJSON, `"representation":"native"`, `"representation":"summary"`),
		},
		string(SourceGraph): {
			"verb":    swap(graphJSON, `"read":"neighbourhood"`, `"read":"other"`),
			"request": swap(graphJSON, `"down":1`, `"down":2`),
			"nested":  swap(graphJSON, `"owns","selects"`, `"selects","owns"`),
			"member":  swap(graphJSON, `"up":0`, `"up":0,"at":"now"`),
		},
		string(SourceRead): {
			"plugin":    swap(readJSON, `"plugin":"acme"`, `"plugin":"acme2"`),
			"action":    swap(readJSON, `acme.widget-status.v1`, `acme.widget-status.v2`),
			"route":     swap(readJSON, `"route":{"connection":"prod"}`, `"route":{"connection":"dev"}`),
			"type":      swap(readJSON, `"type":"widgets"`, `"type":"gadgets"`),
			"authority": swap(readJSON, `"authority":"auth-1"`, `"authority":"auth-2"`),
			"scope":     swap(readJSON, `"match":"any"`, `"match":"oneOf","values":["a"]`),
			"params":    swap(readJSON, `"value":"5"`, `"value":"6"`),
			"param key": swap(readJSON, `"limit"`, `"count"`),
			"no params": swap(readJSON, `,"params":{"kind":"map","value":{"limit":{"kind":"int64","value":"5"},"name":{"kind":"string","value":"w"}}}`, ``),
		},
		string(SourceSchema): {
			"plugin":     swap(schemaJSON, `"plugin":"acme"`, `"plugin":"acme2"`),
			"connection": swap(schemaJSON, `"connection":"prod"`, `"connection":"dev"`),
			"type":       swap(schemaJSON, `"type":"widgets"`, `"type":"gadgets"`),
			"path":       swap(schemaJSON, `"path":"/spec/size"`, `"path":"/spec/shape"`),
			"whole":      swap(schemaJSON, `,"path":"/spec/size"`, ``),
		},
		string(SourceCounts): {
			"plugin":     swap(countsJSON, `"plugin":"acme"`, `"plugin":"acme2"`),
			"connection": swap(countsJSON, `"connection":"prod"`, `"connection":"dev"`),
			"types":      swap(countsJSON, `"gadgets",`, ``),
			"values":     swap(countsJSON, `"values":["a","b"]`, `"values":["a"]`),
		},
	}
}

func TestEveryMemberThatNamesAnUpstreamChangesTheKey(t *testing.T) {
	for _, e := range examples() {
		t.Run(string(e.source), func(t *testing.T) {
			seen := map[Key]string{keyOf(t, windowAudience(), mustDecode(t, e.text)): "the example"}
			for name, changed := range mutations(t)[string(e.source)] {
				key := keyOf(t, windowAudience(), mustDecode(t, changed))
				other, repeated := seen[key]
				require.False(t, repeated, "%s and %s are one key", name, other)
				seen[key] = name
			}
			require.Greater(t, len(seen), 4)
		})
	}
	// The arms never meet: a binding of one source is not a binding of another, whatever members they have in common.
	keys := map[Key]Source{}
	for _, e := range examples() {
		key := keyOf(t, windowAudience(), mustDecode(t, e.text))
		require.NotContains(t, keys, key)
		keys[key] = e.source
	}
}

// What a reader chooses for itself is not part of the key: the early first page of a collection.
func TestWhatAReaderChoosesForItselfIsNotPartOfTheKey(t *testing.T) {
	page := mustDecode(t, resourcesJSON)
	none := mustDecode(t, strings.Replace(resourcesJSON, `"first":"page"`, `"first":"none"`, 1))
	unsaid := mustDecode(t, strings.Replace(resourcesJSON, `,"first":"page"`, ``, 1))
	require.NotEqual(t, page, none)
	require.Equal(t, keyOf(t, windowAudience(), page), keyOf(t, windowAudience(), none))
	require.Equal(t, keyOf(t, windowAudience(), page), keyOf(t, windowAudience(), unsaid))
	canonical, err := sourceJSON(page)
	require.NoError(t, err)
	require.NotContains(t, string(canonical), "first")
	// A binding is written with it, as a reader sets it.
	written, err := json.Marshal(page)
	require.NoError(t, err)
	require.Contains(t, string(written), `"first":"page"`)
}

// The canonical text has the keys of every object sorted, so that it is one text for one binding: rewriting it by the rule of sorting changes nothing.
func TestTheCanonicalTextHasItsKeysSortedAtEveryLevel(t *testing.T) {
	for _, e := range examples() {
		t.Run(string(e.source), func(t *testing.T) {
			canonical, err := sourceJSON(mustDecode(t, e.text))
			require.NoError(t, err)
			var tree any
			require.NoError(t, json.Unmarshal(canonical, &tree))
			sorted, err := json.Marshal(tree)
			require.NoError(t, err)
			require.Equal(t, string(sorted), string(canonical))
			require.Contains(t, string(canonical), `"binding":"omniview.binding/v1"`)
			require.Contains(t, string(canonical), `"source":"`+string(e.source)+`"`)
		})
	}
}

func TestAKeyWritesItsAudienceAndItsDigest(t *testing.T) {
	key := keyOf(t, windowAudience(), mustDecode(t, schemaJSON))
	require.Regexp(t, `^person/[0-9a-f]{64}$`, key.String())
	agent := keyOf(t, access.AudienceOf(invocation.ForAgent("s1").Principal()), mustDecode(t, schemaJSON))
	require.Regexp(t, `^agent:"s1"/[0-9a-f]{64}$`, agent.String())
	require.Equal(t, strings.SplitN(key.String(), "/", 2)[1], strings.SplitN(agent.String(), "/", 2)[1], "one binding has one digest, whoever reads it")
	require.Empty(t, Key{}.String())
	// A key is a value that keys a map.
	upstreams := map[Key]int{key: 1}
	upstreams[keyOf(t, windowAudience(), mustDecode(t, schemaJSON))]++
	require.Equal(t, map[Key]int{key: 2}, upstreams)
}

func TestOnlyUnrestrictedCollectionDimensionsAreImplicit(t *testing.T) {
	for _, text := range []string{resourcesJSON, strings.Replace(resourcesJSON, `{"dimension":"zone","match":"oneOf","values":["b","a"]},`, "", 1)} {
		anyTeam := mustDecode(t, text)
		implicit := strings.Replace(text, `,{"dimension":"team","match":"any"}`, "", 1)
		implicit = strings.Replace(implicit, `,"scope":[{"dimension":"team","match":"any"}]`, "", 1)
		empty := strings.Replace(text, `"match":"any"`, `"match":"oneOf","values":[]`, 1)
		key := keyOf(t, windowAudience(), anyTeam)
		require.Equal(t, key, keyOf(t, windowAudience(), mustDecode(t, implicit)))
		require.NotEqual(t, key, keyOf(t, windowAudience(), mustDecode(t, empty)))
		wire, err := anyTeam.MarshalJSON()
		require.NoError(t, err)
		require.Contains(t, string(wire), `"dimension":"team"`, "the catalog must still be able to check the declared dimension")
	}
	// An action's type target, unlike a collection, has no implicit dimensions.
	require.NotEqual(t, keyOf(t, windowAudience(), mustDecode(t, readJSON)),
		keyOf(t, windowAudience(), mustDecode(t, strings.Replace(readJSON, `[{"dimension":"zone","match":"any"}]`, `[]`, 1))))
}

func TestGraphLimitsUseTheVerbsDefaultsAndExactIntegers(t *testing.T) {
	for _, tc := range []struct{ verb, field, defaultValue string }{
		{"find", "limit", "50"}, {"history", "limit", "50"}, {"actionRuns", "limit", "50"},
		{"changes", "limit", "200"}, {"neighbourhood", "maxNodes", "250"}, {"statement", "maxRows", "1000"},
	} {
		t.Run(tc.verb, func(t *testing.T) {
			key := func(raw string) Key {
				b := mustDecode(t, `{"binding":"omniview.binding/v1","source":"graph","read":"`+tc.verb+`","request":`+raw+`}`)
				got := keyOf(t, windowAudience(), b)
				require.Equal(t, got, keyOf(t, windowAudience(), GraphBinding{Read: tc.verb, Request: json.RawMessage(raw)}))
				return got
			}
			with := func(n string) Key { return key(`{"` + tc.field + `":` + n + `}`) }
			omitted := key(`{}`)
			for _, n := range []string{"0", "-0", tc.defaultValue, tc.defaultValue + ".0", tc.defaultValue + "e0"} {
				require.Equal(t, omitted, with(n))
			}
			require.Equal(t, with("1"), with("0.1e1"))
			require.NotEqual(t, omitted, with("1"))
		})
	}
}

func TestSchemaKeyKeepsItsCanonicalDigestRegardlessOfGraphDetail(t *testing.T) {
	const canonical = `{"binding":"omniview.binding/v1","connection":"prod","path":"/spec/size","plugin":"acme","source":"schema","type":"widgets"}`
	binding := mustDecode(t, schemaJSON)
	trimmed := keyOf(t, windowAudience(), binding)
	full, err := KeyOf(windowAudience(), binding, graphquery.DetailFull)
	require.NoError(t, err)
	require.Equal(t, trimmed, full)
	require.Equal(t, fmt.Sprintf("person/%x", sha256.Sum256([]byte(canonical))), trimmed.String())
}

func TestReadKeyKeepsItsCanonicalDigestRegardlessOfGraphDetail(t *testing.T) {
	const canonical = `{"action":"acme.x.v1","binding":"omniview.binding/v1","params":{"kind":"string","value":"w"},"plugin":"acme","source":"read","target":{"route":{"connection":"prod"}}}`
	binding := mustDecode(t, canonical)
	audience := windowAudience()
	trimmed := keyOf(t, audience, binding)
	require.Equal(t, "person/ef91fe415ec4089c4619da00ac0f694404d738c8ea75a7f03f70f9ce741438bc", trimmed.String())
	full, err := KeyOf(audience, binding, graphquery.DetailFull)
	require.NoError(t, err)
	require.Equal(t, trimmed, full)
}

func TestGraphKeysSeparateRunDetailAndPopulationLinks(t *testing.T) {
	for _, read := range []string{"changes", "diff", "actionRuns"} {
		request := `{"runs":true}`
		if read == "actionRuns" {
			request = `{}`
		}
		binding := GraphBinding{Read: read, Request: json.RawMessage(request)}
		trimmed := keyOf(t, windowAudience(), binding)
		full, err := KeyOf(windowAudience(), binding, graphquery.DetailFull)
		require.NoError(t, err)
		require.NotEqual(t, trimmed, full)
		require.NotEqual(t, trimmed.String(), full.String())
	}
	plain := GraphBinding{Read: "changes", Request: json.RawMessage(`{}`)}
	strong := GraphBinding{Read: "changes", Request: json.RawMessage(`{"links":"strong"}`)}
	require.NotEqual(t, keyOf(t, windowAudience(), plain), keyOf(t, windowAudience(), strong))
}

func TestGraphRequestNormalizationKeepsDataAndDropsOnlyDefaults(t *testing.T) {
	for _, tc := range []struct{ read, first, second string }{
		{"find", `{"scope":[],"includeRemoved":false}`, `{}`},
		{"find", `{"scope":[{"dimension":"z","value":""},{"dimension":"a","value":"v"}]}`, `{"scope":[{"dimension":"a","value":"v"},{"dimension":"z","value":""}]}`},
		{"neighbourhood", `{"up":0,"down":1.00,"links":"strong","relationships":[]}`, `{"down":1}`},
		{"changes", `{"up":0,"down":1.00,"links":"strong","relationships":[],"connections":[]}`, `{"down":1,"links":"strong"}`},
		{"changes", `{"links":"all","down":1}`, `{"down":1,"links":"all"}`},
		{"actionRuns", `{"units":[],"limit":50}`, `{}`},
		{"coverage", `{"units":[{"type":"widgets","scope":[]}]}`, `{"units":[{"type":"widgets"}]}`},
		{"statement", `{"params":{"b":12345678901234567890123,"a":null}}`, `{"params":{"a":null,"b":12345678901234567890123}}`},
	} {
		b := GraphBinding{Read: tc.read, Request: json.RawMessage(tc.first)}
		canonical, err := b.MarshalJSON()
		require.NoError(t, err)
		wire := mustDecode(t, string(canonical))
		require.Equal(t, GraphBinding{Read: tc.read, Request: json.RawMessage(tc.second)}, wire)
		require.Equal(t, keyOf(t, windowAudience(), b), keyOf(t, windowAudience(), wire))
	}
}

// A number is kept as the text it was written in, so that no number of a request or of params is changed on its way to the hash.
func TestANumberOfAnOpaqueRequestKeepsItsText(t *testing.T) {
	request := func(n string) Binding {
		return mustDecode(t, `{"binding":"omniview.binding/v1","source":"graph","read":"statement","request":{"params":{"n":`+n+`,"big":12345678901234567890123}}}`)
	}
	fifty := keyOf(t, windowAudience(), request("50"))
	require.Equal(t, fifty, keyOf(t, windowAudience(), request(" 50 ")), "the spaces around a number are not part of it")
	require.NotEqual(t, fifty, keyOf(t, windowAudience(), request("50.0")))
	canonical, err := sourceJSON(request("50"))
	require.NoError(t, err)
	require.Contains(t, string(canonical), `"big":12345678901234567890123`)
}
