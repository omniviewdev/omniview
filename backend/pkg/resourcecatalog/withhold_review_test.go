package resourcecatalog

import (
	"context"
	"strconv"
	"strings"
	"testing"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func dialectSchema(t testing.TB, dialect, document, root string) *Schema {
	t.Helper()
	schema, err := resolveDocument(t, dialect, document, root)
	if err != nil {
		t.Fatalf("resolve: %v\n%s", err, document)
	}
	return schema
}

// stays reports whether the canary is in what is left of a value: a schema that lists no places gives none.
func stays(schema *Schema, value resourcev2.Value) bool {
	out, ok := Withhold(value, schema.Sensitive(context.Background()))
	return ok && holds(out)
}

const (
	draft07 = resourcev2.DialectJSONSchemaDraft07
	oas30   = resourcev2.DialectOpenAPI30
	secret  = `{"type":"string","format":"password"}`
)

func TestAMarkTheWalkCannotPlaceWithholdsTheValue(t *testing.T) {
	auth := func(value resourcev2.Value) resourcev2.Value {
		return object(map[string]resourcev2.Value{"auth": object(map[string]resourcev2.Value{"token": value})})
	}
	beside := `{"$ref":"REF","properties":{"token":` + secret + `}}`
	pets := func(discriminator, extra string) string {
		return `{"components":{"schemas":{
			"Pet":{"type":"object","properties":{"kind":{"type":"string"}}` + extra + `,"discriminator":{"propertyName":"kind"` + discriminator + `}},
			"Dog":{"allOf":[{"$ref":"#/components/schemas/Pet"},{"type":"object","properties":{"token":` + secret + `}}]}}}}`
	}
	token := object(map[string]resourcev2.Value{"kind": text("dog"), "token": text(canary)})
	for name, row := range map[string]struct {
		dialect, document, root string
		value                   resourcev2.Value
	}{
		"beside a ref in draft-07": {draft07, `{"type":"object","properties":{"auth":` +
			strings.Replace(beside, "REF", "#/definitions/plain", 1) + `},"definitions":{"plain":{"type":"object"}}}`, "", auth(text(canary))},
		"beside a ref in OpenAPI 3.0": {oas30, `{"components":{"schemas":{"plain":{"type":"object"},"Root":{"type":"object","properties":{"auth":` +
			strings.Replace(beside, "REF", "#/components/schemas/plain", 1) + `}}}}}`, "/components/schemas/Root", auth(text(canary))},
		"a mapped subtype":     {oas30, pets(`,"mapping":{"dog":"#/components/schemas/Dog"}`, ""), "/components/schemas/Pet", token},
		"a subtype by name":    {oas30, pets("", ""), "/components/schemas/Pet", token},
		"a subtype not listed": {oas30, pets(`,"mapping":{"dog":"Dog"}`, `,"oneOf":[{"type":"object"}]`), "/components/schemas/Pet", token},
		"content of a string": {d2020, `{"type":"object","properties":{"blob":{"type":"string","contentSchema":
			{"type":"object","properties":{"token":` + secret + `}}}}}`, "", object(map[string]resourcev2.Value{"blob": text(canary)})},
		"an extension": {d2020, `{"type":"object","x-shape":{"x-sensitive":true}}`, "", object(map[string]resourcev2.Value{"a": text(canary)})},
	} {
		if stays(dialectSchema(t, row.dialect, row.document, row.root), row.value) {
			t.Errorf("%s: the value comes out", name)
		}
	}
}

// A discriminator whose subtypes are all branches the walk takes loses nothing, and marked data in an enum or an
// example is no mark.
func TestWhatTheWalkPlacesIsStillListed(t *testing.T) {
	for name, row := range map[string]struct{ dialect, document, root string }{
		"listed subtypes": {oas30, `{"components":{"schemas":{
			"Pet":{"oneOf":[{"$ref":"#/components/schemas/Dog"}],"discriminator":{"propertyName":"kind","mapping":{"dog":"Dog"}}},
			"Dog":{"type":"object","properties":{"token":` + secret + `}}}}}`, "/components/schemas/Pet"},
		"data": {d2020, `{"type":"object","properties":{"token":` + secret + `,"format":{"type":"string"},
			"default":{"type":"object","default":{"x-sensitive":true},"enum":[{"writeOnly":true}]}}}`, ""},
		"an unused component": {oas30, `{"components":{"schemas":{"Other":` + secret + `,
			"Root":{"type":"object","properties":{"token":` + secret + `}}}}}`, "/components/schemas/Root"},
	} {
		places := dialectSchema(t, row.dialect, row.document, row.root).Sensitive(context.Background())
		if places.Everything || len(places.Paths) != 1 {
			t.Errorf("%s: %+v", name, places)
		}
	}
}

// The checks of the next step read the bodies of real types: what withholds a doubtful schema must not withhold these.
func TestAKubernetesPodGivesABody(t *testing.T) {
	places := admitKubernetesPodSchema(t).Sensitive(context.Background())
	if places.Everything {
		t.Fatal("the places of a pod cannot be listed")
	}
}

// eightWays is a place reached by five levels of an allOf that names the next level eight times.
func eightWays() string {
	defs := []string{`"d0":{"type":"object","properties":{"token":` + secret + `}}`}
	for i := 1; i <= 5; i++ {
		ref := `{"$ref":"#/$defs/d` + strconv.Itoa(i-1) + `"}`
		defs = append(defs, `"d`+strconv.Itoa(i)+`":{"allOf":[`+strings.Repeat(ref+",", 7)+ref+`]}`)
	}
	return `{"$ref":"#/$defs/d5","$defs":{` + strings.Join(defs, ",") + `}}`
}

func TestASharedSchemaIsExpandedOnce(t *testing.T) {
	places := dialectSchema(t, d2020, eightWays(), "").Sensitive(context.Background())
	if places.Everything || len(places.Paths) != 1 {
		t.Fatalf("%+v", places)
	}
}

func TestMembersWithNothingMarkedCostNothing(t *testing.T) {
	var fields []string
	for i := range maxWriteOnlyPaths {
		fields = append(fields, `"f`+strconv.Itoa(i)+`":`+secret)
	}
	places := dialectSchema(t, d2020,
		`{"type":"object","additionalProperties":{"type":"object","properties":{`+strings.Join(fields, ",")+`}}}`, "",
	).Sensitive(context.Background())
	members := map[string]resourcev2.Value{}
	for i := range 1024 {
		members["m"+strconv.Itoa(i)] = object(map[string]resourcev2.Value{})
	}
	value := object(members)
	if places.Everything || len(places.Paths) != maxWriteOnlyPaths {
		t.Fatalf("places: %v, %d", places.Everything, len(places.Paths))
	}
	if n := testing.AllocsPerRun(5, func() { Withhold(value, places) }); n > 16 {
		t.Fatalf("%v allocations for 1,024 empty members", n)
	}
}

// What WriteOnly answers is what it answered before the listing of sensitive places shared its walk.
func TestWriteOnlyAnswersAreThoseOfItsOwnWalk(t *testing.T) {
	for name, row := range map[string]struct {
		dialect, document, root string
		everything              bool
		paths                   int
	}{
		"beside a ref": {draft07, `{"type":"object","properties":{"auth":{"$ref":"#/definitions/p","properties":
			{"token":{"writeOnly":true}}}},"definitions":{"p":{}}}`, "", false, 0},
		"content":           {d2020, `{"type":"object","contentSchema":{"writeOnly":true}}`, "", false, 0},
		"shared expansions": {d2020, strings.ReplaceAll(eightWays(), `"format":"password"`, `"writeOnly":true`), "", true, 0},
	} {
		got := dialectSchema(t, row.dialect, row.document, row.root).WriteOnly(context.Background())
		if got.Everything != row.everything || len(got.Paths) != row.paths {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
