# Decisions of the graph history seam

Each entry says what the seam does, why, and where it is tested. An entry marked **proposed** was chosen by the author of the change and waits for
its owner to accept it.

## Size cap of an environment: proposed

**Rule.** An environment may have a cap in bytes (`Maintenance.SetCap`). When a commit leaves the environment holding more than its cap, the oldest
history of that environment expires first, in bounded steps, and stops at the first step that fits. A write is never refused, held back or dropped
for the cap.

- **What counts.** The recorded graph of the environment: versions and their details, relationships, keys and the identities of resources, by the
  implementation's own measure (`EnvironmentUsage.UsedBytes`). Action runs have a journal and an age of their own, and the coverage of populations is
  kept by expiry, so neither counts.
- **What never goes.** Live state: current versions, current relationships and keys, and coverage. An environment whose live state alone is over its cap
  stays over it and says so (`EnvironmentUsage.OverCap`).
- **Other environments** are never touched by a cap, and by nothing for size: the host's own trim of the whole store, which read `Usage` and asked `Expire` for one horizon
  that reached every environment, is retired (PR 3 of the phase), and the host asks `Expire` for the horizon of the retention alone, which is by age.
- **What the host does.** It passes the person's size limit on as the cap of each environment it names to the history, when it first names it and when the limit changes
  (`GraphIngest.capEnvironment`), and measures and expires nothing for size. The limit is therefore per environment, and the window is told what an environment holds against
  it (`graphquery.Info.Size`), to the person's own window alone: the size of an environment counts what is recorded of populations that a caller's reach may leave out.
- **What readers see.** The history start of the environment moves to the horizon of the expiry before anything is deleted, so a read never sees a
  half-expired past, and a read that reaches before it says so (`Coverage.BeforeHistoryStart`).
- **Telling.** An expiry that a cap made is an `EventCommitted` whose `Overflow` names the environment, with the instant it took effect in `At`.
- **Where it lives.** The cap is kept with the history, as the horizon is, and survives `Close` and the opening of the history again. Usage against the cap
  is in `Info.Environments`, and not in the bound `Usage`, so the Wails bindings do not change. `Info.Environments` has the reach rule that
  `Info.Horizons` has: an environment under a clear is in neither, and the host tells a connection the entry of an environment only while the connection reaches
  a population of it.

Why this rule: refusing writes would make a history that stops recording when it is most used, and deleting live state would make a read lie. Oldest
first matches how the person reads history, and it is what a retention setting already does by age.

Tested by the sentences that begin `cap:` (`graphhistorytest/kit_cap.go`, and `kit_reopen.go` for the cap across a reopen), by `maintenance: a clear hides` for
`Info.Environments`, and by the mutations `mutCap*` and `mutClearListsUsage`. The host's side is tested by `TestTheCapPathOverTheReferenceHistory`
(`backend/pkg/plugin/resource/graph_history_cap_proof_test.go`), which drives the host's ingest and hub over a history through `proveTheCapPath`, so that a provider that a build links
runs the same proof from a test file of its own in the package `resource`.

## `LinkVia` names one key: proposed

**Rule.** `Link.Via` is `LinkVia{Kind, Value, Rule, Strength}`: the one key kind and value that joined the two ends of a link that a rule of keys made, the rule that
made it and its strength. It is nil on an edge that a resource declared.

**Why one key is enough now.** Every rule of this phase joins a reference to the holders of the same kind and value, so that the evidence of a link is one value that both of its
ends carry: the value of the reference key is the value of the holder key. A window that draws the link, a watch that filters by strength and the feed of keys that
wakes it need that value and the rule, and nothing else. A link that rests on two keys has no rule yet: rules over pairs of keys and rules that join two holders are
left to the phase that has their first use (see "Not done in this change").

**How pair evidence would be added.** As a second optional field of `LinkVia`, for example `With *LinkKey{Kind, Value}`, nil for every link that one key made, and set when
a rule over pairs joined two resources on two keys, the first in `Kind` and `Value` and the other in `With`. A caller that reads `Kind` and `Value` goes on reading the first
key and ignores the field, and a Wails binding gains an optional member, so no caller breaks. The envelope of a statement gains the same optional member of `via`, which a
reader that does not know it ignores.

## `Harness.Reopen` is optional: proposed

**Rule.** `graphhistorytest.Harness.Reopen` closes the history it is given and opens the same one again. Only the two sentences that ask whether the rules that join keys
and the caps of environments are kept with the history across `Close` call it (`rules: the rules that join keys are kept ...`, `cap: the cap of an environment is kept ...`). A harness
may leave it nil: every other sentence runs, and the two that need it fail with a message that names it, as the sentence that needs `Harness.Hold` does.

**Why optional.** A history whose files cannot be opened again from a test, or one that is a double of a store that is not on disk, can still run every other sentence, so
the hook is no cost to the host's test doubles, which embed a `Backend` and never ask whether it keeps what it was given. It is not skipped when it is absent: a sentence
that was not run has not passed, so a history that cannot be reopened has not shown that it keeps its rules and its caps.

Tested by `TestAHistoryThatCannotBeOpenedAgainFailsTheSentencesThatNeedToOpenIt` and by the mutations `mutRulesForgottenOnReopen` and `mutCapForgottenOnReopen`.

## `Harness.Drain` is optional: proposed

**Rule.** `graphhistorytest.Harness.Drain` blocks until the sink has told the handler of every commit that it has made. The kit flushes the sink and calls it wherever a sentence must
know that the events of what it did before have come, or that one has not: no outcome of a sentence depends on how long a sink takes. A harness may leave it nil, and the kit then waits
for silence instead, until no event has come for `Quiet`, measured from the last event that came, which must be longer than the longest that the sink delays an event by.

**Why.** A fixed wait for the absence of an event is a clock deciding a test. A sink that throttles its notices fails a wait that is shorter than the throttle, because the events of what was
done before come after the mark that the sentence took, and a sink that tells an event that it must not tell passes one, because the event comes after the wait. The reference implements
`Drain` exactly, by counting what it owes its handler, so that its own tests wait for nothing. It stays optional because a sink that cannot say that it is drained can still run every sentence,
at the cost of a time that it must set.

Tested by `TestDrainWaitsForWhatIsOwedAndNoLonger` and `TestSilenceIsMeasuredFromTheLastEvent`, and by every sentence that waits for an event not to come.

## The statement language names no environment

**Rule.** No word of the statement language is the handle of an environment, and a statement does not select one. The allow list of a call is the one thing that selects an environment: the host narrows it to the
connection that the call names, so a window selects an environment by the connection of its request and by nothing the person writes. Owned by G4, which writes the language.

- **No `env` anywhere.** A statement that writes `env` as a property of a node (in a pattern, a condition, a projection or an ordering), as a key of a pattern or of a map it passes, as an option or an argument of a
  procedure, or as a column that a procedure yields, is `ErrInvalid` with a diagnostic whose place is that word and no more. A parameter named `env`, and the text `'env'`, are names and texts like any other.
- **No handle in an answer.** No column, cell, line of a plan or notice of an answer holds the handle of an environment. The references of the graph and the populations that were not observed name theirs in `env`, as the
  envelope says, and the hub writes the connection in its place (envelope version 3 drops them from the window's form). `meta.notices` is always empty: `StatementResult.Validate` refuses an answer that holds one.
- **A node that a pattern names is one resource.** A node that gives its type, its scope and its name names one resource. When the allow list holds that resource in more than one environment the statement is refused
  (the implementation's own code, `AMBIGUOUS_ENDPOINT` in the reference), with a diagnostic whose place is the node, because it does not say which one it means. A call names one by narrowing its allow list to one connection.
  A node that is named in part names no resource and reads every one of the list that it matches. A plan reads nothing of the history, and so is never refused for this. It keeps the bounds of the plan true: a named
  start is one anchor.
- **A refusal says where.** `Diagnostic` carries `Code` (at most 32 characters, `A` to `Z` and `_`, opaque to the host), the place of the fault from its beginning (`Line`, `Column`) to just past its end (`EndLine`,
  `EndColumn`), counted in code points from one, and a message. The hub keeps a diagnostic only when its message is text for a person, its code is a token and its place lies in the statement that was sent, with the end
  not before the beginning (`Diagnostic.PlaceIn`).
- **The guard.** The hub holds every string of the columns and the rows of an answer to the handles it knows: the environments of the reach of the call, and every other that the history told of with a horizon or with a usage. A string
  equal to one fails the call as an answer that cannot be shown (`INTERNAL`) and the host is told that the history broke a rule. The guard is a comparison of the length of each string with the lengths a handle has.

**Why.** The rule that stood here let a statement read `env` as an opaque value, and held the cells of a row to that by masking: the handle of the reach became the connection, every other became the empty text. A string
that an expression builds from a handle, joined to another text or cut, is none the hub can know, so the masking could not be complete, and a window that wrote a handle into its statement as a literal could tell the empty
text from the literal. With no word of the language that gives a handle out, no row of a history that keeps to the seam holds one: handles are random, no expression builds one, and the guard protects against the fault of
a history alone. The place of every refusal, the code and the end, is what an editor needs to underline the fault and offer a fix, and asks the implementation for what it knows already.

Tested by the sentences `statement: the language names no environment`, `statement: no column, cell, line of a plan or notice`, `statement: a node that a pattern names is one resource` and `statement: a refusal says
what is wrong and where`, each with the mutations that break it (`mutStatementReadsEnvironment`, `mutStatementRowNamesEnvironment`, `mutStatementAmbiguityIgnored`, `mutRefusalNoPlace` and the others of the table of the
kit); in the hub by `TestARowThatHoldsTheHandleOfAnEnvironmentTheHubKnowsFailsTheCall` and `TestARefusalIsAnsweredWithItsCodeAndItsPlaceWhenTheyAreWhatTheSeamSays`.

## Shapes chosen where the plan names only the concept

| Concept                    | Shape                                                                                                                                                  |
| -------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Key                        | `Key{Kind, Value, Relationship}`: an empty relationship holds the value, a name refers to it                                                            |
| Key link rule              | `KeyLinkRule{Name, Kind, Relationship, Sense, Strength}`: reference to holder only; the set replaces the whole set; a kind and a relationship have one   |
| Link provenance            | `Link.Via{Kind, Value, Rule, Strength}`, nil for a relationship a provider declared                                                                    |
| Links in reads             | a `Links` option on neighbourhood, changes, path and diff; the feed of a population never holds a link that keys made                                  |
| Path                       | `PathQuery{From, To, Direction down\|any, At, MaxHops ≤ 6, Relationships, Links}`; shortest chain; not found says whether a bound cut the search          |
| Diff                       | `DiffQuery{Root, Up, Down, Relationships, Links, From (required), To}`; the net of the changes between two instants; entries are those of changes      |
| Population feed            | `PopulationChangesQuery{Populations, From, To, Limit, Cursor}`; the result is a `ChangesResult`; window `(From, To]`                                    |
| Key feed                   | `KeyChangesQuery{Kinds, From, To, Limit, Cursor}` over everything the allow list holds                                                                 |
| Runs by population         | `PopulationActionRunsQuery`; window `(From, To]` over `ActionRun.Recorded`, the sink's stamp, oldest first; an empty `To` is fixed by the first page; links projected to the populations named |
| Find by identifier         | the exact `Name`, besides `Key` and `Labels`; parsing an identifier into a key stays above the seam                                                    |
| Statement cost             | `StatementResult.Cost{Rounds, Operations, Anchors, Rows}`, the same for explain and run, never data-dependent; the hub refuses what is too dear       |
| Statement refusal          | `Diagnostic{Message, Code, Line, Column, EndLine, EndColumn}`; the code is a token of at most 32 characters of `A` to `Z` and `_`, opaque to the host     |
| Instant of a commit        | `Event.At`; not a commit of frames (rules, cap expiry) says Overflow and `At`                                                                          |
| Size cap                   | `CapRequest{Environment, Bytes}` and `EnvironmentUsage{Environment, UsedBytes, CapBytes, OverCap}` in `Info.Environments`                              |

## Not done in this change

Rules that join two holders (same resource, exclusive holder), rules over pairs of keys, conflict marks, and a cap on how many holders one reference may
fan out to are left to the phase that has their first use. The seam carries no field for the direction of a catalog entry: the `inverse` column of the
statement catalog facet is the provider's, and the store that replaces the file changes its source.
