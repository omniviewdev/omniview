// Package diagnostics holds what a measured launch of the application needs.
package diagnostics

import (
	"os"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// StartupExitEnv makes the app quit as soon as its startup has finished.
const StartupExitEnv = "OMNIVIEW_STARTUP_EXIT"

var quitOnce sync.Once //nolint:gochecknoglobals // quit at most once per process

// QuitIfStartupExit quits the app, once, when $OMNIVIEW_STARTUP_EXIT is 1: when the host's startup join has
// finished (backend/host), whose phases scripts/perf/coldstart.sh then reads from the telemetry store.
func QuitIfStartupExit() {
	if os.Getenv(StartupExitEnv) != "1" {
		return
	}
	quitOnce.Do(func() {
		if app := application.Get(); app != nil {
			go app.Quit()
		}
	})
}
