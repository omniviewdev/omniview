// Package graphhistory is the seam between the host and a graph history: a record of how the resources of a
// connection, and the relationships between them, change over time. The host speaks to it in its own terms, and an
// implementation, which may live in another module and be linked into some builds only, answers.
//
// A [Backend] has three parts. The [Sink] takes what the host's ingest observes: environments, and for each
// population (an environment, a resource type and a scope) snapshots, changes and resets, with the keys that resources carry and the rules that join
// keys into links. The [Reader] answers the reads
// of the windows: the history of one resource, the neighbourhood of a resource at an instant, the shortest path between two resources, the resources
// that hold a key, carry labels or have a name (and, when asked, those of them that are gone), counts of populations and walks, the first hop of
// several roots at once, the changes of a window around one resource or in
// populations, what differs between two instants, the keys that began or ended, the action runs of populations, the coverage of
// a connection, one bounded statement and a catalog. [Maintenance] keeps the history within the age the person chose, one paced step at a time, and
// within the size that each environment is capped to. The host has no other way in.
//
// # What the host guarantees, and what it asks
//
// Every read but Info carries an allow list, computed by the host from the caller's permissions at the time of the
// call, and an implementation reads nothing outside it except for the key matches described by [NeighbourhoodQuery.Beyond].
// An empty list admits nothing; [ValidateAllow] refuses it, so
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
// counted and is not named as unobserved, and a coverage that discovers names only populations of the list. The start of the history that an answer tells, and whether
// it reaches before it, are those of the populations of the list as well: a population outside it that began recording later moves neither.
//
// Reach is by population, and not by time or by author. Inside the populations of its list a connection reads everything the
// history holds of them, whichever connection recorded it and however long ago: a credential that can list a population today reads
// its whole recorded past. What the host writes is never narrowed to what one connection reads.
//
// The host does not rest on an implementation to keep to the list for what it can check of an answer. The resource a call is about
// is refused before the history is asked when it is outside the list, a neighbourhood answers with its root first, and the
// resources and populations that an answer names, and the types that a catalog counts, are held to the list
// ([StatementResult.ValidateWithin] for a statement, which also refuses an envelope that names a member twice, or names a member that the host reads in another case than
// this package writes it: the names are exact, see [EnvelopeObject.MisspellsMember]):
// an answer that names one outside it is refused as the fault of the implementation and never shown. What it cannot check rests on
// the implementation: the text, numbers and JSON of the cells of a statement and its explain output, and what a catalog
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
// # What an edge holds
//
// An edge holds its relationship, its label, its sense and its target, and the attributes that the host chose to record of it ([Edge.Attributes]): the facts of the derived link that the
// relationship came from, at most [MaxEdgeAttributeFacts] of them and [MaxEdgeAttributesBytes] bytes. They are part of what makes the edge that edge, as its sense is, so that a change of them ends
// the edge and begins another, and two edges of one resource that differ in nothing else are two. They are compared as they were sent, byte for byte. A neighbourhood, a linked read and a path return
// them with each [Link], and the changes, diffs and feeds that tell an edge tell none of them: those are slim, and tell a change of attributes as an edge that ended and one that began. A link that keys
// made has none. The host sends none for a resource whose plugin declares it sensitive, none for an edge to a resource of a sensitive type, and none of a fact that looks like a credential; the history decides nothing
// of what an attribute says, and a name needs no catalog.
//
// An edge holds from one to [MaxEdgeAttributeFacts] facts, and a fact is a string, a number, a boolean, a list of strings or a map of strings to strings: null and every other shape are not valid, nor is a list or a map
// of more than [MaxEdgeFactItems], a text of more than [MaxEdgeFactTextBytes] bytes, a text that holds a control character or a character that sets the direction of text, or a name repeated at any level
// ([ValidateEdgeAttributes] is the one statement of it). Edges that differ in their attributes alone are listed in the order of the bytes of their attributes after the order of the read for the rest of the edge, a read
// that lists one link for a neighbour (a linked read, a path) lists the first of them, and a count counts each. The bytes of the attributes count against the cap of the environment, and the graph of a statement
// tells none of them. The attributes of an edge are details of its holder: [Maintenance.Redact] clears them, the edge and its interval stay, and two edges that differed in them alone are not merged by it.
//
// A history says that it holds attributes in [Info.EdgeAttributes]. A history that does not say so is sent none, and the host tells none of what it returns, so that a history built before the attributes of an edge
// neither takes two edges that differ in them for one nor returns an edge with fewer facts than it was recorded with.
//
// # Projecting facts and counting without listing
//
// A neighbourhood, a find and a [LinkedQuery] return only the facts their Attributes name. History returns the whole
// recorded projection unless the query names facts, and then projects each version separately. Names select literal
// members of the recorded object, not paths into it. Repeating a name selects one fact. A requested projection
// with no matching facts is an empty object, including on an unresolved node.
// In particular the host sends no facts for a sensitive type; the history neither decides sensitivity nor fills in a
// missing value. The state returned determines the facts, not what the resource holds now.
//
// [HistoryQuery.CountOnly] counts versions overlapping its window, not pages or changes. [CountQuery] counts live
// resources separately for each population the host names. Omit exact zero rows but judge the observation of
// every requested population, including those never recorded. [TallyQuery] counts distinct neighbours without
// listing them, by relationship, direction, sense and far type, and optionally by the recorded bytes of a fact.
// [LinkedQuery] counts and lists the first hop of up to [MaxLinkedRoots] roots at one instant. Both walks count
// unresolved neighbours, which have no facts. A hidden root or one without state at that instant gives [ErrNotFound]
// for a tally and Found false in its own position in a linked read. Judge coverage over the populations of found
// roots and counted neighbours only. A list limit on one root affects neither its count nor another root.
//
// Apply the allow list before expansion, grouping or any limit. A tally crosses no key link, a linked read crosses
// them only with [LinkedQuery.Links], and neither reports a hidden match. Result bounds are [MaxCount], or [MaxTally] for an attribute breakdown or a deeper walk. A further
// match, or a scan stopped by [MaxCountScan] steps of work across a read, sets [Count.AtLeast] and [CauseScan].
// A cut count can therefore be below the result bound, even zero. Never use a neighbourhood's node or fan-out
// cap to count. Coverage and Settled qualify these answers just as they qualify a list.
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
// A neighbourhood of the state now and one of the instant now are the same read: a resource with nothing live
// is removed in both. Only a neighbourhood can return a root with no version at the instant: as the last
// state it had, when it was removed before the instant (with State removed, or historical when its name is another object now), or
// as an unresolved node, when a relationship names it at the instant. For any other root the answer holds no node, and its
// coverage says why: the instant lies before the history of its population, or the population was not observed then.
//
// # Keys, and the links they make
//
// A resource carries keys: values that it holds ("this security group is sg-0abc") and values that it refers to ("this Ingress uses sg-0abc"), sent
// with the resource as [Upsert.Keys], the complete set each time. The history never sees two plugins name each other: a resource of one plugin
// refers to a value, and the history joins it to the resource of another plugin, in another environment, that holds it. The host tells the history how, with
// [Sink.SetKeyLinkRules]: a link is made only by a rule, and the rule says the sense and the strength of the link. A rule joins keys in one of three ways ([KeyJoin]). A rule of
// references ([JoinReference]) joins a reference, by the kind of the key and the relationship of the reference, to the holders of its value. A rule of holders ([JoinHolders])
// says that two resources that hold one value of an exclusive kind are one thing seen from two places, and joins them in a link that reads both ways. A rule of a pair
// ([JoinPair]) says the same of two resources that hold the same value of each of two kinds that many resources hold a value of, so that neither kind joins them alone: the link
// exists only where both match, and says the second key in [LinkVia.With]. The history knows kinds as text, and the host's table says which are exclusive: a rule of holders names, in
// [KeyLinkRule.Agree], the other exclusive kinds that two holders of a value are compared on, and a set that makes one kind both exclusive and shared is refused.
//
// The history joins keys when it reads, and writes no link. It compares values byte for byte, including keyed hashes of sensitive values.
// There are no self links. A link lasts for the overlap of its keys. Split a holders link at every change of a held key of an Agree kind on
// either end and judge [Link.Conflict] separately for each piece, hiding neither resource. A pair rule gives one link per pair of resources,
// with the least shared value of each kind in byte order. Split it when the chosen evidence changes. See [KeyLinkRule].
//
// A neighbourhood, linked read, path, changes, diff or statement follows declared edges alone unless Links is set. With Links, it also follows strong
// key links. Weak links are opt-in: only the host sets Weak. Otherwise they are neither walked nor reported and consume no part of any bound.
// Apply reach and strength before the cap. From each visited node, [MaxLinksPerReference] takes the first eight other holders per reference,
// per shared value of a holders rule, or per pair rule. For both the first eight and the lesser reference that holds a symmetric join, compare
// environment, type, scope key and name in ascending byte order. Only the reverse of a reference, from a holder to its referrers, is uncapped.
// Report [CauseFanOut] and [LinkCut] by rule, counting distinct visible holders left out at either end of a window once. Looking beyond the last
// level to check depth reports no such cut.
//
// Only the host sets [NeighbourhoodQuery.Beyond], after reach. Each visible [Node] lists each distinct combination once: kind, rule, strength,
// environment and type of the far end; no value, name or count. These [BeyondLink]s are key matches, never declared edges or steps of the walk.
// Without Beyond a holder outside the list changes nothing in the answer, including the links, cuts and [Coverage.Dangling]. The latter counts
// references with no matching holder per rule; only with Beyond does a holder outside the list resolve a reference.
//
// A walk follows a key link in its sense and returns it with [Link.Via]. A statement follows it in the direction it is held in, as a pattern
// follows an edge, and its answer says the sense and what joined the ends
// (see "What a statement answers"). A link may join a resource to one of any environment that Allow holds, and a key that expired with the history of one of them
// makes no link, so a neighbourhood, a path, changes or a diff that crosses links depends on the start of the history of every environment that Allow holds, and not on
// its root's alone: it says [Coverage.BeforeHistoryStart] when its instant lies before the latest of those starts, whether or not a resource of that environment is
// returned, names it as [Coverage.HistoryStart], and tells the start of no environment that Allow leaves out. A key is not a part of a
// version: a change of keys alone opens no version, and is told as a [KeyChange], in the changes of the resource that carries it, in the feed of its
// population and in [Reader.KeyChanges]. A resource is found by a key it carries with [FindQuery.Key], across environments. The rules that join keys are kept
// with the history, as the cap of an environment is: see [Sink.SetKeyLinkRules].
//
// # Paths, differences and feeds
//
// [Reader.Path] is the shortest chain of relationships between two resources at an instant, each crossed in its sense or either way, in at most
// [MaxPathHops] steps. [Reader.Diff] is the net of the changes of a resource and its neighbours between two instants: what exists at one and not at the
// other, and what exists at both in another form, and nothing that came and went between them. [Reader.PopulationChanges] is the changes of whole populations
// in a window, in pages that hold every change of the window once, whichever resource or relationship or key it was of: the read that a watch makes when
// [EventCommitted] names a population. [Reader.PopulationActionRuns] is the same for action runs, in a cursor of its own, windowed and ordered by the instant the sink
// recorded each run ([ActionRun.Recorded]), which is the clock that the changes are stamped with and not the host's time of finishing, so that the changes and the runs
// of a window can be merged by instant and the two feeds of one window tile. A run that was kept from before the sink stamped runs takes its Finished for the stamp when
// the history is opened, below every stamp given after (see [ActionRun.Recorded]). A window is after its start and up to its end in every one of them, so that the window that begins where
// another ended misses nothing and repeats nothing. A window that has no end of its own is fixed by its first page, in the feed of runs as in every other: it ends at the
// Settled of that page, and the cursor carries the instant, so that a change that commits late, stamped before the place the pages have reached, and a run that is recorded
// while the pages are read, are in the window that follows, and no page of the one that is being read skips them or tells them again (see [PopulationChangesQuery]).
//
// # How large an environment may grow
//
// An environment may be given a cap ([Maintenance.SetCap]), a number of bytes that its history may hold, and [Info.Environments] says what each holds against
// it. At the cap the oldest history of the environment expires first, and nothing else gives way: a write is never refused, delayed or dropped for the
// cap, the live state is never deleted for it, and the cap touches no other environment. An environment whose live state alone is over its cap says so. The history
// does it by itself, tells the windows with [EventCommitted] as an expiry does, and says in the answers to reads that the history now starts later. The cap is
// kept with the history, and survives Close and the opening of the history again. It counts the recorded graph of the environment ([EnvironmentUsage.UsedBytes]), and
// not its action runs, which have a journal and an age of their own, nor the coverage of its populations, which an expiry keeps.
//
// The size of the history is the history's, one environment at a time: the host gives it the size the person allows each environment, as the cap of that environment, and measures and
// expires nothing for it. The host asks [Maintenance.Expire] for a horizon by age alone, so the cap of an environment is the only thing that expires its history for its size, and no environment
// loses history to the size of another. [Info.Environments], like [Info.Horizons], lists an environment only while the history holds it for a read, which it does not while a pass of
// [Maintenance.Clear] clears it, and the host tells a connection the usage of the environments it reads, as it tells its horizon, only while the connection reaches a population of them.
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
//     no control character) and its sense in "sense" ([Edge.Sense]): "forward" when the relationship reads from "src" to "dst", "inverse" when
//     it reads from "dst" to "src", and "symmetric" when it reads both ways, so that neither end is the one it reads from. "inverse" says it too as a
//     bool, true exactly when the sense is "inverse", and a reader that knows no third value takes a symmetric relationship for one that reads from "src" to "dst". An
//     envelope that leaves "sense" out says it by "inverse" alone, and one that gives both is refused when they disagree ([StatementResult.Validate]). Neither
//     the name nor the label carries the sense. An implementation that presents every edge in the sense it reads in says "forward" for the ones that read one way,
//     and "symmetric" for those that read both.
//   - A label whose value the host does not record ([Upsert.WithheldLabels]) as the cell {"withheld": true}, and as a key of
//     "withheld_labels" of its node. Never as a value of "labels", and never as a text: it is a label recorded by name only.
//   - The value of a label that the host records as text with no control character ([ValidLabelValue]).
//
// The language names no environment. A statement reads the populations of the allow list of its call, and that list is the one thing
// that selects an environment: the host narrows it to the connection that the call names, so a window selects an environment by the
// connection of its request and by nothing that a person writes. The handle of an environment is no value of the language. The rules
// that keep it so are these, and the package graphhistorytest holds an implementation to each of them:
//
//   - A statement that writes "env" as a property of a node (in a pattern, a condition, a projection or an ordering), as a key of a
//     pattern or of a map that it passes, as an option or an argument of a procedure, or as a column that a procedure yields, is
//     [ErrInvalid], with a [Diagnostic] whose place is that word and no more. A parameter that is named "env" is a name like any other,
//     and no parameter is the handle of an environment: a value that is one is a text.
//   - No column, cell, line of a plan or notice of an answer holds the handle of an environment. The references of the graph and the
//     populations that were not observed name theirs, in "env", as the envelope says below: they are what the host names for the
//     caller, and no other member of an envelope holds a handle. The host holds the cells of the rows to it, and an answer whose cell is
//     a handle that it knows is not shown.
//   - A node that a pattern names, by its type, its scope and its name, is one resource. When the allow list holds a resource of
//     that type, scope and name in more than one environment, a statement that names it is refused, with a [Diagnostic] whose place is
//     the node: the statement does not say which one it means, and a call names one by narrowing its allow list to one connection. A
//     node that is named in part names no resource, and reads every one of the list that it matches. A plan reads nothing of the
//     history, and so is never refused for this.
//   - A statement that is refused, and that the implementation can say why, is refused with the code of the fault and its place, from
//     its beginning to its end ([Diagnostic]), whatever the fault is.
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
// "dst_ref" (their refs), "type", "label", "sense", "inverse", "via", "valid_from" and "valid_to". An edge reads from "src" to "dst" when its
// sense is "forward", from "dst" to "src" when it is "inverse", and both ways when it is "symmetric".
//
// A link that keys made is an edge of the graph when the statement asks for it ([StatementQuery.Links]), and a statement that does not ask follows the relationships
// that resources declared alone. Such an edge is held, as a [Link] is, by the resource that refers to the value: "src" and "src_ref" name it, "dst" and "dst_ref"
// name the resource that holds the value, whatever the sense of the rule, which "sense" and "inverse" say as they say it of a declared edge, and a pattern crosses
// it in that held direction, from "src" to "dst", as it crosses a declared edge. "via" says what joined its two ends, {"kind", "value", "rule", "strength"}: the kind and the
// value of the key, the name of the rule ([KeyLinkRule.Name]) and how sure it is ([LinkVia]), and, when a rule of a pair made the relationship, "with", {"kind", "value"}, the second
// key. It is absent on an edge that a resource declared, and the host refuses one that names no kind, value or rule, or a strength that is none, and a "with" that names no kind
// or value ([StatementResult.Validate]). A statement follows the cap on a reference as a walk does, and says it as "fan_out" in "truncated".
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
// A statement only reads. A word that writes is refused as [ErrInvalid], with no envelope, wherever it stands, after a comment too.
// The [Diagnostic] of a write has the code WRITE_CLAUSE and the place of the word, behind PROFILE too. A second statement is refused
// at the word it begins with, whatever it does. A statement that calls a procedure is refused in the same way when the query says it runs none
// ([StatementQuery.NoProcedures]). The history holds to both itself, whatever the host checked of the text before.
//
// A statement answers with the cost of its plan ([StatementResult.Cost]) as well as the envelope: what it may cost is known from its text and
// the bounds of the request before anything is read, so a request that asks to explain the statement answers with its plan and its cost and reads nothing
// of the history, and a run never exceeds the cost that an explanation gave.
//
// The meta says how far to trust the answer, in terms that do not need the implementation's words: "as_of" (the instant the answer is
// as of, which is the time of the statement when "live" is true), "live", "complete", "truncated" (the bounds that cut it, as names:
// "depth", "nodes", "edges", "fan_out", "rows", "scan"), "cuts" (each bound that stopped an operation: "op", "causes", "effect", which
// is "incomplete" or "bound", and "note"), "limit_reached" (the statement's own LIMIT withheld rows), "partial" and "unobserved" (the
// populations that were not observed, each {"env", "kind", "scope"}, with "unobserved_total"), "budgets" ("max_rows", and others),
// "bounded_instants" (true when a cell of a row holds an instant that is only a bound, as above) and "notices", which is empty or
// absent: the host refuses an answer that holds a notice ([StatementResult.Validate]), because the words of an implementation
// may name what it read, and an environment is never shown. A reader ignores a member it does not know.
//
// The instant of a statement is a parameter of the request, [StatementQuery.At], so that the text stays as the person wrote it. The
// meta says which instant applied.
//
// # What an answer is complete up to
//
// Every answer says, in Settled, the instant up to which it is complete for the populations of the Allow list of its call: every frame
// the sink was given for any of those populations and stamped at or before that instant had been committed, or dropped as [EventRelist]
// tells, and so had every action run that links a resource of one of them and was recorded ([ActionRun.Recorded]) at or before it, before the
// answer was read. So the answer holds, for those populations, everything that was recorded as having happened up to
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
// [EventCommitted] tells the host that frames were committed, and which populations they changed, at least once and in no order: the rules
// are those of the constant. It carries the instant its commit is complete up to ([Event.At]), in the clock of the history, so that a read of the changes of the
// populations it names whose window ends there holds them all. That instant belongs to the history as a whole and is not per reach: it says nothing of what any caller
// may read, and it is not the Settled of an answer, which is per call and per list. The host never forwards it to a caller, which would learn from it that
// something it may not read changed. It turns the event into one signal for each connection that observes a named population, and the window reads again, and
// ends the windows it reads at the Settled of its own answers. It is the only way a window learns of a change that no call of its own made, so an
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
