package resource

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/internal/devdiag"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const readCanary = "c4n4ry-value"

// readsSchema declares nothing sensitive: what is withheld here is withheld for what it is, not for what a plugin
// declared.
const readsSchema = `{"type":"object","properties":{"spec":{"type":"object","additionalProperties":true},"metadata":{"type":"object","additionalProperties":true}}}`

func bodyText(value string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: value} }

func members(values map[string]resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "map", Map: values}
}

func items(items ...resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "list", List: items}
}

// specBody is a body that the check of the tests fires on, with the members of spec that a case is about.
func specBody(with map[string]resourcev2.Value) map[string]resourcev2.Value {
	spec := map[string]resourcev2.Value{"mode": bodyText("broken")}
	for name, value := range with {
		spec[name] = value
	}
	return map[string]resourcev2.Value{"spec": members(spec)}
}

// boundWith is the fix that the host binds for a subject with the body, of a check whose one param is the expression.
func boundWith(t *testing.T, param string, body map[string]resourcev2.Value, binds map[string]check.Binding) eval.FixCall {
	t.Helper()
	return boundOn(t, readObject{body: body, binds: binds, fix: fixOf(param)})
}

func fixOf(param string) check.Fix {
	return check.Fix{ID: "repair", Action: &check.ActionRef{Plugin: "p1", ID: "repair"}, Params: map[string]string{"from": param}}
}

// readObject is one object, the fix of the check that fires on it, and what it is read as afterwards.
type readObject struct {
	id     string
	labels map[string]string
	body   map[string]resourcev2.Value
	// then is the body that the object has when it is judged a second time.
	then  map[string]resourcev2.Value
	binds map[string]check.Binding
	fix   check.Fix
}

// boundOn is the fix that the host binds at the last judgement of the object.
func boundOn(t *testing.T, of readObject) eval.FixCall {
	t.Helper()
	if of.id == "" {
		of.id = "one"
	}
	var call eval.FixCall
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, readsSchema)
		broken := bodyCheck("broken", judgedMode, nil)
		broken.Bind = of.binds
		broken.Fixes = []check.Fix{of.fix}
		// A fix whose reads cannot be told loads, with advice to its author.
		for _, issue := range rig.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{broken}}}) {
			require.True(t, issue.AuthorOnly, issue.Error())
		}
		rig.start(t, "p1", checkRigConnection)
		open := rig.open(t, "pods")
		ingestSnapshot(open, resourcev2.EnumerationExhausted, ingestObservation(open, of.id, "uid-1", of.body, of.labels))
		rig.judge()
		found := rig.found("broken")
		require.NotNil(t, found, "the check fires")
		judged := rig.judgeFinding(t, found.ID)
		require.Len(t, judged.Fixes, 1)
		if of.then != nil {
			require.Empty(t, judged.Fixes[0].Reason, "it is bound before the object changes")
			ingestChanged(open, ingestObservation(open, of.id, "uid-1", of.then, of.labels))
			rig.judge()
			judged = rig.judgeFinding(t, found.ID)
			require.Len(t, judged.Fixes, 1)
		}
		call = judged.Fixes[0]
	})
	return call
}

func requireForbidden(t *testing.T, call eval.FixCall) {
	t.Helper()
	assert.Equal(t, check.ReasonForbidden, call.Reason)
	assert.Empty(t, call.Params)
	assert.Empty(t, call.Rollback)
}

// document is a string that holds the document, with depth documents of strings around it.
func document(inner string, depth int) resourcev2.Value {
	for range depth {
		//nolint:errchkjson // A string always encodes.
		text, _ := json.Marshal(map[string]string{"applied": inner})
		inner = string(text)
	}
	return bodyText(inner)
}

func TestAFixIsNotBoundToASecretThatItsNameDoesNotStandBeside(t *testing.T) {
	canary := bodyText(readCanary)
	encoded := func(text string) resourcev2.Value { return bodyText(base64.StdEncoding.EncodeToString([]byte(text))) }
	spec := func(name string, value resourcev2.Value) map[string]resourcev2.Value {
		return specBody(map[string]resourcev2.Value{name: value})
	}
	for name, of := range map[string]readObject{
		"a fact under a secret key": {
			fix: fixOf(`self.facts.labels["db_password"]`), labels: map[string]string{"db_password": readCanary},
			body: specBody(nil),
		},
		"a fact that holds a document": {
			fix: fixOf(`self.facts.labels["note"]`), labels: map[string]string{"note": `{"password":"` + readCanary + `"}`},
			body: specBody(nil),
		},
		"a named value in a document": {
			fix:  fixOf("self.body.spec.applied"),
			body: spec("applied", document(`{"env":[{"name":"DB_PASSWORD","value":"`+readCanary+`"}]}`, 0)),
		},
		"a number in a document": {
			fix:  fixOf(`self.body.spec.applied + "` + readCanary + `"`),
			body: spec("applied", document(`{"password":1234}`, 0)),
		},
		"a document that cannot be decoded": {
			fix:  fixOf("self.body.spec.applied"),
			body: spec("applied", document(`{"note":"`+readCanary+`",}`, 0)),
		},
		"a document three deep": {
			fix: fixOf("self.body.spec.applied"), body: spec("applied", document(`{"note":"`+readCanary+`"}`, 2)),
		},
		"the value after a secret flag": {
			fix: fixOf("self.body.spec.args[1]"), body: spec("args", items(bodyText("--password"), canary)),
		},
		"a pair written as a list": {
			fix:  fixOf("self.body.spec.env[0][1]"),
			body: spec("env", items(items(bodyText("DB_PASSWORD"), canary))),
		},
		"a parameter key": {
			fix: fixOf("self.body.spec.parameters[0].ParameterValue"),
			body: spec("parameters", items(members(map[string]resourcev2.Value{
				"ParameterKey": bodyText("DB_PASSWORD"), "ParameterValue": canary,
			}))),
		},
		"a name with a hidden character": {
			fix: fixOf("self.body.spec.env[0].value"),
			body: spec("env", items(members(map[string]resourcev2.Value{
				"name": bodyText("DB_PASS\u200bWORD"), "value": canary,
			}))),
		},
		"a document in base64": {
			fix: fixOf("self.body.spec.blob"), body: spec("blob", encoded(`{"password":"`+readCanary+`"}`)),
		},
		"a credential in base64": {
			fix:  fixOf("self.body.spec.blob"),
			body: spec("blob", encoded("https://user:"+readCanary+"@example.test/")),
		},
		"a secret that only the rollback reads": {
			fix: check.Fix{
				ID: "repair", Action: &check.ActionRef{Plugin: "p1", ID: "repair"},
				Params: map[string]string{"from": "self.body.spec.mode"},
				Rollback: &check.Rollback{
					Action: &check.ActionRef{Plugin: "p1", ID: "repair"}, Params: map[string]string{"from": "self.body.spec.env[0].value"},
				},
			},
			body: spec("env", items(members(map[string]resourcev2.Value{"name": bodyText("DB_PASSWORD"), "value": canary}))),
		},
		"a secret that the body gains": {
			fix:  fixOf("self.body.spec.env[0].value"),
			body: spec("env", items(members(map[string]resourcev2.Value{"name": bodyText("REGION"), "value": bodyText("north")}))),
			then: spec("env", items(members(map[string]resourcev2.Value{"name": bodyText("DB_PASSWORD"), "value": canary}))),
		},
		"a metadata value beside the name of the object": {
			id: "auth-token-service", fix: fixOf("self.body.metadata.value"),
			body: map[string]resourcev2.Value{
				"spec":     specBody(nil)["spec"],
				"metadata": members(map[string]resourcev2.Value{"name": bodyText("auth-token-service"), "value": canary}),
			},
		},
		"a metadata name that is not the object's": {
			fix: fixOf("self.body.metadata.labels.team"),
			body: map[string]resourcev2.Value{
				"spec": specBody(nil)["spec"],
				"metadata": members(map[string]resourcev2.Value{
					"name": bodyText("DB_PASSWORD"), "labels": members(map[string]resourcev2.Value{"team": canary}),
				}),
			},
		},
	} {
		t.Run(name, func(t *testing.T) { requireForbidden(t, boundOn(t, of)) })
	}
}

// The name of an object says what the object is, and not that its metadata is a secret.
func TestAnObjectNamedLikeASecretKeepsTheFixOfItsMetadata(t *testing.T) {
	call := boundOn(t, readObject{
		id: "auth-token-service", fix: fixOf("self.body.metadata.labels.team"),
		body: map[string]resourcev2.Value{
			"spec": specBody(nil)["spec"],
			"metadata": members(map[string]resourcev2.Value{
				"name": bodyText("auth-token-service"), "labels": members(map[string]resourcev2.Value{"team": bodyText("web")}),
			}),
		},
	})

	assert.Empty(t, call.Reason)
	assert.JSONEq(t, `{"from":"web"}`, string(call.Params))
}

// A name beside a value at the top of a body is not the name of the object.
func TestANameAtTheTopOfABodyGuardsWhatLiesBesideIt(t *testing.T) {
	body := func() (resourcev2.Value, error) {
		return members(map[string]resourcev2.Value{"Name": bodyText("DB_PASSWORD"), "Value": bodyText(readCanary)}), nil
	}

	secret, _ := mayReadSecret(eval.ParamReads{Known: true, Body: [][]string{{"Value"}}}, nil, body, nil)

	assert.True(t, secret)
}

// A fact that the object does not have reads as nothing.
func TestAFactThatTheObjectDoesNotHaveIsNoSecret(t *testing.T) {
	secret, _ := mayReadSecret(eval.ParamReads{Known: true, Facts: []string{"labels"}}, nil, nil, nil)

	assert.False(t, secret)
}

func TestAFixIsBoundOnlyWhenNothingItReadsMayBeASecret(t *testing.T) {
	canary := bodyText(readCanary)
	pair := func(name, value string) resourcev2.Value {
		return members(map[string]resourcev2.Value{name: bodyText("DB_PASSWORD"), value: canary})
	}
	for name, tc := range map[string]struct {
		param string
		body  map[string]resourcev2.Value
	}{
		"a name the walk cannot follow": {
			`self.body.spec[""] + "` + readCanary + `"`,
			specBody(map[string]resourcev2.Value{"": bodyText("")}),
		},
		"a secret name in the path": {
			"self.body.spec.password", specBody(map[string]resourcev2.Value{"password": canary}),
		},
		"a member name at a star": {
			"self.body.spec.data.map(k, k)[0]",
			specBody(map[string]resourcev2.Value{"data": members(map[string]resourcev2.Value{"api_token": bodyText("x")})}),
		},
		"a member at a computed key": {
			"self.body.spec.data[self.body.spec.which]",
			specBody(map[string]resourcev2.Value{
				"which": bodyText("password"), "data": members(map[string]resourcev2.Value{"password": canary}),
			}),
		},
		"a secret name under what is read": {
			"string(size(self.body.spec.login)) + self.body.spec.other",
			specBody(map[string]resourcev2.Value{
				"login": members(map[string]resourcev2.Value{"password": {Kind: "int64", Int: "1234"}}), "other": canary,
			}),
		},
		"a value redaction would change": {
			"self.body.spec.url",
			specBody(map[string]resourcev2.Value{"url": bodyText("https://user:" + readCanary + "@example.test/")}),
		},
		"a secret in a document inside a string": {
			"self.body.spec.applied",
			specBody(map[string]resourcev2.Value{"applied": bodyText(`{"password":"` + readCanary + `"}`)}),
		},
		"a value beside its name": {
			"self.body.spec.env.map(e, e.value)[0]",
			specBody(map[string]resourcev2.Value{"env": items(pair("name", "value"))}),
		},
		"a tag with capitals": {
			"self.body.spec.tags.map(e, e.Value)[0]",
			specBody(map[string]resourcev2.Value{"tags": items(pair("Key", "Value"))}),
		},
		"a type beside the value": {
			"self.body.spec.data.token_value",
			specBody(map[string]resourcev2.Value{"data": pair("type", "token_value")}),
		},
		"the element itself": {
			"self.body.spec.env[0]",
			specBody(map[string]resourcev2.Value{"env": items(pair("name", "value"))}),
		},
		"a kept element": {
			`self.body.spec.env.filter(e, e.value != "")[0].value`,
			specBody(map[string]resourcev2.Value{"env": items(pair("name", "value"))}),
		},
	} {
		t.Run(name, func(t *testing.T) {
			call := boundWith(t, tc.param, tc.body, nil)

			assert.Equal(t, check.ReasonForbidden, call.Reason)
			assert.Empty(t, call.Params)
			assert.Empty(t, call.Rollback)
		})
	}
}

// What is read of an ordinary object is bound, a secret elsewhere in it included.
func TestAFixThatReadsNothingSecretIsBound(t *testing.T) {
	body := specBody(map[string]resourcev2.Value{
		"password": bodyText(readCanary), "replicas": bodyText("3"),
		"env": items(members(map[string]resourcev2.Value{"name": bodyText("REGION"), "value": bodyText("north")})),
	})
	for _, param := range []string{"self.body.spec.replicas", "self.body.spec.env.map(e, e.value)[0]", "self.body.spec.mode"} {
		call := boundWith(t, param, body, nil)

		assert.Empty(t, call.Reason, param)
		assert.NotContains(t, string(call.Params), readCanary, param)
		assert.NotEmpty(t, call.Params, param)
	}
}

func TestOnlyAMetricBindingClearsAFix(t *testing.T) {
	bindings := map[string]check.Binding{
		"load":  {Metric: &check.Metric{}},
		"owner": {Related: &check.Related{}},
	}
	for name, secret := range map[string]bool{"load": false, "owner": true, "unknown": true} {
		got, _ := mayReadSecret(eval.ParamReads{Known: true, Bindings: []string{name}}, nil, nil, bindings)
		assert.Equal(t, secret, got, name)
	}
}

// The walk looks at so many values and no more.
func TestTheWalkOfTheReadsIsBounded(t *testing.T) {
	wide := func(count int) func() (resourcev2.Value, error) {
		values := make([]resourcev2.Value, count)
		for i := range values {
			values[i] = bodyText(strconv.Itoa(i))
		}
		return func() (resourcev2.Value, error) {
			return members(map[string]resourcev2.Value{"list": items(values...)}), nil
		}
	}
	reads := eval.ParamReads{Known: true, Body: [][]string{{"list"}}}

	// The body, the list and its items.
	secret, looked := mayReadSecret(reads, nil, wide(maxReadNodes-2), nil)
	assert.False(t, secret)
	assert.Equal(t, maxReadNodes, looked)

	secret, _ = mayReadSecret(reads, nil, wide(maxReadNodes-1), nil)
	assert.True(t, secret)
}

// An ordinary fix costs a look at each value on its path.
func TestAnOrdinaryFixCostsTheValuesOnItsPath(t *testing.T) {
	body := func() (resourcev2.Value, error) {
		return members(specBody(map[string]resourcev2.Value{"replicas": bodyText("3")})), nil
	}

	secret, looked := mayReadSecret(eval.ParamReads{Known: true, Body: [][]string{{"spec", "replicas"}}}, nil, body, nil)

	assert.False(t, secret)
	assert.Equal(t, 3, looked)
}
