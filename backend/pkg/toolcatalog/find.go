package toolcatalog

// Found is one entry that the caller sees, and the connections it may use it on.
type Found struct {
	// Entry is shared and immutable, as every entry of a generation is. Its own Connections are not filtered by any
	// policy: a caller uses those of Found.
	Entry *Entry
	// Connections are the connected ones that Access.Runs allows and Access.Named names. They are a copy.
	Connections []string
}

// Find is the entry of id, and is true exactly where Search could list it for access: an entry that is hidden, one that
// runs on no connection the caller may use it on, one that no row holds and one that is not there are the same answer.
// It reads nothing but its arguments, as Search does.
func Find(s Snapshot, access Access, id string) (Found, bool) {
	var none Found
	if !access.whole() {
		return none, false
	}
	// The entries are in the order of their ids only within a part, so every one is looked at. One that is not seen ends
	// nothing: how long a miss takes does not tell a hidden id from an unknown one.
	for _, entry := range s.Entries {
		if entry.ID != id || entry.words.unlistable {
			continue
		}
		if connections, visible := access.seen(entry, make([]string, 0, len(entry.Connections))); visible {
			return Found{Entry: entry, Connections: connections}, true
		}
	}
	return none, false
}
