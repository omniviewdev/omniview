package resourcecatalog

import (
	"context"
	"testing"
)

func TestTheCoveredPlacesAreThoseOfTheTypeAlone(t *testing.T) {
	// Another type of the group keeps unknown fields and has a byte field.
	schema := dialectSchema(t, oas30, `{"components":{"schemas":{
		"widget":{"type":"object","properties":{"name":{"type":"string"},"token":{"type":"string","format":"password"}}},
		"other":{"type":"object","x-kubernetes-preserve-unknown-fields":true,"properties":{"caBundle":{"type":"string","format":"byte"}}}
	}}}`, "/components/schemas/widget")
	got := schema.Covered(context.Background())
	if got.Everything || len(got.Paths) != 1 || got.Paths[0][0].Name != "token" {
		t.Fatalf("covered %+v", got)
	}
}

func TestAnotherTypesFreePartHidesNoWriteOnlyListing(t *testing.T) {
	schema := dialectSchema(t, oas30, `{"components":{"schemas":{
		"widget":{"type":"object","properties":{"token":{"type":"string","writeOnly":true}}},
		"other":{"type":"object","x-kubernetes-preserve-unknown-fields":true}
	}}}`, "/components/schemas/widget")
	got := schema.WriteOnly(context.Background())
	if got.Everything || len(got.Paths) != 1 {
		t.Fatalf("write-only %+v", got)
	}
}
