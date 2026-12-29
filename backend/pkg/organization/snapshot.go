package organization

// Snapshot is what is stored at one revision. It never changes, so a decision holds one from its start to its end. A read of it allocates nothing,
// and what it answers is shared: nobody writes to it.
type Snapshot struct{ doc *document }

// Revision is the revision of the snapshot.
func (s *Snapshot) Revision() uint64 { return s.doc.Revision }

// Recoveries are what a person has not confirmed yet: the document was not the one that was saved last.
func (s *Snapshot) Recoveries() []Recovery { return s.doc.Recoveries }

// At is the thing of a connection, if it has one.
func (s *Snapshot) At(plugin, connection string) (ThingID, bool) {
	id, there := s.doc.at[AddressKey{Plugin: plugin, Connection: connection}]
	return id, there
}

// Thing is a thing by its id.
func (s *Snapshot) Thing(id ThingID) (Thing, bool) {
	thing, there := s.doc.Things[id]
	return thing, there
}

// Marks are what the person said of a thing: this build has no other source.
func (s *Snapshot) Marks(id ThingID) (Marks, bool) {
	marks, there := s.doc.Marks[rowKey[ThingID]{ID: id, Source: Person}]
	return marks, there
}

// History says whether all evidence of a connection is there. It is complete only when nothing of it, and nothing of what it has something in common with, can
// be missing. Dropped counts how often something is known to have gone, and is zero when nobody knows. At is the revision of the last time.
type History struct {
	Complete    bool
	Dropped, At uint64
}

// History is that of a connection. One of which nothing is stored is complete until the store drops something for the first time.
func (s *Snapshot) History(plugin, connection string) History {
	address, there := s.doc.Addresses[AddressKey{Plugin: plugin, Connection: connection}]
	if !there {
		address.DroppedAt = s.doc.DroppedAt
	}
	return History{Complete: address.complete(), Dropped: address.Dropped, At: address.DroppedAt}
}
