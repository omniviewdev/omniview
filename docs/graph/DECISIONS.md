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

## The statement language does not give an expression the environment as a string: proposed

**Rule.** The statement language of the seam does not expose `env`, the handle of an environment, as a string to an expression: it is an opaque value that a statement may compare and pass on, and no function,
concatenation or conversion turns it into text. Owned by G4, which writes the language.

**Why.** The hub shows a window no environment handle, and holds the cells of a row to that by comparing each string with the handles it knows: the one of the reach says the connection, and every other that the
hub knows from the reach and from what the history tells of its environments says the empty text. A string that an expression builds from a handle, joined to another text or cut, is none the hub can know, so
it cannot catch it. A window that writes a handle into its statement as a literal can also tell the empty text from the literal, so the protection rests on handles that cannot be guessed and on a language
that gives none out.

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
| Instant of a commit        | `Event.At`; not a commit of frames (rules, cap expiry) says Overflow and `At`                                                                          |
| Size cap                   | `CapRequest{Environment, Bytes}` and `EnvironmentUsage{Environment, UsedBytes, CapBytes, OverCap}` in `Info.Environments`                              |

## Not done in this change

Rules that join two holders (same resource, exclusive holder), rules over pairs of keys, conflict marks, and a cap on how many holders one reference may
fan out to are left to the phase that has their first use. The seam carries no field for the direction of a catalog entry: the `inverse` column of the
statement catalog facet is the provider's, and the store that replaces the file changes its source.
