package resource

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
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
	assert.False(t, withholds("/spec/data/mode", `"fast"`), "only the root's payload")
}
