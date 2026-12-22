package toolcatalog

import (
	"context"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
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
}

// Inventory is the connections of the host by the plugin that owns them: ids, never names.
type Inventory struct {
	Configured map[string][]string
	Connected  map[string][]string
	// Lent are the connections that a plugin may be granted of another plugin's.
	Lent []Loan
	// Complete says that both Configured and Connected were read.
	Complete bool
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
