package plugin

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hostresource "github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/runs"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// A plugin that never created anything can be removed also where the key of the creates is damaged.
func TestADamagedKeyOfTheCreatesKeepsNoPluginInstalled(t *testing.T) {
	pm := newTestManager(t)
	state := appstate.NewTestService(t)
	require.NoError(t, state.RootDir().MkdirAll("runs.key", 0o700))
	files, err := runs.Open(state.RootDir())
	require.Error(t, err)
	resources := hostresource.NewController(testLogger(t), nil, state.PluginStore, invocation.NewBoundary(activityBrokerRegistrar{}))
	t.Cleanup(resources.FollowRuns(files, nil, nil))
	pm.connfullControllers[capability.Resource] = resources
	installLoadedUIPlugin(t, pm)

	require.NoError(t, pm.eraseFailedInstall(t.Context(), "flux"))
	_, err = pm.UninstallPlugin("flux")
	require.NoError(t, err)
	require.Empty(t, pm.ListPlugins())
}
