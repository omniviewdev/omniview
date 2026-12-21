package resourcecatalog

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"os"
	"reflect"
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

func decodeSchemaAllocs(t *testing.T, document string, openAPI bool) float64 {
	t.Helper()
	raw := []byte(document)
	// The parse alone: the SDK's validation of the whole document, which
	// precedes it and builds nothing, tokenizes every value it holds.
	return testing.AllocsPerRun(5, func() {
		if _, err := parseSchemaDocument(raw, openAPI); err != nil {
			t.Fatal(err)
		}
	})
}

// requireFlatAllocs fails when the allocations of the larger document exceed
// those of the smaller by more than the noise of the allocator (the race
// detector adds a few). Building a tree adds one or more per value.
func requireFlatAllocs(t *testing.T, what string, small, large float64) {
	t.Helper()
	const noise = 8
	if large-small > noise {
		t.Fatalf("allocations grow with %s: %v then %v", what, small, large)
	}
}

func TestOverBoundAnnotationsAreSkippedWhileParsing(t *testing.T) {
	numbers := func(n int) string { return "[" + strings.Repeat("0,", n-1) + "0]" }
	defaultOf := func(n int) string {
		return `{"type":"object","properties":{"a":{"type":"array","default":` + numbers(n) + `}}}`
	}
	// Both defaults are over the bound and the source limit: no tree is built
	// for either, so the allocations do not grow with the size.
	requireFlatAllocs(t, "an over-bound default (20,000 then 100,000 numbers)",
		decodeSchemaAllocs(t, defaultOf(20000), false), decodeSchemaAllocs(t, defaultOf(100000), false))
	examplesOf := func(n int) string {
		return `{"type":"array","examples":[` + strings.Repeat(`{"a":1},`, n-1) + `{"a":1}]}`
	}
	requireFlatAllocs(t, "the examples beyond the first three (10 then 5000)",
		decodeSchemaAllocs(t, examplesOf(10), false), decodeSchemaAllocs(t, examplesOf(5000), false))
	openAPI := func(n int) string {
		return `{"components":{"schemas":{"A":{"type":"array","example":` + numbers(n) + `}}}}`
	}
	requireFlatAllocs(t, "an over-bound OpenAPI example (20,000 then 100,000 numbers)",
		decodeSchemaAllocs(t, openAPI(20000), true), decodeSchemaAllocs(t, openAPI(100000), true))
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

// sameExceptAnnotations compares the tree of the plain decoder with the
// schema parser's: they are the same wherever the parser did not keep an
// annotation as compact text. It counts the annotations it met.
func sameExceptAnnotations(t *testing.T, at string, plain, parsed any, annotations *int) {
	t.Helper()
	switch p := parsed.(type) {
	case rawValue:
		if p != nil {
			*annotations++
			requireSameJSON(t, at, p, plain)
		}
	case rawExamples:
		*annotations += len(p)
	case keyList, kindWord:
		*annotations++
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
