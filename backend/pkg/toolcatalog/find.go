package toolcatalog

// Found is one entry that the caller sees, and the connections it may use it on.
type Found struct {
	// Entry is shared and immutable, as every entry of a generation is.
	Entry *Entry
	// Connections are the connected ones that Access.Runs allows. They are a copy.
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
	// The entries are in the order of their ids only within a part, so every one is looked at.
	for _, entry := range s.Entries {
		if entry.ID != id {
			continue
		}
		if entry.words.unlistable {
			break
		}
		connections, visible := access.seen(entry, make([]string, 0, len(entry.Connections)))
		if !visible {
			break
		}
		return Found{Entry: entry, Connections: connections}, true
	}
	return none, false
}
