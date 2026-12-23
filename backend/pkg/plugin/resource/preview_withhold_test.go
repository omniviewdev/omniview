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
		"/data":                                  `"north"`,
	} {
		assert.False(t, withholds(path, value), path)
	}
}
