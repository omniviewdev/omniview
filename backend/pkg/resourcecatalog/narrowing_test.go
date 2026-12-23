package resourcecatalog

import (
	"slices"
	"testing"
)

// The real Pod schema leaves unenforced only what narrows its values, so a check may read its bodies; one more
// keyword that the list does not hold, and it may not.
func TestTheKubernetesPodSchemaOnlyNarrows(t *testing.T) {
	schema := admitKubernetesPodSchema(t)

	if schema.Validation != ValidationReduced || !OnlyNarrows(schema.Unvalidated) {
		t.Fatalf("validation = %q, unvalidated = %v", schema.Validation, schema.Unvalidated)
	}
	if schema.Sensitive(t.Context()).Everything {
		t.Fatal("the sensitive places of a Pod cannot be listed")
	}
	more := append(slices.Clone(schema.Unvalidated), Constraint{Pointer: "", Keyword: "not"})
	if OnlyNarrows(more) {
		t.Fatal("a keyword that is not listed passed")
	}
}

// A rule of a type definition only refuses values: a schema that carries one is read.
func TestASchemaWithValidationRulesOnlyNarrows(t *testing.T) {
	schema := admitSchema(t, dOAS30, `{"components":{"schemas":{"T":{"type":"object","properties":{
		"replicas":{"type":"integer"}},"x-kubernetes-validations":[{"rule":"self.replicas > 0"}]}}}}`, "#/components/schemas/T")

	if schema.Validation != ValidationReduced || !OnlyNarrows(schema.Unvalidated) {
		t.Fatalf("validation = %q, unvalidated = %v", schema.Validation, schema.Unvalidated)
	}
}

func TestASensitiveMarkUnderAReducedSchemaIsWithheld(t *testing.T) {
	schema := admitSchema(t, dOAS30, `{"components":{"schemas":{"T":{"type":"object","properties":{
		"items":{"type":"array","x-kubernetes-list-type":"set","items":{"type":"object","properties":{
			"secret":{"type":"string","writeOnly":true}}}}}}}}}`, "#/components/schemas/T")
	if schema.Validation != ValidationReduced || !OnlyNarrows(schema.Unvalidated) {
		t.Fatalf("validation = %q, unvalidated = %v", schema.Validation, schema.Unvalidated)
	}
	value := body(t, `{"items":[{"secret":"canary"}]}`)

	withheld, ok := Withhold(value, schema.Sensitive(t.Context()))

	if !ok || withheld.Map["items"].List[0].Map["secret"].String != Withheld {
		t.Fatalf("withheld = %v, %+v", ok, withheld)
	}
}
