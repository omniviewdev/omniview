package viewdata

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The fixtures of these tests name a plugin "acme" and a type "widgets": the package knows no plugin.

const (
	resourcesJSON = `{"binding":"omniview.binding/v1","source":"resources","plugin":"acme","connection":"prod","type":"widgets",` +
		`"scope":[{"dimension":"zone","match":"oneOf","values":["b","a"]},{"dimension":"team","match":"any"}],` +
		`"representation":"native","updates":"none","first":"page"}`
	objectJSON = `{"binding":"omniview.binding/v1","source":"object","plugin":"acme","subject":{"route":{"connection":"prod"},` +
		`"reference":{"address":{"provider":"acme","authority":"auth-1","type":"widgets","scope":[{"dimension":"zone","value":"a"},{"dimension":"team","value":"t"}],"id":"w-1"},` +
		`"incarnation":"inc-1"},"part":{"kind":"gear","name":"g1"}},"representation":"native"}`
	graphJSON = `{"binding":"omniview.binding/v1","source":"graph","read":"neighbourhood",` +
		`"request":{"target":{"pluginID":"acme","route":{"connection":"prod"}},"down":1,"up":0,"relationships":["owns","selects"]}}`
	readJSON = `{"binding":"omniview.binding/v1","source":"read","plugin":"acme","action":"acme.widget-status.v1",` +
		`"target":{"route":{"connection":"prod"},"typeTarget":{"provider":"acme","authority":"auth-1","type":"widgets","scope":[{"dimension":"zone","match":"any"}]}},` +
		`"params":{"kind":"map","value":{"limit":{"kind":"int64","value":"5"},"name":{"kind":"string","value":"w"}}}}`
	schemaJSON = `{"binding":"omniview.binding/v1","source":"schema","plugin":"acme","connection":"prod","type":"widgets","path":"/spec/size"}`
	countsJSON = `{"binding":"omniview.binding/v1","source":"counts","plugin":"acme","connection":"prod","types":["widgets","gadgets","widgets"],` +
		`"scope":[{"dimension":"team","match":"any"},{"dimension":"zone","match":"oneOf","values":["a","b"]}]}`
)

type example struct {
	source Source
	text   string
}

// examples is one binding of every source that has an arm, with every member the arm has.
func examples() []example {
	return []example{
		{SourceResources, resourcesJSON},
		{SourceObject, objectJSON},
		{SourceGraph, graphJSON},
		{SourceRead, readJSON},
		{SourceSchema, schemaJSON},
		{SourceCounts, countsJSON},
	}
}

func mustDecode(t *testing.T, text string) Binding {
	t.Helper()
	b, err := Decode([]byte(text))
	require.NoError(t, err)
	return b
}

// refusal says what the host answers when it refuses a value: its code, and the sentence that names the field.
func refusal(t *testing.T, err error) (string, string) {
	t.Helper()
	var refused *resourcev2.ResourceOperationError
	require.ErrorAs(t, err, &refused)
	return refused.Code, refused.Message
}

func TestEveryArmDecodesWithItsMembers(t *testing.T) {
	scopeOf := func(text string) resourcev2.QueryScope {
		var scope resourcev2.QueryScope
		require.NoError(t, json.Unmarshal([]byte(text), &scope))
		return scope
	}
	incarnation := "inc-1"
	tagged := func(text string) resourcev2.Value {
		var value resourcev2.Value
		require.NoError(t, json.Unmarshal([]byte(text), &value))
		return value
	}
	want := map[string]Binding{
		string(SourceResources): ResourcesBinding{
			Plugin: "acme", Connection: "prod", Type: "widgets", Representation: "native", Updates: UpdatesNone, First: FirstPage,
			Scope: scopeOf(`[{"dimension":"team","match":"any"},{"dimension":"zone","match":"oneOf","values":["a","b"]}]`),
		},
		string(SourceObject): ObjectBinding{
			Plugin: "acme", Representation: "native",
			Subject: resourcev2.Subject{
				Route: resourcev2.AccessRoute{Connection: "prod"},
				Reference: &resourcev2.ResourceReference{
					Address: resourcev2.ResourceAddress{
						Provider: "acme", Authority: "auth-1", Type: "widgets", ID: "w-1",
						Scope: []resourcev2.ScopeEntry{{Dimension: "team", Value: "t"}, {Dimension: "zone", Value: "a"}},
					},
					Incarnation: &incarnation,
				},
				Part: &resourcev2.Part{Kind: "gear", Name: "g1"},
			},
		},
		string(SourceGraph): GraphBinding{
			Read:    "neighbourhood",
			Request: json.RawMessage(`{"down":1,"relationships":["owns","selects"],"target":{"pluginID":"acme","route":{"connection":"prod"}}}`),
		},
		string(SourceRead): ReadBinding{
			Plugin: "acme", Action: "acme.widget-status.v1",
			Target: ActionTarget{
				Route: resourcev2.AccessRoute{Connection: "prod"},
				TypeTarget: &resourcev2.TypeActionTarget{
					Provider: "acme", Authority: "auth-1", Type: "widgets", Scope: scopeOf(`[{"dimension":"zone","match":"any"}]`),
				},
			},
			Params: tagged(`{"kind":"map","value":{"limit":{"kind":"int64","value":"5"},"name":{"kind":"string","value":"w"}}}`),
		},
		string(SourceSchema): SchemaBinding{Plugin: "acme", Connection: "prod", Type: "widgets", Path: "/spec/size"},
		// A constraint that selects every value is dropped, and the types are in one order, each once.
		string(SourceCounts): CountsBinding{
			Plugin: "acme", Connection: "prod", Types: []string{"gadgets", "widgets"}, Scope: scopeOf(`[{"dimension":"zone","match":"oneOf","values":["a","b"]}]`),
		},
	}
	for _, e := range examples() {
		t.Run(string(e.source), func(t *testing.T) {
			got := mustDecode(t, e.text)
			require.Equal(t, e.source, got.Source())
			require.Equal(t, want[string(e.source)], got)
		})
	}
}

func TestAnObjectBindingCanRequireAPointReadOfATypeThatIsNotSensitive(t *testing.T) {
	guarded := strings.Replace(objectJSON, `"source":"object"`, `"source":"object","require":"pointNotSensitive"`, 1)
	b, err := Decode([]byte(guarded))
	require.NoError(t, err)
	written, err := b.MarshalJSON()
	require.NoError(t, err)
	require.Contains(t, string(written), `"require":"pointNotSensitive"`, "the requirement is part of the binding, and so of its key")

	// A member that is written asks for something: an empty one is not the omission that asks for nothing.
	for _, asked := range []string{`"anything"`, `""`} {
		_, err = Decode([]byte(strings.Replace(objectJSON, `"source":"object"`, `"source":"object","require":`+asked, 1)))
		code, message := refusal(t, err)
		require.Equal(t, codeInvalid, code, asked)
		require.Equal(t, `Binding field "require" must be "pointNotSensitive".`, message, asked)
	}
}

func TestAnArmThatIsLeftToItsDefaultsReadsThem(t *testing.T) {
	minimal := `{"binding":"omniview.binding/v1","source":"resources","plugin":"acme","connection":"prod","type":"widgets"}`
	require.Equal(t,
		ResourcesBinding{Plugin: "acme", Connection: "prod", Type: "widgets", Updates: UpdatesIfSupported, First: FirstNone},
		mustDecode(t, minimal))
	// An empty scope is no scope: the binding that says nothing of it and the one that says an empty one are one binding.
	require.Equal(t, mustDecode(t, minimal), mustDecode(t, strings.Replace(minimal, `"type":"widgets"`, `"type":"widgets","scope":[]`, 1)))
	// An action that takes no input and runs on the plugin has no params and no target.
	got := mustDecode(t, `{"binding":"omniview.binding/v1","source":"read","plugin":"acme","action":"acme.ping.v1"}`)
	require.Equal(t, ReadBinding{Plugin: "acme", Action: "acme.ping.v1", Target: ActionTarget{}, Params: resourcev2.Value{Kind: "null"}}, got)
	encoded, err := json.Marshal(got)
	require.NoError(t, err)
	require.JSONEq(t, `{"binding":"omniview.binding/v1","source":"read","plugin":"acme","action":"acme.ping.v1","target":{},"params":{"kind":"null"}}`, string(encoded))
}

func TestABindingMarshalsToAValueThatDecodesToItself(t *testing.T) {
	for _, e := range examples() {
		t.Run(string(e.source), func(t *testing.T) {
			got := mustDecode(t, e.text)
			encoded, err := json.Marshal(got)
			require.NoError(t, err)
			require.Equal(t, got, mustDecode(t, string(encoded)))
			// Writing it again writes the same text.
			again, err := json.Marshal(mustDecode(t, string(encoded)))
			require.NoError(t, err)
			require.Equal(t, string(encoded), string(again))
		})
	}
}

// The four scopes of an action each name what the action runs on with the members that the scope has, and the target of the binding says the scope of the action.
func TestAReadBindingRunsOnEveryScopeOfAnAction(t *testing.T) {
	const (
		head      = `{"binding":"omniview.binding/v1","source":"read","plugin":"acme","action":"acme.x.v1"`
		route     = `"route":{"connection":"prod"}`
		reference = `"reference":{"address":{"provider":"acme","authority":"auth-1","type":"widgets","scope":[],"id":"w-1"}}`
		typed     = `"typeTarget":{"provider":"acme","authority":"auth-1","type":"widgets","scope":[]}`
	)
	cases := []struct {
		name   string
		text   string
		target string
		scope  sdkaction.Scope
	}{
		{"a plugin action, with no target", head + `}`, `{}`, sdkaction.ScopePlugin},
		{"a plugin action, with an empty target", head + `,"target":{}}`, `{}`, sdkaction.ScopePlugin},
		{"a connection action", head + `,"target":{` + route + `}}`, `{` + route + `}`, sdkaction.ScopeConnection},
		{"an instance action", head + `,"target":{` + route + `,` + reference + `}}`, `{` + route + `,` + reference + `}`, sdkaction.ScopeInstance},
		{"a type action", head + `,"target":{` + route + `,` + typed + `}}`, `{` + route + `,` + typed + `}`, sdkaction.ScopeType},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := mustDecode(t, c.text).(ReadBinding)
			require.True(t, ok)
			require.Equal(t, c.scope, got.Target.Scope())
			encoded, err := json.Marshal(got.Target)
			require.NoError(t, err)
			require.JSONEq(t, c.target, string(encoded))
		})
	}
	// A target that names a type and a resource says it is for a type, and the binding that holds it is refused.
	both := ActionTarget{
		Route:      resourcev2.AccessRoute{Connection: "prod"},
		Reference:  &resourcev2.ResourceReference{},
		TypeTarget: &resourcev2.TypeActionTarget{},
	}
	require.Equal(t, sdkaction.ScopeType, both.Scope())
}

func TestAValueBuiltInGoIsHeldToTheRulesOfTheDecoder(t *testing.T) {
	bad := "\xff"
	route := resourcev2.AccessRoute{Connection: "prod"}
	address := resourcev2.ResourceAddress{Provider: "acme", Authority: "auth", Type: "widgets", ID: "w"}
	deep := nullValue()
	for range 32 {
		deep = resourcev2.Value{Kind: "list", List: []resourcev2.Value{deep}}
	}
	for _, b := range []Binding{
		ResourcesBinding{Plugin: "", Connection: "prod", Type: "widgets", Updates: UpdatesNone, First: FirstNone},
		ResourcesBinding{Plugin: "acme", Connection: "prod", Type: "widgets", Updates: "always", First: FirstNone},
		ObjectBinding{Plugin: "acme", Subject: resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: "prod"}}},
		GraphBinding{Read: "find", Request: json.RawMessage(`[1]`)},
		GraphBinding{Read: "find", Request: json.RawMessage(`{"target":{"pluginID":"acme"},"target":{"route":{"connection":"prod"}}}`)},
		GraphBinding{Read: "future", Request: json.RawMessage(`{"items":[{"x":1,"\u0078":2}]}`)},
		GraphBinding{Read: "future", Request: json.RawMessage(`{"text":"\ud800"}`)},
		GraphBinding{Read: "future", Request: json.RawMessage(`{"text":"` + bad + `"}`)},
		GraphBinding{Read: "find", Request: json.RawMessage(`{"target":{"route":{"connection":"prod"},"Route":{"connection":"dev"}}}`)},
		GraphBinding{Read: "find", Request: json.RawMessage(`{"limit":50.00000000000000000001}`)},
		GraphBinding{Read: "future", Request: json.RawMessage(`{"text":"` + strings.Repeat("x", MaxBindingBytes-32) + `"}`)},
		GraphBinding{Read: "find", Request: json.RawMessage(`{` + strings.Repeat(" ", MaxBindingBytes-32) + `}`)},
		GraphBinding{Read: "future", Request: json.RawMessage(`{"items":` + strings.Repeat("[", 63) + `0` + strings.Repeat("]", 63) + `}`)},
		ReadBinding{Plugin: "acme", Action: "a", Target: ActionTarget{Route: resourcev2.AccessRoute{Connection: bad}}},
		ReadBinding{Plugin: "acme", Action: "a", Target: ActionTarget{Route: route, Reference: &resourcev2.ResourceReference{Address: address, Incarnation: &bad}}},
		ReadBinding{Plugin: "acme", Action: "a", Target: ActionTarget{Route: route, TypeTarget: &resourcev2.TypeActionTarget{Provider: "\xc3", Authority: "\xa9", Type: "t"}}},
		ReadBinding{Plugin: "acme", Action: "a", Params: resourcev2.Value{String: bad}},
		ReadBinding{Plugin: "acme", Action: "a", Params: resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{bad: nullValue()}}},
		ReadBinding{Plugin: "acme", Action: "a", Params: resourcev2.Value{Kind: "string", String: strings.Repeat("x", 70<<10)}},
		ReadBinding{Plugin: "acme", Action: "a", Params: deep},
		ResourcesBinding{Plugin: "acme", Connection: "prod", Type: "widgets", Updates: UpdatesNone, First: FirstNone,
			Scope: resourcev2.QueryScope{{Dimension: "team", Match: "any"}, {Dimension: "team", Match: "any"}}},
		ResourcesBinding{Plugin: "acme", Connection: "prod", Type: "widgets", Updates: UpdatesNone, First: FirstNone,
			Scope: resourcev2.QueryScope{{Dimension: strings.Repeat("a", MaxBindingBytes), Match: "any"}}},
		ReadBinding{Plugin: "acme", Action: "a", Target: ActionTarget{Route: resourcev2.AccessRoute{Connection: ""}, Reference: &resourcev2.ResourceReference{}}},
		SchemaBinding{Plugin: "acme", Connection: "prod", Type: "widgets", Path: "spec"},
		CountsBinding{Plugin: "acme", Connection: "prod", Types: nil, Scope: nil},
		CountsBinding{Plugin: "acme", Connection: "prod", Types: []string{"widgets", ""}, Scope: nil},
		CountsBinding{Plugin: "acme", Connection: "prod", Types: make([]string, MaxCountTypes+1), Scope: nil},
	} {
		_, err := json.Marshal(b)
		require.Error(t, err, "%T", b)
		_, err = KeyOf(windowAudience(), b, graphquery.DetailTrimmed)
		require.Error(t, err, "%T", b)
	}
}

type refusalCase struct {
	name    string
	text    string
	code    string
	message string
}

func refusals() []refusalCase {
	const (
		head      = `"binding":"omniview.binding/v1"`
		resources = `{` + head + `,"source":"resources","plugin":"acme","connection":"prod","type":"widgets"`
		schema    = `{` + head + `,"source":"schema","plugin":"acme","connection":"prod","type":"widgets"`
		target    = `"route":{"connection":"prod"}`
		address   = `{"provider":"acme","authority":"auth-1","type":"widgets","scope":[],"id":"w-1"}`
		object    = `{` + head + `,"source":"object","plugin":"acme","subject":`
		graph     = `{` + head + `,"source":"graph","read":"find"`
		read      = `{` + head + `,"source":"read","plugin":"acme","action":"acme.x.v1"`
	)
	invalid, unsupported := codeInvalid, codeUnsupported
	many := func(n int, entry string) string {
		entries := make([]string, n)
		for i := range entries {
			entries[i] = `{"dimension":"d` + strconv.Itoa(i) + `",` + entry + `}`
		}
		return "[" + strings.Join(entries, ",") + "]"
	}
	manyDimensions := func(n int) string { return many(n, `"match":"any"`) }
	return []refusalCase{
		// The text is not a binding at all.
		{"not json", `{`, invalid, `Binding field "binding" is not one JSON value.`},
		{"a list", `[]`, invalid, `Binding field "binding" is not a JSON object.`},
		{"null", `null`, invalid, `Binding field "binding" is not a JSON object.`},
		{"a string", `"SENTINEL"`, invalid, `Binding field "binding" is not a JSON object.`},
		{"a member twice", `{` + head + `,"source":"schema","source":"SENTINEL"}`, invalid, `Binding field "binding" is not one JSON value.`},
		{"nothing", ``, invalid, `Binding field "binding" is not one JSON value.`},
		// The version and the source.
		{"no version", `{"source":"schema"}`, invalid, `Binding field "binding" must be "omniview.binding/v1".`},
		{"another version", `{"binding":"omniview.binding/SENTINEL","source":"schema"}`, invalid, `Binding field "binding" must be "omniview.binding/v1".`},
		{"a version that is not a string", `{"binding":5,"source":"schema"}`, invalid, `Binding field "binding" must be a string.`},
		{"no source", `{` + head + `}`, invalid, `Binding field "source" is required.`},
		{"a source that is not defined", `{` + head + `,"source":"SENTINEL"}`, invalid, `Binding field "source" is not a source that this version defines.`},
		{"a source that is not a string", `{` + head + `,"source":["SENTINEL"]}`, invalid, `Binding field "source" must be a string.`},
		{"the problems source", `{` + head + `,"source":"problems"}`, unsupported, `Binding field "source" names a source that this version reserves and does not read.`},
		{"the telemetry source", `{` + head + `,"source":"telemetry"}`, unsupported, `Binding field "source" names a source that this version reserves and does not read.`},
		// A member that the arm does not define: one that no arm defines, and one that another arm does.
		{"an unknown member", schema + `,"colour":"SENTINEL"}`, invalid, `Binding field "colour" is not defined for source "schema".`},
		{"a member of another arm", resources + `,"action":"SENTINEL"}`, invalid, `Binding field "action" is not defined for source "resources".`},
		// What a reader chooses for itself is a member of no binding: a projection and the visibility of a panel are never part of one.
		{"a projection", resources + `,"projection":{"fields":["/SENTINEL"]}}`, invalid, `Binding field "projection" is not defined for source "resources".`},
		{"a visibility", schema + `,"visible":false}`, invalid, `Binding field "visible" is not defined for source "schema".`},
		{"a first member outside the resources arm", schema + `,"first":"page"}`, invalid, `Binding field "first" is not defined for source "schema".`},
		{"a member of another arm, on the graph", graph + `,"request":{},"action":"SENTINEL"}`, invalid, `Binding field "action" is not defined for source "graph".`},
		{"first member left over, in order", schema + `,"zeta":1,"alpha":2}`, invalid, `Binding field "alpha" is not defined for source "schema".`},
		{"an unknown member with a name that is unsafe to repeat", schema + `,"a b":"SENTINEL"}`, invalid, `Binding field (unnamed) is not defined for source "schema".`},
		{"an unknown member with a long name", schema + `,"` + strings.Repeat("a", 65) + `":1}`, invalid, `Binding field (unnamed) is not defined for source "schema".`},
		// Members that an arm needs.
		{"resources without a plugin", `{` + head + `,"source":"resources","connection":"prod","type":"widgets"}`, invalid, `Binding field "plugin" is required.`},
		{"resources without a connection", `{` + head + `,"source":"resources","plugin":"acme","type":"widgets"}`, invalid, `Binding field "connection" is required.`},
		{"resources without a type", `{` + head + `,"source":"resources","plugin":"acme","connection":"prod"}`, invalid, `Binding field "type" is required.`},
		{"object without a subject", `{` + head + `,"source":"object","plugin":"acme"}`, invalid, `Binding field "subject" must name a resource.`},
		{"graph without a verb", `{` + head + `,"source":"graph","request":{}}`, invalid, `Binding field "read" is required.`},
		{"graph without a request", graph + `}`, invalid, `Binding field "request" is required.`},
		{"read without an action", `{` + head + `,"source":"read","plugin":"acme"}`, invalid, `Binding field "action" is required.`},
		{"schema without a type", `{` + head + `,"source":"schema","plugin":"acme","connection":"prod"}`, invalid, `Binding field "type" is required.`},
		// Tokens.
		{"a plugin that is not a string", `{` + head + `,"source":"schema","plugin":["SENTINEL"],"connection":"prod","type":"widgets"}`, invalid, `Binding field "plugin" must be a string.`},
		{"a plugin that is null", `{` + head + `,"source":"schema","plugin":null,"connection":"prod","type":"widgets"}`, invalid, `Binding field "plugin" must be a string.`},
		{"a plugin that is empty", `{` + head + `,"source":"schema","plugin":"","connection":"prod","type":"widgets"}`, invalid, `Binding field "plugin" is required.`},
		{"a plugin over its cap", `{` + head + `,"source":"schema","plugin":"` + strings.Repeat("p", 257) + `","connection":"prod","type":"widgets"}`, invalid, `Binding field "plugin" is over its cap of 256 bytes.`},
		{"a plugin with a control character", `{` + head + `,"source":"schema","plugin":"ac\u0001me","connection":"prod","type":"widgets"}`, invalid, `Binding field "plugin" is not valid.`},
		{"an unpaired surrogate", `{` + head + `,"source":"schema","plugin":"\ud800","connection":"prod","type":"widgets"}`, invalid, `Binding field "binding" is not one JSON value.`},
		// Enums.
		{"updates that is not a word", resources + `,"updates":"SENTINEL"}`, invalid, `Binding field "updates" must be one of ifSupported, none.`},
		{"updates that is required", resources + `,"updates":"required"}`, invalid, `Binding field "updates" must be one of ifSupported, none.`},
		{"first that is not a word", resources + `,"first":"SENTINEL"}`, invalid, `Binding field "first" must be one of none, page.`},
		// Scopes.
		{"a scope that is not a list", resources + `,"scope":"SENTINEL"}`, invalid, `Binding field "scope" is not valid.`},
		{"a scope that is null", resources + `,"scope":null}`, invalid, `Binding field "scope" must not be null.`},
		{"a scope that repeats a dimension", resources + `,"scope":[{"dimension":"z","match":"any"},{"dimension":"z","match":"any"}]}`, invalid, `Binding field "scope" is not valid.`},
		{"a scope entry with a member it lacks", resources + `,"scope":[{"dimension":"z","match":"any","colour":"SENTINEL"}]}`, invalid, `Binding field "scope" is not valid.`},
		{"a scope with 64 entries and one more", resources + `,"scope":` + manyDimensions(65) + `}`, invalid, `Binding field "scope" is over its cap of 64 entries.`},
		// Subjects.
		{"a subject with no reference", object + `{` + target + `}}`, invalid, `Binding field "subject" must name a resource.`},
		{"a subject with a member it lacks", object + `{` + target + `,"reference":{"address":` + address + `},"colour":"SENTINEL"}}`, invalid, `Binding field "subject" is not valid.`},
		{"a subject with an incarnation that is null", object + `{` + target + `,"reference":{"address":` + address + `,"incarnation":null}}}`, invalid, `Binding field "subject" is not valid.`},
		{"a null optional part", object + `{` + target + `,"reference":{"address":` + address + `},"part":null}}`, invalid, `Binding field "subject" is not valid.`},
		{"a case alias inside a part", strings.Replace(objectJSON, `"kind":"gear"`, `"kind":"gear","Kind":"SENTINEL"`, 1), invalid, `Binding field "subject" is not valid.`},
		{"a case alias on a subject", strings.Replace(objectJSON, `"reference"`, `"Reference"`, 1), invalid, `Binding field "subject" is not valid.`},
		{"a subject with a part and no kind", object + `{` + target + `,"reference":{"address":` + address + `},"part":{"kind":"","name":"n"}}}`, invalid, `Binding field "subject" is not valid.`},
		{"a subject that is null", object + `null}`, invalid, `Binding field "subject" must not be null.`},
		{"an address with 65 identity dimensions", object + `{` + target + `,"reference":{"address":{"provider":"acme","authority":"a","type":"widgets","id":"w","scope":` +
			many(65, `"value":"v"`) + `}}}}`, invalid, `Binding field "subject" is over its cap of 64 entries.`},
		// Graph reads.
		{"a verb that is not lower camel case", `{` + head + `,"source":"graph","read":"Find","request":{}}`, invalid, `Binding field "read" must be a lower camel case word.`},
		{"a verb that is a path", `{` + head + `,"source":"graph","read":"a/b","request":{}}`, invalid, `Binding field "read" must be a lower camel case word.`},
		{"a verb over its cap", `{` + head + `,"source":"graph","read":"` + strings.Repeat("a", 33) + `","request":{}}`, invalid, `Binding field "read" is over its cap of 32 bytes.`},
		{"a request that is a list", graph + `,"request":["SENTINEL"]}`, invalid, `Binding field "request" must be an object.`},
		{"a request that is null", graph + `,"request":null}`, invalid, `Binding field "request" must be an object.`},
		{"a repeated graph target", graph + `,"request":{"target":{"pluginID":"acme"},"target":{"route":{"connection":"prod"}}}}`, invalid, `Binding field "binding" is not one JSON value.`},
		{"a repeated nested graph member", graph + `,"request":{"scope":[{"dimension":"a","dimension":"b","value":"v"}]}}`, invalid, `Binding field "binding" is not one JSON value.`},
		{"a graph target with a case alias", graph + `,"request":{"target":{"pluginID":"acme","PluginID":"SENTINEL"}}}`, invalid, `Binding field "request" is not valid.`},
		{"a null graph limit", graph + `,"request":{"limit":null}}`, invalid, `Binding field "request" is not valid.`},
		{"a null graph reference", graph + `,"request":{"target":{"reference":null}}}`, invalid, `Binding field "request" is not valid.`},
		{"a null statement params object", `{` + head + `,"source":"graph","read":"statement","request":{"params":null}}`, invalid, `Binding field "request" is not valid.`},
		{"a fractional graph limit", graph + `,"request":{"limit":50.0000000000000000001}}`, invalid, `Binding field "request" is not valid.`},
		{"a graph limit over the hub bound", graph + `,"request":{"limit":251}}`, invalid, `Binding field "request" is not valid.`},
		// Read actions.
		{"a target that names a resource and a type", read + `,"target":{` + target + `,"reference":{"address":` + address + `},"typeTarget":{"provider":"p","authority":"a","type":"t","scope":[]}}}`, invalid,
			`Binding field "target" must name a resource or a type, not both.`},
		{"a target that names a resource and no route", read + `,"target":{"reference":{"address":` + address + `}}}`, invalid, `Binding field "target" needs a route.`},
		{"a target that names a type and no route", read + `,"target":{"typeTarget":{"provider":"p","authority":"a","type":"t","scope":[]}}}`, invalid, `Binding field "target" needs a route.`},
		{"a target whose type has no name", read + `,"target":{` + target + `,"typeTarget":{"provider":"p","authority":"a","type":"","scope":[]}}}`, invalid, `Binding field "target" is not valid.`},
		{"a target with a member it lacks", read + `,"target":{` + target + `,"colour":"SENTINEL"}}`, invalid, `Binding field "target" is not valid.`},
		{"a target with an empty route", read + `,"target":{"route":{"connection":""}}}`, invalid, `Binding field "target" is not valid.`},
		{"a case alias on a route", read + `,"target":{` + target + `,"Route":{"connection":"SENTINEL"}}}`, invalid, `Binding field "target" is not valid.`},
		{"a null reference", read + `,"target":{` + target + `,"reference":null}}`, invalid, `Binding field "target" is not valid.`},
		{"a null type target", read + `,"target":{"typeTarget":null}}`, invalid, `Binding field "target" is not valid.`},
		{"a null route", read + `,"target":{"route":null}}`, invalid, `Binding field "target" is not valid.`},
		{"a repeated params key", read + `,"params":{"kind":"map","value":{"a":{"kind":"null"},"\u0061":{"kind":"null"}}}}`, invalid, `Binding field "binding" is not one JSON value.`},
		{"params that is null", read + `,"params":null}`, invalid, `Binding field "params" must not be null.`},
		{"params that is not a tagged value", read + `,"params":{"limit":5}}`, invalid, `Binding field "params" is not valid.`},
		{"params that is a number that does not fit", read + `,"params":{"kind":"int64","value":"SENTINEL"}}`, invalid, `Binding field "params" is not valid.`},
		{"params over its cap", read + `,"params":{"kind":"string","value":"` + strings.Repeat("x", MaxParamsBytes) + `"}}`, invalid, `Binding field "params" is over its cap of 65536 bytes.`},
		// Schema paths.
		{"a path that is not a pointer", schema + `,"path":"spec/SENTINEL"}`, invalid,
			`Binding field "path" must be an RFC 6901 pointer of at most 512 bytes and 32 steps.`},
		{"a path with a bad escape", schema + `,"path":"/a~2"}`, invalid, `Binding field "path" must be an RFC 6901 pointer of at most 512 bytes and 32 steps.`},
		{"a path with too many steps", schema + `,"path":"` + strings.Repeat("/a", 33) + `"}`, invalid, `Binding field "path" must be an RFC 6901 pointer of at most 512 bytes and 32 steps.`},
		// The caps of the whole value.
		{"a binding over its cap", resources + `}` + strings.Repeat(" ", MaxBindingBytes), invalid, `Binding field "binding" is over its cap of 16384 bytes.`},
		{"a large non-params object before validation", graph + `,"request":{"params":"` + strings.Repeat("x", 70<<10) + `","a":1,"a":2}}`, invalid, `Binding field "binding" is over its cap of 16384 bytes.`},
		{"a large params object before validation", read + `,"params":{"value":"` + strings.Repeat("x", 70<<10) + `","kind":0,"kind":1}}`, invalid, `Binding field "params" is over its cap of 65536 bytes.`},
		{"the explicit defaults cross the binding cap", resources + `,"scope":[{"dimension":"` + strings.Repeat("x", MaxBindingBytes-len(resources)-50) + `","match":"any"}]}`, invalid, `Binding field "binding" is over its cap of 16384 bytes.`},
		{"a value over every cap", resources + `}` + strings.Repeat(" ", MaxBindingBytes+MaxParamsBytes), invalid, `Binding field "binding" is over its cap of 81920 bytes.`},
	}
}

func TestEveryRefusalNamesItsFieldAndRepeatsNoValue(t *testing.T) {
	for _, c := range refusals() {
		t.Run(c.name, func(t *testing.T) {
			b, err := Decode([]byte(c.text))
			require.Nil(t, b)
			code, message := refusal(t, err)
			require.Equal(t, c.code, code)
			require.Equal(t, c.message, message)
			require.NotContains(t, message, "SENTINEL", "a value of the binding is repeated")
		})
	}
}

func TestTheCapsAreTheirOwnLimit(t *testing.T) {
	const head = `{"binding":"omniview.binding/v1","source":"resources","plugin":"acme","connection":"prod","type":"widgets"`
	scope := func(n int) string {
		entries := make([]string, n)
		for i := range entries {
			entries[i] = `{"dimension":"d` + strconv.Itoa(i) + `","match":"any"}`
		}
		return `,"scope":[` + strings.Join(entries, ",") + `]}`
	}
	got, ok := mustDecode(t, head+scope(MaxScopeEntries)).(ResourcesBinding)
	require.True(t, ok)
	require.Len(t, got.Scope, MaxScopeEntries)
	// A binding of exactly the cap is read, and one byte more is not.
	pad := MaxBindingBytes - len(head+"}")
	_, err := Decode([]byte(head + "}" + strings.Repeat(" ", pad)))
	require.NoError(t, err)
	_, err = Decode([]byte(head + "}" + strings.Repeat(" ", pad+1)))
	require.Error(t, err)
	// The params of a read binding have a cap of their own, and do not count against the binding's.
	const read = `{"binding":"omniview.binding/v1","source":"read","plugin":"acme","action":"acme.x.v1","params":`
	value := func(n int) string { return `{"kind":"string","value":"` + strings.Repeat("x", n) + `"}` }
	exact := MaxParamsBytes - len(value(0))
	_, err = Decode([]byte(read + value(exact) + `}`))
	require.NoError(t, err)
	_, err = Decode([]byte(read + value(exact+1) + `}`))
	require.Error(t, err)
}

const stringRead = `{"binding":"omniview.binding/v1","source":"read","plugin":"acme","action":"a","params":{"kind":"string","value":"`

func TestCanonicalEncodingAtTheEscapingBoundary(t *testing.T) {
	for _, char := range []string{"<", ">", "&", "\u2028", "\u2029"} {
		text := strings.Repeat(char, (MaxParamsBytes-len(`{"kind":"string","value":""}`))/len(char))
		raw := stringRead + text + `"}}`
		b := mustDecode(t, strings.Replace(raw, `"params":`, `"\u0070arams" : `, 1))
		canonical, err := b.MarshalJSON()
		require.NoError(t, err)
		require.True(t, bytes.Contains(canonical, []byte(text)))
		require.Equal(t, b, mustDecode(t, string(canonical)))
		require.Equal(t, keyOf(t, windowAudience(), b), keyOf(t, windowAudience(), ReadBinding{
			Plugin: "acme", Action: "a", Params: resourcev2.Value{Kind: "string", String: text},
		}))
	}
}

func TestAProjectionOfAnotherSourceIsRefused(t *testing.T) {
	require.NoError(t, Projection{}.CheckFor(mustDecode(t, graphJSON)))
	for _, e := range examples() {
		b := mustDecode(t, e.text)
		delivers := e.source == SourceResources || e.source == SourceObject
		for field, p := range map[string]Projection{
			"fields":      {Fields: []string{"/a"}},
			"facts":       {Facts: []string{"ready"}},
			"displayName": {DisplayName: true},
		} {
			err := p.CheckFor(b)
			if delivers {
				require.NoError(t, err, "%s %s", e.source, field)
				continue
			}
			code, message := refusal(t, err)
			require.Equal(t, codeInvalid, code)
			require.Equal(t, fmt.Sprintf("Projection field %q is not defined for source %q.", field, e.source), message)
		}
	}
}

// bindingSeeds are what the fuzz target starts from: a binding of every arm, and the shapes of refusal that the decoder's table holds.
func bindingSeeds() [][]byte {
	var seeds [][]byte
	for _, e := range examples() {
		seeds = append(seeds, []byte(e.text))
	}
	for _, c := range refusals() {
		seeds = append(seeds, []byte(c.text))
	}
	for _, char := range []string{"<", ">", "&", "\u2028", "\u2029"} {
		for _, n := range []int{11_000, (MaxParamsBytes - len(`{"kind":"string","value":""}`)) / len(char)} {
			seeds = append(seeds, []byte(stringRead+strings.Repeat(char, n)+`"}}`))
		}
	}
	for _, text := range []string{"\xff", `\ud800`, `\udfff`, `\ud83d\ude00`, `\u003c\u003e\u0026\u2028\u2029`} {
		seeds = append(seeds, []byte(stringRead+text+`"}}`))
	}
	return append(seeds, nil, []byte(`{}`), []byte(`{"binding":"omniview.binding/v1","source":"schema","plugin":"a","connection":"b","type":"c","path":"/~0~1"}`))
}

// A refusal is one sentence that names a field, and a field name is at most 64 bytes: a sentence longer than this one repeats something of the binding.
const longestRefusal = 160

func FuzzDecode(f *testing.F) {
	for _, seed := range bindingSeeds() {
		f.Add(seed)
	}
	audience := windowAudience()
	f.Fuzz(func(t *testing.T, data []byte) {
		b, err := Decode(data)
		if err != nil {
			require.Nil(t, b)
			code, message := refusal(t, err)
			require.Contains(t, []string{codeInvalid, codeUnsupported}, code)
			require.LessOrEqual(t, len(message), longestRefusal, "a refusal is a sentence, and holds no value of the binding")
			return
		}
		// What is read is valid, writes itself, and is read again as itself, under the same key.
		encoded, err := b.MarshalJSON()
		require.NoError(t, err)
		assertWireSize(t, encoded)
		again, err := Decode(encoded)
		require.NoError(t, err)
		require.Equal(t, b, again)
		first, err := KeyOf(audience, b, graphquery.DetailTrimmed)
		require.NoError(t, err)
		second, err := KeyOf(audience, again, graphquery.DetailTrimmed)
		require.NoError(t, err)
		require.Equal(t, first, second)
		canonical, err := again.MarshalJSON()
		require.NoError(t, err)
		require.Equal(t, encoded, canonical)
		require.False(t, bytes.ContainsAny(canonical, "\n"), "the canonical text has no line break")
	})
}

func assertWireSize(t *testing.T, data []byte) {
	t.Helper()
	var members map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &members))
	size := len(members["params"])
	require.LessOrEqual(t, size, MaxParamsBytes)
	require.LessOrEqual(t, len(data)-size, MaxBindingBytes)
}
