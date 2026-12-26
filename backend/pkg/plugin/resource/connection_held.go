package resource

import (
	"context"

	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A person's Disconnect holds a connection, in every window: until a window asks for it with ConnectConnection, the host starts it for no one,
// not for a page that finds it stopped, an auto-connect or an agent. The hold is kept in memory: a new run of the app starts as it did.

type heldConnection struct{ plugin, connection string }

// HoldConnection holds the connection, and answers the function that takes this hold back, for a disconnect that failed.
func (c *controller) HoldConnection(pluginID, connectionID string) func() {
	key := heldConnection{pluginID, connectionID}
	if _, before := c.held.LoadOrStore(key, struct{}{}); before {
		return func() {}
	}
	c.emitHeld(key, true)
	c.tellStopped(pluginID, connectionID)
	return func() {
		c.held.Delete(key)
		c.emitHeld(key, false)
	}
}

// emitHeld tells every window of a hold, at once and before what a disconnect stops: a window hides the pages of the connection before
// anything they read ends. A release needs no word of its own: what follows it is told as a status.
func (c *controller) emitHeld(key heldConnection, held bool) {
	c.emitter.Emit(EventConnectionHeld, ConnectionHeldPayload{PluginID: key.plugin, ConnectionID: key.connection, Held: held})
}

// ReleaseConnection lets the connection be started again.
func (c *controller) ReleaseConnection(pluginID, connectionID string) {
	c.held.Delete(heldConnection{pluginID, connectionID})
}

func (c *controller) connectionHeld(pluginID, connectionID string) bool {
	_, held := c.held.Load(heldConnection{pluginID, connectionID})
	return held
}

// ConnectionAlsoEnds words what else a disconnect of the connection ends, in every window: its terminals and port forwards, empty where
// that is nothing. A window's question names them.
func (s *ServiceWrapper) ConnectionAlsoEnds(_ context.Context, pluginID string, connectionID string) (string, error) {
	if s.AlsoEnds == nil {
		return "", nil
	}
	return s.AlsoEnds(pluginID, connectionID), nil
}

// DisconnectConnection is a person's Disconnect: a stop, and the hold. With inUseOnly it is as StopConnectionInUse: it disconnects only a
// connection that operations run on, once the host has asked about them. False: nothing ran, nothing was asked and nothing was done.
func (s *ServiceWrapper) DisconnectConnection(ctx context.Context, pluginID string, connectionID string, inUseOnly bool) (bool, error) {
	release, ran, err := s.prepareEnd(ctx, pluginID, connectionID, "Disconnect", "disconnect")
	if err != nil {
		return false, err
	}
	defer release()
	if inUseOnly && !ran {
		return false, nil
	}
	// Held before it is stopped, so that no start gets between the two.
	undo := s.Ctrl.HoldConnection(pluginID, connectionID)
	if _, err = s.Ctrl.StopConnection(s.realmContext(ctx), pluginID, connectionID); err != nil {
		undo()
		return false, err
	}
	return true, nil
}

// ConnectConnection is a person's Connect: it ends the hold of their Disconnect, and starts the connection.
func (s *ServiceWrapper) ConnectConnection(ctx context.Context, pluginID string, connectionID string) (types.ConnectionStatus, error) {
	s.Ctrl.ReleaseConnection(pluginID, connectionID)
	return s.Ctrl.StartConnection(s.realmContext(ctx), pluginID, connectionID)
}

// ConnectionHeldPayload is EventConnectionHeld's: whether the host holds the connection.
type ConnectionHeldPayload struct {
	PluginID     string `json:"pluginID"`
	ConnectionID string `json:"connectionID"`
	Held         bool   `json:"held"`
}
