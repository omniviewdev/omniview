package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/instance"
)

// switchRestartFile lies in the state root while the restart under way puts another channel in this app's place.
const switchRestartFile = "update-restart-switch"

// swapHelperVariable is what Wails sets in the environment of the process that swaps the app.
const swapHelperVariable = "WAILS_UPDATER_HELPER"

// helperWait is how long the swap helper waits for the app to end before it gives the swap up.
const helperWait = 30 * time.Second

// leaveProfileInSwapHelper clears, in the swap helper of a channel switch, what names the profile of the app that is leaving. The host sets most of
// it for its children, and the app of the other channel, which the helper starts, refuses it. The helper of an update within a channel keeps it.
// Only that process is touched: in the running app children start meanwhile.
func leaveProfileInSwapHelper() {
	if os.Getenv(swapHelperVariable) != "1" {
		return
	}
	root := os.Getenv("OMNIVIEW_STATE_DIR")
	if root == "" || os.Remove(filepath.Join(root, switchRestartFile)) != nil { //nolint:gosec // The state root that the app which started this helper published.
		return
	}
	for _, name := range []string{
		"OMNIVIEW_STATE_DIR", "OMNIVIEW_CHANNEL", "OMNIVIEW_INSTANCE_ID", "OMNIVIEW_GENERATION", "OMNIVIEW_WORKSPACE_ID", "OMNIVIEW_PLUGIN_ID",
		devcontract.WorkspaceEnvironment,
	} {
		_ = os.Unsetenv(name)
	}
}

// takeBackCopy removes the request for a copy of a switch that this app leaves without restarting into the other channel. A request that is left
// there keeps the other channel's own app from starting while this one is open. It stays while a swap helper may still wait for this app to end.
func (s *UpdateService) takeBackCopy() {
	s.mu.Lock()
	target := s.copyTarget
	if target == "" || s.helper || time.Since(s.helperSince) < helperWait {
		s.mu.Unlock()
		return
	}
	s.copyTarget = ""
	s.mu.Unlock()
	release, err := instance.LockSwitchProfile(context.Background(), target)
	if err != nil {
		log.Printf("take back channel copy: %v", err)
		return
	}
	if discardErr := instance.DiscardPendingSwitchCopy(target, s.root); discardErr != nil {
		log.Printf("take back channel copy: %v", discardErr)
	}
	if releaseErr := release(); releaseErr != nil {
		log.Printf("release channel profile guard: %v", releaseErr)
	}
}
