// Package checks is the check engine of the host: a Go library that takes
// checks (package check of the plugin SDK) and the objects they apply to, and
// says for each pair whether the check fires, clears or cannot tell, and why.
// It has no window, no Wails service and no plugin call. It imports the
// standard library, the SDK and the resource catalog of the host
// (internal/repolayout/import_boundaries_test.go), and nothing else.
//
// # What the package holds
//
// Three parts that meet in Subject and eval.Evaluation: the first compiles and
// evaluates, the second keeps what the evaluations decided, and the engine, the
// third, decides what to evaluate and when, and under which budgets.
//
// The first part is package check/eval of the plugin SDK, which the SDK's check
// harness runs too. It says what a check reads and what an evaluation gives:
//
//   - A library loads packs. A check that cannot be loaded is a check.Issue
//     that names it and the field, and never stops the other checks of its pack.
//   - A check compiles to CEL programs once for the content keys of the facts and
//     the body of a type. A check that reads a fact the type does not declare has
//     no program for it: it judges none of its objects, and the coverage says so.
//   - An evaluation ends in a check.Result: fire, clear or unknown, with a
//     check.Reason from the closed set when it is unknown.
//
// The second part keeps:
//
//   - A Store keeps the findings of every connection, and takes what the first
//     part gives as it comes: a Verdict holds the Subject and the Evaluations of
//     one check on it, and nothing is converted. Parts gives back the parts of a
//     subject that have a finding, which is what an evaluation needs to clear
//     the parts that are gone.
//   - Coverage says what the passes did for each connection, type and check:
//     the evaluations by how they ended, the subjects skipped, the checks that
//     are quarantined.
//   - A FindingSink is told every transition of a finding, and the start and the
//     end of a quarantine.
//   - A Clock is the one reading of time: the store, the passes and the
//     deadlines of the engine read it, and nothing else in the package calls the
//     wall clock.
//
// The third part is the Engine, which takes the objects from an Inputs adapter
// and the settings from a Settings port, and runs the first two:
//
//   - The adapter feeds it events through an InputSink: objects that changed,
//     objects that are gone, a whole population, a population whose source lost its
//     place. The engine judges the objects on the goroutine that feeds it, and each
//     call returns when the engine has recorded what it found, so what the adapter
//     lent is never kept and events apply in the order they are delivered.
//   - Work goes in turns. A scheduler holds Options.Workers workers, and a turn is
//     at most Options.Turn evaluations, after which the worker goes to whoever
//     waits: events before background work, and round robin across connections
//     within each. A connection with 50,000 objects to judge does not starve one
//     with ten.
//   - The engine keeps, for each object, a digest of its key, the version of its
//     facts and a digest of its body revision. Nothing else: no fact, no body. A
//     change judges an object with the checks that read what changed, and an object
//     that did not change is not judged.
//   - A pass is one scan of one type on one connection: the first list, a list that
//     follows a relist, and the scans that a check turned on, a changed parameter, a
//     new schema revision or a step of the clock ask for. It has a budget, and a check
//     that spends it skips the rest of the pass.
//   - A check that breaks a budget three times in ten minutes, or that holds more
//     than MaxOpenFindings findings on a connection, is quarantined for that
//     connection until Reenable. So is every check of a plugin whose live
//     findings on a connection the store has no room for (MaxPluginFindings).
//   - Nothing runs while nothing changes. The only timers are one for the end of
//     the next suppression and one for the next step of a check that reads the
//     clock, folded into one, armed on the injected clock.
//
// # Findings
//
// A finding is one check firing on one subject, or on one part of it, and its id
// is the fingerprint of package check. It is open, suppressed or resolved. Only
// a clear resolves a finding by evaluation. An unknown evaluation marks a live
// finding stale with its reason and leaves it where it is, and the next firing
// confirms it. A relist of a type and the quarantine of a check mark findings
// stale in the same way, and a complete list of a population that no longer
// names a subject resolves the findings on it. A resolved finding that fires
// again reopens with its id and its history, for as long as the store keeps it
// (Retention, by the injected clock, and no more than MaxResolved of a
// connection). A resolved finding keeps no evidence.
// A suppression marks the findings it covers, and lifts that when it ends.
//
// A *Finding that the store gives out never changes: a change makes a new value,
// so a Snapshot and a Transition hold findings without a lock. The store tells
// its sink after it has released its lock, from one goroutine for each
// connection that has something to tell, and none runs while nothing is queued.
//
// # What a check reads
//
// A predicate is one CEL expression over these variables, and over nothing else:
//
//   - self.facts holds the facts of the subject by name: the host facts (name,
//     type, labels and one fact for each scope dimension) and then the plugin's
//     own. A check reads a fact by a literal name, self.facts.name or
//     self.facts["name"], and a computed name is refused when the check loads:
//     the set of facts a check reads is known before it runs.
//   - self.body is the admitted resource value, typed by its schema. It is
//     there only for a check that lists body in Needs, and never for a subject
//     that is marked sensitive.
//   - params holds the parameters of the check, the defaults and then the
//     overrides, typed by their schemas.
//   - the variable named by Each.As holds one element of the list that
//     Each.In names. The check is judged once for each element, and the
//     element is the part of the finding.
//   - now is the clock, rounded down to the step in Check.Clock. It is there only
//     for a check that sets Clock.
//
// A check may also declare bindings, which are values about the subject that the host has and the object does not hold.
// The Bindings port answers them from memory, and a check loads only when the port answers every kind it declares; with
// no port, no check that declares one loads. Engine.Reads is what the running checks ask for, and Engine.Rejudge judges
// them again when the adapter has a new answer.
//
// # The engine
//
// A subject, the connection it was observed through and the checks that target its
// type are all the engine needs to judge it. Which checks judge it again after a
// change is a matter of what the check reads: a check that reads facts or declares
// a binding when the facts changed (the version of the subject), a check that needs
// the body when the body revision did, and any other only when the subject is new.
// A check that begins with a test of one fact against texts, or of its presence,
// is decided without CEL for a subject that fails the test: the facts prefilter.
//
// When a source relists, the findings of its type are stale until the list that
// follows. That list judges the objects that changed and the objects whose finding
// it confirms, and no other, and resolves what it no longer names: a part of a list
// never resolves anything.
//
// A pass is budgeted in CEL cost units, never in time, so that whether a check is
// stopped does not depend on the machine. A check may spend PassBudget units for
// each subject of a pass on average. An evaluation that the limit of one evaluation
// stops, a list of Each that is too long and a pass that ends over its budget are
// breaches, and a stop that took the budget with it is one.
//
// # Absent means unknown
//
// A fact that a check reads and does not test with has() (or with the in
// operator against a literal name) is required. When a subject lacks it, the
// result is unknown, with the reason missing and the name of the fact, and CEL
// does not run. Absence never reads as healthy, and it never reads as the
// problem. A check says it handles absence by testing the fact first.
//
// # Budgets
//
// The work of an evaluation is counted in CEL cost units, as the evaluator
// reports them with the options of celprofile. One CEL run may not pass
// celprofile.MaxCost, and the runs of one evaluation (the list of Each.In, the
// key, the predicate and the evidence of every element) may not pass it together.
// A stop is an unknown result with the reason over-budget. Time is never the
// budget, so that whether a check is stopped does not depend on the machine.
//
// # Determinism
//
// The same subject, check and parameters give the same result, byte for byte:
// the evidence is sorted by name, every value is encoded as canonical JSON, and
// no map iteration reaches a result. The time of an evaluation is an input.
package checks
