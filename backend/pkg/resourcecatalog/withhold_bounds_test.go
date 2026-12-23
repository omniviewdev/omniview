package resourcecatalog

import (
	"context"
	"runtime"
	"strings"
	"testing"
)

// Looking for marks takes room for one pointer, not for one of every value of the document: the margin here is between
// hundreds of kilobytes and tens of megabytes.
func TestLookingForMarksCopiesNoPointerForEachValue(t *testing.T) {
	document := func(mark string) string {
		return `{"type":"object","properties":{"a":{"type":"string"` + mark + `}},"x-` + strings.Repeat("k", 32<<10) +
			`":[` + strings.Repeat("1,", 1023) + `1]}`
	}
	allocated := func(document string) uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		dialectSchema(t, d2020, document, "")
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	unmarked, marked := allocated(document("")), allocated(document(`,"format":"password"`))
	if marked > unmarked+4<<20 {
		t.Fatalf("%d bytes with a mark, %d without", marked, unmarked)
	}
}

func TestADiscriminatorAtNoNodeWithholdsEverything(t *testing.T) {
	places := dialectSchema(t, oas30, `{"components":{"schemas":{"plain":{"type":"object"},"Root":{"type":"object","properties":{
		"token":`+secret+`,
		"auth":{"$ref":"#/components/schemas/plain","properties":{"pet":{"discriminator":{"propertyName":"kind"}}}}}}}}}`,
		"/components/schemas/Root").Sensitive(context.Background())
	if !places.Everything {
		t.Fatalf("%+v", places)
	}
}
