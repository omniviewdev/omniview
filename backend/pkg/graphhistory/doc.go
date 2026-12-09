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
// What a caller may read is what its own connection observes now. Connections of one plugin to one system share an environment, and
// so one history, but they may not share what they can read. The host puts a population in the list only while a source of the
// connection itself holds an accepted listing of exactly that population that was whole when it was taken and has stayed whole (a
// session that says later that it lists only part of the type ends it), and follows it; it leaves out a population that is starting,
// stopped, failed, awaiting a listing that was asked for again, or planned from a catalog that has since changed, and, for a type
// that is written scope by scope, every scope the connection did not list. A resource outside the list does not exist for the read:
// a resource is not found, a node or a link whose far end is outside the list is not returned, a population outside it is not
// counted and is not named as unobserved, and a coverage that discovers names only populations of the list.
//
// Reach is by population, and not by time or by author. Inside the populations of its list a connection reads everything the
// history holds of them, whichever connection recorded it and however long ago: a credential that can list a population today reads
// its whole recorded past. What the host writes is never narrowed to what one connection reads.
//
// The host does not rest on an implementation to keep to the list for what it can check of an answer. The resource a call is about
// is refused before the history is asked when it is outside the list, a neighbourhood answers with its root first, and the
// resources and populations that an answer names, and the types that a catalog counts, are held to the list
// ([StatementResult.ValidateWithin] for a statement, which also refuses an envelope that names a member twice or in two spellings):
// an answer that names one outside it is refused as the fault of the implementation and never shown. What it cannot check rests on
// the implementation: the text, numbers and JSON of the cells of a statement, its explain output and notices, and what a catalog
// counts of relationships and label keys.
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
// # Where the history of a population starts
//
// A population is first observed when its first complete listing ends, and that instant, [PopulationCoverage.FirstObserved], is
// the start of its history. Before it the history holds nothing of the population, and that is not a gap: nothing was lost, there
// was nothing yet to observe. A [Gap] is time after the first observation in which the population was not observed. The
// environment has a start of its own, the earliest instant the history answers for it, and a population that was first observed
// later begins later. A read that reaches before the first observation of a population its answer depends on holds nothing of that
// population from the time before, says so with [Coverage.BeforeHistoryStart], and names as [Coverage.HistoryStart] the latest of
// the start of the environment and of the first observations it reached back before: the first instant from which every population
// the answer depends on has a history. The time before the history of a population is never taken for a gap, so it does not set
// [Coverage.Partial] and does not list the population in [Coverage.Unobserved].
//
// # What a resource is that only a relationship names
//
// A relationship names a resource at its far end, so a neighbourhood can hold a resource of which the history has no state at the
// instant that was read: it was never listed, or not yet. Such a node is [Node.Unresolved]. It stands for a name and nothing else:
// it has no incarnation and no state, and a view draws it as a resource that a relationship refers to and the history has not
// recorded, never as one that existed. [Node.State] still says how the name stands now: live when something of that name exists
// now, removed when nothing does, and never historical, since there is no earlier state to compare with. [Node] sets out every
// combination.
//
// The reads of one resource agree on the rest. A neighbourhood of the state now and one of the instant now are the same read: a
// resource with nothing live is removed in both. A root with no version at the instant is answered in two ways only: as the last
// state it had, when it was removed before the instant (with State removed, or historical when its name is another object now), or
// as an unresolved node, when a relationship names it at the instant. For any other root the answer holds no node, and its
// coverage says why: the instant lies before the history of its population, or the population was not observed then.
//
// # What a statement answers
//
// A statement is the one read whose answer the host does not build: the implementation runs the text a person wrote and returns the
// result as one JSON envelope ([StatementResult]) that the window reads. The host checks the envelope with [StatementResult.ValidateWithin]
// (the rules of [StatementResult.Validate], and that every resource and population it names is in the allow list: a node and an end of
// a relationship with no reference, or one outside the list, is refused as the fault of the implementation) and passes it on. It
// translates nothing in it and never learns how an implementation keeps what it holds, so every statement of the
// envelope is in the terms of this package and none in the terms of a storage. Where an implementation keeps something in a form of its
// own, translating it is its duty, and the envelope says:
//
//   - A relationship as the host declared it: its name in "type" ([Edge.Relationship]), its label in "label" ([Edge.Label], text with
//     no control character) and its sense in "inverse" ([Edge.Inverse]), true when the relationship reads from "dst" to "src". Neither
//     the name nor the label carries the sense. An implementation that presents every edge in the sense it reads in says "inverse" for
//     none.
//   - A label whose value the host does not record ([Upsert.WithheldLabels]) as the cell {"withheld": true}, and as a key of
//     "withheld_labels" of its node. Never as a value of "labels", and never as a text: it is a label recorded by name only.
//   - The value of a label that the host records as text with no control character ([ValidLabelValue]).
//
// The envelope, of version [StatementEnvelopeVersion]:
//
//	{
//	  "version": 1,
//	  "columns": [{"name": "p.name", "type": "string"}, {"name": "p", "type": "node"}],
//	  "rows":    [[{"string": "web-1"}, {"node": 0}]],
//	  "graph":   {"nodes": [<node>...], "edges": [<edge>...]},
//	  "meta":    {...}
//	}
//
// A column has a name and a type ([ColumnAny] and the others). A row has a cell for each column. A cell is null, or an object with
// one member whose name says the type of its value: {"string": "text"}, {"int": 3} (a number, or a decimal string above 2^53-1),
// {"float": 1.5}, {"bool": true}, {"time": "2026-11-17T02:14:00.000000Z"} (an instant in UTC, with six fractional digits),
// {"json": {...}}, {"list": [<cell>...]}, {"map": {"key": <cell>}}, {"node": 0} and {"edge": 1} (positions in the nodes and the edges
// of the graph), {"path": {"nodes": [0, 2], "edges": [1]}}, and {"withheld": true}.
//
// The graph holds every node and edge the rows name, once. A node has "ref" ({"env", "kind", "scope", "name"}: the environment, the
// type, the scope key and the name of the resource, as [Ref] has them), "valid_from" and "valid_to" (instants, the second absent while
// the state is current), "labels" (the labels whose values are recorded), "withheld_labels" (the keys of the labels recorded by name
// only) and "attrs". A node with no "valid_from" is a node that the history holds no state of at the instant, which a relationship
// names: the node of a neighbourhood that is [Node.Unresolved]. An edge has "src" and "dst" (the ids of its nodes) and "src_ref" and
// "dst_ref" (their refs), "type", "label", "inverse", "valid_from" and "valid_to". An edge reads from "src" to "dst" unless
// "inverse" is true.
//
// An instant of a node or an edge may be only a bound. The history notices a change that happened while nobody observed at the first
// listing after the gap, and its true time lies in the gap ([Version.FromGap]). So a node and an edge may carry "valid_from_gap" and
// "valid_to_gap": each is an instant with the meaning of [Version.FromGap] and [Version.ToGap] for the "valid_from" and "valid_to"
// beside it. It is the start of the gap that instant fell in, the last instant at which the population was observed before it, so
// that the state began (or ended) some time after it and no later than the instant it qualifies. The member is absent when the
// history saw the instant as it happened, when it noticed it at the first listing of its population (which ends no gap), and when the
// state has not ended. An edge is marked by the gaps of the population of the resource that holds it, the one "src_ref" names
// ([LinkChange.AtGap]). The host checks what can be checked ([StatementResult.Validate]): that these instants are canonical, that a
// gap qualifies an instant that is given, and that it starts no later than that instant. It cannot check that a mark is true.
//
// An implementation marks what its evidence shows, and says when the evidence was cut: it reads the gaps of the populations of the
// answer within a bound, as a read of a page does. When it did not read them all it names "scan" in "truncated" and in "cuts", marks
// the instants it found to be bounds, and an instant without a mark is then not known to have been seen as it happened. An
// implementation never marks an instant it does not know to be a bound, and never gives a gap it did not read.
//
// A cell that is a bare instant ({"time": ...}, in a column of type [ColumnTimestamp], or in a list or a map), such as the cell a
// statement gives for "RETURN n.valid_from", has no member for the mark. [ColumnTimestamp] is the type of every column of instants
// and says nothing of one cell, so the answer has no other type for it: when a cell of a row holds an instant that is the
// "valid_from" or "valid_to" of a state and is only a bound, "meta.bounded_instants" is true, and it is the one thing a window can say
// of such a cell. It does not mean the graph holds a mark: nodes and edges carry their own. It is absent or false when no cell is
// known to hold a bound, which is not known to hold none while "scan" is named. An instant that is a fact of the resource (a
// timestamp attribute) is exact, and sets nothing.
//
// The meta says how far to trust the answer, in terms that do not need the implementation's words: "as_of" (the instant the answer is
// as of, which is the time of the statement when "live" is true), "live", "complete", "truncated" (the bounds that cut it, as names:
// "depth", "nodes", "edges", "fan_out", "rows", "scan"), "cuts" (each bound that stopped an operation: "op", "causes", "effect", which
// is "incomplete" or "bound", and "note"), "limit_reached" (the statement's own LIMIT withheld rows), "partial" and "unobserved" (the
// populations that were not observed, each {"env", "kind", "scope"}, with "unobserved_total"), "budgets" ("max_rows", and others),
// "bounded_instants" (true when a cell of a row holds an instant that is only a bound, as above) and "notices" (sentences, which a
// window does not draw). A reader ignores a member it does not know.
//
// The instant of a statement is a parameter of the request, [StatementQuery.At], so that the text stays as the person wrote it. The
// meta says which instant applied.
//
// # What an answer is complete up to
//
// Every answer says, in Settled, the instant up to which it is complete for the populations of the Allow list of its call: every frame
// the sink was given for any of those populations and stamped at or before that instant had been committed, or dropped as [EventRelist]
// tells, before the answer was read. So the answer holds, for those populations, everything that was recorded as having happened up to
// Settled, and nothing recorded later can add to what happened at or before it: a read of an instant at or before Settled is final
// (until the history is redacted, expired or cleared), and a read of a later instant may still change when the frames the sink holds
// are written. An implementation takes the instant before it begins to read, never after: an instant taken after the read began would
// vouch for commits the read did not see.
//
// It is the least over the populations of the list and over those alone. A population holds it back only while the sink holds a frame
// of it that is not committed yet, and then to just before that frame's stamp; a frame held back for a population outside the list
// never holds it back, and it says nothing of such a population, which is how it stays inside what the caller may read: it belongs to
// one answer and is never told to anyone else. With no frame of the list waiting, it is not before the stamp of the last frame given
// to any of its populations. For one list it never goes back from one call to the next, and it is never later than [Sink.Clock] was
// when it was taken; two answers with different lists say nothing of each other, so a window that takes it from an answer whose list
// was another treats it as a new beginning. Empty means that the implementation cannot say, and a window then claims nothing of how
// complete the answer is.
//
// A window may draw a view of now as complete up to it, read the changes after it and keep what two answers both return once, take a
// read of an instant at or before it as final, and keep reading (on [EventCommitted]) for as long as the instant it shows is later than
// the Settled of what it holds. It must not read it as the clock: how far behind the clock it is says how long the sink holds changes.
//
// # When the history changed, and how promptly it is written
//
// [EventCommitted] tells the host that frames were committed, and which populations they changed, without an instant, at least once
// and in no order: the rules are those of the constant. The host turns it into one signal for each connection that observes a named
// population, and the window reads again. It is the only way a window learns of a change that no call of its own made, so an
// implementation that never sends it leaves every window showing what it read last.
//
// [Promptness] is how soon the sink commits what the host reports: [PromptnessLive], the default, as soon as it can, or
// [PromptnessEconomy], holding changes and writing the last state of what changed. It is one setting for every population, set with
// [Sink.SetPromptness] at any time (the host sets it when it opens the history and whenever the person changes it) and reported in
// [Info.Promptness], so that how finely a resource was recorded never depends on who was looking at it.
//
// A sink built against a seam without these three has no SetPromptness, and so does not compile where it becomes a [Backend]: the
// one place it fails is the opener that [Provide] is given. The package graphhistorytest holds a test for each rule of the commit event,
// of the instant an answer is complete up to and of the promptness, which an implementation runs against itself.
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
