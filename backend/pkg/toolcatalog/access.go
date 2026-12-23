package toolcatalog

import "slices"

// Access is the caller's rule of what it may see: which entries, and which connections. It is the one rule of both, so that
// what a search lists and what it says is missing cannot disagree. Both are required.
//
// At the most connections that an entry lists, connection_count_at_least and actions_unlisted may say "more" than is so for
// the one entry: what has no room is kept by type, not by entry.
type Access struct {
	Entry func(*Entry) bool
	// Connection says whether the caller may see a connection of plugin, or, where owner is set, one that owner lends it.
	// What is of a plugin and of no connection is seen where an entry of the plugin is. It must answer false for every
	// connection of a plugin that is switched off.
	Connection func(plugin, owner, connection string) bool
}

// view is what rank sees of the entries, and notes in plugins those that have an entry the caller sees. An entry is seen
// where one of its connections is, connected or not; a host tool and a plugin's own action have none by their nature. The
// connections it returns are the connected ones, and are reused by the next call.
func (a Access) view(plugins map[string]bool) viewFunc {
	var seen []string
	return func(entry *Entry) ([]string, bool) {
		if !a.Entry(entry) {
			return nil, false
		}
		seen = seen[:0]
		allowed := func(connection string) bool { return a.Connection(entry.Plugin, entry.Owner, connection) }
		for _, connection := range entry.Connections {
			if allowed(connection) {
				seen = append(seen, connection)
			}
		}
		switch entry.Lane {
		case LaneHost, LanePluginAction:
		case LaneOp, LaneAction, LaneConnectionAction:
			if len(seen) == 0 && !slices.ContainsFunc(entry.offline, allowed) {
				return nil, false
			}
		}
		plugins[entry.Plugin] = true
		return seen, true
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

// lacks says, of an entry, whether actions of its type are missing on a connection the caller sees, and whether the entry
// runs on connections it sees that it does not list.
func (s *Snapshot) lacks(a Access, entry *Entry) (bool, bool) {
	var actions, connections bool
	gap := Gap{Plugin: entry.Plugin, Owner: entry.Owner, Connection: "", Type: ""}
	if entry.Resource != nil {
		gap.Type = entry.Resource.Type
	}
	for _, connection := range entry.Connections {
		gap.Connection = connection
		if s.Gaps[gap]&MissingActions != 0 && a.Connection(entry.Plugin, entry.Owner, connection) {
			actions = true
			break
		}
	}
	// The connections that an entry has no room for are not among its own: they are looked for among the gaps.
	if entry.MoreConnections > 0 {
		for missing, what := range s.Gaps {
			if what&MissingConnections != 0 && missing.Plugin == gap.Plugin && missing.Owner == gap.Owner && missing.Type == gap.Type &&
				a.sees(nil, missing.Plugin, missing.Owner, missing.Connection) {
				connections = true
				break
			}
		}
	}
	return actions, connections
}
