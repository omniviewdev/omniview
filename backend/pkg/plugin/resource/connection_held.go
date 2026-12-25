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
	return func() { c.held.Delete(key) }
}

// ReleaseConnection lets the connection be started again.
func (c *controller) ReleaseConnection(pluginID, connectionID string) {
	c.held.Delete(heldConnection{pluginID, connectionID})
}

func (c *controller) connectionHeld(pluginID, connectionID string) bool {
	_, held := c.held.Load(heldConnection{pluginID, connectionID})
	return held
}

// DisconnectConnection is a person's Disconnect: StopConnection, and the hold.
func (s *ServiceWrapper) DisconnectConnection(ctx context.Context, pluginID string, connectionID string) (types.Connection, error) {
	release, _, err := s.prepareEnd(ctx, pluginID, connectionID, "Disconnect", "disconnect")
	if err != nil {
		return types.Connection{}, err
	}
	defer release()
	return s.stopAndHold(ctx, pluginID, connectionID)
}

// DisconnectConnectionInUse is DisconnectConnection as StopConnectionInUse is StopConnection.
func (s *ServiceWrapper) DisconnectConnectionInUse(ctx context.Context, pluginID string, connectionID string) (bool, error) {
	release, ran, err := s.prepareEnd(ctx, pluginID, connectionID, "Disconnect", "disconnect")
	if err != nil {
		return false, err
	}
	defer release()
	if !ran {
		return false, nil
	}
	_, err = s.stopAndHold(ctx, pluginID, connectionID)
	return err == nil, err
}

// stopAndHold holds before it stops, so that no start gets between the two.
func (s *ServiceWrapper) stopAndHold(ctx context.Context, pluginID, connectionID string) (types.Connection, error) {
	undo := s.Ctrl.HoldConnection(pluginID, connectionID)
	connection, err := s.Ctrl.StopConnection(s.realmContext(ctx), pluginID, connectionID)
	if err != nil {
		undo()
	}
	return connection, err
}

// ConnectConnection is a person's Connect: it ends the hold of their Disconnect, and starts the connection.
func (s *ServiceWrapper) ConnectConnection(ctx context.Context, pluginID string, connectionID string) (types.ConnectionStatus, error) {
	s.Ctrl.ReleaseConnection(pluginID, connectionID)
	return s.Ctrl.StartConnection(s.realmContext(ctx), pluginID, connectionID)
}
