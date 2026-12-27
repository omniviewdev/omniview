package resource

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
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
	"credentials":{"type":"object","properties":{"mode":{"type":"string","enum":["required"]}}},
	"privateKey":{"type":"object","properties":{
		"algorithm":{"type":"string","enum":["required"]},
		"outside":{"type":"string","enum":["required"]},
		"plain":{"type":"string"},
		"marked":{"type":"string","x-sensitive":true,"enum":["required"]},
		"env":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"},"value":{"type":"string","enum":["required"]}}}},
		"args":{"type":"array","items":{"type":"string","enum":["--password","required"]}},
		"manifest":{"type":"object","properties":{"data":{"type":"object","properties":{"mode":{"type":"string","enum":["required"]}}}}},
		"labels":{"type":"object","additionalProperties":{"type":"string","enum":["required"]}},
		"secretRef":{"type":"object","properties":{"kind":{"type":"string","enum":["required"]}}}
	}},
	"tokenStore":{"type":"object","x-sensitive":true,"properties":{"mode":{"type":"string","enum":["required"]}}},
	"tokenKinds":{"type":"array","items":{"type":"string","enum":["required"]}}
}},"data":{"type":"object","properties":{"tokenMode":{"type":"string","enum":["required"]}}}}}`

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
		"privateKey": coveredObject(map[string]resource.Value{
			"algorithm": required,
			"outside":   coveredText("hunter2"),
			"plain":     required,
			"marked":    required,
			"env":       coveredList(coveredObject(map[string]resource.Value{"name": coveredText("API_PASSWORD"), "value": required})),
			"args":      coveredList(coveredText("--password"), required),
			"manifest":  coveredObject(map[string]resource.Value{"data": coveredObject(map[string]resource.Value{"mode": required})}),
			"labels":    coveredObject(map[string]resource.Value{"one": required}),
			"secretRef": coveredObject(map[string]resource.Value{"kind": required}),
		}),
		"tokenStore": coveredObject(map[string]resource.Value{"mode": required}),
		"tokenKinds": coveredList(required, coveredText("hunter2")),
	}), "data": coveredObject(map[string]resource.Value{"tokenMode": required})})
}

// What a name alone would cover of closedBody, which its schema does not free.
func closedCovered() []string {
	return []string{
		"/data/tokenMode", "/spec/byName/one/tokenMode", "/spec/labels/apiToken", "/spec/passwordFormat", "/spec/tokenEither",
		"/spec/tokenFree", "/spec/tokenMarked", "/spec/tokenNarrowed", "/spec/tokenNumber", "/spec/tokenOneOf", "/spec/tokenOutside",
		"/spec/tokenShaped", "/spec/tokenUndeclared", "/spec/tokenWrittenOnly",
		// Beneath a member that is covered for its name, a closed list shows its texts and nothing else: not one the schema
		// marks, the value of a pair that names a secret, the argument after a flag, a payload, a map's or a reference's.
		"/spec/privateKey/args/1", "/spec/privateKey/env/0/name", "/spec/privateKey/env/0/value", "/spec/privateKey/labels/one",
		"/spec/privateKey/manifest/data/mode", "/spec/privateKey/marked", "/spec/privateKey/outside", "/spec/privateKey/plain",
		"/spec/privateKey/secretRef/kind", "/spec/tokenKinds/1", "/spec/tokenStore/mode",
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

// selectorDocument declares objects under names of secrets that may or may not be selectors of one.
const selectorDocument = `{"type":"object","$defs":{"selector":{"type":"object","properties":{"name":{"type":"string"},"key":{"type":"string"},"optional":{"type":"boolean"}}}},"properties":{"spec":{"type":"object","properties":{
	"secretStoreRef":{"type":"object","properties":{"name":{"type":"string"},"kind":{"type":"string"},"namespace":{"type":"string"}}},
	"bearerTokenSecret":{"$ref":"#/$defs/selector"},
	"authorization":{"type":"object","properties":{"type":{"type":"string"},"credentials":{"$ref":"#/$defs/selector"}}},
	"passwordAccount":{"type":"object","properties":{"name":{"type":"string"},"key":{"type":"string"}}},
	"tokenShapes":{"$ref":"#/$defs/selector"},
	"tokenMore":{"type":"object","properties":{"name":{"type":"string"},"key":{"type":"string"},"optional":{"type":"boolean"},"value":{"type":"string"}}},
	"tokenNameless":{"type":"object","properties":{"key":{"type":"string"},"optional":{"type":"boolean"}}},
	"tokenAnyKeys":{"type":"object","properties":{"name":{"type":"string"}},"additionalProperties":true},
	"tokenMapKeys":{"type":"object","properties":{"name":{"type":"string"}},"additionalProperties":{"type":"string"}},
	"tokenPreserved":{"type":"object","properties":{"name":{"type":"string"}},"x-kubernetes-preserve-unknown-fields":true},
	"tokenBranch":{"type":"object","properties":{"name":{"type":"string"}},"anyOf":[{"properties":{"literal":{"type":"string"}}},{"required":["name"]}]},
	"tokenMarkedMember":{"type":"object","properties":{"name":{"type":"string"},"key":{"type":"string","x-sensitive":true},"optional":{"type":"boolean"}}},
	"tokenMarkedByRef":{"type":"object","properties":{"name":{"type":"string"},"key":{"allOf":[{"type":"string","format":"password"}]}}},
	"tokenMarked":{"type":"object","writeOnly":true,"properties":{"name":{"type":"string"}}},
	"secretKey":{"type":"string"},
	"secrets":{"type":"array","items":{"type":"string"}},
	"credentialName":{"type":"string"},
	"tls":{"type":"object","properties":{"credentialName":{"type":"string"}}}
}}}}`

// A schema that declares an object under a secret's name to hold the names of a secret and no more shows those names;
// what it holds of an entry is shown only as the selector of a secret declares it, with "optional".
func TestTheNamesOfASelectorOfASecretAreShown(t *testing.T) {
	word := coveredText
	named := func(name string) resource.Value {
		return coveredObject(map[string]resource.Value{"name": word(name), "key": word("token"), "optional": {Kind: "bool", Bool: true}})
	}
	only := coveredObject(map[string]resource.Value{"name": word("db")})
	body := coveredObject(map[string]resource.Value{"spec": coveredObject(map[string]resource.Value{
		"secretStoreRef":    coveredObject(map[string]resource.Value{"name": word("vault"), "kind": word("ClusterSecretStore"), "namespace": word("ops")}),
		"bearerTokenSecret": coveredObject(map[string]resource.Value{"name": word("prom"), "key": word("token"), "extra": word("hunter2")}),
		"authorization":     coveredObject(map[string]resource.Value{"type": word("Bearer"), "credentials": named("remote-write")}),
		"passwordAccount":   coveredObject(map[string]resource.Value{"name": word("admin"), "key": word("hunter2")}),
		"tokenShapes": coveredObject(map[string]resource.Value{
			"name": word("Not A Name"), "key": word("two words"),
		}),
		"tokenMore":         named("db"),
		"tokenNameless":     coveredObject(map[string]resource.Value{"key": word("token")}),
		"tokenAnyKeys":      only,
		"tokenMapKeys":      only,
		"tokenPreserved":    only,
		"tokenBranch":       only,
		"tokenMarkedMember": named("db"),
		"tokenMarkedByRef":  named("db"),
		"tokenMarked":       only,
		"tokenUndeclared":   only,
		"secretKey":         word("hunter2"),
		"secrets":           coveredList(word("am-config")),
		"credentialName":    word("web-cert"),
		"tls":               coveredObject(map[string]resource.Value{"credentialName": word("Not A Name")}),
	})})
	synctest.Test(t, func(t *testing.T) {
		f := newPresentationFixture(t, map[string]string{"widgets": selectorDocument}, presentedType("widgets", nil))
		f.catalog(t)
		f.readSchema(t, "widgets")
		synctest.Wait()

		told, err := f.ctrl.ConcealedValues(testInvocationContext(), "p1", resource.AccessRoute{Connection: "conn-1"}, "widgets", body)
		require.NoError(t, err)

		assert.ElementsMatch(t, []string{
			"/spec/authorization/type", "/spec/bearerTokenSecret/extra", "/spec/passwordAccount/key",
			"/spec/secretKey", "/spec/secrets/0", "/spec/tls/credentialName", "/spec/tokenAnyKeys/name", "/spec/tokenBranch/name",
			"/spec/tokenMapKeys/name", "/spec/tokenMarked/name", "/spec/tokenMarkedByRef/key", "/spec/tokenMarkedByRef/name",
			"/spec/tokenMarkedMember/key", "/spec/tokenMarkedMember/name", "/spec/tokenMore/key", "/spec/tokenMore/name",
			"/spec/tokenNameless/key", "/spec/tokenPreserved/name", "/spec/tokenShapes/key", "/spec/tokenShapes/name",
			"/spec/tokenUndeclared/name",
		}, pointersOf(told.Covered))
	})
}

// secretNameDocument declares a secretName in objects under names of secrets, with and without what else may stand there.
const secretNameDocument = `{"type":"object","properties":{"spec":{"type":"object","properties":{
	"volumes":{"type":"array","items":{"type":"object","properties":{"secret":{"type":"object","properties":{
		"secretName":{"type":"string"},"defaultMode":{"type":"integer"},"optional":{"type":"boolean"},
		"items":{"type":"array","items":{"type":"object","properties":{"key":{"type":"string"},"path":{"type":"string"}}}}}}}}},
	"tokenRef":{"type":"object","properties":{"secretName":{"type":"string"},"key":{"type":"string"}}},
	"tokenEntry":{"type":"object","properties":{"secretName":{"type":"string"},"key":{"type":"string"},"namespace":{"type":"string"},"optional":{"type":"boolean"}}},
	"tokenBeside":{"type":"object","properties":{"secretName":{"type":"string"},"key":{"type":"string"},"url":{"type":"string"}}},
	"tokenShapes":{"type":"object","properties":{"secretName":{"type":"string"},"key":{"type":"string"}}},
	"tokenOther":{"type":"object","properties":{"tlsSecretName":{"type":"string"},"key":{"type":"string"}}},
	"tokenAnyKeys":{"type":"object","properties":{"secretName":{"type":"string"}},"additionalProperties":true},
	"tokenMarkedBeside":{"type":"object","properties":{"secretName":{"type":"string"},"pin":{"type":"string","x-sensitive":true}}},
	"tokenMarkedName":{"type":"object","properties":{"secretName":{"type":"string","writeOnly":true}}},
	"tokenMarked":{"type":"object","x-sensitive":true,"properties":{"secretName":{"type":"string"}}}
}}}}`

// Under a member that is covered for its name, a secretName that the schema declares there is shown, and the key of the
// entry beside it where the object declares no more than says where that entry is. Without a schema neither is.
func TestASecretNameUnderACoveredNameIsShown(t *testing.T) {
	word := coveredText
	ofSecret := func(name, key string) resource.Value {
		return coveredObject(map[string]resource.Value{"secretName": word(name), "key": word(key)})
	}
	named := coveredObject(map[string]resource.Value{"secretName": word("db")})
	body := coveredObject(map[string]resource.Value{"spec": coveredObject(map[string]resource.Value{
		"volumes": coveredList(coveredObject(map[string]resource.Value{"secret": coveredObject(map[string]resource.Value{
			"secretName": word("web-tls"), "defaultMode": {Kind: "int64", Int: "420"},
			"items": coveredList(coveredObject(map[string]resource.Value{"key": word("tls.crt"), "path": word("tls.crt")})),
		})})),
		"tokenRef":          ofSecret("github", "token"),
		"tokenEntry":        coveredObject(map[string]resource.Value{"secretName": word("github"), "key": word("token"), "namespace": word("ops")}),
		"tokenBeside":       coveredObject(map[string]resource.Value{"secretName": word("github"), "key": word("token"), "url": word("example.test")}),
		"tokenShapes":       ofSecret("Not A Name", "two words"),
		"tokenOther":        coveredObject(map[string]resource.Value{"tlsSecretName": word("web"), "key": word("token")}),
		"tokenAnyKeys":      named,
		"tokenMarkedBeside": named,
		"tokenMarkedName":   named,
		"tokenMarked":       named,
		"tokenUndeclared":   named,
	})})
	synctest.Test(t, func(t *testing.T) {
		f := newPresentationFixture(t, map[string]string{"widgets": secretNameDocument}, presentedType("widgets", nil))
		f.catalog(t)
		f.readSchema(t, "widgets")
		synctest.Wait()

		told, err := f.ctrl.ConcealedValues(testInvocationContext(), "p1", resource.AccessRoute{Connection: "conn-1"}, "widgets", body)
		require.NoError(t, err)

		assert.ElementsMatch(t, []string{
			"/spec/tokenAnyKeys/secretName", "/spec/tokenBeside/key", "/spec/tokenBeside/url", "/spec/tokenEntry/namespace",
			"/spec/tokenMarked/secretName", "/spec/tokenMarkedBeside/secretName", "/spec/tokenMarkedName/secretName",
			"/spec/tokenOther/key", "/spec/tokenOther/tlsSecretName", "/spec/tokenShapes/key", "/spec/tokenShapes/secretName",
			"/spec/tokenUndeclared/secretName", "/spec/volumes/0/secret/defaultMode", "/spec/volumes/0/secret/items/0/key",
			"/spec/volumes/0/secret/items/0/path",
		}, pointersOf(told.Covered))
		assert.Contains(t, concealedOf(body, resourcecatalog.WriteOnly{Everything: false, Paths: nil, Closed: nil}), "spec/tokenRef/secretName")
	})
}

// A schema that attaches members where the host does not read them declares no object's members in full.
func TestAConditionalSchemaDeclaresNoSelector(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		document := `{"type":"object","properties":{"spec":{"type":"object","properties":{"tokenRef":{"type":"object","properties":{"name":{"type":"string"}},
			"if":{"required":["name"]},"then":{"properties":{"literal":{"type":"string"}}}}}}}}`
		f := newPresentationFixture(t, map[string]string{"widgets": document}, presentedType("widgets", nil))
		f.catalog(t)
		f.readSchema(t, "widgets")
		synctest.Wait()
		_, schema, known := f.ctrl.sensitivePlaces("p1", "conn-1", "widgets")
		require.True(t, known)
		require.NotNil(t, schema)

		// An apply covers by the places of the whole document, which the condition need not close.
		covered, err := coveredPlaces(testInvocationContext(), schema)(coveredObject(map[string]resource.Value{
			"spec": coveredObject(map[string]resource.Value{"tokenRef": coveredObject(map[string]resource.Value{"name": coveredText("db")})}),
		}))
		require.NoError(t, err)

		assert.Equal(t, []string{"/spec/tokenRef/name"}, pointersOf(covered))
	})
}
