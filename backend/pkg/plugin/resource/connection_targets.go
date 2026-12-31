package resource

import (
	"sync"

	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// connectionTargets knows which system each connection reaches, and which move to another one waits for a person.
// Its methods are in connection_target.go, and tellSystemSeen is in organization_port.go.
type connectionTargets struct {
	generations    *generations
	connectionBook *connectionBook
	viewOwners     *viewOwners
	logger         logging.Logger
	pluginStoreFn  func(pluginID string) (*appstate.ScopedRoot, error)

	// isReadSuperseded says whether a later read of the connection's catalog than read number order is already known. It is called with
	// evidence.telling held.
	isReadSuperseded func(pluginID, connectionID string, order uint64) bool
	// stopMovedConnections starts to stop what runs on the connections of a plugin that now reach another system. It takes targetsMu, so never
	// call it with that held.
	stopMovedConnections func(pluginID string)

	// targetsMu guards all fields below. Take it after the profile lock and evidence.telling, and take no pluginsMu or connsMu under it.
	// It is held while a plugin's store is read or written. Of the hooks, only onMoveAnswered is called with it held.
	// A key of two strings is a plugin and a connection.
	targetsMu sync.Mutex
	// listedTargets is what each connection last said it reaches, by plugin and connection.
	listedTargets map[string]map[string]string
	// nativeTargets is what the plugin itself last said of it.
	nativeTargets map[string]map[string]string
	// acceptedTargets is what a person last had it connected to. It is read from the plugin's store when first asked for.
	acceptedTargets map[string]map[string]string
	// silentTargets are the connections whose last listing named no target. Their entry in listedTargets is from before, and may no longer be true.
	silentTargets map[[2]string]bool
	// answeredMoves is the last answered move of each connection, by plugin and connection, read from a plugin's store when first asked for.
	answeredMoves map[string]map[string]string
	// waitingMoves are the moves that wait for a person.
	waitingMoves map[[2]string]connectionMove
	// replacedTargets are the connections whose plugin found another system behind what they say they reach, until a person answers.
	replacedTargets map[[2]string]bool
	// movesEnding counts, by connection, the stops that still run after a move. No answer to the move is taken until they are over.
	movesEnding map[[2]string]*connectionEnding
	// answerLocks let one answer at a time be taken for each connection.
	answerLocks map[[2]string]*sync.Mutex
	// unsavedTargets names the plugins whose accepted targets could not be saved; the next listing tries again.
	unsavedTargets map[string]bool
	// unsavedMoves names the plugins whose answered moves could not be read or saved: after a restart nobody would know of the answer.
	unsavedMoves map[string]bool

	// onMoved ends what the host itself runs on a connection that moved. It runs at every listing while the move waits, and once more at the
	// answer (OnConnectionMoved).
	onMoved func(pluginID, connectionID string) error
	// onAccepted revokes what was given for the earlier system. It runs before the answer is taken, and an error refuses the answer
	// (OnConnectionAccepted).
	onAccepted func(pluginID, connectionID string) error
	// onMoveAnswered records the answer elsewhere. It runs with targetsMu held, must not call back, and an error refuses the answer
	// (OnMoveAnswered).
	onMoveAnswered func(pluginID, connectionID string) error
	// onStopped is told of a connection that is held or was disconnected (OnConnectionStopped).
	onStopped func(pluginID, connectionID string)
	// isGiven says that something was given to a connection (SetGivenConnections).
	isGiven func(pluginID, connectionID string) bool
}
