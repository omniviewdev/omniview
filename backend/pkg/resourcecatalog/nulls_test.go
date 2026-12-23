package resourcecatalog

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"testing"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func served(t *testing.T, name string) resourcev2.Value {
	t.Helper()
	raw, err := os.ReadFile("testdata/kubernetes/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return body(t, string(raw))
}

func coreSchema(t *testing.T, definition string) *Schema {
	t.Helper()
	compressed, err := os.ReadFile("testdata/kubernetes/api__v1.json.gz")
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
	return admitSchema(t, dOAS30, string(document), "#/components/schemas/io.k8s.api.core.v1."+definition)
}

func admitted(t *testing.T, schema *Schema, value resourcev2.Value) (Admission, error) {
	t.Helper()
	pruned, err := WithoutRefusedNulls(t.Context(), schema, value, DefaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	return Admit(t.Context(), schema, pruned, resourcev2.Coverage{Kind: completeCoverageKind}, DefaultPolicy())
}

// A server writes null for some members that its schema gives a text or a list: the member is read as absent.
func TestServedObjectsWithNullMembersAreAdmitted(t *testing.T) {
	for definition, name := range map[string]string{"Pod": "pod-served.json", "Event": "event-served.json"} {
		schema := coreSchema(t, definition)
		value := served(t, name)

		admission, err := admitted(t, schema, value)

		if err != nil || len(admission.UnavailablePaths) != 0 {
			t.Fatalf("%s: %v, %v", definition, err, admission.UnavailablePaths)
		}
	}
}

const driversSchema = `{"components":{"schemas":{"T":{"type":"object","properties":{"spec":{"allOf":[{"$ref":"#/components/schemas/S"}]}}},
	"S":{"type":"object","required":["drivers"],"properties":{
		"drivers":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"}}}},
		"note":{"type":"string"},
		"free":{"type":"string","nullable":true},
		"list":{"type":"array","items":{"type":"string"}},
		"by":{"type":"object","additionalProperties":{"type":"string"}}}}}}}`

func TestOnlyANullMemberTheSchemaRefusesIsDropped(t *testing.T) {
	schema := admitSchema(t, dOAS30, driversSchema, "#/components/schemas/T")
	value := body(t, `{"spec":{"drivers":[],"note":null,"free":null,"by":{"a":null,"b":"x"},"list":["a"]}}`)

	pruned, err := WithoutRefusedNulls(t.Context(), schema, value, DefaultPolicy())

	if err != nil {
		t.Fatal(err)
	}
	spec := pruned.Map["spec"].Map
	if _, held := spec["note"]; held {
		t.Error("a refused null member stayed")
	}
	if _, held := spec["by"].Map["a"]; held {
		t.Error("a refused null value of a map stayed")
	}
	if spec["free"].Kind != "null" || spec["by"].Map["b"].String != "x" {
		t.Errorf("an allowed null or another member went: %v", spec)
	}
	if _, held := value.Map["spec"].Map["note"]; !held {
		t.Error("the value that was given changed")
	}
}

// Dropping the member does not make a required one optional, and a null item of a list is not dropped.
func TestARequiredNullAndANullItemStayRefused(t *testing.T) {
	schema := admitSchema(t, dOAS30, driversSchema, "#/components/schemas/T")
	for name, raw := range map[string]string{
		"required": `{"spec":{"drivers":null}}`,
		"item":     `{"spec":{"drivers":[],"list":["a",null]}}`,
	} {
		admission, err := admitted(t, schema, body(t, raw))

		if err == nil && len(admission.UnavailablePaths) == 0 {
			t.Errorf("%s: admitted", name)
		}
	}
}
