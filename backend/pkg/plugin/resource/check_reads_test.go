package resource

import (
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	var call eval.FixCall
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, readsSchema)
		broken := bodyCheck("broken", judgedMode, nil)
		broken.Bind = binds
		broken.Fixes = []check.Fix{{
			ID: "repair", Action: &check.ActionRef{Plugin: "p1", ID: "repair"}, Params: map[string]string{"from": param},
		}}
		// A fix whose reads cannot be told loads, with advice to its author.
		for _, issue := range rig.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{broken}}}) {
			require.True(t, issue.AuthorOnly, issue.Error())
		}
		rig.start(t, "p1", checkRigConnection)
		rig.listBody(t, body)
		found := rig.found("broken")
		require.NotNil(t, found, "the check fires")
		judged := rig.judgeFinding(t, found.ID)
		require.Len(t, judged.Fixes, 1)
		call = judged.Fixes[0]
	})
	return call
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
		got, _ := mayReadSecret(eval.ParamReads{Known: true, Bindings: []string{name}}, nil, bindings)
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
	secret, looked := mayReadSecret(reads, wide(maxReadNodes-2), nil)
	assert.False(t, secret)
	assert.Equal(t, maxReadNodes, looked)

	secret, _ = mayReadSecret(reads, wide(maxReadNodes-1), nil)
	assert.True(t, secret)
}

// An ordinary fix costs a look at each value on its path.
func TestAnOrdinaryFixCostsTheValuesOnItsPath(t *testing.T) {
	body := func() (resourcev2.Value, error) {
		return members(specBody(map[string]resourcev2.Value{"replicas": bodyText("3")})), nil
	}

	secret, looked := mayReadSecret(eval.ParamReads{Known: true, Body: [][]string{{"spec", "replicas"}}}, body, nil)

	assert.False(t, secret)
	assert.Equal(t, 3, looked)
}
