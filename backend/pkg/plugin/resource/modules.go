package resource

import (
	"sync"
	"sync/atomic"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// joinModules makes each module of the controller anew, with what it stands on. What a module needs of the controller it gets as a function
// or behind an interface, so that no module can reach the controller. viewOwners and inventorySubscriptions need nothing and are ready as they are.
func (c *controller) joinModules(boundary *invocation.Boundary) {
	// The field is read at each call, because tests replace it after joining.
	store := func(pluginID string) (*appstate.ScopedRoot, error) { return c.pluginStoreFn(pluginID) }

	c.generations = generations{
		logger:          c.logger,
		boundary:        boundary,
		failedCalls:     c,
		onProcessLost:   func(pluginID string) { c.PluginGone(pluginID, false) },
		onCrashCallback: nil,
		pluginsMu:       sync.RWMutex{},
		plugins:         make(map[string]*pluginState),
	}
	c.connectionBook = connectionBook{
		generations:          &c.generations,
		viewOwners:           &c.viewOwners,
		logger:               c.logger,
		pluginStoreFn:        store,
		emitter:              nil,
		identities:           newConnectionIdentities(&c.connectionBook, store, c.logger),
		visuals:              nil,
		history:              func() connectionHistory { return c.graphIngest.Load() },
		connectionsObserver:  atomic.Pointer[func()]{},
		evidence:             evidenceObservers{listed: nil, seen: nil, unread: nil, renamed: nil, shown: nil, telling: sync.Mutex{}},
		syncMu:               sync.Mutex{},
		statusMu:             sync.Mutex{},
		connsMu:              sync.RWMutex{},
		connections:          make(map[string][]types.Connection),
		lostConnections:      nil,
		stoppedOwners:        nil,
		publishedConnections: nil,
		startFailures:        nil,
		refusedLogins:        nil,
		startPauses:          nil,
		redaction:            connectionRedaction{mu: sync.Mutex{}, words: nil},
		profileNative:        nativeLists{mu: sync.RWMutex{}, by: nil},
		health:               healthMonitor{pub: sync.Mutex{}, mu: sync.Mutex{}, entries: nil, seq: 0, after: nil, now: nil},
	}
	c.connectionTargets = connectionTargets{
		generations:          &c.generations,
		connectionBook:       &c.connectionBook,
		viewOwners:           &c.viewOwners,
		logger:               c.logger,
		pluginStoreFn:        store,
		isReadSuperseded:     c.readAgain,
		stopMovedConnections: c.endMovedConnections,
		targetsMu:            sync.Mutex{},
		listedTargets:        nil,
		nativeTargets:        nil,
		acceptedTargets:      nil,
		silentTargets:        nil,
		answeredMoves:        nil,
		waitingMoves:         nil,
		replacedTargets:      nil,
		movesEnding:          nil,
		answerLocks:          nil,
		unsavedTargets:       nil,
		onMoved:              nil,
		onAccepted:           nil,
		onMoveAnswered:       nil,
		onStopped:            nil,
		isGiven:              nil,
	}
}
