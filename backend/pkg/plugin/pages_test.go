package plugin

import (
	"testing"

	"github.com/stretchr/testify/assert"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

func TestShowsPagesIsForALoadedPluginWithAUI(t *testing.T) {
	record := func(declared ...string) *plugintypes.PluginRecord {
		return &plugintypes.PluginRecord{Metadata: config.PluginMeta{Capabilities: declared}, Enabled: true}
	}
	disabled := record("ui")
	disabled.Enabled = false
	manager := joined(&pluginManager{
		pluginRecords: pluginRecords{records: map[string]*plugintypes.PluginRecord{
			"pages":    record("ui", "resource"),
			"unsaid":   record(),
			"headless": record("resource"),
			"disabled": disabled,
		},
		},
	})
	for id, shows := range map[string]bool{"pages": true, "unsaid": true, "headless": false, "disabled": false, "absent": false} {
		assert.Equal(t, shows, ShowsPages(manager, id), id)
	}
}
