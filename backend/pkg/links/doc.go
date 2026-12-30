// Package links is the host's live key index: what the connections that are open say now of the keys their resources hold and refer to, kept in memory, so that the hub can join
// a resource that is recorded with one that is not (see [graphhistory.Key] and [graphhistory.KeyLinkRule]). The history joins the keys it holds when a read asks; a resource that
// is only live has no history, and the index is where its keys are.
//
// # What it holds
//
// One [Index] holds, for each connection, the resources that bear keys: the type, scope and name of each, and its keys, each as the [Digest] of its kind and value, the kind, and
// the relationship if the resource refers to the value and does not hold it. It holds no value: a key of a sensitive kind arrives as the keyed hash the host stores (see
// [graphextract.KeyHasher]), the index never sees a plain value of one, and what it keeps of a value of any kind is a fixed-size digest. It holds no body, no label and no fact.
// Two directions are kept for each connection: a value to the resources that hold it or refer to it, and a resource to its keys, so that a join can ask for the keys of a node it
// holds and for the nodes that hold a value. The value of a link, which "Why linked" shows, is the value of a key of the live end, which the live walk holds; a join that the hub
// makes has a live end, because it joins no pair that the history holds at both ends.
//
// # How it is fed
//
// The ingest tells the index what its sources follow, as it tells the history, frame by frame and in the same session: it is the [graphextract.KeyFeed] of the host. A source that
// follows a type that declares keys follows it for its keys whether or not the type is recorded, so a connection whose recording is off is indexed all the same. A source of updates
// feeds the index as it updates; a source of lists (a polled one) replaces what it listed when each list lands. The index calls nothing, waits for nothing and starts nothing: it has
// no goroutine and no timer, so it is never refreshed by the passing of time. What refreshes it is a list of a connection that was asked for, which the host does when the connection
// connects, when a person asks (see [Throttle] and [MaxAge]), and when a person reads what the index holds past [MaxAge].
//
// # What it says of itself
//
// A cold index says "not yet known" and never "no links". Each type of each connection that bears keys has a [TypeState]: cold (followed, and nothing listed yet), listing, indexed
// (with the time of the last list that ended, and whether it was exhaustive) or failed (the last list failed, or the source lost its place: what is held is the last that was seen).
// What was seen may be read once a list ended ([TypeState.Shown]), also while the type is listed again or after a list that failed or was not whole; only a type that is [TypeState.Complete] is said to have no more.
// A whole list lets go of all that it did not name, and any other of nothing. What no list and no update names again does not stay for ever: the host lets go of it after a time ([Index.Settle]).
// The state of a type that the index holds nothing of is the state of a type whose links are not known. A type that was left out for want of room says how many of its resources
// were, since it was last listed: the index is bounded, per connection and in all, in resources and in bytes (see [Limits]), and what it leaves out it counts and never hides.
//
// # Who reads it
//
// Only the host's own code does, and the hub is its one reader of the graph: the [Reader] is what the hub is given. The index holds the resources of every open connection, and it
// answers a lookup with all of them; what a caller may read is decided by the reach of the call, which the hub applies to every answer before it returns one. Nothing here is
// bound to a window, a page, a plugin or a relay, and the importers of the package are checked (see the import test).
//
// # Locking
//
// A connection has one lock, a leaf: it is held while a frame is applied to the connection or an answer is copied out of it, and across no call into the host, a plugin, the hub or
// the handler of changes. The registry of connections has a lock of its own that is held only to find or make a connection. No goroutine holds two locks at once, so there is no order
// of locks to keep: the registry's is let go before a connection's is taken, and a connection's is let go before the registry's is taken to remove it. An answer is copied out of the
// lock; nothing the index returns is shared with what it holds.
package links
