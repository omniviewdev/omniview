package resource

import (
	"context"
	"sync"
	"time"

	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// connectionLife is what happens to a connection from its start to its end, with the credentials it runs on and its metadata.
// Every start, stop and profile change goes through one gate (connection_calls.go), and how a connection stands is kept here too.
// The controller still reads the lists of the plugins and changes their profiles itself.
// Its methods are in connection_*.go, controller.go, credential_hook.go, ask_refused.go and borrowed_inventory.go.
type connectionLife struct {
	generations            *generations
	connectionBook         *connectionBook
	connectionTargets      *connectionTargets
	viewOwners             *viewOwners
	inventorySubscriptions *inventorySubscriptions
	logger                 logging.Logger

	// sources, refusedChecks and refusedHistory are asked for at each use, because they are made or installed later. The last two never answer
	// nil: before that, their methods do nothing.
	sources        func() connectionSources
	refusedChecks  func() refusalRetrier
	refusedHistory func() refusalRetrier

	// catalogs reads and checks what a connection serves, and closes its route when it stops.
	catalogs connectionCatalogs

	// onStartCommitted runs when a start is recorded as successful, so that search takes the connection as started and its creates
	// are looked at. pluginsMu is held: it must not wait.
	onStartCommitted func(pluginID, connectionID string)
	// tellRuns has the creates that go on looked at at once, because their connection was held, stopped or moved, or with no connection because the
	// plugin ends. It does not wait, so a lock may be held.
	tellRuns func(pluginID, connectionID string)
	// onClientReady runs when a connection has a new client, so that what the host reads of it begins again. No lock is held but the
	// registration of the start (connectionCalls).
	onClientReady func(pluginID, connectionID string, generation *pluginState)
	// onClientStopping runs before the plugin is asked to stop a connection, so that what the host reads of it ends first. The stop can still
	// fail. No lock is held but the registration (connectionCalls).
	onClientStopping func(pluginID, connectionID string)
	// reloadList has the plugin list its connections again. It takes the profile lock, so never call it with that held.
	reloadList func(ctx context.Context, pluginID string) error

	// What follows has locks of its own.

	// profileLocks orders the profile transactions of each plugin (connection_calls.go).
	profileLocks profileLocks
	// connectionCalls registers the starts and stops of connections. They run their plugin calls without the profile lock (beginConnectionCall).
	connectionCalls connectionCalls
	// nativeHooks is what native composition installs (connection_change.go).
	nativeHooks nativeHooks
	// comebacks are the connections that are started again with their plugin (connection_comeback.go).
	comebacks comebacks
	// signInProofs are the refused connections that may be started once more, because their sign-in was good elsewhere (connection_signin_once.go).
	signInProofs signInProofs
	// heldConnections are the connections that nobody but a person may start: a person disconnected them, or their plugin keeps stopping
	// (connection_held.go).
	heldConnections connectionHolds
	// expectedStarts holds each connection whose start follows and did not begin yet, by its connectionCallKey (ExpectStart).
	expectedStarts sync.Map
	// runningStarts holds each start that runs (runningStart), by its connectionCallKey.
	runningStarts sync.Map
	// agentStarts are the starts that run for agents (startForAgent).
	agentStarts agentStarts
	// autoConnectMu guards autoConnectAttempts: the configuration with which each connection was last started by itself
	// (shouldAttemptAutoConnect).
	autoConnectMu       sync.Mutex
	autoConnectAttempts map[string]string
	// backgroundWork is the work that the host started by itself. A quit ends it (background.go).
	backgroundWork ownedWork
	// lastKnownMetadata is the host's copy of what each plugin's connections last answered as metadata, kept across restarts. Its mutex is a leaf lock:
	// take it after pluginsMu and a profile lock, never before them. Call nothing else of the host while holding it.
	lastKnownMetadata *lastKnownMetadata
}

// connectionCatalogs is what connectionLife needs of the catalogs of a connection, and of its route: the way on which the host reads it.
type connectionCatalogs interface {
	// admitConnectionCatalog reads the catalog of a connection that has just answered, and refuses a connection that does not serve one.
	admitConnectionCatalog(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (catalogAdmission, resourcev2.Catalog, error)
	// recheckCatalog reads the catalog of a connection again if a window holds it, and stops when life, the context of the plugin's process,
	// ends. It can wait, so call it on a goroutine of its own.
	recheckCatalog(life context.Context, pluginID, connectionID string)
	// fenceStoppedRoute retires the route of a connection that is about to stop, and lets nothing read it until the returned function is called.
	// With admitted it refuses if another process of the plugin has taken over. releaseProfiles, if not nil, is called before the disk is written.
	// Call it without pluginsMu.
	fenceStoppedRoute(admitted *pluginState, pluginID, connectionID string, releaseProfiles func()) (func(), error)
	// retireConnectionCalls tells those who borrow the connection that it ends. Call it with no lock held.
	retireConnectionCalls(pluginID, connectionID string)
}

// connectionSources is what connectionLife asks and tells the open sources of a connection.
type connectionSources interface {
	followedByWindow(pluginID, connectionID string) bool
	changedWithin(pluginID, connectionID string, within time.Duration) (time.Duration, bool)
	// connectionHeard tells them what a check found. once: it has answered only one check since it was silent.
	connectionHeard(pluginID, connectionID string, answers, outage, once bool)
	// retryTurn takes the next turn in a queue, and returns how long it is until then.
	retryTurn(key healthKey) time.Duration
}

// refusalRetrier asks again for what a connection refused to let the host read, and says whether there was anything.
type refusalRetrier interface {
	askRefused(pluginID, connectionID string) bool
}
