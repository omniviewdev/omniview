package mcprelay

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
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
	inventory := toolcatalog.Inventory{
		Configured: nil, Connected: nil, Lent: nil, Complete: true, Unanswered: nil, Transient: false, Unread: false,
	}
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

// ResourceTypes reads the resource types of a connection as the windows do, with what the relay's own projection offers
// metrics and logs for.
func (s catalogSource) ResourceTypes(ctx context.Context, pluginID, connectionID string) (toolcatalog.ResourceTypes, error) {
	var out toolcatalog.ResourceTypes
	r := s.relay
	if !r.ready() || r.connections == nil {
		return out, errNoResourceHost
	}
	route := resourcev2.AccessRoute{Connection: connectionID}
	catalog, err := r.connections.Catalog(ctx, pluginID, resourcev2.CatalogRequest{Route: route, Refresh: false})
	if err != nil {
		// The code says whether the catalog is denied, which drops what was read, or may answer later. The SDK's own comes
		// first: the resource lanes' classes do not have all of them. A plugin's transport answers in gRPC statuses, which
		// carry none, and those are classed as the resource lanes class them.
		code := resourcev2.ErrorCode(err)
		if code == "INTERNAL" {
			code = apperror.ForResource(err, "").Code
		}
		return out, resourcev2.NewError(code, "The read of the resource types failed.")
	}
	features, err := r.connections.Features(ctx, pluginID)
	if err != nil {
		return out, err
	}
	readers := ResourceReaders{Logs: r.logs, LogsV2: r.logsV2, Metrics: r.metrics, Facts: nil}
	out.Catalog, out.Features = catalog, features
	if readers.Metrics != nil {
		out.Metrics = func(typ string) bool {
			metrics, _ := metricHandler(readers.Metrics, pluginID, typ)
			return len(metrics) > 0
		}
	}
	out.Logs = func(typ string) bool {
		var binding ResourceBinding
		binding.PluginID, binding.Type = pluginID, typ
		return binding.bindLogs(readers)
	}
	return out, nil
}

// typeActionReader is the hub's read of the actions of a type for an index, which writes nothing that a run depends on.
type typeActionReader interface {
	IndexActions(
		ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string, catalog resourcev2.Catalog,
	) ([]sdkaction.Descriptor, actions.Stamp, error)
	ConfirmIndex(ctx context.Context, pluginID string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, listed actions.Stamp) error
}

// ConfirmTypes confirms, with the hub's one read of the catalog, the lists that TypeActions answered under catalog.
func (s catalogSource) ConfirmTypes(
	ctx context.Context, pluginID, connectionID string, catalog resourcev2.Catalog, listed any,
) error {
	r := s.relay
	if !r.ready() || r.connections == nil {
		return errNoResourceHost
	}
	reader, ok := r.connections.(typeActionReader)
	if !ok {
		return resourcev2.NewError(codeUnsupported, "Actions are not indexed for this host.")
	}
	under, ok := listed.(actions.Stamp)
	if !ok {
		return resourcev2.NewError(codeResetRequired, "The lists were read under no route stamp.")
	}
	return classedForTheFill(reader.ConfirmIndex(ctx, pluginID, resourcev2.AccessRoute{Connection: connectionID}, catalog, under))
}

// errNoResourceHost says that the relay has no host to read resource types of yet: a later pass may.
var errNoResourceHost = resourcev2.NewError(codeUnavailable, "No resource host is ready.")

// TypeActions reads the actions of one resource type with the hub's index read. A connections service without one has no
// actions to index.
func (s catalogSource) TypeActions(
	ctx context.Context, pluginID, connectionID, typ string, catalog resourcev2.Catalog,
) ([]sdkaction.Descriptor, any, error) {
	r := s.relay
	if !r.ready() {
		return nil, nil, errNoResourceHost
	}
	reader, ok := r.connections.(typeActionReader)
	if !ok {
		return nil, nil, resourcev2.NewError(codeUnsupported, "Actions are not indexed for this host.")
	}
	list, under, err := reader.IndexActions(ctx, pluginID, resourcev2.AccessRoute{Connection: connectionID}, typ, catalog)
	return list, under, classedForTheFill(err)
}

// classedForTheFill is err, or what says that the read may succeed later where the transport timed out, ended or lost it:
// that says nothing of what was read. Its class is the resource lanes' own: a plugin's transport answers in gRPC statuses,
// which carry no resource code.
func classedForTheFill(err error) error {
	if err == nil {
		return nil
	}
	switch code := apperror.ForResource(err, "").Code; code {
	case codeTimeout, codeUnavailable, "CANCELLED":
		return resourcev2.NewError(code, "The read may succeed later.")
	}
	return err
}

// BorrowAllowed is the person's decision about a loan.
func (s catalogSource) BorrowAllowed(consumer, owner, connectionID string) bool {
	r := s.relay
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg.BorrowAllowed(consumer, owner, connectionID)
}
