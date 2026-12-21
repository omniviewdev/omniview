package resourcecatalog

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

// annotationSchema declares every annotation the catalog keeps on a field of
// the root object. The fields named plain* declare none.
const annotationSchema = `{
	"type": "object",
	"properties": {
		"replicas":   {"type": "integer", "default": 3},
		"nothing":    {"type": ["string", "null"], "default": null},
		"settings":   {"type": "object", "default": {"mode": "fast", "tags": ["a", "b"]}},
		"flavour":    {"type": "string", "examples": ["a", "b", "c", "d", "e"]},
		"sample":     {"type": "string", "example": "one"},
		"id":         {"type": "string", "readOnly": true},
		"token":      {"type": "string", "writeOnly": true},
		"legacy":     {"type": "string", "deprecated": true},
		"plain":      {"type": "string"},
		"plainFlags": {"type": "string", "readOnly": false, "writeOnly": false, "deprecated": false},
		"ports": {"type": "array", "items": {"type": "object"},
			"x-kubernetes-list-type": "map", "x-kubernetes-list-map-keys": ["port", "protocol"]},
		"finalizers": {"type": "array", "items": {"type": "string"}, "x-kubernetes-list-type": "set"},
		"commands":   {"type": "array", "items": {"type": "string"}, "x-kubernetes-list-type": "atomic"},
		"selector":   {"type": "object", "x-kubernetes-map-type": "atomic"},
		"labels":     {"type": "object", "x-kubernetes-map-type": "granular", "additionalProperties": {"type": "string"}}
	}
}`

// fixtureSchema resolves one schema. An OpenAPI document keeps its schemas in
// components, so the fixture is wrapped there.
func fixtureSchema(t *testing.T, dialect, document string) *Schema {
	t.Helper()
	root := ""
	if dialect == dOAS30 {
		document, root = `{"components":{"schemas":{"Fixture":`+document+`}}}`, "#/components/schemas/Fixture"
	}
	return resolvedSchema(t, NewCatalog(DefaultPolicy()), "a", dialect, document, root)
}

func annotationFields(t *testing.T, dialect, document string) map[string]FieldInfo {
	t.Helper()
	schema := fixtureSchema(t, dialect, document)
	out := map[string]FieldInfo{}
	for _, f := range navigate(t, schema, DefaultPolicy()).Fields {
		out[f.Segment.Name] = f
	}
	return out
}

func texts(raw []json.RawMessage) []string {
	out := make([]string, len(raw))
	for i, r := range raw {
		out[i] = string(r)
	}
	return out
}

func TestNavigateReportsAnnotationsWhereDeclared(t *testing.T) {
	for _, dialect := range []string{d2020, dDraft7, dOAS30} {
		t.Run(dialect, func(t *testing.T) {
			fields := annotationFields(t, dialect, annotationSchema)
			requireDefaultsAndExamples(t, fields)
			requireFlags(t, fields)
			requireKinds(t, fields)
		})
	}
}

func requireDefaultsAndExamples(t *testing.T, fields map[string]FieldInfo) {
	t.Helper()
	if got := string(fields["replicas"].Default); got != `3` {
		t.Fatalf("replicas default = %q", got)
	}
	if got := fields["nothing"].Default; got == nil || string(got) != `null` {
		t.Fatalf("an explicit null default must stay distinguishable from none: %q", got)
	}
	if got := string(fields["settings"].Default); got != `{"mode":"fast","tags":["a","b"]}` {
		t.Fatalf("settings default = %q", got)
	}
	if got := texts(fields["flavour"].Examples); !slices.Equal(got, []string{`"a"`, `"b"`, `"c"`}) {
		t.Fatalf("flavour examples = %q", got)
	}
	if got := texts(fields["sample"].Examples); !slices.Equal(got, []string{`"one"`}) {
		t.Fatalf("sample examples = %q", got)
	}
}

func requireFlags(t *testing.T, fields map[string]FieldInfo) {
	t.Helper()
	if !fields["id"].ReadOnly || fields["id"].WriteOnly || fields["id"].Deprecated {
		t.Fatalf("id = %+v", fields["id"])
	}
	if !fields["token"].WriteOnly || fields["token"].ReadOnly {
		t.Fatalf("token = %+v", fields["token"])
	}
	if !fields["legacy"].Deprecated {
		t.Fatalf("legacy = %+v", fields["legacy"])
	}
}

func requireKinds(t *testing.T, fields map[string]FieldInfo) {
	t.Helper()
	if got := fields["ports"]; !slices.Equal(got.ListKeys, []string{"port", "protocol"}) || got.MapKind != MapKindGranular {
		t.Fatalf("ports = %+v", got)
	}
	if got := fields["finalizers"]; got.MapKind != MapKindSet || got.ListKeys != nil {
		t.Fatalf("finalizers = %+v", got)
	}
	for name, want := range map[string]string{"commands": MapKindAtomic, "selector": MapKindAtomic, "labels": MapKindGranular} {
		if got := fields[name].MapKind; got != want {
			t.Fatalf("%s map kind = %q, want %q", name, got, want)
		}
	}
}

func TestNavigateAnnotationsAreAbsentWithoutTheirKeywords(t *testing.T) {
	fields := annotationFields(t, d2020, annotationSchema)
	for _, name := range []string{"plain", "plainFlags"} {
		got := fields[name]
		if got.Default != nil || got.Examples != nil || got.ReadOnly || got.WriteOnly || got.Deprecated || got.ListKeys != nil || got.MapKind != "" {
			t.Fatalf("%s carries an annotation it does not declare: %+v", name, got)
		}
	}
	// One keyword does not imply another.
	if got := fields["ports"]; got.Default != nil || got.ReadOnly || got.Deprecated {
		t.Fatalf("ports = %+v", got)
	}
	if got := fields["selector"]; got.ListKeys != nil {
		t.Fatalf("selector list keys = %v", got.ListKeys)
	}
}

func TestPropertyNamesThatSpellAnAnnotationAreNotAnnotations(t *testing.T) {
	fields := annotationFields(t, d2020, `{"type":"object","properties":{
		"readOnly":   {"type": "boolean"},
		"writeOnly":  {"type": "boolean"},
		"deprecated": {"type": "boolean"},
		"default":    {"type": "string"},
		"examples":   {"type": "array", "items": {"type": "string"}}
	}}`)
	if len(fields) != 5 {
		t.Fatalf("fields = %v", fields)
	}
	for name, f := range fields {
		if f.Default != nil || f.Examples != nil || f.ReadOnly || f.WriteOnly || f.Deprecated {
			t.Fatalf("%s = %+v", name, f)
		}
	}
}

func TestAdmitNeverEnforcesAnnotations(t *testing.T) {
	schema := resolvedSchema(t, NewCatalog(DefaultPolicy()), "a", d2020, `{
		"type": "object",
		"properties": {
			"replicas": {"type": "integer", "default": 3, "examples": [1, 2]},
			"id":       {"type": "string", "readOnly": true},
			"token":    {"type": "string", "writeOnly": true},
			"legacy":   {"type": "string", "deprecated": true},
			"ports":    {"type": "array", "items": {"type": "object"}, "x-kubernetes-list-map-keys": ["port"]},
			"labels":   {"type": "object", "x-kubernetes-map-type": "atomic"}
		}
	}`, "")
	// Every annotated field is set to something other than its default, and a
	// read-only field is written. Admission accepts all of it, and a missing
	// field with a default stays missing.
	got := mustAdmit(t, schema, body(t, `{"replicas": 9, "id": "x", "token": "t", "legacy": "l", "ports": [{"port": 80}], "labels": {"a": "b"}}`), completeCoverage)
	if got.Validation != ValidationFull || len(got.Unvalidated) != 0 {
		t.Fatalf("an annotation became a constraint: %+v", got)
	}
	mustAdmit(t, schema, body(t, `{}`), completeCoverage)
	// A real constraint on an annotated field still applies.
	rejectAdmit(t, schema, body(t, `{"id": 5}`), completeCoverage, `/id`)
}

func TestNormalizeKeepsAnnotationsOutOfTheUnvalidatedList(t *testing.T) {
	d := mustNormalize(t, dOAS30, `{"components":{"schemas":{"F":{"type":"object","properties":{"a":{"type":"array","items":{"type":"string"},
		"default":[],"example":["x"],"readOnly":true,"writeOnly":true,"deprecated":true,
		"x-kubernetes-list-type":"atomic","x-kubernetes-list-map-keys":["k"],"x-kubernetes-map-type":"atomic"}}}}}}`)
	annotated := 0
	for _, node := range d.Nodes {
		if len(node.Unvalidated) != 0 {
			t.Fatalf("node %q lists %v as unvalidated", node.Pointer, node.Unvalidated)
		}
		if node.Pointer == "/components/schemas/F/properties/a" && node.ReadOnly && node.Deprecated &&
			node.ListKind == MapKindAtomic && slices.Equal(node.ListKeys, []string{"k"}) {
			annotated++
		}
	}
	if annotated != 1 {
		t.Fatalf("the annotated schema was not normalized: %d of %d nodes", annotated, len(d.Nodes)-1)
	}
}

func TestAnEscapedKindWordIsTheWordItSpells(t *testing.T) {
	d := mustNormalize(t, d2020, `{"type":"object","properties":{
		"s": {"type": "array", "items": {"type": "string"}, "x-kubernetes-list-type": "\u0073\u0065\u0074"},
		"m": {"type": "object", "x-kubernetes-map-type": "\u0061\u0074\u006f\u006d\u0069\u0063"},
		"long": {"type": "array", "items": {}, "x-kubernetes-list-type": "\u0073\u0065\u0074\u0073\u0065\u0074\u0073\u0065\u0074\u0073\u0065\u0074\u0073\u0065\u0074\u0073\u0065"}
	}}`)
	nodes := map[string]Node{}
	for _, node := range d.Nodes[1:] {
		nodes[node.Pointer] = node
	}
	s := nodes["/properties/s"]
	if s.ListKind != MapKindSet || !slices.ContainsFunc(s.Unvalidated, func(c Constraint) bool { return c.Keyword == "x-kubernetes-list-type" }) {
		t.Fatalf("an escaped set list type is a set, and its constraint is still unvalidated: kind %q, unvalidated %v", s.ListKind, s.Unvalidated)
	}
	if got := nodes["/properties/m"].ObjectKind; got != MapKindAtomic {
		t.Fatalf("escaped atomic map type = %q", got)
	}
	// Seventeen letters once decoded: over the bound of a kind word.
	if got := nodes["/properties/long"]; got.ListKind != "" || len(got.Unvalidated) != 0 {
		t.Fatalf("an over-bound kind word = %q, unvalidated %v", got.ListKind, got.Unvalidated)
	}
}

func TestAnnotationsFollowRefsAndMergeAcrossBranches(t *testing.T) {
	fields := annotationFields(t, d2020, `{
		"type": "object",
		"properties": {
			"shared":  {"$ref": "#/$defs/shared"}
		},
		"oneOf": [
			{"properties": {"both":   {"type": "string", "readOnly": true, "default": "a", "deprecated": true, "examples": ["p"]}}},
			{"properties": {"both":   {"type": "string", "default": "b", "deprecated": true, "examples": ["p"]}}},
			{"properties": {"agreed": {"type": "string", "default": "a", "readOnly": true}}},
			{"properties": {"agreed": {"type": "string", "default": "a"}}}
		],
		"$defs": {"shared": {"type": "string", "default": "d", "readOnly": true, "examples": ["e"]}}
	}`)
	if got := fields["shared"]; string(got.Default) != `"d"` || !got.ReadOnly || len(got.Examples) != 1 {
		t.Fatalf("an annotation on a referenced schema is lost: %+v", got)
	}
	both := fields["both"]
	if both.Default != nil {
		t.Fatalf("branches disagree on the default, yet it shows %s", both.Default)
	}
	if !both.ReadOnly {
		t.Fatalf("one branch says read-only, so the field is read-only: %+v", both)
	}
	if !both.Deprecated || len(both.Examples) != 1 {
		t.Fatalf("branches agree on deprecated and examples: %+v", both)
	}
	agreed := fields["agreed"]
	if string(agreed.Default) != `"a"` || !agreed.ReadOnly {
		t.Fatalf("agreed = %+v", agreed)
	}
	// Deprecated needs every branch to say so.
	partial := annotationFields(t, d2020, `{"type":"object","oneOf":[
		{"properties":{"f":{"type":"string","deprecated":true}}},
		{"properties":{"f":{"type":"string"}}}]}`)
	if partial["f"].Deprecated {
		t.Fatalf("a field one branch keeps current is not deprecated: %+v", partial["f"])
	}
}

func TestMalformedAnnotationsAreDroppedAndNeverRefuseTheDocument(t *testing.T) {
	over := `"` + strings.Repeat("x", MaxAnnotationValueBytes) + `"`
	listKeys := func(n int) string {
		keys := make([]string, n)
		for i := range keys {
			keys[i] = fmt.Sprintf("%q", fmt.Sprintf("k%d", i))
		}
		return "[" + strings.Join(keys, ",") + "]"
	}
	cases := []struct {
		name     string
		keywords string
		check    func(FieldInfo) bool // true when the field carries no annotation
	}{
		{"a read-only flag that is not a boolean", `"readOnly": "yes", "writeOnly": 1, "deprecated": "true"`,
			func(f FieldInfo) bool { return !f.ReadOnly && !f.WriteOnly && !f.Deprecated }},
		{"a default over the value bound", `"default": ` + over,
			func(f FieldInfo) bool { return f.Default == nil }},
		{"an example that is over the bound", `"examples": ["ok", ` + over + `, "fine"]`,
			func(f FieldInfo) bool { return len(f.Examples) == 2 }},
		{"examples that are not an array", `"examples": "one"`,
			func(f FieldInfo) bool { return f.Examples == nil }},
		{"list keys that are not strings", `"x-kubernetes-list-map-keys": ["a", 1]`,
			func(f FieldInfo) bool { return f.ListKeys == nil }},
		{"list keys that are not an array", `"x-kubernetes-list-map-keys": "a"`,
			func(f FieldInfo) bool { return f.ListKeys == nil }},
		{"an empty list key", `"x-kubernetes-list-map-keys": ["a", ""]`,
			func(f FieldInfo) bool { return f.ListKeys == nil }},
		{"a list key over its bound", `"x-kubernetes-list-map-keys": ["` + strings.Repeat("k", MaxListKeyBytes+1) + `"]`,
			func(f FieldInfo) bool { return f.ListKeys == nil }},
		{"more list keys than the bound", `"x-kubernetes-list-map-keys": ` + listKeys(MaxListKeys+1),
			func(f FieldInfo) bool { return f.ListKeys == nil }},
		{"an unknown map type", `"x-kubernetes-map-type": "sparse", "x-kubernetes-list-type": "sorted"`,
			func(f FieldInfo) bool { return f.MapKind == "" }},
		{"a map type that is not a string", `"x-kubernetes-map-type": true`,
			func(f FieldInfo) bool { return f.MapKind == "" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fields := annotationFields(t, dOAS30, `{"type":"object","properties":{"f":{"type":"object", `+tc.keywords+`}}}`)
			f, ok := fields["f"]
			if !ok {
				t.Fatal("the field is gone")
			}
			if !tc.check(f) {
				t.Fatalf("field = %+v", f)
			}
		})
	}

	// The bounds are inclusive: a list of MaxListKeys keys and a value of
	// exactly the byte bound are kept.
	fields := annotationFields(t, dOAS30, `{"type":"object","properties":{"f":{"type":"array","items":{},"x-kubernetes-list-map-keys": `+
		listKeys(MaxListKeys)+`,"default":"`+strings.Repeat("v", MaxAnnotationValueBytes-2)+`"}}}`)
	if got := fields["f"]; len(got.ListKeys) != MaxListKeys || got.Default == nil {
		t.Fatalf("a value at its bound was dropped: keys=%d default=%v", len(got.ListKeys), len(got.Default) != 0)
	}
}

func TestNumericHintsAreKeptOnlyWhenAJavaScriptNumberHoldsThem(t *testing.T) {
	kept := map[string]string{
		"exp": `1.50e3`, "tenth": `0.1`, "safe": `9007199254740991`, "negativeSafe": `-9007199254740991`,
		"small": `2.5e-5`, "negativeZero": `-0`, "nested": `{"a":[1,0.5]}`,
	}
	dropped := map[string]string{
		"overflow": `1e9999`, "negativeOverflow": `-1e309`, "underflow": `1e-400`, "twoToThe64": `18446744073709551616`,
		"unsafe": `9007199254740993`, "twoToThe53": `9007199254740992`, "long": `123456789012345678901234567890`,
		"rounded": `0.10000000000000000000001`, "largeInteger": `1e20`, "maxDouble": `1.7976931348623157e308`,
		"nestedOverflow": `{"a":[1,1e400]}`,
	}
	var b strings.Builder
	b.WriteString(`{"type":"object","properties":{"mixed":{"examples":[1,1e9999,2,3]}`)
	for _, set := range []map[string]string{kept, dropped} {
		for name, value := range set {
			fmt.Fprintf(&b, `,%q:{"default":%s}`, name, value)
		}
	}
	b.WriteString(`}}`)
	fields := annotationFields(t, d2020, b.String())
	for name, want := range kept {
		if got := string(fields[name].Default); got != want {
			t.Fatalf("%s default = %q, want %s", name, got, want)
		}
	}
	for name := range dropped {
		if got := fields[name].Default; got != nil {
			t.Fatalf("%s default = %s: a JavaScript number does not hold it", name, got)
		}
	}
	if got := texts(fields["mixed"].Examples); !slices.Equal(got, []string{`1`, `2`}) {
		t.Fatalf("mixed examples = %q", got)
	}
}

func TestHintsApplyOnlyToTheTypesTheyDescribe(t *testing.T) {
	fields := annotationFields(t, d2020, `{"type":"object","properties":{
		"objectWithListType":  {"type": "object", "x-kubernetes-list-type": "set", "x-kubernetes-list-map-keys": ["k"], "x-kubernetes-map-type": "atomic"},
		"arrayWithMapType":    {"type": "array", "items": {}, "x-kubernetes-map-type": "granular", "x-kubernetes-list-map-keys": ["k"]},
		"atomicWithKeys":      {"type": "array", "items": {}, "x-kubernetes-list-type": "atomic", "x-kubernetes-list-map-keys": ["k"]},
		"setWithKeys":         {"type": "array", "items": {}, "x-kubernetes-list-type": "set", "x-kubernetes-list-map-keys": ["k"]},
		"keyedList":           {"type": ["array", "null"], "items": {}, "x-kubernetes-list-type": "map", "x-kubernetes-list-map-keys": ["k"]},
		"stringWithBoth":      {"type": "string", "x-kubernetes-list-type": "set", "x-kubernetes-map-type": "atomic", "x-kubernetes-list-map-keys": ["k"]},
		"plainMap":            {"type": "object", "x-kubernetes-map-type": "granular"}
	}}`)
	cases := []struct {
		name string
		keys []string
		kind string
	}{
		{"objectWithListType", nil, MapKindAtomic},
		{"arrayWithMapType", []string{"k"}, ""},
		{"atomicWithKeys", nil, MapKindAtomic},
		{"setWithKeys", nil, MapKindSet},
		{"keyedList", []string{"k"}, MapKindGranular},
		{"stringWithBoth", nil, ""},
		{"plainMap", nil, MapKindGranular},
	}
	for _, tc := range cases {
		got, ok := fields[tc.name]
		if !ok {
			t.Fatalf("%s: the schema lost the field", tc.name)
		}
		if !slices.Equal(got.ListKeys, tc.keys) || got.MapKind != tc.kind {
			t.Fatalf("%s: keys %v kind %q, want %v %q", tc.name, got.ListKeys, got.MapKind, tc.keys, tc.kind)
		}
	}
}

func TestListTypeTakesPrecedenceOverMapType(t *testing.T) {
	fields := annotationFields(t, dOAS30, `{"type":"object","properties":{
		"f": {"x-kubernetes-list-type": "set", "x-kubernetes-map-type": "atomic"},
		"g": {"x-kubernetes-list-type": "other", "x-kubernetes-map-type": "granular"}
	}}`)
	// With no declared type either hint may fit, and the list hint wins.
	if got := fields["f"].MapKind; got != MapKindSet {
		t.Fatalf("f = %q", got)
	}
	if got := fields["g"].MapKind; got != MapKindGranular {
		t.Fatalf("g = %q", got)
	}
}

func TestRetentionChargesAnnotationValues(t *testing.T) {
	plain, annotated := strings.Repeat("p", 1000), strings.Repeat("p", 1000)
	// Both documents have the same byte length: one carries the text as a
	// default and an example, the other as an unknown extension.
	with := fmt.Sprintf(`{"properties":{"a":{"default":%q,"examples":[%q]}}}`, plain, annotated)
	without := fmt.Sprintf(`{"properties":{"a":{"x-note":%q,"x-text":[%q]}}}`, plain, annotated)
	if len(with)-len("default")-len("examples") != len(without)-len("x-note")-len("x-text") {
		t.Fatal("fixture documents must differ only by keyword names")
	}
	a := mustNormalize(t, d2020, with)
	b := mustNormalize(t, d2020, without)
	bytesWith, bytesWithout := retainedSize(a, len(with)), retainedSize(b, len(with))
	if bytesWith-bytesWithout < 2000 {
		t.Fatalf("annotation values are retained but not charged: %d vs %d", bytesWith, bytesWithout)
	}
}

// crdSchema resolves the openAPIV3Schema of one committed CRD version.
func crdSchema(t *testing.T, name string) (*Schema, int) {
	t.Helper()
	compressed, err := os.ReadFile("testdata/crd/" + name + ".json.gz")
	if err != nil {
		t.Fatalf("read corpus file: %v", err)
	}
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatalf("gunzip corpus file: %v", err)
	}
	document, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("gunzip corpus file: %v", err)
	}
	return fixtureSchema(t, dOAS30, string(document)), len(document)
}

func itemSegment() PathSegment { return PathSegment{Kind: SegmentItem} }

func TestCRDCorpusNormalizesWithinTheBudgets(t *testing.T) {
	policy := DefaultPolicy()
	for _, name := range []string{"large", "list-map-keys", "open-objects"} {
		t.Run(name, func(t *testing.T) {
			schema, size := crdSchema(t, name)
			if size > policy.MaxDocumentBytes {
				t.Fatalf("corpus file is %d bytes, over the document budget", size)
			}
			if len(schema.Document.Nodes)-1 > policy.MaxDocumentNodes {
				t.Fatalf("nodes = %d", len(schema.Document.Nodes)-1)
			}
			root := navigate(t, schema, policy)
			if !slices.Contains(fieldNames(root), "spec") {
				t.Fatalf("root fields = %v", fieldNames(root))
			}
		})
	}
}

func TestCRDCorpusListKeysAndDeepNesting(t *testing.T) {
	schema, _ := crdSchema(t, "list-map-keys")
	path := []PathSegment{
		field("spec"), field("rules"), itemSegment(), field("backendRefs"), itemSegment(),
		field("filters"), itemSegment(), field("requestHeaderModifier"),
	}
	add := fieldNamed(t, navigate(t, schema, DefaultPolicy(), path...), "add")
	if !slices.Equal(add.ListKeys, []string{"name"}) || add.MapKind != MapKindGranular {
		t.Fatalf("add = %+v", add)
	}
	// An atomic list keeps no keys and carries its default.
	rule := navigate(t, schema, DefaultPolicy(), field("spec"), field("rules"), itemSegment())
	matches := fieldNamed(t, rule, "matches")
	want := `[{"path":{"type":"PathPrefix","value":"/"}}]`
	if matches.MapKind != MapKindAtomic || matches.ListKeys != nil || string(matches.Default) != want {
		t.Fatalf("matches = %+v", matches)
	}
}

func TestCRDCorpusOpenObjectsAndIntOrString(t *testing.T) {
	schema, _ := crdSchema(t, "open-objects")
	helm := navigate(t, schema, DefaultPolicy(), field("spec"), field("source"), field("helm"))
	values := fieldNamed(t, helm, "valuesObject")
	if !slices.Equal(values.Types, []string{"object"}) || values.HasChildren {
		t.Fatalf("an open object has no declared children: %+v", values)
	}
	replicas := navigate(t, schema, DefaultPolicy(), field("spec"), field("source"), field("kustomize"), field("replicas"), itemSegment())
	count := fieldNamed(t, replicas, "count")
	// An int-or-string field is a union, so it admits any type.
	if len(count.Types) != 0 || count.Nullable != NullableUnknown {
		t.Fatalf("int-or-string field = %+v", count)
	}
}

func TestCRDCorpusLargeSchemaAnnotations(t *testing.T) {
	schema, _ := crdSchema(t, "large")
	pull := navigate(t, schema, DefaultPolicy(), field("spec"), field("imagePullSecrets"), itemSegment())
	name := fieldNamed(t, pull, "name")
	if name.Default == nil || string(name.Default) != `""` {
		t.Fatalf("an empty-string default is a default: %q", name.Default)
	}
	spec := navigate(t, schema, DefaultPolicy(), field("spec"))
	if got := fieldNamed(t, spec, "additionalScrapeConfigs").MapKind; got != MapKindAtomic {
		t.Fatalf("additionalScrapeConfigs map kind = %q", got)
	}
	if spec.Truncated && spec.TruncationReason != TruncatedFields {
		t.Fatalf("truncation = %q", spec.TruncationReason)
	}
	// A tier lists at most MaxNavigationFields fields, so a field's
	// annotations are bounded per tier as well as per field.
	for _, f := range spec.Fields {
		if len(f.Examples) > MaxAnnotationExamples {
			t.Fatalf("%s lists %d examples", f.Segment.Name, len(f.Examples))
		}
	}
}

// chainSchema nests array items depth levels below the root and annotates the
// schema at the bottom. A document's own JSON depth limit equals MaxDepth and
// counts the members of the bottom schema, so a chain of MaxDepth-1 levels is
// the deepest schema a document can hold.
func chainSchema(depth int) string {
	doc := `{"type":"string","default":"bottom","readOnly":true}`
	for range depth {
		doc = `{"type":"array","items":` + doc + `}`
	}
	return doc
}

func TestAnnotationsSurviveTheDepthBudget(t *testing.T) {
	policy := DefaultPolicy()
	deepest := policy.MaxDepth - 1
	schema := resolvedSchema(t, NewCatalog(policy), "a", d2020, chainSchema(deepest), "")
	path := make([]PathSegment, deepest-1)
	for i := range path {
		path[i] = itemSegment()
	}
	nav := navigate(t, schema, policy, path...)
	if len(nav.Fields) != 1 {
		t.Fatalf("fields = %+v", nav.Fields)
	}
	if got := nav.Fields[0]; string(got.Default) != `"bottom"` || !got.ReadOnly {
		t.Fatalf("leaf = %+v", got)
	}
	_, err := normalizeDocument(d2020, []byte(chainSchema(deepest+1)), policy)
	requireCode(t, err, codeResourceLimit, "")
}

func TestAWideAnnotatedSchemaStaysWithinTheBudgets(t *testing.T) {
	const fields = 20000
	var b strings.Builder
	b.WriteString(`{"type":"object","properties":{`)
	for i := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `"f%05d":{"type":"string","default":"d","examples":["a","b","c","d"],"readOnly":true,"description":"field %d"}`, i, i)
	}
	b.WriteString(`}}`)
	policy := DefaultPolicy()
	if b.Len() > policy.MaxDocumentBytes {
		t.Fatalf("fixture is %d bytes", b.Len())
	}
	schema := resolvedSchema(t, NewCatalog(policy), "a", d2020, b.String(), "")
	nav, err := Navigate(context.Background(), schema, nil, policy)
	if err != nil {
		t.Fatal(err)
	}
	if !nav.Truncated || nav.TruncationReason != TruncatedFields || len(nav.Fields) != policy.MaxNavigationFields {
		t.Fatalf("navigation = %d fields, truncated %v %q", len(nav.Fields), nav.Truncated, nav.TruncationReason)
	}
	for _, f := range nav.Fields {
		if len(f.Examples) != MaxAnnotationExamples || f.Default == nil || !f.ReadOnly {
			t.Fatalf("%s = %+v", f.Segment.Name, f)
		}
	}
}
