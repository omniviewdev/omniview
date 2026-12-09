package resource

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// A connection that a person removed keeps the history it recorded, unless the person chose to clear it with the removal, and a history that no
// connection is listed for could only be cleared from another connection's row. So the record keeps the pairs of the removed connection as it keeps
// those of any other, and says that it was removed, with the name it had, for a window to list it as removed and to offer to clear what it recorded.
//
//   - A removed connection is a connection of the record until its histories are cleared: a choice from a connection that shares a history names
//     it, and a choice from it names the connections that share one.
//   - When the clearing of a history ends, no removed connection has it any more: the ones that had no other history are forgotten, and no clearing
//     is said of them, so their rows go. One that was removed and has another history keeps that one.
//   - A connection that is added again with the same id and records is the same connection: it takes its entry back and is removed no more. A window
//     that lists a connection draws it as listed, whatever the record says of it before that.
//   - The record keeps at most graphHistoryDetailsRemoved removed connections, with names of at most graphhistory.MaxNameBytes. A removal past that
//     forgets the connection that was removed longest ago, with the pairs it kept, which is what the host did with every removed connection before
//     it kept any, and says so in the log.
//   - A removed connection is forgotten, with its name and its pairs, once the retention has deleted everything that ended before it was removed (see
//     forgetRemovedBefore): what it recorded is gone, and a name that outlived it would be kept for nothing. Nothing that the history tells the host says
//     that an environment holds nothing (Info lists the horizon of each environment it knows), so the retention is what the host knows it from.

// detailsRemoved says that a person removed a connection that had recorded into a history, and what it was called.
type detailsRemoved struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	// Name is what the connection was called when it was removed, the person's name for it if it had been renamed. It is empty when the host knew none.
	Name string `json:"name,omitempty"`
	// At is the instant it was removed, which decides the one that is forgotten when there are too many.
	At graphhistory.Instant `json:"at"`
}

// valid reports whether a removed connection read from the file is one the host could have written.
func (r detailsRemoved) valid() bool {
	return r.Plugin != "" && graphHistoryText(r.Plugin) && r.Connection != "" && graphHistoryText(r.Connection) && graphHistoryText(r.Name) &&
		len(r.Name) <= graphhistory.MaxNameBytes && r.At != "" && validInstantOrNone(r.At)
}

// removedOf checks the removed connections a document holds and returns them.
func removedOf(document *detailsDocument) (map[detailsCover]detailsRemoved, error) {
	if len(document.Removed) > graphHistoryDetailsRemoved {
		return nil, errDetailsRecord
	}
	removed := make(map[detailsCover]detailsRemoved, len(document.Removed))
	for _, one := range document.Removed {
		cover := detailsCover{Plugin: one.Plugin, Connection: one.Connection}
		if _, repeated := removed[cover]; repeated || !one.valid() {
			return nil, errDetailsRecord
		}
		removed[cover] = one
	}
	return removed, nil
}

// pruneRemovedLocked forgets the removed connections that have no pair with a history, and returns them: a connection whose histories were all
// cleared, or dropped, has nothing left to be listed for.
func (d *GraphHistoryDetailsRecord) pruneRemovedLocked() []detailsCover {
	if len(d.removed) == 0 {
		return nil
	}
	recorded := make(map[detailsCover]struct{}, len(d.histories))
	for history := range d.histories {
		recorded[detailsCover{Plugin: history.Plugin, Connection: history.Connection}] = struct{}{}
	}
	var gone []detailsCover
	for cover := range d.removed {
		if _, has := recorded[cover]; !has {
			delete(d.removed, cover)
			gone = append(gone, cover)
		}
	}
	return gone
}

// trimRemovedLocked brings the removed connections within their limit, forgetting those removed longest ago with their pairs, and reports whether it
// changed. A connection that is forgotten here can no longer be cleared from its row, which a person may want to know of: the log says so.
func (d *GraphHistoryDetailsRecord) trimRemovedLocked() bool {
	if len(d.removed) <= graphHistoryDetailsRemoved {
		return false
	}
	oldest := slices.SortedFunc(maps.Values(d.removed), func(a, b detailsRemoved) int {
		return cmp.Or(cmp.Compare(instantMicros(a.At), instantMicros(b.At)), cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Connection, b.Connection))
	})
	gone := make([]detailsCover, 0, len(d.removed)-graphHistoryDetailsRemoved)
	for _, one := range oldest[:len(d.removed)-graphHistoryDetailsRemoved] {
		gone = append(gone, detailsCover{Plugin: one.Plugin, Connection: one.Connection})
		d.log.Warnw(context.Background(), "graph history forgot the oldest removed connection it kept the history of, and cannot offer to clear it from its row any more",
			"pluginID", one.Plugin, "connectionID", one.Connection, "kept", graphHistoryDetailsRemoved)
	}
	d.forgetRemovedLocked(gone)
	return true
}

// forgetRemovedLocked takes removed connections out of the record: the mark that they were removed, the pairs they kept of histories, and their place in the
// clearings that were chosen for them, which no window lists them for any more.
func (d *GraphHistoryDetailsRecord) forgetRemovedLocked(gone []detailsCover) {
	for _, cover := range gone {
		delete(d.removed, cover)
	}
	for history := range d.histories {
		if slices.Contains(gone, detailsCover{Plugin: history.Plugin, Connection: history.Connection}) {
			delete(d.histories, history)
		}
	}
	for _, held := range d.clears {
		if slices.ContainsFunc(held.Covers, func(cover detailsCover) bool { return slices.Contains(gone, cover) }) {
			held.Covers = slices.DeleteFunc(slices.Clone(held.Covers), func(cover detailsCover) bool { return slices.Contains(gone, cover) })
		}
	}
}

// forgetRemovedBefore forgets the connections that were removed before the instant, and says which. What a connection recorded ended no later than the
// connection was removed, so when the retention has deleted everything that ended before the instant nothing of it is left to clear. A connection whose
// histories are being cleared is left to the clearing, which forgets the ones it leaves with nothing.
func (d *GraphHistoryDetailsRecord) forgetRemovedBefore(cutoff graphhistory.Instant) []detailsCover {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.unlock()
	var gone []detailsCover
	for cover, one := range d.removed {
		if instantMicros(one.At) >= instantMicros(cutoff) || slices.ContainsFunc(d.historiesOfLocked(cover), d.clearingLocked) {
			continue
		}
		gone = append(gone, cover)
	}
	if len(gone) == 0 {
		return nil
	}
	slices.SortFunc(gone, compareCovers)
	d.forgetRemovedLocked(gone)
	d.saveQuietLocked()
	return gone
}
