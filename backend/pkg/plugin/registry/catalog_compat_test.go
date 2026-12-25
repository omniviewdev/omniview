package registry

import (
	"testing"

	"github.com/stretchr/testify/assert"

	regclient "github.com/omniviewdev/registry"
)

// A catalog entry says which Omniview its latest release needs, so that the list says it before anyone opens the plugin.
func TestACatalogEntrySaysWhichOmniviewItsLatestReleaseNeeds(t *testing.T) {
	latest := func(minimum, version string) regclient.Plugin {
		return regclient.Plugin{LatestVersion: "2.0.0", Version: &regclient.PluginVersion{Version: version, MinIDEVersion: minimum}}
	}

	assert.Equal(t, "Update Omniview to 999.0.0 or newer.", toAvailablePlugin(latest("999.0.0", "2.0.0"), false).CompatibilityReason)
	assert.Equal(t, "No version for Omniview 0.37 yet", toAvailablePlugin(latest("0.1.0", "2.0.0"), false).CompatibilityReason)
	assert.Empty(t, toAvailablePlugin(latest("0.37.0", "2.0.0"), true).CompatibilityReason)
	assert.Empty(t, toAvailablePlugin(latest("999.0.0", "1.0.0"), false).CompatibilityReason, "another release's bounds say nothing of the latest")
	assert.Empty(t, toAvailablePlugin(latest("999.0.0", "2.0.0"), true).CompatibilityReason, "a nightly runs any release")
}
