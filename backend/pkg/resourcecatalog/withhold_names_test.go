package resourcecatalog

import (
	"strings"
	"testing"
)

// The names of a type's values are withheld by every mark that the places of its values are withheld by: a mark that no
// node holds is still one.
func TestAMarkNoNodeHoldsWithholdsTheNames(t *testing.T) {
	beside := `{"$ref":"REF","properties":{"token":` + secret + `}}`
	pets := func(discriminator, extra string) string {
		return `{"components":{"schemas":{
			"Pet":{"type":"object","properties":{"kind":{"type":"string"}}` + extra + `,"discriminator":{"propertyName":"kind"` + discriminator + `}},
			"Dog":{"allOf":[{"$ref":"#/components/schemas/Pet"},{"type":"object","properties":{"token":` + secret + `}}]}}}}`
	}
	for name, row := range map[string]struct{ dialect, document, root string }{
		"beside a ref in draft-07": {draft07, `{"type":"object","properties":{"auth":` +
			strings.Replace(beside, "REF", "#/definitions/plain", 1) + `},"definitions":{"plain":{"type":"object"}}}`, ""},
		"beside a ref in OpenAPI 3.0": {oas30, `{"components":{"schemas":{"plain":{"type":"object"},"Root":{"type":"object","properties":{"auth":` +
			strings.Replace(beside, "REF", "#/components/schemas/plain", 1) + `}}}}}`, "/components/schemas/Root"},
		"a mapped subtype":     {oas30, pets(`,"mapping":{"dog":"#/components/schemas/Dog"}`, ""), "/components/schemas/Pet"},
		"a subtype by name":    {oas30, pets("", ""), "/components/schemas/Pet"},
		"a subtype not listed": {oas30, pets(`,"mapping":{"dog":"Dog"}`, `,"oneOf":[{"type":"object"}]`), "/components/schemas/Pet"},
		"content of a string": {d2020, `{"type":"object","properties":{"blob":{"type":"string","contentSchema":
			{"type":"object","properties":{"token":` + secret + `}}}}}`, ""},
		"an extension": {d2020, `{"type":"object","x-shape":{"x-sensitive":true}}`, ""},
		"under not":    {d2020, `{"type":"object","properties":{"a":{"type":"string","not":` + secret + `}}}`, ""},
		"beside kept unknown fields": {oas30, `{"components":{"schemas":{"Root":{"type":"object","properties":{"values":
			{"type":"object","x-kubernetes-preserve-unknown-fields":true,"additionalProperties":` + secret + `}}}}}}`, "/components/schemas/Root"},
	} {
		if !dialectSchema(t, row.dialect, row.document, row.root).WithholdsNames() {
			t.Errorf("%s: the names are served", name)
		}
	}
}
