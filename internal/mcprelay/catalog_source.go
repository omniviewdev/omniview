package mcprelay

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// catalogSource is what the tool catalog reads of the relay's host: the running plugins, the connections and the actions that
// opted in to agents. The builder reads it as the host, on its own goroutine or the one of a synchronous build. It answers
// empty before the relay has loaded its document and after it stopped. A read changes no host family's tools.
type catalogSource struct{ relay *Relay }

var _ toolcatalog.Source = catalogSource{relay: nil}

func (r *Relay) ready() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.loaded && !r.stopped
}

// Plugins are the running plugins, by what a person calls each.
func (s catalogSource) Plugins(ctx context.Context) (map[string]string, error) {
	r := s.relay
	if !r.ready() || r.connections == nil {
		return map[string]string{}, nil
	}
	ids, err := r.connections.ListPlugins(ctx)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(ids))
	for _, id := range ids {
		names[id] = r.pluginName(id)
	}
	return names, nil
}

// Inventory reads the connections of the host and the loans. It also composes the instructions of the relay when their
// source changed: a read that may be slow belongs to a pass of the builder, not to the publication of a generation.
func (s catalogSource) Inventory(ctx context.Context) toolcatalog.Inventory {
	r := s.relay
	inventory := toolcatalog.Inventory{Configured: nil, Connected: nil, Lent: nil, Complete: true, Transient: false, Unread: false}
	if !r.ready() {
		inventory.Unread = true
		return inventory
	}
	// The relay reads the loans under its own lifetime, and the connections under the bound of one discovery.
	for _, loan := range r.grantInventory(invocation.HostContext(r.lifecycleCtx)) {
		inventory.Lent = append(inventory.Lent, toolcatalog.Loan{
			Consumer: loan.consumer, Owner: loan.owner, Connection: loan.connection.ID, Started: loan.started,
		})
	}
	readCtx, cancel := context.WithTimeout(ctx, r.discoveryTimeout)
	defer cancel()
	if r.connections != nil {
		r.readConnections(readCtx, &inventory)
	}
	r.recomposeInstructions(readCtx)
	return inventory
}

// Actions are the actions of a plugin on a route that opted in to agents, as the hub answers them. None when the
// connections service is not one the hub runs actions through.
func (s catalogSource) Actions(ctx context.Context, pluginID, connectionID string) ([]sdkaction.Descriptor, error) {
	r := s.relay
	source, ok := r.connections.(agentActionSource)
	if !ok || !r.ready() {
		return nil, nil
	}
	list, _, err := source.ObserveAgentActions(ctx, pluginID, resourcev2.AccessRoute{Connection: connectionID})
	return list, err
}

// BorrowAllowed is the person's decision about a loan.
func (s catalogSource) BorrowAllowed(consumer, owner, connectionID string) bool {
	r := s.relay
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg.BorrowAllowed(consumer, owner, connectionID)
}
