package resourcecatalog

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"math/big"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// fieldsAt navigates path and lists the fields below it by name; item and
// map-value entries are named "<item>" and "<mapValue>".
func fieldsAt(t *testing.T, schema *Schema, path ...PathSegment) map[string]FieldInfo {
	t.Helper()
	out := map[string]FieldInfo{}
	for _, f := range navigate(t, schema, DefaultPolicy(), path...).Fields {
		name := f.Segment.Name
		if f.Segment.Kind != SegmentField {
			name = "<" + f.Segment.Kind + ">"
		}
		out[name] = f
	}
	return out
}

func requireNoHints(t *testing.T, name string, f FieldInfo) {
	t.Helper()
	if f.Default != nil || f.Examples != nil {
		t.Fatalf("%s must carry no default and no examples: default %q examples %q", name, f.Default, texts(f.Examples))
	}
}

func requireHints(t *testing.T, name string, f FieldInfo, def string) {
	t.Helper()
	if string(f.Default) != def {
		t.Fatalf("%s default = %q, want %q", name, f.Default, def)
	}
}

func TestSensitiveFieldsCarryNoDefaultAndNoExamples(t *testing.T) {
	schema := fixtureSchema(t, d2020, `{"type":"object","properties":{
		"password": {"type": "string", "writeOnly": true, "default": "x", "examples": ["a"]},
		"marked":   {"type": "string", "x-sensitive": true, "default": "x"},
		"pw":       {"type": "string", "format": "password", "default": "x", "examples": ["a"]},
		"blob":     {"type": "string", "format": "byte", "default": "eA=="},
		"bin":      {"type": "string", "format": "binary", "examples": ["x"]},
		"open":     {"type": "string", "default": "fine", "examples": ["e"]}
	}}`)
	fields := fieldsAt(t, schema)
	for _, name := range []string{"password", "marked", "pw", "blob", "bin"} {
		requireNoHints(t, name, fields[name])
	}
	if !fields["password"].WriteOnly {
		t.Fatal("a write-only field still says so")
	}
	requireHints(t, "open", fields["open"], `"fine"`)
	if len(fields["open"].Examples) != 1 {
		t.Fatalf("open examples = %q", texts(fields["open"].Examples))
	}
}

func TestNothingBeneathASensitiveAncestorCarriesAHint(t *testing.T) {
	schema := fixtureSchema(t, d2020, `{"type":"object","properties":{
		"creds": {"type": "object", "writeOnly": true, "properties": {
			"user":   {"type": "string", "default": "u", "examples": ["e"]},
			"nested": {"type": "object", "properties": {"deep": {"type": "string", "default": "d"}}}}},
		"tokens": {"type": "array", "x-sensitive": true, "items": {"type": "object", "default": {"v": "d"}, "properties": {"v": {"type": "string", "default": "d"}}}},
		"list":   {"type": "array", "items": {"type": "string", "format": "password", "default": "d"}},
		"bag":    {"type": "object", "format": "password", "additionalProperties": {"type": "string", "default": "d", "examples": ["e"]}},
		"secrets": {"type": "object", "additionalProperties": {"type": "string", "format": "byte", "default": "ZA=="}},
		"plainTree": {"type": "object", "properties": {"v": {"type": "string", "default": "keep"}}}
	}}`)
	for _, c := range []struct {
		name string
		path []PathSegment
		key  string
	}{
		{"object children", []PathSegment{field("creds")}, "user"},
		{"grandchildren", []PathSegment{field("creds"), field("nested")}, "deep"},
		{"array items", []PathSegment{field("tokens"), itemSegment()}, "v"},
		{"the item itself", []PathSegment{field("tokens")}, "<item>"},
		{"a password item", []PathSegment{field("list")}, "<item>"},
		{"map values", []PathSegment{field("bag")}, "<mapValue>"},
		{"byte map values", []PathSegment{field("secrets")}, "<mapValue>"},
	} {
		fields := fieldsAt(t, schema, c.path...)
		f, ok := fields[c.key]
		if !ok {
			t.Fatalf("%s: %q is not listed in %v", c.name, c.key, fields)
		}
		requireNoHints(t, c.name, f)
	}
	requireHints(t, "plainTree.v", fieldsAt(t, schema, field("plainTree"))["v"], `"keep"`)
}

func TestReferencesToSensitiveSchemasCarryNoHint(t *testing.T) {
	schema := fixtureSchema(t, d2020, `{"type":"object","properties":{
		"viaRef":    {"$ref": "#/$defs/secretString", "default": "x"},
		"viaRefObj": {"$ref": "#/$defs/secretObject"},
		"okRef":     {"$ref": "#/$defs/plain"}
	},"$defs":{
		"secretString": {"type": "string", "writeOnly": true, "default": "s", "examples": ["e"]},
		"secretObject": {"type": "object", "writeOnly": true, "properties": {"inner": {"type": "string", "default": "d"}}},
		"plain":        {"type": "string", "default": "keep"}
	}}`)
	root := fieldsAt(t, schema)
	requireNoHints(t, "viaRef", root["viaRef"])
	requireHints(t, "okRef", root["okRef"], `"keep"`)
	requireNoHints(t, "viaRefObj.inner", fieldsAt(t, schema, field("viaRefObj"))["inner"])
}

func TestEveryBranchOfASensitiveSchemaCarriesNoHint(t *testing.T) {
	schema := fixtureSchema(t, d2020, `{"type":"object","properties":{
		"choice": {"oneOf": [
			{"type": "object", "writeOnly": true, "properties": {"a": {"type": "string", "default": "d"}}},
			{"type": "object", "properties": {"b": {"type": "string", "default": "d"}}}]},
		"anyChoice": {"type": "string", "default": "x", "anyOf": [{"type": "string"}, {"type": "string", "format": "password"}]},
		"allChoice": {"type": "string", "default": "x", "allOf": [{"type": "string", "writeOnly": true}]},
		"oneChoice": {"default": "x", "examples": ["e"], "oneOf": [{"type": "string", "x-sensitive": true}, {"type": "integer"}]},
		"plainChoice": {"oneOf": [
			{"type": "object", "properties": {"c": {"type": "string", "default": "keep"}}},
			{"type": "object", "properties": {"d": {"type": "string", "default": "keep"}}}]}
	}}`)
	root := fieldsAt(t, schema)
	for _, name := range []string{"anyChoice", "allChoice", "oneChoice"} {
		requireNoHints(t, name, root[name])
	}
	choice := fieldsAt(t, schema, field("choice"))
	if len(choice) != 2 {
		t.Fatalf("choice fields = %v", choice)
	}
	for name, f := range choice {
		requireNoHints(t, "choice."+name, f)
	}
	plain := fieldsAt(t, schema, field("plainChoice"))
	requireHints(t, "plainChoice.c", plain["c"], `"keep"`)
	requireHints(t, "plainChoice.d", plain["d"], `"keep"`)
}

// pointerField describes the field that a record pointer names.
func pointerField(t *testing.T, schema *Schema, pointer string) FieldInfo {
	t.Helper()
	_, info, err := PathOfPointer(context.Background(), schema, pointer, DefaultPolicy())
	if err != nil || info == nil {
		t.Fatalf("pointer %s: %v", pointer, err)
	}
	return *info
}

func TestPrivacyMergesAcrossEveryDeclarationBeforeDescent(t *testing.T) {
	schema := fixtureSchema(t, d2020, `{"type":"object",
		"oneOf": [
			{"properties": {"a": {"type": "object", "writeOnly": true}}},
			{"properties": {"a": {"type": "object", "properties": {"b": {"type": "string", "default": "x", "examples": ["e"]}}}}}],
		"properties": {
			"all": {"type": "object", "allOf": [
				{"properties": {"c": {"type": "object", "x-sensitive": true}}},
				{"properties": {"c": {"type": "object", "properties": {"d": {"type": "string", "default": "x"}}}}}]},
			"maps": {"type": "object", "anyOf": [
				{"additionalProperties": {"type": "string", "format": "password"}},
				{"additionalProperties": {"type": "object", "properties": {"e": {"type": "string", "default": "x"}}}}]},
			"plain": {"type": "object", "oneOf": [
				{"properties": {"p": {"type": "object", "properties": {"q": {"type": "string", "default": "keep"}}}}},
				{"properties": {"p": {"type": "object"}}}]}
		}}`)
	requireNoHints(t, "a.b", fieldsAt(t, schema, field("a"))["b"])
	requireNoHints(t, "/a/b", pointerField(t, schema, "/a/b"))
	requireNoHints(t, "all.c.d", fieldsAt(t, schema, field("all"), field("c"))["d"])
	requireNoHints(t, "/all/c/d", pointerField(t, schema, "/all/c/d"))
	requireNoHints(t, "maps.<mapValue>.e", fieldsAt(t, schema, field("maps"), PathSegment{Kind: SegmentMapValue})["e"])
	requireNoHints(t, "/maps/k/e", pointerField(t, schema, "/maps/k/e"))
	requireHints(t, "plain.p.q", fieldsAt(t, schema, field("plain"), field("p"))["q"], `"keep"`)
}

func TestMatchingPatternAndAdditionalSchemasShareTheirPrivacy(t *testing.T) {
	schema := fixtureSchema(t, d2020, `{"type":"object",
		"properties": {
			"apiToken": {"type": "string", "default": "x", "examples": ["e"]},
			"creds":    {"type": "object", "properties": {"user": {"type": "string", "default": "u"}}},
			"name":     {"type": "string", "default": "keep"},
			"both":     {"type": "object", "allOf": [
				{"properties": {"k": {"type": "string", "default": "x"}}},
				{"additionalProperties": {"type": "string", "format": "password"}}]},
			"own":      {"type": "object", "properties": {"k": {"type": "string", "default": "keep"}},
				"additionalProperties": {"type": "string", "format": "password"}}
		},
		"patternProperties": {"Token$": {"format": "password"}, "^cre": {"type": "object", "x-sensitive": true}}}`)
	root := fieldsAt(t, schema)
	requireNoHints(t, "apiToken", root["apiToken"])
	requireNoHints(t, "/apiToken", pointerField(t, schema, "/apiToken"))
	requireHints(t, "name", root["name"], `"keep"`)
	requireNoHints(t, "creds.user", fieldsAt(t, schema, field("creds"))["user"])
	requireNoHints(t, "/creds/user", pointerField(t, schema, "/creds/user"))
	requireNoHints(t, "both.k", fieldsAt(t, schema, field("both"))["k"])
	requireNoHints(t, "/both/k", pointerField(t, schema, "/both/k"))
	// additionalProperties covers only the names its own schema does not declare.
	requireHints(t, "own.k", fieldsAt(t, schema, field("own"))["k"], `"keep"`)
}

func TestASensitiveFormatBesideAnIgnoredRefStillWithholdsHints(t *testing.T) {
	cases := []struct{ dialect, document, root string }{
		{dDraft7, `{"type":"object","properties":{
			"p": {"$ref": "#/definitions/plain", "format": "password"},
			"q": {"$ref": "#/definitions/plain"}
		},"definitions":{"plain":{"type":"string","default":"x","examples":["e"]}}}`, ""},
		{dOAS30, `{"components":{"schemas":{
			"Fixture": {"type":"object","properties":{
				"p": {"$ref": "#/components/schemas/Plain", "format": "byte"},
				"q": {"$ref": "#/components/schemas/Plain"}}},
			"Plain": {"type":"string","default":"x","examples":["e"]}}}}`, "#/components/schemas/Fixture"},
	}
	for _, tc := range cases {
		t.Run(tc.dialect, func(t *testing.T) {
			schema := resolvedSchema(t, NewCatalog(DefaultPolicy()), "a", tc.dialect, tc.document, tc.root)
			root := fieldsAt(t, schema)
			requireNoHints(t, "p", root["p"])
			requireHints(t, "q", root["q"], `"x"`)
		})
	}
}

func TestAStructuredHintThatCouldHoldASensitiveValueIsWithheld(t *testing.T) {
	schema := fixtureSchema(t, d2020, `{"type":"object","properties":{
		"spec":   {"type": "object", "default": {"password": "hunter2", "replicas": 1}, "examples": [{"password": "x"}],
		           "properties": {"password": {"type": "string", "writeOnly": true}, "replicas": {"type": "integer", "default": 1}}},
		"list":   {"type": "array", "default": [{"key": "k"}], "items": {"type": "object", "properties": {"key": {"type": "string", "format": "password"}}}},
		"viaRef": {"type": "object", "default": {"s": "x"}, "properties": {"s": {"$ref": "#/$defs/secret"}}},
		"deep":   {"type": "object", "default": {"a": {"b": "x"}}, "properties": {"a": {"type": "object", "properties": {"b": {"type": "string", "x-sensitive": true}}}}},
		"pat":    {"type": "object", "default": {"apiToken": "x"}, "patternProperties": {"Token$": {"type": "string", "format": "password"}}},
		"split":  {"type": "object", "allOf": [
			{"properties": {"inner": {"type": "object", "default": {"password": "x"}}}},
			{"properties": {"inner": {"properties": {"password": {"type": "string", "writeOnly": true}}}}}]},
		"scalar": {"type": ["object", "null"], "default": null, "properties": {"password": {"type": "string", "writeOnly": true}}},
		"plain":  {"type": "object", "default": {"replicas": 1}, "properties": {"replicas": {"type": "integer"}}},
		"tree":   {"$ref": "#/$defs/tree"}
	},"$defs":{
		"secret": {"type": "string", "format": "password"},
		"tree":   {"type": "object", "default": {"child": {}}, "properties": {"child": {"$ref": "#/$defs/tree"}}}
	}}`)
	root := fieldsAt(t, schema)
	for _, name := range []string{"spec", "list", "viaRef", "deep", "pat"} {
		requireNoHints(t, name, root[name])
	}
	requireNoHints(t, "split.inner", fieldsAt(t, schema, field("split"))["inner"])
	requireNoHints(t, "/spec", pointerField(t, schema, "/spec"))
	// A scalar cannot hold a member, and a schema with nothing sensitive in it
	// keeps its hints, a recursive one included.
	requireHints(t, "scalar", root["scalar"], `null`)
	requireHints(t, "plain", root["plain"], `{"replicas":1}`)
	requireHints(t, "tree", root["tree"], `{"child":{}}`)
	requireHints(t, "spec.replicas", fieldsAt(t, schema, field("spec"))["replicas"], `1`)
}

func TestSensitiveNodesRetainNoHintValues(t *testing.T) {
	with := mustNormalize(t, d2020, `{"type":"string","writeOnly":true,"default":"secret","examples":["secret"]}`)
	for _, n := range with.Nodes[1:] {
		if n.Default != nil || n.Examples != nil {
			t.Fatalf("a sensitive node retains %q %q", n.Default, n.Examples)
		}
	}
}

// legacyFieldInfo is FieldInfo before it gained annotations.
type legacyFieldInfo struct {
	Segment       PathSegment
	Types         []string
	Format        string
	Title         string
	Description   string
	Enum          []resourcev2.Value
	Presence      string
	Nullable      string
	Applicability string
	Conditions    []BranchCondition
	CELChecking   string
	HasChildren   bool
	NativeFilter  string
}

func legacyOf(f FieldInfo) legacyFieldInfo {
	return legacyFieldInfo{
		Segment: f.Segment, Types: f.Types, Format: f.Format, Title: f.Title, Description: f.Description, Enum: f.Enum,
		Presence: f.Presence, Nullable: f.Nullable, Applicability: f.Applicability, Conditions: f.Conditions,
		CELChecking: f.CELChecking, HasChildren: f.HasChildren, NativeFilter: f.NativeFilter,
	}
}

func marshalV1(v any) ([]byte, error) {
	return json.Marshal(v)
}

func marshalV2(v any) ([]byte, error) { return jsonv2.Marshal(v) }

func TestFieldInfoWithoutAnnotationsKeepsItsWireFormInBothCodecs(t *testing.T) {
	fields := annotationFields(t, d2020, annotationSchema)
	for _, name := range []string{"plain", "plainFlags"} {
		f := fields[name]
		for codec, marshal := range map[string]func(any) ([]byte, error){
			"encoding/json":    marshalV1,
			"encoding/json/v2": marshalV2,
		} {
			got, err := marshal(f)
			if err != nil {
				t.Fatal(err)
			}
			want, err := marshal(legacyOf(f))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("%s, %s: the wire form changed\n got %s\nwant %s", codec, name, got, want)
			}
		}
	}
	// An annotated field names exactly what it has.
	ports, err := jsonv2.Marshal(fields["ports"])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ports), `"ListKeys":["port","protocol"]`) || !strings.Contains(string(ports), `"MapKind":"granular"`) ||
		strings.Contains(string(ports), `"ReadOnly"`) || strings.Contains(string(ports), `"AnnotationsOmitted"`) {
		t.Fatalf("ports on the wire: %s", ports)
	}
	settings, err := json.Marshal(fields["settings"]) //nolint:musttag // FieldInfo is sent as it is
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(settings), `"Default":{"mode":"fast","tags":["a","b"]}`) {
		t.Fatalf("settings on the wire: %s", settings)
	}
}

func TestExplicitEmptyDefaultsStayOnTheWireInBothCodecs(t *testing.T) {
	fields := annotationFields(t, d2020, `{"type":"object","properties":{
		"null":   {"default": null},
		"empty":  {"type": "string", "default": ""},
		"object": {"type": "object", "default": {}},
		"array":  {"type": "array", "default": [], "examples": [[], {}, null]}
	}}`)
	for name, want := range map[string]string{"null": `null`, "empty": `""`, "object": `{}`, "array": `[]`} {
		for codec, marshal := range map[string]func(any) ([]byte, error){
			"encoding/json":    marshalV1,
			"encoding/json/v2": marshalV2,
		} {
			text, err := marshal(fields[name])
			if err != nil {
				t.Fatal(err)
			}
			var members map[string]json.RawMessage
			if decodeErr := json.Unmarshal(text, &members); decodeErr != nil {
				t.Fatal(decodeErr)
			}
			if got, ok := members["Default"]; !ok || string(got) != want {
				t.Fatalf("%s, %s: Default on the wire = %q (present %v), want %s\n%s", codec, name, got, ok, want, text)
			}
			if name == "array" && string(members["Examples"]) != `[[],{},null]` {
				t.Fatalf("%s: Examples on the wire = %s", codec, members["Examples"])
			}
		}
	}
}

// retainedFor resolves document under a policy and reports what the catalog
// retains, or the error that refused it.
func retainedFor(t *testing.T, policy Policy, document string) (int64, error) {
	t.Helper()
	c := NewCatalog(policy)
	s := c.Observe(key("a"), catalogOf("c1", typeOf("t", "r0")))
	_, err := entry(t, s, "t", "r0").Resolve(context.Background(), bindingFor("t", inlineBinding(d2020, document, "")), nil)
	return c.Stats().RetainedBytes, err
}

func TestNumericDefaultsAreChargedForWhatTheyHold(t *testing.T) {
	const properties = 20
	zeros := "[" + strings.Repeat("0,", 2046) + "0]" // 2,047 numbers in 4,095 bytes
	if len(zeros) > MaxAnnotationValueBytes {
		t.Fatalf("fixture is %d bytes", len(zeros))
	}
	build := func(keyword string) string {
		var b strings.Builder
		b.WriteString(`{"type":"object","properties":{`)
		for i := range properties {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, `"p%d":{"type":"array",%q:%s}`, i, keyword, zeros)
		}
		b.WriteString(`}}`)
		return b.String()
	}
	with, without := build("default"), build("x-hint")
	base, err := retainedFor(t, DefaultPolicy(), without)
	if err != nil {
		t.Fatal(err)
	}
	exact, err := retainedFor(t, DefaultPolicy(), with)
	if err != nil {
		t.Fatal(err)
	}
	// The only difference is the bytes of the kept defaults, and the keyword
	// names that the document's own bytes count.
	want := int64(properties*len(zeros)) + int64(len(with)-len(without))
	if got := exact - base; got != want {
		t.Fatalf("defaults are charged %d bytes, want %d (their text)", got, want)
	}
	policy := DefaultPolicy()
	policy.MaxRetainedBytes = exact
	if _, atCharge := retainedFor(t, policy, with); atCharge != nil {
		t.Fatalf("a catalog sized to the charge refuses the document: %v", atCharge)
	}
	policy.MaxRetainedBytes = exact - 1
	if _, underCharge := retainedFor(t, policy, with); underCharge == nil {
		t.Fatal("one byte under the charge must refuse the document")
	} else {
		requireCode(t, underCharge, codeResourceLimit, "MaxRetainedBytes")
	}
}

func TestOneLargeHintRepeatedAcrossFieldsStaysWithinTheAnswerBudget(t *testing.T) {
	large := `"` + strings.Repeat("v", MaxAnnotationValueBytes-2) + `"`
	var b strings.Builder
	b.WriteString(`{"type":"object","properties":{`)
	const fields = 128
	for i := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `"f%03d":{"$ref":"#/$defs/big"}`, i)
	}
	fmt.Fprintf(&b, `},"$defs":{"big":{"type":"string","default":%s,"examples":[%s,%s,%s]}}}`, large, large, large, large)
	schema := resolvedSchema(t, NewCatalog(DefaultPolicy()), "a", d2020, b.String(), "")
	nav := navigate(t, schema, DefaultPolicy())
	if len(nav.Fields) != fields {
		t.Fatalf("fields = %d", len(nav.Fields))
	}
	var kept, omitted int
	var bytesKept int
	for _, f := range nav.Fields {
		size := len(f.Default)
		for _, e := range f.Examples {
			size += len(e)
		}
		bytesKept += size
		switch {
		case f.AnnotationsOmitted:
			omitted++
			if size != 0 {
				t.Fatalf("%s is marked omitted and still carries hints", f.Segment.Name)
			}
		case size != 0:
			kept++
		}
	}
	if bytesKept > MaxNavigationAnnotationBytes {
		t.Fatalf("an answer carries %d bytes of hints, over %d", bytesKept, MaxNavigationAnnotationBytes)
	}
	if kept == 0 || omitted == 0 || kept+omitted != fields {
		t.Fatalf("kept %d, omitted %d of %d", kept, omitted, fields)
	}
	if nav.Fields[0].AnnotationsOmitted {
		t.Fatal("the first fields keep their hints: the excess is what is omitted")
	}
	text, err := jsonv2.Marshal(nav)
	if err != nil {
		t.Fatal(err)
	}
	if len(text) > 2*MaxNavigationAnnotationBytes {
		t.Fatalf("the answer is %d bytes", len(text))
	}
	// The same navigation twice answers the same fields.
	again := navigate(t, schema, DefaultPolicy())
	if !reflect.DeepEqual(again, nav) {
		t.Fatal("the omission must be deterministic")
	}
}

// valuesBuilt parses a document and counts the values the parser built.
func valuesBuilt(t *testing.T, document string, openAPI bool) int {
	t.Helper()
	p := &schemaParser{raw: []byte(document)}
	if _, err := p.document(openAPI); err != nil {
		t.Fatal(err)
	}
	return p.built
}

func TestAnnotationsAreReadWithoutBuildingTheirValues(t *testing.T) {
	numbers := func(n int) string { return "[" + strings.Repeat("0,", n-1) + "0]" }
	examplesOf := func(n int) string {
		return `{"type":"array","examples":[` + strings.Repeat(`{"a":1},`, n-1) + `{"a":1}]}`
	}
	cases := []struct {
		name    string
		openAPI bool
		without string // the document with no annotation
		with    []string
	}{
		{"defaults within and over the bound", false, `{"type":"object","properties":{"a":{"type":"array"}}}`, []string{
			`{"type":"object","properties":{"a":{"type":"array","default":` + numbers(3) + `}}}`,
			`{"type":"object","properties":{"a":{"type":"array","default":` + numbers(20000) + `}}}`,
			`{"type":"object","properties":{"a":{"type":"array","default":` + numbers(100000) + `}}}`,
		}},
		{"examples, the first three and the rest", false, `{"type":"array"}`, []string{examplesOf(1), examplesOf(10), examplesOf(5000)}},
		{"an OpenAPI example", true, `{"components":{"schemas":{"A":{"type":"array"}}}}`, []string{
			`{"components":{"schemas":{"A":{"type":"array","example":` + numbers(3) + `}}}}`,
			`{"components":{"schemas":{"A":{"type":"array","example":` + numbers(100000) + `}}}}`,
		}},
		{"list keys and kind words", false, `{"type":"array"}`, []string{
			`{"type":"array","x-kubernetes-list-map-keys":["a","b"],"x-kubernetes-list-type":"map","x-kubernetes-map-type":"atomic"}`,
			`{"type":"array","x-kubernetes-list-map-keys":[` + strings.Repeat(`"k",`, 1000) + `"k"],"x-kubernetes-list-type":` + numbers(1000) + `}`,
		}},
	}
	for _, tc := range cases {
		want := valuesBuilt(t, tc.without, tc.openAPI)
		for i, document := range tc.with {
			if got := valuesBuilt(t, document, tc.openAPI); got != want {
				t.Fatalf("%s, document %d: the parser built %d values, want %d (the document without the annotation)", tc.name, i, got, want)
			}
		}
	}
}

func TestAnnotationKeywordsAreOnlySkippedWhereTheyAreKeywords(t *testing.T) {
	// A property may be named like an annotation keyword. Its schema is a
	// schema, and its own annotations are read.
	fields := annotationFields(t, d2020, `{"type":"object","properties":{
		"default":  {"type": "string", "default": "inner"},
		"examples": {"type": "array", "items": {"type": "string"}, "examples": [["x"]]},
		"example":  {"type": "string", "example": "e"}
	}}`)
	if got := string(fields["default"].Default); got != `"inner"` {
		t.Fatalf("default property default = %q", got)
	}
	if got := texts(fields["examples"].Examples); len(got) != 1 || got[0] != `["x"]` {
		t.Fatalf("examples property examples = %q", got)
	}
	if got := texts(fields["example"].Examples); len(got) != 1 || got[0] != `"e"` {
		t.Fatalf("example property examples = %q", got)
	}
	// A constant and an enum are data: a member named default is kept.
	d := mustNormalize(t, d2020, `{"properties":{"c":{"const":{"default":[1,2,3],"examples":"k"}},"e":{"enum":[{"default":1}]}}}`)
	seen := 0
	for _, n := range d.Nodes[1:] {
		if n.Const != nil {
			seen++
			if len(n.Const.Map) != 2 || len(n.Const.Map["default"].List) != 3 {
				t.Fatalf("const = %+v", n.Const)
			}
		}
		if len(n.Enum) == 1 {
			seen++
			if n.Enum[0].Map["default"].Int != "1" {
				t.Fatalf("enum = %+v", n.Enum)
			}
		}
	}
	if seen != 2 {
		t.Fatalf("saw %d of the const and the enum", seen)
	}
}

func gunzipFixture(t *testing.T, path string) []byte {
	t.Helper()
	compressed, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatal(err)
	}
	document, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return document
}

// requireSameJSON says that kept, a compact annotation, holds what source held.
func requireSameJSON(t *testing.T, at string, kept rawValue, source any) {
	t.Helper()
	var a, b any
	if err := json.Unmarshal(kept, &a); err != nil {
		t.Fatalf("%s: kept annotation is not JSON: %v", at, err)
	}
	text, err := json.Marshal(source)
	if err != nil {
		t.Fatal(err)
	}
	if parseErr := json.Unmarshal(text, &b); parseErr != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("%s: kept annotation %s differs from the source %s", at, kept, text)
	}
}

// javaScriptHolds says that JavaScript reads a number text as a number whose
// shortest text has the same value, and that the value is not an integer
// beyond Number.MAX_SAFE_INTEGER. It compares exact rationals, unlike the
// parser.
func javaScriptHolds(number json.Number) bool {
	exact, ok := new(big.Rat).SetString(string(number))
	f, err := strconv.ParseFloat(string(number), 64)
	if !ok || err != nil {
		return false
	}
	shortest, _ := new(big.Rat).SetString(strconv.FormatFloat(f, 'g', -1, 64))
	return exact.Cmp(shortest) == 0 && (!exact.IsInt() || exact.Num().CmpAbs(big.NewInt(1<<53-1)) <= 0)
}

// annotationDropped says that the parser must drop a plain value as an
// annotation: its compact text is over the bound, or a number in it is one
// that a JavaScript number does not hold.
func annotationDropped(t *testing.T, plain any) bool {
	t.Helper()
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(plain); err != nil {
		t.Fatal(err)
	}
	var unsafe func(any) bool
	unsafe = func(v any) bool {
		switch v := v.(type) {
		case json.Number:
			return !javaScriptHolds(v)
		case map[string]any:
			for _, member := range v {
				if unsafe(member) {
					return true
				}
			}
		case []any:
			for _, item := range v {
				if unsafe(item) {
					return true
				}
			}
		}
		return false
	}
	return text.Len()-1 > MaxAnnotationValueBytes || unsafe(plain)
}

// requireAnnotation says that the parser kept exactly what the plain value
// holds, or dropped it for its bound or its numbers.
func requireAnnotation(t *testing.T, at string, kept rawValue, plain any) {
	t.Helper()
	dropped := annotationDropped(t, plain)
	switch {
	case kept == nil && !dropped:
		t.Fatalf("%s: the parser dropped %v, which is within the bound and safe", at, plain)
	case kept != nil && dropped:
		t.Fatalf("%s: the parser kept %s, which it must drop", at, kept)
	case kept != nil:
		requireSameJSON(t, at, kept, plain)
	}
}

// expectedKeys are the list keys the parser keeps of a plain value: at most
// MaxListKeys names of 1 to MaxListKeyBytes bytes, or none.
func expectedKeys(plain any) keyList {
	list, ok := plain.([]any)
	if !ok || len(list) > MaxListKeys {
		return nil
	}
	var out keyList
	for _, v := range list {
		name, isString := v.(string)
		if !isString || name == "" || len(name) > MaxListKeyBytes {
			return nil
		}
		out = append(out, name)
	}
	return out
}

// expectedKind is the kind word the parser keeps of a plain value: a string
// of at most maxKindWordBytes bytes once decoded, or "".
func expectedKind(plain any) kindWord {
	word, ok := plain.(string)
	if !ok || len(word) > maxKindWordBytes {
		return ""
	}
	return kindWord(word)
}

// requireExamples says that the parser kept the first examples of a plain
// value, each as requireAnnotation says, and none of a value that is not an
// array.
func requireExamples(t *testing.T, at string, kept rawExamples, plain any) {
	t.Helper()
	list, isList := plain.([]any)
	if !isList {
		if kept != nil {
			t.Fatalf("%s: examples %v from a value that is not an array", at, kept)
		}
		return
	}
	if len(kept) != min(len(list), MaxAnnotationExamples) {
		t.Fatalf("%s: %d examples of %d", at, len(kept), len(list))
	}
	for i, example := range kept {
		requireAnnotation(t, fmt.Sprintf("%s/%d", at, i), example, list[i])
	}
}

// sameAnnotation compares one annotation of the schema parser with the plain
// value it was read from. It says false for a parsed value that is no
// annotation.
func sameAnnotation(t *testing.T, at string, plain, parsed any) bool {
	t.Helper()
	switch p := parsed.(type) {
	case rawValue:
		requireAnnotation(t, at, p, plain)
	case rawExamples:
		requireExamples(t, at, p, plain)
	case keyList:
		if want := expectedKeys(plain); !slices.Equal(p, want) {
			t.Fatalf("%s: list keys %q, want %q", at, p, want)
		}
	case kindWord:
		if want := expectedKind(plain); p != want {
			t.Fatalf("%s: kind word %q, want %q", at, p, want)
		}
	default:
		return false
	}
	return true
}

// sameExceptAnnotations compares the tree of the plain decoder with the
// schema parser's: they are the same wherever the parser did not keep an
// annotation, and each annotation is what the plain value holds within its
// bounds. It counts the annotations it met.
func sameExceptAnnotations(t *testing.T, at string, plain, parsed any, annotations *int) {
	t.Helper()
	if sameAnnotation(t, at, plain, parsed) {
		*annotations++
		return
	}
	switch p := parsed.(type) {
	case map[string]any:
		q, ok := plain.(map[string]any)
		if !ok || len(q) != len(p) {
			t.Fatalf("%s: object differs", at)
		}
		for k, v := range p {
			sameExceptAnnotations(t, at+"/"+k, q[k], v, annotations)
		}
	case []any:
		q, ok := plain.([]any)
		if !ok || len(q) != len(p) {
			t.Fatalf("%s: array differs", at)
		}
		for i, v := range p {
			sameExceptAnnotations(t, fmt.Sprintf("%s/%d", at, i), q[i], v, annotations)
		}
	default:
		if !reflect.DeepEqual(plain, parsed) {
			t.Fatalf("%s: %#v != %#v", at, plain, parsed)
		}
	}
}

func TestSchemaParserReadsRealDocumentsLikeTheDecoder(t *testing.T) {
	cases := []struct {
		file    string
		openAPI bool
		kept    bool // the document has annotations that the parser keeps
	}{
		{"testdata/kubernetes/api__v1.json.gz", true, true},
		{"testdata/kubernetes/apis__apps__v1.json.gz", true, true},
		{"testdata/crd/large.json.gz", false, true},
		{"testdata/crd/list-map-keys.json.gz", false, true},
		{"testdata/crd/open-objects.json.gz", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			raw := gunzipFixture(t, tc.file)
			plain, err := decodeDocument(raw)
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := decodeSchemaDocument(raw, tc.openAPI)
			if err != nil {
				t.Fatal(err)
			}
			annotations := 0
			sameExceptAnnotations(t, "", plain, parsed, &annotations)
			if tc.kept && annotations == 0 {
				t.Fatal("the document has annotations, and none was kept")
			}
		})
	}
}

// generatedSchemaDocument declares one property per annotation value, each
// with its keywords spelled plainly or with escapes, its examples, list keys
// and kind words drawn in turn from the lists below.
func generatedSchemaDocument() string {
	values := []string{
		`1`, `0.1`, `-0`, `1.50e3`, `2.5e-5`, `9007199254740991`, `-9007199254740991`,
		`9007199254740992`, `9007199254740993`, `18446744073709551616`, `123456789012345678901234567890`,
		`1e20`, `1e9999`, `-1e9999`, `1e-400`, `0.10000000000000000000001`,
		`{"n":[1e400]}`, `[0.5, 2, {"k": 7}]`, `{"\u006b": "\u0076", "de\u0066ault": 1}`, `"text"`, `null`, `true`,
		`"` + strings.Repeat("v", MaxAnnotationValueBytes-2) + `"`, `"` + strings.Repeat("v", MaxAnnotationValueBytes-1) + `"`,
	}
	defaults := []string{`"default"`, `"\u0064efault"`, `"defaul\u0074"`}
	examples := []string{`"examples"`, `"\u0065xamples"`}
	example := []string{`"example"`, `"exampl\u0065"`}
	keyNames := []string{`"x-kubernetes-list-map-keys"`, `"\u0078-kubernetes-list-map-keys"`}
	keys := []string{
		`["a","b"]`, `["\u0061","b\u0062"]`, `["a",1]`, `[]`, `"a"`, `["a",""]`,
		`[` + strings.Repeat(`"k",`, MaxListKeys) + `"k"]`,
		`["` + strings.Repeat(`\u006b`, MaxListKeyBytes) + `"]`,
		`["` + strings.Repeat(`\u006b`, MaxListKeyBytes+1) + `"]`,
	}
	kindNames := []string{`"x-kubernetes-list-type"`, `"x-kubernetes-list-\u0074ype"`, `"x-kubernetes-map-type"`}
	kinds := []string{
		`"set"`, `"\u0073\u0065\u0074"`, `"\u0061\u0074\u006f\u006d\u0069\u0063"`, `"granular"`, `"map"`,
		`"` + strings.Repeat("s", maxKindWordBytes) + `"`, `"` + strings.Repeat(`\u0073`, maxKindWordBytes) + `"`,
		`"` + strings.Repeat(`\u0073`, maxKindWordBytes+1) + `"`, `true`,
	}
	var b strings.Builder
	b.WriteString(`{"type":"object","properties":{`)
	for i := range 3 * len(values) {
		if i > 0 {
			b.WriteByte(',')
		}
		at := func(list []string, offset int) string { return list[(i+offset)%len(list)] }
		fmt.Fprintf(&b, `"p\u00%02x%d":{%s:%s,%s:[%s,%s,%s,%s],%s:%s,%s:%s,%s:%s}`, 0x61+i%26, i,
			at(defaults, 0), at(values, 0),
			at(examples, 0), at(values, 1), at(values, 2), at(values, 3), at(values, 4),
			at(example, 0), at(values, 5),
			at(keyNames, 0), at(keys, 0),
			at(kindNames, 0), at(kinds, 0))
	}
	b.WriteString(`}}`)
	return b.String()
}

func TestSchemaParserReadsGeneratedDocumentsLikeTheDecoder(t *testing.T) {
	raw := []byte(generatedSchemaDocument())
	plain, err := decodeDocument(raw)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := decodeSchemaDocument(raw, false)
	if err != nil {
		t.Fatal(err)
	}
	annotations := 0
	sameExceptAnnotations(t, "", plain, parsed, &annotations)
	root, _ := plain.(map[string]any)
	properties, _ := root["properties"].(map[string]any)
	if len(properties) == 0 || annotations != 5*len(properties) {
		t.Fatalf("met %d annotations in %d properties", annotations, len(properties))
	}
}
