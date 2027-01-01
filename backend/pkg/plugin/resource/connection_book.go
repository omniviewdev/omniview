package resource

import (
	"slices"
	"sync"
	"sync/atomic"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// connectionBook is the list of each plugin's connections, as the windows see it.
// Its methods are in the connection_book*.go and connection_life_*.go files, controller.go, organization_port.go and page_context.go.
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

	// connsMu guards the fields down to startPauses. Only methods of the book write them.
	// Take it after pluginsMu and syncMu, and before health.mu. Never take health.pub while holding it.
	connsMu     sync.RWMutex
	connections map[string][]types.Connection
	// lostConnections is, by plugin and connection, what was listed when a load failed and emptied the list: the next list is compared with it.
	lostConnections map[string]map[string][]types.Connection
	// stoppedOwners are, by plugin, the ids that it listed when it stopped.
	stoppedOwners map[string]map[string]struct{}
	// publishedConnections are, by plugin, the ids that a publication has listed, and whether the last one did.
	publishedConnections map[string]map[string]bool
	// startFailures is, by plugin and listed connection, why its last start failed, in public form (connection_book_failures.go).
	startFailures map[string]map[string]*apperror.AppError
	// refusedLogins is, by plugin and connection, why only a person may start it. It is kept while the connection is not listed (keepRefusedLogins).
	refusedLogins map[string]map[string]keptRefusal
	// startPauses is how long the host waits before it starts a connection again by itself, after a start that failed.
	startPauses map[healthKey]startPause

	// These have locks of their own.

	// redaction keeps what a diagnostics bundle hides of the connections (connection_book_redaction.go).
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

// What follows writes the list of a plugin, one method for each thing that can happen to it. A method that can remove a row of a running plugin
// also calls pruneUnlistedLocked, in the same hold of connsMu. Before beginList, endList and emptyFailedList the caller runs keepRefusedLogins,
// which reads what they drop. A load and a refresh run it before setList too: a connection that the plugin leaves out may come back. A change of
// a profile does not: what a person changed or removed is not what was refused.

// beginList gives a plugin that is initialized an empty list, and drops what was known of earlier rows.
func (b *connectionBook) beginList(pluginID string) {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	b.connections[pluginID] = make([]types.Connection, 0)
	delete(b.lostConnections, pluginID)
	b.pruneUnlistedLocked(pluginID)
}

// endList removes the list of a plugin that stops and what is known of its rows. It remembers the ids (stoppedOwners).
func (b *connectionBook) endList(pluginID string) {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	b.rememberOwnedLocked(pluginID)
	delete(b.connections, pluginID)
	delete(b.lostConnections, pluginID)
	b.pruneUnlistedLocked(pluginID)
}

// setList replaces the list of a plugin with effective, and drops what is known of rows that are gone. native is what the plugin itself listed.
func (b *connectionBook) setList(pluginID string, native, effective []types.Connection) {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	b.profileNative.set(pluginID, native)
	b.connections[pluginID] = effective
	b.giveRefusedLoginsLocked(pluginID)
	b.pruneUnlistedLocked(pluginID)
}

// emptyFailedList removes every row after a listing that failed, and what is known of them. The rows are kept for the next list to be compared
// with (lostConnections).
func (b *connectionBook) emptyFailedList(pluginID string) {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	b.keepBaselineLocked(pluginID)
	b.connections[pluginID] = nil
	b.pruneUnlistedLocked(pluginID)
}

// putBackRows adds the rows of held that are missing and that the plugin still lists, and says whether it added any. If it did, it also drops
// what is known of connections that are still not listed.
func (b *connectionBook) putBackRows(pluginID string, held, listed []types.Connection) bool {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	now := slices.Clip(b.connections[pluginID])
	for _, connection := range held {
		if !slices.ContainsFunc(now, hasID(connection.ID)) && slices.ContainsFunc(listed, hasID(connection.ID)) {
			now = append(now, connection)
		}
	}
	if len(now) == len(b.connections[pluginID]) {
		return false
	}
	b.connections[pluginID] = now
	b.giveRefusedLoginsLocked(pluginID)
	b.pruneUnlistedLocked(pluginID)
	return true
}

// putRow adds or replaces the row of a connection whose start or stop was answered. It removes no row, so it must not prune: that would end
// the health watch of a connection that is started but not listed, and its loss would not be told.
func (b *connectionBook) putRow(pluginID string, connection types.Connection) {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	b.connections[pluginID] = upsertEffectiveConnectionStatus(b.connections[pluginID], connection)
}

// dropLeftoverRows removes and returns the rows that a late answer wrote after the plugin had stopped. There is nothing to prune: endList did,
// and no failure is kept for a plugin that does not run. The caller holds pluginsMu, so that the plugin cannot start meanwhile.
func (b *connectionBook) dropLeftoverRows(pluginID string) []types.Connection {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	rows := b.connections[pluginID]
	// An empty list is the one that a plugin's init made: its start goes on with it.
	if len(rows) != 0 {
		delete(b.connections, pluginID)
	}
	return rows
}

// removeRetiredConnection removes one connection whose route was retired, with what is known of it, and tells that the list changed.
func (b *connectionBook) removeRetiredConnection(pluginID, connection string) {
	b.connsMu.Lock()
	delete(b.lostConnections[pluginID], connection)
	cached := b.connections[pluginID]
	for i := range cached {
		if cached[i].ID == connection {
			// Cap the prefix so append cannot shift a published snapshot.
			b.connections[pluginID] = append(cached[:i:i], cached[i+1:]...)
			break
		}
	}
	b.pruneUnlistedLocked(pluginID)
	b.connsMu.Unlock()
	b.connectionListChanged(pluginID)
}

// forgetEarlierLists drops what the lists before a complete one are kept for: it says what the plugin owns now.
func (b *connectionBook) forgetEarlierLists(pluginID string) {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	delete(b.lostConnections, pluginID)
	delete(b.stoppedOwners, pluginID)
}

func (b *connectionBook) forgetStoppedOwners(pluginID string) {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	delete(b.stoppedOwners, pluginID)
}

// keepBaseline keeps the rows for the next list to be compared with, and leaves the list as it is (keepBaselineLocked).
func (b *connectionBook) keepBaseline(pluginID string) {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	b.keepBaselineLocked(pluginID)
}

// notePublished keeps which connections a publication lists. It answers those of listed that an earlier publication had and the last one had not,
// and those that the last one had and this one has not. dropped were in the list of the host too, also where no publication had them.
func (b *connectionBook) notePublished(pluginID string, listed []types.Connection, dropped []string) ([]string, []string) {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	published := b.publishedConnections[pluginID]
	if published == nil {
		if b.publishedConnections == nil {
			b.publishedConnections = make(map[string]map[string]bool)
		}
		published = make(map[string]bool, len(listed))
		b.publishedConnections[pluginID] = published
	}
	for _, id := range dropped {
		published[id] = true
	}
	var back, gone []string
	now := make(map[string]bool, len(listed))
	for i := range listed {
		id := listed[i].ID
		now[id] = true
		if there, known := published[id]; known && !there {
			back = append(back, id)
		}
		published[id] = true
	}
	for id, there := range published {
		if there && !now[id] {
			published[id] = false
			gone = append(gone, id)
		}
	}
	return back, gone
}

// setRefusal keeps why only a person may start a connection, or ends it where refusal is nil.
func (b *connectionBook) setRefusal(pluginID string, connection types.Connection, refusal *apperror.AppError) {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	if refusal == nil {
		delete(b.refusedLogins[pluginID], connection.ID)
	} else {
		b.keepRefusedLocked(pluginID, connection, refusal)
	}
}

func (b *connectionBook) forgetRefusals(pluginID string) {
	b.connsMu.Lock()
	defer b.connsMu.Unlock()
	delete(b.refusedLogins, pluginID)
}
