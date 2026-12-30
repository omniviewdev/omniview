package resource

import (
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// generations knows which process of each plugin is current. One process of a plugin is a generation (pluginState).
// To write something for a plugin, hold pluginsMu across both currentGenerationLocked and the write.
type generations struct {
	logger   logging.Logger
	boundary *invocation.Boundary

	failedCalls failedCallObserver
	// onProcessLost runs before onCrashCallback, and before a new start can find the old clients gone. pluginsMu is not held.
	onProcessLost func(pluginID string)
	// onCrashCallback runs once for each generation that crashed, on its own goroutine (SetCrashCallback).
	onCrashCallback func(pluginID string, backend plugintypes.PluginBackend)

	// pluginsMu guards plugins. Take it after lifecycleMu, and before presentationMu and connsMu.
	pluginsMu sync.RWMutex
	plugins   map[string]*pluginState
}

// failedCallObserver hears of a window's call that failed for a reason that can pass (finishResource).
type failedCallObserver interface {
	healthShown(pluginID, connectionID string)
	healthSuspect(pluginID, connectionID string)
}
