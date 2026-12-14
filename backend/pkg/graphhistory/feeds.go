package graphhistory

import (
	"fmt"
	"slices"
)

// PopulationChangesQuery asks what changed in populations in a window: the feed that a watch reads, in place of the changes around one resource.
//
// The scope of the read is the resources of Populations. The result is a [ChangesResult] of the window, in order of time and a page at a time, and holds
// the changes of every resource of those populations, the relationships that those resources hold, and the keys that they carry. A relationship belongs
// to the population of the resource that holds it, as its gap marks do ([LinkChange.AtGap]): it is held by its Source, and is in the feed when
// its Source is, whichever population its target is of, provided the allow list holds both ends. It holds no link that keys made: such a link
// is made when it is read, and a change of keys is told as a change of the resource that carries them, in the feed of its population and in
// [Reader.KeyChanges]. A resource is outside the feed when its population is not among Populations, whatever Allow says.
//
// The window is the one of [ChangesQuery]: From is exclusive, To inclusive, and an empty From is the start of the history. An empty To is fixed by the first page:
// the page that has no cursor ends the window at its own Settled, when it says one, and the Next that it gives carries that instant, so that every page that follows ends
// the window at the same instant. A change that commits late, stamped before the place the pages have reached (a frame that was held back for economy, for coalescing or
// for another reason, and is written after a frame stamped later), is then in the window that follows and is not skipped by the one that is being read, which reading
// now again on every page would do. A page holds at most Limit entries, nodes, links and keys together, and following Next to the last page holds every change of the
// window once. A window that ends at the Settled of one answer and begins where the window before it ended misses nothing and repeats nothing: every change of the
// populations at an instant at or before the Settled of an answer is in it, and a change at an instant is in one window and not in the one that follows. The
// window that follows one that had no end of its own begins at the Settled of the first page of that one, which is the end the pages fixed.
type PopulationChangesQuery struct {
	// Populations are the populations to read, at least one and at most MaxAllow, each within Allow: one that the list does not hold is
	// [ErrNotFound], as a root it leaves out is. A population named twice is read once.
	Populations []Population `json:"populations"`
	// From is the start of the window, exclusive, and To its end, inclusive. An empty To is the Settled of the first page, which the cursor carries to the pages that follow.
	From Instant `json:"from"`
	To   Instant `json:"to"`
	// Limit is the page size, nodes, links and keys together: DefaultChangeEntries when zero, at most MaxChangeEntries.
	Limit int `json:"limit"`
	// Cursor continues a result: the Next of the page before it. A cursor is only good for the window and the populations that gave it, and it carries the end that the first page fixed.
	Cursor string `json:"cursor"`
	// Allow is what the caller may read. A resource outside it is not in the feed, and a relationship is in it only when both of its ends are
	// resources it holds.
	Allow []Population `json:"allow"`
}

// Validate refuses a query that no implementation can serve: no population, more than MaxAllow, one that is not valid, a window that does not start
// before it ends, a page that is over the bound, a cursor that is not text, or an allow list that is not valid. That the populations are within the list is
// for the implementation to say.
func (q PopulationChangesQuery) Validate() error {
	if len(q.Populations) == 0 || len(q.Populations) > MaxAllow {
		return fmt.Errorf("%w: a feed reads from one to %d populations", ErrInvalid, MaxAllow)
	}
	for _, population := range q.Populations {
		if err := population.Validate(); err != nil {
			return err
		}
	}
	return validFeed(q.From, q.To, q.Limit, MaxChangeEntries, q.Cursor, q.Allow)
}

// validFeed refuses the window, the page size, the cursor and the allow list of a feed that break the bounds.
func validFeed(from, to Instant, limit, ceiling int, cursor string, allow []Population) error {
	start, err := from.Micros()
	if err != nil {
		return err
	}
	end, err := to.Micros()
	if err != nil {
		return err
	}
	if start != 0 && end != 0 && start >= end {
		return fmt.Errorf("%w: a window must start before it ends", ErrInvalid)
	}
	if limit < 0 || limit > ceiling || !validActionCursor(cursor) {
		return fmt.Errorf("%w: a page is at most %d entries and its cursor is one a read gave", ErrInvalid, ceiling)
	}
	return ValidateAllow(allow)
}

// KeyChangesQuery asks which keys began or ended in a window, in the resources the allow list holds: the feed that wakes a watch on a link when a
// resource of another plugin gains or loses a key that the link was, or would be, made of.
//
// The scope of the read is every resource that Allow admits, in every environment and population, narrowed to the kinds of key that Kinds names. The result
// is in order of time and a page at a time, with the window of [ChangesQuery]: From is exclusive, To inclusive, an empty From is the start of the history, and an empty To
// is fixed by the first page at its Settled, which the cursor carries, as [PopulationChangesQuery] says of a feed of populations. Following Next to the last page holds every
// change of the window once. A page may be short: to find the keys of the kinds it names the read looks at the changes of keys of the window, of every kind, and looks at no
// more of them than the bound on its work allows, so a read of a kind that few resources carry may reach the bound before the page is full. Such a page holds what it found,
// which may be nothing, names [CauseScan], and has a Next that goes on after the last change it looked at; the caller goes on from it, page after page, until it is empty,
// and never takes a short page, or an empty one, for the end of the list. The read never tells a key of a resource that
// the list leaves out, so a watch learns of a resource it may not read only by the link that it may read, and never by the key.
type KeyChangesQuery struct {
	// Kinds limits the read to keys of these kinds, whether they are held or referred to, at most MaxKeyKinds. Empty reads every kind.
	Kinds []string `json:"kinds"`
	// From is the start of the window, exclusive, and To its end, inclusive. An empty To is the Settled of the first page, which the cursor carries to the pages that follow.
	From Instant `json:"from"`
	To   Instant `json:"to"`
	// Limit is the page size: DefaultChangeEntries when zero, at most MaxChangeEntries.
	Limit int `json:"limit"`
	// Cursor continues a result: the Next of the page before it. It carries the end that the first page fixed.
	Cursor string `json:"cursor"`
	// Allow is what the caller may read.
	Allow []Population `json:"allow"`
}

// Validate refuses a query that no implementation can serve: more than MaxKeyKinds kinds or a kind that is not valid text, a window that does not start
// before it ends, a page that is over the bound, a cursor that is not text, or an allow list that is not valid.
func (q KeyChangesQuery) Validate() error {
	if len(q.Kinds) > MaxKeyKinds || slices.ContainsFunc(q.Kinds, func(kind string) bool { return kind == "" || !ValidText(kind) }) {
		return fmt.Errorf("%w: a read of key changes names at most %d kinds of key, each valid text", ErrInvalid, MaxKeyKinds)
	}
	return validFeed(q.From, q.To, q.Limit, MaxChangeEntries, q.Cursor, q.Allow)
}

// KeyChangesResult is a page of the keys that began or ended, in order of time.
type KeyChangesResult struct {
	Keys []KeyChange `json:"keys"`
	// Next is the cursor of the next page, empty when this is the last. A page that holds fewer keys than its limit, or none, may still have one: see [CauseScan].
	Next string `json:"next"`
	// Coverage tells how far to trust the answer, as that of a read of changes does: it depends on every population that Allow holds, and not on those of the keys it returns,
	// because the feed reads them all. A population that was not observed in the window, or whose history expired, may have lost a change of keys that nothing can tell, whether
	// or not a key of it is returned.
	Coverage Coverage `json:"coverage"`
	// Truncation names [CauseRows] when the page limit cut the answer, and [CauseScan] when the bound on the work of the page ended it before it was full.
	Truncation Truncation `json:"truncation"`
	// Settled is the instant up to which this answer is complete for the populations of Allow: see "What an answer is complete up
	// to" in the package documentation. Empty when the implementation cannot say.
	Settled Instant `json:"settled,omitempty"`
}
