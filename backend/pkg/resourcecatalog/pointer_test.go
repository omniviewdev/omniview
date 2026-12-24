package resourcecatalog

import (
	"context"
	"slices"
	"testing"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const pointerDocument = `{"type":"object","properties":{
  "spec":{"type":"object","description":"the spec","properties":{
    "containers":{"type":"array","items":{"type":"object","properties":{"image":{"type":"string","description":"the image"}}}},
    "labels":{"type":"object","additionalProperties":{"type":"string"}},
    "replicas":{"type":"integer"}}}}}`

func TestPathOfPointerResolvesTheStepsOfARecordBodyAgainstTheSchema(t *testing.T) {
	schema := resolvedSchema(t, NewCatalog(DefaultPolicy()), "a", d2020, pointerDocument, "")
	for name, test := range map[string]struct {
		pointer string
		path    []PathSegment
		field   string
	}{
		"the root has no steps":              {"", nil, ""},
		"a field":                            {"/spec", []PathSegment{field("spec")}, "the spec"},
		"a field of a field":                 {"/spec/replicas", []PathSegment{field("spec"), field("replicas")}, ""},
		"the item of an array, by its index": {"/spec/containers/0", []PathSegment{field("spec"), field("containers"), {Kind: SegmentItem}}, ""},
		"a field of the item of an array":    {"/spec/containers/12/image", []PathSegment{field("spec"), field("containers"), {Kind: SegmentItem}, field("image")}, "the image"},
		"the member after the last":          {"/spec/containers/-", []PathSegment{field("spec"), field("containers"), {Kind: SegmentItem}}, ""},
		"the value of a map, by its key":     {"/spec/labels/app~1name", []PathSegment{field("spec"), field("labels"), {Kind: SegmentMapValue, Name: "app/name"}}, ""},
	} {
		path, described, err := PathOfPointer(context.Background(), schema, test.pointer, DefaultPolicy())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(path, test.path) {
			t.Fatalf("%s: path = %v, want %v", name, path, test.path)
		}
		switch {
		case test.pointer == "" && described != nil:
			t.Fatalf("%s: the root is no field of a parent: %+v", name, described)
		case test.pointer != "" && described == nil:
			t.Fatalf("%s: the field that the pointer names is listed with its parent's", name)
		case described != nil && described.Description != test.field:
			t.Fatalf("%s: described %q, want %q", name, described.Description, test.field)
		}
	}
}

func TestSchemaPointerFollowsSchemaEdges(t *testing.T) {
	const document = `{"type":"object","properties":{
		"known":{"type":"integer"},
		"tuple":{"type":"array","prefixItems":[{"type":"string"},{"type":"object","properties":{"id":{"type":"integer"}}}],"items":{"type":"boolean"}},
		"closed":{"type":"array","prefixItems":[{"type":"integer"}],"items":false},
		"empty":{"type":"array","items":false},
		"no-first":{"type":"array","prefixItems":[false],"items":{"type":"string"}},
		"list":{"type":"array","items":{"type":"number"}}},
		"patternProperties":{"^p/":{"$ref":"#/$defs/pattern"}},
		"additionalProperties":{"type":"object","properties":{"extra":{"type":"boolean"}}},
		"$defs":{"pattern":{"type":"object","properties":{"value":{"type":"string"}}}}}`
	schema := resolvedSchema(t, NewCatalog(DefaultPolicy()), "a", d2020, document, "")
	policy := DefaultPolicy()
	policy.MaxNavigationFields = 1
	for _, test := range []struct{ pointer, typ, child string }{
		{"/known", "integer", ""},
		{"/extra-key", "object", "extra"},
		{"/extra-key/extra", "boolean", ""},
		{"/12/extra", "boolean", ""},
		{"/p~1key", "object", "value"},
		{"/p~1key/value", "string", ""},
		{"/p~1key/extra", "", ""},
		{"/tuple/0", "string", ""},
		{"/tuple/1", "object", "id"},
		{"/tuple/1/id", "integer", ""},
		{"/tuple/2", "boolean", ""},
		{"/tuple/-", "boolean", ""},
		{"/tuple/01", "", ""},
		{"/closed/1", "", ""},
		{"/empty/0", "", ""},
		{"/no-first/0", "", ""},
		{"/no-first/1", "string", ""},
		{"/list/42", "number", ""},
	} {
		t.Run(test.pointer, func(t *testing.T) {
			path, described, err := PathOfPointer(t.Context(), schema, test.pointer, policy)
			if test.typ == "" {
				requireCode(t, err, codeInvalidRequest, "")
				return
			}
			if err != nil || described == nil || !slices.Equal(described.Types, []string{test.typ}) {
				t.Fatalf("field = %+v, %v; want %s", described, err, test.typ)
			}
			nav, err := Navigate(t.Context(), schema, path, policy)
			if err != nil || test.child != "" && (len(nav.Fields) != 1 || nav.Fields[0].Segment.Name != test.child) {
				t.Fatalf("children = %+v, %v; want %q", nav, err, test.child)
			}
		})
	}
}

func TestANamedMapValueIsResolvedThroughTheSameEdgesByNavigationAndPrivacy(t *testing.T) {
	schema := scopeSchema(t, d2020, `{"type":"object","properties":{"m":{"type":"object",
		"properties":{"fixed":{"type":"string"}},
		"additionalProperties":{"type":"object","allOf":[
			{"properties":{"c":{"type":"string","default":"d"}}},
			{"properties":{"c":{"type":"string","writeOnly":true}}}]}}}}`)
	// A key that the map declares names no map value.
	_, err := Navigate(t.Context(), schema, []PathSegment{field("m"), {Kind: SegmentMapValue, Name: "fixed"}}, DefaultPolicy())
	requireCode(t, err, codeInvalidRequest, "")
	// A key it does not declare names the map value, with that key's privacy.
	values := fieldsAt(t, schema, field("m"), PathSegment{Kind: SegmentMapValue, Name: "k"})
	if _, ok := values["c"]; !ok {
		t.Fatalf("the map value lists %v", values)
	}
	requireNoHints(t, "m.k.c", values["c"])
}

func TestPathOfPointerRefusesAPathThatTheSchemaDoesNotHave(t *testing.T) {
	schema := resolvedSchema(t, NewCatalog(DefaultPolicy()), "a", d2020, pointerDocument, "")
	for name, pointer := range map[string]string{
		"a field that is not listed":     "/spec/nothing",
		"an index of an object":          "/spec/replicas/0",
		"a key of an array":              "/spec/containers/image",
		"a step below a leaf":            "/spec/replicas/more",
		"text that is not a pointer":     "spec",
		"an index with a leading zero":   "/spec/containers/01",
		"an index that is not a number":  "/spec/containers/1e3",
		"an index that is negative":      "/spec/containers/-1",
		"a pointer into an empty object": "/spec/labels/a/b",
	} {
		_, _, err := PathOfPointer(context.Background(), schema, pointer, DefaultPolicy())
		if resourcev2.ErrorCode(err) != "INVALID_REQUEST" {
			t.Fatalf("%s: error = %v, want INVALID_REQUEST", name, err)
		}
	}
}

func TestPathOfPointerHasNothingToResolveInAnAbsentSchema(t *testing.T) {
	path, described, err := PathOfPointer(context.Background(), nil, "/spec/replicas", DefaultPolicy())
	if err != nil || path != nil || described != nil {
		t.Fatalf("absent schema: %v, %v, %v", path, described, err)
	}
}
