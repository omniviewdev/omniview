package resource

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A custom type is often declared in part: an object that keeps unknown fields, a rule under `not`, and, in the one document that a group version publishes, other types with secrets of their own. None of that says anything about the
// values this type declares, so their hints stay.

func freeSchema(spec, more string) string {
	return strings.Replace(strings.Replace(presentationSchema(false), `"size":{"type":"integer"}`, `"size":{"type":"integer"}`+spec, 1), `"type":"object","properties":{`, `"type":"object",`+more+`"properties":{`, 1)
}

func TestAFreePartOfATypeLeavesWhatIsDeclared(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"))
	for name, schema := range map[string]string{
		"an object that keeps unknown fields": freeSchema(`,"values":{"type":"object","x-kubernetes-preserve-unknown-fields":true}`, ""),
		"an embedded object":                  freeSchema(`,"template":{"type":"object","x-kubernetes-embedded-resource":true,"x-kubernetes-preserve-unknown-fields":true}`, ""),
		"a rule under not":                    freeSchema(`,"name":{"type":"string","not":{"enum":["x"]}}`, ""),
		"a secret of another type":            freeSchema("", `"$defs":{"issuer":{"type":"object","properties":{"caBundle":{"type":"string","format":"byte"}}}},`),
	} {
		t.Run(name, func(t *testing.T) {
			f := newPresentationFixture(t, map[string]string{"widgets": schema}, presentedType("widgets", declared))
			f.readSchema(t, "widgets")

			served := f.catalog(t)
			assert.Equal(t, declared, presentationOf(t, served, "widgets"))
			assert.Zero(t, served.Dropped.Presentation)
		})
	}
}

func TestAFreePartNamesNoValueAndAnUnknownRuleStillWithholds(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"), column("chart", "spec", "values", "chart"))
	f := newPresentationFixture(t, map[string]string{"widgets": freeSchema(`,"values":{"type":"object","x-kubernetes-preserve-unknown-fields":true}`, "")}, presentedType("widgets", declared))
	f.readSchema(t, "widgets")
	assert.Equal(t, declaredPresentation(column("size", "spec", "size")), presentationOf(t, f.catalog(t), "widgets"), "a value nobody declared is not known to be no secret")

	// A schema that attaches by a condition may mark any value of the type.
	f = newPresentationFixture(t, map[string]string{"widgets": freeSchema(`,"mode":{"type":"object","if":{"type":"object"},"then":{"type":"object"}}`, "")}, presentedType("widgets", declared))
	f.readSchema(t, "widgets")
	assert.Equal(t, withheld(declared), presentationOf(t, f.catalog(t), "widgets"))
}

// An embedded resource may be a Secret, whose payload is told by its place at the root of a record and not below one.
func TestNoHintPointsBelowAnEmbeddedResource(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"), column("conf", "spec", "template", "stringData", "conf"))
	f := newPresentationFixture(t, map[string]string{"widgets": freeSchema(`,"template":{"type":"object","x-kubernetes-embedded-resource":true,"properties":{"stringData":{"type":"object","properties":{"conf":{"type":"string"}}}}}`, "")}, presentedType("widgets", declared))
	f.readSchema(t, "widgets")

	served := f.catalog(t)
	assert.Equal(t, []resource.ColumnHint{column("size", "spec", "size")}, presentationOf(t, served, "widgets").Columns)
	assert.Equal(t, 1, served.Dropped.Presentation)
}

// An encoded value (`format: byte` or `binary`) often says how it is written and not that it is secret, so it withholds the values it can reach and leaves the rest of the type. A password, a write-only value and `x-sensitive`
// still withhold the whole type: a controller may repeat such a value in a status or a message.
func TestAnEncodedValueWithholdsWhatItReachesAndNoMore(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"), column("blob", "spec", "blob"))
	served := func(t *testing.T, schema string) []resource.ColumnHint {
		f := newPresentationFixture(t, map[string]string{"widgets": schema}, presentedType("widgets", declared))
		f.readSchema(t, "widgets")
		p := presentationOf(t, f.catalog(t), "widgets")
		return p.Columns
	}

	// The good case: a body of bytes deep in a route, and the values beside it (Istio's VirtualService).
	blob := `,"blob":{"type":"string","format":"byte"}`
	assert.Equal(t, []resource.ColumnHint{column("size", "spec", "size")}, served(t, freeSchema(blob, "")))

	// A mark that another branch lays over every member nobody named there reaches a declared member too.
	lying := strings.Replace(presentationSchema(false), `"spec":{"type":"object",`, `"spec":{"type":"object","allOf":[{"type":"object","additionalProperties":{"type":"string","format":"binary"}}],`, 1)
	assert.Empty(t, served(t, lying))

	// And one on the items of the conditions reaches their members.
	conditioned := strings.Replace(presentationSchema(false), `"items":{"type":"object",`, `"items":{"type":"object","allOf":[{"type":"object","additionalProperties":{"type":"string","format":"byte"}}],`, 1)
	f := newPresentationFixture(t, map[string]string{"widgets": conditioned}, presentedType("widgets", declared))
	f.readSchema(t, "widgets")
	assert.Nil(t, presentationOf(t, f.catalog(t), "widgets").ConditionsField)

	// A value the schema marks secret withholds the column that names it, and no other.
	for _, mark := range []string{`"format":"password"`, `"writeOnly":true`, `"x-sensitive":true`} {
		assert.Equal(t, []resource.ColumnHint{column("size", "spec", "size")}, served(t, freeSchema(`,"blob":{"type":"string",`+mark+`}`, "")), mark)
	}
}
