package plugin

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/internal/devcontract"
)

func TestControlLookupAfterUnlinkReturnsTypedAbsence(t *testing.T) {
	manager := newTestManager(t)
	manager.devServerMgr = &transactionDevServers{}
	_, err := manager.InstallDevPluginFromPath(devSourceFixture(t, uiOnlyYaml))
	require.NoError(t, err)
	_, err = manager.UnlinkDevPlugin("flux")
	require.NoError(t, err)
	_, err = manager.GetPlugin("flux")
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	require.Equal(t, apperror.TypePluginNotFound, app.Type)
}

func TestControlInstallPreservesManagedSelectionRefusal(t *testing.T) {
	for _, tc := range []struct {
		mode   string
		reason devcontract.PluginSelectionReason
	}{
		{"removed", devcontract.PluginNotSelected},
		{"rebound", devcontract.PluginSourceMismatch},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			manager, servers, selected, old := workspaceSelectionFixture(t, tc.mode)
			_, err := manager.InstallDevPluginFromPath(old)
			var refusal *devcontract.PluginSelectionError
			require.ErrorAs(t, err, &refusal)
			require.Equal(t, tc.reason, refusal.Reason)
			require.False(t, servers.IsManaged("flux"))
			require.Empty(t, manager.records)
			if tc.mode == "rebound" {
				managed, validationErr := servers.ValidateManagedSource("flux", selected)
				require.NoError(t, validationErr)
				require.True(t, managed)
			}
		})
	}
}

// Linking a folder over a plugin that runs replaces it: the person is asked first, and a no leaves it running.
func TestLinkingOverAPluginAsksBeforeItReplacesIt(t *testing.T) {
	manager := newTestManager(t)
	manager.devServerMgr = &transactionDevServers{}
	source := devSourceFixture(t, uiOnlyYaml)
	_, err := manager.InstallDevPluginFromPath(source)
	require.NoError(t, err)

	kept := errors.New("kept")
	var asked []string
	manager.SetPrepareReplace(func(_ context.Context, id, verb, do string) (func(), error) {
		asked = append(asked, verb+" "+do+" "+id)
		return nil, kept
	}, nil)
	_, err = manager.InstallDevPluginFromPath(source)

	require.ErrorIs(t, err, kept)
	require.Equal(t, []string{"Link plugin link flux"}, asked)
	plugin, err := manager.GetPlugin("flux")
	require.NoError(t, err)
	require.Equal(t, "Running", plugin.Phase)
}
