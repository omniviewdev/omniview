package resource

import (
	"context"
	"sync"
	"time"

	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// connectionLife is what happens to a connection from its start to its end, with the credentials it runs on and its metadata.
// So far it has the gate that every start, stop and profile change goes through, how each connection stands, its credentials and its
// metadata. The controller still does the starting, stopping and listing itself.
// Its methods are in connection_*.go, credential_hook.go, ask_refused.go and borrowed_inventory.go.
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

	// recheckCatalog reads the catalog of a connection again if a window holds it, and stops when life, the context of the plugin's process,
	// ends. It can wait, so call it on a goroutine of its own.
	recheckCatalog func(life context.Context, pluginID, connectionID string)
	// onStartCommitted runs when a start is recorded as successful, so that search takes the connection as started and its creates are looked at. pluginsMu is held: it must
	// not wait.
	onStartCommitted func(pluginID, connectionID string)
	// tellRuns has the creates that go on looked at at once, because their connection was held, or with no connection because the plugin ends. It does
	// not wait, so a lock may be held.
	tellRuns func(pluginID, connectionID string)
	// startConnection starts a connection, or joins the client that runs. With restart it starts only if the connection still runs, and restart
	// says whether it declined.
	startConnection func(ctx context.Context, pluginID, connectionID string, restart *restartGuard) (types.ConnectionStatus, error)
	// stopRunningGeneration stops the client of a connection before other credentials are attached. It returns the epoch that the start goes on
	// under, also with an error. Call it under the registration of the start (calls), with no lock held.
	stopRunningGeneration func(ctx context.Context, generation *pluginState, provider resourcev2.ConnectionLifecycle, pluginID, connectionID string, epoch uint64) (uint64, error)
	// proveSignIn is told that a sign-in is good again, and starts the other connections that were refused with the same one. Call it with no
	// lock held.
	proveSignIn func(pluginID, connectionID string)

	// What follows has locks of its own.

	// profiles orders the profile transactions of each plugin (connection_calls.go).
	profiles profileLocks
	// calls registers the starts and stops of connections. They run their plugin calls without the profile lock (beginConnectionCall).
	calls connectionCalls
	// hooks is what native composition installs (connection_change.go).
	hooks nativeHooks
	// comebacks are the connections that are started again with their plugin (connection_comeback.go).
	comebacks comebacks
	// proofs are the refused connections that may be started once more, because their sign-in was good elsewhere (connection_signin_once.go).
	proofs signInProofs
	// held are the connections that nobody but a person may start: a person disconnected them, or their plugin keeps stopping
	// (connection_held.go).
	held connectionHolds
	// expected holds each connection whose start follows and did not begin yet, by its connectionCallKey (ExpectStart).
	expected sync.Map
	// starting holds each start that runs (runningStart), by its connectionCallKey.
	starting sync.Map
	// background is the work that the host started by itself. A quit ends it (background.go).
	background ownedWork
	// lastKnown is the host's copy of what each plugin's connections last answered as metadata, kept across restarts. Its mutex is a leaf lock:
	// take it after pluginsMu and a profile lock, never before them. Call nothing else of the host while holding it.
	lastKnown *lastKnownMetadata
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
