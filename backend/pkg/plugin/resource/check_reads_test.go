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

func readString(value string) resourcev2.Value {
	return resourcev2.Value{Kind: "string", String: value}
}

func members(values map[string]resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "map", Map: values}
}

func items(items ...resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "list", List: items}
}

// specBody is a body that the check of the tests fires on, with the members of spec that a case is about.
func specBody(with map[string]resourcev2.Value) map[string]resourcev2.Value {
	spec := map[string]resourcev2.Value{"mode": readString("broken")}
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
	return readString(inner)
}

func TestAFixIsNotBoundToASecretThatItsNameDoesNotStandBeside(t *testing.T) {
	canary := readString(readCanary)
	encoded := func(text string) resourcev2.Value { return readString(base64.StdEncoding.EncodeToString([]byte(text))) }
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
			fix: fixOf("self.body.spec.args[1]"), body: spec("args", items(readString("--password"), canary)),
		},
		"a pair written as a list": {
			fix:  fixOf("self.body.spec.env[0][1]"),
			body: spec("env", items(items(readString("DB_PASSWORD"), canary))),
		},
		"a parameter key": {
			fix: fixOf("self.body.spec.parameters[0].ParameterValue"),
			body: spec("parameters", items(members(map[string]resourcev2.Value{
				"ParameterKey": readString("DB_PASSWORD"), "ParameterValue": canary,
			}))),
		},
		"a name with a hidden character": {
			fix: fixOf("self.body.spec.env[0].value"),
			body: spec("env", items(members(map[string]resourcev2.Value{
				"name": readString("DB_PASS\u200bWORD"), "value": canary,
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
			body: spec("env", items(members(map[string]resourcev2.Value{"name": readString("DB_PASSWORD"), "value": canary}))),
		},
		"a secret that the body gains": {
			fix:  fixOf("self.body.spec.env[0].value"),
			body: spec("env", items(members(map[string]resourcev2.Value{"name": readString("REGION"), "value": readString("north")}))),
			then: spec("env", items(members(map[string]resourcev2.Value{"name": readString("DB_PASSWORD"), "value": canary}))),
		},
		"a metadata value beside the name of the object": {
			id: "auth-token-service", fix: fixOf("self.body.metadata.value"),
			body: map[string]resourcev2.Value{
				"spec":     specBody(nil)["spec"],
				"metadata": members(map[string]resourcev2.Value{"name": readString("auth-token-service"), "value": canary}),
			},
		},
		"a metadata name that is not the object's": {
			fix: fixOf("self.body.metadata.labels.team"),
			body: map[string]resourcev2.Value{
				"spec": specBody(nil)["spec"],
				"metadata": members(map[string]resourcev2.Value{
					"name": readString("DB_PASSWORD"), "labels": members(map[string]resourcev2.Value{"team": canary}),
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
				"name": readString("auth-token-service"), "labels": members(map[string]resourcev2.Value{"team": readString("web")}),
			}),
		},
	})

	assert.Empty(t, call.Reason)
	assert.JSONEq(t, `{"from":"web"}`, string(call.Params))
}

// A name beside a value at the top of a body is not the name of the object.
func TestANameAtTheTopOfABodyGuardsWhatLiesBesideIt(t *testing.T) {
	body := func() (resourcev2.Value, error) {
		return members(map[string]resourcev2.Value{"Name": readString("DB_PASSWORD"), "Value": readString(readCanary)}), nil
	}

	secret, _ := mayReadSecret(eval.ParamReads{Known: true, Body: [][]string{{"Value"}}}, nil, body, nil)

	assert.True(t, secret)
}

// A fact that the object does not have reads as nothing.
func TestAFactThatTheObjectDoesNotHaveIsNoSecret(t *testing.T) {
	secret, _ := mayReadSecret(eval.ParamReads{Known: true, Facts: []string{"labels"}}, nil, nil, nil)

	assert.False(t, secret)
}

// An object is a name with its value when it is small or a value of it is read. The fields of an ordinary object that
// lie beside the name of a secret store are no secret.
func TestAnOrdinaryFieldBesideTheNameOfASecretStoreIsOffered(t *testing.T) {
	word := readString
	workload := func(member, name string, with map[string]resourcev2.Value) map[string]resourcev2.Value {
		object := map[string]resourcev2.Value{member: word(name), "replicas": word("3"), "paused": word("no")}
		for name, value := range with {
			object[name] = value
		}
		return specBody(map[string]resourcev2.Value{"workload": members(object)})
	}
	for name, of := range map[string]readObject{
		"the replicas of a workload with a service account": {
			fix: fixOf("self.body.spec.workload.replicas"), body: workload("serviceAccountName", "vault-secrets", map[string]resourcev2.Value{"selector": word("web")}),
		},
		"the replicas of a workload with a service": {
			fix:  fixOf("self.body.spec.workload.replicas"),
			body: workload("serviceName", "credential-store", map[string]resourcev2.Value{"selector": word("web")}),
		},
		"the image of a container": {
			fix: fixOf("self.body.spec.containers[0].image"),
			body: specBody(map[string]resourcev2.Value{"containers": items(members(map[string]resourcev2.Value{
				"name": word("external-secrets"), "image": word("registry.example.test/operator:1"),
				"ports": items(), "resources": members(nil),
			}))}),
		},
		"an argument that names a file": {
			fix:  fixOf("self.body.spec.args[1]"),
			body: specBody(map[string]resourcev2.Value{"args": items(word("--password-file=/etc/x"), word("--verbose"))}),
		},
		"a path in a list": {
			fix:  fixOf("self.body.spec.mounts[1]"),
			body: specBody(map[string]resourcev2.Value{"mounts": items(word("/var/run/secrets"), word("/data"))}),
		},
		"a label beside the name label of the object": {
			id: "auth-token-service", fix: fixOf("self.body.metadata.labels.team"),
			body: map[string]resourcev2.Value{
				"spec": specBody(nil)["spec"],
				"metadata": members(map[string]resourcev2.Value{
					"name": word("auth-token-service"), "labels": members(map[string]resourcev2.Value{
						"app.kubernetes.io/name": word("auth-token-service"), "team": word("web"),
						"tier": word("back"), "env": word("test"),
					}),
				}),
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			call := boundOn(t, of)

			assert.Empty(t, call.Reason)
			assert.NotEmpty(t, call.Params)
		})
	}
}

// bodyReading says whether the path of a body may read a secret.
func bodyReading(body resourcev2.Value, paths ...[]string) bool {
	secret, _ := mayReadSecret(eval.ParamReads{Known: true, Body: paths}, nil,
		func() (resourcev2.Value, error) { return body, nil }, nil)
	return secret
}

func TestAValueOfALargeObjectStandsBesideItsName(t *testing.T) {
	for _, member := range []string{"value", "valueFrom", "data", "content", "default", "current", "text", "string", "literal", "secret", "stringData"} {
		body := members(map[string]resourcev2.Value{"entry": members(map[string]resourcev2.Value{
			"name": readString("DB_PASSWORD"), member: readString(readCanary), "a": readString("1"), "b": readString("2"),
		})})

		assert.True(t, bodyReading(body, []string{"entry", member}), member)
		assert.False(t, bodyReading(body, []string{"entry", "a"}), member)
		assert.True(t, bodyReading(body, []string{"entry"}), "%s read whole", member)
	}
}

// A member is called as a value is when it ends in such a word of its own: metadata is not data, nor securityContext
// text.
func TestAMemberThatOnlyEndsInTheLettersOfAValueWordIsNone(t *testing.T) {
	externalSecret := members(map[string]resourcev2.Value{
		"kind": readString("ExternalSecret"), "apiVersion": readString("v1"), "spec": members(nil),
		"metadata": members(map[string]resourcev2.Value{
			"name": readString("billing"), "annotations": members(map[string]resourcev2.Value{"team": readString("web")}),
		}),
	})
	container := members(map[string]resourcev2.Value{"container": members(map[string]resourcev2.Value{
		"name": readString("external-secrets"), "securityContext": members(map[string]resourcev2.Value{"runAsUser": readString("1")}),
		"image": readString("operator:1"), "ports": items(),
	})})

	assert.False(t, bodyReading(externalSecret, []string{"metadata", "name"}))
	assert.False(t, bodyReading(externalSecret, []string{"metadata", "annotations", "team"}))
	assert.False(t, bodyReading(container, []string{"container", "securityContext"}))
	for _, member := range []string{"stringData", "secret_value", "old-data"} {
		body := members(map[string]resourcev2.Value{"entry": members(map[string]resourcev2.Value{
			"name": readString("DB_PASSWORD"), member: readString(readCanary), "a": readString("1"), "b": readString("2"),
		})})
		assert.True(t, bodyReading(body, []string{"entry", member}), member)
	}
}

// The words that are read beside a value, and in a list, are of the bytes that are bounded.
func TestTheBytesBesideWhatIsReadAreBounded(t *testing.T) {
	long := readString(strings.Repeat("a b ", maxReadBytes/4+1))
	beside := members(map[string]resourcev2.Value{"entry": members(map[string]resourcev2.Value{"name": long, "at": readString("1")})})
	listed := members(map[string]resourcev2.Value{"entry": items(long, readString("1"))})

	assert.True(t, bodyReading(beside, []string{"entry", "at"}))
	assert.True(t, bodyReading(listed, []string{"entry", "*"}))
}

// A flag that holds its own value, and a path, name no secret that the next item holds.
func TestAFlagWithItsValueAndAPathNameNothingInAList(t *testing.T) {
	for _, item := range []string{"--token=abc", "/var/run/secrets"} {
		// The item itself is not read, so only the list's own rule decides.
		body := members(map[string]resourcev2.Value{"args": items(
			readString(item), members(map[string]resourcev2.Value{"at": readString("x")}),
		)})

		assert.False(t, bodyReading(body, []string{"args", "*", "at"}), item)
	}
}

// A key that the walk cannot name may be the value of the object.
func TestAComputedKeyMayReadTheValueOfALargeObject(t *testing.T) {
	for _, param := range []string{
		"self.body.spec.entry[self.body.spec.which]",
		"self.body.spec.entry.map(k, self.body.spec.entry[k])[0]",
	} {
		requireForbidden(t, boundWith(t, param, specBody(map[string]resourcev2.Value{
			"which": readString("value"),
			"entry": members(map[string]resourcev2.Value{
				"name": readString("DB_PASSWORD"), "value": readString(readCanary), "a": readString("1"), "b": readString("2"),
			}),
		}), nil))
	}
}

func TestAValueIsGuardedByAnyWordBesideItThatNamesASecret(t *testing.T) {
	entry := func(beside, name, member string) resourcev2.Value {
		return members(map[string]resourcev2.Value{"entry": members(map[string]resourcev2.Value{
			beside: readString(name), member: readString(readCanary), "a": readString("1"), "b": readString("2"),
		})})
	}
	for _, member := range []string{"values", "contents", "val", "payload", "body"} {
		assert.True(t, bodyReading(entry("name", "DB_PASSWORD", member), []string{"entry", member}), member)
	}
	for beside, name := range map[string]string{"header": "Authorization", "id": "DB_PASSWORD"} {
		assert.True(t, bodyReading(entry(beside, name, "value"), []string{"entry", "value"}), beside)
		assert.True(t, bodyReading(entry(beside, name, "value"), []string{"entry"}), "%s read whole", beside)
		small := members(map[string]resourcev2.Value{"entry": members(map[string]resourcev2.Value{
			beside: readString(name), "value": readString(readCanary),
		})})
		assert.True(t, bodyReading(small, []string{"entry", "value"}), "%s of a small object", beside)
		assert.False(t, bodyReading(entry(beside, name, "value"), []string{"entry", "a"}), "%s, another member", beside)
	}
}

// Every rule that withholds has a case that only it decides.
func TestEachRuleWithholdsOnItsOwn(t *testing.T) {
	read := func(value resourcev2.Value) bool {
		return bodyReading(members(map[string]resourcev2.Value{"at": value}), []string{"at"})
	}
	for name, value := range map[string]resourcev2.Value{
		"the mark of redaction":   readString("see " + devdiag.Placeholder),
		"the mark of the catalog": readString(resourcecatalog.Withheld),
		"a member ending in type": members(map[string]resourcev2.Value{"DbType": readString("password"), "of": readString("x")}),
		"a list read whole":       items(readString("--password"), readString("x")),
	} {
		assert.True(t, read(value), name)
	}
	secret, _ := mayReadSecret(eval.ParamReads{Known: true, Facts: []string{"password"}}, nil, nil, nil)
	assert.True(t, secret, "a secret fact name")
	secret, _ = mayReadSecret(eval.ParamReads{Known: true, Body: [][]string{{"at"}}}, nil,
		func() (resourcev2.Value, error) { return resourcev2.Value{}, errors.New("unread") }, nil)
	assert.True(t, secret, "a body that cannot be read")
}

func TestASubjectWithoutABodyHasNoFixThatReadsIt(t *testing.T) {
	var subject checks.Subject
	var offer checks.Judged
	offer.Calls = []eval.FixCall{{ID: "repair", Reads: eval.ParamReads{Known: true, Body: [][]string{{"spec"}}}}}

	calls := clearedCalls(t.Context(), subject, offer)

	assert.Equal(t, check.ReasonForbidden, calls[0].Reason)
}

// The bytes of the strings that are read are bounded, however many paths read them.
func TestTheBytesThatTheWalkReadsAreBounded(t *testing.T) {
	body := func(size int) resourcev2.Value {
		return members(map[string]resourcev2.Value{"a": readString(strings.Repeat(".", size))})
	}

	assert.False(t, bodyReading(body(maxReadBytes), []string{"a"}))
	assert.True(t, bodyReading(body(maxReadBytes+1), []string{"a"}))
	assert.True(t, bodyReading(body(maxReadBytes/2+1), []string{"a"}, []string{"a"}))
}

func TestAFixIsBoundOnlyWhenNothingItReadsMayBeASecret(t *testing.T) {
	canary := readString(readCanary)
	pair := func(name, value string) resourcev2.Value {
		return members(map[string]resourcev2.Value{name: readString("DB_PASSWORD"), value: canary})
	}
	for name, tc := range map[string]struct {
		param string
		body  map[string]resourcev2.Value
	}{
		"a name the walk cannot follow": {
			`self.body.spec[""] + "` + readCanary + `"`,
			specBody(map[string]resourcev2.Value{"": readString("")}),
		},
		"a secret name in the path": {
			"self.body.spec.password", specBody(map[string]resourcev2.Value{"password": canary}),
		},
		"a member name at a star": {
			"self.body.spec.data.map(k, k)[0]",
			specBody(map[string]resourcev2.Value{"data": members(map[string]resourcev2.Value{"api_token": readString("x")})}),
		},
		"a member at a computed key": {
			"self.body.spec.data[self.body.spec.which]",
			specBody(map[string]resourcev2.Value{
				"which": readString("password"), "data": members(map[string]resourcev2.Value{"password": canary}),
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
			specBody(map[string]resourcev2.Value{"url": readString("https://user:" + readCanary + "@example.test/")}),
		},
		"a secret in a document inside a string": {
			"self.body.spec.applied",
			specBody(map[string]resourcev2.Value{"applied": readString(`{"password":"` + readCanary + `"}`)}),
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
		"password": readString(readCanary), "replicas": readString("3"),
		"env": items(members(map[string]resourcev2.Value{"name": readString("REGION"), "value": readString("north")})),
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
			values[i] = readString(strconv.Itoa(i))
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
		return members(specBody(map[string]resourcev2.Value{"replicas": readString("3")})), nil
	}

	secret, looked := mayReadSecret(eval.ParamReads{Known: true, Body: [][]string{{"spec", "replicas"}}}, nil, body, nil)

	assert.False(t, secret)
	assert.Equal(t, 3, looked)
}

// A param is not bound from a value that a page of the object covers.
func TestAParamReadsNothingThatAPageCovers(t *testing.T) {
	var root any
	require.NoError(t, json.Unmarshal([]byte(`{"spec":{"note":"web","client_key":"c4n4ry","env":[{"name":"DB_PASSWORD","value":"c4n4ry"}],
		"option":{"name":"DB_PASSWORD","value":"c4n4ry"},"replicas":3}}`), &root))
	object, err := resourcev2.ValueFromNative(root)
	require.NoError(t, err)
	body := func() (resourcev2.Value, error) { return object, nil }

	for name, tc := range map[string]struct {
		path   []string
		secret bool
	}{
		"a member that a page covers by its name": {[]string{"spec", "client_key"}, true},
		"the value of a pair":                     {[]string{"spec", "option", "value"}, true},
		"of every item of a list":                 {[]string{"spec", "env", eval.EveryElement, "value"}, true},
		"above what is covered":                   {[]string{"spec"}, true},
		"an ordinary text":                        {[]string{"spec", "note"}, false},
		"a number":                                {[]string{"spec", "replicas"}, false},
	} {
		secret, _ := mayReadSecret(eval.ParamReads{Known: true, Body: [][]string{tc.path}}, nil, body, nil)

		assert.Equal(t, tc.secret, secret, name)
	}
}
