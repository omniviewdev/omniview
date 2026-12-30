package resourcecatalog

import (
	"slices"
	"strings"
	"testing"
)

// scopeOnly lifts the document gate from a schema resolved for this test
// alone, so that a test reads the inner rule: the scope of each pointer.
func scopeOnly(schema *Schema) *Schema {
	schema.Document.hintsWithheld = false
	return schema
}

func scopeSchema(t *testing.T, dialect, document string) *Schema {
	t.Helper()
	return scopeOnly(fixtureSchema(t, dialect, document))
}

// gatedDocument declares a field a with a default and the keywords given
// beside it, and a plain field b with a default.
func gatedDocument(keywords string) string {
	if keywords != "" {
		keywords = ", " + keywords
	}
	return `{"type":"object","properties":{
		"a": {"type": "string", "default": "d", "examples": ["e"]` + keywords + `},
		"b": {"type": "string", "default": "keep", "examples": ["e"]}}}`
}

func TestADocumentWithAnySensitiveSchemaServesNoHints(t *testing.T) {
	for name, document := range map[string]string{
		"write-only beside the default": gatedDocument(`"writeOnly": true`),
		"x-sensitive":                   gatedDocument(`"x-sensitive": true`),
		"a password format":             gatedDocument(`"format": "password"`),
		"a binary format":               gatedDocument(`"format": "binary"`),
		"a byte format":                 gatedDocument(`"format": "byte"`),
		"write-only deep in an unrelated branch": `{"type":"object","properties":{
			"a": {"type": "string", "default": "d"},
			"b": {"type": "object", "default": {"x": 1}, "properties": {"x": {"type": "integer", "default": 1}}}},
			"$defs": {"unused": {"oneOf": [{"type": "object"}, {"properties": {"deep": {"items": {"writeOnly": true}}}}]}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			schema := fixtureSchema(t, d2020, document)
			for _, f := range navigate(t, schema, DefaultPolicy()).Fields {
				requireNoHints(t, f.Segment.Name, f)
			}
			if f := pointerField(t, schema, "/b"); f.Default != nil || f.Examples != nil {
				t.Fatalf("/b serves %s %q", f.Default, texts(f.Examples))
			}
		})
	}
	// The flags and kinds are not hints: they stay.
	fields := annotationFields(t, d2020, `{"type":"object","properties":{
		"token": {"type": "string", "writeOnly": true},
		"id":    {"type": "string", "readOnly": true, "default": "x"},
		"ports": {"type": "array", "items": {}, "x-kubernetes-list-type": "map", "x-kubernetes-list-map-keys": ["port"]}}}`)
	if !fields["token"].WriteOnly || !fields["id"].ReadOnly || fields["id"].Default != nil || fields["ports"].MapKind != MapKindGranular {
		t.Fatalf("fields = %+v", fields)
	}
}

func TestAKeywordTheScopeDoesNotModelWithholdsEveryHint(t *testing.T) {
	cases := []struct {
		name, dialect, keywords string
	}{
		{"if and then, as reported", d2020, `"if": true, "then": {"type": "string"}`},
		{"if", d2020, `"if": {"type": "string"}`},
		{"then", d2020, `"then": {"type": "string"}`},
		{"else", d2020, `"else": {"type": "string"}`},
		{"dependentSchemas", d2020, `"dependentSchemas": {"x": {"type": "object"}}`},
		{"dependencies, schema form", dDraft7, `"dependencies": {"x": {"type": "object"}}`},
		{"contains", d2020, `"contains": {"type": "string"}`},
		{"not", d2020, `"not": {"type": "integer"}`},
		{"propertyNames", d2020, `"propertyNames": {"maxLength": 3}`},
		{"unevaluatedProperties", d2020, `"unevaluatedProperties": {"type": "string"}`},
		{"unevaluatedItems", d2020, `"unevaluatedItems": {"type": "string"}`},
		{"tuple items", dDraft7, `"items": [{"type": "string"}]`},
		{"additionalItems", dDraft7, `"additionalItems": {"type": "string"}`},
		{"prefixItems where the dialect ignores them", dDraft7, `"prefixItems": [{"type": "string"}]`},
		{"an unsupported pattern", d2020, `"patternProperties": {"(?=x)": {"type": "string"}}`},
		{"patternProperties where the dialect ignores them", dOAS30, `"patternProperties": {"^x": {"type": "string"}}`},
		{"preserve-unknown-fields", d2020, `"x-kubernetes-preserve-unknown-fields": true`},
		{"embedded-resource", d2020, `"x-kubernetes-embedded-resource": true`},
		{"$dynamicRef", d2020, `"$dynamicRef": "#meta"`},
		{"$recursiveRef", d2020, `"$recursiveRef": "#"`},
		{"an external $ref", d2020, `"$ref": "https://example.com/s.json"`},
		{"an anchor $ref", d2020, `"$ref": "#name"`},
		{"a nested $id", d2020, `"$id": "https://example.com/a"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fields := annotationFields(t, tc.dialect, gatedDocument(tc.keywords))
			requireNoHints(t, "a", fields["a"])
			requireNoHints(t, "b", fields["b"])
		})
	}
	// Deep in an unused definition, a keyword still closes the document.
	fields := annotationFields(t, d2020, `{"type":"object","properties":{"b":{"type":"string","default":"keep"}},
		"$defs":{"unused":{"properties":{"x":{"not":{"type":"string"}}}}}}`)
	requireNoHints(t, "b", fields["b"])
	// A property may be named like a keyword, and the array form of
	// dependencies attaches no schema.
	for _, tc := range []struct{ dialect, document string }{
		{d2020, ``},
		{d2020, `"enum": ["d", {"if": true, "writeOnly": true}]`},
		{dDraft7, `"dependencies": {"x": ["y"]}`},
	} {
		plain := annotationFields(t, tc.dialect, gatedDocument(tc.document))
		requireHints(t, "a beside "+tc.document, plain["a"], `"d"`)
		requireHints(t, "b beside "+tc.document, plain["b"], `"keep"`)
	}
	named := annotationFields(t, d2020, `{"type":"object","properties":{
		"if": {"type": "string", "default": "d"}, "not": {"type": "object", "properties": {"contains": {"type": "string"}}}}}`)
	requireHints(t, "a property named if", named["if"], `"d"`)
}

// gateResults normalizes an OpenAPI document, counts the schemas of its
// components and says whether the document serves hints.
func gateResults(t *testing.T, document []byte) (int, bool) {
	t.Helper()
	normalized, err := normalizeDocument(dOAS30, document, DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	types := 0
	for _, node := range normalized.Nodes[1:] {
		if name, ok := strings.CutPrefix(node.Pointer, "/components/schemas/"); ok && !strings.Contains(name, "/") {
			types++
		}
	}
	return types, !normalized.hintsWithheld
}

func TestTheHintGateOnRealDocuments(t *testing.T) {
	var crds []string
	for _, file := range []string{"large", "list-map-keys", "open-objects"} {
		// Wrapped as crdSchema wraps them.
		document := `{"components":{"schemas":{"Fixture":` + string(gunzipFixture(t, "testdata/crd/"+file+".json.gz")) + `}}}`
		if _, ok := gateResults(t, []byte(document)); ok {
			crds = append(crds, file)
		}
	}
	served, types := 0, 0
	for _, file := range []string{"api__v1", "apis__apps__v1"} {
		n, ok := gateResults(t, gunzipFixture(t, "testdata/kubernetes/"+file+".json.gz"))
		types += n
		if ok {
			served += n
		}
	}
	// open-objects preserves unknown fields; the core group's document holds
	// byte-format Secret and ConfigMap data, so none of its types serves a
	// hint, while every apps type does.
	if !slices.Equal(crds, []string{"large", "list-map-keys"}) || served != 166 || types != 424 {
		t.Fatalf("CRDs that serve hints: %v; Kubernetes types that serve hints: %d of %d", crds, served, types)
	}
}
