package toolcatalog

import "slices"

// Access is the caller's rule of what it may see and use: which entries, on which connections of each, and which
// connections it may be told of. It is the one rule of Search and Find, so that what is listed, what is found by id and
// what is said to be missing cannot disagree. All four are required.
//
// At the most connections that an entry lists, connection_count_at_least and actions_unlisted may say "more" than is so for
// the one entry: what has no room is kept by type, not by entry.
type Access struct {
	// Entry says whether the caller may use entry at all. It is also asked about a stand-in for the actions of a resource
	// type that are not in the index, of which only Plugin, Owner, Lane, Resource and PolicyKey (that of every resource
	// action of the plugin) are set, and so is Runs.
	Entry func(*Entry) bool
	// Runs says whether the caller may use entry on connection, which is one that the entry is of.
	Runs func(entry *Entry, connection string) bool
	// Named says whether an answer may name a connection that an entry runs on: its id is in no row, filter or Found
	// otherwise. The entry is still listed, and its row says that there are connections it does not count. What is not
	// named is not hidden altogether: Complete and "at least" still move with such a connection, one bit and no name.
	Named func(plugin, owner, connection string) bool
	// Connection says whether the caller may be told of a connection of plugin, or, where owner is set, of one that owner
	// lends it. It decides what is said to be missing, and nothing of an entry. What is of a plugin and of no connection
	// is seen where an entry of the plugin is. It must answer false for every connection of a plugin that is switched off.
	Connection func(plugin, owner, connection string) bool
}

// whole says whether every rule is there.
func (a Access) whole() bool {
	return a.Entry != nil && a.Runs != nil && a.Named != nil && a.Connection != nil
}

// seen says whether the caller sees entry, and appends to into the connected connections it may use it on and be told of.
// An entry is seen
// where it runs on one of its connections, connected or not; a host tool and a plugin's own action have none by their
// nature.
func (a Access) seen(entry *Entry, into []string) ([]string, bool) {
	if !a.Entry(entry) {
		return into, false
	}
	runs := false
	for _, connection := range entry.Connections {
		if a.Runs(entry, connection) {
			runs = true
			if a.Named(entry.Plugin, entry.Owner, connection) {
				into = append(into, connection)
			}
		}
	}
	switch entry.Lane {
	case LaneHost, LanePluginAction:
	case LaneOp, LaneAction, LaneConnectionAction:
		if !runs && !slices.ContainsFunc(entry.offline, func(connection string) bool { return a.Runs(entry, connection) }) {
			return into, false
		}
	default:
		return into, false
	}
	return into, true
}

// view is what rank sees of the entries, and notes in plugins those that have an entry the caller sees. The connections it
// returns are reused by the next call.
func (a Access) view(plugins map[string]bool) viewFunc {
	var buffer []string
	return func(entry *Entry) ([]string, bool) {
		connections, visible := a.seen(entry, buffer[:0])
		buffer = connections
		if !visible {
			return nil, false
		}
		plugins[entry.Plugin] = true
		return connections, true
	}
}

// sees says whether what is of a connection of plugin, or of none, is said to the caller. plugins are those that have an
// entry it sees.
func (a Access) sees(plugins map[string]bool, plugin, owner, connection string) bool {
	if connection == "" {
		return plugins[plugin]
	}
	return a.Connection(plugin, owner, connection)
}

// proof is what s proves to a caller of the host and of what it may see, of which alone anything is said: what is not read
// of it, and what is missing of it.
func (s *Snapshot) proof(a Access, plugins map[string]bool) Proof {
	out := s.ResourcesHost
	for of, proof := range s.ResourcesByConnection {
		if a.sees(plugins, of.Plugin, "", of.Connection) {
			out = out.and(proof)
		}
	}
	for gap := range s.Gaps {
		if out.Complete && a.sees(plugins, gap.Plugin, gap.Owner, gap.Connection) {
			out.Complete = false
		}
	}
	return out
}

// lacks says, of an entry, whether actions of its type are missing on a connection that the caller may use it and them on,
// and whether the entry runs on connections the caller may use it on that it does not list or may not name.
func (s *Snapshot) lacks(a Access, entry *Entry) (bool, bool) {
	var actions, connections bool
	gap := Gap{Plugin: entry.Plugin, Owner: entry.Owner, Connection: "", Type: ""}
	if entry.Resource != nil {
		gap.Type = entry.Resource.Type
	}
	// action stands for the actions that are not there, which the caller's rule must allow too: a type of which it may use
	// none answers as a type that has none.
	var action *Entry
	for _, connection := range entry.Connections {
		gap.Connection = connection
		if s.Gaps[gap]&MissingActions == 0 || !a.Runs(entry, connection) {
			continue
		}
		if action == nil {
			action = &Entry{ //nolint:exhaustruct // a stand-in: see Access.Entry
				Plugin: entry.Plugin, Owner: entry.Owner, Lane: LaneAction, Resource: entry.Resource,
				PolicyKey: policyKey(LaneAction, entry.Plugin, ""),
			}
			if !a.Entry(action) {
				break
			}
		}
		if a.Runs(action, connection) {
			actions = true
			break
		}
	}
	connections = slices.ContainsFunc(entry.Connections, func(connection string) bool {
		return a.Runs(entry, connection) && !a.Named(entry.Plugin, entry.Owner, connection)
	})
	// The connections that an entry has no room for are not among its own: they are looked for among the gaps.
	if !connections && entry.MoreConnections > 0 {
		for missing, what := range s.Gaps {
			if what&MissingConnections != 0 && missing.Plugin == gap.Plugin && missing.Owner == gap.Owner && missing.Type == gap.Type &&
				a.sees(nil, missing.Plugin, missing.Owner, missing.Connection) && a.Runs(entry, missing.Connection) {
				connections = true
				break
			}
		}
	}
	return actions, connections
}
