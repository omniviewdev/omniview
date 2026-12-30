// Package hostgraph records what the host knows of itself in the graph history: a few populations of its own, in one environment of its own, each type written by one
// writer. A connection is the first: a node of the host environment with its plugin, its name and the keys that identify what it reaches, so that a connection and the
// cluster or the account it reaches can be told to be one thing seen twice.
//
// # The host environment
//
// The environment is [EnvironmentSpec]: one fingerprint, strong and exclusive, that is the host's and no plugin's, so the history names it once and recognises it again in
// every run. The host asks for it when the history first starts, keeps the handle the history gave, and asks again when the history says it has forgotten it. It is given
// the size cap of every environment before anything is written into it, and a history that does not hold the environment when the cap is given (it is being cleared) is
// written nothing and asked again. What the host records into it follows the history as every other environment does: the history switch of the person turns it on and
// off, a history that is being cleared is not written to, and a history that was cleared is recorded again from the start.
//
// # The pattern of a writer
//
// A type of the host environment has exactly one writer, and a writer is a [Writer]: a name, which is the type of its populations ("omniview/connection"); what it may
// record of a member ([Sensitivity]); and a source of its members, which lists them. What it lists is what the host sees now, one [Listing] for each scope of the type that
// it has something to say of, and what it says of a scope is its [Fate]:
//
//   - [Listed]: the members are all there is. The host records them as the ingest records the listing of a plugin's type, a snapshot that is complete, so that the history
//     closes the members the listing leaves out, and observes the scope.
//   - [Ended]: the scope is over. The host records a complete listing of nothing, which closes every member, and stops observing the scope. What the history recorded of it
//     stays as history and ages out with the rest, and nobody reads it: no population is observed for it. The host owes the history the closing until it has taken it, so
//     that a writer forgets the scope as soon as it says so, and a refused listing, a reset or a forgotten environment loses nothing.
//   - [Unvouched]: the writer cannot say what the scope holds, as when the plugin that serves it is not running. The host writes nothing and stops observing the scope, and
//     the members stay as they were last seen, which is no claim about what happens meanwhile.
//
// A writer lists again from the start whenever [Host.Wake] says that what it lists may have changed, and for one part of what it lists when [Host.WakeTopic] names it, in the
// words of the writer: the connection writer's topic is a plugin, so that a change of one plugin's connections lists that plugin's scopes and no other. It keeps no state to
// say what changed: it says what is, and the scopes it names are written in an order that withdraws what ends before it publishes what replaces it, whatever order it names
// them in. A writer that bounds what it lists says the bound, leaves out what is beyond it and counts it ([Marks], [Marked]): a bound is never a truncated listing recorded as
// complete, and which members are inside it never depends on which was heard first.
//
// A writer is registered with [New], with the sink the ingest records into and the [Gate] the host stands the writers on, and the host does the rest for it:
//
//   - nothing is written, and the history is not asked for anything, while the history is off;
//   - the environment is named once, given its size cap, and named again when the history says it has forgotten it;
//   - a member that the history cannot hold, or that a listing names twice, is left out and counted, and never fails the others;
//   - a writer of a sensitive type ([Sensitive]) records the identity, the keys and the relationships of its members and no label and no attribute, whatever it lists;
//   - a population is not written to while the history of its environment is being cleared ([Host.Stop], [Gate.Clearing]), and is listed again when something wakes the host
//     after the clearing;
//   - what the history asks to be listed again ([Host.Relist], [Host.Forget]) is listed again, and what fails is tried again after a wait ([RetryAfter]), never by a timer
//     that lists what nothing changed (see [Host] for what the host owes);
//   - what the history holds is read back through the seam ([Gate.Live]) before the first listing of a run, and again when the history asks, and handed to the writer
//     ([Writer.Remembers]), so that it ends what nothing lists any more: the history keeps live state for good, and nothing else closes it;
//   - a scope whose listing holds what the history was last given is not written again, and an owner's updates of scopes that exist are bounded in an interval
//     ([ChangesPerInterval], [ChangeInterval]) on the clock of the gate, so that one owner's churn does not age out the history of the others in the cap they share;
//   - the gate is told once when what the host observes changes ([Gate.Observing]), so that what follows the reach of a reader can follow it;
//   - what the host wrote is closed as stopped when it stops, so that the history never claims a member was seen when nobody looked.
//
// # Who reads what the host records
//
// A population is read only when the host observes it ([Host.Observed]), and the connection writer makes each connection a population, so that the reach of a call is decided
// for each connection and not for each plugin: the access policy asks the host which populations it observes, and the host's glue leaves out the scope of a connection that the
// person does not record, by one reading of the person's switches for the call. The switch of a connection ends the reading of its node, its name and its keys at once; what
// was recorded stays as history, as the history of a connection's own resources does, until the writer ends it and retention ages it out. A call is as old as its reach, as it is
// for a connection's own history.
//
// # How a later writer copies it
//
// The connection writer ([NewConnectionWriter]) is the first. The writers that follow copy it, each in its own file and with its own source of members:
//
//   - omniview/credential ([NewCredentialWriter]): the credentials the host holds, each named by its identifier in one population, [Sensitive]: identity and
//     relationships only, never a label or a value a credential is made of. One that a plugin issues is issued_by its issuer and uses its inputs;
//   - omniview/issuer ([NewIssuerWriter]): what issues a credential, named <plugin>/<issuer>, [Sensitive], one population for each plugin;
//   - omniview/finding: the problems that checks find, one node for each, whose transitions are its versions.
//
// An edge of a writer whose target names no environment is to the host's own.
//
// To add one, give it a name under [Prefix], say its sensitivity, write the function that lists its members, hand it to [New] with the others and call [Host.Wake] or
// [Host.WakeTopic] from every place that changes what it lists. A writer reads from the host's own state and never from a plugin; a member never holds a credential, a
// secret, a token or a value that a person typed as one; a key of a sensitive kind is not recorded until the history keeps a keyed hash of it; and every type has one
// writer, so that the frames of a population are queued in one order.
package hostgraph
