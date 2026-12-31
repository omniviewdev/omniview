package resource

import (
	"sync"
	"sync/atomic"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
		held:                 func(pluginID, connectionID string) bool { return c.connectionHeld(pluginID, connectionID) },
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
		readingList:          nil,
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
		unsavedMoves:         nil,
		onMoved:              nil,
		onAccepted:           nil,
		onMoveAnswered:       nil,
		onStopped:            nil,
		isGiven:              nil,
	}
	c.connectionMetadata = connectionMetadata{
		generations:       &c.generations,
		connectionBook:    &c.connectionBook,
		logger:            c.logger,
		recheckCatalog:    c.recheckCatalog,
		lastKnownMetadata: newLastKnownMetadata(c.logger, store),
	}
	c.connectionLife = connectionLife{
		generations:            &c.generations,
		connectionBook:         &c.connectionBook,
		connectionTargets:      &c.connectionTargets,
		connectionMetadata:     &c.connectionMetadata,
		viewOwners:             &c.viewOwners,
		inventorySubscriptions: &c.inventorySubscriptions,
		logger:                 c.logger,
		pluginStoreFn:          store,
		sources:                func() connectionSources { return c.sources },
		checks:                 func() connectionChecks { return c.checkHost.Load() },
		recording:              func() connectionRecording { return c.graphIngest.Load() },
		catalogs:               c,
		onStartCommitted: func(pluginID, connectionID string) {
			c.searchObservations.noteConnectionStarted(observedSearchRouteKey{pluginID, connectionID})
			c.estateInventory.Load().connectionReady(pluginID, connectionID)
			c.RunsConnection(pluginID, connectionID)
		},
		tellRuns:               func(pluginID, connectionID string) { c.RunsConnection(pluginID, connectionID) },
		onClientReady:          c.newClientReady,
		onClientStopping:       c.endConnectionReads,
		sourceStates:           c.GetSourceStates,
		connectionRemovedHooks: nil,
		profileLocks:           profileLocks{mu: sync.Mutex{}, of: nil, listingWait: 0, startWait: 0},
		connectionCalls:        connectionCalls{mu: sync.Mutex{}, active: nil, waiting: nil, ended: nil},
		nativeHooks:            nativeHooks{mu: sync.RWMutex{}, change: nil, credentials: nil},
		comebacks:              comebacks{mu: sync.Mutex{}, plugins: nil, removed: nil},
		signInProofs:           signInProofs{mu: sync.Mutex{}, proven: nil},
		heldConnections:        connectionHolds{mu: sync.RWMutex{}, by: nil},
		expectedStarts:         sync.Map{},
		runningStarts:          sync.Map{},
		agentStarts:            agentStarts{mu: sync.Mutex{}, runs: nil, others: nil},
		autoConnectMu:          sync.Mutex{},
		autoConnectAttempts:    make(map[string]string),
		backgroundWork:         ownedWork{mu: sync.Mutex{}, running: sync.WaitGroup{}, ctx: nil, cancel: nil, closed: false},
	}
	c.creates = createRuns{
		generations: &c.generations,
		book:        &c.connectionBook,
		targets:     &c.connectionTargets,
		host:        c,
		path: func(pluginID string, route resourcev2.AccessRoute, provider ResourceProvider, admission catalogAdmission) createPath {
			return actionCatalogSource{ctrl: c, plugin: pluginID, route: route, provider: provider, admission: admission}
		},
		pluginName: func(pluginID string) string { return c.PluginName(pluginID) },
		wrote: func(pluginID, connectionID string, target resourcev2.TypeActionTarget, scope []resourcev2.ScopeEntry) {
			c.sources.wroteTo(pluginID, connectionID, target, scope)
		},
		mu:    sync.Mutex{},
		heard: nil,
	}
}
