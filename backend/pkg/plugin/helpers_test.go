package plugin

import (
	"testing"

	logging "github.com/omniviewdev/plugin-sdk/log"
)

func testLogger(t *testing.T) logging.Logger {
	t.Helper()
	return logging.NewNop()
}

// joined makes the modules of a manager that a test made by hand. It keeps the records, the roots and the catalog that the test set, and makes
// everything else in the modules anew: set the rest after it.
func joined(pm *pluginManager) *pluginManager {
	records := pm.records
	pm.joinModules(pm.stateRoot, pm.pluginsRoot, pm.catalog)
	pm.records = records
	return pm
}

// logTo gives the manager and its records another logger. Each holds its own, so both must be set.
func logTo(pm *pluginManager, logger logging.Logger) {
	pm.logger = logger
	pm.pluginRecords.logger = logger
}
