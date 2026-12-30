package host

import (
	"fmt"
	"os"

	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	"github.com/omniviewdev/omniview/internal/appstate"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
)

// openSettings opens the settings database and the core settings over it, with the visual assets they refer to.
func openSettings(
	stateDir *appstate.Service,
	cleanup *cleanups,
	telemetryDev bool,
) (*settingsstore.Store, *visualassets.Disk, *settingsservice.Service) {
	settingsStore, coreDefinitions := openSettingsStore(stateDir, telemetryDev)
	if settingsStore != nil {
		cleanup.add(func() { settingsStore.Close() })
		if migrateErr := settingsstore.MigrateFromGOB(stateDir.Root(), settingsStore); migrateErr != nil {
			fmt.Fprintf(os.Stderr, "warning: settings migration had errors: %v\n", migrateErr)
		}
	}

	visualAssets, coreSettings := loadCoreSettings(stateDir, settingsStore, coreDefinitions)

	return settingsStore, visualAssets, coreSettings
}
