// Package graphhistory is the seam between the host and a graph history: a record of how the resources of a
// connection, and the relationships between them, change over time. The host speaks to it in its own terms, and an
// implementation, which may live in another module and be linked into some builds only, answers.
//
// A [Backend] has three parts. The [Sink] takes what the host's ingest observes: environments, and for each
// population (an environment, a resource type and a scope) snapshots, changes and resets. The [Reader] answers the reads
// of the windows: the history of one resource, the neighbourhood of a resource at an instant, the changes of a window,
// the coverage of a connection, one bounded statement and a catalog. [Maintenance] keeps the history within the age and the
// size the person chose, one paced step at a time. The host has no other way in.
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
