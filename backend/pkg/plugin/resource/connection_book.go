package resource

import (
	"sync"
	"sync/atomic"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// connectionBook is the list of each plugin's connections, as the windows see it.
// Its methods are in the connection_*.go files, controller.go, credential_hook.go and page_context.go.
type connectionBook struct {
	generations   *generations
	viewOwners    *viewOwners
	logger        logging.Logger
	pluginStoreFn func(pluginID string) (*appstate.ScopedRoot, error)
	// emitter sends the events to the windows. It is nil until Run or ServiceStartup sets it.
	emitter EventEmitter
	// identities is what the host keeps of who each connection is, its name and its look.
	identities *connectionIdentities
	// visuals is the store of derived metadata. It is nil when there is none.
	visuals *derived.Engine

	// history is what records the connections. It is asked at each use, because it is installed later.
	// It never answers nil: before that, its methods do nothing.
	history func() connectionHistory
	// connectionsObserver runs whenever the windows are told of a connection (OnConnectionsChange). emitConnectionSync holds syncMu then.
	connectionsObserver atomic.Pointer[func()]
	// evidence is told which system is behind each connection (organization_port.go).
	evidence evidenceObservers

	// syncMu orders the events that carry a list, whose payload is built as they are emitted (emitConnectionSync).
	// Take it before connsMu and the names' locks, and never while holding either.
	syncMu sync.Mutex

	// statusMu orders what is noted as told of a connection's status with its event (emitConnectionStatus). Take it before pluginsMu.
	statusMu sync.Mutex

	// connsMu guards the fields down to startPauses. Take it after pluginsMu and syncMu, and before health.mu. Never take health.pub while holding it.
	connsMu     sync.RWMutex
	connections map[string][]types.Connection
	// lostConnections is, by plugin and connection, what was listed when a load failed and emptied the list: the next list is compared with it.
	lostConnections map[string]map[string][]types.Connection
	// stoppedOwners are, by plugin, the ids that it listed when it stopped.
	stoppedOwners map[string]map[string]struct{}
	// publishedConnections are, by plugin, the ids that a publication has listed, and whether the last one did. The profile lock guards the ids.
	publishedConnections map[string]map[string]bool
	// startFailures is, by plugin and listed connection, why its last start failed, in public form (connection_start_failures.go).
	startFailures map[string]map[string]*apperror.AppError
	// refusedLogins is, by plugin and connection, why only a person may start it. It is kept while the connection is not listed (keepRefusedLogins).
	refusedLogins map[string]map[string]keptRefusal
	// startPauses is how long the host waits before it starts a connection again by itself, after a start that failed.
	startPauses map[healthKey]startPause

	// These have locks of their own.

	// redaction keeps what a diagnostics bundle hides of the connections (connection_redaction.go).
	redaction connectionRedaction
	// profileNative is what each plugin itself listed at its last publication. Write it under connsMu, together with connections.
	profileNative nativeLists
	// health watches the connections that are started.
	health healthMonitor
}

// connectionHistory records the list that the host holds.
// Its methods must not wait or call back into the book: the callers hold syncMu or pluginsMu.
type connectionHistory interface {
	connectionsListed(pluginID string)
	hostChangedFor(pluginID string)
}
