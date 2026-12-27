package resource

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// plainRefusal begins what is said of a refusal that names fields of the edit, and unnamedRefusal is all that is said of one that names none.
const (
	plainRefusal   = "The change is not valid."
	unnamedRefusal = "The server refused this change."
)

// A refused patch names, by the host's own paths, the fields it sent that the plugin's map holds, each with a reason of the host's closed list. Nothing
// of the plugin's text, keys or values, is shown.
func TestApplyRefusalNamesTheHostsOwnFieldsAndReasons(t *testing.T) {
	const marker = "plugin-authored"
	hostile := "<img src=x>" + marker + applySecret + strings.Repeat("long ", 30)
	over := map[string]string{"/replicas": "required"}
	for i := range resourcev2.MaxConflictFields {
		over[fmt.Sprintf("/%s%d", marker, i)] = "required"
	}
	for name, tc := range map[string]struct {
		fields map[string]string
		detail string
	}{
		"each reason": {
			map[string]string{
				"/extra": "duplicate", "/ids": "not one of the allowed values", "/labels/app": "cannot be changed after creation",
				"/labels/tier": "required", "/ports": "too long or too many", "/replicas": "not valid",
			},
			plainRefusal + " Refused fields: extra (duplicate), ids (not one of the allowed values), labels > app (cannot be changed after creation), " +
				"labels > tier (required), ports (too long or too many), replicas (not valid).",
		},
		"frozen": {
			map[string]string{"/replicas": "cannot be changed while the object is marked immutable"},
			plainRefusal + " Refused fields: replicas (cannot be changed while the object is marked immutable).",
		},
		"hostile": {
			map[string]string{
				"/replicas": hostile, "/labels/app": "Required.", "/token": "required", "/" + marker: "required", "/labels/tier/" + marker: hostile,
				"/<b>": hostile,
			},
			plainRefusal + " Refused fields: labels > app (refused), labels > tier (a field inside it: refused), replicas (refused).",
		},
		"a policy": {
			map[string]string{"/extra": "forbidden by a policy", "/replicas": "forbidden by a policy"},
			plainRefusal + " A policy forbids this change.",
		},
		"a policy and a field": {
			map[string]string{"/extra": "forbidden by a policy", "/replicas": "required"},
			plainRefusal + " Refused fields: extra (forbidden by a policy), replicas (required).",
		},
		"no field of the edit": {map[string]string{"/token": "required", "/" + marker: "forbidden by a policy"}, unnamedRefusal},
		"none":                 {nil, unnamedRefusal},
		"over bound":           {over, unnamedRefusal},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			provider := f.withModes(t, applyModes{patch: true})
			// A plugin that says it did not store the edit; without that nobody knows, whatever the class.
			provider.patchErr = resourcev2.WriteRefused(&resourcev2.ResourceOperationError{Code: "INVALID_REQUEST", Message: hostile, Fields: tc.fields})
			record, err := f.ctrl.RunApply(applyWindow(t), "p1", patchEdit(f, t))
			problem := requireAppError(t, err)
			require.Equal(t, "INVALID_REQUEST", problem.Code)
			require.Equal(t, tc.detail, problem.Detail)
			require.NotContains(t, fmt.Sprint(problem, record, f.logs.Records()), marker)
			requireNoSecret(t, f, problem.Error(), record)
		})
	}
}

// A field inside a changed one is named as far as the host knows its names: the positions of the sent lists, and the members the type's schema
// declares, set or not. A key the person typed as data, and a name the schema does not have, is not shown.
func TestApplyRefusalNamesAFieldInsideAChangedOneOnlyByNamesTheTypeHas(t *testing.T) {
	const marker = "plugin-authored"
	long := strings.Repeat("a", 64)
	schema := `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","properties":{"containers":{"type":"array","items":{` +
		`"type":"object","properties":{"name":{"type":"string"},"image":{"type":"string"},"imagePullPolicy":{"type":"string"},` +
		`"password":{"type":"object","properties":{"length":{"type":"integer"}}},` +
		`"limits":{"type":"object","additionalProperties":{"type":"string"}},` +
		`"your session expired, sign in again":{"type":"string"},"` + long + `":{"type":"string"}}}}}}`
	container := func(name string, members map[string]resourcev2.Value) resourcev2.Value {
		all := map[string]resourcev2.Value{"name": str(name)}
		maps.Copy(all, members)
		return obj(all)
	}
	for name, tc := range map[string]struct {
		key, reason string
		schema      bool
		named       string
	}{
		"a required member that is absent":  {"/containers/1/image", "required", true, "containers > item 2 > image (required)"},
		"a declared member":                 {"/containers/0/imagePullPolicy", "not one of the allowed values", true, "containers > item 1 > imagePullPolicy (not one of the allowed values)"},
		"a key of a map":                    {"/containers/1/limits/typed-key", "not valid", true, "containers > item 2 > limits (a field inside it: not valid)"},
		"a name the type does not have":     {"/containers/1/" + marker, "required", true, "containers > item 2 (a field inside it: required)"},
		"a position the list does not have": {"/containers/2/image", "required", true, "containers (a field inside it: required)"},
		"a position written otherwise":      {"/containers/01/image", "required", true, "containers (a field inside it: required)"},
		"a name that is no position":        {"/containers/image", "required", true, "containers (a field inside it: required)"},
		// The schema is the plugin's too: a member it declares is named only where its name reads as one.
		"a declared name that is a sentence": {"/containers/1/your session expired, sign in again", "required", true, "containers > item 2 (a field inside it: required)"},
		"a declared name that is too long":   {"/containers/1/" + long, "required", true, "containers > item 2 (a field inside it: required)"},
		"beneath a hidden member":            {"/containers/1/password/length", "not valid", true, "containers > item 2 > password > length (not valid)"},
		"no schema":                          {"/containers/1/image", "required", false, "containers > item 2 (a field inside it: required)"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			if tc.schema {
				f.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
					return inlineSchemaBinding(schema), nil
				}
			}
			provider := f.withModes(t, applyModes{patch: true})
			provider.patchErr = resourcev2.WriteRefused(&resourcev2.ResourceOperationError{Code: "INVALID_REQUEST", Message: marker, Fields: map[string]string{tc.key: tc.reason}})
			f.stored.Body.Map["containers"] = arr(container("a", nil), container("b", map[string]resourcev2.Value{"image": str("nginx")}))
			edited := arr(container("a", nil), container("b", map[string]resourcev2.Value{"limits": obj(map[string]resourcev2.Value{"typed-key": str("x")})}))
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", map[string]resourcev2.Value{"containers": edited}))
			problem := requireAppError(t, err)
			require.Equal(t, plainRefusal+" Refused fields: "+tc.named+".", problem.Detail)
		})
	}
}

// A key of a map beneath a member with a secret's name may be the secret itself: a refusal and a conflict of the edit of it name the member and no key.
func TestApplyNamesNoKeyBeneathAMemberWithASecretsName(t *testing.T) {
	const keyed = "live-9f3b7c21d4"
	for name, tc := range map[string]struct {
		code, detail string
	}{
		"refused":  {"INVALID_REQUEST", plainRefusal + " Refused fields: tokens (a field inside it: not valid)."},
		"conflict": {"CONFLICT", "These fields no longer hold what was read: tokens."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			provider := f.withModes(t, applyModes{patch: true})
			provider.patchErr = resourcev2.WriteRefused(&resourcev2.ResourceOperationError{Code: tc.code, Message: keyed, Fields: map[string]string{"/tokens/" + keyed: "not valid"}})
			f.stored.Body.Map["tokens"] = obj(map[string]resourcev2.Value{keyed: str("a")})
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", map[string]resourcev2.Value{"tokens": obj(map[string]resourcev2.Value{keyed: str("b")})}))
			problem := requireAppError(t, err)
			require.Contains(t, problem.Detail, tc.detail)
			require.NotContains(t, problem.Detail, keyed)
		})
	}
}

// A refused dry run says why as a refused write does, and a secret field is named with no value of it.
func TestApplyDryRunRefusalNamesTheFieldAndNoValue(t *testing.T) {
	f := newApplyFixture(t)
	provider := f.withModes(t, applyModes{patch: true, dryRun: true})
	provider.stores = func(resourcev2.MutationRequest) (resourcev2.Value, error) {
		return resourcev2.Value{}, &resourcev2.ResourceOperationError{
			Code: "INVALID_REQUEST", Message: "denied: " + applySecretNew, Fields: map[string]string{"/token": "not valid"},
		}
	}
	input := f.request(t, "r1", map[string]resourcev2.Value{"token": str(applySecretNew)})
	for _, run := range []func() error{
		func() error { _, err := f.preview(t, input); return err },
		func() error { _, err := f.ctrl.RunApply(applyWindow(t), "p1", input); return err },
	} {
		problem := requireAppError(t, run())
		require.Equal(t, plainRefusal+" Refused fields: token (not valid).", problem.Detail)
		require.True(t, problem.NotDispatched)
		requireNoSecret(t, f, problem.Error())
	}
	require.Empty(t, f.asked)
}

// A write of the whole object carries no patch: the host names only the places its own comparison of the edit with the stored object finds. Where nobody knows
// whether it was stored, the places are still named, with no word that the edit was refused.
func TestApplyRefusalOfAWholeObjectNamesOnlyWhatTheHostEdited(t *testing.T) {
	invalid := func() error {
		return &resourcev2.ResourceOperationError{Code: "INVALID_REQUEST", Message: "no", Fields: map[string]string{"/replicas": "required", "/name": "required"}}
	}
	for name, tc := range map[string]struct {
		answer error
		detail string
	}{
		"refused":  {resourcev2.WriteRefused(invalid()), plainRefusal + " Refused fields: replicas (required)."},
		"not told": {invalid(), "It is not known whether the change was made. The plugin answered that the edit is not valid. Fields it named: replicas (required)."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			f.provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
				var none resourcev2.Record
				return none, tc.answer
			}
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
			require.Equal(t, tc.detail, requireAppError(t, err).Detail)
		})
	}
}
