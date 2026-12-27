package resource

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// closedDocument gives texts under names of secrets, with and without a closed list, at every kind of place.
const closedDocument = `{"type":"object","$defs":{"mode":{"type":"string","enum":["required","optional"]}},"properties":{"spec":{"type":"object","properties":{
	"httpTokens":{"type":"string","enum":["required","optional"]},
	"tokenByRef":{"$ref":"#/$defs/mode"},
	"tokenByAllOf":{"type":"string","allOf":[{"$ref":"#/$defs/mode"}]},
	"users":{"type":"array","items":{"type":"object","properties":{"passwordPolicy":{"type":"string","enum":["Never"]}}}},
	"tokenOutside":{"type":"string","enum":["required","optional"]},
	"tokenNarrowed":{"type":"string","enum":["required","hunter2"],"allOf":[{"$ref":"#/$defs/mode"}]},
	"tokenMarked":{"type":"string","x-sensitive":true,"enum":["required"]},
	"passwordFormat":{"type":"string","format":"password","enum":["required"]},
	"tokenWrittenOnly":{"type":"string","writeOnly":true,"enum":["required"]},
	"tokenFree":{"type":"string"},
	"tokenEither":{"anyOf":[{"type":"string","enum":["required"]},{"type":"string"}]},
	"tokenOneOf":{"oneOf":[{"type":"string","enum":["required"]},{"type":"string","maxLength":3}]},
	"tokenNumber":{"type":"integer","enum":[1,2]},
	"tokenShaped":{"type":"string","enum":["ghp_0123456789abcdefghij0123456789abcdef"]},
	"labels":{"type":"object","additionalProperties":{"type":"string","enum":["required"]}},
	"byName":{"type":"object","additionalProperties":{"type":"object","properties":{"tokenMode":{"type":"string","enum":["required"]}}}},
	"credentials":{"type":"object","properties":{"mode":{"type":"string","enum":["required"]}}}
}}}}`

func closedBody() resource.Value {
	required := coveredText("required")
	return coveredObject(map[string]resource.Value{"spec": coveredObject(map[string]resource.Value{
		"httpTokens":       coveredText("optional"),
		"tokenByRef":       required,
		"tokenByAllOf":     required,
		"users":            coveredList(coveredObject(map[string]resource.Value{"passwordPolicy": coveredText("Never")})),
		"tokenOutside":     coveredText("hunter2"),
		"tokenNarrowed":    coveredText("hunter2"),
		"tokenMarked":      required,
		"passwordFormat":   required,
		"tokenWrittenOnly": required,
		"tokenFree":        required,
		"tokenEither":      required,
		"tokenOneOf":       required,
		"tokenNumber":      {Kind: "int64", Int: "1"},
		"tokenShaped":      coveredText("ghp_0123456789abcdefghij0123456789abcdef"),
		"tokenUndeclared":  required,
		"labels":           coveredObject(map[string]resource.Value{"apiToken": required}),
		"byName":           coveredObject(map[string]resource.Value{"one": coveredObject(map[string]resource.Value{"tokenMode": required})}),
		"credentials":      coveredObject(map[string]resource.Value{"mode": required}),
	})})
}

// What a name alone would cover of closedBody, which its schema does not free.
func closedCovered() []string {
	return []string{
		"/spec/byName/one/tokenMode", "/spec/credentials/mode", "/spec/labels/apiToken", "/spec/passwordFormat", "/spec/tokenEither",
		"/spec/tokenFree", "/spec/tokenMarked", "/spec/tokenNarrowed", "/spec/tokenNumber", "/spec/tokenOneOf", "/spec/tokenOutside",
		"/spec/tokenShaped", "/spec/tokenUndeclared", "/spec/tokenWrittenOnly",
	}
}

func pointersOf(covered [][]string) []string {
	out := []string{}
	for _, steps := range covered {
		out = append(out, coveredPointer(steps))
	}
	return out
}

// A name of a secret says nothing of a text that is one of the closed list its schema gives its place: the page shows
// it. Before the schema is read nothing is told, and nothing of a list is shown.
func TestATextOfTheTypesClosedListIsNotCoveredForItsName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newPresentationFixture(t, map[string]string{"widgets": closedDocument}, presentedType("widgets", nil))
		route := resource.AccessRoute{Connection: "conn-1"}
		f.catalog(t)
		listed := func() []string {
			item := &queuedSourceViewEvent{
				projection: viewdata.Projection{Conceal: true, Fields: []string{"/spec/httpTokens", "/spec/tokenOutside"}},
				target:     resource.ReadTarget{Route: route, Type: "widgets"},
			}
			body := closedBody()
			return item.coversOf(f.ctrl, "p1").of(&body)
		}

		_, err := f.ctrl.ConcealedValues(testInvocationContext(), "p1", route, "widgets", closedBody())
		require.ErrorContains(t, err, "has not read the schema")
		require.ElementsMatch(t, []string{"/spec/httpTokens", "/spec/tokenOutside"}, listed())

		f.readSchema(t, "widgets")
		synctest.Wait()

		told, err := f.ctrl.ConcealedValues(testInvocationContext(), "p1", route, "widgets", closedBody())
		require.NoError(t, err)
		assert.ElementsMatch(t, closedCovered(), pointersOf(told.Covered))
		assert.Equal(t, []string{"/spec/tokenOutside"}, listed())

		// An apply covers by the same rule.
		_, schema, known := f.ctrl.sensitivePlaces("p1", "conn-1", "widgets")
		require.True(t, known)
		require.NotNil(t, schema)
		applied, err := coveredPlaces(testInvocationContext(), schema)(closedBody())
		require.NoError(t, err)
		assert.ElementsMatch(t, closedCovered(), pointersOf(applied))
	})
}

// A dry run tells a change of a text from one value of its closed list to another, and none that leaves the list.
func TestADryRunTellsAChangeWithinAClosedList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		descriptor := presentedType("widgets", nil)
		f := newPresentationFixture(t, map[string]string{"widgets": closedDocument}, descriptor)
		f.catalog(t)
		request := resource.ActionRequest{
			Route:     resource.AccessRoute{Connection: "conn-1"},
			Reference: resource.ResourceReference{Address: resource.ResourceAddress{Type: "widgets"}},
		}

		// As an action is admitted and pinned to its source before its preview.
		admitted, err := f.ctrl.admit(testInvocationContext(), "resource.Get", referenceTarget("p1", request.Route, request.Reference))
		require.NoError(t, err)
		_, _, ctx, cleanup, err := f.ctrl.operationGeneration(admitted, "p1", request.Route)
		require.NoError(t, err)
		defer cleanup()
		places, err := f.ctrl.previewPlaces(ctx, "p1", request, descriptor)
		require.NoError(t, err)
		require.False(t, places.Everything, "the schema was read")

		change := func(path, before, after string) sdkaction.Change {
			return sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: `"` + before + `"`, After: `"` + after + `"`}
		}
		withheld := withheldChanges(closedBody(), places, []sdkaction.Change{
			change("/spec/httpTokens", "optional", "required"),
			change("/spec/tokenFree", "required", "optional"),
		})
		assert.Equal(t, []bool{false, true}, withheld)
		assert.Equal(t, []bool{true}, withheldChanges(closedBody(), places, []sdkaction.Change{
			change("/spec/httpTokens", "optional", strings.Repeat("s3cr3t", 3)),
		}))
	})
}
