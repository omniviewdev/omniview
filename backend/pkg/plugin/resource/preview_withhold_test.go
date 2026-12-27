package resource

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestAPluginDryRunStillTellsOrdinaryValues(t *testing.T) {
	withholds := withholdsDryRun(resourcecatalog.WriteOnly{Everything: false, Paths: nil})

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
	withholds := withholdsDryRun(resourcecatalog.WriteOnly{Everything: false, Paths: nil})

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
	withholds := withholdsDryRun(places)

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
	withholds := withholdsDryRun(resourcecatalog.WriteOnly{Everything: false, Paths: nil})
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

// A segment of digits is an item of a list or a member of a map, and the path alone does not say which.
func TestAPluginDryRunReadsADigitSegmentBothWays(t *testing.T) {
	withholds := withholdsDryRun(resourcecatalog.WriteOnly{Everything: false, Paths: [][]resourcecatalog.WriteOnlyStep{
		{{Kind: resourcecatalog.SegmentField, Name: "limits"}, {Kind: resourcecatalog.SegmentMapValue}},
		{{Kind: resourcecatalog.SegmentField, Name: "keys"}, {Kind: resourcecatalog.SegmentItem}},
	}})

	assert.True(t, withholds("/limits/8080", `3`), "a member of a map")
	assert.True(t, withholds("/keys/0", `3`), "an item of a list")
}
