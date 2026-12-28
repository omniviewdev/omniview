package resourceinventory

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/estatepolicy"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

func TestResourceInventoryHostSessionReplacesResidueOrLeavesNoIndex(t *testing.T) {
	for _, tc := range []struct {
		name, policy, disabled string
		active                 bool
	}{
		{name: "automatic without config", active: true},
		{name: "tuned", policy: "tuning: {disk_budget_mib: 16, hot_cache_mib: 0}", disabled: "", active: true},
		{name: "env opt out", policy: "{}", disabled: "1", active: false},
		{name: "empty explicit restriction", policy: "plugins: {}", active: false},
		{name: "malformed tuning", policy: "tuning: {page_size: fast}", disabled: "", active: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OMNIVIEW_DISABLE_ESTATE_INVENTORY", tc.disabled)
			state, err := appstate.New(appstate.WithRoot(t.TempDir()))
			require.NoError(t, err)
			defer state.Close()
			if tc.policy != "" {
				require.NoError(t, state.RootDir().WriteFile(estatepolicy.FileName, []byte(tc.policy), 0o600))
			}
			file, _, err := state.OpenEstateInventoryFile()
			require.NoError(t, err)
			_, err = file.WriteString("crash residue")
			require.NoError(t, err)
			require.NoError(t, file.Close())

			log := logging.NewNop()
			ctrl := resource.NewController(log, nil, state.PluginStore, nil)
			attach, shutdown := openResourceInventory(state, ctrl, log)
			sessionDir := filepath.Join(state.Root(), "resource-inventory.session")
			if !tc.active {
				require.Nil(t, attach)
				require.Nil(t, shutdown)
				require.NoDirExists(t, sessionDir)
				return
			}
			require.NotNil(t, shutdown)
			defer shutdown()
			info, err := os.Stat(filepath.Join(sessionDir, "index.db"))
			require.NoError(t, err)
			require.Greater(t, info.Size(), int64(len("crash residue")))
			shutdown()
			require.NoDirExists(t, sessionDir)
		})
	}
}

func TestInventorySetupNeverWaitsOnForeground(t *testing.T) {
	release := make(chan struct{})
	stopped := make(chan struct{})
	attach, shutdown := startInventorySetup(func() (inventoryAttach, func()) {
		<-release
		return nil, func() { close(stopped) }
	})
	_, err := attach(t.Context())
	require.ErrorIs(t, err, resource.ErrInventorySetupPending)
	close(release)
	shutdown()
	<-stopped
	detach, err := attach(context.Background())
	require.ErrorIs(t, err, resource.ErrInventoryDisabled)
	require.Nil(t, detach)
	shutdown()
}
