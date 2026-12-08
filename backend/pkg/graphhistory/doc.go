// Package graphhistory is the seam between the host and a graph history: a record of how the resources of a
// connection, and the relationships between them, change over time. The host speaks to it in its own terms, and an
// implementation, which may live in another module and be linked into some builds only, answers.
//
// A [Backend] has three parts. The [Sink] takes what the host's ingest observes: environments, and for each
// population (an environment, a resource type and a scope) snapshots, changes and resets. The [Reader] answers the reads
// of the windows: the history of one resource, the neighbourhood of a resource at an instant, the resources of a type
// whose names begin with a prefix (and, when asked, those of them that are gone), the changes of a window, the coverage of
// a connection, one bounded statement and a catalog. [Maintenance] keeps the history within the age and the size the
// person chose, one paced step at a time. The host has no other way in.
//
// # What the host guarantees, and what it asks
//
// Every read but Info carries an allow list, computed by the host from the caller's permissions at the time of the
// call, and an implementation reads nothing outside it. An empty list admits nothing; [ValidateAllow] refuses it, so
// that an implementation never hands an empty list to a backend that reads one as unrestricted. Every read carries a
// context with a deadline, and requests are held to the bounds in this package before they arrive.
//
// Every result says how far to trust it: [Coverage] names the populations that were not observed, and says when the
// read reaches before the history starts, and [Truncation] says which bound cut the answer. Unknown is never drawn
// as unchanged. A node's [NodeState] says whether a resource still exists, so that a view never offers a live
// link to a resource that is gone.
//
// Instants cross the Wails binding as strings of decimal microseconds ([Instant]); a count that a JavaScript number
// could round never reaches the page as a number.
//
// A resource is named by [Ref]: its environment, type, scope key ([ScopeKey]) and name. It carries no plugin, route
// or authority, because those belong to a connection and the history outlives connections. The host translates
// between its addresses and a Ref, and re-admits every resource a read returns before it shows it.
//
// # What a version holds
//
// A version of a resource holds its incarnation, its labels and its attributes, and a revision and times as evidence. The
// host decides what of those it records from what the plugin of the resource declares, so an implementation holds what it
// is given and never asks. A label is held with its value, or by its key alone when the host withholds the value
// ([Upsert.WithheldLabels]): a key that is withheld is not a label that is absent, and is not a label with an empty value.
// The value of a label holds no control character (U+0000 to U+001F, U+007F; see [ValidLabelValue]): such a value is not
// text a person reads in a history, an implementation may reserve such values for itself, and the host withholds the
// value of a label that has one. A resource whose plugin declares it sensitive arrives with no label and no attribute.
//
// A fact the plugin declares as last known arrives in the attributes of the versions that other changes open, with the
// value it had then. While the host goes on observing a type, a change of such facts alone is not sent, so it opens no
// version. The first listing after the host starts observing the type again (after a restart of the application, a
// reconnect of the connection, recording turned off and on, or a change of the plugin's catalog) sends the values they
// have then, and the history opens a version for each resource whose only difference from its live version is one of
// them. An implementation opens a version when the content it is given differs from the live version's.
//
// # When a change happened
//
// A version and a change carry the instant at which the history noticed them. While the host watches a population, that is
// when they happened, to within the delay of the source. A change that the host learns only at the first complete listing
// after a period in which the population was not observed (the application was closed, the connection was lost, recording
// was turned off) happened at some instant of that gap, and the history notices it when the listing ends the gap. The entry
// says so: [Version.FromGap], [Version.ToGap], [NodeChange.AtGap] and [LinkChange.AtGap] hold the start of the gap, the last
// instant at which the population was observed before it, and the change happened after it and no later than the instant of
// the entry. An entry without one was seen as it happened, or was noticed at the first listing of its population, which
// ends no gap. The history reads the gaps of the populations of a page within the bounds of the read of the page, and a
// result that left some unread says so with [CauseScan]: an entry without a gap is then not known to have been seen as it
// happened.
//
// # What is gone
//
// A find reads the resources that exist at an instant, and can read, with them, those that had existed and did not
// ([FindQuery.IncludeRemoved]): each is returned as its last state, with [Match.Removed] set, [Match.RemovedAt] the instant
// that state ended and [Match.RemovedGap] the start of the gap it ended in, as a version says it ([Version.ToGap]). Whether a
// resource existed at the instant that was read ([Match.Removed]) is not whether it exists now ([Match.State]): the
// documentation of [Match] says what each combination means. The history holds only what its retention keeps, so such a
// find is complete only for the resources that were removed since the history start, and says so with
// [Coverage.BeforeHistoryStart] once the retention has deleted history. It must consider every resource of its scope, so a
// broad one meets the bound on its work: its page is then short, or empty, and has a cursor, and the caller continues from it.
//
// # Building an implementation
//
// An implementation is a package of its own, which imports this one and nothing else of the host:
//
//	go list -deps github.com/omniviewdev/omniview/backend/pkg/graphhistory
//
// lists the standard library and no other module, so a module that imports it compiles a few packages and needs the
// host's module only for this directory. The implementation satisfies [Backend], is opened from a [Config], and is tested
// against these interfaces without the host: a test builds the Config with a temporary directory and a logger of its
// own.
//
// The rules of each interface are in its documentation. Three apply to all: an implementation returns the errors of
// this package and puts nothing in their text that a person should not read; it logs the class of an error and never its
// text; and it opens its files when it first needs one, never when it is opened or asked for Info.
package graphhistory
