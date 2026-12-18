package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/perfemulate"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// A plugin started while the host emulates a slower machine (plans/06 section 2.8) gets the
// profile's GOMAXPROCS, whatever GOMAXPROCS the host itself holds.
func TestCreateBackendGivesThePluginTheEmulatedProcessorLimit(t *testing.T) {
	saved := perfemulate.Active
	perfemulate.Active = func() (perfemulate.Profile, bool) { return perfemulate.Parse("low", true) }
	t.Cleanup(func() { perfemulate.Active = saved })

	pm := newTestManager(t)
	root := channelWrapperFor(t, "TestActivityBrokerChildProcess", &pluginFixtureBehaviour{Records: []pluginFixtureRecord{
		{File: "${CHANNEL_TEST_ENV_FILE}", Text: "${GOMAXPROCS:-unset}"},
	}})
	file := filepath.Join(t.TempDir(), "environment")
	t.Setenv("CHANNEL_TEST_ENV_FILE", file)
	t.Setenv("GOMAXPROCS", "16")
	t.Setenv(activityBrokerChildEnv, "normal")

	backend, err := pm.createBackend("activity-broker-test", config.PluginMeta{ID: "activity-broker-test"}, root)
	require.NoError(t, err)
	defer backend.Kill()

	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, "2", strings.TrimSpace(string(data)))
}
