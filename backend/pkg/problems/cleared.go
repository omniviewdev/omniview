package problems

// Cleared is the snapshot as one reads it who may not see all of it, so that what is searched, arranged and counted over
// it is of what was kept alone. record says whether a problem is the reader's at all and words the copy that it is given:
// it may change its texts, and replaces its labels rather than changing them. thing does the same for a cause that is no
// problem, as from linked it.
func (s Snapshot) Cleared(record func(*Record) bool, thing func(from Source, thing *Thing) bool) Snapshot {
	out := Snapshot{Revision: s.Revision, Records: make([]*Record, 0, len(s.Records)), Lost: s.Lost, links: make([]*linkSet, len(s.links)), graph: nil}
	for _, one := range s.Records {
		kept := new(*one)
		if record(kept) {
			kept.index()
			out.Records = append(out.Records, kept)
		}
	}
	for i, set := range s.links {
		out.links[i] = set.clearedThings(thing)
	}
	out.graph = &graph{records: out.Records, links: out.links} //nolint:exhaustruct // Built when it is asked for.
	return out
}

// clearedThings is the set with the things that are kept, as they are worded: the set itself where it links none.
func (s *linkSet) clearedThings(thing func(from Source, thing *Thing) bool) *linkSet {
	// The links of one cause share it, and it is asked about once.
	var asked map[*cause]*cause
	for i := range s.links {
		if from := s.links[i].from; from.isThing() {
			if asked == nil {
				asked = map[*cause]*cause{}
			}
			if _, done := asked[from]; done {
				continue
			}
			worded := *from.thing
			asked[from] = nil
			if thing(s.source, &worded) {
				asked[from] = &cause{record: from.record, thing: &worded}
			}
		}
	}
	if asked == nil {
		return s
	}
	out := &linkSet{source: s.source, links: make([]heldLink, 0, len(s.links)), unread: s.unread}
	for _, link := range s.links {
		if link.from.isThing() {
			if link.from = asked[link.from]; link.from == nil {
				continue
			}
			// That two rows or more named it was said of the whole list, and may tell of one that was taken out.
			link.shared = false
		}
		out.links = append(out.links, link)
	}
	return out
}
