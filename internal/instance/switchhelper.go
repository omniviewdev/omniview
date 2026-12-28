package instance

import (
	"os"
	"path/filepath"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

// SwitchRestartFile lies in the state root while the restart under way puts another channel in the app's place.
const SwitchRestartFile = "update-restart-switch"

// swapHelperVariable is what Wails sets in the environment of the process that swaps the app.
const swapHelperVariable = "WAILS_UPDATER_HELPER"

// LeaveProfileInSwapHelper clears, in the swap helper of a channel switch, what names the profile of the app that is leaving. The host sets most of
// it for its children, and the app of the other channel, which the helper starts, refuses it. The helper of an update within a channel keeps it.
// Only that process is touched: in the running app children start meanwhile.
func LeaveProfileInSwapHelper() {
	if os.Getenv(swapHelperVariable) != "1" {
		return
	}
	root := os.Getenv("OMNIVIEW_STATE_DIR")
	if root == "" || os.Remove(filepath.Join(root, SwitchRestartFile)) != nil { //nolint:gosec // The state root that the app which started this helper published.
		return
	}
	for _, name := range []string{
		"OMNIVIEW_STATE_DIR", "OMNIVIEW_CHANNEL", "OMNIVIEW_INSTANCE_ID", "OMNIVIEW_GENERATION", "OMNIVIEW_WORKSPACE_ID", "OMNIVIEW_PLUGIN_ID",
		devcontract.WorkspaceEnvironment,
	} {
		_ = os.Unsetenv(name)
	}
}
