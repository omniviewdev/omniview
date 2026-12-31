package resource

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/internal/systemdigest"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// Listed is what a listing of a plugin says of one connection and of the system that it reaches. Target and the values of Keys are treated as an address
// is: who is told keeps their digests at most, and logs neither.
type Listed struct {
	ID string
	// Name is what the plugin calls it, and Former the ids that it had.
	Name   string
	Former []string
	Target string
	Keys   []link.ConnectionKey
	// Override is set when a profile of a person changes how the connection is reached and nobody says which system that is: Target and Keys are empty then.
	// It stands for that way without its secrets, for which Secrets stands, so that another one is told apart.
	Override, Secrets systemdigest.Digest
	// Version is that of the plugin that lists it.
	Version string
	// Facts are the labels that say where it is, as the plugin wrote them. No other label is told: those hold addresses and users.
	Facts Facts
}

// Facts are what a plugin says of where a connection is, empty where it says nothing.
type Facts struct{ Provider, Account, Region, Kind string }

func placeFactsOf(connection *types.Connection) Facts {
	label := func(key string) string {
		text, _ := connection.Labels[key].(string)
		return text
	}
	return Facts{Provider: label("cloud.provider"), Account: label("cloud.account.id"), Region: label("cloud.region"), Kind: label("connection.kind")}
}

// evidenceObservers are told which system is behind each connection. All are registered before plugins load. They change memory only and wait for
// nothing: the locks of the controller are held.
type evidenceObservers struct {
	listed func(pluginID string, listed []Listed)
	seen   func(pluginID, connectionID string, keys []link.ConnectionKey)
	// unread is told that a plugin could not list its connections, and renamed that a person gave one another name.
	unread  func(pluginID string)
	renamed func(pluginID string)
	// shown is told that the windows show something else of the connections of a plugin.
	shown func(pluginID string)
	// telling keeps the two in the order in which the controller learns: what a sign-in read is of the system that was listed when it is told.
	telling sync.Mutex
}

// OnConnectionsListed has listed told of each listing of a plugin's connections that succeeded, all of them, before a window is told of it. A listing of
// a process that is not the plugin's current one is not told.
func (b *connectionBook) OnConnectionsListed(listed func(pluginID string, listed []Listed)) {
	b.evidence.listed = listed
}

// OnConnectionsUnread has unread told of each listing that failed and left the host without the list of a plugin that still runs.
func (b *connectionBook) OnConnectionsUnread(unread func(pluginID string)) {
	b.evidence.unread = unread
}

// OnConnectionRenamed has renamed told of a plugin of which a person renamed a connection, once the host says the new name.
func (b *connectionBook) OnConnectionRenamed(renamed func(pluginID string)) {
	b.evidence.renamed = renamed
}

// OnSystemSeen has seen told of the keys that a catalog of a connected connection declares of it, of the kinds that one system alone has, each written as
// its kind writes it.
func (b *connectionBook) OnSystemSeen(seen func(pluginID, connectionID string, keys []link.ConnectionKey)) {
	b.evidence.seen = seen
}

// tellListed tells of a listing. The caller holds the plugin's profile lock, and publishes the listing next.
func (b *connectionBook) tellListed(ctx context.Context, pluginID string, generation *pluginState, native, listed []types.Connection) {
	if b.evidence.listed == nil {
		return
	}
	var laid []types.Connection
	if generation != nil && generation.laid != nil {
		laid = generation.laid.Upserts
	}
	told := listedOf(native, listed, laid)
	b.evidence.telling.Lock()
	defer b.evidence.telling.Unlock()
	b.generations.pluginsMu.RLock()
	defer b.generations.pluginsMu.RUnlock()
	if ctx.Err() != nil || generation == nil || b.generations.plugins[pluginID] != generation || generation.ctx.Err() != nil {
		return // The publication says so to the caller.
	}
	for i := range told {
		told[i].Version = generation.release
	}
	b.evidence.listed(pluginID, told)
}

// listedOf is what a listing says of each connection. laid are the profiles of a person that are laid over what the plugin reads itself. One that changes
// how a connection is reached has neither target nor keys, and those that the plugin reads itself are of another system.
func listedOf(native, listed, laid []types.Connection) []Listed {
	own, profiles := indexByID(native), indexByID(laid)
	out := make([]Listed, len(listed))
	for i := range listed {
		connection := &listed[i]
		out[i] = Listed{
			ID: connection.ID, Name: connection.Name, Former: connection.FormerIDs, Target: connection.Target, Keys: connection.Keys, Version: "", Override: systemdigest.Digest{}, Secrets: systemdigest.Digest{}, Facts: placeFactsOf(connection),
		}
		at, itself := own[connection.ID]
		if itself {
			out[i].Name = native[at].Name
		}
		if statesSystem(connection) {
			continue
		}
		way := connection
		profile, profiled := profiles[connection.ID]
		if profiled {
			way = &laid[profile]
		}
		if itself && statesSystem(&native[at]) || profiled && (!itself || !sameValue(native[at].Data, way.Data) || way.GetSensitiveData() != nil) {
			out[i].Override, out[i].Secrets = wayOf(way)
		}
	}
	return out
}

func indexByID(connections []types.Connection) map[string]int {
	out := make(map[string]int, len(connections))
	for i := range connections {
		out[connections[i].ID] = i
	}
	return out
}

// statesSystem says that a listing says which system a connection reaches.
func statesSystem(connection *types.Connection) bool {
	return connection.Target != "" || len(connection.Keys) != 0
}

// wayOf stands for the configuration with which a profile has a connection reached, and for its secrets. The first one is stored: it says which secrets
// there are, and nothing that they could be guessed by.
func wayOf(connection *types.Connection) (systemdigest.Digest, systemdigest.Digest) {
	held := connection.GetSensitiveData()
	return digestOfJSON([]any{connection.UID, connection.Data, slices.Sorted(maps.Keys(held))}), digestOfJSON(held)
}

func digestOfJSON(value any) systemdigest.Digest {
	raw, err := json.Marshal(value)
	if err != nil {
		return systemdigest.Of("unreadable")
	}
	return systemdigest.Of(string(raw))
}

// tellSystemSeen tells what an accepted catalog of a connection says of its system. While the connection waits for a person because it reaches another
// system now, a catalog is still of the earlier one, and is not told.
//
// Two reads of a catalog may end at once. The one that began last is told, whichever is here last: order is the number of the read.
func (t *connectionTargets) tellSystemSeen(ctx context.Context, pluginID, connectionID string, admission catalogAdmission, catalog *resourcev2.Catalog, order uint64) {
	if t.connectionBook.evidence.seen == nil || len(catalog.ConnectionKeys) == 0 {
		return
	}
	keys := exclusiveKeys(pluginID, catalog)
	if len(keys) == 0 {
		return
	}
	t.connectionBook.evidence.telling.Lock()
	defer t.connectionBook.evidence.telling.Unlock()
	if t.targetMoved(pluginID, connectionID) || t.isReadSuperseded(pluginID, connectionID, order) {
		return
	}
	t.generations.pluginsMu.RLock()
	defer t.generations.pluginsMu.RUnlock()
	if _, err := t.generations.catalogStateLocked(ctx, pluginID, admission, nil); err != nil {
		return
	}
	t.connectionBook.evidence.seen(pluginID, connectionID, keys)
}

// readAgain says that a later read than the one of a number is the route's already.
func (c *controller) readAgain(pluginID, connectionID string, order uint64) bool {
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	record := c.hintRoutes[schemaRoute{pluginID: pluginID, connection: connectionID}]
	return record != nil && order < record.order
}

// exclusiveKeys are the keys that a catalog declares of its connection, of the kinds of which one thing alone holds a value.
func exclusiveKeys(pluginID string, catalog *resourcev2.Catalog) []link.ConnectionKey {
	declared := link.Declarations{Owner: pluginID, Kinds: catalog.KeyKinds, Types: nil, Connection: nil}
	kinds, err := declared.Table()
	if err != nil {
		return nil // A valid catalog has kinds that make a table.
	}
	var keys []link.ConnectionKey
	for _, key := range catalog.ConnectionKeys {
		kind, known := kinds.Lookup(key.Kind)
		if !known || kind.Cardinality != link.Exclusive {
			continue
		}
		if value, accepted := kind.Normalize(key.Value); accepted {
			keys = append(keys, link.ConnectionKey{Kind: kind.Name, Value: value})
		}
	}
	return slices.Clip(keys)
}

// ShownConnections is what the windows show of the connections of each plugin.
type ShownConnections struct{ ctrl *controller }

// ShownConnectionsOf reads it of the host's resource controller, from memory. Any other controller shows none.
func ShownConnectionsOf(ctrl Controller) ShownConnections {
	implementation, _ := ctrl.(*controller)
	return ShownConnections{ctrl: implementation}
}

// OnChange has changed told of each change of what Visit says, but for the names, of which OnConnectionRenamed is told. It is registered before plugins load, as the others are.
func (s ShownConnections) OnChange(changed func(pluginID string)) {
	if s.ctrl != nil {
		s.ctrl.evidence.shown = changed
	}
}

// Visit calls visit with each connection of a plugin by the name that the windows say, and connected where that is the last that they were told. It is the host's own read: visit changes nothing and calls
// nothing of the controller.
func (s ShownConnections) Visit(pluginID string, visit func(name string, connection *types.Connection, connected bool)) {
	if s.ctrl == nil {
		return
	}
	listed, names := s.ctrl.getConnections(pluginID), s.ctrl.identities.names.of(pluginID)
	s.ctrl.pluginsMu.RLock()
	defer s.ctrl.pluginsMu.RUnlock()
	var connected map[string]bool
	if state := s.ctrl.plugins[pluginID]; state != nil {
		connected = state.toldConnected
	}
	for i := range listed {
		visit(cmp.Or(names[listed[i].ID], listed[i].Name), &listed[i], connected[listed[i].ID])
	}
}

func (e *evidenceObservers) tellShown(pluginID string) {
	if e.shown != nil {
		e.shown(pluginID)
	}
}
