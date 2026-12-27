package resource

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// withheldAlone says whether a value at a path is withheld of an object that holds it there, a segment "0" being an item of a
// list.
func withheldAlone(t *testing.T, places resourcecatalog.WriteOnly) func(path, value string) bool {
	t.Helper()
	return func(path, value string) bool {
		var body any
		require.NoError(t, json.Unmarshal([]byte(value), &body))
		steps, _ := pointerSteps(path)
		for i := len(steps) - 1; i >= 0; i-- {
			if steps[i] == "0" {
				body = []any{body}
			} else {
				body = map[string]any{steps[i]: body}
			}
		}
		object, err := resourcev2.ValueFromNative(body)
		require.NoError(t, err)
		change := sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: value, After: value}
		return withheldChanges(object, places, []sdkaction.Change{change})[0]
	}
}

func TestAPluginDryRunStillTellsOrdinaryValues(t *testing.T) {
	withholds := withheldAlone(t, resourcecatalog.WriteOnly{Everything: false, Paths: nil})

	for path, value := range map[string]string{
		"/spec/replicas":                         "3",
		"/spec/template/spec/containers/0/image": `"registry/app:2"`,
		"/spec/ports/0":                          "8080",
	} {
		assert.False(t, withholds(path, value), path)
	}
}

// A page covers what lies under root data, stringData and binaryData, and a dry run tells no more than a page does.
func TestAPluginDryRunTellsNoValueUnderARootPayload(t *testing.T) {
	withholds := withheldAlone(t, resourcecatalog.WriteOnly{Everything: false, Paths: nil})

	for path, value := range map[string]string{
		"/data":                `{"app.conf":"listen 80"}`,
		"/data/app.conf":       `"listen 80"`,
		"/stringData/app.conf": `"listen 80"`,
		"/binaryData/app.bin":  `"bGlzdGVu"`,
		"":                     `{"data":{"app.conf":"listen 80"}}`,
	} {
		assert.True(t, withholds(path, value), path)
	}
}

// A dry run hides what a page of the object would cover and nothing else, but for what only the object beside a value
// could say: every value below is judged the same way by both.
func TestAPluginDryRunHidesWhatAPageHides(t *testing.T) {
	places := resourcecatalog.WriteOnly{Everything: false, Paths: [][]resourcecatalog.WriteOnlyStep{
		{{Kind: resourcecatalog.SegmentField, Name: "spec"}, {Kind: resourcecatalog.SegmentField, Name: "issued"}},
	}}
	withholds := withheldAlone(t, places)

	for path, value := range map[string]string{
		"/spec/automountServiceAccountToken": `true`,
		"/spec/password/enabled":             `false`,
		"/spec/password":                     `null`,
		"/spec/credentials":                  `{}`,
		"/spec/tokenExpirationSeconds":       `3600`,
		"/spec/secretName":                   `"web-tls"`,
		"/spec/imagePullSecrets":             `[{"name":"registry"}]`,
		"/spec/imagePullSecrets/0/name":      `"registry"`,
		"/spec/env/secretKeyRef/name":        `"db"`,
		"/spec/env/secretKeyRef":             `{"key":"password","name":"db"}`,
		"/spec/token":                        `"abc"`,
		"/spec/replicas":                     `3`,
		"/spec/issued":                       `"abc"`,
		"/spec/issued/by":                    `"abc"`,
		"/spec":                              `{"issued":"abc"}`,
		"/spec/other":                        `{"replicas":3}`,
		"/spec/url":                          `"https://registry.example/v2?token=abc123"`,
		"/spec/key":                          `"-----BEGIN PRIVATE KEY-----"`,
		"/spec/copy":                         `"{\"a\":1}"`,
		"/data":                              `"north"`,
		"/data/app.conf":                     `"listen 80"`,
		"/stringData":                        `{"a":"b"}`,
		"/spec/data/mode":                    `"fast"`,
	} {
		var body any
		require.NoError(t, json.Unmarshal([]byte(value), &body))
		steps := strings.Split(strings.TrimPrefix(path, "/"), "/")
		for i := len(steps) - 1; i >= 0; i-- {
			if steps[i] == "0" {
				body = []any{body}
			} else {
				body = map[string]any{steps[i]: body}
			}
		}
		object, err := resourcev2.ValueFromNative(body)
		require.NoError(t, err)
		covered, err := coveredOf(object, places)
		require.NoError(t, err)

		assert.Equal(t, len(covered) != 0, withholds(path, value), "%s %s", path, value)
	}
}

// A credential that only a decoding shows is not told, though a page shows the string: the dry run reads it as the params
// of a fix are read. What is secret by its name alone is judged as a page judges it.
func TestAPluginDryRunTellsNoEncodedCredential(t *testing.T) {
	withholds := withheldAlone(t, resourcecatalog.WriteOnly{Everything: false, Paths: nil})
	encoded := func(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }
	document, line := encoded(`{"password":"c4n4ry-value"}`), encoded("token=c4n4ry-value-0123456789")

	for path, value := range map[string]string{
		"/spec/blob":   `"` + document + `"`,
		"/spec/copy":   `"` + line + `"`,
		"/spec/nested": `{"a":{"b":"` + document + `"}}`,
		"/spec/items":  `[{"note":"` + line + `"}]`,
	} {
		assert.True(t, withholds(path, value), path)
	}
	for path, value := range map[string]string{
		"/spec/blob":                         `"` + encoded("listen on port eighty") + `"`,
		"/spec/automountServiceAccountToken": `true`,
		"/spec":                              `{"automountServiceAccountToken":true}`,
	} {
		assert.False(t, withholds(path, value), path)
	}
}

// A segment of digits is an item of a list or a member of a map, as the object says: each step is followed by itself.
func TestAPluginDryRunFollowsAPathAsTheObjectHasIt(t *testing.T) {
	places := resourcecatalog.WriteOnly{Everything: false, Paths: [][]resourcecatalog.WriteOnlyStep{
		{{Kind: resourcecatalog.SegmentField, Name: "limits"}, {Kind: resourcecatalog.SegmentMapValue}},
		{
			{Kind: resourcecatalog.SegmentField, Name: "groups"}, {Kind: resourcecatalog.SegmentItem},
			{Kind: resourcecatalog.SegmentField, Name: "ports"}, {Kind: resourcecatalog.SegmentMapValue}, {Kind: resourcecatalog.SegmentField, Name: "code"},
		},
	}}
	var native any
	require.NoError(t, json.Unmarshal([]byte(`{"limits":{"8080":3},"groups":[{"ports":{"8080":{"code":"a","label":"b"}}}],
		"option":{"name":"DB_PASSWORD","value":"c"},"list":["a"]}`), &native))
	object, err := resourcev2.ValueFromNative(native)
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		path, before, after string
		withheld            bool
	}{
		"a number-named member":                  {"/limits/8080", "3", "4", true},
		"below a list and a number-named member": {"/groups/0/ports/8080/code", `"a"`, `"d"`, true},
		"beside what is marked":                  {"/groups/0/ports/8080/label", `"b"`, `"d"`, false},
		"a value beside the name of a secret":    {"/option/value", `"c"`, `"d"`, true},
		"a new name that makes it one":           {"/option/name", `"DB_PASSWORD"`, `"mode"`, false},
		"a new member of a new group":            {"/metadata/notes/owner", "", `"me"`, false},
		"a new item of a list that is not there": {"/absent/0", "", `"me"`, true},
		"an item past the end":                   {"/list/4", `"a"`, `"b"`, true},
		"through a text":                         {"/option/name/of", `"a"`, `"b"`, true},
		"no pointer":                             {"option.name", `"a"`, `"b"`, true},
		"no JSON":                                {"/option/name", `a`, `"b"`, true},
	} {
		change := sdkaction.Change{Path: tc.path, Op: sdkaction.ChangeReplace, Before: tc.before, After: tc.after}
		if tc.before == "" {
			change.Op = sdkaction.ChangeAdd
		}

		assert.Equal(t, []bool{tc.withheld}, withheldChanges(object, places, []sdkaction.Change{change}), name)
	}
}

// What stands beside a value may come with the dry run itself.
func TestAPluginDryRunJudgesAValueBesideWhatItWouldBeNamed(t *testing.T) {
	var native any
	require.NoError(t, json.Unmarshal([]byte(`{"option":{"name":"mode","value":"c4n4ry"}}`), &native))
	object, err := resourcev2.ValueFromNative(native)
	require.NoError(t, err)

	withheld := withheldChanges(object, resourcecatalog.WriteOnly{Everything: false, Paths: nil}, []sdkaction.Change{
		{Path: "/option/name", Op: sdkaction.ChangeReplace, Before: `"mode"`, After: `"DB_PASSWORD"`},
		{Path: "/option/value", Op: sdkaction.ChangeReplace, Before: `"c4n4ry"`, After: `"c4n4ry-next"`},
	})

	assert.True(t, withheld[1])
}

// The values of a dry run are judged as the object would be without what it removes, and where the object does not say
// which item a path is of, or what stood there, they are not told.
func TestAPluginDryRunJudgesAValueAsTheObjectWouldBe(t *testing.T) {
	var native any
	require.NoError(t, json.Unmarshal([]byte(`{"spec":{"data":{"n":1,"x":"old"},"list":["a","b","c"]},"option":{"name":"mode","value":"c"}}`), &native))
	object, err := resourcev2.ValueFromNative(native)
	require.NoError(t, err)
	replace := func(path, before, after string) sdkaction.Change {
		return sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: before, After: after}
	}
	remove := func(path, before string) sdkaction.Change {
		return sdkaction.Change{Path: path, Op: sdkaction.ChangeRemove, Before: before, After: ""}
	}
	for name, tc := range map[string]struct {
		changes  []sdkaction.Change
		withheld []bool
	}{
		"a removal that leaves only texts under data": {[]sdkaction.Change{remove("/spec/data/n", "1"), replace("/spec/data/x", `"old"`, `"new"`)}, []bool{false, true}},
		"a list that loses an item and changes":       {[]sdkaction.Change{remove("/spec/list/0", `"a"`), replace("/spec/list/1", `"b"`, `"d"`)}, []bool{true, true}},
		"a list that loses one item":                  {[]sdkaction.Change{remove("/spec/list/2", `"c"`)}, []bool{false}},
		"a before that the object does not hold":      {[]sdkaction.Change{replace("/option/value", `"other"`, `"d"`)}, []bool{true}},
		"a replace at a place that is not there":      {[]sdkaction.Change{replace("/spec/missing/value", "", `"d"`)}, []bool{true}},
		// What the new name is, is not told: nothing that stands beside it can be judged.
		"a new name that is not told": {[]sdkaction.Change{replace("/option/name", `"mode"`, ""), replace("/option/value", `"c"`, `"d"`)}, []bool{true, true}},
		"a new name that is marked": {[]sdkaction.Change{
			replace("/option/name", `"mode"`, `"[withheld]"`), replace("/option/value", `"c"`, `"d"`),
		}, []bool{true, true}},
		"an item added among others": {[]sdkaction.Change{
			{Path: "/spec/list/1", Op: sdkaction.ChangeAdd, Before: "", After: `"new"`}, replace("/spec/list/2", "", `"d"`),
		}, []bool{true, true}},
		"all-digit names of a new group": {[]sdkaction.Change{
			{Path: "/commits/0084193", Op: sdkaction.ChangeAdd, Before: "", After: `"mend the list"`},
			{Path: "/reviews/8412345", Op: sdkaction.ChangeAdd, Before: "", After: `"approved"`},
		}, []bool{false, false}},
	} {
		assert.Equal(t, tc.withheld, withheldChanges(object, resourcecatalog.WriteOnly{Everything: false, Paths: nil}, tc.changes), name)
	}
}

// The dry run that a page asks of an action is told as its plugin says it, whatever its paths are of: only the payload
// at an object's root is kept, and nothing is read to judge it.
func TestAPagesPreviewOfAnActionTellsWhatItsPluginSays(t *testing.T) {
	var request resourcev2.ActionRequest
	var descriptor resourcev2.ResourceType
	withholds, err := actionHost{ctrl: nil}.PreviewWithholds(t.Context(), "p1", request, descriptor)
	require.NoError(t, err)
	change := func(op sdkaction.ChangeOp, path, before, after string) sdkaction.Change {
		return sdkaction.Change{Path: path, Op: op, Before: before, After: after}
	}

	assert.Equal(t, []bool{false, false, false, true, true, true}, withholds(sdkaction.Preview{Changes: []sdkaction.Change{
		change(sdkaction.ChangeReplace, "/jobs/build", `"failed"`, `"queued"`),
		change(sdkaction.ChangeReplace, "/environments/prod", `"1a2b3c4"`, `"5d6e7f8"`),
		change(sdkaction.ChangeAdd, "/commits/0084193", "", `"mend the list"`),
		change(sdkaction.ChangeReplace, "/data/app.conf", `"a"`, `"b"`),
		change(sdkaction.ChangeReplace, "/stringData", `{"k":"a"}`, `{"k":"b"}`),
		change(sdkaction.ChangeRemove, "", `{"binaryData":{"k":"YQ=="}}`, ""),
	}}))
}
