package toolcatalog

import (
	"context"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Source is the only way a [Builder] learns of plugins and connections. Every read is made as the principal that the context
// carries, which is the builder's base context or the one given to [Builder.Build].
//
// Reads can come before the owner of the builder is ready for them: a change of a host family asks for a build at any time. A
// source that is not ready answers empty, and a subscriber publishes nothing from a generation made then.
type Source interface {
	// Plugins are the running plugins: the name of each by its id.
	Plugins(ctx context.Context) (map[string]string, error)
	// Inventory is what the host knows of the connections now.
	Inventory(ctx context.Context) Inventory
	// Actions are the actions of one plugin that opted in to agents, on the route of a connection, or with no connection
	// for its plugin actions. The builder indexes none that did not opt in ([OptedIn]).
	Actions(ctx context.Context, pluginID, connectionID string) ([]sdkaction.Descriptor, error)
	// BorrowAllowed says that consumer may be sent the id of a connection that owner lends it. No other borrowed id
	// reaches a plugin.
	BorrowAllowed(consumer, owner, connectionID string) bool
	// ResourceTypes are the resource types of a connection, as the read that the host's windows use answers them. Only the
	// fill asks ([Builder.HoldResources]), and only for a connection that is connected: neither read may start one.
	ResourceTypes(ctx context.Context, pluginID, connectionID string) (ResourceTypes, error)
	// TypeActions are the actions of one resource type of a connection, under the catalog that ResourceTypes read. The
	// read writes nothing that a caller's run depends on. listed is what the list was read under: comparable, and equal for
	// two reads of a route that did not move between them.
	TypeActions(
		ctx context.Context, pluginID, connectionID, typ string, catalog resourcev2.Catalog,
	) (list []sdkaction.Descriptor, listed any, err error)
	// ConfirmTypes says that the lists TypeActions answered under catalog and listed, since catalog was read, are of it.
	ConfirmTypes(ctx context.Context, pluginID, connectionID string, catalog resourcev2.Catalog, listed any) error
}

// ResourceTypes is what the host reads of the resource types of one connection.
type ResourceTypes struct {
	// Catalog is what the provider declares.
	Catalog resourcev2.Catalog
	// Features are the features of the plugin's provider.
	Features resourcev2.FeatureSet
	// Metrics and Logs say that the host reads metrics or logs of a type of the plugin. Nil says it reads none.
	Metrics, Logs func(typ string) bool
}

// Inventory is the connections of the host by the plugin that owns them: ids, never names.
type Inventory struct {
	Configured map[string][]string
	Connected  map[string][]string
	// Lent are the connections that a plugin may be granted of another plugin's.
	Lent []Loan
	// Complete says that both Configured and Connected were read.
	Complete bool
	// Unanswered are the plugins that have configured connections and whose connections' states were not answered, in
	// order. What is read of them is not all there is.
	Unanswered []string
	// Transient says that Connected is missing because of a failure that may pass: the builder then keeps the last
	// readiness, once, for the connections that Configured still lists.
	Transient bool
	// Unread says that the source had nothing to read yet: the rest is no statement about the host's connections.
	Unread bool
}

// Loan is one connection of Owner that Consumer may be granted.
type Loan struct {
	Consumer, Owner, Connection string
	Started                     bool
}
