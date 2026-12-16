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
		"the value of a map, by its key":     {"/spec/labels/app~1name", []PathSegment{field("spec"), field("labels"), {Kind: SegmentMapValue}}, ""},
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
